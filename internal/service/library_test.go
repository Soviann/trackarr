package service_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/service/matching"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupLibraryService wires a LibraryService against an in-memory DB, mirroring
// the minimal dependencies Plex+manual paths need. Backfill and TMDB are nil:
// the tests care only about enqueue side effects, never auto-complete.
func setupLibraryService(t *testing.T) (*service.LibraryService, *sql.DB) {
	t.Helper()
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	t.Cleanup(func() { db.Close() })

	titles := repository.NewTitleRepository(db)
	seasons := repository.NewSeasonRepository(db)
	episodes := repository.NewEpisodeRepository(db)
	events := repository.NewWatchEventRepository(db)
	settings := repository.NewSettingRepository(db)
	// Wire a real BackfillService — ToggleEpisodeWatched no longer nests its
	// tx, so this exercises the post-commit backfill path without deadlocking.
	backfill := service.NewBackfillService(db, nil)
	libSvc := service.NewLibraryService(db, titles, seasons, episodes, events, settings, service.NewNoopNotifier(), backfill, nil)
	return libSvc, db
}

// collectPendingTasks returns every non-dead task in the queue so assertions
// can inspect both the push kind and payload without relying on insertion
// order (SQLite orders by run_at which is identical at ms granularity).
func collectPendingTasks(t *testing.T, db *sql.DB) []model.Task {
	t.Helper()
	list, err := repository.NewTaskRepository(db).ListPending()
	require.NoError(t, err)
	return list
}

func TestToggleEpisodeWatched_EnqueuesAniListPushForSeason(t *testing.T) {
	libSvc, db := setupLibraryService(t)
	titleID := testutil.InsertTitle(t, db, "JJK", true)
	seasonID := testutil.InsertSeason(t, db, titleID, 1)
	ep := testutil.GetOrCreateEpisode(t, db, seasonID, 1)

	ctx := context.Background()
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		_, _, _, err := libSvc.ToggleEpisodeWatched(ctx, tx, titleID, ep.ID)
		return err
	}))

	tasks := collectPendingTasks(t, db)
	require.Len(t, tasks, 1)
	assert.Equal(t, model.TaskTypeAniListPushSeason, tasks[0].TaskType)

	var payload service.AniListPushSeasonPayload
	require.NoError(t, json.Unmarshal([]byte(tasks[0].Payload), &payload))
	assert.Equal(t, seasonID, payload.SeasonID)
}

// TestToggleEpisodeWatched_DoesNotDeadlockAgainstBackfill guards against the
// regression we fixed: BackfillService opens its own writeDB transaction, so
// calling it inside ToggleEpisodeWatched's tx used to deadlock forever under
// MaxOpenConns=1. If someone reintroduces the nested call, this test hangs
// past its timeout — which pytest-style `-timeout` on go test cuts short.
func TestToggleEpisodeWatched_DoesNotDeadlockAgainstBackfill(t *testing.T) {
	libSvc, db := setupLibraryService(t)
	titleID := testutil.InsertTitle(t, db, "JJK", true)
	seasonID := testutil.InsertSeason(t, db, titleID, 1)
	// Mark episode 1 as present + toggling episode 2: backfill will try to
	// mark episode 1 as watched during the post-commit trigger.
	testutil.GetOrCreateEpisode(t, db, seasonID, 1)
	ep2 := testutil.GetOrCreateEpisode(t, db, seasonID, 2)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		_, _, _, err := libSvc.ToggleEpisodeWatched(ctx, tx, titleID, ep2.ID)
		return err
	}))
	// Post-commit trigger: fires the backfill path that previously deadlocked
	// when nested inside the tx. Must return within ctx; the 10s timeout
	// aborts if the bug is reintroduced.
	libSvc.TriggerBackfillForEpisode(ctx, titleID, ep2)
}

// Unwatching still enqueues: the derived status flips from CURRENT/COMPLETED
// back to PLANNING or CURRENT, so AniList must be told about the regression.
func TestToggleEpisodeUnwatched_EnqueuesAniListPush(t *testing.T) {
	libSvc, db := setupLibraryService(t)
	titleID := testutil.InsertTitle(t, db, "JJK", true)
	seasonID := testutil.InsertSeason(t, db, titleID, 1)
	ep := testutil.GetOrCreateEpisode(t, db, seasonID, 1)

	// First toggle: watched → 1 task enqueued.
	ctx := context.Background()
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		_, _, _, err := libSvc.ToggleEpisodeWatched(ctx, tx, titleID, ep.ID)
		return err
	}))
	require.Len(t, collectPendingTasks(t, db), 1)

	// Second toggle: unwatched → another task enqueued.
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		_, _, _, err := libSvc.ToggleEpisodeWatched(ctx, tx, titleID, ep.ID)
		return err
	}))
	tasks := collectPendingTasks(t, db)
	require.Len(t, tasks, 2)
	for _, task := range tasks {
		assert.Equal(t, model.TaskTypeAniListPushSeason, task.TaskType)
	}
}

// Manual batch-watch can cover episodes from multiple seasons (backlog
// catch-up). One push per distinct season, no duplicates.
func TestMarkEpisodesWatched_EnqueuesDistinctSeasonPushes(t *testing.T) {
	libSvc, db := setupLibraryService(t)
	titleID := testutil.InsertTitle(t, db, "JJK", true)
	s1 := testutil.InsertSeason(t, db, titleID, 1)
	s2 := testutil.InsertSeason(t, db, titleID, 2)

	s1e1 := testutil.GetOrCreateEpisode(t, db, s1, 1)
	s1e2 := testutil.GetOrCreateEpisode(t, db, s1, 2)
	s2e1 := testutil.GetOrCreateEpisode(t, db, s2, 1)

	ctx := context.Background()
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		_, _, err := libSvc.MarkEpisodesWatched(ctx, tx, titleID,
			[]int64{s1e1.ID, s1e2.ID, s2e1.ID}, nil,
			model.WatchEventSourceManual, nil)
		return err
	}))

	tasks := collectPendingTasks(t, db)
	require.Len(t, tasks, 2)

	gotSeasons := map[int64]bool{}
	for _, task := range tasks {
		assert.Equal(t, model.TaskTypeAniListPushSeason, task.TaskType)
		var payload service.AniListPushSeasonPayload
		require.NoError(t, json.Unmarshal([]byte(task.Payload), &payload))
		gotSeasons[payload.SeasonID] = true
	}
	assert.True(t, gotSeasons[s1], "s1 push missing")
	assert.True(t, gotSeasons[s2], "s2 push missing")
}

