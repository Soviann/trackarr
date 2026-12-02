package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Soviann/trackarr/internal/cache"
	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
)

// JellyfinSyncConfig contains parameters for communicating with Jellyfin during rating sync.
type JellyfinSyncConfig struct {
	BaseURL       string
	APIKey        string
	UserID        string
	DryRun        bool
	HTTPClient    *http.Client
	ThrottleDelay time.Duration
}

// JellyfinSyncSummary tracks the outcome of an outbound rating sync run.
type JellyfinSyncSummary struct {
	Matched int
	Updated int
	Skipped int
	Missing int
	Errors  int
}

// JellyfinMovieSyncSummary tracks the outcome of an inbound unwatched media sync run.
type JellyfinMovieSyncSummary struct {
	DryRun    bool `json:"dry_run"`
	Fetched   int  `json:"fetched"`
	Unwatched int  `json:"unwatched"`
	Created   int  `json:"created"`
	Skipped   int  `json:"skipped"`
	Errors    int  `json:"errors"`
}

const maxJellyfinCatchupPreviewItems = 50

// JellyfinCatchupPreviewItem summarizes one affected movie or series in a watched catchup run.
type JellyfinCatchupPreviewItem struct {
	Name          string          `json:"name"`
	Type          model.TitleType `json:"type"`
	Year          int             `json:"year,omitempty"`
	Action        string          `json:"action"`
	EpisodesCount int             `json:"episodes_count,omitempty"`
}

// JellyfinWatchedCatchupSummary tracks the outcome of a manual watched-media catchup run.
type JellyfinWatchedCatchupSummary struct {
	DryRun          bool                         `json:"dry_run"`
	MoviesCreated   int                          `json:"movies_created"`
	MoviesUpdated   int                          `json:"movies_updated"`
	MoviesSkipped   int                          `json:"movies_skipped"`
	SeriesCreated   int                          `json:"series_created"`
	EpisodesMarked  int                          `json:"episodes_marked"`
	EpisodesSkipped int                          `json:"episodes_skipped"`
	Errors          int                          `json:"errors"`
	PreviewItems    []JellyfinCatchupPreviewItem `json:"preview_items"`
}

// JellyfinUserData represents user-specific rating and playback state returned by Jellyfin.
type JellyfinUserData struct {
	Rating         *float64 `json:"Rating,omitempty"`
	Likes          *bool    `json:"Likes,omitempty"`
	Played         bool     `json:"Played,omitempty"`
	LastPlayedDate string   `json:"LastPlayedDate,omitempty"`
}

// JellyfinLibraryItem represents a movie, series, or episode in the user's Jellyfin library.
type JellyfinLibraryItem struct {
	ID                string            `json:"Id"`
	Name              string            `json:"Name"`
	Type              string            `json:"Type"`
	ProductionYear    int               `json:"ProductionYear,omitempty"`
	ParentIndexNumber *int              `json:"ParentIndexNumber,omitempty"`
	IndexNumber       *int              `json:"IndexNumber,omitempty"`
	SeriesID          string            `json:"SeriesId,omitempty"`
	SeriesName        string            `json:"SeriesName,omitempty"`
	PremiereDate      string            `json:"PremiereDate,omitempty"`
	ProviderIds       map[string]string `json:"ProviderIds"`
	UserData          *JellyfinUserData `json:"UserData,omitempty"`
}

type jellyfinItemsResponse struct {
	Items            []JellyfinLibraryItem `json:"Items"`
	TotalRecordCount int                   `json:"TotalRecordCount"`
}

type jellyfinHTTPError struct {
	StatusCode int
	Operation  string
	Body       string
}

func (e *jellyfinHTTPError) Error() string {
	return fmt.Sprintf("jellyfin %s failed with status %d: %s", e.Operation, e.StatusCode, e.Body)
}

// JellyfinSyncService handles synchronizing ratings and unwatched movies with Jellyfin.
type JellyfinSyncService struct {
	db            *sql.DB
	titles        *repository.TitleRepository
	cfg           JellyfinSyncConfig
	log           *slog.Logger
	limiter       *APILimiter
	itemCache     *cache.Cache
	throttleDelay time.Duration
	sleepFn       func(time.Duration)
}

// NewJellyfinSyncService creates an outbound Jellyfin rating sync service.
func NewJellyfinSyncService(db *sql.DB, cfg JellyfinSyncConfig, log *slog.Logger) *JellyfinSyncService {
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}
	if log == nil {
		log = slog.Default()
	}
	delay := 50 * time.Millisecond
	if cfg.ThrottleDelay > 0 {
		delay = cfg.ThrottleDelay
	} else if cfg.ThrottleDelay < 0 {
		delay = 0
	}
	var titles *repository.TitleRepository
	if db != nil {
		titles = repository.NewTitleRepository(db)
	}
	return &JellyfinSyncService{
		db:            db,
		titles:        titles,
		cfg:           cfg,
		log:           log,
		itemCache:     cache.New(cache.DefaultMaxEntries, cache.DefaultTTL),
		throttleDelay: delay,
		sleepFn:       time.Sleep,
	}
}

// SetTitleRepo replaces the title repository (useful for testing).
func (s *JellyfinSyncService) SetTitleRepo(repo *repository.TitleRepository) {
	s.titles = repo
}

// SetSleepFn replaces the sleep function used for throttling (useful for testing).
func (s *JellyfinSyncService) SetSleepFn(fn func(time.Duration)) {
	s.sleepFn = fn
}

// SetAPILimiter configures the shared external API rate limiter.
func (s *JellyfinSyncService) SetAPILimiter(limiter *APILimiter) {
	if s == nil || limiter == nil {
		return
	}
	s.limiter = limiter
}

// SetCache injects a shared short-TTL cache used during single-title rating pushes.
func (s *JellyfinSyncService) SetCache(c *cache.Cache) {
	if s == nil || c == nil {
		return
	}
	s.itemCache = c
}

