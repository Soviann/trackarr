package matching

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"github.com/Soviann/trackarr/internal/model"
	"golang.org/x/text/unicode/norm"
)

var canonicalCreditRoles = []string{"director", "writer", "composer", "actor", "crew"}

// TMDBPersonSearchResult represents a single person match returned by TMDB /search/person.
type TMDBPersonSearchResult struct {
	ID                 int64   `json:"id"`
	Name               string  `json:"name"`
	OriginalName       string  `json:"original_name,omitempty"`
	KnownForDepartment string  `json:"known_for_department,omitempty"`
	Popularity         float64 `json:"popularity,omitempty"`
	ProfilePath        *string `json:"profile_path,omitempty"`
	ProfileURL         *string `json:"profile_url,omitempty"`
}

// TMDBPersonDetails represents a person profile and deduplicated filmography from TMDB.
type TMDBPersonDetails struct {
	ID                 int64              `json:"id"`
	Name               string             `json:"name"`
	Biography          string             `json:"biography,omitempty"`
	Birthday           string             `json:"birthday,omitempty"`
	Deathday           string             `json:"deathday,omitempty"`
	PlaceOfBirth       string             `json:"place_of_birth,omitempty"`
	KnownForDepartment string             `json:"known_for_department,omitempty"`
	IMDBID             string             `json:"imdb_id,omitempty"`
	Popularity         float64            `json:"popularity,omitempty"`
	ProfilePath        *string            `json:"profile_path,omitempty"`
	ProfileURL         *string            `json:"profile_url,omitempty"`
	Credits            []TMDBPersonCredit `json:"credits"`
}

// TMDBPersonCredit represents a deduplicated movie or TV credit for a person.
type TMDBPersonCredit struct {
	TMDBID        int64    `json:"tmdb_id"`
	MediaType     string   `json:"media_type"` // "movie" or "tv"
	Title         string   `json:"title"`
	OriginalTitle string   `json:"original_title,omitempty"`
	ReleaseDate   string   `json:"release_date,omitempty"`
	Year          int      `json:"year,omitempty"`
	PosterPath    *string  `json:"poster_path,omitempty"`
	CoverURL      *string  `json:"cover_url,omitempty"`
	Overview      string   `json:"overview,omitempty"`
	VoteAverage   float64  `json:"vote_average"`
	VoteCount     int      `json:"vote_count,omitempty"`
	Popularity    float64  `json:"popularity"`
	GenreIDs      []int    `json:"genre_ids,omitempty"`
	OriginCountry []string `json:"origin_country,omitempty"`
	IsAnime       bool     `json:"is_anime"`
	Roles         []string `json:"roles"`                // canonical roles: director, writer, composer, actor, crew
	Characters    []string `json:"characters,omitempty"` // character names from cast credits
	Jobs          []string `json:"jobs,omitempty"`       // retained crew job labels for non-D/W/C credits
	EpisodeCount  int      `json:"episode_count,omitempty"`
}

// TitleType converts TMDB's media_type ("movie" / "tv") into Trackarr's canonical TitleType.
func (c TMDBPersonCredit) TitleType() model.TitleType {
	if c.MediaType == "tv" {
		return model.TitleTypeSeries
	}
	return model.TitleTypeMovie
}

// TMDBExternalIDs represents external provider identifiers for a TMDB movie or TV series.
type TMDBExternalIDs struct {
	ID     int64  `json:"id"`
	IMDBID string `json:"imdb_id"`
	TVDBID int64  `json:"tvdb_id"`
}

type tmdbPersonSearchResponse struct {
	Results []TMDBPersonSearchResult `json:"results"`
}

type tmdbPersonDetailsResponse struct {
	ID                 int64                `json:"id"`
	Name               string               `json:"name"`
	Biography          string               `json:"biography"`
	Birthday           string               `json:"birthday"`
	Deathday           string               `json:"deathday"`
	PlaceOfBirth       string               `json:"place_of_birth"`
	KnownForDepartment string               `json:"known_for_department"`
	IMDBID             string               `json:"imdb_id"`
	Popularity         float64              `json:"popularity"`
	ProfilePath        *string              `json:"profile_path"`
	CombinedCredits    *tmdbCombinedCredits `json:"combined_credits"`
}

type tmdbCombinedCredits struct {
	Cast []tmdbRawCombinedCredit `json:"cast"`
	Crew []tmdbRawCombinedCredit `json:"crew"`
}

