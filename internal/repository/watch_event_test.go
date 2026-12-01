package repository_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/Soviann/trackarr/internal/cache"
	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWatchEventRepo_CountByTitleID(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewWatchEventRepository(db)

	runtime := 120
	title := &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2024,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		Runtime:     &runtime,
	}
	id := testutil.CreateTitle(t, db, title, []model.TitleName{{Name: "Test Movie", Language: "en", IsPrimary: true}})

	// No events yet
	count, err := repo.CountByTitleID(id)
	assert.NoError(t, err)
	assert.Equal(t, 0, count)

	// Add two events
	testutil.CreateWatchEvent(t, db, &model.WatchEvent{TitleID: id, Source: model.WatchEventSourceManual})
	testutil.CreateWatchEvent(t, db, &model.WatchEvent{TitleID: id, Source: model.WatchEventSourceManual})

	count, err = repo.CountByTitleID(id)
	assert.NoError(t, err)
	assert.Equal(t, 2, count)
}

func TestWatchEventRepo_GetAndSummarize(t *testing.T) {
	ctx := context.Background()
	db := setupTestDB(t)
	repo := repository.NewWatchEventRepository(db)

	title1 := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeSeries, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Show 1", Language: "en", IsPrimary: true}})
	title2 := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Movie 2", Language: "en", IsPrimary: true}})

	s1 := testutil.GetOrCreateSeason(t, db, title1, 1)
	ep1 := testutil.GetOrCreateEpisode(t, db, s1.ID, 1)
	ep2 := testutil.GetOrCreateEpisode(t, db, s1.ID, 2)

	tOld := time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC)
	tNew := time.Date(2026, 6, 15, 18, 0, 0, 0, time.UTC)
	payload := `{"test":true}`

	ev1ID := testutil.CreateWatchEvent(t, db, &model.WatchEvent{
		TitleID: title1, EpisodeID: &ep1.ID, Source: model.WatchEventSourcePlex, RawPayload: &payload, CreatedAt: tOld,
	})
	_ = testutil.CreateWatchEvent(t, db, &model.WatchEvent{
		TitleID: title1, EpisodeID: &ep1.ID, Source: model.WatchEventSourceManual, CreatedAt: tNew,
	})

	// Nominal GetByIDAndTitleID
	got, err := repo.GetByIDAndTitleID(ctx, ev1ID, title1)
	require.NoError(t, err)
	assert.Equal(t, ev1ID, got.ID)
	assert.Equal(t, title1, got.TitleID)
	require.NotNil(t, got.EpisodeID)
	assert.Equal(t, ep1.ID, *got.EpisodeID)
	assert.Equal(t, model.WatchEventSourcePlex, got.Source)
	require.NotNil(t, got.RawPayload)
	assert.Equal(t, payload, *got.RawPayload)
	assert.Equal(t, tOld, got.CreatedAt)

	// Cross-title & missing -> sql.ErrNoRows
	_, err = repo.GetByIDAndTitleID(ctx, ev1ID, title2)
	assert.ErrorIs(t, err, sql.ErrNoRows)
	_, err = repo.GetByIDAndTitleID(ctx, 999999, title1)
	assert.ErrorIs(t, err, sql.ErrNoRows)

	// SummarizeByEpisodeID: nominal & empty boundary
	cnt, minAt, maxAt, err := repo.SummarizeByEpisodeID(ctx, ep1.ID)
	require.NoError(t, err)
	assert.Equal(t, 2, cnt)
	require.NotNil(t, minAt)
	require.NotNil(t, maxAt)
	assert.Equal(t, tOld, *minAt)
	assert.Equal(t, tNew, *maxAt)

	cnt0, min0, max0, err := repo.SummarizeByEpisodeID(ctx, ep2.ID)
	require.NoError(t, err)
	assert.Equal(t, 0, cnt0)
	assert.Nil(t, min0)
	assert.Nil(t, max0)

	// SummarizeByTitleID: nominal & empty boundary
	cntT, minT, maxT, err := repo.SummarizeByTitleID(ctx, title1)
	require.NoError(t, err)
	assert.Equal(t, 2, cntT)
	assert.Equal(t, tOld, *minT)
	assert.Equal(t, tNew, *maxT)

	cntT0, minT0, maxT0, err := repo.SummarizeByTitleID(ctx, title2)
	require.NoError(t, err)
	assert.Equal(t, 0, cntT0)
	assert.Nil(t, minT0)
	assert.Nil(t, maxT0)

	// Error on cancelled context
	cancelledCtx, cancel := context.WithCancel(ctx)
	cancel()
	_, err = repo.GetByIDAndTitleID(cancelledCtx, ev1ID, title1)
	require.Error(t, err)
	_, _, _, err = repo.SummarizeByEpisodeID(cancelledCtx, ep1.ID)
	require.Error(t, err)
	_, _, _, err = repo.SummarizeByTitleID(cancelledCtx, title1)
	require.Error(t, err)
}

