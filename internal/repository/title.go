package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
)

// ContinueWatchingItem represents a Watching title with episode progress.
type ContinueWatchingItem struct {
	ID              int64                 `json:"id"`
	Type            string                `json:"type"`
	IsAnime         bool                  `json:"is_anime"`
	CoverURL        *string               `json:"cover_url"`
	Name            string                `json:"name"`
	NextAirEpisode  *string               `json:"next_air_episode"`
	WatchedEpisodes int                   `json:"watched_episodes"`
	TotalEpisodes   int                   `json:"total_episodes"`
	LastWatchedAt   *string               `json:"last_watched_at"`
	WatchProviders  []model.WatchProvider `json:"watch_providers,omitempty"`
	SonarrID        *int64                `json:"sonarr_id,omitempty"`
	RadarrID        *int64                `json:"radarr_id,omitempty"`
	NextEpisode     *model.NextEpisode    `json:"next_episode,omitempty"`

	// Saga smart next-up (Lot 7)
	IsSagaNextUp    bool   `json:"is_saga_next_up,omitempty"`
	SagaSourceTitle string `json:"saga_source_title,omitempty"`
	SagaSourceID    int64  `json:"saga_source_id,omitempty"`
}

type UpcomingItem struct {
	ID             int64                 `json:"id"`
	Type           string                `json:"type"`
	IsAnime        bool                  `json:"is_anime"`
	CoverURL       *string               `json:"cover_url"`
	Name           string                `json:"name"`
	NextAirDate    string                `json:"next_air_date"`
	NextAirEpisode *string               `json:"next_air_episode"`
	Status         string                `json:"status"`
	WatchProviders []model.WatchProvider `json:"watch_providers,omitempty"`
	SonarrID       *int64                `json:"sonarr_id,omitempty"`
	RadarrID       *int64                `json:"radarr_id,omitempty"`
}

// CalendarEventItem represents an air event (episode or title) in the calendar.
type CalendarEventItem struct {
	ID             string                `json:"id"`
	TitleID        int64                 `json:"title_id"`
	TitleName      string                `json:"title_name"`
	Type           string                `json:"type"`
	IsAnime        bool                  `json:"is_anime"`
	CoverURL       *string               `json:"cover_url"`
	AirDate        string                `json:"air_date"`
	EpisodeID      *int64                `json:"episode_id,omitempty"`
	SeasonNumber   *int                  `json:"season_number,omitempty"`
	EpisodeNumber  *int                  `json:"episode_number,omitempty"`
	EpisodeName    *string               `json:"episode_name,omitempty"`
	NextAirEpisode *string               `json:"next_air_episode,omitempty"`
	Status         string                `json:"status"`
	WatchProviders []model.WatchProvider `json:"watch_providers,omitempty"`
	AccentHex      *string               `json:"accent_hex,omitempty"`
	Overview       *string               `json:"overview,omitempty"`
	SonarrID       *int64                `json:"sonarr_id,omitempty"`
	RadarrID       *int64                `json:"radarr_id,omitempty"`
}

// ArrQueueItem represents a title pending Radarr/Sonarr push.
type ArrQueueItem struct {
	ID       int64   `json:"id"`
	Type     string  `json:"type"`
	CoverURL *string `json:"cover_url"`
	Name     string  `json:"name"`
	IsAnime  bool    `json:"is_anime"`
	Year     int     `json:"year"`
	TMDBID   *int64  `json:"tmdb_id"`
	TVDBID   *int64  `json:"tvdb_id"`
}

type TitleRepository struct {
	db database.DBTX
}

func NewTitleRepository(db database.DBTX) *TitleRepository {
	return &TitleRepository{db: db}
}

type TitleUpdate struct {
	Status       *model.TitleStatus
	MatchStatus  *model.MatchStatus
	MyRating     *int
	SeriesStatus *model.SeriesStatus
	CoverURL     *string
	IMDBID       *string
	AniListID    *int64
	TMDBID       *int64
	TVDBID       *int64
	// Clear* flags force the corresponding external ID to NULL. A nil pointer
	// means "leave unchanged"; a set pointer means "set this value"; the Clear
	// flag is the third state — "erase". Used by the manual ID editor so a user
	// can remove a wrong ID for a platform that doesn't carry the title.
	ClearIMDBID    bool
	ClearAniListID bool
	ClearTMDBID    bool
	ClearTVDBID    bool
	// ClearCoverURL resets the cover to NULL — used when the TMDB/TVDB poster
	// source is removed so a later refresh re-derives it (e.g. from AniList).
	ClearCoverURL           bool
	ExternalSourceID        *string
	MatchSource             *string
	OriginalTitle           *string
	Type                    *model.TitleType
	IsAnime                 *bool
	Overview                *string
	Runtime                 *int
	TotalWatchMinutes       *int
	TMDBRating              *float64
	Credits                 *string
	AniListRating           *int
	Year                    *int
	ReleaseDate             *string
	NextAirDate             *string
	NextAirEpisode          *string
	AccentHex               *string
	SimklID                 *int64
	SimklSlug               *string
	RadarrID                *int64
	ClearRadarrID           bool
	SonarrID                *int64
	ClearSonarrID           bool
	ArrIgnored              *bool
	SonarrDeletedAt         *time.Time
	ClearSonarrDeletedAt    bool
	SetSonarrDeletedAt      bool
	DownloadedAt            *time.Time
	ClearDownloadedAt       bool
	SetDownloadedAt         bool
	WatchProviders          *string // JSON array of model.WatchProvider; "[]" clears
	TrailerKey              *string
	OriginCountry           *string // ISO-3166-1 alpha-2; sets titles.origin_country
	PersonalNotes           *string
	ClearPersonalNotes      bool
	CreditsRefreshedAt      *time.Time
	ClearCreditsRefreshedAt bool
	FirstWatchedAt          *time.Time
	ClearFirstWatchedAt     bool
	LastWatchedAt           *time.Time
	ClearLastWatchedAt      bool
}

