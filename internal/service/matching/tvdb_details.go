package matching

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"strconv"
	"strings"
)

// TVDBSeriesData holds series data from the TVDB API.
type TVDBSeriesData struct {
	ID           int64    `json:"id"`
	Name         string   `json:"name"`
	Overview     string   `json:"overview"`
	Year         string   `json:"year"`
	Image        string   `json:"image"`
	Genres       []string `json:"genres"`
	AverageScore float64  `json:"score"`
}

// TVDBMovieData holds movie data from the TVDB API.
type TVDBMovieData struct {
	ID           int64    `json:"id"`
	Name         string   `json:"name"`
	Overview     string   `json:"overview"`
	Year         string   `json:"year"`
	Image        string   `json:"image"`
	Genres       []string `json:"genres"`
	AverageScore float64  `json:"score"`
}

type tvdbSeriesResponse struct {
	Data *tvdbSeriesDetail `json:"data"`
}

type tvdbMovieResponse struct {
	Data *tvdbMovieDetail `json:"data"`
}

type tvdbSeriesDetail struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Overview string `json:"overview"`
	Year     string `json:"year"`
	Image    string `json:"image"`
	Genres   []struct {
		Name string `json:"name"`
	} `json:"genres"`
	Score   float64 `json:"score"`
	Runtime *int    `json:"averageRuntime"`
	// TVDB v4 returns status as an object ({id, name, recordType, keepUpdated}),
	// not a string. Decoding it as a string aborts the whole series fetch.
	Status struct {
		Name string `json:"name"`
	} `json:"status"`
	Lists        []TVDBListBrief   `json:"lists"`
	RemoteIDs    []tvdbRemoteID    `json:"remoteIds"`
	Translations *tvdbTranslations `json:"translations"`
}

type tvdbMovieDetail struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Overview string `json:"overview"`
	Year     string `json:"year"`
	Image    string `json:"image"`
	Genres   []struct {
		Name string `json:"name"`
	} `json:"genres"`
	Score        float64           `json:"score"`
	Runtime      *int              `json:"runtime"`
	Lists        []TVDBListBrief   `json:"lists"`
	RemoteIDs    []tvdbRemoteID    `json:"remoteIds"`
	Translations *tvdbTranslations `json:"translations"`
}

type tvdbRemoteID struct {
	ID       string `json:"id"`
	SourceID int64  `json:"sourceId"`
	// sourceId 2 = IMDB, 5 = TMDB
}

type tvdbTranslations struct {
	NameTranslations     []tvdbTranslation `json:"nameTranslations"`
	OverviewTranslations []tvdbTranslation `json:"overviewTranslations"`
}

type tvdbTranslation struct {
	Language string `json:"language"`
	Name     string `json:"name"`
	Overview string `json:"overview"`
}

// GetSeriesDetails retrieves extended series details including genres, translations, and ratings.
func (c *TVDBClient) GetSeriesDetails(ctx context.Context, tvdbID int64) (*tvdbSeriesDetail, error) {
	var resp tvdbSeriesResponse
	params := url.Values{"meta": {"translations"}}
	if err := c.get(ctx, fmt.Sprintf("/series/%d/extended", tvdbID), params, &resp); err != nil {
		return nil, fmt.Errorf("tvdb series details: %w", err)
	}
	if resp.Data == nil {
		return nil, fmt.Errorf("tvdb series %d: empty response", tvdbID)
	}
	return resp.Data, nil
}

// GetMovieDetails retrieves extended movie details.
func (c *TVDBClient) GetMovieDetails(ctx context.Context, tvdbID int64) (*tvdbMovieDetail, error) {
	var resp tvdbMovieResponse
	params := url.Values{"meta": {"translations"}}
	if err := c.get(ctx, fmt.Sprintf("/movies/%d/extended", tvdbID), params, &resp); err != nil {
		return nil, fmt.Errorf("tvdb movie details: %w", err)
	}
	if resp.Data == nil {
		return nil, fmt.Errorf("tvdb movie %d: empty response", tvdbID)
	}
	return resp.Data, nil
}

// GetSeriesBySlug resolves a series slug to its TVDB ID.
func (c *TVDBClient) GetSeriesBySlug(ctx context.Context, slug string) (*tvdbSeriesDetail, error) {
	var resp tvdbSeriesResponse
	if err := c.get(ctx, fmt.Sprintf("/series/slug/%s", slug), nil, &resp); err != nil {
		return nil, fmt.Errorf("tvdb series slug %q: %w", slug, err)
	}
	if resp.Data == nil {
		return nil, fmt.Errorf("tvdb series slug %q: empty response", slug)
	}
	return resp.Data, nil
}

// GetMovieBySlug resolves a movie slug to its TVDB ID.
func (c *TVDBClient) GetMovieBySlug(ctx context.Context, slug string) (*tvdbMovieDetail, error) {
	var resp tvdbMovieResponse
	if err := c.get(ctx, fmt.Sprintf("/movies/slug/%s", slug), nil, &resp); err != nil {
		return nil, fmt.Errorf("tvdb movie slug %q: %w", slug, err)
	}
	if resp.Data == nil {
		return nil, fmt.Errorf("tvdb movie slug %q: empty response", slug)
	}
	return resp.Data, nil
}