type tmdbRawCombinedCredit struct {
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
	VoteCount     int      `json:"vote_count"`
	Popularity    float64  `json:"popularity"`
	GenreIDs      []int    `json:"genre_ids"`
	OriginCountry []string `json:"origin_country"`
	Character     string   `json:"character"`
	Job           string   `json:"job"`
	Department    string   `json:"department"`
	EpisodeCount  int      `json:"episode_count"`
}

// MapTMDBLanguage converts Trackarr's metadata_language codes into TMDB locale tags.
func MapTMDBLanguage(language string) string {
	trimmed := strings.TrimSpace(language)
	if trimmed == "" {
		return "fr-FR"
	}
	switch strings.ToLower(trimmed) {
	case "fr":
		return "fr-FR"
	case "en":
		return "en-US"
	case "de":
		return "de-DE"
	case "es":
		return "es-ES"
	case "it":
		return "it-IT"
	case "pt":
		return "pt-PT"
	case "ja":
		return "ja-JP"
	default:
		return trimmed
	}
}

// NormalizePersonName applies Unicode NFD decomposition, strips combining
// diacritic marks (unicode.Mn), lowercases, and collapses whitespace runs.
func NormalizePersonName(s string) string {
	decomposed := norm.NFD.String(s)
	var b strings.Builder
	b.Grow(len(decomposed))
	for _, r := range decomposed {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		b.WriteRune(r)
	}
	return strings.Join(strings.Fields(strings.ToLower(b.String())), " ")
}

// SearchPerson queries TMDB /search/person with the given query and mapped metadata language.
func (c *TMDBClient) SearchPerson(ctx context.Context, name, language string) ([]TMDBPersonSearchResult, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return []TMDBPersonSearchResult{}, nil
	}

	params := url.Values{
		"query":    {trimmed},
		"language": {MapTMDBLanguage(language)},
	}

	var resp tmdbPersonSearchResponse
	if err := c.get(ctx, "/search/person", params, &resp); err != nil {
		return nil, fmt.Errorf("search person: %w", err)
	}

	if resp.Results == nil {
		return []TMDBPersonSearchResult{}, nil
	}

	for i := range resp.Results {
		resp.Results[i].ProfileURL = formatTMDBImageURL(resp.Results[i].ProfilePath)
	}

	return resp.Results, nil
}

// SelectBestPersonMatch prefers an accent-tolerant, case-insensitive exact name
// match and falls back to the top-ranked TMDB result when results exist.
func SelectBestPersonMatch(query string, results []TMDBPersonSearchResult) *TMDBPersonSearchResult {
	if len(results) == 0 {
		return nil
	}

	normQuery := NormalizePersonName(query)
	if normQuery != "" {
		if idx := bestExactPersonMatchIndex(results, normQuery, false); idx >= 0 {
			match := results[idx]
			return &match
		}
		if idx := bestExactPersonMatchIndex(results, normQuery, true); idx >= 0 {
			match := results[idx]
			return &match
		}
	}

	match := results[0]
	return &match
}

func bestExactPersonMatchIndex(results []TMDBPersonSearchResult, normQuery string, useOriginal bool) int {
	bestIdx := -1
	bestPopularity := -1.0
	for i, r := range results {
		candidate := r.Name
		if useOriginal {
			candidate = r.OriginalName
		}
		if candidate == "" || NormalizePersonName(candidate) != normQuery {
			continue
		}
		if bestIdx == -1 || r.Popularity > bestPopularity {
			bestIdx = i
			bestPopularity = r.Popularity
		}
	}
	return bestIdx
}

// GetPersonWithCredits fetches TMDB /person/{id} with combined_credits appended and deduplicated.
func (c *TMDBClient) GetPersonWithCredits(ctx context.Context, personID int64, language string) (*TMDBPersonDetails, error) {
	if personID <= 0 {
		return nil, fmt.Errorf("invalid tmdb person id: %d", personID)
	}

	params := url.Values{
		"append_to_response": {"combined_credits"},
		"language":           {MapTMDBLanguage(language)},
	}

	var raw tmdbPersonDetailsResponse
	if err := c.get(ctx, fmt.Sprintf("/person/%d", personID), params, &raw); err != nil {
		return nil, fmt.Errorf("get person %d with credits: %w", personID, err)
	}

	return &TMDBPersonDetails{
		ID:                 raw.ID,
		Name:               strings.TrimSpace(raw.Name),
		Biography:          strings.TrimSpace(raw.Biography),
		Birthday:           strings.TrimSpace(raw.Birthday),
		Deathday:           strings.TrimSpace(raw.Deathday),
		PlaceOfBirth:       strings.TrimSpace(raw.PlaceOfBirth),
		KnownForDepartment: strings.TrimSpace(raw.KnownForDepartment),
		IMDBID:             strings.TrimSpace(raw.IMDBID),
		Popularity:         raw.Popularity,
		ProfilePath:        raw.ProfilePath,
		ProfileURL:         formatTMDBImageURL(raw.ProfilePath),
		Credits:            deduplicateCombinedCredits(raw.CombinedCredits),
	}, nil
}