func (r *TitleRepository) GetByID(id int64) (*model.Title, error) {
	title := &model.Title{}
	var firstWatchedAtStr, lastWatchedAtStr, lastRefreshedAtStr, creditsRefreshedAtStr, sonarrDeletedAtStr, downloadedAtStr *string
	var createdAtStr, updatedAtStr string
	var watchProvidersRaw *string
	query := `
		SELECT t.id, t.type, t.is_anime, t.year, t.cover_url, t.imdb_id, t.anilist_id, t.tmdb_id, t.tvdb_id, t.external_source_id,
		       t.my_rating, t.status, t.series_status, t.match_status, t.original_title, t.match_source, t.overview, t.runtime,
		       t.total_watch_minutes, t.tmdb_rating, t.credits, t.watch_providers, t.anilist_rating, t.release_date, t.next_air_date,
		       t.next_air_episode, t.first_watched_at, t.last_watched_at, t.last_refreshed_at, t.credits_refreshed_at, t.accent_hex, t.simkl_id, t.simkl_slug,
		       t.radarr_id, t.sonarr_id, t.arr_ignored, t.sonarr_deleted_at, t.downloaded_at, t.personal_notes, t.trailer_key, t.created_at, t.updated_at,
		       (CASE WHEN ` + caughtUpCond + ` THEN 1 ELSE 0 END) AS caught_up
		FROM titles t
		WHERE t.id = ?`
	err := r.db.QueryRow(query, id).
		Scan(&title.ID, &title.Type, &title.IsAnime, &title.Year, &title.CoverURL, &title.IMDBID, &title.AniListID, &title.TMDBID, &title.TVDBID,
			&title.ExternalSourceID, &title.MyRating, &title.Status, &title.SeriesStatus, &title.MatchStatus, &title.OriginalTitle, &title.MatchSource,
			&title.Overview, &title.Runtime, &title.TotalWatchMinutes, &title.TMDBRating, &title.Credits, &watchProvidersRaw, &title.AniListRating,
			&title.ReleaseDate, &title.NextAirDate, &title.NextAirEpisode, &firstWatchedAtStr, &lastWatchedAtStr, &lastRefreshedAtStr, &creditsRefreshedAtStr, &title.AccentHex, &title.SimklID, &title.SimklSlug, &title.RadarrID, &title.SonarrID, &title.ArrIgnored, &sonarrDeletedAtStr, &downloadedAtStr, &title.PersonalNotes, &title.TrailerKey, &createdAtStr, &updatedAtStr, &title.CaughtUp)
	if err != nil {
		return nil, fmt.Errorf("get title: %w", err)
	}
	title.CreatedAt = parseSQLiteTimeVal(createdAtStr)
	title.UpdatedAt = parseSQLiteTimeVal(updatedAtStr)
	title.FirstWatchedAt = parseSQLiteTime(firstWatchedAtStr)
	title.LastWatchedAt = parseSQLiteTime(lastWatchedAtStr)
	title.LastRefreshedAt = parseSQLiteTime(lastRefreshedAtStr)
	title.CreditsRefreshedAt = parseSQLiteTime(creditsRefreshedAtStr)
	title.SonarrDeletedAt = parseSQLiteTime(sonarrDeletedAtStr)
	title.DownloadedAt = parseSQLiteTime(downloadedAtStr)
	title.WatchProviders = parseWatchProviders(watchProvidersRaw)

	// Load names
	rows, err := r.db.Query(`SELECT id, title_id, name, language, is_primary FROM title_names WHERE title_id = ?`, id)
	if err != nil {
		return nil, fmt.Errorf("get title names: %w", err)
	}

	for rows.Next() {
		var n model.TitleName
		if err := rows.Scan(&n.ID, &n.TitleID, &n.Name, &n.Language, &n.IsPrimary); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan title name: %w", err)
		}
		title.Names = append(title.Names, n)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("iterate title names: %w", err)
	}
	rows.Close()

	// Load genres from title_genres
	genreRows, err := r.db.Query(`SELECT genre FROM title_genres WHERE title_id = ? ORDER BY genre`, id)
	if err != nil {
		return nil, fmt.Errorf("get title genres: %w", err)
	}
	for genreRows.Next() {
		var g string
		if err := genreRows.Scan(&g); err != nil {
			genreRows.Close()
			return nil, fmt.Errorf("scan genre: %w", err)
		}
		title.Genres = append(title.Genres, g)
	}
	if err := genreRows.Err(); err != nil {
		genreRows.Close()
		return nil, fmt.Errorf("iterate title genres: %w", err)
	}
	genreRows.Close()

	// Load franchise relations (side stories, movies, OVAs, spin-offs)
	rels, err := NewTitleRelationRepository(r.db).GetByTitleID(context.Background(), id)
	if err != nil {
		return nil, fmt.Errorf("get title relations: %w", err)
	}
	title.Relations = rels

	watchCount, err := r.computeWatchCount(id, title.Type)
	if err != nil {
		return nil, err
	}
	title.WatchCount = watchCount

	if title.Type == model.TitleTypeMovie {
		return title, nil
	}

	// Load seasons plain (no JOIN on season_external_ids — a season may have
	// multiple AniList parts, and a join would multiply rows). Parts are
	// loaded separately below once this cursor is closed (MaxOpenConns=1).
	seasonRows, err := r.db.Query(`
		SELECT s.id, s.title_id, s.season_number, s.total_episodes
		FROM seasons s
		WHERE s.title_id = ?
		ORDER BY s.season_number`, id)
	if err != nil {
		return nil, fmt.Errorf("get seasons: %w", err)
	}
	for seasonRows.Next() {
		var s model.Season
		if err := seasonRows.Scan(&s.ID, &s.TitleID, &s.SeasonNumber, &s.TotalEpisodes); err != nil {
			seasonRows.Close()
			return nil, fmt.Errorf("scan season: %w", err)
		}
		s.Episodes = []model.Episode{}
		title.Seasons = append(title.Seasons, s)
	}
	if err := seasonRows.Err(); err != nil {
		seasonRows.Close()
		return nil, fmt.Errorf("iterate seasons: %w", err)
	}
	seasonRows.Close()

	// Attach AniList parts (multiple per season for split-cour). Cursor above is
	// closed first (MaxOpenConns=1). Derive the primary-part aliases for
	// backward-compatible single-link consumers.
	parts := map[int64][]model.AniListPart{}
	pr, err := r.db.Query(`
		SELECT sei.season_id, sei.external_id, sei.anilist_average_score,
		       sei.anilist_episode_count, sei.anilist_start_date, sei.sort_order
		FROM season_external_ids sei
		JOIN seasons s ON s.id = sei.season_id
		WHERE s.title_id = ? AND sei.provider = 'anilist'
		ORDER BY (sei.sort_order IS NULL), sei.sort_order, (sei.anilist_start_date IS NULL), sei.anilist_start_date, sei.external_id`, id)
	if err != nil {
		return nil, fmt.Errorf("get season anilist parts: %w", err)
	}
	for pr.Next() {
		var sid int64
		var p model.AniListPart
		if err := pr.Scan(&sid, &p.ExternalID, &p.Score, &p.EpisodeCount, &p.StartDate, &p.SortOrder); err != nil {
			pr.Close()
			return nil, fmt.Errorf("scan season anilist part: %w", err)
		}
		parts[sid] = append(parts[sid], p)
	}
	if err := pr.Err(); err != nil {
		pr.Close()
		return nil, fmt.Errorf("iterate season anilist parts: %w", err)
	}
	pr.Close()
	for i := range title.Seasons {
		ps := parts[title.Seasons[i].ID]
		title.Seasons[i].AniListParts = ps
		if len(ps) > 0 {
			title.Seasons[i].AniListID = &ps[0].ExternalID
			title.Seasons[i].AniListAverageScore = ps[0].Score
		}
	}

	// Load all episodes in one query (seasons cursor is closed above; safe with MaxOpenConns=1)
	epRows, err := r.db.Query(`
		SELECT e.id, e.season_id, e.episode, e.name, e.overview, e.runtime, e.air_date, e.watched, e.first_watched_at, e.last_watched_at, CAST(e.downloaded_at AS TEXT), e.external_source_id
		FROM episodes e
		JOIN seasons s ON e.season_id = s.id
		WHERE s.title_id = ?
		ORDER BY s.season_number, e.episode`, id)
	if err != nil {
		return nil, fmt.Errorf("get episodes: %w", err)
	}
	grouped := make(map[int64][]model.Episode)
	for epRows.Next() {
		var e model.Episode
		var downloadedAtStr *string
		if err := epRows.Scan(&e.ID, &e.SeasonID, &e.Episode, &e.Name, &e.Overview, &e.Runtime, &e.AirDate, &e.Watched, &e.FirstWatchedAt, &e.LastWatchedAt, &downloadedAtStr, &e.ExternalSourceID); err != nil {
			epRows.Close()
			return nil, fmt.Errorf("scan episode: %w", err)
		}
		e.DownloadedAt = parseSQLiteTime(downloadedAtStr)
		grouped[e.SeasonID] = append(grouped[e.SeasonID], e)
	}
	if err := epRows.Err(); err != nil {
		epRows.Close()
		return nil, fmt.Errorf("iterate episodes: %w", err)
	}
	epRows.Close()
	for i := range title.Seasons {
		if eps, ok := grouped[title.Seasons[i].ID]; ok {
			title.Seasons[i].Episodes = eps
		}
	}

	// Load franchise, side story, and saga relations
	relRepo := NewTitleRelationRepository(r.db)
	if rels, err := relRepo.GetByTitleID(context.Background(), id); err == nil {
		title.Relations = rels
	}

	return title, nil
}

