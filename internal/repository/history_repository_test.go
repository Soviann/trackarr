package repository_test

import (
	"context"
	"testing"
	"time"

	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHistoryRepository_GetByTitleID(t *testing.T) {
	ctx := context.Background()

	t.Run("nominal series groups ordered by last_watched_at DESC and events newest-first", func(t *testing.T) {
		db := setupTestDB(t)
		repo := repository.NewHistoryRepository(db)

		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2024,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Test Series", Language: "en", IsPrimary: true}})
		s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)
		ep1 := testutil.GetOrCreateEpisode(t, db, s1.ID, 1)
		ep2 := testutil.GetOrCreateEpisode(t, db, s1.ID, 2)

		// Set episode names
		_, err := db.Exec(`UPDATE episodes SET name = 'Pilot' WHERE id = ?`, ep1.ID)
		require.NoError(t, err)
		_, err = db.Exec(`UPDATE episodes SET name = 'Second' WHERE id = ?`, ep2.ID)
		require.NoError(t, err)

		// Ep1 watched via plex on Apr 1, rewatched manually twice at the exact same timestamp on Apr 12
		t1 := time.Date(2026, 4, 1, 20, 0, 0, 0, time.UTC)
		t2 := time.Date(2026, 4, 12, 14, 0, 0, 0, time.FixedZone("UTC+2", 2*3600)) // 12:00:00 UTC
		ev1ID := testutil.CreateWatchEvent(t, db, &model.WatchEvent{
			TitleID:   titleID,
			EpisodeID: &ep1.ID,
			Source:    model.WatchEventSourcePlex,
			CreatedAt: t1,
		})
		ev2ID := testutil.CreateWatchEvent(t, db, &model.WatchEvent{
			TitleID:   titleID,
			EpisodeID: &ep1.ID,
			Source:    model.WatchEventSourceManual,
			CreatedAt: t2,
		})
		ev3ID := testutil.CreateWatchEvent(t, db, &model.WatchEvent{
			TitleID:   titleID,
			EpisodeID: &ep1.ID,
			Source:    model.WatchEventSourceJellyfin,
			CreatedAt: t2,
		})

		// Ep2 watched on Apr 10
		t3 := time.Date(2026, 4, 10, 18, 30, 0, 0, time.UTC)
		ev4ID := testutil.CreateWatchEvent(t, db, &model.WatchEvent{
			TitleID:   titleID,
			EpisodeID: &ep2.ID,
			Source:    model.WatchEventSourceManual,
			CreatedAt: t3,
		})

		got, err := repo.GetByTitleID(ctx, titleID)
		require.NoError(t, err)
		require.Len(t, got, 2)

		// Ep1 group is newest (Apr 12 12:00Z > Apr 10 18:30Z)
		g0 := got[0]
		require.NotNil(t, g0.EpisodeID)
		assert.Equal(t, ep1.ID, *g0.EpisodeID)
		require.NotNil(t, g0.EpisodeName)
		assert.Equal(t, "Pilot", *g0.EpisodeName)
		require.NotNil(t, g0.SeasonNumber)
		assert.Equal(t, 1, *g0.SeasonNumber)
		require.NotNil(t, g0.EpisodeNumber)
		assert.Equal(t, 1, *g0.EpisodeNumber)
		assert.Equal(t, 3, g0.WatchCount)
		assert.Equal(t, "2026-04-12T12:00:00Z", g0.LastWatchedAt)
		assert.Equal(t, []string{
			"2026-04-12T12:00:00Z",
			"2026-04-12T12:00:00Z",
			"2026-04-01T20:00:00Z",
		}, g0.AllWatches)
		assert.Equal(t, []repository.WatchEventEntry{
			{ID: ev3ID, Source: "jellyfin", CreatedAt: "2026-04-12T12:00:00Z"},
			{ID: ev2ID, Source: "manual", CreatedAt: "2026-04-12T12:00:00Z"},
			{ID: ev1ID, Source: "plex", CreatedAt: "2026-04-01T20:00:00Z"},
		}, g0.Events)

		// Ep2 group is second
		g1 := got[1]
		require.NotNil(t, g1.EpisodeID)
		assert.Equal(t, ep2.ID, *g1.EpisodeID)
		assert.Equal(t, 1, g1.WatchCount)
		assert.Equal(t, "2026-04-10T18:30:00Z", g1.LastWatchedAt)
		assert.Equal(t, []repository.WatchEventEntry{
			{ID: ev4ID, Source: "manual", CreatedAt: "2026-04-10T18:30:00Z"},
		}, g1.Events)
	})

	t.Run("nominal movie groups null episode_id with events", func(t *testing.T) {
		db := setupTestDB(t)
		repo := repository.NewHistoryRepository(db)

		movieID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2023,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Test Movie", Language: "en", IsPrimary: true}})

		ev1ID := testutil.CreateWatchEvent(t, db, &model.WatchEvent{
			TitleID:   movieID,
			Source:    model.WatchEventSourcePlex,
			CreatedAt: time.Date(2025, 1, 15, 21, 0, 0, 0, time.UTC),
		})
		ev2ID := testutil.CreateWatchEvent(t, db, &model.WatchEvent{
			TitleID:   movieID,
			Source:    model.WatchEventSourceManual,
			CreatedAt: time.Date(2026, 2, 20, 12, 0, 0, 0, time.UTC),
		})

		got, err := repo.GetByTitleID(ctx, movieID)
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Nil(t, got[0].EpisodeID)
		assert.Nil(t, got[0].SeasonNumber)
		assert.Nil(t, got[0].EpisodeNumber)
		assert.Equal(t, 2, got[0].WatchCount)
		assert.Equal(t, "2026-02-20T12:00:00Z", got[0].LastWatchedAt)
		assert.Equal(t, []string{"2026-02-20T12:00:00Z", "2025-01-15T21:00:00Z"}, got[0].AllWatches)
		assert.Equal(t, []repository.WatchEventEntry{
			{ID: ev2ID, Source: "manual", CreatedAt: "2026-02-20T12:00:00Z"},
			{ID: ev1ID, Source: "plex", CreatedAt: "2025-01-15T21:00:00Z"},
		}, got[0].Events)
	})

	t.Run("boundary empty watch history returns non-nil empty slice", func(t *testing.T) {
		db := setupTestDB(t)
		repo := repository.NewHistoryRepository(db)

		movieID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2024,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Unwatched", Language: "en", IsPrimary: true}})

		got, err := repo.GetByTitleID(ctx, movieID)
		require.NoError(t, err)
		assert.NotNil(t, got)
		assert.Empty(t, got)
	})

	t.Run("boundary mixed legacy formats and unparseable timestamp fallback", func(t *testing.T) {
		db := setupTestDB(t)
		repo := repository.NewHistoryRepository(db)

		movieID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2024,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Legacy", Language: "en", IsPrimary: true}})

		_, err := db.Exec(`INSERT INTO watch_events (title_id, source, created_at) VALUES (?, 'plex', '2026-04-01T22:00:00Z')`, movieID)
		require.NoError(t, err)
		_, err = db.Exec(`INSERT INTO watch_events (title_id, source, created_at) VALUES (?, 'manual', '2026-04-01 23:00:00')`, movieID)
		require.NoError(t, err)
		_, err = db.Exec(`INSERT INTO watch_events (title_id, source, created_at) VALUES (?, 'manual', 'unparseable-raw')`, movieID)
		require.NoError(t, err)

		got, err := repo.GetByTitleID(ctx, movieID)
		require.NoError(t, err)
		require.Len(t, got, 1)
		require.Len(t, got[0].Events, 3)
		// Parseable chronological order first (23:00 > 22:00), fallback raw string preserved
		assert.Equal(t, "2026-04-01T23:00:00Z", got[0].Events[0].CreatedAt)
		assert.Equal(t, "2026-04-01T22:00:00Z", got[0].Events[1].CreatedAt)
		assert.Equal(t, "unparseable-raw", got[0].Events[2].CreatedAt)
	})

	t.Run("error cancelled context", func(t *testing.T) {
		db := setupTestDB(t)
		repo := repository.NewHistoryRepository(db)

		cancelledCtx, cancel := context.WithCancel(ctx)
		cancel()

		_, err := repo.GetByTitleID(cancelledCtx, 1)
		require.Error(t, err)
	})
}