// Batch watches exceeding 500 episodes chunk distinctSeasonIDs cleanly, close
// each chunk cursor before issuing the next query, and deduplicate seasons
// appearing across chunk boundaries so only one AniList push is enqueued per season.
func TestMarkEpisodesWatched_ChunkedDistinctSeasonPushes(t *testing.T) {
	libSvc, db := setupLibraryService(t)
	titleID := testutil.InsertTitle(t, db, "Long Anime", true)
	s1 := testutil.InsertSeason(t, db, titleID, 1)
	s2 := testutil.InsertSeason(t, db, titleID, 2)
	s3 := testutil.InsertSeason(t, db, titleID, 3)

	seedSeasonEps := func(seasonID int64, count int) []int64 {
		entries := make([]repository.EpisodeUpsert, count)
		for i := range count {
			entries[i] = repository.EpisodeUpsert{EpisodeNumber: i + 1, AirDate: "2024-01-01"}
		}
		testutil.UpsertEpisodesBatch(t, db, seasonID, entries)
		eps, err := repository.NewEpisodeRepository(db).GetBySeasonID(seasonID)
		require.NoError(t, err)
		require.Len(t, eps, count)
		ids := make([]int64, count)
		for i, ep := range eps {
			ids[i] = ep.ID
		}
		return ids
	}

	s1IDs := seedSeasonEps(s1, 300)
	s2IDs := seedSeasonEps(s2, 300)
	s3IDs := seedSeasonEps(s3, 10)

	// Chunk 1 (indices 0..499): s1[0:250] + s2[0:250].
	// Chunk 2 (indices 500..609): s1[250:300] + s2[250:300] + s3[0:10].
	// s1 and s2 straddle the chunk boundary so deduplication is exercised.
	var batchIDs []int64
	batchIDs = append(batchIDs, s1IDs[:250]...)
	batchIDs = append(batchIDs, s2IDs[:250]...)
	batchIDs = append(batchIDs, s1IDs[250:]...)
	batchIDs = append(batchIDs, s2IDs[250:]...)
	batchIDs = append(batchIDs, s3IDs...)
	require.Len(t, batchIDs, 610)

	ctx := context.Background()
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		_, _, err := libSvc.MarkEpisodesWatched(ctx, tx, titleID, batchIDs, nil, model.WatchEventSourceManual, nil)
		return err
	}))

	tasks := collectPendingTasks(t, db)
	require.Len(t, tasks, 3, "expected exactly one push per distinct season across chunks")

	gotSeasons := map[int64]bool{}
	for _, task := range tasks {
		assert.Equal(t, model.TaskTypeAniListPushSeason, task.TaskType)
		var payload service.AniListPushSeasonPayload
		require.NoError(t, json.Unmarshal([]byte(task.Payload), &payload))
		gotSeasons[payload.SeasonID] = true
	}
	assert.True(t, gotSeasons[s1], "s1 push missing")
	assert.True(t, gotSeasons[s2], "s2 push missing")
	assert.True(t, gotSeasons[s3], "s3 push missing")

	// Verify MarkEpisodesUnwatched also chunks and deduplicates across boundaries.
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		_, err := libSvc.MarkEpisodesUnwatched(ctx, tx, titleID, batchIDs, nil)
		return err
	}))

	tasksAfterUnwatch := collectPendingTasks(t, db)
	require.Len(t, tasksAfterUnwatch, 6, "expected 3 additional deduplicated pushes on unwatch")
	unwatchCounts := map[int64]int{}
	for _, task := range tasksAfterUnwatch {
		var payload service.AniListPushSeasonPayload
		require.NoError(t, json.Unmarshal([]byte(task.Payload), &payload))
		unwatchCounts[payload.SeasonID]++
	}
	assert.Equal(t, map[int64]int{s1: 2, s2: 2, s3: 2}, unwatchCounts)
}

// Anime movies scrobbled via Plex reach MarkMovieWatched, never the PATCH
// handler. The movie push must be enqueued from the library layer.
func TestMarkMovieWatched_AnimeMovie_EnqueuesMoviePush(t *testing.T) {
	libSvc, db := setupLibraryService(t)
	titleID := testutil.InsertMovieTitle(t, db, "Your Name", 21519)

	ctx := context.Background()
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		_, err := libSvc.MarkMovieWatched(ctx, tx, titleID, model.WatchEventSourceManual, nil)
		return err
	}))

	tasks := collectPendingTasks(t, db)
	require.Len(t, tasks, 1)
	assert.Equal(t, model.TaskTypeAniListPushMovie, tasks[0].TaskType)

	var payload service.AniListPushMoviePayload
	require.NoError(t, json.Unmarshal([]byte(tasks[0].Payload), &payload))
	assert.Equal(t, titleID, payload.TitleID)
}

// Non-anime or AniList-less movies must not pollute the queue — the push
// service would skip them anyway, but creating the task is pure waste.
func TestMarkMovieWatched_NonAnimeMovie_NoPushEnqueued(t *testing.T) {
	libSvc, db := setupLibraryService(t)
	titleID := testutil.CreateTitle(t, db,
		&model.Title{
			Type:        model.TitleTypeMovie,
			IsAnime:     false,
			Year:        2024,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
		},
		[]model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}},
	)

	ctx := context.Background()
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		_, err := libSvc.MarkMovieWatched(ctx, tx, titleID, model.WatchEventSourceManual, nil)
		return err
	}))

	assert.Empty(t, collectPendingTasks(t, db))
}