func (r *TitleRepository) computeWatchCount(titleID int64, titleType model.TitleType) (int, error) {
	var totalEvents, distinctEpisodes int
	err := r.db.QueryRow(
		`SELECT COUNT(*), COUNT(DISTINCT CASE WHEN episode_id IS NOT NULL THEN episode_id END) FROM watch_events WHERE title_id = ?`,
		titleID,
	).Scan(&totalEvents, &distinctEpisodes)
	if err != nil {
		return 0, fmt.Errorf("compute watch count: %w", err)
	}
	if titleType == model.TitleTypeMovie || distinctEpisodes == 0 {
		return totalEvents, nil
	}
	return int(math.Round(float64(totalEvents) / float64(distinctEpisodes))), nil
}

// TitleLite is a lean projection of a title used by background refresh and
// cover fetch flows. They iterate the entire library but only read external
// IDs, type/status flags, the cover URL and a display name — loading
// title_names / seasons / episodes via loadTitleRelations was allocating
// dozens of MB per daily refresh for nothing.
type TitleLite struct {
	ID           int64
	Type         model.TitleType
	IsAnime      bool
	Status       model.TitleStatus
	SeriesStatus *model.SeriesStatus
	CoverURL     *string
	TMDBID       *int64
	TVDBID       *int64
	AniListID    *int64
	PrimaryName  string
	// HasSyncedSeasons is true when at least one of the title's seasons carries a
	// total_episodes value — the marker that its episode list was fetched from
	// TMDB. False means the list was never synced (Simkl-imported or scrobble-only),
	// which lets the refresh backfill it even for completed/dropped titles.
	HasSyncedSeasons bool
}

// titleLiteCols is the column list for TitleLite scans, embedding
// displayNameExpr (which assumes the outer titles row is aliased `t`).
const titleLiteCols = `t.id, t.type, t.is_anime, t.status, t.series_status, t.cover_url,
		t.tmdb_id, t.tvdb_id, t.anilist_id,
		COALESCE(` + displayNameExpr + `, '') AS name,
		EXISTS(SELECT 1 FROM seasons s WHERE s.title_id = t.id AND s.total_episodes IS NOT NULL) AS has_synced_seasons`

func scanTitleLite(scanner interface {
	Scan(dest ...any) error
}, t *TitleLite) error {
	return scanner.Scan(
		&t.ID, &t.Type, &t.IsAnime, &t.Status, &t.SeriesStatus, &t.CoverURL,
		&t.TMDBID, &t.TVDBID, &t.AniListID,
		&t.PrimaryName,
		&t.HasSyncedSeasons,
	)
}

// ListAllForRefresh returns lean projections of every title for background
// refresh and cover-fetch loops. Skips loadTitleRelations.
func (r *TitleRepository) ListAllForRefresh(ctx context.Context) ([]TitleLite, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT `+titleLiteCols+`
		FROM titles t
		ORDER BY t.last_refreshed_at ASC NULLS FIRST, t.id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list titles for refresh: %w", err)
	}
	defer rows.Close()

	var titles []TitleLite
	for rows.Next() {
		var t TitleLite
		if err := scanTitleLite(rows, &t); err != nil {
			return nil, fmt.Errorf("scan title lite: %w", err)
		}
		titles = append(titles, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate titles for refresh: %w", err)
	}
	return titles, nil
}

// GetLiteByID returns the lean projection used by single-title refresh paths
// (admin RefreshOne, retry-from-task-queue) so they don't pay loadTitleRelations
// cost when they only need IDs/status/cover.
func (r *TitleRepository) GetLiteByID(ctx context.Context, id int64) (*TitleLite, error) {
	var t TitleLite
	err := scanTitleLite(r.db.QueryRowContext(ctx, `
		SELECT `+titleLiteCols+`
		FROM titles t WHERE t.id = ?`, id), &t)
	if err != nil {
		return nil, fmt.Errorf("get title lite: %w", err)
	}
	return &t, nil
}

