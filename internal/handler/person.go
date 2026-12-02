package handler

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Soviann/trackarr/internal/cache"
	"github.com/Soviann/trackarr/internal/handler/httputil"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service/matching"
	"github.com/go-chi/chi/v5"
)

const personTMDBCacheTTL = 30 * time.Minute

var canonicalRadarRoles = []string{"director", "writer", "composer", "actor", "crew"}

// PersonProfile holds the TMDB person metadata rendered in the radar hero header.
type PersonProfile struct {
	TMDBID             int64   `json:"tmdb_id"`
	Name               string  `json:"name"`
	Biography          string  `json:"biography,omitempty"`
	Birthday           string  `json:"birthday,omitempty"`
	Deathday           string  `json:"deathday,omitempty"`
	PlaceOfBirth       string  `json:"place_of_birth,omitempty"`
	KnownForDepartment string  `json:"known_for_department,omitempty"`
	IMDBID             string  `json:"imdb_id,omitempty"`
	ProfileURL         *string `json:"profile_url"`
}

// PersonRadarStats holds aggregated completion and rating metrics for a person's filmography.
type PersonRadarStats struct {
	TotalWorks     int      `json:"total_works"`
	OwnedCount     int      `json:"owned_count"`
	CompletedCount int      `json:"completed_count"`
	CompletionPct  int      `json:"completion_pct"`
	RatedCount     int      `json:"rated_count"`
	AverageRating  *float64 `json:"average_rating"`
}

// PersonCollectionItem represents a library title matched in the person's filmography.
type PersonCollectionItem struct {
	Title       model.Title `json:"title"`
	Roles       []string    `json:"roles"`
	Characters  []string    `json:"characters,omitempty"`
	Jobs        []string    `json:"jobs,omitempty"`
	VoteAverage float64     `json:"vote_average,omitempty"`
	Popularity  float64     `json:"popularity,omitempty"`
	ReleaseDate string      `json:"release_date,omitempty"`
}

// PersonMissingWork represents a TMDB credit absent from the user's library.
type PersonMissingWork struct {
	TMDBID        int64           `json:"tmdb_id"`
	MediaType     string          `json:"media_type"`
	Type          model.TitleType `json:"type"`
	Title         string          `json:"title"`
	OriginalTitle string          `json:"original_title,omitempty"`
	ReleaseDate   string          `json:"release_date,omitempty"`
	Year          int             `json:"year"`
	CoverURL      *string         `json:"cover_url"`
	Overview      string          `json:"overview,omitempty"`
	VoteAverage   float64         `json:"vote_average"`
	Popularity    float64         `json:"popularity"`
	IsAnime       bool            `json:"is_anime"`
	Roles         []string        `json:"roles"`
	Characters    []string        `json:"characters,omitempty"`
	Jobs          []string        `json:"jobs,omitempty"`
	EpisodeCount  int             `json:"episode_count,omitempty"`
}

// PersonRadarResponse is the response payload for GET /api/person/{name}.
type PersonRadarResponse struct {
	Query          string                 `json:"query"`
	Person         *PersonProfile         `json:"person"`
	TMDBConfigured bool                   `json:"tmdb_configured"`
	TMDBAvailable  bool                   `json:"tmdb_available"`
	Stats          PersonRadarStats       `json:"stats"`
	Collection     []PersonCollectionItem `json:"collection"`
	Missing        []PersonMissingWork    `json:"missing"`
}

// PersonHandler serves the person filmography radar endpoint (GET /api/person/{name}).
type PersonHandler struct {
	titles      *repository.TitleRepository
	settings    *repository.SettingRepository
	pipeline    *matching.Pipeline
	defaultLang string
	cache       *cache.Cache
}

// NewPersonHandler creates a PersonHandler using readDB repositories and dynamic pipeline access.
func NewPersonHandler(
	titles *repository.TitleRepository,
	settings *repository.SettingRepository,
	pipeline *matching.Pipeline,
	defaultLang string,
	c ...*cache.Cache,
) *PersonHandler {
	h := &PersonHandler{
		titles:      titles,
		settings:    settings,
		pipeline:    pipeline,
		defaultLang: defaultLang,
	}
	if len(c) > 0 {
		h.cache = c[0]
	}
	return h
}

// SetCache injects the in-memory read cache.
func (h *PersonHandler) SetCache(c *cache.Cache) {
	if h != nil {
		h.cache = c
	}
}

