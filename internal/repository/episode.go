package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
)

type EpisodeRepository struct {
	db database.DBTX
}

func NewEpisodeRepository(db database.DBTX) *EpisodeRepository {
	return &EpisodeRepository{db: db}
}

// EpisodeUpsert holds episode data for a batch upsert operation.
type EpisodeUpsert struct {
	EpisodeNumber int
	Name          string
	Overview      string
	Runtime       *int
	AirDate       string
}

func scanEpisode(scanner scannable) (model.Episode, error) {
	var e model.Episode
	var firstStr, lastStr, dlStr *string
	if err := scanner.Scan(
		&e.ID, &e.SeasonID, &e.Episode, &e.Name, &e.AirDate, &e.Watched,
		&firstStr, &lastStr, &dlStr, &e.ExternalSourceID,
	); err != nil {
		return model.Episode{}, err
	}
	e.FirstWatchedAt = parseSQLiteTime(firstStr)
	e.LastWatchedAt = parseSQLiteTime(lastStr)
	e.DownloadedAt = parseSQLiteTime(dlStr)
	return e, nil
}

func (r *EpisodeRepository) GetBySeasonID(seasonID int64) ([]model.Episode, error) {
	rows, err := r.db.Query(`SELECT id, season_id, episode, name, air_date, watched, first_watched_at, last_watched_at, downloaded_at, external_source_id FROM episodes WHERE season_id = ? ORDER BY episode`, seasonID)
	if err != nil {
		return nil, fmt.Errorf("get episodes: %w", err)
	}
	defer rows.Close()

	var episodes []model.Episode
	for rows.Next() {
		var e model.Episode
		if err := rows.Scan(&e.ID, &e.SeasonID, &e.Episode, &e.Name, &e.AirDate, &e.Watched, &e.FirstWatchedAt, &e.LastWatchedAt, &e.DownloadedAt, &e.ExternalSourceID); err != nil {
			return nil, fmt.Errorf("scan episode: %w", err)
		}
		episodes = append(episodes, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate episodes: %w", err)
	}
	return episodes, nil
}

func scanEpisodes(rows *sql.Rows) ([]model.Episode, error) {
	episodes := []model.Episode{}
	for rows.Next() {
		e, err := scanEpisode(rows)
		if err != nil {
			return nil, fmt.Errorf("scan episode: %w", err)
		}
		episodes = append(episodes, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate episodes: %w", err)
	}
	return episodes, nil
}

// GetByIDAndTitleID returns the episode for id if it belongs to titleID.
// Returns sql.ErrNoRows when missing or belonging to another title.
func (r *EpisodeRepository) GetByIDAndTitleID(ctx context.Context, id, titleID int64) (*model.Episode, error) {
	e, err := scanEpisode(r.db.QueryRowContext(ctx, `
		SELECT e.id, e.season_id, e.episode, e.name, e.air_date, e.watched,
		       CAST(e.first_watched_at AS TEXT), CAST(e.last_watched_at AS TEXT), CAST(e.downloaded_at AS TEXT), e.external_source_id
		FROM episodes e
		JOIN seasons s ON s.id = e.season_id
		WHERE e.id = ? AND s.title_id = ?`, id, titleID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sql.ErrNoRows
		}
		return nil, fmt.Errorf("get episode by id and title: %w", err)
	}
	return &e, nil
}

// ListRewatchableByTitleID returns all episodes eligible for a series-wide rewatch:
// already watched episodes across all seasons plus aired, non-TBA episodes in regular seasons (> 0).
func (r *EpisodeRepository) ListRewatchableByTitleID(ctx context.Context, titleID int64) ([]model.Episode, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT e.id, e.season_id, e.episode, e.name, e.air_date, e.watched,
		       CAST(e.first_watched_at AS TEXT), CAST(e.last_watched_at AS TEXT), CAST(e.downloaded_at AS TEXT), e.external_source_id
		FROM episodes e
		JOIN seasons s ON s.id = e.season_id
		WHERE s.title_id = ?
		  AND (
		    e.watched = 1
		    OR (
		      s.season_number > 0
		      AND UPPER(TRIM(COALESCE(e.name, ''))) NOT IN ('TBA', 'TBD')
		      AND (e.air_date IS NULL OR e.air_date = '' OR e.air_date <= date('now'))
		    )
		  )
		ORDER BY s.season_number ASC, e.episode ASC`, titleID)
	if err != nil {
		return nil, fmt.Errorf("list rewatchable episodes by title: %w", err)
	}
	defer rows.Close()

	return scanEpisodes(rows)
}

// ListRewatchableBySeasonID returns all episodes eligible for a season-scoped rewatch
// within titleID: already watched episodes plus aired, non-TBA episodes in that season.
func (r *EpisodeRepository) ListRewatchableBySeasonID(ctx context.Context, titleID, seasonID int64) ([]model.Episode, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT e.id, e.season_id, e.episode, e.name, e.air_date, e.watched,
		       CAST(e.first_watched_at AS TEXT), CAST(e.last_watched_at AS TEXT), CAST(e.downloaded_at AS TEXT), e.external_source_id
		FROM episodes e
		JOIN seasons s ON s.id = e.season_id
		WHERE s.id = ? AND s.title_id = ?
		  AND (
		    e.watched = 1
		    OR (
		      UPPER(TRIM(COALESCE(e.name, ''))) NOT IN ('TBA', 'TBD')
		      AND (e.air_date IS NULL OR e.air_date = '' OR e.air_date <= date('now'))
		    )
		  )
		ORDER BY e.episode ASC`, seasonID, titleID)
	if err != nil {
		return nil, fmt.Errorf("list rewatchable episodes by season: %w", err)
	}
	defer rows.Close()

	return scanEpisodes(rows)
}