// ListTitlesNeedingCreditsCatchUp returns up to limit completed or dropped
// titles with a TMDB ID whose extended credits have never been refreshed and
// whose stored credits are missing, invalid JSON, or lack any Writer/Composer
// entry, ordered oldest-refreshed first (never refreshed first).
func (r *TitleRepository) ListTitlesNeedingCreditsCatchUp(ctx context.Context, limit int) ([]TitleLite, error) {
	if limit <= 0 {
		return []TitleLite{}, nil
	}

	rows, err := r.db.QueryContext(ctx, `
		SELECT `+titleLiteCols+`
		FROM titles t
		WHERE t.status IN ('completed', 'dropped')
		  AND t.tmdb_id IS NOT NULL AND t.tmdb_id > 0
		  AND t.credits_refreshed_at IS NULL
		  AND (
		    CASE
		      WHEN t.credits IS NULL OR TRIM(t.credits) = '' OR t.credits = '[]' OR json_valid(t.credits) = 0 OR json_type(t.credits) != 'array'
		        THEN 1
		      WHEN EXISTS (
		        SELECT 1 FROM json_each(t.credits) je
		        WHERE je.type = 'object'
		          AND json_extract(je.value, '$.role') IN ('Writer', 'Composer')
		      )
		        THEN 0
		      ELSE 1
		    END
		  ) = 1
		ORDER BY t.last_refreshed_at ASC NULLS FIRST, t.id ASC
		LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("list titles needing credits catch-up: %w", err)
	}
	defer rows.Close()

	titles := make([]TitleLite, 0)
	for rows.Next() {
		var t TitleLite
		if err := scanTitleLite(rows, &t); err != nil {
			return nil, fmt.Errorf("scan credits catch-up title: %w", err)
		}
		titles = append(titles, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate credits catch-up titles: %w", err)
	}
	return titles, nil
}

// ListAll returns all titles with full relations (names, seasons, episodes). Used by background jobs.
func (r *TitleRepository) ListAll() ([]model.Title, error) {
	rows, err := r.db.Query(`SELECT id, type, is_anime, year, cover_url, imdb_id, anilist_id, tmdb_id, tvdb_id, external_source_id, my_rating, status, series_status, match_status, original_title, match_source, overview, runtime, total_watch_minutes, tmdb_rating, credits, anilist_rating, release_date, next_air_date, next_air_episode, last_watched_at, last_refreshed_at, credits_refreshed_at, accent_hex, simkl_id, simkl_slug, radarr_id, sonarr_id, arr_ignored, sonarr_deleted_at, downloaded_at, personal_notes, watch_providers, origin_country, created_at, updated_at FROM titles ORDER BY updated_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list all titles: %w", err)
	}

	var titles []model.Title
	for rows.Next() {
		var t model.Title
		var lastWatchedAtStr, lastRefreshedAtStr, creditsRefreshedAtStr, sonarrDeletedAtStr, downloadedAtStr, watchProvidersRaw *string
		if err := rows.Scan(&t.ID, &t.Type, &t.IsAnime, &t.Year, &t.CoverURL, &t.IMDBID, &t.AniListID, &t.TMDBID, &t.TVDBID,
			&t.ExternalSourceID, &t.MyRating, &t.Status, &t.SeriesStatus, &t.MatchStatus, &t.OriginalTitle, &t.MatchSource,
			&t.Overview, &t.Runtime, &t.TotalWatchMinutes, &t.TMDBRating, &t.Credits, &t.AniListRating,
			&t.ReleaseDate, &t.NextAirDate, &t.NextAirEpisode, &lastWatchedAtStr, &lastRefreshedAtStr, &creditsRefreshedAtStr, &t.AccentHex, &t.SimklID, &t.SimklSlug, &t.RadarrID, &t.SonarrID, &t.ArrIgnored, &sonarrDeletedAtStr, &downloadedAtStr, &t.PersonalNotes, &watchProvidersRaw, &t.OriginCountry, &t.CreatedAt, &t.UpdatedAt); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan title: %w", err)
		}
		t.LastWatchedAt = parseSQLiteTime(lastWatchedAtStr)
		t.LastRefreshedAt = parseSQLiteTime(lastRefreshedAtStr)
		t.CreditsRefreshedAt = parseSQLiteTime(creditsRefreshedAtStr)
		t.SonarrDeletedAt = parseSQLiteTime(sonarrDeletedAtStr)
		t.DownloadedAt = parseSQLiteTime(downloadedAtStr)
		t.WatchProviders = parseWatchProviders(watchProvidersRaw)
		titles = append(titles, t)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("iterate all titles: %w", err)
	}
	rows.Close()

	return r.loadTitleRelations(titles)
}

// ListRatedTitles retrieves all titles where my_rating IS NOT NULL AND my_rating > 0,
// loading primary title name and external IDs.
func (r *TitleRepository) ListRatedTitles(ctx context.Context) ([]model.Title, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, type, is_anime, year, cover_url, imdb_id, anilist_id, tmdb_id, tvdb_id, my_rating, status
		FROM titles
		WHERE my_rating IS NOT NULL AND my_rating > 0
		ORDER BY id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list rated titles: %w", err)
	}
	defer rows.Close()

	var titles []model.Title
	for rows.Next() {
		var t model.Title
		if err := rows.Scan(
			&t.ID, &t.Type, &t.IsAnime, &t.Year, &t.CoverURL,
			&t.IMDBID, &t.AniListID, &t.TMDBID, &t.TVDBID,
			&t.MyRating, &t.Status,
		); err != nil {
			return nil, fmt.Errorf("scan rated title: %w", err)
		}
		titles = append(titles, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate rated titles: %w", err)
	}
	rows.Close()

	if len(titles) == 0 {
		return titles, nil
	}

	titleMap := make(map[int64]*model.Title, len(titles))
	ids := make([]int64, len(titles))
	for i := range titles {
		ids[i] = titles[i].ID
		titleMap[titles[i].ID] = &titles[i]
	}

	const chunkSize = 500
	for i := 0; i < len(ids); i += chunkSize {
		end := i + chunkSize
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[i:end]

		placeholders := make([]string, len(chunk))
		args := make([]any, len(chunk))
		for j, id := range chunk {
			placeholders[j] = "?"
			args[j] = id
		}

		inClause := strings.Join(placeholders, ",")
		nameRows, err := r.db.QueryContext(ctx, `SELECT id, title_id, name, language, is_primary FROM title_names WHERE title_id IN (`+inClause+`) ORDER BY title_id, is_primary DESC`, args...)
		if err != nil {
			return nil, fmt.Errorf("get title names bulk: %w", err)
		}

		for nameRows.Next() {
			var n model.TitleName
			if err := nameRows.Scan(&n.ID, &n.TitleID, &n.Name, &n.Language, &n.IsPrimary); err != nil {
				nameRows.Close()
				return nil, fmt.Errorf("scan title name: %w", err)
			}
			if t, ok := titleMap[n.TitleID]; ok {
				t.Names = append(t.Names, n)
			}
		}
		if err := nameRows.Err(); err != nil {
			nameRows.Close()
			return nil, fmt.Errorf("iterate title names: %w", err)
		}
		nameRows.Close()
	}

	return titles, nil
}

// FindByRadarrID looks up a title by its linked Radarr ID.
func (r *TitleRepository) FindByRadarrID(radarrID int64) (*model.Title, error) {
	var id int64
	err := r.db.QueryRow(`SELECT id FROM titles WHERE radarr_id = ? LIMIT 1`, radarrID).Scan(&id)
	if err != nil {
		return nil, err
	}
	return r.GetByID(id)
}

// FindBySonarrID looks up a title by its linked Sonarr ID.
func (r *TitleRepository) FindBySonarrID(sonarrID int64) (*model.Title, error) {
	var id int64
	err := r.db.QueryRow(`SELECT id FROM titles WHERE sonarr_id = ? LIMIT 1`, sonarrID).Scan(&id)
	if err != nil {
		return nil, err
	}
	return r.GetByID(id)
}