func (s *JellyfinSyncService) httpClient() *http.Client {
	if s != nil && s.cfg.HTTPClient != nil {
		return s.cfg.HTTPClient
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func (s *JellyfinSyncService) waitLimiter(ctx context.Context) error {
	if s == nil || s.limiter == nil {
		return nil
	}
	if err := s.limiter.Wait(ctx); err != nil {
		return fmt.Errorf("jellyfin rate limiter: %w", err)
	}
	return nil
}

func (s *JellyfinSyncService) resolveConfig() (baseURL, apiKey, userID string) {
	baseURL = strings.TrimRight(strings.TrimSpace(s.cfg.BaseURL), "/")
	apiKey = strings.TrimSpace(s.cfg.APIKey)
	userID = strings.TrimSpace(s.cfg.UserID)

	if (baseURL == "" || apiKey == "" || userID == "") && s.db != nil {
		sr := repository.NewSettingRepository(s.db)
		if baseURL == "" {
			if v, err := sr.Get(repository.SettingKeyJellyfinURL); err == nil {
				baseURL = strings.TrimRight(strings.TrimSpace(v), "/")
			}
		}
		if apiKey == "" {
			if v, err := sr.Get(repository.SettingKeyJellyfinAPIKey); err == nil {
				apiKey = strings.TrimSpace(v)
			}
		}
		if userID == "" {
			if v, err := sr.Get(repository.SettingKeyJellyfinUserID); err == nil {
				userID = strings.TrimSpace(v)
			}
		}
	}
	return baseURL, apiKey, userID
}

func validateJellyfinBaseURL(raw string) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return "", fmt.Errorf("jellyfin base URL is required")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid jellyfin base URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("invalid jellyfin base URL: must use http or https with a non-empty host")
	}
	return trimmed, nil
}

func (s *JellyfinSyncService) fetchItems(ctx context.Context, baseURL, apiKey, userID, includeItemTypes string) ([]JellyfinLibraryItem, error) {
	return s.fetchItemsWithParams(ctx, baseURL, apiKey, userID, includeItemTypes, "ProviderIds", false)
}

func (s *JellyfinSyncService) fetchItemsWithParams(ctx context.Context, baseURL, apiKey, userID, includeItemTypes, fields string, playedOnly bool) ([]JellyfinLibraryItem, error) {
	escapedUserID := url.PathEscape(strings.TrimSpace(userID))
	if strings.TrimSpace(fields) == "" {
		fields = "ProviderIds"
	}
	reqURL := fmt.Sprintf("%s/Users/%s/Items?includeItemTypes=%s&recursive=true&fields=%s", baseURL, escapedUserID, includeItemTypes, fields)
	if playedOnly {
		reqURL += "&isPlayed=true"
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create fetch items request: %w", err)
	}

	req.Header.Set("X-Emby-Token", apiKey)
	req.Header.Set("Accept", "application/json")

	client := s.httpClient()
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch jellyfin items: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, &jellyfinHTTPError{
			StatusCode: resp.StatusCode,
			Operation:  "fetch items",
			Body:       strings.TrimSpace(string(body)),
		}
	}

	var res jellyfinItemsResponse
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, fmt.Errorf("decode jellyfin items response: %w", err)
	}

	return res.Items, nil
}

func (s *JellyfinSyncService) fetchItemsWithConfig(ctx context.Context, includeItemTypes, fields string, playedOnly bool) ([]JellyfinLibraryItem, error) {
	baseURL, apiKey, userID := s.resolveConfig()
	validatedURL, err := validateJellyfinBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	if apiKey == "" {
		return nil, fmt.Errorf("jellyfin API key is required")
	}
	if userID == "" {
		return nil, fmt.Errorf("jellyfin user ID is required")
	}
	if err := s.waitLimiter(ctx); err != nil {
		return nil, err
	}
	return s.fetchItemsWithParams(ctx, validatedURL, apiKey, userID, includeItemTypes, fields, playedOnly)
}

// FetchUserItems queries Jellyfin for movies and series in the user's library with external provider IDs.
func (s *JellyfinSyncService) FetchUserItems(ctx context.Context) ([]JellyfinLibraryItem, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(s.cfg.BaseURL), "/")
	return s.fetchItems(ctx, baseURL, strings.TrimSpace(s.cfg.APIKey), strings.TrimSpace(s.cfg.UserID), "Movie,Series")
}

// FetchUserMovies queries Jellyfin for movies in the user's library with external provider IDs.
func (s *JellyfinSyncService) FetchUserMovies(ctx context.Context) ([]JellyfinLibraryItem, error) {
	return s.fetchItemsWithConfig(ctx, "Movie", "ProviderIds", false)
}

// FetchUserUnwatchedCandidates queries Jellyfin for movies and series in the user's library with external provider IDs.
func (s *JellyfinSyncService) FetchUserUnwatchedCandidates(ctx context.Context) ([]JellyfinLibraryItem, error) {
	return s.fetchItemsWithConfig(ctx, "Movie,Series", "ProviderIds", false)
}

// MatchItem finds a Jellyfin library item matching a Trackarr title.
// Checks media type (Movie vs Series), then checks TMDB, TVDB, and IMDb IDs with case-insensitive keys.
func (s *JellyfinSyncService) MatchItem(title model.Title, jfItems []JellyfinLibraryItem) *JellyfinLibraryItem {
	var targetType string
	switch title.Type {
	case model.TitleTypeMovie:
		targetType = "Movie"
	case model.TitleTypeSeries:
		targetType = "Series"
	default:
		return nil
	}

	// 1. Match by TMDB ID
	if title.TMDBID != nil && *title.TMDBID > 0 {
		targetTMDB := strconv.FormatInt(*title.TMDBID, 10)
		for i := range jfItems {
			if strings.EqualFold(jfItems[i].Type, targetType) {
				if getJellyfinProvider(jfItems[i].ProviderIds, "Tmdb") == targetTMDB {
					item := jfItems[i]
					return &item
				}
			}
		}
	}

	// 2. Match by TVDB ID
	if title.TVDBID != nil && *title.TVDBID > 0 {
		targetTVDB := strconv.FormatInt(*title.TVDBID, 10)
		for i := range jfItems {
			if strings.EqualFold(jfItems[i].Type, targetType) {
				if getJellyfinProvider(jfItems[i].ProviderIds, "Tvdb") == targetTVDB {
					item := jfItems[i]
					return &item
				}
			}
		}
	}

	// 3. Match by IMDb ID
	if title.IMDBID != nil && strings.TrimSpace(*title.IMDBID) != "" {
		targetIMDB := strings.ToLower(strings.TrimSpace(*title.IMDBID))
		for i := range jfItems {
			if strings.EqualFold(jfItems[i].Type, targetType) {
				providerIMDB := strings.ToLower(getJellyfinProvider(jfItems[i].ProviderIds, "Imdb"))
				if providerIMDB != "" && (providerIMDB == targetIMDB || strings.TrimPrefix(providerIMDB, "tt") == strings.TrimPrefix(targetIMDB, "tt")) {
					item := jfItems[i]
					return &item
				}
			}
		}
	}

	return nil
}