// ResolvePersonWithCredits searches TMDB for name, selects the best matching person,
// and fetches their profile and deduplicated combined credits. Returns nil, nil when
// no matching person is returned by TMDB.
func (c *TMDBClient) ResolvePersonWithCredits(ctx context.Context, name, language string) (*TMDBPersonDetails, error) {
	results, err := c.SearchPerson(ctx, name, language)
	if err != nil {
		return nil, err
	}
	best := SelectBestPersonMatch(name, results)
	if best == nil || best.ID <= 0 {
		return nil, nil
	}
	return c.GetPersonWithCredits(ctx, best.ID, language)
}

// GetTVExternalIDs fetches external IDs (tvdb_id, imdb_id) for a TMDB TV series.
func (c *TMDBClient) GetTVExternalIDs(ctx context.Context, tmdbID int64) (*TMDBExternalIDs, error) {
	if tmdbID <= 0 {
		return nil, fmt.Errorf("invalid tmdb tv id: %d", tmdbID)
	}

	var ids TMDBExternalIDs
	if err := c.get(ctx, fmt.Sprintf("/tv/%d/external_ids", tmdbID), nil, &ids); err != nil {
		return nil, fmt.Errorf("get tv external ids: %w", err)
	}
	ids.IMDBID = strings.TrimSpace(ids.IMDBID)
	return &ids, nil
}

type creditDedupeKey struct {
	mediaType string
	tmdbID    int64
}

type creditAccumulator struct {
	credit        TMDBPersonCredit
	roleSet       map[string]bool
	characterSeen map[string]bool
	jobSeen       map[string]bool
}

func deduplicateCombinedCredits(raw *tmdbCombinedCredits) []TMDBPersonCredit {
	if raw == nil {
		return []TMDBPersonCredit{}
	}

	entries := make([]*creditAccumulator, 0, len(raw.Cast)+len(raw.Crew))
	byKey := make(map[creditDedupeKey]*creditAccumulator, len(raw.Cast)+len(raw.Crew))

	addEntry := func(item *tmdbRawCombinedCredit, role, character, job string) {
		mediaType := strings.ToLower(strings.TrimSpace(item.MediaType))
		if (mediaType != "movie" && mediaType != "tv") || item.ID <= 0 {
			return
		}

		key := creditDedupeKey{mediaType: mediaType, tmdbID: item.ID}
		acc, exists := byKey[key]
		if !exists {
			credit := buildPersonCredit(item, mediaType)
			acc = &creditAccumulator{
				credit:        credit,
				roleSet:       make(map[string]bool),
				characterSeen: make(map[string]bool),
				jobSeen:       make(map[string]bool),
			}
			byKey[key] = acc
			entries = append(entries, acc)
		} else {
			mergePersonCredit(&acc.credit, item, mediaType)
		}

		acc.roleSet[role] = true
		if role == "actor" {
			acc.credit.Characters = appendUniqueTrimmed(acc.credit.Characters, acc.characterSeen, character)
		}
		if role == "crew" {
			acc.credit.Jobs = appendUniqueTrimmed(acc.credit.Jobs, acc.jobSeen, job)
		}
	}

	for i := range raw.Cast {
		addEntry(&raw.Cast[i], "actor", raw.Cast[i].Character, "")
	}
	for i := range raw.Crew {
		role, job := classifyPersonCrewRole(raw.Crew[i].Job, raw.Crew[i].Department)
		addEntry(&raw.Crew[i], role, "", job)
	}

	out := make([]TMDBPersonCredit, len(entries))
	for i, acc := range entries {
		roles := make([]string, 0, len(acc.roleSet))
		for _, r := range canonicalCreditRoles {
			if acc.roleSet[r] {
				roles = append(roles, r)
			}
		}
		acc.credit.Roles = roles
		out[i] = acc.credit
	}
	return out
}

