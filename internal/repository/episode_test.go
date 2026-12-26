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

func TestSeasonRepository_GetOrCreate(t *testing.T) {
	db := setupTestDB(t)

	titleID := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeSeries, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "Test", Language: "en", IsPrimary: true}})

	s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)
	assert.Equal(t, 1, s1.SeasonNumber)

	// Second call returns same season
	s2 := testutil.GetOrCreateSeason(t, db, titleID, 1)
	assert.Equal(t, s1.ID, s2.ID)
}

func TestEpisodeRepository_ToggleWatched(t *testing.T) {
	db := setupTestDB(t)
	episodeRepo := repository.NewEpisodeRepository(db)

	titleID := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeSeries, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "Test", Language: "en", IsPrimary: true}})
	season := testutil.GetOrCreateSeason(t, db, titleID, 1)
	ep := testutil.GetOrCreateEpisode(t, db, season.ID, 1)

	// Toggle on
	toggled := testutil.ToggleEpisodeWatched(t, db, ep.ID)
	assert.True(t, toggled.Watched)
	assert.NotNil(t, toggled.FirstWatchedAt)
	assert.NotNil(t, toggled.LastWatchedAt)

	// Toggle off
	toggled = testutil.ToggleEpisodeWatched(t, db, ep.ID)
	assert.False(t, toggled.Watched)
	assert.Nil(t, toggled.FirstWatchedAt)
	assert.Nil(t, toggled.LastWatchedAt)

	// Reader still returns the stored state.
	got, err := episodeRepo.GetBySeasonID(season.ID)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.False(t, got[0].Watched)
}

func TestEpisodeRepository_BatchMarkWatched(t *testing.T) {
	db := setupTestDB(t)
	episodeRepo := repository.NewEpisodeRepository(db)

	titleID := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeSeries, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "Test", Language: "en", IsPrimary: true}})
	season := testutil.GetOrCreateSeason(t, db, titleID, 1)
	ep1 := testutil.GetOrCreateEpisode(t, db, season.ID, 1)
	ep2 := testutil.GetOrCreateEpisode(t, db, season.ID, 2)

	now := time.Now().UTC()
	testutil.BatchMarkEpisodesWatched(t, db, []int64{ep1.ID, ep2.ID}, now)

	episodes, _ := episodeRepo.GetBySeasonID(season.ID)
	assert.Len(t, episodes, 2)
	assert.True(t, episodes[0].Watched)
	assert.True(t, episodes[1].Watched)
}

func TestEpisodeRepository_BatchMarkWatched_PreservesFirstWatchedAt(t *testing.T) {
	db := setupTestDB(t)
	episodeRepo := repository.NewEpisodeRepository(db)

	titleID := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeSeries, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "Test", Language: "en", IsPrimary: true}})
	season := testutil.GetOrCreateSeason(t, db, titleID, 1)
	ep := testutil.GetOrCreateEpisode(t, db, season.ID, 1)

	// First watch
	first := time.Now().UTC().Add(-24 * time.Hour)
	testutil.BatchMarkEpisodesWatched(t, db, []int64{ep.ID}, first)

	episodes, _ := episodeRepo.GetBySeasonID(season.ID)
	require.Len(t, episodes, 1)
	require.NotNil(t, episodes[0].FirstWatchedAt)
	assert.WithinDuration(t, first, *episodes[0].FirstWatchedAt, time.Second)
	assert.WithinDuration(t, first, *episodes[0].LastWatchedAt, time.Second)

	// Rewatch — first_watched_at must be preserved, last_watched_at must update
	rewatch := time.Now().UTC()
	testutil.BatchMarkEpisodesWatched(t, db, []int64{ep.ID}, rewatch)

	episodes, _ = episodeRepo.GetBySeasonID(season.ID)
	require.NotNil(t, episodes[0].FirstWatchedAt)
	assert.WithinDuration(t, first, *episodes[0].FirstWatchedAt, time.Second, "first_watched_at must not change on rewatch")
	assert.WithinDuration(t, rewatch, *episodes[0].LastWatchedAt, time.Second, "last_watched_at must update on rewatch")
}

