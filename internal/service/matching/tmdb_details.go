package matching

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/Soviann/trackarr/internal/model"
)

type TMDBWatchProvider struct {
	ProviderID   int64  `json:"provider_id"`
	ProviderName string `json:"provider_name"`
}

type tmdbWatchProviderCountry struct {
	Flatrate []TMDBWatchProvider `json:"flatrate"`
}

type tmdbWatchProviders struct {
	Results map[string]tmdbWatchProviderCountry `json:"results"`
}

type TMDBGenre struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type TMDBCredits struct {
	Cast []TMDBCastMember `json:"cast"`
	Crew []TMDBCrewMember `json:"crew"`
}

type TMDBCastMember struct {
	Name      string `json:"name"`
	Character string `json:"character"`
	Order     int    `json:"order"`
}

type TMDBCrewMember struct {
	Name       string `json:"name"`
	Job        string `json:"job"`
	Department string `json:"department"`
}

type TMDBCreator struct {
	Name string `json:"name"`
}

type TMDBMovieDetails struct {
	ID                  int64               `json:"id"`
	Title               string              `json:"title"`
	Overview            string              `json:"overview"`
	ReleaseDate         string              `json:"release_date"`
	PosterPath          *string             `json:"poster_path"`
	IMDBID              string              `json:"imdb_id"`
	Genres              []TMDBGenre         `json:"genres"`
	OriginCountry       []string            `json:"origin_country"`
	Runtime             *int                `json:"runtime"`
	VoteAverage         float64             `json:"vote_average"`
	Credits             *TMDBCredits        `json:"credits"`
	WatchProviders      *tmdbWatchProviders `json:"watch/providers"`
	Videos              *tmdbVideosResponse `json:"videos"`
	BelongsToCollection *TMDBCollectionInfo `json:"belongs_to_collection"`
	ExternalIDs         *struct {
		IMDBID string `json:"imdb_id"`
		TVDBID int64  `json:"tvdb_id"`
	} `json:"external_ids"`
}

type TMDBTVDetails struct {
	ID             int64               `json:"id"`
	Name           string              `json:"name"`
	Overview       string              `json:"overview"`
	Status         string              `json:"status"`
	FirstAirDate   string              `json:"first_air_date"`
	PosterPath     *string             `json:"poster_path"`
	Genres         []TMDBGenre         `json:"genres"`
	OriginCountry  []string            `json:"origin_country"`
	EpisodeRunTime []int               `json:"episode_run_time"`
	VoteAverage    float64             `json:"vote_average"`
	CreatedBy      []TMDBCreator       `json:"created_by"`
	Credits        *TMDBCredits        `json:"credits"`
	WatchProviders *tmdbWatchProviders `json:"watch/providers"`
	Videos         *tmdbVideosResponse `json:"videos"`
	Seasons        []struct {
		SeasonNumber int    `json:"season_number"`
		EpisodeCount int    `json:"episode_count"`
		AirDate      string `json:"air_date"`
	} `json:"seasons"`
	ExternalIDs *struct {
		IMDBID string `json:"imdb_id"`
		TVDBID int64  `json:"tvdb_id"`
	} `json:"external_ids"`
	NextEpisodeToAir *struct {
		AirDate       string `json:"air_date"`
		SeasonNumber  int    `json:"season_number"`
		EpisodeNumber int    `json:"episode_number"`
	} `json:"next_episode_to_air"`
}

type TMDBEpisode struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	Overview      string `json:"overview"`
	Runtime       *int   `json:"runtime"`
	EpisodeNumber int    `json:"episode_number"`
	SeasonNumber  int    `json:"season_number"`
	AirDate       string `json:"air_date"`
}

type TMDBVideo struct {
	Key      string `json:"key"`
	Site     string `json:"site"`
	Type     string `json:"type"`
	Official bool   `json:"official"`
	ISO639   string `json:"iso_639_1"`
}

type tmdbVideosResponse struct {
	Results []TMDBVideo `json:"results"`
}

// SelectBestYouTubeTrailer picks the best official YouTube trailer key from TMDB videos,
// preferring preferredLang, then "en", then any YouTube trailer, then any YouTube teaser.
func SelectBestYouTubeTrailer(videos *tmdbVideosResponse, preferredLang string) *string {
	if videos == nil || len(videos.Results) == 0 {
		return nil
	}
	pref := strings.ToLower(strings.TrimSpace(preferredLang))
	if idx := strings.IndexAny(pref, "-_"); idx != -1 {
		pref = pref[:idx]
	}

	bestScore := -1
	var bestKey string
	for _, v := range videos.Results {
		if !strings.EqualFold(v.Site, "YouTube") || strings.TrimSpace(v.Key) == "" {
			continue
		}
		score := 0
		switch {
		case strings.EqualFold(v.Type, "Trailer"):
			score += 100
		case strings.EqualFold(v.Type, "Teaser"):
			score += 40
		default:
			continue
		}
		if v.Official {
			score += 20
		}
		lang := strings.ToLower(v.ISO639)
		if pref != "" && lang == pref {
			score += 10
		} else if lang == "en" {
			score += 5
		}
		if score > bestScore {
			bestScore = score
			bestKey = v.Key
		}
	}
	if bestKey == "" {
		return nil
	}
	return &bestKey
}