// FindByExternalID looks up a title by external IDs (IMDB, TMDB, AniList, TVDB, external source ID).
// If titleType is non-nil, results are filtered by type (useful because TMDB IDs
// are only unique within a media type).
func (r *TitleRepository) FindByExternalID(imdbID *string, tmdbID *int64, externalSourceID *string, anilistID *int64, tvdbID *int64, titleType *model.TitleType) (*model.Title, error) {
	var conditions []string
	var args []any

	if imdbID != nil && *imdbID != "" {
		conditions = append(conditions, `imdb_id = ?`)
		args = append(args, *imdbID)
	}
	if tmdbID != nil && *tmdbID != 0 {
		conditions = append(conditions, `tmdb_id = ?`)
		args = append(args, *tmdbID)
	}
	if externalSourceID != nil && *externalSourceID != "" {
		conditions = append(conditions, `external_source_id = ?`)
		args = append(args, *externalSourceID)
	}
	if anilistID != nil && *anilistID != 0 {
		conditions = append(conditions, `anilist_id = ?`)
		args = append(args, *anilistID)
	}
	if tvdbID != nil && *tvdbID != 0 {
		conditions = append(conditions, `tvdb_id = ?`)
		args = append(args, *tvdbID)
	}

	if len(conditions) == 0 {
		return nil, sql.ErrNoRows
	}

	query := `SELECT id FROM titles WHERE (` + strings.Join(conditions, ` OR `) + `)`
	if titleType != nil {
		query += ` AND type = ?`
		args = append(args, *titleType)
	}
	query += ` LIMIT 1`

	var id int64
	if err := r.db.QueryRow(query, args...).Scan(&id); err != nil {
		return nil, err
	}

	return r.GetByID(id)
}

// FindByNameAndType looks up an existing title by exact (case-insensitive) name
// match across all its title_names, filtered by title type. If year > 0, an exact
// year match is required to prevent cross-matching adaptations or reboots across decades.
// If year <= 0, returns sql.ErrNoRows if more than one distinct title matches to guard
// against arbitrary LIMIT 1 selection when multiple local titles exist.
func (r *TitleRepository) FindByNameAndType(name string, titleType model.TitleType, year int) (*model.Title, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, sql.ErrNoRows
	}

	if year <= 0 {
		rows, err := r.db.Query(`SELECT DISTINCT t.id FROM titles t
JOIN title_names tn ON tn.title_id = t.id
WHERE tn.name = ? COLLATE NOCASE AND t.type = ?
LIMIT 2`, name, titleType)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		var ids []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return nil, err
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		if len(ids) != 1 {
			return nil, sql.ErrNoRows
		}
		return r.GetByID(ids[0])
	}

	query := `SELECT t.id FROM titles t
JOIN title_names tn ON tn.title_id = t.id
WHERE tn.name = ? COLLATE NOCASE AND t.type = ? AND t.year = ?
ORDER BY t.id ASC LIMIT 1`

	var id int64
	if err := r.db.QueryRow(query, name, titleType, year).Scan(&id); err != nil {
		return nil, err
	}

	return r.GetByID(id)
}

// parseWatchProviders decodes the titles.watch_providers JSON column. A NULL
// column, empty string, or malformed JSON yields an empty slice (never an error):
// a bad availability blob must never fail a title read.
func parseWatchProviders(raw *string) []model.WatchProvider {
	if raw == nil || *raw == "" {
		return nil
	}
	var providers []model.WatchProvider
	if err := json.Unmarshal([]byte(*raw), &providers); err != nil {
		return nil
	}
	return providers
}

