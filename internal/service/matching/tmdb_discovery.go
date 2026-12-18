package matching

import (
	"context"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strings"

	"github.com/Soviann/trackarr/internal/model"
)

// RateLimiter paces outbound TMDB discovery requests. *service.APILimiter
// satisfies this interface structurally without introducing a package cycle.
type RateLimiter interface {
	Wait(ctx context.Context) error
}

// TMDBDiscoveryItem represents a normalized movie or TV series returned by
// TMDB recommendation, similar, or trending discovery endpoints.
type TMDBDiscoveryItem struct {
	TMDBID        int64           `json:"tmdb_id"`
	MediaType     string          `json:"media_type"` // "movie" or "tv"
	Type          model.TitleType `json:"type"`       // "movie" or "series"
	Title         string          `json:"title"`
	OriginalTitle string          `json:"original_title,omitempty"`
	ReleaseDate   string          `json:"release_date,omitempty"`
	Year          int             `json:"year"`
	CoverURL      *string         `json:"cover_url"`
	Overview      string          `json:"overview,omitempty"`
	VoteAverage   float64         `json:"vote_average"`
	Popularity    float64         `json:"popularity"`
	GenreIDs      []int           `json:"genre_ids,omitempty"`
	OriginCountry []string        `json:"origin_country,omitempty"`
	IsAnime       bool            `json:"is_anime"`
}

type tmdbDiscoveryRawItem struct {
	ID            int64    `json:"id"`
	MediaType     string   `json:"media_type"`
	Title         string   `json:"title"`
	OriginalTitle string   `json:"original_title"`
	Name          string   `json:"name"`
	OriginalName  string   `json:"original_name"`
	ReleaseDate   string   `json:"release_date"`
	FirstAirDate  string   `json:"first_air_date"`
	PosterPath    *string  `json:"poster_path"`
	Overview      string   `json:"overview"`
	VoteAverage   float64  `json:"vote_average"`
	Popularity    float64  `json:"popularity"`
	GenreIDs      []int    `json:"genre_ids"`
	OriginCountry []string `json:"origin_country"`
}

type tmdbDiscoveryResponse struct {
	Results []tmdbDiscoveryRawItem `json:"results"`
}

type discoveryDedupeKey struct {
	mediaType string
	tmdbID    int64
}

// GetRecommendations fetches TMDB recommendations for a movie or TV series,
// automatically falling back to /similar when /recommendations returns no valid items.
func (c *TMDBClient) GetRecommendations(ctx context.Context, mediaType string, tmdbID int64, language string) ([]TMDBDiscoveryItem, error) {
	return c.GetRecommendationsWithLimiter(ctx, mediaType, tmdbID, language, nil)
}

// GetRecommendationsWithLimiter fetches TMDB recommendations using the provided
// rate limiter (or the client's attached limiter when nil) without mutating c.
func (c *TMDBClient) GetRecommendationsWithLimiter(ctx context.Context, mediaType string, tmdbID int64, language string, limiter RateLimiter) ([]TMDBDiscoveryItem, error) {
	if c == nil {
		return nil, fmt.Errorf("tmdb client not configured")
	}
	if tmdbID <= 0 {
		return nil, fmt.Errorf("invalid tmdb id: %d", tmdbID)
	}
	normalizedType, err := normalizeDiscoveryMediaType(mediaType)
	if err != nil {
		return nil, err
	}

	lim := effectiveLimiter(c, limiter)
	mappedLang := MapTMDBLanguage(language)

	recPath := fmt.Sprintf("/%s/%d/recommendations", normalizedType, tmdbID)
	items, err := c.fetchDiscoveryList(ctx, recPath, normalizedType, mappedLang, lim)
	if err != nil {
		return nil, fmt.Errorf("tmdb recommendations %s/%d: %w", normalizedType, tmdbID, err)
	}
	if len(items) > 0 {
		return items, nil
	}

	simPath := fmt.Sprintf("/%s/%d/similar", normalizedType, tmdbID)
	similar, err := c.fetchDiscoveryList(ctx, simPath, normalizedType, mappedLang, lim)
	if err != nil {
		return nil, fmt.Errorf("tmdb similar fallback %s/%d: %w", normalizedType, tmdbID, err)
	}
	return similar, nil
}