// GetRadar handles GET /api/person/{name}.
func (h *PersonHandler) GetRadar(w http.ResponseWriter, r *http.Request) error {
	name := strings.TrimSpace(chi.URLParam(r, "name"))
	if name == "" {
		return httputil.BadRequest("Person name is required")
	}

	lang := h.resolveMetadataLanguage()
	details, tmdbConfigured, tmdbAvailable := h.fetchPersonWithCache(r.Context(), name, lang)

	var tmdbIDs []int64
	if details != nil && len(details.Credits) > 0 {
		seenID := make(map[int64]bool, len(details.Credits))
		for _, c := range details.Credits {
			if c.TMDBID > 0 && !seenID[c.TMDBID] {
				seenID[c.TMDBID] = true
				tmdbIDs = append(tmdbIDs, c.TMDBID)
			}
		}
	}

	var tmdbMatched []model.Title
	if len(tmdbIDs) > 0 {
		var err error
		tmdbMatched, err = h.titles.ListByTMDBIDs(r.Context(), tmdbIDs)
		if err != nil {
			return httputil.InternalError("Failed to load library titles", err)
		}
	}

	personNames := []string{name}
	if details != nil && strings.TrimSpace(details.Name) != "" {
		personNames = append(personNames, details.Name)
	}
	creditMatched, err := h.titles.ListByPersonNames(r.Context(), personNames)
	if err != nil {
		return httputil.InternalError("Failed to load person titles", err)
	}

	collection, missing := reconcilePersonRadar(personNames, details, tmdbMatched, creditMatched)
	stats := computePersonRadarStats(collection, missing)

	var profile *PersonProfile
	if details != nil {
		profile = &PersonProfile{
			TMDBID:             details.ID,
			Name:               details.Name,
			Biography:          details.Biography,
			Birthday:           details.Birthday,
			Deathday:           details.Deathday,
			PlaceOfBirth:       details.PlaceOfBirth,
			KnownForDepartment: details.KnownForDepartment,
			IMDBID:             details.IMDBID,
			ProfileURL:         details.ProfileURL,
		}
	}

	httputil.WriteJSON(w, http.StatusOK, PersonRadarResponse{
		Query:          name,
		Person:         profile,
		TMDBConfigured: tmdbConfigured,
		TMDBAvailable:  tmdbAvailable,
		Stats:          stats,
		Collection:     collection,
		Missing:        missing,
	})
	return nil
}

