package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Soviann/trackarr/internal/cache"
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

// JellyfinSyncService handles synchronizing ratings, unwatched media, and watched catchup with Jellyfin.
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

func isIdentifiableJellyfinTitle(titleType model.TitleType, name string, ids ExternalIDs) bool {
	if name != "" || ids.TMDB > 0 || ids.IMDB != "" {
		return true
	}
	if titleType == model.TitleTypeSeries && ids.TVDB > 0 {
		return true
	}
	return false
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