// extractSeriesGenres returns genre names from a series detail.
func extractSeriesGenres(d *tvdbSeriesDetail) []string {
	names := make([]string, 0, len(d.Genres))
	for _, g := range d.Genres {
		if g.Name != "" {
			names = append(names, g.Name)
		}
	}
	return names
}

// extractMovieGenres returns genre names from a movie detail.
func extractMovieGenres(d *tvdbMovieDetail) []string {
	names := make([]string, 0, len(d.Genres))
	for _, g := range d.Genres {
		if g.Name != "" {
			names = append(names, g.Name)
		}
	}
	return names
}

// extractSeriesIMDB returns the IMDB ID from TVDB remote IDs (sourceId 2 = IMDB).
func extractSeriesIMDB(d *tvdbSeriesDetail) string {
	for _, r := range d.RemoteIDs {
		if r.SourceID == 2 && len(r.ID) > 0 {
			return r.ID
		}
	}
	return ""
}

// extractMovieIMDB returns the IMDB ID from TVDB remote IDs.
func extractMovieIMDB(d *tvdbMovieDetail) string {
	for _, r := range d.RemoteIDs {
		if r.SourceID == 2 && len(r.ID) > 0 {
			return r.ID
		}
	}
	return ""
}

// extractSeriesTMDB returns the TMDB ID from TVDB remote IDs (sourceId 5 = TMDB).
func extractSeriesTMDB(d *tvdbSeriesDetail) int64 {
	for _, r := range d.RemoteIDs {
		if r.SourceID == 5 && len(r.ID) > 0 {
			id, err := strconv.ParseInt(r.ID, 10, 64)
			if err != nil {
				log.Printf("tvdb: malformed remote id %q for sourceId %d", r.ID, r.SourceID)
				continue
			}
			return id
		}
	}
	return 0
}

// extractMovieTMDB returns the TMDB ID from TVDB remote IDs (sourceId 5 = TMDB).
func extractMovieTMDB(d *tvdbMovieDetail) int64 {
	for _, r := range d.RemoteIDs {
		if r.SourceID == 5 && len(r.ID) > 0 {
			id, err := strconv.ParseInt(r.ID, 10, 64)
			if err != nil {
				log.Printf("tvdb: malformed remote id %q for sourceId %d", r.ID, r.SourceID)
				continue
			}
			return id
		}
	}
	return 0
}

func tvdbLangToISO(l string) (string, bool) {
	switch l {
	case "eng":
		return "en", true
	case "fra":
		return "fr", true
	case "deu":
		return "de", true
	case "spa":
		return "es", true
	case "ita":
		return "it", true
	case "por":
		return "pt", true
	case "jpn":
		return "ja", true
	default:
		return "", false
	}
}

// Names returns the translations of this series, keyed by ISO language code.
// Exported so the background refresh can backfill names without re-deriving the
// extraction from the unexported detail type.
func (d *tvdbSeriesDetail) Names() map[string]string { return extractSeriesNames(d) }

// Names returns the translations of this movie, keyed by ISO language code.
func (d *tvdbMovieDetail) Names() map[string]string { return extractMovieNames(d) }

// extractSeriesNames returns multilingual names from TVDB translations.
func extractSeriesNames(d *tvdbSeriesDetail) map[string]string {
	result := make(map[string]string)
	if d.Translations == nil {
		return result
	}
	for _, t := range d.Translations.NameTranslations {
		if iso, ok := tvdbLangToISO(t.Language); ok && t.Name != "" {
			result[iso] = t.Name
		}
	}
	return result
}

// extractMovieNames returns multilingual names from TVDB movie translations.
func extractMovieNames(d *tvdbMovieDetail) map[string]string {
	result := make(map[string]string)
	if d.Translations == nil {
		return result
	}
	for _, t := range d.Translations.NameTranslations {
		if iso, ok := tvdbLangToISO(t.Language); ok && t.Name != "" {
			result[iso] = t.Name
		}
	}
	return result
}

// extractSeriesOverview returns the English overview from TVDB translations.
func extractSeriesOverview(d *tvdbSeriesDetail) string {
	if d.Translations == nil {
		return d.Overview
	}
	for _, t := range d.Translations.OverviewTranslations {
		if t.Language == "eng" && t.Overview != "" {
			return t.Overview
		}
	}
	return d.Overview
}

// extractMovieOverview returns the English overview from TVDB movie translations,
// falling back to the top-level overview field.
func extractMovieOverview(d *tvdbMovieDetail) string {
	if d.Translations != nil {
		for _, t := range d.Translations.OverviewTranslations {
			if t.Language == "eng" && t.Overview != "" {
				return t.Overview
			}
		}
	}
	return d.Overview
}

// TVDBEpisode holds episode information from TVDB v4.
type TVDBEpisode struct {
	ID           int64  `json:"id"`
	SeriesID     int64  `json:"seriesId"`
	Name         string `json:"name"`
	Aired        string `json:"aired"`
	Number       int    `json:"number"`
	SeasonNumber int    `json:"seasonNumber"`
}