func (h *PersonHandler) resolveMetadataLanguage() string {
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

func (h *PersonHandler) fetchPersonWithCache(ctx context.Context, name, lang string) (*matching.TMDBPersonDetails, bool, bool) {
	var tmdbClient *matching.TMDBClient
	if h.pipeline != nil {
		tmdbClient = h.pipeline.TMDB()
	}
	if tmdbClient == nil {
		return nil, false, false
	}

	normName := matching.NormalizePersonName(name)
	if normName == "" {
		normName = strings.ToLower(name)
	}
	cacheKey := fmt.Sprintf("tmdb:person:%s:%s", strings.ToLower(lang), normName)

	if h.cache != nil {
		if val, ok := h.cache.Get(cacheKey); ok {
			if cached, ok := val.(*matching.TMDBPersonDetails); ok && cached != nil {
				return cached, true, true
			}
		}
	}

	tmdbCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	details, err := tmdbClient.ResolvePersonWithCredits(tmdbCtx, name, lang)
	if err != nil {
		log.Printf("person radar: tmdb lookup for %q: %v", name, err)
		return nil, true, false
	}

	// Cache successful upstream TMDB response without TagTitles so local
	// collection writes never evict the TMDB person payload.
	if details != nil && h.cache != nil {
		h.cache.SetWithTTL(cacheKey, details, personTMDBCacheTTL)
	}

	return details, true, true
}

type radarTMDBKey struct {
	titleType model.TitleType
	tmdbID    int64
}

func reconcilePersonRadar(
	personNames []string,
	details *matching.TMDBPersonDetails,
	tmdbMatched []model.Title,
	creditMatched []model.Title,
) ([]PersonCollectionItem, []PersonMissingWork) {
	normTargets := buildNormalizedNameSet(personNames)

	byTMDB := make(map[radarTMDBKey][]model.Title, len(tmdbMatched))
	for _, t := range tmdbMatched {
		if t.TMDBID != nil && *t.TMDBID > 0 {
			key := radarTMDBKey{titleType: t.Type, tmdbID: *t.TMDBID}
			byTMDB[key] = append(byTMDB[key], t)
		}
	}

	collection := []PersonCollectionItem{}
	missing := []PersonMissingWork{}
	seenTitleIDs := make(map[int64]bool, len(tmdbMatched)+len(creditMatched))
	seenMissingKeys := make(map[radarTMDBKey]bool)

	if details != nil {
		for _, credit := range details.Credits {
			titleType := credit.TitleType()
			key := radarTMDBKey{titleType: titleType, tmdbID: credit.TMDBID}

			if matchedTitles := byTMDB[key]; len(matchedTitles) > 0 {
				for _, lt := range matchedTitles {
					if seenTitleIDs[lt.ID] {
						continue
					}
					seenTitleIDs[lt.ID] = true

					localRoles, localChars := extractLocalPersonRoles(lt.Credits, normTargets)
					roles := mergeCanonicalRoles(credit.Roles, localRoles)
					chars := mergeUniqueStrings(credit.Characters, localChars)

					voteAvg := credit.VoteAverage
					if voteAvg == 0 && lt.TMDBRating != nil {
						voteAvg = *lt.TMDBRating
					}
					relDate := credit.ReleaseDate
					if relDate == "" && lt.ReleaseDate != nil {
						relDate = *lt.ReleaseDate
					}

					collection = append(collection, PersonCollectionItem{
						Title:       lt,
						Roles:       roles,
						Characters:  chars,
						Jobs:        slices.Clone(credit.Jobs),
						VoteAverage: voteAvg,
						Popularity:  credit.Popularity,
						ReleaseDate: relDate,
					})
				}
				continue
			}

			if seenMissingKeys[key] {
				continue
			}
			seenMissingKeys[key] = true

			roles := slices.Clone(credit.Roles)
			if roles == nil {
				roles = []string{}
			}
			missing = append(missing, PersonMissingWork{
				TMDBID:        credit.TMDBID,
				MediaType:     credit.MediaType,
				Type:          titleType,
				Title:         credit.Title,
				OriginalTitle: credit.OriginalTitle,
				ReleaseDate:   credit.ReleaseDate,
				Year:          credit.Year,
				CoverURL:      credit.CoverURL,
				Overview:      credit.Overview,
				VoteAverage:   credit.VoteAverage,
				Popularity:    credit.Popularity,
				IsAnime:       credit.IsAnime,
				Roles:         roles,
				Characters:    slices.Clone(credit.Characters),
				Jobs:          slices.Clone(credit.Jobs),
				EpisodeCount:  credit.EpisodeCount,
			})
		}
	}

	for _, lt := range creditMatched {
		if seenTitleIDs[lt.ID] {
			continue
		}
		seenTitleIDs[lt.ID] = true

		localRoles, localChars := extractLocalPersonRoles(lt.Credits, normTargets)
		var voteAvg float64
		if lt.TMDBRating != nil {
			voteAvg = *lt.TMDBRating
		}
		var relDate string
		if lt.ReleaseDate != nil {
			relDate = *lt.ReleaseDate
		}

		collection = append(collection, PersonCollectionItem{
			Title:       lt,
			Roles:       localRoles,
			Characters:  localChars,
			VoteAverage: voteAvg,
			ReleaseDate: relDate,
		})
	}

	sortPersonCollection(collection)
	sortPersonMissing(missing)

	return collection, missing
}

func computePersonRadarStats(collection []PersonCollectionItem, missing []PersonMissingWork) PersonRadarStats {
	totalWorks := len(collection) + len(missing)
	ownedCount := len(collection)
	completedCount := 0
	ratedCount := 0
	ratingSum := 0

	for i := range collection {
		t := &collection[i].Title
		if t.Status == model.TitleStatusCompleted {
			completedCount++
		}
		if t.MyRating != nil && *t.MyRating > 0 {
			ratedCount++
			ratingSum += *t.MyRating
		}
	}

	completionPct := 0
	if totalWorks > 0 {
		completionPct = int(math.Round(float64(completedCount) * 100.0 / float64(totalWorks)))
	}

	var averageRating *float64
	if ratedCount > 0 {
		avg := math.Round((float64(ratingSum)/float64(ratedCount))*10.0) / 10.0
		averageRating = &avg
	}

	return PersonRadarStats{
		TotalWorks:     totalWorks,
		OwnedCount:     ownedCount,
		CompletedCount: completedCount,
		CompletionPct:  completionPct,
		RatedCount:     ratedCount,
		AverageRating:  averageRating,
	}
}

func buildNormalizedNameSet(names []string) map[string]bool {
	set := make(map[string]bool, len(names))
	for _, n := range names {
		if norm := matching.NormalizePersonName(n); norm != "" {
			set[norm] = true
		}
	}
	return set
}

func extractLocalPersonRoles(creditsJSON *string, normTargets map[string]bool) ([]string, []string) {
	if creditsJSON == nil || len(normTargets) == 0 {
		return []string{}, nil
	}
	raw := strings.TrimSpace(*creditsJSON)
	if raw == "" || raw == "[]" {
		return []string{}, nil
	}

	var entries []struct {
		Name string `json:"name"`
		Role string `json:"role"`
	}
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		return []string{}, nil
	}

	roleSet := make(map[string]bool)
	var characters []string
	charSeen := make(map[string]bool)

	for _, entry := range entries {
		if strings.TrimSpace(entry.Name) == "" {
			continue
		}
		if !normTargets[matching.NormalizePersonName(entry.Name)] {
			continue
		}
		rawRole := strings.TrimSpace(entry.Role)
		switch {
		case strings.EqualFold(rawRole, "Director"):
			roleSet["director"] = true
		case strings.EqualFold(rawRole, "Writer"):
			roleSet["writer"] = true
		case strings.EqualFold(rawRole, "Composer"):
			roleSet["composer"] = true
		case rawRole == "":
			continue
		default:
			roleSet["actor"] = true
			if !strings.EqualFold(rawRole, "Actor") {
				key := strings.ToLower(rawRole)
				if !charSeen[key] {
					charSeen[key] = true
					characters = append(characters, rawRole)
				}
			}
		}
	}

	roles := make([]string, 0, len(roleSet))
	for _, cr := range canonicalRadarRoles {
		if roleSet[cr] {
			roles = append(roles, cr)
		}
	}
	return roles, characters
}