type tmdbSeasonResponse struct {
	Episodes []TMDBEpisode `json:"episodes"`
}

type TMDBTranslation struct {
	ISO639  string `json:"iso_639_1"`
	ISO3166 string `json:"iso_3166_1"`
	Data    struct {
		Title string `json:"title"` // movies
		Name  string `json:"name"`  // TV shows
	} `json:"data"`
}

type tmdbTranslationsResponse struct {
	Translations []TMDBTranslation `json:"translations"`
}

func (c *TMDBClient) GetMovieDetails(ctx context.Context, tmdbID int64) (*TMDBMovieDetails, error) {
	var details TMDBMovieDetails
	params := url.Values{"append_to_response": {"external_ids,credits,watch/providers,videos"}}
	if err := c.get(ctx, fmt.Sprintf("/movie/%d", tmdbID), params, &details); err != nil {
		return nil, fmt.Errorf("get movie details: %w", err)
	}
	return &details, nil
}

func (c *TMDBClient) GetTVDetails(ctx context.Context, tmdbID int64) (*TMDBTVDetails, error) {
	var details TMDBTVDetails
	params := url.Values{"append_to_response": {"external_ids,credits,watch/providers,videos"}}
	if err := c.get(ctx, fmt.Sprintf("/tv/%d", tmdbID), params, &details); err != nil {
		return nil, fmt.Errorf("get tv details: %w", err)
	}
	return &details, nil
}

func (c *TMDBClient) GetTVSeasonEpisodes(ctx context.Context, tmdbID int64, seasonNumber int, language string) ([]TMDBEpisode, error) {
	var resp tmdbSeasonResponse
	params := url.Values{
		"language": {MapTMDBLanguage(language)},
	}
	if err := c.get(ctx, fmt.Sprintf("/tv/%d/season/%d", tmdbID, seasonNumber), params, &resp); err != nil {
		return nil, fmt.Errorf("get season episodes: %w", err)
	}
	return resp.Episodes, nil
}

// GetTitleNames returns multilingual names for a title (en, fr, de, es, it, pt, ja).
// For French, only the strict fr-FR variant is accepted — other regional
// variants (fr-CA, fr-BE, fr-CH, …) are ignored on purpose so the UI never
// surfaces a Quebec/Belgian/Swiss title to a France-based user. When fr-FR
// is missing, no "fr" entry is returned and the display layer falls back.
// mediaType should be "movie" or "tv".
func (c *TMDBClient) GetTitleNames(ctx context.Context, tmdbID int64, mediaType string) (map[string]string, error) {
	var resp tmdbTranslationsResponse
	if err := c.get(ctx, fmt.Sprintf("/%s/%d/translations", mediaType, tmdbID), nil, &resp); err != nil {
		return nil, fmt.Errorf("get translations: %w", err)
	}

	names := make(map[string]string)
	for _, t := range resp.Translations {
		name := t.Data.Title
		if name == "" {
			name = t.Data.Name
		}
		if name == "" {
			continue
		}
		switch t.ISO639 {
		case "en":
			names["en"] = name
		case "fr":
			if t.ISO3166 == "FR" {
				names["fr"] = name
			}
		case "de":
			if t.ISO3166 == "DE" || names["de"] == "" {
				names["de"] = name
			}
		case "es":
			if t.ISO3166 == "ES" || names["es"] == "" {
				names["es"] = name
			}
		case "it":
			if t.ISO3166 == "IT" || names["it"] == "" {
				names["it"] = name
			}
		case "pt":
			if t.ISO3166 == "PT" || names["pt"] == "" {
				names["pt"] = name
			}
		case "ja":
			if t.ISO3166 == "JP" || names["ja"] == "" {
				names["ja"] = name
			}
		}
	}
	return names, nil
}

// ExtractMovieMetadata builds JSON strings for genres and credits from TMDB movie details.
func ExtractMovieMetadata(d *TMDBMovieDetails) (genres, credits string, runtime *int, rating *float64) {
	genres = marshalGenres(d.Genres)
	credits = marshalCredits(d.Credits)
	if d.Runtime != nil && *d.Runtime > 0 {
		runtime = d.Runtime
	}
	if d.VoteAverage > 0 {
		rating = &d.VoteAverage
	}
	return
}

