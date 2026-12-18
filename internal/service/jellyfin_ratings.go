package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Soviann/trackarr/internal/model"
)

// JellyfinSyncSummary tracks the outcome of an outbound rating sync run.
type JellyfinSyncSummary struct {
	Matched int
	Updated int
	Skipped int
	Missing int
	Errors  int
}

// PushRating sends a user rating to Jellyfin for a given item.
func (s *JellyfinSyncService) PushRating(ctx context.Context, itemID string, rating int) error {
	baseURL, apiKey, userID := s.resolveConfig()
	validatedURL, err := validateJellyfinBaseURL(baseURL)
	if err != nil {
		return err
	}
	return s.pushRatingWithConfig(ctx, validatedURL, apiKey, userID, itemID, rating)
}

func (s *JellyfinSyncService) pushRatingWithConfig(ctx context.Context, baseURL, apiKey, userID, itemID string, rating int) error {
	if err := s.waitLimiter(ctx); err != nil {
		return err
	}
	escapedUserID := url.PathEscape(strings.TrimSpace(userID))
	escapedItemID := url.PathEscape(strings.TrimSpace(itemID))
	likes := rating >= 6

	reqURL := fmt.Sprintf("%s/Users/%s/Items/%s/Rating?rating=%d&likes=%t", baseURL, escapedUserID, escapedItemID, rating, likes)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, nil)
	if err != nil {
		return fmt.Errorf("create push rating request: %w", err)
	}

	req.Header.Set("X-Emby-Token", strings.TrimSpace(apiKey))
	req.Header.Set("Accept", "application/json")

	resp, err := s.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("push rating to jellyfin: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return &jellyfinHTTPError{
			StatusCode: resp.StatusCode,
			Operation:  "push rating",
			Body:       strings.TrimSpace(string(body)),
		}
	}

	return nil
}

// SyncRatings coordinates the entire outbound ratings sync from Trackarr to Jellyfin.
func (s *JellyfinSyncService) SyncRatings(ctx context.Context) (JellyfinSyncSummary, error) {
	var summary JellyfinSyncSummary

	if strings.TrimSpace(s.cfg.BaseURL) == "" || strings.TrimSpace(s.cfg.APIKey) == "" || strings.TrimSpace(s.cfg.UserID) == "" {
		return summary, fmt.Errorf("jellyfin sync: missing required configuration (base URL, API key, or user ID)")
	}

	if s.titles == nil {
		return summary, fmt.Errorf("jellyfin sync: title repository is not initialized")
	}

	ratedTitles, err := s.titles.ListRatedTitles(ctx)
	if err != nil {
		return summary, fmt.Errorf("jellyfin sync: list rated titles: %w", err)
	}

	if len(ratedTitles) == 0 {
		s.log.Info("no rated titles found in Trackarr")
		return summary, nil
	}

	jfItems, err := s.FetchUserItems(ctx)
	if err != nil {
		return summary, fmt.Errorf("jellyfin sync: fetch user items: %w", err)
	}

	for _, title := range ratedTitles {
		if ctx.Err() != nil {
			return summary, ctx.Err()
		}

		if title.MyRating == nil || *title.MyRating <= 0 {
			continue
		}

		targetRating := *title.MyRating
		matched := s.MatchItem(title, jfItems)
		if matched == nil {
			summary.Missing++
			s.log.Debug("no matching Jellyfin item found for rated title",
				"titleID", title.ID,
				"name", title.PrimaryName(),
				"type", title.Type,
			)
			continue
		}

		summary.Matched++

		// If Jellyfin already reflects this exact rating, skip write
		if matched.UserData != nil && matched.UserData.Rating != nil && int(math.Round(*matched.UserData.Rating)) == targetRating {
			summary.Skipped++
			s.log.Debug("rating already up to date in Jellyfin",
				"name", title.PrimaryName(),
				"jellyfinID", matched.ID,
				"rating", targetRating,
			)
			continue
		}

		if s.cfg.DryRun {
			summary.Skipped++
			s.log.Info("[DRY-RUN] would update Jellyfin rating",
				"name", title.PrimaryName(),
				"jellyfinID", matched.ID,
				"rating", targetRating,
				"likes", targetRating >= 6,
			)
			continue
		}

		if err := s.PushRating(ctx, matched.ID, targetRating); err != nil {
			summary.Errors++
			s.log.Error("failed to push rating to Jellyfin",
				"name", title.PrimaryName(),
				"jellyfinID", matched.ID,
				"rating", targetRating,
				"err", err,
			)
			continue
		}

		summary.Updated++
		s.log.Info("updated Jellyfin rating",
			"name", title.PrimaryName(),
			"jellyfinID", matched.ID,
			"rating", targetRating,
			"likes", targetRating >= 6,
		)

		if s.throttleDelay > 0 {
			s.sleepFn(s.throttleDelay)
		}
	}

	return summary, nil
}

