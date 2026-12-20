package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/Soviann/trackarr/internal/database"
)

const defaultAniListCoverageLimit = 200

// AniListMissingSeasonItem describes an anime series season without an AniList mapping.
type AniListMissingSeasonItem struct {
	TitleID      int64  `json:"title_id"`
	TitleName    string `json:"title_name"`
	Year         int    `json:"year"`
	SeasonID     int64  `json:"season_id"`
	SeasonNumber int    `json:"season_number"`
}

// AniListMissingMovieItem describes an anime movie without a positive AniList ID.
type AniListMissingMovieItem struct {
	TitleID   int64  `json:"title_id"`
	TitleName string `json:"title_name"`
	Year      int    `json:"year"`
}

// AniListCoverage summarizes AniList mapping coverage across anime titles and seasons.
type AniListCoverage struct {
	MappedAnimeCount    int                        `json:"mapped_anime_count"`
	MissingSeasonsCount int                        `json:"missing_seasons_count"`
	MissingMoviesCount  int                        `json:"missing_movies_count"`
	MissingSeasons      []AniListMissingSeasonItem `json:"missing_seasons"`
	MissingMovies       []AniListMissingMovieItem  `json:"missing_movies"`
}

// AniListSeasonLookup identifies the local season linked to an AniList media ID.
type AniListSeasonLookup struct {
	SeasonID     int64 `json:"season_id"`
	TitleID      int64 `json:"title_id"`
	SeasonNumber int   `json:"season_number"`
}

// AniListCoverageRepository provides read-only queries for AniList mapping
// coverage, bulk push targets, and AniList-to-season lookups.
type AniListCoverageRepository struct {
	db database.DBTX
}

// NewAniListCoverageRepository creates a new AniListCoverageRepository.
func NewAniListCoverageRepository(db database.DBTX) *AniListCoverageRepository {
	return &AniListCoverageRepository{db: db}
}

// GetAniListCoverage returns exact AniList mapping counts alongside lists of
// unmapped anime seasons and movies capped at limit (default 200 when <= 0).
func (r *AniListCoverageRepository) GetAniListCoverage(ctx context.Context, limit int) (AniListCoverage, error) {
	if limit <= 0 {
		limit = defaultAniListCoverageLimit
	}

	cov := AniListCoverage{
		MissingSeasons: []AniListMissingSeasonItem{},
		MissingMovies:  []AniListMissingMovieItem{},
	}

	if err := r.db.QueryRowContext(ctx, `
		SELECT COUNT(DISTINCT t.id)
		FROM titles t
		WHERE t.is_anime = 1
		  AND (
		      (t.type = 'movie' AND t.anilist_id IS NOT NULL AND t.anilist_id > 0)
		      OR (t.type = 'series' AND EXISTS (
		          SELECT 1
		          FROM seasons s
		          JOIN season_external_ids sei ON sei.season_id = s.id
		          WHERE s.title_id = t.id AND sei.provider = ?
		      ))
		  )`, ProviderAniList).Scan(&cov.MappedAnimeCount); err != nil {
		return AniListCoverage{}, fmt.Errorf("count mapped anime: %w", err)
	}

	if err := r.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM seasons s
		JOIN titles t ON t.id = s.title_id
		WHERE t.is_anime = 1
		  AND t.type = 'series'
		  AND NOT EXISTS (
		      SELECT 1
		      FROM season_external_ids sei
		      WHERE sei.season_id = s.id AND sei.provider = ?
		  )`, ProviderAniList).Scan(&cov.MissingSeasonsCount); err != nil {
		return AniListCoverage{}, fmt.Errorf("count missing anilist seasons: %w", err)
	}

	if err := r.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM titles t
		WHERE t.is_anime = 1
		  AND t.type = 'movie'
		  AND (t.anilist_id IS NULL OR t.anilist_id = 0)`).Scan(&cov.MissingMoviesCount); err != nil {
		return AniListCoverage{}, fmt.Errorf("count missing anilist movies: %w", err)
	}

	seasonRows, err := r.db.QueryContext(ctx, `
		SELECT t.id, COALESCE(`+displayNameExpr+`, '') AS title_name, t.year, s.id, s.season_number
		FROM seasons s
		JOIN titles t ON t.id = s.title_id
		WHERE t.is_anime = 1
		  AND t.type = 'series'
		  AND NOT EXISTS (
		      SELECT 1
		      FROM season_external_ids sei
		      WHERE sei.season_id = s.id AND sei.provider = ?
		  )
		ORDER BY title_name ASC, t.id ASC, s.season_number ASC
		LIMIT ?`, ProviderAniList, limit)
	if err != nil {
		return AniListCoverage{}, fmt.Errorf("list missing anilist seasons: %w", err)
	}
	for seasonRows.Next() {
		var item AniListMissingSeasonItem
		if err := seasonRows.Scan(&item.TitleID, &item.TitleName, &item.Year, &item.SeasonID, &item.SeasonNumber); err != nil {
			seasonRows.Close()
			return AniListCoverage{}, fmt.Errorf("scan missing anilist season: %w", err)
		}
		cov.MissingSeasons = append(cov.MissingSeasons, item)
	}
	if err := seasonRows.Err(); err != nil {
		seasonRows.Close()
		return AniListCoverage{}, fmt.Errorf("iterate missing anilist seasons: %w", err)
	}
	seasonRows.Close()

	movieRows, err := r.db.QueryContext(ctx, `
		SELECT t.id, COALESCE(`+displayNameExpr+`, '') AS title_name, t.year
		FROM titles t
		WHERE t.is_anime = 1
		  AND t.type = 'movie'
		  AND (t.anilist_id IS NULL OR t.anilist_id = 0)
		ORDER BY title_name ASC, t.id ASC
		LIMIT ?`, limit)
	if err != nil {
		return AniListCoverage{}, fmt.Errorf("list missing anilist movies: %w", err)
	}
	for movieRows.Next() {
		var item AniListMissingMovieItem
		if err := movieRows.Scan(&item.TitleID, &item.TitleName, &item.Year); err != nil {
			movieRows.Close()
			return AniListCoverage{}, fmt.Errorf("scan missing anilist movie: %w", err)
		}
		cov.MissingMovies = append(cov.MissingMovies, item)
	}
	if err := movieRows.Err(); err != nil {
		movieRows.Close()
		return AniListCoverage{}, fmt.Errorf("iterate missing anilist movies: %w", err)
	}
	movieRows.Close()

	return cov, nil
}