// GetTrending fetches TMDB weekly trending titles for all, movie, tv/series, or anime.
func (c *TMDBClient) GetTrending(ctx context.Context, mediaType string, language string) ([]TMDBDiscoveryItem, error) {
	return c.GetTrendingWithLimiter(ctx, mediaType, language, nil)
}

// GetTrendingWithLimiter fetches TMDB weekly trending titles using the provided
// rate limiter (or the client's attached limiter when nil) without mutating c.
func (c *TMDBClient) GetTrendingWithLimiter(ctx context.Context, mediaType string, language string, limiter RateLimiter) ([]TMDBDiscoveryItem, error) {
	if c == nil {
		return nil, fmt.Errorf("tmdb client not configured")
	}
	normalizedType, err := normalizeTrendingMediaType(mediaType)
	if err != nil {
		return nil, err
	}

	lim := effectiveLimiter(c, limiter)
	mappedLang := MapTMDBLanguage(language)

	switch normalizedType {
	case "movie":
		items, err := c.fetchDiscoveryList(ctx, "/trending/movie/week", "movie", mappedLang, lim)
		if err != nil {
			return nil, fmt.Errorf("tmdb trending movie: %w", err)
		}
		return items, nil
	case "tv":
		items, err := c.fetchDiscoveryList(ctx, "/trending/tv/week", "tv", mappedLang, lim)
		if err != nil {
			return nil, fmt.Errorf("tmdb trending tv: %w", err)
		}
		return items, nil
	case "anime":
		items, err := c.fetchDiscoveryList(ctx, "/trending/tv/week", "tv", mappedLang, lim)
		if err != nil {
			return nil, fmt.Errorf("tmdb trending anime: %w", err)
		}
		anime := make([]TMDBDiscoveryItem, 0, len(items))
		for _, item := range items {
			if item.IsAnime {
				anime = append(anime, item)
			}
		}
		return anime, nil
	case "all":
		movies, err := c.fetchDiscoveryList(ctx, "/trending/movie/week", "movie", mappedLang, lim)
		if err != nil {
			return nil, fmt.Errorf("tmdb trending all movies: %w", err)
		}
		tvs, err := c.fetchDiscoveryList(ctx, "/trending/tv/week", "tv", mappedLang, lim)
		if err != nil {
			return nil, fmt.Errorf("tmdb trending all tv: %w", err)
		}
		return interleaveDiscoveryItems(movies, tvs), nil
	default:
		return nil, fmt.Errorf("unsupported trending media type %q", mediaType)
	}
}

func (c *TMDBClient) fetchDiscoveryList(ctx context.Context, path, defaultMediaType, mappedLang string, limiter RateLimiter) ([]TMDBDiscoveryItem, error) {
	if err := waitRateLimiter(ctx, limiter); err != nil {
		return nil, err
	}

	params := url.Values{
		"language": {mappedLang},
	}
	var resp tmdbDiscoveryResponse
	if err := c.get(ctx, path, params, &resp); err != nil {
		return nil, err
	}

	return mapDiscoveryItems(resp.Results, defaultMediaType), nil
}

