package repository_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTaskRepository_ResetRunning(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	repo := repository.NewTaskRepository(db)

	testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 1}`, nil)
	testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 2}`, nil)

	tasks := testutil.FetchDueTasks(t, db, 10)
	assert.Len(t, tasks, 2)
	for _, task := range tasks {
		assert.Equal(t, model.TaskStatusRunning, task.Status)
	}

	pending, err := repo.ListPending()
	require.NoError(t, err)
	assert.Len(t, pending, 2)
	for _, task := range pending {
		assert.Equal(t, model.TaskStatusRunning, task.Status)
	}

	testutil.ResetRunningTasks(t, db)

	pending, err = repo.ListPending()
	require.NoError(t, err)
	assert.Len(t, pending, 2)
	for _, task := range pending {
		assert.Equal(t, model.TaskStatusPending, task.Status)
	}
}

func TestTaskRepository_FetchDue_WakeSleeping(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	repo := repository.NewTaskRepository(db)

	id := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 1}`, nil)

	// Force sleep on first fail by capping max_attempts at 1.
	_, err = db.Exec(`UPDATE task_queue SET max_attempts = 1 WHERE id = ?`, id)
	require.NoError(t, err)

	testutil.FailTask(t, db, id, "some error", time.Now().Add(time.Hour))

	task, err := repo.GetByID(id)
	require.NoError(t, err)
	assert.Equal(t, model.TaskStatusSleeping, task.Status)
	assert.Equal(t, 2, task.Day)

	past := time.Now().Add(-time.Hour)
	_, err = db.Exec(`UPDATE task_queue SET run_at = ? WHERE id = ?`, past, id)
	require.NoError(t, err)

	tasks := testutil.FetchDueTasks(t, db, 10)
	assert.Len(t, tasks, 1)
	assert.Equal(t, model.TaskStatusRunning, tasks[0].Status)
}

func TestTaskWriter_Enqueue_WakeSleeping(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	repo := repository.NewTaskRepository(db)

	dedupKey := "arr_push_123"
	id := testutil.EnqueueTask(t, db, model.TaskTypeRadarrPush, `{"title_id": 123}`, &dedupKey)

	// Force sleep on fail
	_, err = db.Exec(`UPDATE task_queue SET max_attempts = 1 WHERE id = ?`, id)
	require.NoError(t, err)
	testutil.FailTask(t, db, id, "API error", time.Now().Add(24*time.Hour))

	task, err := repo.GetByID(id)
	require.NoError(t, err)
	assert.Equal(t, model.TaskStatusSleeping, task.Status)
	assert.Equal(t, "API error", *task.LastError)

	// Re-enqueue with the same dedup_key
	testutil.EnqueueTask(t, db, model.TaskTypeRadarrPush, `{"title_id": 123, "monitored": true}`, &dedupKey)

	task, err = repo.GetByID(id)
	require.NoError(t, err)
	assert.Equal(t, model.TaskStatusPending, task.Status)
	assert.Equal(t, `{"title_id": 123, "monitored": true}`, task.Payload)
	assert.Nil(t, task.LastError)
	assert.Equal(t, 0, task.Attempts)
}

func TestTaskWriter_FetchDue_Priority(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))

	// Enqueue tasks with varying timestamps
	past10 := time.Now().Add(-10 * time.Minute)
	past5 := time.Now().Add(-5 * time.Minute)
	past2 := time.Now().Add(-2 * time.Minute)
	past1 := time.Now().Add(-1 * time.Minute)

	// Enrichment & refresh (priority 1)
	idEnrich := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 1}`, nil)
	_, err = db.Exec(`UPDATE task_queue SET run_at = ? WHERE id = ?`, past10, idEnrich)
	require.NoError(t, err)

	idRefresh := testutil.EnqueueTask(t, db, model.TaskTypeRefresh, `{"title_id": 2}`, nil)
	_, err = db.Exec(`UPDATE task_queue SET run_at = ? WHERE id = ?`, past5, idRefresh)
	require.NoError(t, err)

	// Interactive tasks (priority 0)
	idAniList := testutil.EnqueueTask(t, db, model.TaskTypeAniListPushSeason, `{"season_id": 10}`, nil)
	_, err = db.Exec(`UPDATE task_queue SET run_at = ? WHERE id = ?`, past2, idAniList)
	require.NoError(t, err)

	idRadarr := testutil.EnqueueTask(t, db, model.TaskTypeRadarrPush, `{"title_id": 3}`, nil)
	_, err = db.Exec(`UPDATE task_queue SET run_at = ? WHERE id = ?`, past1, idRadarr)
	require.NoError(t, err)

	// Fetch all 4 tasks
	tasks := testutil.FetchDueTasks(t, db, 4)
	require.Len(t, tasks, 4)

	// Priority 0 must come first, ordered by run_at ASC
	assert.Equal(t, model.TaskTypeAniListPushSeason, tasks[0].TaskType)
	assert.Equal(t, idAniList, tasks[0].ID)

	assert.Equal(t, model.TaskTypeRadarrPush, tasks[1].TaskType)
	assert.Equal(t, idRadarr, tasks[1].ID)

	// Priority 1 must come after, ordered by run_at ASC
	assert.Equal(t, model.TaskTypeEnrichment, tasks[2].TaskType)
	assert.Equal(t, idEnrich, tasks[2].ID)

	assert.Equal(t, model.TaskTypeRefresh, tasks[3].TaskType)
	assert.Equal(t, idRefresh, tasks[3].ID)
}