func TestEpisodeWriter_BatchMarkWatchedAndUnwatched_Chunked(t *testing.T) {
	ctx := context.Background()
	db := setupTestDB(t)
	episodeRepo := repository.NewEpisodeRepository(db)

	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeSeries, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Long Show", Language: "en", IsPrimary: true}})
	season := testutil.GetOrCreateSeason(t, db, titleID, 1)

	const total = 600
	entries := make([]repository.EpisodeUpsert, total)
	for i := range total {
		entries[i] = repository.EpisodeUpsert{
			EpisodeNumber: i + 1,
			AirDate:       "2024-01-01",
		}
	}
	testutil.UpsertEpisodesBatch(t, db, season.ID, entries)

	eps, err := episodeRepo.GetBySeasonID(season.ID)
	require.NoError(t, err)
	require.Len(t, eps, total)

	ids := make([]int64, total)
	for i, ep := range eps {
		ids[i] = ep.ID
	}

	// Empty slices are no-ops.
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		w := repository.NewEpisodeWriter(tx)
		require.NoError(t, w.BatchMarkWatched(ctx, nil, time.Now().UTC()))
		return w.BatchMarkUnwatched(ctx, []int64{})
	}))

	// Pre-mark one episode in chunk 1 (index 0) and one in chunk 2 (index 599) to verify first_watched_at preservation across chunks.
	first := time.Now().UTC().Add(-24 * time.Hour).Truncate(time.Second)
	testutil.BatchMarkEpisodesWatched(t, db, []int64{ids[0], ids[total-1]}, first)

	// Mark all 600 watched across two 500-ID chunks.
	rewatch := time.Now().UTC().Truncate(time.Second)
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		return repository.NewEpisodeWriter(tx).BatchMarkWatched(ctx, ids, rewatch)
	}))

	afterWatch, err := episodeRepo.GetBySeasonID(season.ID)
	require.NoError(t, err)
	require.Len(t, afterWatch, total)
	for i, ep := range afterWatch {
		assert.True(t, ep.Watched, "episode index %d should be watched", i)
		require.NotNil(t, ep.FirstWatchedAt)
		require.NotNil(t, ep.LastWatchedAt)
		if i == 0 || i == total-1 {
			assert.WithinDuration(t, first, *ep.FirstWatchedAt, time.Second, "episode index %d must preserve first_watched_at", i)
		} else {
			assert.WithinDuration(t, rewatch, *ep.FirstWatchedAt, time.Second, "episode index %d should set first_watched_at", i)
		}
		assert.WithinDuration(t, rewatch, *ep.LastWatchedAt, time.Second, "episode index %d should update last_watched_at", i)
	}

	// Mark all 600 unwatched across two 500-ID chunks.
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		return repository.NewEpisodeWriter(tx).BatchMarkUnwatched(ctx, ids)
	}))

	afterUnwatch, err := episodeRepo.GetBySeasonID(season.ID)
	require.NoError(t, err)
	require.Len(t, afterUnwatch, total)
	for i, ep := range afterUnwatch {
		assert.False(t, ep.Watched, "episode index %d should be unwatched", i)
		assert.Nil(t, ep.FirstWatchedAt, "episode index %d should clear first_watched_at", i)
		assert.Nil(t, ep.LastWatchedAt, "episode index %d should clear last_watched_at", i)
	}
}

func TestSettingRepository_SetAndGet(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewSettingRepository(db)

	testutil.SetSetting(t, db, "test_key", "test_value")

	val, err := repo.Get("test_key")
	require.NoError(t, err)
	assert.Equal(t, "test_value", val)

	// Update
	testutil.SetSetting(t, db, "test_key", "new_value")

	val, _ = repo.Get("test_key")
	assert.Equal(t, "new_value", val)

	// Delete
	testutil.DeleteSetting(t, db, "test_key")
	_, err = repo.Get("test_key")
	assert.Error(t, err)
}

func TestEpisodeWriter_DeleteBeyond(t *testing.T) {
	db := setupTestDB(t)
	episodeRepo := repository.NewEpisodeRepository(db)

	runtime := 24
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:              model.TitleTypeSeries,
		Year:              2024,
		Status:            model.TitleStatusWatching,
		MatchStatus:       model.MatchStatusConfirmed,
		Runtime:           &runtime,
		TotalWatchMinutes: 48, // 2 episodes watched initially
	}, []model.TitleName{{Name: "Test", Language: "en", IsPrimary: true}})

	season := testutil.GetOrCreateSeason(t, db, titleID, 1)
	ep1 := testutil.GetOrCreateEpisode(t, db, season.ID, 1)
	_ = testutil.GetOrCreateEpisode(t, db, season.ID, 2)
	ep3 := testutil.GetOrCreateEpisode(t, db, season.ID, 3)

	// Mark ep1 and ep3 watched
	testutil.ToggleEpisodeWatched(t, db, ep1.ID)
	testutil.ToggleEpisodeWatched(t, db, ep3.ID)

	// Create watch event for ep3
	testutil.CreateWatchEvent(t, db, &model.WatchEvent{
		TitleID:   titleID,
		EpisodeID: &ep3.ID,
		Source:    model.WatchEventSourceManual,
	})

	// Delete beyond episode 2 (should delete ep3, its watch event, and decrement watch minutes)
	err := database.WithTx(db, func(tx *sql.Tx) error {
		return repository.NewEpisodeWriter(tx).DeleteBeyond(context.Background(), season.ID, 2)
	})
	require.NoError(t, err)

	eps, err := episodeRepo.GetBySeasonID(season.ID)
	require.NoError(t, err)
	require.Len(t, eps, 2)
	assert.Equal(t, 1, eps[0].Episode)
	assert.Equal(t, 2, eps[1].Episode)

	// Check watch event for ep3 was deleted
	var weCount int
	err = db.QueryRow(`SELECT COUNT(*) FROM watch_events WHERE title_id = ?`, titleID).Scan(&weCount)
	require.NoError(t, err)
	assert.Equal(t, 0, weCount)

	// Check total_watch_minutes decremented by 1 episode runtime (48 - 24 = 24)
	var totalMinutes int
	err = db.QueryRow(`SELECT total_watch_minutes FROM titles WHERE id = ?`, titleID).Scan(&totalMinutes)
	require.NoError(t, err)
	assert.Equal(t, 24, totalMinutes)
}

