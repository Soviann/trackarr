package handler

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/Soviann/trackarr/internal/cache"
	"github.com/Soviann/trackarr/internal/handler/httputil"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service/matching"
)

const (
	recommendationsTMDBCacheTTL = 6 * time.Hour
	trendingTMDBCacheTTL        = 1 * time.Hour
	discoveryTMDBTimeout        = 15 * time.Second
)

// DiscoveryItemDTO represents a TMDB recommendation or trending item reconciled
// live against the user's local library.
type DiscoveryItemDTO struct {
	TMDBID        int64              `json:"tmdb_id"`
	MediaType     string             `json:"media_type"`
	Type          model.TitleType    `json:"type"`
	Title         string             `json:"title"`
	OriginalTitle string             `json:"original_title,omitempty"`
	ReleaseDate   string             `json:"release_date,omitempty"`
	Year          int                `json:"year"`
	CoverURL      *string            `json:"cover_url"`
	Overview      string             `json:"overview,omitempty"`
	VoteAverage   float64            `json:"vote_average"`
	Popularity    float64            `json:"popularity"`
	IsAnime       bool               `json:"is_anime"`
	InLibrary     bool               `json:"in_library"`
	LocalTitleID  *int64             `json:"local_title_id,omitempty"`
	Status        *model.TitleStatus `json:"status,omitempty"`
	MyRating      *int               `json:"my_rating,omitempty"`
	IMDBID        *string            `json:"imdb_id,omitempty"`
	RadarrID      *int64             `json:"radarr_id,omitempty"`
	SonarrID      *int64             `json:"sonarr_id,omitempty"`
}

// DiscoverHandler serves TMDB recommendations and weekly trending endpoints.
type DiscoverHandler struct {
	titles      *repository.TitleRepository
	settings    *repository.SettingRepository
	pipeline    *matching.Pipeline
	limiter     matching.RateLimiter
	defaultLang string
	cache       *cache.Cache
}

// NewDiscoverHandler creates a DiscoverHandler backed by readDB repositories and
// dynamic pipeline access so TMDB hot-reloads take effect without re-wiring.
func NewDiscoverHandler(
	titles *repository.TitleRepository,
	settings *repository.SettingRepository,
	pipeline *matching.Pipeline,
	limiter matching.RateLimiter,
	defaultLang string,
	c ...*cache.Cache,
) *DiscoverHandler {
	h := &DiscoverHandler{
		titles:      titles,
		settings:    settings,
		pipeline:    pipeline,
		limiter:     sanitizeRateLimiter(limiter),
		defaultLang: defaultLang,
	}
	if len(c) > 0 {
		h.cache = c[0]
	}
	return h
}

// SetCache injects the in-memory read cache.
func (h *DiscoverHandler) SetCache(c *cache.Cache) {
	if h != nil {
		h.cache = c
	}
}

// SetRateLimiter injects an optional rate limiter for outbound TMDB requests.
func (h *DiscoverHandler) SetRateLimiter(l matching.RateLimiter) {
	if h != nil {
		h.limiter = sanitizeRateLimiter(l)
	}
}