func TestWatchEventWriter_UniformUTCUpdateAndDelete(t *testing.T) {
	ctx := context.Background()
	db := setupTestDB(t)

	// Verify cache invalidation tags on commit
	c := cache.New(16, time.Minute)
	c.Set("k_titles", "v", database.TagTitles)
	c.Set("k_stats", "v", database.TagStats)
	c.Set("k_cal", "v", database.TagCalendar)
	database.SetInvalidator(c)
	t.Cleanup(func() { database.SetInvalidator(nil) })

	title1 := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeSeries, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Show 1", Language: "en", IsPrimary: true}})
	title2 := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Movie 2", Language: "en", IsPrimary: true}})

	s1 := testutil.GetOrCreateSeason(t, db, title1, 1)
	ep1 := testutil.GetOrCreateEpisode(t, db, s1.ID, 1)
	ep2 := testutil.GetOrCreateEpisode(t, db, s1.ID, 2)

	// Create with non-UTC timezone & BatchCreate (one explicit, one zero)
	nonUTC := time.Date(2026, 5, 10, 14, 0, 0, 0, time.FixedZone("UTC+2", 2*3600)) // 12:00:00 UTC
	var ev1ID int64
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		w := repository.NewWatchEventWriter(tx)
		var err error
		ev1ID, err = w.Create(ctx, &model.WatchEvent{
			TitleID: title1, EpisodeID: &ep1.ID, Source: model.WatchEventSourceManual, CreatedAt: nonUTC,
		})
		if err != nil {
			return err
		}
		if err := w.BatchCreate(ctx, nil); err != nil {
			return err
		}
		return w.BatchCreate(ctx, []model.WatchEvent{
			{TitleID: title1, EpisodeID: &ep2.ID, Source: model.WatchEventSourceManual, CreatedAt: nonUTC},
			{TitleID: title2, Source: model.WatchEventSourcePlex},
		})
	}))

	// Cache tags should have been evicted on commit
	_, ok := c.Get("k_titles")
	assert.False(t, ok)
	_, ok = c.Get("k_stats")
	assert.False(t, ok)
	_, ok = c.Get("k_cal")
	assert.False(t, ok)

	// Verify exact stored string format ("2006-01-02 15:04:05" UTC)
	var rawCreated string
	require.NoError(t, db.QueryRow(`SELECT CAST(created_at AS TEXT) FROM watch_events WHERE id = ?`, ev1ID).Scan(&rawCreated))
	assert.Equal(t, "2026-05-10 12:00:00", rawCreated)

	var rawBatch string
	require.NoError(t, db.QueryRow(`SELECT CAST(created_at AS TEXT) FROM watch_events WHERE episode_id = ?`, ep2.ID).Scan(&rawBatch))
	assert.Equal(t, "2026-05-10 12:00:00", rawBatch)

	var rawDefault string
	require.NoError(t, db.QueryRow(`SELECT CAST(created_at AS TEXT) FROM watch_events WHERE title_id = ?`, title2).Scan(&rawDefault))
	_, parseErr := time.Parse("2006-01-02 15:04:05", rawDefault)
	assert.NoError(t, parseErr, "BatchCreate zero CreatedAt must store standard UTC format")

	// UpdateCreatedAt: nominal, cross-title false, zero-time error
	newTime := time.Date(2026, 7, 1, 15, 30, 0, 0, time.FixedZone("UTC+3", 3*3600)) // 12:30:00 UTC
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		w := repository.NewWatchEventWriter(tx)
		updated, err := w.UpdateCreatedAt(ctx, ev1ID, title1, newTime)
		require.NoError(t, err)
		assert.True(t, updated)

		updatedWrongTitle, err := w.UpdateCreatedAt(ctx, ev1ID, title2, newTime)
		require.NoError(t, err)
		assert.False(t, updatedWrongTitle)

		_, err = w.UpdateCreatedAt(ctx, ev1ID, title1, time.Time{})
		require.Error(t, err)
		return nil
	}))
	require.NoError(t, db.QueryRow(`SELECT CAST(created_at AS TEXT) FROM watch_events WHERE id = ?`, ev1ID).Scan(&rawCreated))
	assert.Equal(t, "2026-07-01 12:30:00", rawCreated)

	// Delete: cross-title false preserves row, matching title deletes row
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		w := repository.NewWatchEventWriter(tx)
		deletedWrong, err := w.Delete(ctx, ev1ID, title2)
		require.NoError(t, err)
		assert.False(t, deletedWrong)

		deleted, err := w.Delete(ctx, ev1ID, title1)
		require.NoError(t, err)
		assert.True(t, deleted)

		deletedAgain, err := w.Delete(ctx, ev1ID, title1)
		require.NoError(t, err)
		assert.False(t, deletedAgain)
		return nil
	}))

	_, err := repository.NewWatchEventRepository(db).GetByIDAndTitleID(ctx, ev1ID, title1)
	assert.ErrorIs(t, err, sql.ErrNoRows)
}