func mapDiscoveryItems(raw []tmdbDiscoveryRawItem, defaultMediaType string) []TMDBDiscoveryItem {
	items := make([]TMDBDiscoveryItem, 0, len(raw))
	seen := make(map[discoveryDedupeKey]bool, len(raw))

	for i := range raw {
		entry := &raw[i]
		if entry.ID <= 0 {
			continue
		}

		mt := strings.ToLower(strings.TrimSpace(entry.MediaType))
		if mt == "" {
			mt = defaultMediaType
		}
		if mt != "movie" && mt != "tv" {
			continue
		}

		title, originalTitle, releaseDate := resolveDiscoveryFields(entry, mt)
		if title == "" {
			continue
		}

		key := discoveryDedupeKey{mediaType: mt, tmdbID: entry.ID}
		if seen[key] {
			continue
		}
		seen[key] = true

		titleType := model.TitleTypeMovie
		isAnime := false
		if mt == "tv" {
			titleType = model.TitleTypeSeries
			isAnime = (TMDBSearchResult{
				OriginCountry: entry.OriginCountry,
				GenreIDs:      entry.GenreIDs,
			}).IsJapaneseAnimeSeries()
		}

		items = append(items, TMDBDiscoveryItem{
			TMDBID:        entry.ID,
			MediaType:     mt,
			Type:          titleType,
			Title:         title,
			OriginalTitle: originalTitle,
			ReleaseDate:   releaseDate,
			Year:          parseCreditYear(releaseDate),
			CoverURL:      formatTMDBImageURL(entry.PosterPath),
			Overview:      strings.TrimSpace(entry.Overview),
			VoteAverage:   entry.VoteAverage,
			Popularity:    entry.Popularity,
			GenreIDs:      slices.Clone(entry.GenreIDs),
			OriginCountry: slices.Clone(entry.OriginCountry),
			IsAnime:       isAnime,
		})
	}

	return items
}

func interleaveDiscoveryItems(movies, tvs []TMDBDiscoveryItem) []TMDBDiscoveryItem {
	out := make([]TMDBDiscoveryItem, 0, len(movies)+len(tvs))
	seen := make(map[discoveryDedupeKey]bool, len(movies)+len(tvs))
	maxLen := max(len(movies), len(tvs))

	appendIfNew := func(item TMDBDiscoveryItem) {
		key := discoveryDedupeKey{mediaType: item.MediaType, tmdbID: item.TMDBID}
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, item)
	}

	for i := range maxLen {
		if i < len(movies) {
			appendIfNew(movies[i])
		}
		if i < len(tvs) {
			appendIfNew(tvs[i])
		}
	}

	return out
}

func resolveDiscoveryFields(item *tmdbDiscoveryRawItem, mediaType string) (title, originalTitle, releaseDate string) {
	if mediaType == "tv" {
		title = firstNonEmptyTrimmed(item.Name, item.Title)
		originalTitle = firstNonEmptyTrimmed(item.OriginalName, item.OriginalTitle)
		releaseDate = firstNonEmptyTrimmed(item.FirstAirDate, item.ReleaseDate)
		return title, originalTitle, releaseDate
	}
	title = firstNonEmptyTrimmed(item.Title, item.Name)
	originalTitle = firstNonEmptyTrimmed(item.OriginalTitle, item.OriginalName)
	releaseDate = firstNonEmptyTrimmed(item.ReleaseDate, item.FirstAirDate)
	return title, originalTitle, releaseDate
}

func normalizeDiscoveryMediaType(mediaType string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "movie":
		return "movie", nil
	case "tv", "series":
		return "tv", nil
	default:
		return "", fmt.Errorf("unsupported discovery media type %q", mediaType)
	}
}

func normalizeTrendingMediaType(mediaType string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "all":
		return "all", nil
	case "movie":
		return "movie", nil
	case "tv", "series":
		return "tv", nil
	case "anime":
		return "anime", nil
	default:
		return "", fmt.Errorf("unsupported trending media type %q", mediaType)
	}
}

func effectiveLimiter(c *TMDBClient, override RateLimiter) RateLimiter {
	if !isNilRateLimiter(override) {
		return override
	}
	return c.rateLimiter()
}

func waitRateLimiter(ctx context.Context, limiter RateLimiter) error {
	if isNilRateLimiter(limiter) {
		return nil
	}
	if err := limiter.Wait(ctx); err != nil {
		return fmt.Errorf("tmdb rate limiter: %w", err)
	}
	return nil
}

func isNilRateLimiter(l RateLimiter) bool {
	if l == nil {
		return true
	}
	v := reflect.ValueOf(l)
	switch v.Kind() {
	case reflect.Ptr, reflect.Interface, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan:
		return v.IsNil()
	default:
		return false
	}
}