// GetRecommendations handles GET /api/titles/{id}/recommendations.
func (h *DiscoverHandler) GetRecommendations(w http.ResponseWriter, r *http.Request) error {
	id, err := httputil.ParseIDParam(r, "id")
	if err != nil || id <= 0 {
		return httputil.BadRequest("Invalid title ID")
	}

	title, err := h.titles.GetByID(id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return httputil.NotFound("Title not found")
		}
		return httputil.InternalError("Failed to load title", err)
	}

	if title.TMDBID == nil || *title.TMDBID <= 0 {
		httputil.WriteJSON(w, http.StatusOK, []DiscoveryItemDTO{})
		return nil
	}

	mediaType, ok := discoveryMediaTypeForTitle(title.Type)
	if !ok {
		httputil.WriteJSON(w, http.StatusOK, []DiscoveryItemDTO{})
		return nil
	}

	tmdbClient := h.tmdbClient()
	if tmdbClient == nil {
		httputil.WriteJSON(w, http.StatusOK, []DiscoveryItemDTO{})
		return nil
	}

	lang := h.resolveMetadataLanguage()
	cacheKey := fmt.Sprintf("tmdb:recommendations:%s:%d:%s", mediaType, *title.TMDBID, strings.ToLower(lang))

	items := h.getCachedDiscoveryItems(cacheKey)
	if items == nil {
		tmdbCtx, cancel := context.WithTimeout(r.Context(), discoveryTMDBTimeout)
		defer cancel()

		fetched, fetchErr := tmdbClient.GetRecommendationsWithLimiter(tmdbCtx, mediaType, *title.TMDBID, lang, h.limiter)
		if fetchErr != nil {
			log.Printf("discover recommendations (%s/%d): %v", mediaType, *title.TMDBID, fetchErr)
			httputil.WriteJSON(w, http.StatusOK, []DiscoveryItemDTO{})
			return nil
		}
		if fetched == nil {
			fetched = []matching.TMDBDiscoveryItem{}
		}
		items = fetched
		// Cache upstream TMDB items without TagTitles so local library mutations
		// never evict upstream discovery caches; live DB reconciliation runs per request.
		if h.cache != nil {
			h.cache.SetWithTTL(cacheKey, items, recommendationsTMDBCacheTTL)
		}
	}

	filtered := make([]matching.TMDBDiscoveryItem, 0, len(items))
	for _, item := range items {
		if item.Type == title.Type && item.TMDBID == *title.TMDBID {
			continue
		}
		filtered = append(filtered, item)
	}

	dtos, err := h.reconcileItems(r.Context(), filtered)
	if err != nil {
		return err
	}

	httputil.WriteJSON(w, http.StatusOK, dtos)
	return nil
}

// GetTrending handles GET /api/discover/trending.
func (h *DiscoverHandler) GetTrending(w http.ResponseWriter, r *http.Request) error {
	trendingType := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("type")))
	if trendingType == "" {
		trendingType = "all"
	}
	switch trendingType {
	case "all", "movie", "series", "anime":
	default:
		return httputil.BadRequest("type must be one of all, movie, series, anime")
	}

	tmdbClient := h.tmdbClient()
	if tmdbClient == nil {
		httputil.WriteJSON(w, http.StatusOK, []DiscoveryItemDTO{})
		return nil
	}

	lang := h.resolveMetadataLanguage()
	cacheKey := fmt.Sprintf("tmdb:trending:%s:%s", trendingType, strings.ToLower(lang))

	items := h.getCachedDiscoveryItems(cacheKey)
	if items == nil {
		tmdbCtx, cancel := context.WithTimeout(r.Context(), discoveryTMDBTimeout)
		defer cancel()

		fetched, fetchErr := tmdbClient.GetTrendingWithLimiter(tmdbCtx, trendingType, lang, h.limiter)
		if fetchErr != nil {
			log.Printf("discover trending (%s): %v", trendingType, fetchErr)
			httputil.WriteJSON(w, http.StatusOK, []DiscoveryItemDTO{})
			return nil
		}
		if fetched == nil {
			fetched = []matching.TMDBDiscoveryItem{}
		}
		items = fetched
		// Cache upstream TMDB items without TagTitles so local library mutations
		// never evict upstream trending caches; live DB reconciliation runs per request.
		if h.cache != nil {
			h.cache.SetWithTTL(cacheKey, items, trendingTMDBCacheTTL)
		}
	}

	dtos, err := h.reconcileItems(r.Context(), items)
	if err != nil {
		return err
	}

	httputil.WriteJSON(w, http.StatusOK, dtos)
	return nil
}

type discoveryTMDBKey struct {
	titleType model.TitleType
	tmdbID    int64
}