// ListAniListPushableSeasons returns distinct season IDs with at least one
// AniList mapping in season_external_ids, ordered ascending.
func (r *AniListCoverageRepository) ListAniListPushableSeasons(ctx context.Context) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT DISTINCT sei.season_id
		FROM season_external_ids sei
		WHERE sei.provider = ?
		ORDER BY sei.season_id ASC`, ProviderAniList)
	if err != nil {
		return nil, fmt.Errorf("list pushable anilist seasons: %w", err)
	}
	defer rows.Close()

	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan pushable anilist season: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate pushable anilist seasons: %w", err)
	}
	return ids, nil
}

// ListAniListPushableMovies returns distinct anime movie title IDs with a
// positive anilist_id, ordered ascending.
func (r *AniListCoverageRepository) ListAniListPushableMovies(ctx context.Context) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT DISTINCT t.id
		FROM titles t
		WHERE t.type = 'movie'
		  AND t.is_anime = 1
		  AND t.anilist_id IS NOT NULL
		  AND t.anilist_id > 0
		ORDER BY t.id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list pushable anilist movies: %w", err)
	}
	defer rows.Close()

	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan pushable anilist movie: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate pushable anilist movies: %w", err)
	}
	return ids, nil
}

// FindSeasonByAniListID locates the season mapped to anilistID in
// season_external_ids, returning (nil, nil) when no match exists.
func (r *AniListCoverageRepository) FindSeasonByAniListID(ctx context.Context, anilistID int64) (*AniListSeasonLookup, error) {
	if anilistID <= 0 {
		return nil, nil
	}

	var out AniListSeasonLookup
	err := r.db.QueryRowContext(ctx, `
		SELECT s.id, s.title_id, s.season_number
		FROM season_external_ids sei
		JOIN seasons s ON s.id = sei.season_id
		WHERE sei.provider = ? AND sei.external_id = ?
		ORDER BY s.id ASC
		LIMIT 1`, ProviderAniList, strconv.FormatInt(anilistID, 10)).Scan(&out.SeasonID, &out.TitleID, &out.SeasonNumber)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find season by anilist id %d: %w", anilistID, err)
	}
	return &out, nil
}