func TestEpisodeRepository_RewatchHelpers(t *testing.T) {
	ctx := context.Background()
	db := setupTestDB(t)
	repo := repository.NewEpisodeRepository(db)

	title1 := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeSeries, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Show 1", Language: "en", IsPrimary: true}})
	title2 := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeSeries, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Show 2", Language: "en", IsPrimary: true}})

	s0 := testutil.GetOrCreateSeason(t, db, title1, 0)
	s1 := testutil.GetOrCreateSeason(t, db, title1, 1)
	otherS1 := testutil.GetOrCreateSeason(t, db, title2, 1)

	// Season 0: ep1 watched, ep2 unwatched aired
	s0ep1 := testutil.SeedEpisode(t, db, s0.ID, 1, "2024-01-01", true)
	s0ep2 := testutil.SeedEpisode(t, db, s0.ID, 2, "2024-01-02", false)

	// Season 1: ep1 watched, ep2 unwatched aired, ep3 unwatched empty air_date, ep4 future, ep5 TBA, ep6 TBD
	testutil.UpsertEpisodesBatch(t, db, s1.ID, []repository.EpisodeUpsert{
		{EpisodeNumber: 1, Name: "Ep1", AirDate: "2024-01-01"},
		{EpisodeNumber: 2, Name: "Ep2", AirDate: "2024-01-08"},
		{EpisodeNumber: 3, Name: "Ep3", AirDate: ""},
		{EpisodeNumber: 4, Name: "Ep4", AirDate: "2099-01-01"},
		{EpisodeNumber: 5, Name: "TBA", AirDate: "2024-01-15"},
		{EpisodeNumber: 6, Name: " tbd ", AirDate: "2024-01-20"},
	})
	s1ep1 := testutil.GetOrCreateEpisode(t, db, s1.ID, 1)
	s1ep2 := testutil.GetOrCreateEpisode(t, db, s1.ID, 2)
	s1ep3 := testutil.GetOrCreateEpisode(t, db, s1.ID, 3)
	testutil.MarkEpisodeWatched(t, db, s1ep1.ID, time.Date(2024, 2, 1, 12, 0, 0, 0, time.UTC))

	otherEp := testutil.SeedEpisode(t, db, otherS1.ID, 1, "2024-01-01", true)

	// GetByIDAndTitleID: nominal, cross-title, missing
	gotEp, err := repo.GetByIDAndTitleID(ctx, s1ep1.ID, title1)
	require.NoError(t, err)
	assert.Equal(t, s1ep1.ID, gotEp.ID)
	assert.True(t, gotEp.Watched)

	_, err = repo.GetByIDAndTitleID(ctx, otherEp.ID, title1)
	assert.ErrorIs(t, err, sql.ErrNoRows)
	_, err = repo.GetByIDAndTitleID(ctx, 999999, title1)
	assert.ErrorIs(t, err, sql.ErrNoRows)

	// ListRewatchableByTitleID: includes s0ep1 (watched), s1ep1, s1ep2, s1ep3; excludes s0ep2 (unwatched special), future, TBA, TBD
	byTitle, err := repo.ListRewatchableByTitleID(ctx, title1)
	require.NoError(t, err)
	var byTitleIDs []int64
	for _, e := range byTitle {
		byTitleIDs = append(byTitleIDs, e.ID)
	}
	assert.Equal(t, []int64{s0ep1.ID, s1ep1.ID, s1ep2.ID, s1ep3.ID}, byTitleIDs)

	// ListRewatchableBySeasonID on Season 0 includes s0ep2 when explicitly targeted
	byS0, err := repo.ListRewatchableBySeasonID(ctx, title1, s0.ID)
	require.NoError(t, err)
	require.Len(t, byS0, 2)
	assert.Equal(t, []int64{s0ep1.ID, s0ep2.ID}, []int64{byS0[0].ID, byS0[1].ID})

	// ListRewatchableBySeasonID on Season 1 excludes future/TBA/TBD
	byS1, err := repo.ListRewatchableBySeasonID(ctx, title1, s1.ID)
	require.NoError(t, err)
	assert.Equal(t, []int64{s1ep1.ID, s1ep2.ID, s1ep3.ID}, []int64{byS1[0].ID, byS1[1].ID, byS1[2].ID})

	// Cross-title season returns empty non-nil slice
	cross, err := repo.ListRewatchableBySeasonID(ctx, title1, otherS1.ID)
	require.NoError(t, err)
	assert.NotNil(t, cross)
	assert.Empty(t, cross)

	// Error on cancelled context
	cancelledCtx, cancel := context.WithCancel(ctx)
	cancel()
	_, err = repo.ListRewatchableByTitleID(cancelledCtx, title1)
	require.Error(t, err)
	_, err = repo.ListRewatchableBySeasonID(cancelledCtx, title1, s1.ID)
	require.Error(t, err)
	_, err = repo.GetByIDAndTitleID(cancelledCtx, s1ep1.ID, title1)
	require.Error(t, err)
}