// parseSQLiteTimeVal parses a SQLite datetime string into a time.Time.
// SQLite stores datetimes in UTC without a timezone marker; time.Parse returns
// UTC when no timezone is embedded, which is the expected behaviour here.
// Accepted formats: "2006-01-02 15:04:05" (SQLite default), RFC3339, or go-sqlite3 timestamp strings.
// Returns the zero time.Time if no format matches.
func parseSQLiteTimeVal(s string) time.Time {
	for _, layout := range []string{
		"2006-01-02 15:04:05",
		time.RFC3339,
		time.RFC3339Nano,
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05Z07:00",
		"2006-01-02 15:04:05.999999999",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

// parseSQLiteTime parses a nullable SQLite datetime string into a *time.Time.
func parseSQLiteTime(s *string) *time.Time {
	if s == nil {
		return nil
	}
	t := parseSQLiteTimeVal(*s)
	if t.IsZero() {
		return nil
	}
	return &t
}

// isUnairedOrTBA returns true if an episode has a placeholder title ("TBA", "TBD")
// or if its air date is strictly in the future.
func isUnairedOrTBA(name *string, airDate *string, today string) bool {
	if name != nil {
		trimmed := strings.TrimSpace(*name)
		if strings.EqualFold(trimmed, "TBA") || strings.EqualFold(trimmed, "TBD") {
			return true
		}
	}
	if airDate != nil {
		trimmedAirDate := strings.TrimSpace(*airDate)
		if trimmedAirDate != "" && today != "" && trimmedAirDate > today {
			return true
		}
	}
	return false
}

// HasUnwatchedEpisodes returns true if the title has at least one unwatched, aired, non-TBA episode.
func (r *TitleRepository) HasUnwatchedEpisodes(titleID int64) (bool, error) {
	query := `
		SELECT EXISTS(
			SELECT 1 FROM episodes e
			JOIN seasons s ON e.season_id = s.id
			WHERE s.title_id = ?
			  AND e.watched = 0
			  AND UPPER(TRIM(COALESCE(e.name, ''))) NOT IN ('TBA', 'TBD')
			  AND (e.air_date IS NULL OR e.air_date = '' OR e.air_date <= date('now'))
		)`
	var exists bool
	if err := r.db.QueryRow(query, titleID).Scan(&exists); err != nil {
		return false, fmt.Errorf("has unwatched episodes: %w", err)
	}
	return exists, nil
}

// HasWatchedEpisodes returns true if the title has at least one watched episode.
func (r *TitleRepository) HasWatchedEpisodes(titleID int64) (bool, error) {
	query := `
		SELECT EXISTS(
			SELECT 1 FROM episodes e
			JOIN seasons s ON e.season_id = s.id
			WHERE s.title_id = ? AND e.watched = 1
		)`
	var exists bool
	if err := r.db.QueryRow(query, titleID).Scan(&exists); err != nil {
		return false, fmt.Errorf("has watched episodes: %w", err)
	}
	return exists, nil
}

// GetUsedCoversInBatch returns a map containing the subset of filenames that are currently in use.
func (r *TitleRepository) GetUsedCoversInBatch(filenames []string) (map[string]bool, error) {
	if len(filenames) == 0 {
		return make(map[string]bool), nil
	}

	placeholders := make([]string, len(filenames))
	args := make([]any, len(filenames))
	for i, name := range filenames {
		placeholders[i] = "?"
		args[i] = name
	}

	query := fmt.Sprintf(`SELECT cover_url FROM titles WHERE cover_url IN (%s)`, strings.Join(placeholders, ","))
	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("get used covers in batch: %w", err)
	}
	defer rows.Close()

	used := make(map[string]bool)
	for rows.Next() {
		var url string
		if err := rows.Scan(&url); err != nil {
			return nil, fmt.Errorf("scan used cover: %w", err)
		}
		used[url] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate used covers: %w", err)
	}

	return used, nil
}

// ListContinueWatching returns Watching titles that have at least one aired unwatched episode,
// ordered by last_watched_at DESC. Display name priority: fr → en → (x-romaji → ja when anime) → any.
func (r *TitleRepository) ListContinueWatching() ([]ContinueWatchingItem, error) {
	query := `
		SELECT t.id, t.type, t.is_anime, t.cover_url,
		       COALESCE(` + displayNameExpr + `, '') AS name,
		       t.next_air_episode,
		       (SELECT COUNT(*) FROM episodes e JOIN seasons s ON e.season_id = s.id WHERE s.title_id = t.id AND e.watched = 1) AS watched_episodes,
		       (SELECT COUNT(*) FROM episodes e JOIN seasons s ON e.season_id = s.id WHERE s.title_id = t.id) AS total_episodes,
		       t.last_watched_at,
		       t.watch_providers,
		       t.sonarr_id,
		       t.radarr_id
		FROM titles t
		WHERE t.status = 'watching'
		  AND EXISTS (SELECT 1 FROM episodes e JOIN seasons s ON e.season_id = s.id WHERE s.title_id = t.id AND e.watched = 0 AND ` + airedEpisode + `)
		ORDER BY t.last_watched_at DESC`

	rows, err := r.db.Query(query)
	if err != nil {
		return nil, fmt.Errorf("list continue watching: %w", err)
	}
	defer rows.Close()

	var items []ContinueWatchingItem
	for rows.Next() {
		var item ContinueWatchingItem
		var watchProvidersRaw *string
		if err := rows.Scan(&item.ID, &item.Type, &item.IsAnime, &item.CoverURL, &item.Name, &item.NextAirEpisode,
			&item.WatchedEpisodes, &item.TotalEpisodes, &item.LastWatchedAt, &watchProvidersRaw,
			&item.SonarrID, &item.RadarrID); err != nil {
			return nil, fmt.Errorf("scan continue watching: %w", err)
		}
		item.WatchProviders = parseWatchProviders(watchProvidersRaw)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate continue watching: %w", err)
	}

	if len(items) > 0 {
		args := make([]any, len(items))
		placeholders := make([]string, len(items))
		for i, it := range items {
			args[i] = it.ID
			placeholders[i] = "?"
		}
		inClause := strings.Join(placeholders, ",")
		nextEpRows, err := r.db.Query(`
			SELECT title_id, ep_id, season_id, episode_number, season_number, ep_name, ep_air_date, ep_downloaded_at
			FROM (
				SELECT s.title_id, e.id AS ep_id, e.season_id, e.episode AS episode_number, s.season_number,
				       e.name AS ep_name, e.air_date AS ep_air_date, e.downloaded_at AS ep_downloaded_at,
					   ROW_NUMBER() OVER (PARTITION BY s.title_id ORDER BY s.season_number, e.episode) as rn
				FROM episodes e
				JOIN seasons s ON s.id = e.season_id
				WHERE s.title_id IN (`+inClause+`) AND e.watched = 0
			)
			WHERE rn = 1`, args...)
		if err == nil {
			defer nextEpRows.Close()
			itemMap := make(map[int64]*ContinueWatchingItem, len(items))
			for i := range items {
				itemMap[items[i].ID] = &items[i]
			}
			today := time.Now().Format("2006-01-02")
			for nextEpRows.Next() {
				var titleID int64
				var ne model.NextEpisode
				var downloadedAtStr *string
				if err := nextEpRows.Scan(&titleID, &ne.ID, &ne.SeasonID, &ne.Episode, &ne.SeasonNumber, &ne.Name, &ne.AirDate, &downloadedAtStr); err == nil {
					ne.DownloadedAt = parseSQLiteTime(downloadedAtStr)
					if isUnairedOrTBA(ne.Name, ne.AirDate, today) {
						ne.IsTBA = true
					}
					if it, ok := itemMap[titleID]; ok {
						it.NextEpisode = &ne
					}
				}
			}
		}
	}

	// Saga smart next-up resolution (Lot 7)
	var sagaSetting string
	err = r.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, SettingKeySagaChronologicalNextUp).Scan(&sagaSetting)
	sagaEnabled := err != nil || sagaSetting != "false"

	if sagaEnabled {
		seenTitleIDs := make(map[int64]bool, len(items))
		for _, it := range items {
			seenTitleIDs[it.ID] = true
		}

		type sagaCandidate struct {
			srcID   int64
			srcName string
			item    ContinueWatchingItem
		}

		sagaQuery := `
			SELECT
				t_src.id AS src_id,
				COALESCE(` + displayNameExprAlias("t_src") + `, '') AS src_name,
				mt.id AS mt_id,
				mt.type AS mt_type,
				mt.is_anime AS mt_is_anime,
				mt.cover_url AS mt_cover_url,
				COALESCE(` + displayNameExprAlias("mt") + `, '') AS mt_name,
				mt.next_air_episode AS mt_next_air_ep,
				0 AS mt_watched_episodes,
				mt.last_watched_at AS mt_last_watched_at,
				mt.watch_providers AS mt_watch_providers,
				mt.sonarr_id AS mt_sonarr_id,
				mt.radarr_id AS mt_radarr_id,
				mt.status AS mt_status
			FROM titles t_src
			JOIN title_relations tr ON tr.title_id = t_src.id
			LEFT JOIN seasons s ON s.id = tr.season_id
			LEFT JOIN titles mt_ani ON tr.provider = 'anilist' AND mt_ani.anilist_id = tr.external_id
			LEFT JOIN titles mt_tmdb ON tr.provider = 'tmdb' AND mt_tmdb.tmdb_id = tr.external_id
			LEFT JOIN titles mt_tvdb ON tr.provider = 'tvdb' AND mt_tvdb.tvdb_id = tr.external_id
			JOIN titles mt ON mt.id = COALESCE(mt_ani.id, mt_tmdb.id, mt_tvdb.id)
			WHERE t_src.status = 'completed'
			  AND (mt.status = 'plan_to_watch' OR (mt.status = 'watching' AND mt.type = 'movie'))
			ORDER BY
				t_src.last_watched_at DESC,
				t_src.updated_at DESC,
				t_src.id,
				(s.season_number IS NULL),
				s.season_number,
				tr.sort_order,
				tr.year,
				tr.title`

		sagaRows, err := r.db.Query(sagaQuery)
		if err == nil {
			var candidates []sagaCandidate
			for sagaRows.Next() {
				var sc sagaCandidate
				var watchProvidersRaw *string
				var mtStatus string
				if err := sagaRows.Scan(
					&sc.srcID, &sc.srcName,
					&sc.item.ID, &sc.item.Type, &sc.item.IsAnime, &sc.item.CoverURL, &sc.item.Name,
					&sc.item.NextAirEpisode, &sc.item.WatchedEpisodes,
					&sc.item.LastWatchedAt, &watchProvidersRaw,
					&sc.item.SonarrID, &sc.item.RadarrID, &mtStatus,
				); err == nil {
					sc.item.WatchProviders = parseWatchProviders(watchProvidersRaw)
					sc.item.IsSagaNextUp = true
					sc.item.SagaSourceTitle = sc.srcName
					sc.item.SagaSourceID = sc.srcID
					candidates = append(candidates, sc)
				}
			}
			sagaRows.Close()

			completedSeen := make(map[int64]bool)
			today := time.Now().Format("2006-01-02")
			for _, cand := range candidates {
				if completedSeen[cand.srcID] || seenTitleIDs[cand.item.ID] {
					continue
				}

				if cand.item.Type == "movie" {
					completedSeen[cand.srcID] = true
					seenTitleIDs[cand.item.ID] = true
					items = append(items, cand.item)
				} else {
					var ne model.NextEpisode
					var downloadedAtStr *string
					var totalEpisodes int
					epErr := r.db.QueryRow(`
						SELECT e.id, e.season_id, e.episode, s.season_number, e.name, e.air_date, e.downloaded_at,
						       (SELECT COUNT(*) FROM episodes ep JOIN seasons se ON ep.season_id = se.id WHERE se.title_id = s.title_id) AS total_episodes
						FROM episodes e
						JOIN seasons s ON s.id = e.season_id
						WHERE s.title_id = ? AND e.watched = 0 AND `+airedEpisode+`
						ORDER BY s.season_number, e.episode
						LIMIT 1`, cand.item.ID).Scan(&ne.ID, &ne.SeasonID, &ne.Episode, &ne.SeasonNumber, &ne.Name, &ne.AirDate, &downloadedAtStr, &totalEpisodes)
					if epErr == nil {
						ne.DownloadedAt = parseSQLiteTime(downloadedAtStr)
						if isUnairedOrTBA(ne.Name, ne.AirDate, today) {
							ne.IsTBA = true
						}
						cand.item.NextEpisode = &ne
						cand.item.TotalEpisodes = totalEpisodes
						completedSeen[cand.srcID] = true
						seenTitleIDs[cand.item.ID] = true
						items = append(items, cand.item)
					}
				}
			}
		}
	}

	return items, nil
}