// SyncSingleTitle pushes the Trackarr rating of a single title to Jellyfin if matched.
func (s *JellyfinSyncService) SyncSingleTitle(ctx context.Context, titleID int64) error {
	if s == nil {
		return nil
	}
	if s.titles == nil {
		return fmt.Errorf("title repository not configured")
	}
	title, err := s.titles.GetByID(titleID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return fmt.Errorf("get title %d: %w", titleID, err)
	}
	if title == nil || title.MyRating == nil || *title.MyRating <= 0 {
		return nil
	}
	if jellyfinItemType(title.Type) == "" || !hasJellyfinLookupIdentifier(*title) {
		return nil
	}

	baseURL, apiKey, userID := s.resolveConfig()
	if baseURL == "" || apiKey == "" || userID == "" {
		return nil
	}
	validatedURL, err := validateJellyfinBaseURL(baseURL)
	if err != nil {
		return err
	}

	itemKey := jellyfinItemCacheKey(validatedURL, userID, *title)
	catalogKey := jellyfinCatalogCacheKey(validatedURL, userID)

	matched, err := s.resolveJellyfinItemForPush(ctx, validatedURL, apiKey, userID, *title, itemKey, catalogKey)
	if err != nil {
		return err
	}
	if matched == nil {
		s.log.Debug("no matching Jellyfin item found for title", "titleID", titleID, "name", title.PrimaryName())
		return nil
	}
	if matched.UserData != nil && matched.UserData.Rating != nil && int(math.Round(*matched.UserData.Rating)) == *title.MyRating {
		return nil
	}
	if err := s.pushRatingWithConfig(ctx, validatedURL, apiKey, userID, matched.ID, *title.MyRating); err != nil {
		var httpErr *jellyfinHTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
			s.evictCachedJellyfinItem(itemKey, catalogKey)
		}
		return err
	}
	s.updateCachedJellyfinItemRating(itemKey, *matched, *title.MyRating)
	return nil
}

func (s *JellyfinSyncService) resolveJellyfinItemForPush(
	ctx context.Context,
	baseURL, apiKey, userID string,
	title model.Title,
	itemKey, catalogKey string,
) (*JellyfinLibraryItem, error) {
	if s.itemCache != nil {
		if cached, ok := s.itemCache.Get(itemKey); ok {
			if item, ok := cached.(JellyfinLibraryItem); ok {
				cloned := cloneJellyfinItem(item)
				return &cloned, nil
			}
		}
	}

	if title.ExternalSourceID != nil {
		if extID := strings.TrimSpace(*title.ExternalSourceID); extID != "" {
			item, err := s.fetchItemByID(ctx, baseURL, apiKey, userID, extID)
			if err != nil {
				return nil, err
			}
			if item != nil && matchesTitleItemStrict(title, *item) {
				cloned := cloneJellyfinItem(*item)
				if s.itemCache != nil {
					s.itemCache.Set(itemKey, cloneJellyfinItem(cloned), itemKey)
				}
				return &cloned, nil
			}
		}
	}

	providerPairs := buildJellyfinProviderPairs(title)
	if len(providerPairs) == 0 {
		return nil, nil
	}

	jfType := jellyfinItemType(title.Type)
	items, err := s.fetchItemsByProviderIDs(ctx, baseURL, apiKey, userID, jfType, providerPairs)
	if err == nil {
		matched := s.MatchItem(title, items)
		if matched == nil {
			return nil, nil
		}
		cloned := cloneJellyfinItem(*matched)
		if s.itemCache != nil {
			s.itemCache.Set(itemKey, cloneJellyfinItem(cloned), itemKey)
		}
		return &cloned, nil
	}

	var httpErr *jellyfinHTTPError
	if ctx.Err() != nil || !errors.As(err, &httpErr) || httpErr.StatusCode == http.StatusUnauthorized || httpErr.StatusCode == http.StatusForbidden {
		return nil, err
	}

	s.log.Debug("direct Jellyfin provider query failed, falling back to cached catalog",
		"titleID", title.ID,
		"status", httpErr.StatusCode,
	)
	jfItems, fallbackErr := s.fetchUserItemsCached(ctx, baseURL, apiKey, userID, catalogKey)
	if fallbackErr != nil {
		return nil, fallbackErr
	}
	matched := s.MatchItem(title, jfItems)
	if matched == nil {
		return nil, nil
	}
	cloned := cloneJellyfinItem(*matched)
	if s.itemCache != nil {
		s.itemCache.Set(itemKey, cloneJellyfinItem(cloned), itemKey)
	}
	return &cloned, nil
}