func (h *DiscoverHandler) reconcileItems(ctx context.Context, items []matching.TMDBDiscoveryItem) ([]DiscoveryItemDTO, error) {
	if len(items) == 0 {
		return []DiscoveryItemDTO{}, nil
	}

	seenID := make(map[int64]bool, len(items))
	tmdbIDs := make([]int64, 0, len(items))
	for _, item := range items {
		if item.TMDBID > 0 && !seenID[item.TMDBID] {
			seenID[item.TMDBID] = true
			tmdbIDs = append(tmdbIDs, item.TMDBID)
		}
	}

	byKey := make(map[discoveryTMDBKey]model.Title)
	if len(tmdbIDs) > 0 {
		matched, err := h.titles.ListByTMDBIDs(ctx, tmdbIDs)
		if err != nil {
			return nil, httputil.InternalError("Failed to load library titles", err)
		}
		byKey = make(map[discoveryTMDBKey]model.Title, len(matched))
		for _, t := range matched {
			if t.TMDBID == nil || *t.TMDBID <= 0 {
				continue
			}
			key := discoveryTMDBKey{titleType: t.Type, tmdbID: *t.TMDBID}
			if _, exists := byKey[key]; !exists {
				byKey[key] = t
			}
		}
	}

	dtos := make([]DiscoveryItemDTO, 0, len(items))
	for _, item := range items {
		dto := DiscoveryItemDTO{
			TMDBID:        item.TMDBID,
			MediaType:     item.MediaType,
			Type:          item.Type,
			Title:         item.Title,
			OriginalTitle: item.OriginalTitle,
			ReleaseDate:   item.ReleaseDate,
			Year:          item.Year,
			CoverURL:      item.CoverURL,
			Overview:      item.Overview,
			VoteAverage:   item.VoteAverage,
			Popularity:    item.Popularity,
			IsAnime:       item.IsAnime,
		}
		if local, ok := byKey[discoveryTMDBKey{titleType: item.Type, tmdbID: item.TMDBID}]; ok {
			dto.InLibrary = true
			localID := local.ID
			status := local.Status
			dto.LocalTitleID = &localID
			dto.Status = &status
			if local.MyRating != nil {
				rating := *local.MyRating
				dto.MyRating = &rating
			}
			if local.IMDBID != nil && *local.IMDBID != "" {
				imdbID := *local.IMDBID
				dto.IMDBID = &imdbID
			}
			if local.RadarrID != nil {
				radarrID := *local.RadarrID
				dto.RadarrID = &radarrID
			}
			if local.SonarrID != nil {
				sonarrID := *local.SonarrID
				dto.SonarrID = &sonarrID
			}
		}
		dtos = append(dtos, dto)
	}

	return dtos, nil
}

func (h *DiscoverHandler) tmdbClient() *matching.TMDBClient {
	if h == nil || h.pipeline == nil {
		return nil
	}
	return h.pipeline.TMDB()
}

func (h *DiscoverHandler) getCachedDiscoveryItems(cacheKey string) []matching.TMDBDiscoveryItem {
	if h.cache == nil {
		return nil
	}
	val, ok := h.cache.Get(cacheKey)
	if !ok {
		return nil
	}
	cached, ok := val.([]matching.TMDBDiscoveryItem)
	if !ok || cached == nil {
		return nil
	}
	return cached
}

func (h *DiscoverHandler) resolveMetadataLanguage() string {
	lang := strings.TrimSpace(h.defaultLang)
	if h.settings != nil {
		if val, err := h.settings.Get(repository.SettingKeyMetadataLanguage); err == nil && strings.TrimSpace(val) != "" {
			lang = strings.TrimSpace(val)
		}
	}
	if lang == "" {
		return "fr"
	}
	return lang
}

func discoveryMediaTypeForTitle(titleType model.TitleType) (string, bool) {
	switch titleType {
	case model.TitleTypeMovie:
		return "movie", true
	case model.TitleTypeSeries:
		return "tv", true
	default:
		return "", false
	}
}

func sanitizeRateLimiter(l matching.RateLimiter) matching.RateLimiter {
	if l == nil {
		return nil
	}
	v := reflect.ValueOf(l)
	switch v.Kind() {
	case reflect.Ptr, reflect.Interface, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan:
		if v.IsNil() {
			return nil
		}
	}
	return l
}