func getJellyfinProvider(ids map[string]string, key string) string {
	for k, v := range ids {
		if strings.EqualFold(k, key) {
			return strings.TrimSpace(v)
		}
	}
	return ""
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

// TestConnection verifies the Jellyfin URL, API key, and user ID by querying 1 item.
func (s *JellyfinSyncService) TestConnection(ctx context.Context) error {
	baseURL := strings.TrimRight(strings.TrimSpace(s.cfg.BaseURL), "/")
	userID := url.PathEscape(strings.TrimSpace(s.cfg.UserID))
	if baseURL == "" || strings.TrimSpace(s.cfg.APIKey) == "" || userID == "" {
		return fmt.Errorf("jellyfin url, api key, and user id are required")
	}

	reqURL := fmt.Sprintf("%s/Users/%s/Items?limit=1", baseURL, userID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return fmt.Errorf("create jellyfin test request: %w", err)
	}
	req.Header.Set("X-Emby-Token", strings.TrimSpace(s.cfg.APIKey))
	req.Header.Set("Accept", "application/json")

	resp, err := s.cfg.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("jellyfin connection failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("jellyfin returned %d: %s", resp.StatusCode, strings.TrimSpace(string(bodyBytes)))
	}
	return nil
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

func (s *JellyfinSyncService) fetchItemByID(ctx context.Context, baseURL, apiKey, userID, itemID string) (*JellyfinLibraryItem, error) {
	if err := s.waitLimiter(ctx); err != nil {
		return nil, err
	}
	escapedUserID := url.PathEscape(strings.TrimSpace(userID))
	escapedItemID := url.PathEscape(strings.TrimSpace(itemID))
	reqURL := fmt.Sprintf("%s/Users/%s/Items/%s", baseURL, escapedUserID, escapedItemID)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create fetch item request: %w", err)
	}
	req.Header.Set("X-Emby-Token", apiKey)
	req.Header.Set("Accept", "application/json")

	resp, err := s.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch jellyfin item: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusNotFound {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
		return nil, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, &jellyfinHTTPError{
			StatusCode: resp.StatusCode,
			Operation:  "fetch item",
			Body:       strings.TrimSpace(string(body)),
		}
	}

	var item JellyfinLibraryItem
	if err := json.NewDecoder(resp.Body).Decode(&item); err != nil {
		return nil, fmt.Errorf("decode jellyfin item response: %w", err)
	}
	return &item, nil
}

func (s *JellyfinSyncService) fetchItemsByProviderIDs(
	ctx context.Context,
	baseURL, apiKey, userID, includeItemType string,
	providerPairs []string,
) ([]JellyfinLibraryItem, error) {
	if err := s.waitLimiter(ctx); err != nil {
		return nil, err
	}
	escapedUserID := url.PathEscape(strings.TrimSpace(userID))
	encodedPairs := strings.ReplaceAll(url.QueryEscape(strings.Join(providerPairs, ",")), "%2C", ",")
	reqURL := fmt.Sprintf(
		"%s/Users/%s/Items?includeItemTypes=%s&recursive=true&fields=ProviderIds&AnyProviderIdEquals=%s",
		baseURL,
		escapedUserID,
		url.QueryEscape(includeItemType),
		encodedPairs,
	)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create provider lookup request: %w", err)
	}
	req.Header.Set("X-Emby-Token", apiKey)
	req.Header.Set("Accept", "application/json")

	resp, err := s.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch jellyfin items by provider ids: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, &jellyfinHTTPError{
			StatusCode: resp.StatusCode,
			Operation:  "fetch items by provider",
			Body:       strings.TrimSpace(string(body)),
		}
	}

	var res jellyfinItemsResponse
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, fmt.Errorf("decode jellyfin provider lookup response: %w", err)
	}
	return res.Items, nil
}