func TestTaskWriter_PurgeCompletedTasks(t *testing.T) {
	t.Run("nominal_purges_only_old_dead_tasks", func(t *testing.T) {
		db, _, err := database.Open(":memory:")
		require.NoError(t, err)
		require.NoError(t, database.Migrate(db))

		idDeadOld := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 1}`, nil)
		idDeadRecent := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 2}`, nil)
		idPendingOld := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 3}`, nil)
		idSleepingOld := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 4}`, nil)

		now := time.Now()
		twentyDaysAgo := now.Add(-20 * 24 * time.Hour)
		fiveDaysAgo := now.Add(-5 * 24 * time.Hour)

		_, err = db.Exec(`UPDATE task_queue SET status = 'dead', updated_at = ? WHERE id = ?`, twentyDaysAgo, idDeadOld)
		require.NoError(t, err)
		_, err = db.Exec(`UPDATE task_queue SET status = 'dead', updated_at = ? WHERE id = ?`, fiveDaysAgo, idDeadRecent)
		require.NoError(t, err)
		_, err = db.Exec(`UPDATE task_queue SET status = 'pending', updated_at = ? WHERE id = ?`, twentyDaysAgo, idPendingOld)
		require.NoError(t, err)
		_, err = db.Exec(`UPDATE task_queue SET status = 'sleeping', updated_at = ? WHERE id = ?`, twentyDaysAgo, idSleepingOld)
		require.NoError(t, err)

		var purged int64
		err = database.WithTx(db, func(tx *sql.Tx) error {
			var txErr error
			purged, txErr = repository.NewTaskWriter(tx).PurgeCompletedTasks(context.Background(), 14*24*time.Hour)
			return txErr
		})
		require.NoError(t, err)
		assert.Equal(t, int64(1), purged)

		repo := repository.NewTaskRepository(db)
		_, err = repo.GetByID(idDeadOld)
		assert.ErrorIs(t, err, sql.ErrNoRows, "old dead task must be purged")

		aliveRecent, err := repo.GetByID(idDeadRecent)
		require.NoError(t, err)
		assert.Equal(t, idDeadRecent, aliveRecent.ID)

		alivePending, err := repo.GetByID(idPendingOld)
		require.NoError(t, err)
		assert.Equal(t, idPendingOld, alivePending.ID)

		aliveSleeping, err := repo.GetByID(idSleepingOld)
		require.NoError(t, err)
		assert.Equal(t, idSleepingOld, aliveSleeping.ID)
	})

	t.Run("boundary_empty_and_zero_duration", func(t *testing.T) {
		db, _, err := database.Open(":memory:")
		require.NoError(t, err)
		require.NoError(t, database.Migrate(db))

		// 1. Purging an empty queue returns 0
		var purged int64
		err = database.WithTx(db, func(tx *sql.Tx) error {
			var txErr error
			purged, txErr = repository.NewTaskWriter(tx).PurgeCompletedTasks(context.Background(), 14*24*time.Hour)
			return txErr
		})
		require.NoError(t, err)
		assert.Equal(t, int64(0), purged)

		// 2. olderThan = 0 purges all dead tasks up to now
		idDead := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 10}`, nil)
		_, err = db.Exec(`UPDATE task_queue SET status = 'dead', updated_at = ? WHERE id = ?`, time.Now().Add(-time.Minute), idDead)
		require.NoError(t, err)

		err = database.WithTx(db, func(tx *sql.Tx) error {
			var txErr error
			purged, txErr = repository.NewTaskWriter(tx).PurgeCompletedTasks(context.Background(), 0)
			return txErr
		})
		require.NoError(t, err)
		assert.Equal(t, int64(1), purged)
	})

	t.Run("error_canceled_context", func(t *testing.T) {
		db, _, err := database.Open(":memory:")
		require.NoError(t, err)
		require.NoError(t, database.Migrate(db))

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		err = database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
			_, txErr := repository.NewTaskWriter(tx).PurgeCompletedTasks(ctx, 14*24*time.Hour)
			return txErr
		})
		assert.Error(t, err, "canceled context must return error")
	})
}

func TestTaskWriter_TaskTypeValidation(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))

	t.Run("nominal_valid_type", func(t *testing.T) {
		assert.True(t, model.IsValidTaskType(model.TaskTypeEnrichment))
		var id int64
		err := database.WithTx(db, func(tx *sql.Tx) error {
			var txErr error
			id, txErr = repository.NewTaskWriter(tx).Enqueue(context.Background(), model.TaskTypeEnrichment, `{"title_id": 1}`, nil)
			return txErr
		})
		require.NoError(t, err)
		assert.Greater(t, id, int64(0))
	})

	t.Run("boundary_empty_type", func(t *testing.T) {
		assert.False(t, model.IsValidTaskType(model.TaskType("")))
		err := database.WithTx(db, func(tx *sql.Tx) error {
			_, txErr := repository.NewTaskWriter(tx).Enqueue(context.Background(), model.TaskType(""), `{}`, nil)
			return txErr
		})
		assert.Error(t, err)
	})

	t.Run("error_unknown_type", func(t *testing.T) {
		assert.False(t, model.IsValidTaskType(model.TaskType("bogus_task")))
		err := database.WithTx(db, func(tx *sql.Tx) error {
			_, txErr := repository.NewTaskWriter(tx).EnqueueWithDelay(context.Background(), model.TaskType("bogus_task"), `{}`, nil, time.Now().Add(time.Minute))
			return txErr
		})
		assert.Error(t, err)
	})
}

func TestTaskWriter_RetryDeadBatch(t *testing.T) {
	t.Run("nominal_resets_only_selected_dead_tasks", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		repo := repository.NewTaskRepository(db)

		idDead1 := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 1}`, nil)
		idDead2 := testutil.EnqueueTask(t, db, model.TaskTypeRefresh, `{"title_id": 2}`, nil)
		idDeadUnselected := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 3}`, nil)
		idPending := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 4}`, nil)
		idSleeping := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 5}`, nil)
		idRunning := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 6}`, nil)

		oldTime := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Second)
		futureTime := time.Now().UTC().Add(12 * time.Hour).Truncate(time.Second)

		for _, id := range []int64{idDead1, idDead2, idDeadUnselected} {
			_, err := db.Exec(`UPDATE task_queue SET status = 'dead', attempts = 5, day = 7, last_error = 'boom', run_at = ?, updated_at = ? WHERE id = ?`, oldTime, oldTime, id)
			require.NoError(t, err)
		}
		_, err := db.Exec(`UPDATE task_queue SET status = 'pending', attempts = 2, day = 3, run_at = ?, updated_at = ? WHERE id = ?`, futureTime, oldTime, idPending)
		require.NoError(t, err)
		_, err = db.Exec(`UPDATE task_queue SET status = 'sleeping', attempts = 4, day = 4, run_at = ?, updated_at = ? WHERE id = ?`, futureTime, oldTime, idSleeping)
		require.NoError(t, err)
		_, err = db.Exec(`UPDATE task_queue SET status = 'running', attempts = 1, day = 2, run_at = ?, updated_at = ? WHERE id = ?`, oldTime, oldTime, idRunning)
		require.NoError(t, err)

		before := time.Now().Add(-time.Second)
		err = database.WithTxContext(context.Background(), db, func(tx *sql.Tx) error {
			return repository.NewTaskWriter(tx).RetryDeadBatch(context.Background(), []int64{idDead1, idDead2, idPending, idSleeping, idRunning})
		})
		require.NoError(t, err)

		for _, id := range []int64{idDead1, idDead2} {
			task, getErr := repo.GetByID(id)
			require.NoError(t, getErr)
			assert.Equal(t, model.TaskStatusPending, task.Status)
			assert.Equal(t, 0, task.Attempts)
			assert.Equal(t, 1, task.Day)
			assert.False(t, task.RunAt.Before(before), "run_at should be refreshed")
			assert.False(t, task.UpdatedAt.Before(before), "updated_at should be refreshed")
			require.NotNil(t, task.LastError)
			assert.Equal(t, "boom", *task.LastError)
		}

		unselected, err := repo.GetByID(idDeadUnselected)
		require.NoError(t, err)
		assert.Equal(t, model.TaskStatusDead, unselected.Status)
		assert.Equal(t, 5, unselected.Attempts)
		assert.Equal(t, 7, unselected.Day)

		pending, err := repo.GetByID(idPending)
		require.NoError(t, err)
		assert.Equal(t, model.TaskStatusPending, pending.Status)
		assert.Equal(t, 2, pending.Attempts)
		assert.Equal(t, 3, pending.Day)
		assert.Equal(t, oldTime.Unix(), pending.UpdatedAt.Unix())

		sleeping, err := repo.GetByID(idSleeping)
		require.NoError(t, err)
		assert.Equal(t, model.TaskStatusSleeping, sleeping.Status)
		assert.Equal(t, 4, sleeping.Attempts)
		assert.Equal(t, 4, sleeping.Day)
		assert.Equal(t, oldTime.Unix(), sleeping.UpdatedAt.Unix())

		running, err := repo.GetByID(idRunning)
		require.NoError(t, err)
		assert.Equal(t, model.TaskStatusRunning, running.Status)
		assert.Equal(t, 1, running.Attempts)
		assert.Equal(t, 2, running.Day)
		assert.Equal(t, oldTime.Unix(), running.UpdatedAt.Unix())
	})

	t.Run("boundary_empty_nonexistent_duplicates_and_chunking_over_500", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		repo := repository.NewTaskRepository(db)

		// Empty and nil slices are no-ops.
		for _, empty := range [][]int64{nil, {}} {
			err := database.WithTxContext(context.Background(), db, func(tx *sql.Tx) error {
				return repository.NewTaskWriter(tx).RetryDeadBatch(context.Background(), empty)
			})
			require.NoError(t, err)
		}

		// Nonexistent IDs succeed cleanly.
		err := database.WithTxContext(context.Background(), db, func(tx *sql.Tx) error {
			return repository.NewTaskWriter(tx).RetryDeadBatch(context.Background(), []int64{999998, 999999})
		})
		require.NoError(t, err)

		// Duplicate IDs + multi-chunk (>500 IDs across 3 chunks: 500 + 500 + 50).
		chunkPositions := []int{0, 499, 500, 501, 999, 1049}
		deadIDs := make([]int64, len(chunkPositions))
		for i := range chunkPositions {
			id := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 10}`, nil)
			_, execErr := db.Exec(`UPDATE task_queue SET status = 'dead', attempts = 5, day = 7 WHERE id = ?`, id)
			require.NoError(t, execErr)
			deadIDs[i] = id
		}

		ids := make([]int64, 1050)
		for i := range ids {
			ids[i] = int64(900000 + i)
		}
		for i, pos := range chunkPositions {
			ids[pos] = deadIDs[i]
		}
		// Add a duplicate dead ID inside chunk 1.
		ids[1] = deadIDs[0]

		err = database.WithTxContext(context.Background(), db, func(tx *sql.Tx) error {
			return repository.NewTaskWriter(tx).RetryDeadBatch(context.Background(), ids)
		})
		require.NoError(t, err)

		for _, id := range deadIDs {
			task, getErr := repo.GetByID(id)
			require.NoError(t, getErr)
			assert.Equal(t, model.TaskStatusPending, task.Status)
			assert.Equal(t, 0, task.Attempts)
			assert.Equal(t, 1, task.Day)
		}
	})

	t.Run("error_canceled_context_and_dedup_conflict_rolls_back", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		repo := repository.NewTaskRepository(db)

		dedupKey := "dup-retry-key"
		deadConflictID := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 1}`, &dedupKey)
		_, err := db.Exec(`UPDATE task_queue SET status = 'dead', attempts = 5, day = 7 WHERE id = ?`, deadConflictID)
		require.NoError(t, err)
		// Active pending task with same dedup_key blocks retrying deadConflictID via idx_task_queue_dedup.
		_ = testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 1}`, &dedupKey)
		otherDeadID := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 2}`, nil)
		_, err = db.Exec(`UPDATE task_queue SET status = 'dead', attempts = 5, day = 7 WHERE id = ?`, otherDeadID)
		require.NoError(t, err)

		// Canceled context fails inside active transaction.
		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()
		err = database.WithTx(db, func(tx *sql.Tx) error {
			return repository.NewTaskWriter(tx).RetryDeadBatch(canceledCtx, []int64{otherDeadID})
		})
		assert.Error(t, err)

		// Dedup conflict rolls back the entire batch transaction.
		err = database.WithTxContext(context.Background(), db, func(tx *sql.Tx) error {
			return repository.NewTaskWriter(tx).RetryDeadBatch(context.Background(), []int64{otherDeadID, deadConflictID})
		})
		assert.Error(t, err)

		stillDead, err := repo.GetByID(otherDeadID)
		require.NoError(t, err)
		assert.Equal(t, model.TaskStatusDead, stillDead.Status)
	})
}