// ListUpcoming returns Watching and PlanToWatch titles with next_air_date >= today,
// ordered by next_air_date ASC.
func (r *TitleRepository) ListUpcoming(today string) ([]UpcomingItem, error) {
	query := `
		SELECT t.id, t.type, t.is_anime, t.cover_url,
		       COALESCE(` + displayNameExpr + `, '') AS name,
		       t.next_air_date, t.next_air_episode, t.status,
		       t.watch_providers,
		       t.sonarr_id,
		       t.radarr_id
		FROM titles t
		WHERE (t.status IN ('watching', 'plan_to_watch') OR (t.status = 'completed' AND t.series_status = 'returning'))
		  AND t.next_air_date IS NOT NULL
		  AND t.next_air_date >= ?
		ORDER BY t.next_air_date ASC`

	rows, err := r.db.Query(query, today)
	if err != nil {
		return nil, fmt.Errorf("list upcoming: %w", err)
	}
	defer rows.Close()

	var items []UpcomingItem
	for rows.Next() {
		var item UpcomingItem
		var watchProvidersRaw *string
		if err := rows.Scan(&item.ID, &item.Type, &item.IsAnime, &item.CoverURL, &item.Name,
			&item.NextAirDate, &item.NextAirEpisode, &item.Status, &watchProvidersRaw,
			&item.SonarrID, &item.RadarrID); err != nil {
			return nil, fmt.Errorf("scan upcoming: %w", err)
		}
		item.WatchProviders = parseWatchProviders(watchProvidersRaw)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate upcoming: %w", err)
	}
	return items, nil
}

// ReviewCount returns the number of titles with match_status in ('pending_review', 'unconfirmed').
func (r *TitleRepository) ReviewCount(_ context.Context) (int, error) {
	var count int
	err := r.db.QueryRow(`SELECT COUNT(*) FROM titles WHERE match_status IN ('pending_review', 'unconfirmed')`).Scan(&count)
	return count, err
}

// ListCalendarEvents returns calendar events (unwatched episodes and title airings/releases)
// within the [from, to] date range for tracked titles (watching, plan_to_watch, or completed returning).
func (r *TitleRepository) ListCalendarEvents(from, to string) ([]CalendarEventItem, error) {
	if from == "" {
		from = "1970-01-01"
	}
	if to == "" {
		to = "2099-12-31"
	}

	var items []CalendarEventItem
	seen := make(map[string]bool)

	// 1. Query unwatched episodes with air_date in [from, to]
	epQuery := `
		SELECT e.id, e.episode, e.name, e.air_date, s.season_number,
		       t.id, t.type, t.is_anime, t.cover_url,
		       COALESCE(` + displayNameExpr + `, '') AS title_name,
		       t.status, t.watch_providers, t.accent_hex, t.overview,
		       t.sonarr_id, t.radarr_id
		FROM episodes e
		JOIN seasons s ON s.id = e.season_id
		JOIN titles t ON t.id = s.title_id
		WHERE (t.status IN ('watching', 'plan_to_watch') OR (t.status = 'completed' AND t.series_status = 'returning'))
		  AND e.air_date IS NOT NULL AND e.air_date != ''
		  AND e.air_date >= ? AND e.air_date <= ?
		  AND e.watched = 0
		ORDER BY e.air_date ASC, s.season_number ASC, e.episode ASC`

	epRows, err := r.db.Query(epQuery, from, to)
	if err != nil {
		return nil, fmt.Errorf("list calendar episodes: %w", err)
	}
	defer epRows.Close()

	for epRows.Next() {
		var epID int64
		var epNum int
		var epName *string
		var airDate string
		var seasonNum int
		var titleID int64
		var tType string
		var isAnime bool
		var coverURL *string
		var titleName string
		var status string
		var watchProvidersRaw *string
		var accentHex *string
		var overview *string
		var sonarrID *int64
		var radarrID *int64

		if err := epRows.Scan(&epID, &epNum, &epName, &airDate, &seasonNum,
			&titleID, &tType, &isAnime, &coverURL,
			&titleName, &status, &watchProvidersRaw, &accentHex, &overview,
			&sonarrID, &radarrID); err != nil {
			return nil, fmt.Errorf("scan calendar episode: %w", err)
		}

		item := CalendarEventItem{
			ID:             fmt.Sprintf("ep-%d", epID),
			TitleID:        titleID,
			TitleName:      titleName,
			Type:           tType,
			IsAnime:        isAnime,
			CoverURL:       coverURL,
			AirDate:        airDate,
			EpisodeID:      &epID,
			SeasonNumber:   &seasonNum,
			EpisodeNumber:  &epNum,
			EpisodeName:    epName,
			Status:         status,
			WatchProviders: parseWatchProviders(watchProvidersRaw),
			AccentHex:      accentHex,
			Overview:       overview,
			SonarrID:       sonarrID,
			RadarrID:       radarrID,
		}
		items = append(items, item)
		seen[fmt.Sprintf("%d-%s", titleID, airDate)] = true
	}
	if err := epRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate calendar episodes: %w", err)
	}

	// 2. Query title-level air dates (movies or series next_air_date without duplicate episode)
	titleQuery := `
		SELECT t.id, t.type, t.is_anime, t.cover_url,
		       COALESCE(` + displayNameExpr + `, '') AS title_name,
		       COALESCE(t.next_air_date, CASE WHEN t.type = 'movie' THEN t.release_date ELSE NULL END) AS air_date,
		       t.next_air_episode, t.status, t.watch_providers, t.accent_hex, t.overview,
		       t.sonarr_id, t.radarr_id
		FROM titles t
		WHERE (t.status IN ('watching', 'plan_to_watch') OR (t.status = 'completed' AND t.series_status = 'returning'))
		  AND (
		    (t.next_air_date IS NOT NULL AND t.next_air_date >= ? AND t.next_air_date <= ?)
		    OR (t.type = 'movie' AND t.release_date IS NOT NULL AND t.release_date >= ? AND t.release_date <= ?)
		  )
		ORDER BY air_date ASC`

	titleRows, err := r.db.Query(titleQuery, from, to, from, to)
	if err != nil {
		return nil, fmt.Errorf("list calendar titles: %w", err)
	}
	defer titleRows.Close()

	for titleRows.Next() {
		var titleID int64
		var tType string
		var isAnime bool
		var coverURL *string
		var titleName string
		var airDate string
		var nextAirEp *string
		var status string
		var watchProvidersRaw *string
		var accentHex *string
		var overview *string
		var sonarrID *int64
		var radarrID *int64

		if err := titleRows.Scan(&titleID, &tType, &isAnime, &coverURL,
			&titleName, &airDate, &nextAirEp, &status, &watchProvidersRaw,
			&accentHex, &overview, &sonarrID, &radarrID); err != nil {
			return nil, fmt.Errorf("scan calendar title: %w", err)
		}

		key := fmt.Sprintf("%d-%s", titleID, airDate)
		if seen[key] {
			continue
		}

		item := CalendarEventItem{
			ID:             fmt.Sprintf("title-%d-%s", titleID, airDate),
			TitleID:        titleID,
			TitleName:      titleName,
			Type:           tType,
			IsAnime:        isAnime,
			CoverURL:       coverURL,
			AirDate:        airDate,
			NextAirEpisode: nextAirEp,
			Status:         status,
			WatchProviders: parseWatchProviders(watchProvidersRaw),
			AccentHex:      accentHex,
			Overview:       overview,
			SonarrID:       sonarrID,
			RadarrID:       radarrID,
		}
		items = append(items, item)
		seen[key] = true
	}
	if err := titleRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate calendar titles: %w", err)
	}

	// Sort chronologically
	sort.Slice(items, func(i, j int) bool {
		if items[i].AirDate != items[j].AirDate {
			return items[i].AirDate < items[j].AirDate
		}
		if items[i].TitleName != items[j].TitleName {
			return items[i].TitleName < items[j].TitleName
		}
		s1, s2 := 0, 0
		if items[i].SeasonNumber != nil {
			s1 = *items[i].SeasonNumber
		}
		if items[j].SeasonNumber != nil {
			s2 = *items[j].SeasonNumber
		}
		if s1 != s2 {
			return s1 < s2
		}
		e1, e2 := 0, 0
		if items[i].EpisodeNumber != nil {
			e1 = *items[i].EpisodeNumber
		}
		if items[j].EpisodeNumber != nil {
			e2 = *items[j].EpisodeNumber
		}
		return e1 < e2
	})

	if items == nil {
		items = []CalendarEventItem{}
	}
	return items, nil
}

