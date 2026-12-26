package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Soviann/trackarr/internal/model"
)

const (
	// MaxNotificationLogRows caps the retained notification_log table size.
	MaxNotificationLogRows    = 100
	notificationLogTimeLayout = "2006-01-02 15:04:05"
)

// NotificationLogWriter performs transactional writes to notification_log.
// It intentionally does NOT call database.MarkTxDirty so notification log
// writes never evict title, stats, or calendar read caches.
type NotificationLogWriter struct {
	tx *sql.Tx
}

// NewNotificationLogWriter creates a NotificationLogWriter bound to tx.
func NewNotificationLogWriter(tx *sql.Tx) *NotificationLogWriter {
	return &NotificationLogWriter{tx: tx}
}

// Create inserts a notification log entry and prunes the table in the same
// transaction so only the MaxNotificationLogRows newest rows remain.
func (w *NotificationLogWriter) Create(ctx context.Context, entry *model.NotificationLog) (int64, error) {
	if entry == nil {
		return 0, errors.New("notification_log: create: entry is nil")
	}

	event := entry.Event
	if event == "" {
		event = "notification"
	}
	status := entry.Status
	if status == "" {
		status = model.NotificationStatusSent
	}

	deferredInt := 0
	if entry.Deferred {
		deferredInt = 1
	}

	var readAt any
	if entry.ReadAt != nil {
		readAt = entry.ReadAt.UTC().Format(notificationLogTimeLayout)
	}

	createdAt := entry.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	} else {
		createdAt = createdAt.UTC()
	}

	res, err := w.tx.ExecContext(ctx, `
		INSERT INTO notification_log (event, title, body, url, status, deferred, read_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, event, entry.Title, entry.Body, entry.URL, status, deferredInt, readAt, createdAt.Format(notificationLogTimeLayout))
	if err != nil {
		return 0, fmt.Errorf("notification_log: insert: %w", err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("notification_log: last insert id: %w", err)
	}

	if _, err := w.tx.ExecContext(ctx, `
		DELETE FROM notification_log
		WHERE id NOT IN (
			SELECT id FROM notification_log
			ORDER BY created_at DESC, id DESC
			LIMIT ?
		)
	`, MaxNotificationLogRows); err != nil {
		return 0, fmt.Errorf("notification_log: prune: %w", err)
	}

	return id, nil
}

// MarkRead marks a single unread notification entry as read and reports whether
// a row was updated.
func (w *NotificationLogWriter) MarkRead(ctx context.Context, id int64, now time.Time) (bool, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	res, err := w.tx.ExecContext(ctx,
		`UPDATE notification_log SET read_at = ? WHERE id = ? AND read_at IS NULL`,
		now.UTC().Format(notificationLogTimeLayout), id,
	)
	if err != nil {
		return false, fmt.Errorf("notification_log: mark read %d: %w", id, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("notification_log: mark read rows affected: %w", err)
	}
	return affected > 0, nil
}

// MarkAllRead marks all unread notification entries as read and returns the
// number of rows updated.
func (w *NotificationLogWriter) MarkAllRead(ctx context.Context, now time.Time) (int64, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	res, err := w.tx.ExecContext(ctx,
		`UPDATE notification_log SET read_at = ? WHERE read_at IS NULL`,
		now.UTC().Format(notificationLogTimeLayout),
	)
	if err != nil {
		return 0, fmt.Errorf("notification_log: mark all read: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("notification_log: mark all read rows affected: %w", err)
	}
	return affected, nil
}

// ResolveDeferred clears the deferred flag and updates status for the specified
// deferred entry IDs. Empty slices are a no-op.
func (w *NotificationLogWriter) ResolveDeferred(ctx context.Context, ids []int64, status string) error {
	if len(ids) == 0 {
		return nil
	}

	const chunkSize = 500
	for start := 0; start < len(ids); start += chunkSize {
		end := min(start+chunkSize, len(ids))
		chunk := ids[start:end]

		placeholders := make([]string, len(chunk))
		args := make([]any, 0, len(chunk)+1)
		args = append(args, status)
		for i, id := range chunk {
			placeholders[i] = "?"
			args = append(args, id)
		}

		query := `UPDATE notification_log SET deferred = 0, status = ? WHERE id IN (` + strings.Join(placeholders, ",") + `) AND deferred = 1`
		if _, err := w.tx.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("notification_log: resolve deferred: %w", err)
		}
	}
	return nil
}