func mergeCanonicalRoles(a, b []string) []string {
	set := make(map[string]bool, len(a)+len(b))
	for _, r := range a {
		if r != "" {
			set[r] = true
		}
	}
	for _, r := range b {
		if r != "" {
			set[r] = true
		}
	}
	out := make([]string, 0, len(set))
	for _, cr := range canonicalRadarRoles {
		if set[cr] {
			out = append(out, cr)
		}
	}
	return out
}

func mergeUniqueStrings(a, b []string) []string {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(a)+len(b))
	var out []string
	appendFrom := func(src []string) {
		for _, item := range src {
			trimmed := strings.TrimSpace(item)
			if trimmed == "" {
				continue
			}
			key := strings.ToLower(trimmed)
			if !seen[key] {
				seen[key] = true
				out = append(out, trimmed)
			}
		}
	}
	appendFrom(a)
	appendFrom(b)
	return out
}

func compareYearDescUndatedLast(yearA, yearB int) int {
	switch {
	case yearA == 0 && yearB == 0:
		return 0
	case yearA == 0:
		return 1
	case yearB == 0:
		return -1
	default:
		return cmp.Compare(yearB, yearA)
	}
}

func sortPersonCollection(items []PersonCollectionItem) {
	slices.SortFunc(items, func(a, b PersonCollectionItem) int {
		if c := compareYearDescUndatedLast(a.Title.Year, b.Title.Year); c != 0 {
			return c
		}
		if c := cmp.Compare(b.ReleaseDate, a.ReleaseDate); c != 0 {
			return c
		}
		if c := cmp.Compare(strings.ToLower(a.Title.PrimaryName()), strings.ToLower(b.Title.PrimaryName())); c != 0 {
			return c
		}
		return cmp.Compare(a.Title.ID, b.Title.ID)
	})
}

func sortPersonMissing(items []PersonMissingWork) {
	slices.SortFunc(items, func(a, b PersonMissingWork) int {
		if c := compareYearDescUndatedLast(a.Year, b.Year); c != 0 {
			return c
		}
		if c := cmp.Compare(b.ReleaseDate, a.ReleaseDate); c != 0 {
			return c
		}
		if c := cmp.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)); c != 0 {
			return c
		}
		return cmp.Compare(a.TMDBID, b.TMDBID)
	})
}