func (s *JellyfinSyncService) updateCachedJellyfinItemRating(itemKey string, matched JellyfinLibraryItem, rating int) {
	if s.itemCache == nil {
		return
	}
	updated := cloneJellyfinItem(matched)
	r := float64(rating)
	likes := rating >= 6
	if updated.UserData == nil {
		updated.UserData = &JellyfinUserData{}
	}
	updated.UserData.Rating = &r
	updated.UserData.Likes = &likes
	s.itemCache.Set(itemKey, updated, itemKey)
}

func (s *JellyfinSyncService) evictCachedJellyfinItem(itemKey, catalogKey string) {
	if s.itemCache == nil {
		return
	}
	s.itemCache.Invalidate(itemKey, catalogKey)
}

func jellyfinItemType(t model.TitleType) string {
	switch t {
	case model.TitleTypeMovie:
		return "Movie"
	case model.TitleTypeSeries:
		return "Series"
	default:
		return ""
	}
}

func normalizeJellyfinIMDB(raw string) string {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return ""
	}
	trimmed = strings.TrimPrefix(trimmed, "tt")
	if trimmed == "" {
		return ""
	}
	return "tt" + trimmed
}

func buildJellyfinProviderPairs(title model.Title) []string {
	var pairs []string
	if title.TMDBID != nil && *title.TMDBID > 0 {
		pairs = append(pairs, fmt.Sprintf("tmdb.%d", *title.TMDBID))
	}
	if title.TVDBID != nil && *title.TVDBID > 0 {
		pairs = append(pairs, fmt.Sprintf("tvdb.%d", *title.TVDBID))
	}
	if title.IMDBID != nil {
		if imdb := normalizeJellyfinIMDB(*title.IMDBID); imdb != "" {
			pairs = append(pairs, fmt.Sprintf("imdb.%s", imdb))
		}
	}
	return pairs
}

func hasJellyfinLookupIdentifier(title model.Title) bool {
	if title.ExternalSourceID != nil && strings.TrimSpace(*title.ExternalSourceID) != "" {
		return true
	}
	return len(buildJellyfinProviderPairs(title)) > 0
}

func matchesTitleItemStrict(title model.Title, item JellyfinLibraryItem) bool {
	if strings.TrimSpace(item.ID) == "" {
		return false
	}
	targetType := jellyfinItemType(title.Type)
	if targetType == "" || !strings.EqualFold(strings.TrimSpace(item.Type), targetType) {
		return false
	}
	if title.TMDBID != nil && *title.TMDBID > 0 {
		if itemTMDB := getJellyfinProvider(item.ProviderIds, "Tmdb"); itemTMDB != "" && itemTMDB != strconv.FormatInt(*title.TMDBID, 10) {
			return false
		}
	}
	if title.TVDBID != nil && *title.TVDBID > 0 {
		if itemTVDB := getJellyfinProvider(item.ProviderIds, "Tvdb"); itemTVDB != "" && itemTVDB != strconv.FormatInt(*title.TVDBID, 10) {
			return false
		}
	}
	if title.IMDBID != nil {
		if targetIMDB := normalizeJellyfinIMDB(*title.IMDBID); targetIMDB != "" {
			if itemIMDB := normalizeJellyfinIMDB(getJellyfinProvider(item.ProviderIds, "Imdb")); itemIMDB != "" && itemIMDB != targetIMDB {
				return false
			}
		}
	}
	return true
}

func jellyfinCatalogCacheKey(baseURL, userID string) string {
	return fmt.Sprintf("jf:catalog:%s|%s", url.QueryEscape(strings.TrimRight(strings.TrimSpace(baseURL), "/")), url.QueryEscape(strings.TrimSpace(userID)))
}

func jellyfinItemCacheKey(baseURL, userID string, title model.Title) string {
	var extID, imdb string
	var tmdb, tvdb int64
	if title.ExternalSourceID != nil {
		extID = strings.TrimSpace(*title.ExternalSourceID)
	}
	if title.TMDBID != nil && *title.TMDBID > 0 {
		tmdb = *title.TMDBID
	}
	if title.TVDBID != nil && *title.TVDBID > 0 {
		tvdb = *title.TVDBID
	}
	if title.IMDBID != nil {
		imdb = normalizeJellyfinIMDB(*title.IMDBID)
	}
	return fmt.Sprintf(
		"jf:item:%s|%s|%d|%s|ext=%s|tmdb=%d|tvdb=%d|imdb=%s",
		url.QueryEscape(strings.TrimRight(strings.TrimSpace(baseURL), "/")),
		url.QueryEscape(strings.TrimSpace(userID)),
		title.ID,
		title.Type,
		url.QueryEscape(extID),
		tmdb,
		tvdb,
		url.QueryEscape(imdb),
	)
}