func (s *JellyfinSyncService) fetchUserItemsCached(ctx context.Context, baseURL, apiKey, userID, catalogKey string) ([]JellyfinLibraryItem, error) {
	if s.itemCache != nil {
		if cached, ok := s.itemCache.Get(catalogKey); ok {
			if items, ok := cached.([]JellyfinLibraryItem); ok {
				return cloneJellyfinItems(items), nil
			}
		}
	}
	if err := s.waitLimiter(ctx); err != nil {
		return nil, err
	}
	items, err := s.fetchItems(ctx, baseURL, apiKey, userID, "Movie,Series")
	if err != nil {
		return nil, err
	}
	if s.itemCache != nil {
		s.itemCache.Set(catalogKey, cloneJellyfinItems(items), catalogKey)
	}
	return items, nil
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

func cloneJellyfinItem(item JellyfinLibraryItem) JellyfinLibraryItem {
	cloned := item
	if item.ParentIndexNumber != nil {
		p := *item.ParentIndexNumber
		cloned.ParentIndexNumber = &p
	}
	if item.IndexNumber != nil {
		idx := *item.IndexNumber
		cloned.IndexNumber = &idx
	}
	if item.ProviderIds != nil {
		cloned.ProviderIds = make(map[string]string, len(item.ProviderIds))
		for k, v := range item.ProviderIds {
			cloned.ProviderIds[k] = v
		}
	}
	if item.UserData != nil {
		ud := *item.UserData
		if item.UserData.Rating != nil {
			r := *item.UserData.Rating
			ud.Rating = &r
		}
		if item.UserData.Likes != nil {
			l := *item.UserData.Likes
			ud.Likes = &l
		}
		cloned.UserData = &ud
	}
	return cloned
}

func cloneJellyfinItems(items []JellyfinLibraryItem) []JellyfinLibraryItem {
	if items == nil {
		return nil
	}
	cloned := make([]JellyfinLibraryItem, len(items))
	for i, item := range items {
		cloned[i] = cloneJellyfinItem(item)
	}
	return cloned
}

// SyncUnwatchedMovies fetches movies from Jellyfin, filters to unwatched movies not yet in
// Trackarr, creates them as plan_to_watch with downloaded_at set, and enqueues enrichment tasks.
func (s *JellyfinSyncService) SyncUnwatchedMovies(ctx context.Context) (JellyfinMovieSyncSummary, error) {
	return s.syncUnwatched(ctx, false)
}

// SyncUnwatchedMedia fetches movies and series from Jellyfin, filters to unwatched items not yet in
// Trackarr, creates them as plan_to_watch (with downloaded_at set on movies only), and enqueues enrichment tasks.
func (s *JellyfinSyncService) SyncUnwatchedMedia(ctx context.Context) (JellyfinMovieSyncSummary, error) {
	return s.syncUnwatched(ctx, true)
}

func (s *JellyfinSyncService) syncUnwatched(ctx context.Context, includeSeries bool) (JellyfinMovieSyncSummary, error) {
	var summary JellyfinMovieSyncSummary
	if s == nil {
		return summary, nil
	}

	baseURL, apiKey, userID := s.resolveConfig()
	if baseURL == "" || apiKey == "" || userID == "" {
		return summary, nil
	}
	if s.db == nil {
		if includeSeries {
			return summary, fmt.Errorf("jellyfin unwatched sync: database is not initialized")
		}
		return summary, fmt.Errorf("jellyfin movie sync: database is not initialized")
	}

	var (
		items []JellyfinLibraryItem
		err   error
	)
	if includeSeries {
		items, err = s.FetchUserUnwatchedCandidates(ctx)
		if err != nil {
			return summary, fmt.Errorf("jellyfin unwatched sync: fetch user media: %w", err)
		}
	} else {
		items, err = s.FetchUserMovies(ctx)
		if err != nil {
			return summary, fmt.Errorf("jellyfin movie sync: fetch user movies: %w", err)
		}
	}

	summary.DryRun = s.cfg.DryRun
	summary.Fetched = len(items)

	readTitles := s.titles
	if readTitles == nil {
		readTitles = repository.NewTitleRepository(s.db)
	}
	exclRepo := repository.NewJellyfinExclusionRepository(s.db)

	for _, item := range items {
		if ctx.Err() != nil {
			return summary, ctx.Err()
		}

		titleType, ok := resolveUnwatchedItemType(item.Type, includeSeries)
		if !ok {
			continue
		}
		if item.UserData != nil && item.UserData.Played {
			continue
		}
		summary.Unwatched++

		ids := extractJellyfinProviderIDs(item.ProviderIds)
		externalSourceID := strings.TrimSpace(item.ID)
		name := strings.TrimSpace(item.Name)
		year := clampJellyfinYear(item.ProductionYear)

		if !isIdentifiableJellyfinTitle(titleType, name, ids) {
			summary.Skipped++
			continue
		}

		if externalSourceID != "" {
			excluded, exclErr := exclRepo.IsExcluded(ctx, externalSourceID)
			if exclErr != nil {
				summary.Errors++
				s.log.Error("failed to check Jellyfin exclusion during media sync", "type", titleType, "name", name, "jellyfinID", externalSourceID, "err", exclErr)
				continue
			}
			if excluded {
				summary.Skipped++
				continue
			}
		}

		lookupTVDB := titleType == model.TitleTypeSeries
		imdbPtr, tmdbPtr, tvdbPtr, extIDPtr := optionalJellyfinIDPointers(ids, externalSourceID)
		var lookupTVDBPtr *int64
		if lookupTVDB {
			lookupTVDBPtr = tvdbPtr
		}
		titleName := resolveSyncedTitleName(titleType, name, ids)

		existing, lookupErr := findExistingJellyfinTitle(readTitles, titleType, imdbPtr, tmdbPtr, lookupTVDBPtr, extIDPtr, name, year)
		if lookupErr != nil {
			summary.Errors++
			s.log.Error("failed to lookup existing title during Jellyfin sync", "type", titleType, "name", titleName, "jellyfinID", externalSourceID, "err", lookupErr)
			continue
		}
		if existing != nil {
			summary.Skipped++
			continue
		}

		if s.cfg.DryRun {
			summary.Created++
			continue
		}

		created, createErr := createJellyfinTitleIfMissing(ctx, s.db, jellyfinTitleImport{
			TitleType:        titleType,
			TitleName:        titleName,
			OriginalName:     name,
			Year:             year,
			IDs:              ids,
			ExternalSourceID: externalSourceID,
			MatchSource:      "jellyfin_sync",
			LookupTVDB:       lookupTVDB,
		})
		if createErr != nil {
			summary.Errors++
			s.log.Error("failed to create unwatched title from Jellyfin", "type", titleType, "name", titleName, "jellyfinID", externalSourceID, "err", createErr)
			continue
		}
		if !created {
			summary.Skipped++
			continue
		}
		summary.Created++
	}

	return summary, nil
}

func resolveUnwatchedItemType(rawType string, includeSeries bool) (model.TitleType, bool) {
	if includeSeries {
		switch {
		case strings.EqualFold(rawType, "Movie"):
			return model.TitleTypeMovie, true
		case strings.EqualFold(rawType, "Series"):
			return model.TitleTypeSeries, true
		default:
			return "", false
		}
	}
	if rawType == "" || strings.EqualFold(rawType, "Movie") {
		return model.TitleTypeMovie, true
	}
	return "", false
}

func isIdentifiableJellyfinTitle(titleType model.TitleType, name string, ids ExternalIDs) bool {
	if name != "" || ids.TMDB > 0 || ids.IMDB != "" {
		return true
	}
	if titleType == model.TitleTypeSeries && ids.TVDB > 0 {
		return true
	}
	return false
}

type jfCatchupEpisode struct {
	SeasonNumber  int
	EpisodeNumber int
	Name          string
	AirDate       string
	WatchedAt     time.Time
}

type jfSeriesCatchupGroup struct {
	SeriesID   string
	SeriesName string
	Episodes   []jfCatchupEpisode
	IndexBySE  map[[2]int]int
}

// CatchupWatchedMedia performs a manual, idempotent catchup of already-played Jellyfin
// movies and series episodes. All Jellyfin HTTP fetches complete before any SQLite write
// transaction is opened. Never scheduled automatically.
func (s *JellyfinSyncService) CatchupWatchedMedia(ctx context.Context) (JellyfinWatchedCatchupSummary, error) {
	summary := JellyfinWatchedCatchupSummary{
		PreviewItems: []JellyfinCatchupPreviewItem{},
	}
	if s == nil {
		return summary, fmt.Errorf("jellyfin watched catchup: service is nil")
	}
	if s.db == nil {
		return summary, fmt.Errorf("jellyfin watched catchup: database is not initialized")
	}
	summary.DryRun = s.cfg.DryRun

	items, err := s.fetchItemsWithConfig(ctx, "Movie,Episode", "ProviderIds,PremiereDate", true)
	if err != nil {
		return summary, fmt.Errorf("jellyfin watched catchup: fetch played items: %w", err)
	}

	now := time.Now().UTC()
	var playedMovies []JellyfinLibraryItem
	var seriesOrder []string
	seriesGroups := make(map[string]*jfSeriesCatchupGroup)

	for _, item := range items {
		if item.UserData == nil || !item.UserData.Played {
			continue
		}
		switch {
		case strings.EqualFold(item.Type, "Movie"):
			playedMovies = append(playedMovies, item)
		case strings.EqualFold(item.Type, "Episode"):
			if item.ParentIndexNumber == nil || *item.ParentIndexNumber < 0 || item.IndexNumber == nil || *item.IndexNumber <= 0 {
				summary.EpisodesSkipped++
				continue
			}
			jfSeriesID := strings.TrimSpace(item.SeriesID)
			jfSeriesName := strings.TrimSpace(item.SeriesName)
			if jfSeriesID == "" && jfSeriesName == "" {
				summary.EpisodesSkipped++
				continue
			}

			key := "name:" + strings.ToLower(jfSeriesName)
			if jfSeriesID != "" {
				key = "id:" + jfSeriesID
			}
			grp, ok := seriesGroups[key]
			if !ok {
				grp = &jfSeriesCatchupGroup{
					SeriesID:   jfSeriesID,
					SeriesName: jfSeriesName,
					IndexBySE:  make(map[[2]int]int),
				}
				seriesGroups[key] = grp
				seriesOrder = append(seriesOrder, key)
			} else if grp.SeriesName == "" && jfSeriesName != "" {
				grp.SeriesName = jfSeriesName
			}

			se := [2]int{*item.ParentIndexNumber, *item.IndexNumber}
			epData := jfCatchupEpisode{
				SeasonNumber:  *item.ParentIndexNumber,
				EpisodeNumber: *item.IndexNumber,
				Name:          strings.TrimSpace(item.Name),
				AirDate:       parseJellyfinAirDate(item.PremiereDate),
				WatchedAt:     parseJellyfinLastPlayedDate(item.UserData, now),
			}
			if idx, dup := grp.IndexBySE[se]; dup {
				summary.EpisodesSkipped++
				existingEp := grp.Episodes[idx]
				if existingEp.Name == "" && epData.Name != "" {
					existingEp.Name = epData.Name
				}
				if existingEp.AirDate == "" && epData.AirDate != "" {
					existingEp.AirDate = epData.AirDate
				}
				if epData.WatchedAt.After(existingEp.WatchedAt) {
					existingEp.WatchedAt = epData.WatchedAt
				}
				grp.Episodes[idx] = existingEp
				continue
			}
			grp.IndexBySE[se] = len(grp.Episodes)
			grp.Episodes = append(grp.Episodes, epData)
		}
	}

	seriesByID := make(map[string]JellyfinLibraryItem)
	if len(seriesOrder) > 0 {
		seriesItems, err := s.fetchItemsWithConfig(ctx, "Series", "ProviderIds", false)
		if err != nil {
			return summary, fmt.Errorf("jellyfin watched catchup: fetch series: %w", err)
		}
		for _, si := range seriesItems {
			if !strings.EqualFold(si.Type, "Series") {
				continue
			}
			if sid := strings.TrimSpace(si.ID); sid != "" {
				seriesByID[sid] = si
			}
		}
	}

	readTitles := s.titles
	if readTitles == nil {
		readTitles = repository.NewTitleRepository(s.db)
	}

	for _, item := range playedMovies {
		if ctx.Err() != nil {
			return summary, ctx.Err()
		}
		s.catchupWatchedMovie(ctx, readTitles, item, now, &summary)
	}

	for _, key := range seriesOrder {
		if ctx.Err() != nil {
			return summary, ctx.Err()
		}
		s.catchupWatchedSeries(ctx, readTitles, seriesGroups[key], seriesByID, now, &summary)
	}

	return summary, nil
}

func (s *JellyfinSyncService) catchupWatchedMovie(
	ctx context.Context,
	readTitles *repository.TitleRepository,
	item JellyfinLibraryItem,
	now time.Time,
	summary *JellyfinWatchedCatchupSummary,
) {
	ids := extractJellyfinProviderIDs(item.ProviderIds)
	externalSourceID := strings.TrimSpace(item.ID)
	name := strings.TrimSpace(item.Name)
	year := clampJellyfinYear(item.ProductionYear)

	if !isIdentifiableJellyfinTitle(model.TitleTypeMovie, name, ids) {
		summary.MoviesSkipped++
		return
	}

	imdbPtr, tmdbPtr, _, extIDPtr := optionalJellyfinIDPointers(ids, externalSourceID)
	titleName := resolveSyncedTitleName(model.TitleTypeMovie, name, ids)
	watchedAt := parseJellyfinLastPlayedDate(item.UserData, now)

	existing, lookupErr := findExistingJellyfinTitle(readTitles, model.TitleTypeMovie, imdbPtr, tmdbPtr, nil, extIDPtr, name, year)
	if lookupErr != nil {
		summary.Errors++
		s.log.Error("failed to lookup movie during Jellyfin watched catchup", "name", titleName, "jellyfinID", externalSourceID, "err", lookupErr)
		return
	}

	if existing != nil && existing.Status == model.TitleStatusCompleted {
		summary.MoviesSkipped++
		return
	}

	if s.cfg.DryRun {
		if existing == nil {
			summary.MoviesCreated++
			appendCatchupPreview(summary, JellyfinCatchupPreviewItem{
				Name:   titleName,
				Type:   model.TitleTypeMovie,
				Year:   year,
				Action: "create",
			})
		} else {
			summary.MoviesUpdated++
			displayName := titleName
			if dn := strings.TrimSpace(existing.PrimaryName()); dn != "" {
				displayName = dn
			}
			appendCatchupPreview(summary, JellyfinCatchupPreviewItem{
				Name:   displayName,
				Type:   model.TitleTypeMovie,
				Year:   existing.Year,
				Action: "update",
			})
		}
		return
	}

	var (
		outcome     string
		displayName = titleName
		displayYear = year
	)

	err := database.WithTxContext(ctx, s.db, func(tx *sql.Tx) error {
		txTitles := repository.NewTitleRepository(tx)
		txWriter := repository.NewTitleWriter(tx)
		eventRepo := repository.NewWatchEventRepository(tx)
		eventWriter := repository.NewWatchEventWriter(tx)

		existingInTx, err := findExistingJellyfinTitle(txTitles, model.TitleTypeMovie, imdbPtr, tmdbPtr, nil, extIDPtr, name, year)
		if err != nil {
			return err
		}

		if existingInTx == nil {
			titleID, dup, created, err := createJellyfinTitleInTx(ctx, tx, jellyfinTitleImport{
				TitleType:        model.TitleTypeMovie,
				TitleName:        titleName,
				OriginalName:     name,
				Year:             year,
				IDs:              ids,
				ExternalSourceID: externalSourceID,
				MatchSource:      "jellyfin_sync",
				LookupTVDB:       false,
				Status:           model.TitleStatusCompleted,
			}, now)
			if err != nil {
				return err
			}
			if created {
				if _, err := eventWriter.Create(ctx, &model.WatchEvent{
					TitleID:   titleID,
					Source:    model.WatchEventSourceJellyfin,
					CreatedAt: watchedAt,
				}); err != nil {
					return err
				}
				if err := txWriter.WatchStatsRecalc(ctx, titleID); err != nil {
					return err
				}
				outcome = "create"
				return nil
			}
			existingInTx = dup
		}

		if existingInTx.Status == model.TitleStatusCompleted {
			outcome = "skip"
			return nil
		}

		if dn := strings.TrimSpace(existingInTx.PrimaryName()); dn != "" {
			displayName = dn
		}
		displayYear = existingInTx.Year

		completedStatus := model.TitleStatusCompleted
		if err := txWriter.Update(ctx, existingInTx.ID, repository.TitleUpdate{Status: &completedStatus}); err != nil {
			return err
		}
		if existingInTx.DownloadedAt == nil {
			if err := txWriter.MarkDownloaded(ctx, existingInTx.ID, now); err != nil {
				return err
			}
		}

		evCount, err := eventRepo.CountByTitleID(existingInTx.ID)
		if err != nil {
			return err
		}
		if evCount == 0 {
			if _, err := eventWriter.Create(ctx, &model.WatchEvent{
				TitleID:   existingInTx.ID,
				Source:    model.WatchEventSourceJellyfin,
				CreatedAt: watchedAt,
			}); err != nil {
				return err
			}
		}

		if err := txWriter.WatchStatsRecalc(ctx, existingInTx.ID); err != nil {
			return err
		}
		outcome = "update"
		return nil
	})
	if err != nil {
		summary.Errors++
		s.log.Error("failed to catch up watched movie from Jellyfin", "name", titleName, "jellyfinID", externalSourceID, "err", err)
		return
	}

	switch outcome {
	case "create":
		summary.MoviesCreated++
		appendCatchupPreview(summary, JellyfinCatchupPreviewItem{
			Name:   displayName,
			Type:   model.TitleTypeMovie,
			Year:   displayYear,
			Action: "create",
		})
	case "update":
		summary.MoviesUpdated++
		appendCatchupPreview(summary, JellyfinCatchupPreviewItem{
			Name:   displayName,
			Type:   model.TitleTypeMovie,
			Year:   displayYear,
			Action: "update",
		})
	default:
		summary.MoviesSkipped++
	}
}

func (s *JellyfinSyncService) catchupWatchedSeries(
	ctx context.Context,
	readTitles *repository.TitleRepository,
	grp *jfSeriesCatchupGroup,
	seriesByID map[string]JellyfinLibraryItem,
	now time.Time,
	summary *JellyfinWatchedCatchupSummary,
) {
	if grp == nil || len(grp.Episodes) == 0 {
		return
	}

	var (
		seriesName       = grp.SeriesName
		year             int
		ids              ExternalIDs
		externalSourceID = grp.SeriesID
	)
	if parent, ok := seriesByID[grp.SeriesID]; ok {
		if pn := strings.TrimSpace(parent.Name); pn != "" {
			seriesName = pn
		}
		year = clampJellyfinYear(parent.ProductionYear)
		ids = extractJellyfinProviderIDs(parent.ProviderIds)
		if pid := strings.TrimSpace(parent.ID); pid != "" {
			externalSourceID = pid
		}
	}

	if !isIdentifiableJellyfinTitle(model.TitleTypeSeries, seriesName, ids) {
		summary.EpisodesSkipped += len(grp.Episodes)
		return
	}

	imdbPtr, tmdbPtr, tvdbPtr, extIDPtr := optionalJellyfinIDPointers(ids, externalSourceID)
	titleName := resolveSyncedTitleName(model.TitleTypeSeries, seriesName, ids)

	existing, lookupErr := findExistingJellyfinTitle(readTitles, model.TitleTypeSeries, imdbPtr, tmdbPtr, tvdbPtr, extIDPtr, seriesName, year)
	if lookupErr != nil {
		summary.Errors++
		s.log.Error("failed to lookup series during Jellyfin watched catchup", "name", titleName, "jellyfinID", externalSourceID, "err", lookupErr)
		return
	}

	toMark, alreadyWatched, needsMeta := analyzeSeriesCatchupEpisodes(existing, grp.Episodes)
	if s.cfg.DryRun {
		if existing == nil {
			summary.SeriesCreated++
		}
		summary.EpisodesMarked += toMark
		summary.EpisodesSkipped += alreadyWatched
		if toMark > 0 {
			action := "create"
			displayName := titleName
			displayYear := year
			if existing != nil {
				action = "update"
				displayYear = existing.Year
				if dn := strings.TrimSpace(existing.PrimaryName()); dn != "" {
					displayName = dn
				}
			}
			appendCatchupPreview(summary, JellyfinCatchupPreviewItem{
				Name:          displayName,
				Type:          model.TitleTypeSeries,
				Year:          displayYear,
				Action:        action,
				EpisodesCount: toMark,
			})
		}
		return
	}

	if existing != nil && toMark == 0 && !needsMeta {
		summary.EpisodesSkipped += alreadyWatched
		return
	}

	sortedEpisodes := make([]jfCatchupEpisode, len(grp.Episodes))
	copy(sortedEpisodes, grp.Episodes)
	sort.Slice(sortedEpisodes, func(i, j int) bool {
		if sortedEpisodes[i].SeasonNumber != sortedEpisodes[j].SeasonNumber {
			return sortedEpisodes[i].SeasonNumber < sortedEpisodes[j].SeasonNumber
		}
		return sortedEpisodes[i].EpisodeNumber < sortedEpisodes[j].EpisodeNumber
	})

	var (
		createdSeries bool
		markedInTx    int
		skippedInTx   int
		displayName   = titleName
		displayYear   = year
	)

	err := database.WithTxContext(ctx, s.db, func(tx *sql.Tx) error {
		txTitles := repository.NewTitleRepository(tx)
		txWriter := repository.NewTitleWriter(tx)
		seasonWriter := repository.NewSeasonWriter(tx)
		epWriter := repository.NewEpisodeWriter(tx)
		eventRepo := repository.NewWatchEventRepository(tx)
		eventWriter := repository.NewWatchEventWriter(tx)

		existingInTx, err := findExistingJellyfinTitle(txTitles, model.TitleTypeSeries, imdbPtr, tmdbPtr, tvdbPtr, extIDPtr, seriesName, year)
		if err != nil {
			return err
		}

		var (
			titleID      int64
			isAnime      bool
			titleStatus  model.TitleStatus
			seriesStatus *model.SeriesStatus
		)

		if existingInTx == nil {
			createdID, dup, created, err := createJellyfinTitleInTx(ctx, tx, jellyfinTitleImport{
				TitleType:        model.TitleTypeSeries,
				TitleName:        titleName,
				OriginalName:     seriesName,
				Year:             year,
				IDs:              ids,
				ExternalSourceID: externalSourceID,
				MatchSource:      "jellyfin_sync",
				LookupTVDB:       true,
				Status:           model.TitleStatusWatching,
			}, now)
			if err != nil {
				return err
			}
			if created {
				titleID = createdID
				createdSeries = true
				titleStatus = model.TitleStatusWatching
			} else {
				existingInTx = dup
			}
		}

		if existingInTx != nil {
			titleID = existingInTx.ID
			isAnime = existingInTx.IsAnime
			titleStatus = existingInTx.Status
			seriesStatus = existingInTx.SeriesStatus
			if dn := strings.TrimSpace(existingInTx.PrimaryName()); dn != "" {
				displayName = dn
			}
			displayYear = existingInTx.Year
		}

		seasonCache := make(map[int]*model.Season)
		touchedSeasons := make(map[int64]struct{})
		var touchedSeasonOrder []int64

		for _, jfEp := range sortedEpisodes {
			season, ok := seasonCache[jfEp.SeasonNumber]
			if !ok {
				season, err = seasonWriter.GetOrCreate(ctx, titleID, jfEp.SeasonNumber)
				if err != nil {
					return err
				}
				seasonCache[jfEp.SeasonNumber] = season
			}

			ep, err := epWriter.GetOrCreate(ctx, season.ID, jfEp.EpisodeNumber)
			if err != nil {
				return err
			}

			var fillName, fillAirDate string
			if (ep.Name == nil || strings.TrimSpace(*ep.Name) == "") && jfEp.Name != "" {
				fillName = jfEp.Name
			}
			if (ep.AirDate == nil || strings.TrimSpace(*ep.AirDate) == "") && jfEp.AirDate != "" {
				fillAirDate = jfEp.AirDate
			}
			if fillName != "" || fillAirDate != "" {
				if err := epWriter.UpdateMetadata(ctx, ep.ID, fillName, fillAirDate); err != nil {
					return err
				}
			}

			if ep.Watched {
				skippedInTx++
				continue
			}

			if err := epWriter.MarkWatched(ctx, ep.ID, jfEp.WatchedAt); err != nil {
				return err
			}

			evCount, _, _, err := eventRepo.SummarizeByEpisodeID(ctx, ep.ID)
			if err != nil {
				return err
			}
			if evCount == 0 {
				if _, err := eventWriter.Create(ctx, &model.WatchEvent{
					TitleID:   titleID,
					EpisodeID: &ep.ID,
					Source:    model.WatchEventSourceJellyfin,
					CreatedAt: jfEp.WatchedAt,
				}); err != nil {
					return err
				}
			}

			markedInTx++
			if _, seen := touchedSeasons[season.ID]; !seen {
				touchedSeasons[season.ID] = struct{}{}
				touchedSeasonOrder = append(touchedSeasonOrder, season.ID)
			}
		}

		if markedInTx > 0 {
			if err := txWriter.WatchStatsRecalc(ctx, titleID); err != nil {
				return err
			}

			if titleStatus != model.TitleStatusDropped && titleStatus != model.TitleStatusCompleted {
				var nextStatus *model.TitleStatus
				isEndedOrCancelled := seriesStatus != nil &&
					(*seriesStatus == model.SeriesStatusEnded || *seriesStatus == model.SeriesStatusCancelled)
				if isEndedOrCancelled {
					hasUnwatched, err := txTitles.HasUnwatchedEpisodes(titleID)
					if err != nil {
						return err
					}
					if !hasUnwatched {
						completed := model.TitleStatusCompleted
						nextStatus = &completed
					}
				}
				if nextStatus == nil && titleStatus == model.TitleStatusPlanToWatch {
					watching := model.TitleStatusWatching
					nextStatus = &watching
				}
				if nextStatus != nil {
					if err := txWriter.Update(ctx, titleID, repository.TitleUpdate{Status: nextStatus}); err != nil {
						return err
					}
				}
			}

			if isAnime {
				for _, seasonID := range touchedSeasonOrder {
					EnqueueAniListSeasonPush(ctx, tx, seasonID)
				}
			}
		}

		return nil
	})
	if err != nil {
		summary.Errors++
		s.log.Error("failed to catch up watched series from Jellyfin", "name", titleName, "jellyfinID", externalSourceID, "err", err)
		return
	}

	if createdSeries {
		summary.SeriesCreated++
	}
	summary.EpisodesMarked += markedInTx
	summary.EpisodesSkipped += skippedInTx
	if markedInTx > 0 {
		action := "update"
		if createdSeries {
			action = "create"
		}
		appendCatchupPreview(summary, JellyfinCatchupPreviewItem{
			Name:          displayName,
			Type:          model.TitleTypeSeries,
			Year:          displayYear,
			Action:        action,
			EpisodesCount: markedInTx,
		})
	}
}

func analyzeSeriesCatchupEpisodes(existing *model.Title, episodes []jfCatchupEpisode) (toMark, alreadyWatched int, needsMeta bool) {
	if existing == nil {
		return len(episodes), 0, false
	}
	existingEps := make(map[[2]int]model.Episode)
	for _, season := range existing.Seasons {
		for _, ep := range season.Episodes {
			existingEps[[2]int{season.SeasonNumber, ep.Episode}] = ep
		}
	}
	for _, jfEp := range episodes {
		ex, ok := existingEps[[2]int{jfEp.SeasonNumber, jfEp.EpisodeNumber}]
		if ok && ex.Watched {
			alreadyWatched++
			if ((ex.Name == nil || strings.TrimSpace(*ex.Name) == "") && jfEp.Name != "") ||
				((ex.AirDate == nil || strings.TrimSpace(*ex.AirDate) == "") && jfEp.AirDate != "") {
				needsMeta = true
			}
			continue
		}
		toMark++
	}
	return toMark, alreadyWatched, needsMeta
}

func appendCatchupPreview(summary *JellyfinWatchedCatchupSummary, item JellyfinCatchupPreviewItem) {
	if summary == nil || len(summary.PreviewItems) >= maxJellyfinCatchupPreviewItems {
		return
	}
	summary.PreviewItems = append(summary.PreviewItems, item)
}

func parseJellyfinLastPlayedDate(userData *JellyfinUserData, fallback time.Time) time.Time {
	if userData == nil {
		return fallback
	}
	raw := strings.TrimSpace(userData.LastPlayedDate)
	if raw == "" {
		return fallback
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
		"2006-01-02",
	} {
		if t, err := time.Parse(layout, raw); err == nil {
			utc := t.UTC()
			if !utc.IsZero() && utc.Year() >= 1900 {
				return utc
			}
		}
	}
	return fallback
}

func parseJellyfinAirDate(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	for _, layout := range []string{
		"2006-01-02",
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
	} {
		if t, err := time.Parse(layout, trimmed); err == nil {
			utc := t.UTC()
			if !utc.IsZero() && utc.Year() >= 1900 {
				return utc.Format("2006-01-02")
			}
		}
	}
	return ""
}

func extractJellyfinProviderIDs(providerIDs map[string]string) ExternalIDs {
	var ids ExternalIDs
	if imdb := strings.ToLower(getJellyfinProvider(providerIDs, "Imdb")); imdb != "" {
		ids.IMDB = imdb
	}
	if tmdbStr := getJellyfinProvider(providerIDs, "Tmdb"); tmdbStr != "" {
		if v, err := strconv.ParseInt(tmdbStr, 10, 64); err == nil && v > 0 {
			ids.TMDB = v
		}
	}
	if tvdbStr := getJellyfinProvider(providerIDs, "Tvdb"); tvdbStr != "" {
		if v, err := strconv.ParseInt(tvdbStr, 10, 64); err == nil && v > 0 {
			ids.TVDB = v
		}
	}
	return ids
}

func clampJellyfinYear(year int) int {
	if year < 0 || year > 2100 {
		return 0
	}
	return year
}

func resolveSyncedTitleName(titleType model.TitleType, name string, ids ExternalIDs) string {
	if titleType == model.TitleTypeSeries {
		return resolveJellyfinItemAddedName(name, ids)
	}
	return resolveSyncedMovieName(name, ids)
}

func resolveSyncedMovieName(name string, ids ExternalIDs) string {
	if name != "" {
		return name
	}
	switch {
	case ids.IMDB != "":
		return ids.IMDB
	case ids.TMDB > 0:
		return fmt.Sprintf("TMDB %d", ids.TMDB)
	default:
		return ""
	}
}