func TestEpisodeWriter_MarkRewatchedBatchAndSyncWatchState(t *testing.T) {
	ctx := context.Background()
	db := setupTestDB(t)
	repo := repository.NewEpisodeRepository(db)

	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeSeries, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Show", Language: "en", IsPrimary: true}})
	s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)
	ep1 := testutil.GetOrCreateEpisode(t, db, s1.ID, 1)
	ep2 := testutil.GetOrCreateEpisode(t, db, s1.ID, 2)

	tInitial := time.Date(2025, 6, 1, 12, 0, 0, 0, time.UTC)
	testutil.MarkEpisodeWatched(t, db, ep1.ID, tInitial)

	// Newer rewatch updates last_watched_at, keeps first_watched_at; unwatched ep2 gets both set
	tNewer := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		w := repository.NewEpisodeWriter(tx)
		if err := w.MarkRewatchedBatch(ctx, nil, tNewer); err != nil {
			return err
		}
		return w.MarkRewatchedBatch(ctx, []int64{ep1.ID, ep2.ID}, tNewer)
	}))

	got1, err := repo.GetByIDAndTitleID(ctx, ep1.ID, titleID)
	require.NoError(t, err)
	assert.True(t, got1.Watched)
	require.NotNil(t, got1.FirstWatchedAt)
	require.NotNil(t, got1.LastWatchedAt)
	assert.Equal(t, tInitial, *got1.FirstWatchedAt)
	assert.Equal(t, tNewer, *got1.LastWatchedAt)

	got2, err := repo.GetByIDAndTitleID(ctx, ep2.ID, titleID)
	require.NoError(t, err)
	assert.True(t, got2.Watched)
	assert.Equal(t, tNewer, *got2.FirstWatchedAt)
	assert.Equal(t, tNewer, *got2.LastWatchedAt)

	// Earlier backdated rewatch updates first_watched_at, preserves newer last_watched_at
	tEarlier := time.Date(2024, 1, 15, 12, 0, 0, 0, time.UTC)
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		return repository.NewEpisodeWriter(tx).MarkRewatchedBatch(ctx, []int64{ep1.ID}, tEarlier)
	}))
	got1, err = repo.GetByIDAndTitleID(ctx, ep1.ID, titleID)
	require.NoError(t, err)
	assert.Equal(t, tEarlier, *got1.FirstWatchedAt)
	assert.Equal(t, tNewer, *got1.LastWatchedAt)

	// SyncWatchState: update to narrower range, then clear to unwatched
	tMid := time.Date(2025, 10, 1, 12, 0, 0, 0, time.UTC)
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		return repository.NewEpisodeWriter(tx).SyncWatchState(ctx, ep1.ID, true, &tMid, &tNewer)
	}))
	got1, err = repo.GetByIDAndTitleID(ctx, ep1.ID, titleID)
	require.NoError(t, err)
	assert.True(t, got1.Watched)
	assert.Equal(t, tMid, *got1.FirstWatchedAt)
	assert.Equal(t, tNewer, *got1.LastWatchedAt)

	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		return repository.NewEpisodeWriter(tx).SyncWatchState(ctx, ep1.ID, false, nil, nil)
	}))
	got1, err = repo.GetByIDAndTitleID(ctx, ep1.ID, titleID)
	require.NoError(t, err)
	assert.False(t, got1.Watched)
	assert.Nil(t, got1.FirstWatchedAt)
	assert.Nil(t, got1.LastWatchedAt)
}
