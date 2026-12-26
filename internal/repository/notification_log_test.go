package repository_test

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordingInvalidator struct {
	mu   sync.Mutex
	tags [][]string
}

func (r *recordingInvalidator) Invalidate(tags ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	copied := make([]string, len(tags))
	copy(copied, tags)
	r.tags = append(r.tags, copied)
}

func (r *recordingInvalidator) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tags = nil
}

func (r *recordingInvalidator) calls() [][]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.tags
}

func TestNotificationLogMigration_UpDownUp(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })

	require.NoError(t, database.Migrate(db))

	var tableName string
	err = db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='notification_log'`).Scan(&tableName)
	require.NoError(t, err)
	assert.Equal(t, "notification_log", tableName)

	rows, err := db.Query(`SELECT name FROM pragma_table_info('notification_log') ORDER BY cid`)
	require.NoError(t, err)
	var cols []string
	for rows.Next() {
		var col string
		require.NoError(t, rows.Scan(&col))
		cols = append(cols, col)
	}
	require.NoError(t, rows.Err())
	rows.Close()
	assert.Equal(t, []string{"id", "event", "title", "body", "url", "status", "deferred", "read_at", "created_at"}, cols)

	indexes := []string{
		"idx_notification_log_created_at",
		"idx_notification_log_unread",
		"idx_notification_log_deferred",
	}
	for _, idx := range indexes {
		var idxName string
		err = db.QueryRow(`SELECT name FROM sqlite_master WHERE type='index' AND name=?`, idx).Scan(&idxName)
		require.NoError(t, err, "index %s should exist", idx)
	}

	// CHECK constraint rejects deferred values outside 0/1.
	_, err = db.Exec(`INSERT INTO notification_log (title, body, deferred) VALUES ('t', 'b', 2)`)
	assert.Error(t, err)

	// Down migration 060 -> 059 removes indexes and table.
	require.NoError(t, database.MigrateTo(db, 59))
	err = db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='notification_log'`).Scan(&tableName)
	assert.ErrorIs(t, err, sql.ErrNoRows)
	for _, idx := range indexes {
		var idxName string
		err = db.QueryRow(`SELECT name FROM sqlite_master WHERE type='index' AND name=?`, idx).Scan(&idxName)
		assert.ErrorIs(t, err, sql.ErrNoRows, "index %s should be dropped", idx)
	}

	// Re-applying migrations restores table and indexes.
	require.NoError(t, database.Migrate(db))
	err = db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='notification_log'`).Scan(&tableName)
	require.NoError(t, err)
	for _, idx := range indexes {
		var idxName string
		err = db.QueryRow(`SELECT name FROM sqlite_master WHERE type='index' AND name=?`, idx).Scan(&idxName)
		require.NoError(t, err, "index %s should be restored", idx)
	}
}

func TestNotificationLogRepo_CreateDefaultsAndNilError(t *testing.T) {
	db := testutil.NewTestDB(t)
	repo := repository.NewNotificationLogRepository(db)

	// Error case: nil entry is rejected.
	err := database.WithTxContext(t.Context(), db, func(tx *sql.Tx) error {
		_, createErr := repository.NewNotificationLogWriter(tx).Create(t.Context(), nil)
		return createErr
	})
	require.Error(t, err)

	// Nominal case: empty event/status/created_at receive defaults and UTC timestamps.
	before := time.Now().UTC().Truncate(time.Second)
	var id int64
	err = database.WithTxContext(t.Context(), db, func(tx *sql.Tx) error {
		var createErr error
		id, createErr = repository.NewNotificationLogWriter(tx).Create(t.Context(), &model.NotificationLog{
			Title: "Episode ready",
			Body:  "S01E01 downloaded",
			URL:   "/title/42",
		})
		return createErr
	})
	require.NoError(t, err)
	assert.Positive(t, id)

	items, err := repo.ListRecent(t.Context(), 10)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, id, items[0].ID)
	assert.Equal(t, "notification", items[0].Event)
	assert.Equal(t, model.NotificationStatusSent, items[0].Status)
	assert.Equal(t, "Episode ready", items[0].Title)
	assert.Equal(t, "S01E01 downloaded", items[0].Body)
	assert.Equal(t, "/title/42", items[0].URL)
	assert.False(t, items[0].Deferred)
	assert.Nil(t, items[0].ReadAt)
	assert.False(t, items[0].CreatedAt.Before(before))
	assert.Equal(t, time.UTC, items[0].CreatedAt.Location())
}

func TestNotificationLogRepo_CreatePrunesTo100Newest(t *testing.T) {
	db := testutil.NewTestDB(t)
	repo := repository.NewNotificationLogRepository(db)

	base := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	const total = 105
	err := database.WithTxContext(t.Context(), db, func(tx *sql.Tx) error {
		w := repository.NewNotificationLogWriter(tx)
		for i := 1; i <= total; i++ {
			if _, createErr := w.Create(t.Context(), &model.NotificationLog{
				Event:     "media_downloaded",
				Title:     fmt.Sprintf("Title %03d", i),
				Body:      "ready",
				CreatedAt: base.Add(time.Duration(i) * time.Second),
			}); createErr != nil {
				return createErr
			}
		}
		return nil
	})
	require.NoError(t, err)

	items, err := repo.ListRecent(t.Context(), 150)
	require.NoError(t, err)
	require.Len(t, items, repository.MaxNotificationLogRows)
	assert.Equal(t, "Title 105", items[0].Title)
	assert.Equal(t, "Title 006", items[len(items)-1].Title)

	// Boundary: inserting a row older than the 100 newest rows is immediately pruned.
	err = database.WithTxContext(t.Context(), db, func(tx *sql.Tx) error {
		_, createErr := repository.NewNotificationLogWriter(tx).Create(t.Context(), &model.NotificationLog{
			Event:     "media_downloaded",
			Title:     "Stale Oldest",
			Body:      "old",
			CreatedAt: base.Add(-1 * time.Hour),
		})
		return createErr
	})
	require.NoError(t, err)

	items, err = repo.ListRecent(t.Context(), 100)
	require.NoError(t, err)
	require.Len(t, items, repository.MaxNotificationLogRows)
	assert.Equal(t, "Title 105", items[0].Title)
	assert.Equal(t, "Title 006", items[len(items)-1].Title)
}

func TestNotificationLogRepo_ListRecentEmptyAndClamp(t *testing.T) {
	db := testutil.NewTestDB(t)
	repo := repository.NewNotificationLogRepository(db)

	// Empty table returns non-nil empty slice.
	empty, err := repo.ListRecent(t.Context(), 50)
	require.NoError(t, err)
	assert.NotNil(t, empty)
	assert.Empty(t, empty)

	sameTime := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	err = database.WithTxContext(t.Context(), db, func(tx *sql.Tx) error {
		w := repository.NewNotificationLogWriter(tx)
		for i := 1; i <= 60; i++ {
			if _, createErr := w.Create(t.Context(), &model.NotificationLog{
				Title:     fmt.Sprintf("Item %02d", i),
				Body:      "body",
				CreatedAt: sameTime,
			}); createErr != nil {
				return createErr
			}
		}
		return nil
	})
	require.NoError(t, err)

	// limit <= 0 defaults to 50 and tie-breaks same created_at by id DESC.
	defaultItems, err := repo.ListRecent(t.Context(), 0)
	require.NoError(t, err)
	require.Len(t, defaultItems, 50)
	assert.Equal(t, "Item 60", defaultItems[0].Title)
	assert.Equal(t, "Item 11", defaultItems[49].Title)

	negItems, err := repo.ListRecent(t.Context(), -5)
	require.NoError(t, err)
	assert.Len(t, negItems, 50)

	// Explicit small limit respected.
	smallItems, err := repo.ListRecent(t.Context(), 5)
	require.NoError(t, err)
	assert.Len(t, smallItems, 5)
}

func TestNotificationLogRepo_ReadStateExistsAndUnread(t *testing.T) {
	db := testutil.NewTestDB(t)
	repo := repository.NewNotificationLogRepository(db)

	t1 := time.Date(2026, 6, 2, 8, 0, 0, 0, time.UTC)
	readTime := time.Date(2026, 6, 2, 9, 0, 0, 0, time.UTC)
	allReadTime := time.Date(2026, 6, 2, 10, 0, 0, 0, time.UTC)

	var ids [3]int64
	err := database.WithTxContext(t.Context(), db, func(tx *sql.Tx) error {
		w := repository.NewNotificationLogWriter(tx)
		for i := 0; i < 3; i++ {
			id, createErr := w.Create(t.Context(), &model.NotificationLog{
				Title:     fmt.Sprintf("Alert %d", i+1),
				Body:      "body",
				CreatedAt: t1.Add(time.Duration(i) * time.Minute),
			})
			if createErr != nil {
				return createErr
			}
			ids[i] = id
		}
		return nil
	})
	require.NoError(t, err)

	exists, err := repo.Exists(t.Context(), ids[0])
	require.NoError(t, err)
	assert.True(t, exists)

	missing, err := repo.Exists(t.Context(), 99999)
	require.NoError(t, err)
	assert.False(t, missing)

	negExists, err := repo.Exists(t.Context(), -1)
	require.NoError(t, err)
	assert.False(t, negExists)

	unread, err := repo.CountUnread(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 3, unread)

	// MarkRead marks one unread row and returns true.
	var changed bool
	err = database.WithTxContext(t.Context(), db, func(tx *sql.Tx) error {
		var markErr error
		changed, markErr = repository.NewNotificationLogWriter(tx).MarkRead(t.Context(), ids[0], readTime)
		return markErr
	})
	require.NoError(t, err)
	assert.True(t, changed)

	// Second MarkRead on already-read row is idempotent and returns false.
	err = database.WithTxContext(t.Context(), db, func(tx *sql.Tx) error {
		var markErr error
		changed, markErr = repository.NewNotificationLogWriter(tx).MarkRead(t.Context(), ids[0], allReadTime)
		return markErr
	})
	require.NoError(t, err)
	assert.False(t, changed)

	// Unknown ID returns false without error.
	err = database.WithTxContext(t.Context(), db, func(tx *sql.Tx) error {
		var markErr error
		changed, markErr = repository.NewNotificationLogWriter(tx).MarkRead(t.Context(), 99999, allReadTime)
		return markErr
	})
	require.NoError(t, err)
	assert.False(t, changed)

	unread, err = repo.CountUnread(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 2, unread)

	// MarkAllRead updates only the remaining 2 unread rows and preserves ids[0]'s read_at.
	var count int64
	err = database.WithTxContext(t.Context(), db, func(tx *sql.Tx) error {
		var markErr error
		count, markErr = repository.NewNotificationLogWriter(tx).MarkAllRead(t.Context(), allReadTime)
		return markErr
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)

	// Subsequent MarkAllRead returns 0.
	err = database.WithTxContext(t.Context(), db, func(tx *sql.Tx) error {
		var markErr error
		count, markErr = repository.NewNotificationLogWriter(tx).MarkAllRead(t.Context(), allReadTime)
		return markErr
	})
	require.NoError(t, err)
	assert.Equal(t, int64(0), count)

	unread, err = repo.CountUnread(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 0, unread)

	items, err := repo.ListRecent(t.Context(), 10)
	require.NoError(t, err)
	require.Len(t, items, 3)
	// items are newest first: ids[2], ids[1], ids[0]
	require.NotNil(t, items[0].ReadAt)
	require.NotNil(t, items[2].ReadAt)
	assert.Equal(t, allReadTime, *items[0].ReadAt)
	assert.Equal(t, readTime, *items[2].ReadAt)
}

func TestNotificationLogRepo_DeferredLifecycleAndChunking(t *testing.T) {
	db := testutil.NewTestDB(t)
	repo := repository.NewNotificationLogRepository(db)

	empty, err := repo.ListDeferred(t.Context())
	require.NoError(t, err)
	assert.NotNil(t, empty)
	assert.Empty(t, empty)

	base := time.Date(2026, 6, 3, 23, 30, 0, 0, time.UTC)
	var def1, def2, def3, normal int64
	err = database.WithTxContext(t.Context(), db, func(tx *sql.Tx) error {
		w := repository.NewNotificationLogWriter(tx)
		var createErr error
		def2, createErr = w.Create(t.Context(), &model.NotificationLog{
			Event: "media_downloaded", Title: "Second", Body: "b2",
			Status: model.NotificationStatusDeferred, Deferred: true,
			CreatedAt: base.Add(2 * time.Minute),
		})
		require.NoError(t, createErr)
		def1, createErr = w.Create(t.Context(), &model.NotificationLog{
			Event: "media_downloaded", Title: "First", Body: "b1",
			Status: model.NotificationStatusDeferred, Deferred: true,
			CreatedAt: base.Add(1 * time.Minute),
		})
		require.NoError(t, createErr)
		def3, createErr = w.Create(t.Context(), &model.NotificationLog{
			Event: "media_downloaded", Title: "Untouched", Body: "b3",
			Status: model.NotificationStatusDeferred, Deferred: true,
			CreatedAt: base.Add(3 * time.Minute),
		})
		require.NoError(t, createErr)
		normal, createErr = w.Create(t.Context(), &model.NotificationLog{
			Event: "media_downloaded", Title: "Already Sent", Body: "b4",
			Status: model.NotificationStatusSent, Deferred: false,
			CreatedAt: base.Add(4 * time.Minute),
		})
		return createErr
	})
	require.NoError(t, err)

	deferred, err := repo.ListDeferred(t.Context())
	require.NoError(t, err)
	require.Len(t, deferred, 3)
	// Oldest first ordering.
	assert.Equal(t, []int64{def1, def2, def3}, []int64{deferred[0].ID, deferred[1].ID, deferred[2].ID})

	// Empty IDs slice is a safe no-op.
	err = database.WithTxContext(t.Context(), db, func(tx *sql.Tx) error {
		return repository.NewNotificationLogWriter(tx).ResolveDeferred(t.Context(), nil, model.NotificationStatusSent)
	})
	require.NoError(t, err)

	// Pass > 500 IDs (padding with nonexistent high IDs) to exercise SQL chunking.
	batchIDs := make([]int64, 0, 550)
	batchIDs = append(batchIDs, def1, normal)
	for i := int64(10000); i < 10547; i++ {
		batchIDs = append(batchIDs, i)
	}
	batchIDs = append(batchIDs, def2)

	err = database.WithTxContext(t.Context(), db, func(tx *sql.Tx) error {
		return repository.NewNotificationLogWriter(tx).ResolveDeferred(t.Context(), batchIDs, model.NotificationStatusSent)
	})
	require.NoError(t, err)

	deferred, err = repo.ListDeferred(t.Context())
	require.NoError(t, err)
	require.Len(t, deferred, 1)
	assert.Equal(t, def3, deferred[0].ID)

	items, err := repo.ListRecent(t.Context(), 10)
	require.NoError(t, err)
	byID := make(map[int64]model.NotificationLog, len(items))
	for _, it := range items {
		byID[it.ID] = it
	}
	assert.False(t, byID[def1].Deferred)
	assert.Equal(t, model.NotificationStatusSent, byID[def1].Status)
	assert.False(t, byID[def2].Deferred)
	assert.Equal(t, model.NotificationStatusSent, byID[def2].Status)
	assert.True(t, byID[def3].Deferred)
	assert.Equal(t, model.NotificationStatusDeferred, byID[def3].Status)
	assert.False(t, byID[normal].Deferred)
	assert.Equal(t, model.NotificationStatusSent, byID[normal].Status)
}

func TestNotificationLogWriter_DoesNotInvalidateReadCaches(t *testing.T) {
	db := testutil.NewTestDB(t)
	inv := &recordingInvalidator{}
	database.SetInvalidator(inv)
	t.Cleanup(func() { database.SetInvalidator(nil) })

	// Sanity check: SettingWriter still invalidates tags as expected.
	err := database.WithTxContext(t.Context(), db, func(tx *sql.Tx) error {
		return repository.NewSettingWriter(tx).Set(t.Context(), repository.SettingKeyNotifQuietEnabled, "true")
	})
	require.NoError(t, err)
	require.Len(t, inv.calls(), 1)
	assert.ElementsMatch(t, []string{database.TagTitles, database.TagStats, database.TagCalendar}, inv.calls()[0])

	inv.reset()

	// All NotificationLogWriter mutations must leave read caches untouched.
	var id int64
	err = database.WithTxContext(t.Context(), db, func(tx *sql.Tx) error {
		w := repository.NewNotificationLogWriter(tx)
		var createErr error
		id, createErr = w.Create(t.Context(), &model.NotificationLog{
			Title:    "Quiet alert",
			Body:     "deferred",
			Status:   model.NotificationStatusDeferred,
			Deferred: true,
		})
		return createErr
	})
	require.NoError(t, err)

	err = database.WithTxContext(t.Context(), db, func(tx *sql.Tx) error {
		return repository.NewNotificationLogWriter(tx).ResolveDeferred(t.Context(), []int64{id}, model.NotificationStatusSent)
	})
	require.NoError(t, err)

	err = database.WithTxContext(t.Context(), db, func(tx *sql.Tx) error {
		_, markErr := repository.NewNotificationLogWriter(tx).MarkRead(t.Context(), id, time.Now().UTC())
		return markErr
	})
	require.NoError(t, err)

	err = database.WithTxContext(t.Context(), db, func(tx *sql.Tx) error {
		_, markErr := repository.NewNotificationLogWriter(tx).MarkAllRead(context.Background(), time.Now().UTC())
		return markErr
	})
	require.NoError(t, err)

	assert.Empty(t, inv.calls(), "NotificationLogWriter must never mark read cache tags dirty")
}

func TestSettingKeys_QuietHoursConstants(t *testing.T) {
	assert.Equal(t, "notif_quiet_enabled", repository.SettingKeyNotifQuietEnabled)
	assert.Equal(t, "notif_quiet_start", repository.SettingKeyNotifQuietStart)
	assert.Equal(t, "notif_quiet_end", repository.SettingKeyNotifQuietEnd)
	assert.Equal(t, "notif_morning_digest", repository.SettingKeyNotifMorningDigest)
}
