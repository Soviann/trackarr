package repository

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
)

const sqliteDateTimeFormat = "2006-01-02 15:04:05"

// WatchEventWriter performs write operations on watch events within a
// caller-owned transaction. Accepting only *sql.Tx makes "write to the pool
// without a transaction" a compile-time error — the same class of bug that
// used to surface as SQLite BUSY deadlocks or partially-applied writes.
type WatchEventWriter struct {
	tx *sql.Tx
}

func NewWatchEventWriter(tx *sql.Tx) *WatchEventWriter {
	database.MarkTxDirty(tx, database.TagTitles, database.TagStats, database.TagCalendar)
	return &WatchEventWriter{tx: tx}
}

func (w *WatchEventWriter) Create(ctx context.Context, event *model.WatchEvent) (int64, error) {
	if !event.CreatedAt.IsZero() {
		res, err := w.tx.ExecContext(ctx,
			`INSERT INTO watch_events (title_id, episode_id, source, raw_payload, created_at) VALUES (?, ?, ?, ?, ?)`,
			event.TitleID, event.EpisodeID, event.Source, event.RawPayload, event.CreatedAt.UTC().Format(sqliteDateTimeFormat),
		)
		if err != nil {
			return 0, fmt.Errorf("create watch event: %w", err)
		}
		return res.LastInsertId()
	}

	res, err := w.tx.ExecContext(ctx,
		`INSERT INTO watch_events (title_id, episode_id, source, raw_payload) VALUES (?, ?, ?, ?)`,
		event.TitleID, event.EpisodeID, event.Source, event.RawPayload,
	)
	if err != nil {
		return 0, fmt.Errorf("create watch event: %w", err)
	}
	return res.LastInsertId()
}

// BatchCreate inserts multiple watch events in uniform UTC SQLite format.
func (w *WatchEventWriter) BatchCreate(ctx context.Context, events []model.WatchEvent) error {
	if len(events) == 0 {
		return nil
	}

	nowStr := time.Now().UTC().Format(sqliteDateTimeFormat)
	const chunkSize = 500
	for start := 0; start < len(events); start += chunkSize {
		end := start + chunkSize
		if end > len(events) {
			end = len(events)
		}
		chunk := events[start:end]

		placeholders := make([]string, len(chunk))
		args := make([]any, 0, len(chunk)*5)
		for i, e := range chunk {
			createdAt := nowStr
			if !e.CreatedAt.IsZero() {
				createdAt = e.CreatedAt.UTC().Format(sqliteDateTimeFormat)
			}
			placeholders[i] = "(?, ?, ?, ?, ?)"
			args = append(args, e.TitleID, e.EpisodeID, e.Source, e.RawPayload, createdAt)
		}

		query := fmt.Sprintf("INSERT INTO watch_events (title_id, episode_id, source, raw_payload, created_at) VALUES %s",
			strings.Join(placeholders, ", "))
		if _, err := w.tx.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("batch create watch events: %w", err)
		}
	}
	return nil
}

// UpdateCreatedAt updates the created_at timestamp of a watch event scoped to titleID.
// Returns false when no matching event exists for the given id and titleID.
func (w *WatchEventWriter) UpdateCreatedAt(ctx context.Context, id, titleID int64, createdAt time.Time) (bool, error) {
	if createdAt.IsZero() {
		return false, fmt.Errorf("update watch event created_at: zero timestamp")
	}
	res, err := w.tx.ExecContext(ctx,
		`UPDATE watch_events SET created_at = ? WHERE id = ? AND title_id = ?`,
		createdAt.UTC().Format(sqliteDateTimeFormat), id, titleID,
	)
	if err != nil {
		return false, fmt.Errorf("update watch event created_at: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("update watch event created_at rows affected: %w", err)
	}
	return n > 0, nil
}

// Delete removes a watch event scoped to titleID.
// Returns false when no matching event exists for the given id and titleID.
func (w *WatchEventWriter) Delete(ctx context.Context, id, titleID int64) (bool, error) {
	res, err := w.tx.ExecContext(ctx,
		`DELETE FROM watch_events WHERE id = ? AND title_id = ?`,
		id, titleID,
	)
	if err != nil {
		return false, fmt.Errorf("delete watch event: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("delete watch event rows affected: %w", err)
	}
	return n > 0, nil
}