// ListByTMDBIDs returns all local titles matching any positive TMDB ID in tmdbIDs,
// chunked at 500 IDs for SQLite bind-parameter safety with light relation hydration.
func (r *TitleRepository) ListByTMDBIDs(ctx context.Context, tmdbIDs []int64) ([]model.Title, error) {
	return r.listByInt64Column(ctx, "t.tmdb_id", tmdbIDs, "t.id ASC")
}

// ListByPersonNames returns all local titles credited to any provided name
// (case-insensitive and accent-tolerant) via title_credits, without pagination caps.
func (r *TitleRepository) ListByPersonNames(ctx context.Context, names []string) ([]model.Title, error) {
	seenNames := make(map[string]bool, len(names))
	normNames := make([]string, 0, len(names))
	for _, name := range names {
		normName := normalizePersonText(name)
		if normName != "" && !seenNames[normName] {
			seenNames[normName] = true
			normNames = append(normNames, normName)
		}
	}
	if len(normNames) == 0 {
		return []model.Title{}, nil
	}

	const chunkSize = 500
	seenTitleIDs := make(map[int64]bool)
	var matchedIDs []int64

	for i := 0; i < len(normNames); i += chunkSize {
		end := min(i+chunkSize, len(normNames))
		chunk := normNames[i:end]

		placeholders := make([]string, len(chunk))
		args := make([]any, len(chunk))
		for j, n := range chunk {
			placeholders[j] = "?"
			args[j] = n
		}

		query := `SELECT DISTINCT title_id FROM title_credits WHERE name_norm IN (` + strings.Join(placeholders, ",") + `)`
		rows, err := r.db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, fmt.Errorf("list titles by person names: %w", err)
		}

		for rows.Next() {
			var titleID int64
			if err := rows.Scan(&titleID); err != nil {
				rows.Close()
				return nil, fmt.Errorf("scan title credits: %w", err)
			}
			if !seenTitleIDs[titleID] {
				seenTitleIDs[titleID] = true
				matchedIDs = append(matchedIDs, titleID)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("iterate title credits: %w", err)
		}
		rows.Close()
	}

	return r.listByInt64Column(ctx, "t.id", matchedIDs, "t.updated_at DESC, t.id ASC")
}

func (r *TitleRepository) listByInt64Column(ctx context.Context, column string, ids []int64, orderBy string) ([]model.Title, error) {
	if len(ids) == 0 {
		return []model.Title{}, nil
	}

	const chunkSize = 500
	seen := make(map[int64]bool, len(ids))
	unique := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	if len(unique) == 0 {
		return []model.Title{}, nil
	}

	titles := make([]model.Title, 0)
	for i := 0; i < len(unique); i += chunkSize {
		end := min(i+chunkSize, len(unique))
		chunk := unique[i:end]
		placeholders := make([]string, len(chunk))
		args := make([]any, len(chunk))
		for j, id := range chunk {
			placeholders[j] = "?"
			args[j] = id
		}
		query := `SELECT ` + titleSelectCols + ` FROM titles t WHERE ` + column + ` IN (` + strings.Join(placeholders, ",") + `) ORDER BY ` + orderBy
		rows, err := r.db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, fmt.Errorf("list titles by %s: %w", column, err)
		}
		for rows.Next() {
			var t model.Title
			if err := scanTitleRow(rows, &t); err != nil {
				rows.Close()
				return nil, fmt.Errorf("scan title by %s: %w", column, err)
			}
			titles = append(titles, t)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("iterate titles by %s: %w", column, err)
		}
		rows.Close()
	}

	return r.loadTitleRelationsLightChunked(titles)
}

func (r *TitleRepository) loadTitleRelationsLightChunked(titles []model.Title) ([]model.Title, error) {
	const chunkSize = 500
	if len(titles) <= chunkSize {
		return r.loadTitleRelationsLight(titles)
	}
	for i := 0; i < len(titles); i += chunkSize {
		end := min(i+chunkSize, len(titles))
		if _, err := r.loadTitleRelationsLight(titles[i:end]); err != nil {
			return nil, err
		}
	}
	return titles, nil
}