// ExtractTVMetadata builds JSON strings for genres and credits from TMDB TV details.
func ExtractTVMetadata(d *TMDBTVDetails) (genres, credits string, runtime *int, rating *float64) {
	genres = marshalGenres(d.Genres)
	credits = marshalCreditsWithCreators(d.Credits, d.CreatedBy)
	if len(d.EpisodeRunTime) > 0 && d.EpisodeRunTime[0] > 0 {
		runtime = &d.EpisodeRunTime[0]
	}
	if d.VoteAverage > 0 {
		rating = &d.VoteAverage
	}
	return
}

// ExtractOriginCountry returns the first non-empty ISO-3166-1 code from a TMDB
// origin_country array, uppercased, or nil when none is present. TMDB may list
// several countries for co-productions; we keep the first as the primary origin.
func ExtractOriginCountry(codes []string) *string {
	for _, c := range codes {
		c = strings.ToUpper(strings.TrimSpace(c))
		if c != "" {
			return &c
		}
	}
	return nil
}

// ExtractFlatrateProvidersFR returns the FR subscription-included ("flatrate")
// providers as a JSON array string of model.WatchProvider, suitable for the
// titles.watch_providers column. Returns "[]" when no FR flatrate data exists,
// so a fetched-but-unavailable title is distinguishable from never-fetched (NULL).
func ExtractFlatrateProvidersFR(wp *tmdbWatchProviders) string {
	out := []model.WatchProvider{}
	if wp != nil {
		for _, p := range wp.Results["FR"].Flatrate {
			out = append(out, model.WatchProvider{ID: p.ProviderID, Name: p.ProviderName})
		}
	}
	b, _ := json.Marshal(out)
	return string(b)
}

func marshalGenres(genres []TMDBGenre) string {
	b, _ := json.Marshal(extractGenreNames(genres))
	return string(b)
}

// extractGenreNames returns genre names as a plain slice, without JSON marshaling.
func extractGenreNames(genres []TMDBGenre) []string {
	names := make([]string, 0, len(genres))
	for _, g := range genres {
		names = append(names, g.Name)
	}
	return names
}

func isWriterJob(job, dept string) bool {
	switch strings.ToLower(strings.TrimSpace(job)) {
	case "writer", "screenplay", "story", "author", "co-writer", "teleplay", "original story", "scenario":
		return true
	}
	return strings.EqualFold(strings.TrimSpace(dept), "Writing")
}

func isComposerJob(job string) bool {
	switch strings.ToLower(strings.TrimSpace(job)) {
	case "original music composer", "music", "composer", "original score", "music score", "music composer":
		return true
	}
	return false
}

func marshalCredits(c *TMDBCredits) string {
	return marshalCreditsWithCreators(c, nil)
}

func marshalCreditsWithCreators(c *TMDBCredits, creators []TMDBCreator) string {
	if c == nil && len(creators) == 0 {
		return "[]"
	}
	type entry struct {
		Name string `json:"name"`
		Role string `json:"role"`
	}
	entries := make([]entry, 0)
	seen := make(map[string]bool)
	addEntry := func(name, role string) {
		name = strings.TrimSpace(name)
		role = strings.TrimSpace(role)
		if name == "" {
			return
		}
		key := name + "|" + role
		if !seen[key] {
			seen[key] = true
			entries = append(entries, entry{Name: name, Role: role})
		}
	}

	// 1. Directors
	if c != nil {
		for _, crew := range c.Crew {
			if strings.EqualFold(strings.TrimSpace(crew.Job), "Director") {
				addEntry(crew.Name, "Director")
			}
		}
	}

	// 2. Writers (TV created_by entries + crew writers, deduplicated)
	for _, creator := range creators {
		addEntry(creator.Name, "Writer")
	}
	if c != nil {
		for _, crew := range c.Crew {
			if isWriterJob(crew.Job, crew.Department) {
				addEntry(crew.Name, "Writer")
			}
		}
	}

	// 3. Composers
	if c != nil {
		for _, crew := range c.Crew {
			if isComposerJob(crew.Job) {
				addEntry(crew.Name, "Composer")
			}
		}
	}

	// 4. Main Cast (up to 20)
	if c != nil {
		limit := 20
		if len(c.Cast) < limit {
			limit = len(c.Cast)
		}
		for _, cast := range c.Cast[:limit] {
			role := strings.TrimSpace(cast.Character)
			if role == "" {
				role = "Actor"
			}
			addEntry(cast.Name, role)
		}
	}

	if len(entries) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(entries)
	return string(b)
}
