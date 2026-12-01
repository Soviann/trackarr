package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
)

type WatchEventRepository struct {
	db database.DBTX
}

func NewWatchEventRepository(db database.DBTX) *WatchEventRepository {
	return &WatchEventRepository{db: db}
}

func (r *WatchEventRepository) CountByTitleID(titleID int64) (int, error) {
	var count int
	err := r.db.QueryRow(`SELECT COUNT(*) FROM watch_events WHERE title_id = ?`, titleID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("watch_event: count by title: %w", err)
	}
	return count, nil
}

func (r *WatchEventRepository) ListByTitle(titleID int64) ([]model.WatchEvent, error) {
	rows, err := r.db.Query(`SELECT id, title_id, episode_id, source, raw_payload, created_at FROM watch_events WHERE title_id = ? ORDER BY created_at DESC LIMIT 500`, titleID)
	if err != nil {
		return nil, fmt.Errorf("list watch events: %w", err)
	}
	defer rows.Close()

	var events []model.WatchEvent
	for rows.Next() {
		var e model.WatchEvent
		if err := rows.Scan(&e.ID, &e.TitleID, &e.EpisodeID, &e.Source, &e.RawPayload, &e.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan watch event: %w", err)
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate watch events: %w", err)
	}
	return events, nil
}

func (r *WatchEventRepository) GetLatestCreatedAtBySource(source model.WatchEventSource) (*time.Time, error) {
	var t time.Time
	err := r.db.QueryRow(`SELECT created_at FROM watch_events WHERE source = ? ORDER BY created_at DESC LIMIT 1`, source).Scan(&t)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("watch_event: get latest by source: %w", err)
	}
	return &t, nil
}

// GetByIDAndTitleID fetches a single watch event scoped to titleID.
// Returns sql.ErrNoRows when missing or belonging to a different title.
func (r *WatchEventRepository) GetByIDAndTitleID(ctx context.Context, id, titleID int64) (*model.WatchEvent, error) {
	var e model.WatchEvent
	var createdAtStr string
	err := r.db.QueryRowContext(ctx,
		`SELECT id, title_id, episode_id, source, raw_payload, CAST(created_at AS TEXT)
		 FROM watch_events
		 WHERE id = ? AND title_id = ?`,
		id, titleID,
	).Scan(&e.ID, &e.TitleID, &e.EpisodeID, &e.Source, &e.RawPayload, &createdAtStr)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sql.ErrNoRows
		}
		return nil, fmt.Errorf("watch_event: get by id and title: %w", err)
	}
	e.CreatedAt = parseSQLiteTimeVal(createdAtStr)
	return &e, nil
}

// SummarizeByEpisodeID returns the event count and min/max timestamps for an episode.
func (r *WatchEventRepository) SummarizeByEpisodeID(ctx context.Context, episodeID int64) (count int, minAt, maxAt *time.Time, err error) {
	var minStr, maxStr *string
	err = r.db.QueryRowContext(ctx,
		`SELECT COUNT(*), MIN(COALESCE(datetime(created_at), created_at)), MAX(COALESCE(datetime(created_at), created_at))
		 FROM watch_events
		 WHERE episode_id = ?`,
		episodeID,
	).Scan(&count, &minStr, &maxStr)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("watch_event: summarize by episode: %w", err)
	}
	return count, parseSQLiteTime(minStr), parseSQLiteTime(maxStr), nil
}

// SummarizeByTitleID returns the event count and min/max timestamps for a title.
func (r *WatchEventRepository) SummarizeByTitleID(ctx context.Context, titleID int64) (count int, minAt, maxAt *time.Time, err error) {
	var minStr, maxStr *string
	err = r.db.QueryRowContext(ctx,
		`SELECT COUNT(*), MIN(COALESCE(datetime(created_at), created_at)), MAX(COALESCE(datetime(created_at), created_at))
		 FROM watch_events
		 WHERE title_id = ?`,
		titleID,
	).Scan(&count, &minStr, &maxStr)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("watch_event: summarize by title: %w", err)
	}
	return count, parseSQLiteTime(minStr), parseSQLiteTime(maxStr), nil
}