type tvdbSeriesEpisodesResponse struct {
	Status string `json:"status"`
	Data   struct {
		Episodes []TVDBEpisode `json:"episodes"`
	} `json:"data"`
	Links struct {
		Next *string `json:"next"`
	} `json:"links"`
}

// isoToTVDBLang converts Trackarr's metadata_language (e.g. "fr", "en", "fr-FR")
// into a TVDB v4 3-letter language code. Defaults to "fra" when empty.
func isoToTVDBLang(lang string) string {
	trimmed := strings.ToLower(strings.TrimSpace(lang))
	if trimmed == "" {
		return "fra"
	}
	if idx := strings.IndexAny(trimmed, "-_"); idx > 0 {
		trimmed = trimmed[:idx]
	}
	switch trimmed {
	case "en":
		return "eng"
	case "fr":
		return "fra"
	case "de":
		return "deu"
	case "es":
		return "spa"
	case "it":
		return "ita"
	case "pt":
		return "por"
	case "ja":
		return "jpn"
	default:
		return ""
	}
}

func buildTVDBEpisodeLangChain(language string) []string {
	primary := isoToTVDBLang(language)
	var chain []string
	if primary != "" {
		chain = append(chain, primary)
	}
	if primary != "eng" {
		chain = append(chain, "eng")
	}
	chain = append(chain, "") // unlocalized original-language fallback
	return chain
}

func hasMissingTVDBEpisodeNames(episodesBySeason map[int][]TVDBEpisode) bool {
	for _, eps := range episodesBySeason {
		for _, ep := range eps {
			if strings.TrimSpace(ep.Name) == "" {
				return true
			}
		}
	}
	return false
}

func fillMissingTVDBEpisodeNames(dst, src map[int][]TVDBEpisode) {
	byID := make(map[int64]string)
	type seasonEpKey struct {
		season int
		ep     int
	}
	byNum := make(map[seasonEpKey]string)
	for season, eps := range src {
		for _, ep := range eps {
			if strings.TrimSpace(ep.Name) == "" {
				continue
			}
			if ep.ID != 0 {
				byID[ep.ID] = ep.Name
			}
			byNum[seasonEpKey{season: season, ep: ep.Number}] = ep.Name
		}
	}
	for season, eps := range dst {
		for i := range eps {
			if strings.TrimSpace(eps[i].Name) != "" {
				continue
			}
			if eps[i].ID != 0 {
				if name, ok := byID[eps[i].ID]; ok {
					eps[i].Name = name
					continue
				}
			}
			if name, ok := byNum[seasonEpKey{season: season, ep: eps[i].Number}]; ok {
				eps[i].Name = name
			}
		}
	}
}

// GetSeriesEpisodes retrieves official aired-order episodes for a series from TVDB v4.
// It prefers the requested language (e.g. "fr" -> "fra"), falling back to "eng"
// and finally to the unlocalized original-language endpoint for any missing
// episode names or when a localized endpoint fails.
// Returns episodes grouped by season_number.
func (c *TVDBClient) GetSeriesEpisodes(ctx context.Context, tvdbID int64, language string) (map[int][]TVDBEpisode, error) {
	candidates := buildTVDBEpisodeLangChain(language)

	var result map[int][]TVDBEpisode
	var lastErr error

	for _, lang := range candidates {
		episodes, err := c.fetchSeriesEpisodes(ctx, tvdbID, lang)
		if err != nil {
			if ctx.Err() != nil {
				return nil, err
			}
			lastErr = err
			continue
		}
		if len(episodes) == 0 {
			if result == nil {
				result = episodes
			}
			continue
		}
		if len(result) == 0 {
			result = episodes
		} else {
			fillMissingTVDBEpisodeNames(result, episodes)
		}
		if !hasMissingTVDBEpisodeNames(result) {
			return result, nil
		}
	}

	if result != nil {
		return result, nil
	}
	return nil, lastErr
}

func (c *TVDBClient) fetchSeriesEpisodes(ctx context.Context, tvdbID int64, tvdbLang string) (map[int][]TVDBEpisode, error) {
	path := fmt.Sprintf("/series/%d/episodes/official", tvdbID)
	if tvdbLang != "" {
		path = fmt.Sprintf("/series/%d/episodes/official/%s", tvdbID, tvdbLang)
	}
	result := make(map[int][]TVDBEpisode)
	page := 0
	for {
		params := url.Values{"page": {strconv.Itoa(page)}}
		var resp tvdbSeriesEpisodesResponse
		if err := c.get(ctx, path, params, &resp); err != nil {
			return nil, fmt.Errorf("tvdb series episodes (id=%d lang=%q page=%d): %w", tvdbID, tvdbLang, page, err)
		}
		if len(resp.Data.Episodes) == 0 {
			break
		}
		for _, ep := range resp.Data.Episodes {
			result[ep.SeasonNumber] = append(result[ep.SeasonNumber], ep)
		}
		if resp.Links.Next == nil || *resp.Links.Next == "" {
			break
		}
		page++
		if page > 20 { // Safety cap
			break
		}
	}
	return result, nil
}