func buildPersonCredit(item *tmdbRawCombinedCredit, mediaType string) TMDBPersonCredit {
	title, originalTitle, releaseDate := resolveCreditFields(item, mediaType)
	coverURL := formatTMDBImageURL(item.PosterPath)
	var posterPath *string
	if coverURL != nil {
		posterPath = item.PosterPath
	}

	credit := TMDBPersonCredit{
		TMDBID:        item.ID,
		MediaType:     mediaType,
		Title:         title,
		OriginalTitle: originalTitle,
		ReleaseDate:   releaseDate,
		Year:          parseCreditYear(releaseDate),
		PosterPath:    posterPath,
		CoverURL:      coverURL,
		Overview:      strings.TrimSpace(item.Overview),
		VoteAverage:   item.VoteAverage,
		VoteCount:     item.VoteCount,
		Popularity:    item.Popularity,
		GenreIDs:      item.GenreIDs,
		OriginCountry: item.OriginCountry,
		EpisodeCount:  item.EpisodeCount,
	}
	if mediaType == "tv" {
		credit.IsAnime = (TMDBSearchResult{
			OriginCountry: credit.OriginCountry,
			GenreIDs:      credit.GenreIDs,
		}).IsJapaneseAnimeSeries()
	}
	return credit
}

func mergePersonCredit(dst *TMDBPersonCredit, item *tmdbRawCombinedCredit, mediaType string) {
	title, originalTitle, releaseDate := resolveCreditFields(item, mediaType)
	if dst.Title == "" {
		dst.Title = title
	}
	if dst.OriginalTitle == "" {
		dst.OriginalTitle = originalTitle
	}
	if dst.ReleaseDate == "" && releaseDate != "" {
		dst.ReleaseDate = releaseDate
		dst.Year = parseCreditYear(releaseDate)
	}
	if dst.CoverURL == nil {
		if coverURL := formatTMDBImageURL(item.PosterPath); coverURL != nil {
			dst.PosterPath = item.PosterPath
			dst.CoverURL = coverURL
		}
	}
	if dst.Overview == "" {
		dst.Overview = strings.TrimSpace(item.Overview)
	}
	if dst.VoteAverage == 0 && item.VoteAverage > 0 {
		dst.VoteAverage = item.VoteAverage
	}
	if item.VoteCount > dst.VoteCount {
		dst.VoteCount = item.VoteCount
	}
	if item.Popularity > dst.Popularity {
		dst.Popularity = item.Popularity
	}
	if len(dst.GenreIDs) == 0 && len(item.GenreIDs) > 0 {
		dst.GenreIDs = item.GenreIDs
	}
	if len(dst.OriginCountry) == 0 && len(item.OriginCountry) > 0 {
		dst.OriginCountry = item.OriginCountry
	}
	if item.EpisodeCount > dst.EpisodeCount {
		dst.EpisodeCount = item.EpisodeCount
	}
	if mediaType == "tv" {
		dst.IsAnime = (TMDBSearchResult{
			OriginCountry: dst.OriginCountry,
			GenreIDs:      dst.GenreIDs,
		}).IsJapaneseAnimeSeries()
	}
}

func resolveCreditFields(item *tmdbRawCombinedCredit, mediaType string) (title, originalTitle, releaseDate string) {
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

func classifyPersonCrewRole(job, department string) (string, string) {
	trimmedJob := strings.TrimSpace(job)
	switch {
	case strings.EqualFold(trimmedJob, "Director"):
		return "director", ""
	case isWriterJob(trimmedJob, department):
		return "writer", ""
	case isComposerJob(trimmedJob):
		return "composer", ""
	default:
		return "crew", trimmedJob
	}
}

func appendUniqueTrimmed(slice []string, seen map[string]bool, val string) []string {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return slice
	}
	key := strings.ToLower(trimmed)
	if seen[key] {
		return slice
	}
	seen[key] = true
	return append(slice, trimmed)
}

func firstNonEmptyTrimmed(a, b string) string {
	if ta := strings.TrimSpace(a); ta != "" {
		return ta
	}
	return strings.TrimSpace(b)
}

func parseCreditYear(date string) int {
	if len(date) < 4 {
		return 0
	}
	y, err := strconv.Atoi(date[:4])
	if err != nil || y <= 0 {
		return 0
	}
	return y
}

func formatTMDBImageURL(path *string) *string {
	if path == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*path)
	if trimmed == "" {
		return nil
	}
	if !strings.HasPrefix(trimmed, "/") {
		trimmed = "/" + trimmed
	}
	u := tmdbImageURL + trimmed
	return &u
}
