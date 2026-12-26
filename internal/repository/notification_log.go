package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
)

const defaultNotificationLogLimit = 50

// NotificationLogRepository provides read access to the in-app notification log.
type NotificationLogRepository struct {
	db database.DBTX
}

// NewNotificationLogRepository creates a new NotificationLogRepository.
func NewNotificationLogRepository(db database.DBTX) *NotificationLogRepository {
	return &NotificationLogRepository{db: db}
}

// ListRecent returns the most recent notification log entries, newest first.
// Limits <= 0 default to 50 and limits > MaxNotificationLogRows are clamped to MaxNotificationLogRows.
func (r *NotificationLogRepository) ListRecent(ctx context.Context, limit int) ([]model.NotificationLog, error) {
	if limit <= 0 {
		limit = defaultNotificationLogLimit
	} else if limit > MaxNotificationLogRows {
		limit = MaxNotificationLogRows
	}

	rows, err := r.db.QueryContext(ctx, `
		SELECT id, event, title, body, url, status, deferred, read_at, created_at
		FROM notification_log
		ORDER BY created_at DESC, id DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, fmt.Errorf("notification_log: list recent: %w", err)
	}
	defer rows.Close()

	return scanNotificationLogRows(rows, "list recent")
}

// CountUnread returns the number of unread notification log entries.
func (r *NotificationLogRepository) CountUnread(ctx context.Context) (int, error) {
	var count int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM notification_log WHERE read_at IS NULL`).Scan(&count); err != nil {
		return 0, fmt.Errorf("notification_log: count unread: %w", err)
	}
	return count, nil
}

// ListDeferred returns all deferred notification log entries ordered oldest first.
func (r *NotificationLogRepository) ListDeferred(ctx context.Context) ([]model.NotificationLog, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, event, title, body, url, status, deferred, read_at, created_at
		FROM notification_log
		WHERE deferred = 1
		ORDER BY created_at ASC, id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("notification_log: list deferred: %w", err)
	}
	defer rows.Close()

	return scanNotificationLogRows(rows, "list deferred")
}

// Exists reports whether a notification log entry with the given ID exists.
func (r *NotificationLogRepository) Exists(ctx context.Context, id int64) (bool, error) {
	var found int
	err := r.db.QueryRowContext(ctx, `SELECT 1 FROM notification_log WHERE id = ? LIMIT 1`, id).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("notification_log: exists %d: %w", id, err)
	}
	return true, nil
}

func scanNotificationLogRows(rows *sql.Rows, op string) ([]model.NotificationLog, error) {
	items := make([]model.NotificationLog, 0)
	for rows.Next() {
		var item model.NotificationLog
		var deferredInt int
		var readAtStr *string
		var createdAtStr string
		if err := rows.Scan(
			&item.ID, &item.Event, &item.Title, &item.Body, &item.URL,
			&item.Status, &deferredInt, &readAtStr, &createdAtStr,
		); err != nil {
			return nil, fmt.Errorf("notification_log: scan (%s): %w", op, err)
		}
		item.Deferred = deferredInt != 0
		item.ReadAt = parseSQLiteTime(readAtStr)
		item.CreatedAt = parseSQLiteTimeVal(createdAtStr)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("notification_log: iterate (%s): %w", op, err)
	}
	return items, nil
}