func TestTaskWriter_EnqueueResult(t *testing.T) {
	enqueueResult := func(t *testing.T, db *sql.DB, taskType model.TaskType, payload string, dedupKey *string) (int64, bool, error) {
		t.Helper()
		var id int64
		var enqueued bool
		err := database.WithTxContext(context.Background(), db, func(tx *sql.Tx) error {
			var txErr error
			id, enqueued, txErr = repository.NewTaskWriter(tx).EnqueueResult(context.Background(), taskType, payload, dedupKey)
			return txErr
		})
		return id, enqueued, err
	}

	t.Run("nominal_insert_dedup_and_dead_requeue", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		repo := repository.NewTaskRepository(db)
		dedupKey := "anilist_push_season:42"

		// Fresh insert returns id > 0 and enqueued = true.
		id1, enqueued, err := enqueueResult(t, db, model.TaskTypeAniListPushSeason, `{"season_id":42}`, &dedupKey)
		require.NoError(t, err)
		assert.True(t, enqueued)
		assert.Greater(t, id1, int64(0))

		// Duplicate while pending returns id = 0 and enqueued = false (no stale LastInsertId).
		idDupPending, enqueued, err := enqueueResult(t, db, model.TaskTypeAniListPushSeason, `{"season_id":42}`, &dedupKey)
		require.NoError(t, err)
		assert.False(t, enqueued)
		assert.Equal(t, int64(0), idDupPending)

		// Duplicate while running returns id = 0 and enqueued = false.
		_, err = db.Exec(`UPDATE task_queue SET status = 'running' WHERE id = ?`, id1)
		require.NoError(t, err)
		idDupRunning, enqueued, err := enqueueResult(t, db, model.TaskTypeAniListPushSeason, `{"season_id":42}`, &dedupKey)
		require.NoError(t, err)
		assert.False(t, enqueued)
		assert.Equal(t, int64(0), idDupRunning)

		// When existing task is sleeping, EnqueueResult wakes it and returns its ID with enqueued = true.
		_, err = db.Exec(`UPDATE task_queue SET status = 'sleeping', attempts = 3, last_error = 'rate limit' WHERE id = ?`, id1)
		require.NoError(t, err)
		wokenID, enqueued, err := enqueueResult(t, db, model.TaskTypeAniListPushSeason, `{"season_id":42,"retry":true}`, &dedupKey)
		require.NoError(t, err)
		assert.True(t, enqueued)
		assert.Equal(t, id1, wokenID)

		task, err := repo.GetByID(id1)
		require.NoError(t, err)
		assert.Equal(t, model.TaskStatusPending, task.Status)
		assert.Equal(t, `{"season_id":42,"retry":true}`, task.Payload)
		assert.Equal(t, 0, task.Attempts)
		assert.Nil(t, task.LastError)

		// When existing task is dead, a new task row is inserted with enqueued = true.
		_, err = db.Exec(`UPDATE task_queue SET status = 'dead' WHERE id = ?`, id1)
		require.NoError(t, err)
		id2, enqueued, err := enqueueResult(t, db, model.TaskTypeAniListPushSeason, `{"season_id":42}`, &dedupKey)
		require.NoError(t, err)
		assert.True(t, enqueued)
		assert.Greater(t, id2, id1)
	})

	t.Run("boundary_nil_dedup_allows_multiple_inserts", func(t *testing.T) {
		db := testutil.NewTestDB(t)

		id1, enqueued1, err := enqueueResult(t, db, model.TaskTypeAniListPushMovie, `{"title_id":7}`, nil)
		require.NoError(t, err)
		assert.True(t, enqueued1)
		assert.Greater(t, id1, int64(0))

		id2, enqueued2, err := enqueueResult(t, db, model.TaskTypeAniListPushMovie, `{"title_id":7}`, nil)
		require.NoError(t, err)
		assert.True(t, enqueued2)
		assert.Greater(t, id2, id1)
	})

	t.Run("boundary_same_tx_stale_last_insert_id_not_leaked", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		dedupKey := "anilist_push_movie:99"

		var firstID, dupID int64
		var firstEnqueued, dupEnqueued bool
		err := database.WithTxContext(context.Background(), db, func(tx *sql.Tx) error {
			w := repository.NewTaskWriter(tx)
			var txErr error
			firstID, firstEnqueued, txErr = w.EnqueueResult(context.Background(), model.TaskTypeAniListPushMovie, `{"title_id":99}`, &dedupKey)
			if txErr != nil {
				return txErr
			}
			dupID, dupEnqueued, txErr = w.EnqueueResult(context.Background(), model.TaskTypeAniListPushMovie, `{"title_id":99}`, &dedupKey)
			return txErr
		})
		require.NoError(t, err)
		assert.True(t, firstEnqueued)
		assert.Greater(t, firstID, int64(0))
		assert.False(t, dupEnqueued)
		assert.Equal(t, int64(0), dupID)
	})

	t.Run("error_invalid_type_and_canceled_context", func(t *testing.T) {
		db := testutil.NewTestDB(t)

		id, enqueued, err := enqueueResult(t, db, model.TaskType("invalid"), `{}`, nil)
		assert.Error(t, err)
		assert.False(t, enqueued)
		assert.Equal(t, int64(0), id)

		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()
		err = database.WithTx(db, func(tx *sql.Tx) error {
			_, _, txErr := repository.NewTaskWriter(tx).EnqueueResult(canceledCtx, model.TaskTypeAniListPushMovie, `{}`, nil)
			return txErr
		})
		assert.Error(t, err)
	})
}