func TestToggleEpisodeWatched_UnwatchCompletedSeriesRevertsToWatching(t *testing.T) {
	libSvc, db := setupLibraryService(t)
	titleID := testutil.CreateTitle(t, db,
		&model.Title{
			Type:        model.TitleTypeSeries,
			IsAnime:     true,
			Year:        2024,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
		},
		[]model.TitleName{{Name: "Completed Anime", Language: "en", IsPrimary: true}},
	)
	season := testutil.GetOrCreateSeason(t, db, titleID, 1)
	ep := testutil.GetOrCreateEpisode(t, db, season.ID, 1)

	ctx := context.Background()
	// Pre-mark episode watched bypassing libSvc
	_, err := db.Exec(`UPDATE episodes SET watched = 1 WHERE id = ?`, ep.ID)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE titles SET status = 'completed' WHERE id = ?`, titleID)
	require.NoError(t, err)

	// Now unwatch it using the library service
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		returnedTitle, toggledEp, _, err := libSvc.ToggleEpisodeWatched(ctx, tx, titleID, ep.ID)
		require.NoError(t, err)
		assert.False(t, toggledEp.Watched)
		assert.Equal(t, model.TitleStatusWatching, returnedTitle.Status, "returned title should reflect 'watching' status")
		return nil
	}))

	// Verify in DB
	row := db.QueryRow(`SELECT status FROM titles WHERE id = ?`, titleID)
	var finalStatus model.TitleStatus
	require.NoError(t, row.Scan(&finalStatus))
	assert.Equal(t, model.TitleStatusWatching, finalStatus, "DB should reflect 'watching' status")
}

func TestToggleEpisodeWatched_PlanToWatchTransitionsToWatching(t *testing.T) {
	libSvc, db := setupLibraryService(t)
	returning := model.SeriesStatusReturning
	titleID := testutil.CreateTitle(t, db,
		&model.Title{
			Type:         model.TitleTypeSeries,
			IsAnime:      true,
			Year:         2024,
			Status:       model.TitleStatusPlanToWatch,
			SeriesStatus: &returning,
			MatchStatus:  model.MatchStatusConfirmed,
		},
		[]model.TitleName{{Name: "Sword Anime", Language: "en", IsPrimary: true}},
	)
	s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)
	ep1 := testutil.SeedEpisode(t, db, s1.ID, 1, "2024-01-01", false)
	s2 := testutil.GetOrCreateSeason(t, db, titleID, 2)
	_ = testutil.SeedEpisode(t, db, s2.ID, 1, "2099-01-01", false)

	ctx := context.Background()
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		returnedTitle, toggledEp, _, err := libSvc.ToggleEpisodeWatched(ctx, tx, titleID, ep1.ID)
		require.NoError(t, err)
		assert.True(t, toggledEp.Watched)
		assert.Equal(t, model.TitleStatusWatching, returnedTitle.Status)
		return nil
	}))

	var finalStatus model.TitleStatus
	require.NoError(t, db.QueryRow(`SELECT status FROM titles WHERE id = ?`, titleID).Scan(&finalStatus))
	assert.Equal(t, model.TitleStatusWatching, finalStatus)
}

func TestToggleEpisodeWatched_PlanToWatchCompletedSeriesTransitionsToCompleted(t *testing.T) {
	libSvc, db := setupLibraryService(t)
	ended := model.SeriesStatusEnded
	titleID := testutil.CreateTitle(t, db,
		&model.Title{
			Type:         model.TitleTypeSeries,
			Year:         2024,
			Status:       model.TitleStatusPlanToWatch,
			SeriesStatus: &ended,
			MatchStatus:  model.MatchStatusConfirmed,
		},
		[]model.TitleName{{Name: "Ended Series", Language: "en", IsPrimary: true}},
	)
	s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)
	ep1 := testutil.SeedEpisode(t, db, s1.ID, 1, "2024-01-01", false)

	ctx := context.Background()
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		returnedTitle, toggledEp, _, err := libSvc.ToggleEpisodeWatched(ctx, tx, titleID, ep1.ID)
		require.NoError(t, err)
		assert.True(t, toggledEp.Watched)
		assert.Equal(t, model.TitleStatusCompleted, returnedTitle.Status)
		return nil
	}))

	var finalStatus model.TitleStatus
	require.NoError(t, db.QueryRow(`SELECT status FROM titles WHERE id = ?`, titleID).Scan(&finalStatus))
	assert.Equal(t, model.TitleStatusCompleted, finalStatus)
}

func TestMarkEpisodesWatched_PlanToWatchTransitionsToWatching(t *testing.T) {
	libSvc, db := setupLibraryService(t)
	returning := model.SeriesStatusReturning
	titleID := testutil.CreateTitle(t, db,
		&model.Title{
			Type:         model.TitleTypeSeries,
			Year:         2024,
			Status:       model.TitleStatusPlanToWatch,
			SeriesStatus: &returning,
			MatchStatus:  model.MatchStatusConfirmed,
		},
		[]model.TitleName{{Name: "Series Batch", Language: "en", IsPrimary: true}},
	)
	s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)
	ep1 := testutil.SeedEpisode(t, db, s1.ID, 1, "2024-01-01", false)
	ep2 := testutil.SeedEpisode(t, db, s1.ID, 2, "2024-01-08", false)

	ctx := context.Background()
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		returnedTitle, _, err := libSvc.MarkEpisodesWatched(ctx, tx, titleID, []int64{ep1.ID, ep2.ID}, nil, model.WatchEventSourceManual, nil)
		require.NoError(t, err)
		assert.Equal(t, model.TitleStatusWatching, returnedTitle.Status)
		return nil
	}))

	var finalStatus model.TitleStatus
	require.NoError(t, db.QueryRow(`SELECT status FROM titles WHERE id = ?`, titleID).Scan(&finalStatus))
	assert.Equal(t, model.TitleStatusWatching, finalStatus)
}

type recordingInvalidator struct {
	mu    sync.Mutex
	calls [][]string
}

func (r *recordingInvalidator) Invalidate(tags ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	copied := append([]string(nil), tags...)
	r.calls = append(r.calls, copied)
}

func (r *recordingInvalidator) takeAll() [][]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.calls
	r.calls = nil
	return out
}

func TestParseWatchTimestamp(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		want    time.Time
		wantErr bool
	}{
		{
			name:  "date only normalized to noon UTC",
			input: "2026-04-15",
			want:  time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC),
		},
		{
			name:  "trimmed date only",
			input: "  2024-02-29  ",
			want:  time.Date(2024, 2, 29, 12, 0, 0, 0, time.UTC),
		},
		{
			name:  "RFC3339 UTC",
			input: "2026-04-15T20:30:00Z",
			want:  time.Date(2026, 4, 15, 20, 30, 0, 0, time.UTC),
		},
		{
			name:  "RFC3339 with offset converted to UTC",
			input: "2026-04-15T22:30:00+02:00",
			want:  time.Date(2026, 4, 15, 20, 30, 0, 0, time.UTC),
		},
		{
			name:  "RFC3339Nano converted to UTC",
			input: "2026-04-15T20:30:00.123456Z",
			want:  time.Date(2026, 4, 15, 20, 30, 0, 123456000, time.UTC),
		},
		{name: "empty", input: "", wantErr: true},
		{name: "whitespace only", input: "   ", wantErr: true},
		{name: "invalid calendar date", input: "2026-02-30", wantErr: true},
		{name: "malformed string", input: "not-a-date", wantErr: true},
		{name: "zero date", input: "0001-01-01", wantErr: true},
		{name: "zero RFC3339", input: "0001-01-01T00:00:00Z", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := service.ParseWatchTimestamp(tc.input)
			if tc.wantErr {
				require.Error(t, err)
				assert.ErrorIs(t, err, service.ErrInvalidInput)
				return
			}
			require.NoError(t, err)
			assert.True(t, got.Equal(tc.want), "got %v, want %v", got, tc.want)
			assert.Equal(t, time.UTC, got.Location())
		})
	}
}

func TestLibraryService_RecordRewatchTx_Movie(t *testing.T) {
	ctx := context.Background()
	libSvc, db := setupLibraryService(t)
	rt := 120
	initialTime := time.Date(2025, 6, 1, 20, 0, 0, 0, time.UTC)

	movieID := testutil.CreateTitle(t, db, &model.Title{
		Type:              model.TitleTypeMovie,
		Year:              2024,
		Status:            model.TitleStatusCompleted,
		MatchStatus:       model.MatchStatusConfirmed,
		Runtime:           &rt,
		TotalWatchMinutes: 120,
	}, []model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}})
	testutil.CreateWatchEvent(t, db, &model.WatchEvent{
		TitleID:   movieID,
		Source:    model.WatchEventSourcePlex,
		CreatedAt: initialTime,
	})
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		return repository.NewTitleWriter(tx).Update(ctx, movieID, repository.TitleUpdate{
			FirstWatchedAt: &initialTime,
			LastWatchedAt:  &initialTime,
		})
	}))

	// 1. Rewatch with date-only later than initialTime (default scope for movie)
	updated, err := libSvc.RecordRewatchTx(ctx, movieID, service.RewatchRequest{
		WatchedAt: "2026-03-10",
	})
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusCompleted, updated.Status)
	assert.Equal(t, 240, updated.TotalWatchMinutes)
	assert.Equal(t, 2, updated.WatchCount)
	require.NotNil(t, updated.FirstWatchedAt)
	require.NotNil(t, updated.LastWatchedAt)
	assert.Equal(t, initialTime, *updated.FirstWatchedAt)
	assert.Equal(t, time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC), *updated.LastWatchedAt)

	// 2. Backdated rewatch with explicit "movie" scope updates first_watched_at
	updated, err = libSvc.RecordRewatchTx(ctx, movieID, service.RewatchRequest{
		Scope:     "movie",
		WatchedAt: "2024-01-15T21:00:00+02:00",
	})
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusCompleted, updated.Status)
	assert.Equal(t, 360, updated.TotalWatchMinutes)
	assert.Equal(t, 3, updated.WatchCount)
	assert.Equal(t, time.Date(2024, 1, 15, 19, 0, 0, 0, time.UTC), *updated.FirstWatchedAt)
	assert.Equal(t, time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC), *updated.LastWatchedAt)

	// 3. Reject invalid scopes on movie
	for _, badScope := range []string{"season", "episode", "series", "unknown"} {
		_, err := libSvc.RecordRewatchTx(ctx, movieID, service.RewatchRequest{Scope: badScope})
		require.ErrorIs(t, err, service.ErrInvalidInput)
	}
}

func TestLibraryService_RecordRewatchTx_SeriesScopesAndGuards(t *testing.T) {
	ctx := context.Background()
	libSvc, db := setupLibraryService(t)
	rt := 24
	initial := time.Date(2025, 5, 1, 18, 0, 0, 0, time.UTC)

	seriesID := testutil.CreateTitle(t, db, &model.Title{
		Type:              model.TitleTypeSeries,
		Year:              2024,
		Status:            model.TitleStatusCompleted,
		MatchStatus:       model.MatchStatusConfirmed,
		Runtime:           &rt,
		TotalWatchMinutes: 48,
	}, []model.TitleName{{Name: "Series Rewatch", Language: "en", IsPrimary: true}})
	otherSeriesID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2024,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Other Series", Language: "en", IsPrimary: true}})
	watchingID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2024,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Watching Movie", Language: "en", IsPrimary: true}})
	emptySeriesID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2024,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Empty Series", Language: "en", IsPrimary: true}})

	s0 := testutil.GetOrCreateSeason(t, db, seriesID, 0)
	s1 := testutil.GetOrCreateSeason(t, db, seriesID, 1)
	s2 := testutil.GetOrCreateSeason(t, db, seriesID, 2)
	otherS1 := testutil.GetOrCreateSeason(t, db, otherSeriesID, 1)

	// Season 0: ep1 watched, ep2 unwatched special (excluded from full-series rewatch)
	s0ep1 := testutil.SeedEpisode(t, db, s0.ID, 1, "2024-01-01", false)
	s0ep2 := testutil.SeedEpisode(t, db, s0.ID, 2, "2024-01-02", false)
	testutil.MarkEpisodeWatched(t, db, s0ep1.ID, initial)
	testutil.CreateWatchEvent(t, db, &model.WatchEvent{TitleID: seriesID, EpisodeID: &s0ep1.ID, Source: model.WatchEventSourcePlex, CreatedAt: initial})

	// Season 1: ep1 watched, ep2 unwatched aired, ep3 future, ep4 TBA
	testutil.UpsertEpisodesBatch(t, db, s1.ID, []repository.EpisodeUpsert{
		{EpisodeNumber: 1, Name: "Ep1", AirDate: "2024-01-01"},
		{EpisodeNumber: 2, Name: "Ep2", AirDate: "2024-01-08"},
		{EpisodeNumber: 3, Name: "Ep3", AirDate: "2099-01-01"},
		{EpisodeNumber: 4, Name: "TBA", AirDate: "2024-01-15"},
	})
	s1ep1 := testutil.GetOrCreateEpisode(t, db, s1.ID, 1)
	s1ep2 := testutil.GetOrCreateEpisode(t, db, s1.ID, 2)
	testutil.MarkEpisodeWatched(t, db, s1ep1.ID, initial)
	testutil.CreateWatchEvent(t, db, &model.WatchEvent{TitleID: seriesID, EpisodeID: &s1ep1.ID, Source: model.WatchEventSourcePlex, CreatedAt: initial})

	// Season 2: only future episode
	testutil.UpsertEpisodesBatch(t, db, s2.ID, []repository.EpisodeUpsert{
		{EpisodeNumber: 1, Name: "Future", AirDate: "2099-05-01"},
	})

	otherEp := testutil.SeedEpisode(t, db, otherS1.ID, 1, "2024-01-01", true)

	// 1. Full series rewatch (omitted scope defaults to "series"): targets s0ep1, s1ep1, s1ep2 (3 episodes)
	updated, err := libSvc.RecordRewatchTx(ctx, seriesID, service.RewatchRequest{
		WatchedAt: "2026-04-01",
	})
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusCompleted, updated.Status)
	assert.Equal(t, 48+3*24, updated.TotalWatchMinutes)
	assert.Equal(t, 2, updated.WatchCount) // 5 events / 3 distinct episodes -> round(1.666) = 2
	require.NotNil(t, updated.LastWatchedAt)
	assert.Equal(t, time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC), *updated.LastWatchedAt)

	epRepo := repository.NewEpisodeRepository(db)
	gotS0Ep2, err := epRepo.GetByIDAndTitleID(ctx, s0ep2.ID, seriesID)
	require.NoError(t, err)
	assert.False(t, gotS0Ep2.Watched, "unwatched Season 0 special must stay unwatched on full-series rewatch")
	gotS1Ep2, err := epRepo.GetByIDAndTitleID(ctx, s1ep2.ID, seriesID)
	require.NoError(t, err)
	assert.True(t, gotS1Ep2.Watched, "aired regular episode must become watched")

	// 2. Season scope on Season 0 explicitly targets both s0ep1 and s0ep2
	updated, err = libSvc.RecordRewatchTx(ctx, seriesID, service.RewatchRequest{
		Scope:     "season",
		SeasonID:  s0.ID,
		WatchedAt: "2026-04-02",
	})
	require.NoError(t, err)
	assert.Equal(t, 48+5*24, updated.TotalWatchMinutes)
	gotS0Ep2, err = epRepo.GetByIDAndTitleID(ctx, s0ep2.ID, seriesID)
	require.NoError(t, err)
	assert.True(t, gotS0Ep2.Watched)

	// 3. Episode scope on s1ep1
	updated, err = libSvc.RecordRewatchTx(ctx, seriesID, service.RewatchRequest{
		Scope:     "episode",
		EpisodeID: s1ep1.ID,
		WatchedAt: "2026-04-03",
	})
	require.NoError(t, err)
	assert.Equal(t, 48+6*24, updated.TotalWatchMinutes)
	assert.Equal(t, model.TitleStatusCompleted, updated.Status)

	// 4. Error & boundary cases
	_, err = libSvc.RecordRewatchTx(ctx, 999999, service.RewatchRequest{})
	assert.ErrorIs(t, err, service.ErrTitleNotFound)

	_, err = libSvc.RecordRewatchTx(ctx, watchingID, service.RewatchRequest{})
	assert.ErrorIs(t, err, service.ErrInvalidInput)

	_, err = libSvc.RecordRewatchTx(ctx, seriesID, service.RewatchRequest{WatchedAt: "bad-date"})
	assert.ErrorIs(t, err, service.ErrInvalidInput)

	_, err = libSvc.RecordRewatchTx(ctx, seriesID, service.RewatchRequest{Scope: "movie"})
	assert.ErrorIs(t, err, service.ErrInvalidInput)

	_, err = libSvc.RecordRewatchTx(ctx, seriesID, service.RewatchRequest{Scope: "season", SeasonID: 0})
	assert.ErrorIs(t, err, service.ErrInvalidInput)

	_, err = libSvc.RecordRewatchTx(ctx, seriesID, service.RewatchRequest{Scope: "season", SeasonID: otherS1.ID})
	assert.ErrorIs(t, err, service.ErrSeasonNotFound)

	_, err = libSvc.RecordRewatchTx(ctx, seriesID, service.RewatchRequest{Scope: "season", SeasonID: s2.ID})
	assert.ErrorIs(t, err, service.ErrInvalidInput)

	_, err = libSvc.RecordRewatchTx(ctx, seriesID, service.RewatchRequest{Scope: "episode", EpisodeID: 0})
	assert.ErrorIs(t, err, service.ErrInvalidInput)

	_, err = libSvc.RecordRewatchTx(ctx, seriesID, service.RewatchRequest{Scope: "episode", EpisodeID: otherEp.ID})
	assert.ErrorIs(t, err, service.ErrEpisodeNotFound)

	_, err = libSvc.RecordRewatchTx(ctx, emptySeriesID, service.RewatchRequest{Scope: "series"})
	assert.ErrorIs(t, err, service.ErrInvalidInput)
}

func TestLibraryService_UpdateWatchEventDateTx(t *testing.T) {
	ctx := context.Background()
	libSvc, db := setupLibraryService(t)
	rt := 30

	seriesID := testutil.CreateTitle(t, db, &model.Title{
		Type:              model.TitleTypeSeries,
		Year:              2024,
		Status:            model.TitleStatusCompleted,
		MatchStatus:       model.MatchStatusConfirmed,
		Runtime:           &rt,
		TotalWatchMinutes: 60,
	}, []model.TitleName{{Name: "Edit Date Show", Language: "en", IsPrimary: true}})
	otherID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Other", Language: "en", IsPrimary: true}})

	s1 := testutil.GetOrCreateSeason(t, db, seriesID, 1)
	ep1 := testutil.GetOrCreateEpisode(t, db, s1.ID, 1)
	t1 := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	ev1 := testutil.CreateWatchEvent(t, db, &model.WatchEvent{TitleID: seriesID, EpisodeID: &ep1.ID, Source: model.WatchEventSourcePlex, CreatedAt: t1})
	_ = testutil.CreateWatchEvent(t, db, &model.WatchEvent{TitleID: seriesID, EpisodeID: &ep1.ID, Source: model.WatchEventSourceManual, CreatedAt: t2})
	otherEv := testutil.CreateWatchEvent(t, db, &model.WatchEvent{TitleID: otherID, Source: model.WatchEventSourceManual, CreatedAt: t1})

	// Move ev1 forward past t2 -> becomes new last_watched_at while ev2 becomes first_watched_at
	updated, err := libSvc.UpdateWatchEventDateTx(ctx, seriesID, ev1, "2026-04-10")
	require.NoError(t, err)
	assert.Equal(t, 60, updated.TotalWatchMinutes)
	require.NotNil(t, updated.FirstWatchedAt)
	require.NotNil(t, updated.LastWatchedAt)
	assert.Equal(t, t2, *updated.FirstWatchedAt)
	assert.Equal(t, time.Date(2026, 4, 10, 12, 0, 0, 0, time.UTC), *updated.LastWatchedAt)

	gotEp, err := repository.NewEpisodeRepository(db).GetByIDAndTitleID(ctx, ep1.ID, seriesID)
	require.NoError(t, err)
	assert.True(t, gotEp.Watched)
	assert.Equal(t, t2, *gotEp.FirstWatchedAt)
	assert.Equal(t, time.Date(2026, 4, 10, 12, 0, 0, 0, time.UTC), *gotEp.LastWatchedAt)

	// Errors
	_, err = libSvc.UpdateWatchEventDateTx(ctx, seriesID, ev1, "")
	assert.ErrorIs(t, err, service.ErrInvalidInput)
	_, err = libSvc.UpdateWatchEventDateTx(ctx, seriesID, ev1, "bad")
	assert.ErrorIs(t, err, service.ErrInvalidInput)
	_, err = libSvc.UpdateWatchEventDateTx(ctx, seriesID, otherEv, "2026-04-10")
	assert.ErrorIs(t, err, service.ErrWatchEventNotFound)
	_, err = libSvc.UpdateWatchEventDateTx(ctx, seriesID, 999999, "2026-04-10")
	assert.ErrorIs(t, err, service.ErrWatchEventNotFound)
}

func TestLibraryService_DeleteAndRestoreWatchEventTx(t *testing.T) {
	ctx := context.Background()
	libSvc, db := setupLibraryService(t)
	rtEp := 25
	rtMovie := 110
	returning := model.SeriesStatusReturning
	ended := model.SeriesStatusEnded

	t.Run("series delete partial vs sole event and restore previous_status completed", func(t *testing.T) {
		seriesID := testutil.CreateTitle(t, db, &model.Title{
			Type:              model.TitleTypeSeries,
			Year:              2024,
			Status:            model.TitleStatusCompleted,
			SeriesStatus:      &returning,
			MatchStatus:       model.MatchStatusConfirmed,
			Runtime:           &rtEp,
			TotalWatchMinutes: 50,
		}, []model.TitleName{{Name: "Undo Series", Language: "en", IsPrimary: true}})
		s1 := testutil.GetOrCreateSeason(t, db, seriesID, 1)
		ep1 := testutil.SeedEpisode(t, db, s1.ID, 1, "2024-01-01", false)

		payload := `{"player":"TV"}`
		t1 := time.Date(2026, 1, 10, 20, 0, 0, 0, time.UTC)
		t2 := time.Date(2026, 2, 20, 21, 0, 0, 0, time.UTC)
		ev1 := testutil.CreateWatchEvent(t, db, &model.WatchEvent{TitleID: seriesID, EpisodeID: &ep1.ID, Source: model.WatchEventSourcePlex, RawPayload: &payload, CreatedAt: t1})
		ev2 := testutil.CreateWatchEvent(t, db, &model.WatchEvent{TitleID: seriesID, EpisodeID: &ep1.ID, Source: model.WatchEventSourceManual, CreatedAt: t2})
		require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
			return repository.NewEpisodeWriter(tx).SyncWatchState(ctx, ep1.ID, true, &t1, &t2)
		}))

		// Delete newer event (ev2): ep1 remains watched with t1, status stays completed, no AniList push
		res1, err := libSvc.DeleteWatchEventTx(ctx, seriesID, ev2)
		require.NoError(t, err)
		assert.Equal(t, model.TitleStatusCompleted, res1.Title.Status)
		assert.Equal(t, model.TitleStatusCompleted, res1.PreviousStatus)
		assert.Equal(t, 25, res1.Title.TotalWatchMinutes)
		assert.Equal(t, 1, res1.Title.WatchCount)
		assert.Empty(t, collectPendingTasks(t, db))

		gotEp, err := repository.NewEpisodeRepository(db).GetByIDAndTitleID(ctx, ep1.ID, seriesID)
		require.NoError(t, err)
		assert.True(t, gotEp.Watched)
		assert.Equal(t, t1, *gotEp.FirstWatchedAt)
		assert.Equal(t, t1, *gotEp.LastWatchedAt)

		// Delete sole remaining event (ev1): ep1 becomes unwatched, completed series reverts to watching, AniList push enqueued
		res2, err := libSvc.DeleteWatchEventTx(ctx, seriesID, ev1)
		require.NoError(t, err)
		assert.Equal(t, model.TitleStatusWatching, res2.Title.Status)
		assert.Equal(t, model.TitleStatusCompleted, res2.PreviousStatus)
		assert.Equal(t, 0, res2.Title.TotalWatchMinutes)
		assert.Equal(t, 0, res2.Title.WatchCount)
		assert.Nil(t, res2.Title.FirstWatchedAt)
		assert.Nil(t, res2.Title.LastWatchedAt)
		require.NotNil(t, res2.DeletedEvent)
		assert.Equal(t, model.WatchEventSourcePlex, res2.DeletedEvent.Source)
		require.NotNil(t, res2.DeletedEvent.RawPayload)
		assert.Equal(t, payload, *res2.DeletedEvent.RawPayload)

		gotEp, err = repository.NewEpisodeRepository(db).GetByIDAndTitleID(ctx, ep1.ID, seriesID)
		require.NoError(t, err)
		assert.False(t, gotEp.Watched)
		assert.Nil(t, gotEp.FirstWatchedAt)
		assert.Nil(t, gotEp.LastWatchedAt)

		tasks := collectPendingTasks(t, db)
		require.Len(t, tasks, 1)
		assert.Equal(t, model.TaskTypeAniListPushSeason, tasks[0].TaskType)

		// Undo restore preserves source, created_at, raw_payload, and restores completed via previous_status
		prev := string(res2.PreviousStatus)
		restored, err := libSvc.RestoreWatchEventTx(ctx, seriesID, service.RestoreWatchEventRequest{
			EpisodeID:      res2.DeletedEvent.EpisodeID,
			Source:         string(res2.DeletedEvent.Source),
			CreatedAt:      res2.DeletedEvent.CreatedAt.Format(time.RFC3339),
			RawPayload:     res2.DeletedEvent.RawPayload,
			PreviousStatus: &prev,
		})
		require.NoError(t, err)
		assert.Equal(t, model.TitleStatusCompleted, restored.Status)
		assert.Equal(t, 25, restored.TotalWatchMinutes)
		assert.Equal(t, 1, restored.WatchCount)
		require.NotNil(t, restored.FirstWatchedAt)
		assert.Equal(t, t1, *restored.FirstWatchedAt)
		assert.Len(t, collectPendingTasks(t, db), 2)

		events, err := repository.NewWatchEventRepository(db).ListByTitle(seriesID)
		require.NoError(t, err)
		require.Len(t, events, 1)
		assert.Equal(t, model.WatchEventSourcePlex, events[0].Source)
		require.NotNil(t, events[0].RawPayload)
		assert.Equal(t, payload, *events[0].RawPayload)
	})

	t.Run("ended series restores to completed even without previous_status", func(t *testing.T) {
		seriesID := testutil.CreateTitle(t, db, &model.Title{
			Type:         model.TitleTypeSeries,
			Year:         2024,
			Status:       model.TitleStatusWatching,
			SeriesStatus: &ended,
			MatchStatus:  model.MatchStatusConfirmed,
			Runtime:      &rtEp,
		}, []model.TitleName{{Name: "Ended Restore", Language: "en", IsPrimary: true}})
		s1 := testutil.GetOrCreateSeason(t, db, seriesID, 1)
		ep1 := testutil.SeedEpisode(t, db, s1.ID, 1, "2024-01-01", false)

		restored, err := libSvc.RestoreWatchEventTx(ctx, seriesID, service.RestoreWatchEventRequest{
			EpisodeID: &ep1.ID,
			Source:    string(model.WatchEventSourceManual),
			CreatedAt: "2026-03-01",
		})
		require.NoError(t, err)
		assert.Equal(t, model.TitleStatusCompleted, restored.Status)
		assert.Equal(t, 25, restored.TotalWatchMinutes)
	})

	t.Run("movie sole delete keeps completed status and restore recovers totals", func(t *testing.T) {
		movieID := testutil.CreateTitle(t, db, &model.Title{
			Type:              model.TitleTypeMovie,
			Year:              2024,
			Status:            model.TitleStatusCompleted,
			MatchStatus:       model.MatchStatusConfirmed,
			Runtime:           &rtMovie,
			TotalWatchMinutes: 110,
		}, []model.TitleName{{Name: "Completed Movie", Language: "en", IsPrimary: true}})
		t1 := time.Date(2026, 2, 10, 20, 0, 0, 0, time.UTC)
		evID := testutil.CreateWatchEvent(t, db, &model.WatchEvent{TitleID: movieID, Source: model.WatchEventSourceJellyfin, CreatedAt: t1})

		res, err := libSvc.DeleteWatchEventTx(ctx, movieID, evID)
		require.NoError(t, err)
		assert.Equal(t, model.TitleStatusCompleted, res.Title.Status, "deleting sole watch event on movie must preserve completed status")
		assert.Equal(t, 0, res.Title.TotalWatchMinutes)
		assert.Equal(t, 0, res.Title.WatchCount)
		assert.Nil(t, res.Title.FirstWatchedAt)
		assert.Nil(t, res.Title.LastWatchedAt)

		restored, err := libSvc.RestoreWatchEventTx(ctx, movieID, service.RestoreWatchEventRequest{
			EpisodeID: nil,
			Source:    string(res.DeletedEvent.Source),
			CreatedAt: res.DeletedEvent.CreatedAt.Format(time.RFC3339),
		})
		require.NoError(t, err)
		assert.Equal(t, model.TitleStatusCompleted, restored.Status)
		assert.Equal(t, 110, restored.TotalWatchMinutes)
		assert.Equal(t, 1, restored.WatchCount)
		require.NotNil(t, restored.FirstWatchedAt)
		assert.Equal(t, t1, *restored.FirstWatchedAt)
	})

	t.Run("delete and restore validation errors", func(t *testing.T) {
		movieID := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Err Movie", Language: "en", IsPrimary: true}})
		otherSeriesID := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeSeries, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Err Series", Language: "en", IsPrimary: true}})
		s1 := testutil.GetOrCreateSeason(t, db, otherSeriesID, 1)
		ep := testutil.GetOrCreateEpisode(t, db, s1.ID, 1)

		_, err := libSvc.DeleteWatchEventTx(ctx, 999999, 1)
		assert.ErrorIs(t, err, service.ErrTitleNotFound)
		_, err = libSvc.DeleteWatchEventTx(ctx, movieID, 999999)
		assert.ErrorIs(t, err, service.ErrWatchEventNotFound)

		_, err = libSvc.RestoreWatchEventTx(ctx, 999999, service.RestoreWatchEventRequest{Source: "manual", CreatedAt: "2026-01-01"})
		assert.ErrorIs(t, err, service.ErrTitleNotFound)
		_, err = libSvc.RestoreWatchEventTx(ctx, movieID, service.RestoreWatchEventRequest{Source: "invalid", CreatedAt: "2026-01-01"})
		assert.ErrorIs(t, err, service.ErrInvalidInput)
		_, err = libSvc.RestoreWatchEventTx(ctx, movieID, service.RestoreWatchEventRequest{Source: "manual", CreatedAt: "bad"})
		assert.ErrorIs(t, err, service.ErrInvalidInput)
		_, err = libSvc.RestoreWatchEventTx(ctx, movieID, service.RestoreWatchEventRequest{EpisodeID: &ep.ID, Source: "manual", CreatedAt: "2026-01-01"})
		assert.ErrorIs(t, err, service.ErrInvalidInput)
		badEpID := int64(999999)
		_, err = libSvc.RestoreWatchEventTx(ctx, otherSeriesID, service.RestoreWatchEventRequest{EpisodeID: &badEpID, Source: "manual", CreatedAt: "2026-01-01"})
		assert.ErrorIs(t, err, service.ErrEpisodeNotFound)
	})
}

func TestLibraryService_HistoryMutations_DirtyCacheTagsOnCommitOnly(t *testing.T) {
	ctx := context.Background()
	libSvc, db := setupLibraryService(t)
	inv := &recordingInvalidator{}
	database.SetInvalidator(inv)
	t.Cleanup(func() { database.SetInvalidator(nil) })

	movieID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Cache Movie", Language: "en", IsPrimary: true}})
	inv.takeAll()

	// Failed rewatch (bad scope) must NOT trigger invalidation
	_, err := libSvc.RecordRewatchTx(ctx, movieID, service.RewatchRequest{Scope: "season"})
	require.Error(t, err)
	assert.Empty(t, inv.takeAll())

	// Successful rewatch invalidates titles, stats, calendar
	_, err = libSvc.RecordRewatchTx(ctx, movieID, service.RewatchRequest{WatchedAt: "2026-04-01"})
	require.NoError(t, err)
	calls := inv.takeAll()
	require.Len(t, calls, 1)
	assert.ElementsMatch(t, []string{database.TagTitles, database.TagStats, database.TagCalendar}, calls[0])

	events, err := repository.NewWatchEventRepository(db).ListByTitle(movieID)
	require.NoError(t, err)
	require.Len(t, events, 1)

	// Update date invalidates tags
	_, err = libSvc.UpdateWatchEventDateTx(ctx, movieID, events[0].ID, "2026-04-02")
	require.NoError(t, err)
	calls = inv.takeAll()
	require.Len(t, calls, 1)
	assert.ElementsMatch(t, []string{database.TagTitles, database.TagStats, database.TagCalendar}, calls[0])

	// Delete invalidates tags
	delRes, err := libSvc.DeleteWatchEventTx(ctx, movieID, events[0].ID)
	require.NoError(t, err)
	calls = inv.takeAll()
	require.Len(t, calls, 1)
	assert.ElementsMatch(t, []string{database.TagTitles, database.TagStats, database.TagCalendar}, calls[0])

	// Restore invalidates tags
	_, err = libSvc.RestoreWatchEventTx(ctx, movieID, service.RestoreWatchEventRequest{
		Source:    string(delRes.DeletedEvent.Source),
		CreatedAt: delRes.DeletedEvent.CreatedAt.Format(time.RFC3339),
	})
	require.NoError(t, err)
	calls = inv.takeAll()
	require.Len(t, calls, 1)
	assert.ElementsMatch(t, []string{database.TagTitles, database.TagStats, database.TagCalendar}, calls[0])
}

func drainBrokerEvents(ch <-chan service.ServerEvent) []service.ServerEvent {
	var events []service.ServerEvent
	for {
		select {
		case evt, ok := <-ch:
			if !ok {
				return events
			}
			events = append(events, evt)
		default:
			return events
		}
	}
}

func parseEventPayload(t *testing.T, evt service.ServerEvent) map[string]any {
	t.Helper()
	var data map[string]any
	require.NoError(t, json.Unmarshal(evt.Payload, &data))
	return data
}

func TestLibraryService_SSEEvents(t *testing.T) {
	ctx := context.Background()
	broker := service.NewEventBroker()
	defer broker.Close()
	ch, unsub := broker.Subscribe()
	defer unsub()

	// Nil receiver and nil broker must not panic.
	var nilSvc *service.LibraryService
	nilSvc.SetEventBroker(broker)

	libSvc, db := setupLibraryService(t)
	libSvc.SetEventBroker(nil)
	libSvc.SetEventBroker(broker)

	rt := 25
	seriesID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2024,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		Runtime:     &rt,
	}, []model.TitleName{{Name: "SSE Show", Language: "en", IsPrimary: true}})
	s1 := testutil.GetOrCreateSeason(t, db, seriesID, 1)
	ep1 := testutil.SeedEpisode(t, db, s1.ID, 1, "2024-01-01", false)
	ep2 := testutil.SeedEpisode(t, db, s1.ID, 2, "2024-01-08", false)

	assertLibraryEvent := func(wantTitleID int64) {
		t.Helper()
		evts := drainBrokerEvents(ch)
		require.Len(t, evts, 1)
		assert.Equal(t, "title.mutated", evts[0].Type)
		data := parseEventPayload(t, evts[0])
		assert.Equal(t, float64(wantTitleID), data["title_id"])
		assert.Equal(t, "library", data["source"])
	}

	// Inner tx method must NOT emit directly.
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		_, _, _, err := libSvc.ToggleEpisodeWatched(ctx, tx, seriesID, ep1.ID)
		return err
	}))
	assert.Empty(t, drainBrokerEvents(ch))

	// ToggleEpisodeWatchedTx emits on commit and stays silent on error.
	_, _, _, err := libSvc.ToggleEpisodeWatchedTx(ctx, seriesID, 999999)
	require.Error(t, err)
	assert.Empty(t, drainBrokerEvents(ch))

	_, _, _, err = libSvc.ToggleEpisodeWatchedTx(ctx, seriesID, ep1.ID)
	require.NoError(t, err)
	assertLibraryEvent(seriesID)

	// MarkEpisodesWatchedTx & MarkEpisodesUnwatchedTx
	_, _, err = libSvc.MarkEpisodesWatchedTx(ctx, seriesID, []int64{ep1.ID, ep2.ID}, []int64{s1.ID}, model.WatchEventSourceManual, nil)
	require.NoError(t, err)
	assertLibraryEvent(seriesID)

	_, err = libSvc.MarkEpisodesUnwatchedTx(ctx, seriesID, []int64{ep2.ID}, []int64{s1.ID})
	require.NoError(t, err)
	assertLibraryEvent(seriesID)

	// Movie rewatch/update/delete/restore + failed rewatch emits nothing.
	movieID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2024,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "SSE Movie", Language: "en", IsPrimary: true}})

	_, err = libSvc.RecordRewatchTx(ctx, movieID, service.RewatchRequest{Scope: "season"})
	require.Error(t, err)
	assert.Empty(t, drainBrokerEvents(ch))

	_, err = libSvc.RecordRewatchTx(ctx, movieID, service.RewatchRequest{WatchedAt: "2026-04-01"})
	require.NoError(t, err)
	assertLibraryEvent(movieID)

	events, err := repository.NewWatchEventRepository(db).ListByTitle(movieID)
	require.NoError(t, err)
	require.Len(t, events, 1)

	_, err = libSvc.UpdateWatchEventDateTx(ctx, movieID, events[0].ID, "2026-04-02")
	require.NoError(t, err)
	assertLibraryEvent(movieID)

	delRes, err := libSvc.DeleteWatchEventTx(ctx, movieID, events[0].ID)
	require.NoError(t, err)
	assertLibraryEvent(movieID)

	_, err = libSvc.RestoreWatchEventTx(ctx, movieID, service.RestoreWatchEventRequest{
		Source:    string(delRes.DeletedEvent.Source),
		CreatedAt: delRes.DeletedEvent.CreatedAt.Format(time.RFC3339),
	})
	require.NoError(t, err)
	assertLibraryEvent(movieID)

	// CheckAutoComplete emits only when completed == true and tx commits.
	mux := http.NewServeMux()
	mux.HandleFunc("/tv/7001", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      7001,
			"name":    "AutoComplete Show",
			"status":  "Ended",
			"seasons": []map[string]any{{"season_number": 1, "episode_count": 2}},
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	tmdb := matching.NewTMDBClient("test-key")
	tmdb.SetBaseURL(srv.URL)
	pipeline := matching.NewPipeline(tmdb, nil, nil, nil, t.TempDir())
	autoSvc := service.NewLibraryService(
		db,
		repository.NewTitleRepository(db),
		repository.NewSeasonRepository(db),
		repository.NewEpisodeRepository(db),
		repository.NewWatchEventRepository(db),
		repository.NewSettingRepository(db),
		service.NewNoopNotifier(),
		nil,
		pipeline,
	)
	autoSvc.SetEventBroker(broker)

	// Not the final episode -> no event.
	require.NoError(t, autoSvc.CheckAutoComplete(ctx, db, seriesID, 7001, 1, 1))
	assert.Empty(t, drainBrokerEvents(ch))

	// Final episode of ended series -> commits and emits title.mutated.
	require.NoError(t, autoSvc.CheckAutoComplete(ctx, db, seriesID, 7001, 1, 2))
	assertLibraryEvent(seriesID)
}
