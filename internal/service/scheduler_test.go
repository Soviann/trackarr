package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service/matching"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeMetadataSyncer struct {
	refreshCalls atomic.Int32
	onRefresh    func()
}

func (f *fakeMetadataSyncer) RefreshTitles(ctx context.Context) []RefreshResult {
	f.refreshCalls.Add(1)
	if f.onRefresh != nil {
		f.onRefresh()
	}
	return nil
}

type fakeJellyfinMovieSyncer struct {
	calls   atomic.Int32
	summary JellyfinMovieSyncSummary
	err     error
	onSync  func()
}

func (f *fakeJellyfinMovieSyncer) SyncUnwatchedMovies(ctx context.Context) (JellyfinMovieSyncSummary, error) {
	f.calls.Add(1)
	if f.onSync != nil {
		f.onSync()
	}
	return f.summary, f.err
}

type fakeCoverSyncer struct {
	fetchCalls   atomic.Int32
	cleanupCalls atomic.Int32
	onFetch      func()
}

func (f *fakeCoverSyncer) FetchMissingCovers(ctx context.Context) int {
	f.fetchCalls.Add(1)
	if f.onFetch != nil {
		f.onFetch()
	}
	return 0
}

func (f *fakeCoverSyncer) CleanupUnusedCovers(ctx context.Context, day time.Weekday) {
	f.cleanupCalls.Add(1)
}

func setupSchedulerTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestScheduler_NilSafe(t *testing.T) {
	var s *Scheduler
	s.SetShutdownWG(&sync.WaitGroup{})
	s.SetJellyfinMovieSyncer(nil)
	s.SetJellyfinMediaSyncer(nil)
	s.SetExtendedCreditsCatchUpper(nil)
	s.SetNotificationDigest(nil)
	s.startQuietHoursTicker(context.Background(), time.Millisecond)
	s.Start(context.Background(), time.Second)
	s.syncJellyfinMovies(context.Background())
	s.catchUpExtendedCredits(context.Background())
	s.CheckAnnualWrapped(context.Background())
	s.RunMaintenance(context.Background())
}

func TestScheduler_StartContextCancellation(t *testing.T) {
	db := setupSchedulerTestDB(t)
	syncer := &fakeMetadataSyncer{}
	covers := &fakeCoverSyncer{}
	statsRepo := repository.NewStatsRepository(db)
	wrappedRepo := repository.NewWrappedRepository(db)

	sched := NewScheduler(db, syncer, covers, statsRepo, wrappedRepo)

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	sched.SetShutdownWG(&wg)

	sched.Start(ctx, 10*time.Millisecond)

	// Cancel immediately while in startup delay
	cancel()
	wg.Wait()

	assert.Equal(t, int32(0), syncer.refreshCalls.Load())
	assert.Equal(t, int32(0), covers.fetchCalls.Load())
}

func TestScheduler_CheckAnnualWrapped(t *testing.T) {
	db := setupSchedulerTestDB(t)
	syncer := &fakeMetadataSyncer{}
	covers := &fakeCoverSyncer{}
	statsRepo := repository.NewStatsRepository(db)
	wrappedRepo := repository.NewWrappedRepository(db)

	sched := NewScheduler(db, syncer, covers, statsRepo, wrappedRepo)

	previousYear := time.Now().Year() - 1

	// When previous year has no watch activity, no tasks are enqueued
	sched.CheckAnnualWrapped(context.Background())
	taskRepo := repository.NewTaskRepository(db)
	tasks, err := taskRepo.ListPending()
	require.NoError(t, err)
	assert.Empty(t, tasks)

	// Insert watch events for previousYear to give it watch activity
	relDate := fmt.Sprintf("%d-05-01", previousYear)
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		Year:        previousYear,
		ReleaseDate: &relDate,
	}, nil)

	watchedAt := time.Date(previousYear, 6, 15, 20, 0, 0, 0, time.UTC)
	testutil.CreateWatchEvent(t, db, &model.WatchEvent{
		TitleID:   titleID,
		Source:    model.WatchEventSourceManual,
		CreatedAt: watchedAt,
	})

	// Run CheckAnnualWrapped again
	sched.CheckAnnualWrapped(context.Background())

	// Verify task was enqueued for previousYear
	tasks, err = taskRepo.ListPending()
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	assert.Equal(t, model.TaskTypeGenerateWrapped, tasks[0].TaskType)

	// Running again should be a no-op due to deduplication or existing task
	sched.CheckAnnualWrapped(context.Background())
	tasks2, err := taskRepo.ListPending()
	require.NoError(t, err)
	assert.Len(t, tasks2, 1)
}

func TestScheduler_CheckAnnualWrappedAt_Dec15(t *testing.T) {
	db := setupSchedulerTestDB(t)
	statsRepo := repository.NewStatsRepository(db)
	wrappedRepo := repository.NewWrappedRepository(db)
	sched := NewScheduler(db, &fakeMetadataSyncer{}, &fakeCoverSyncer{}, statsRepo, wrappedRepo)
	taskRepo := repository.NewTaskRepository(db)

	relDate := "2026-05-01"
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		Year:        2026,
		ReleaseDate: &relDate,
	}, nil)
	testutil.CreateWatchEvent(t, db, &model.WatchEvent{
		TitleID:   titleID,
		Source:    model.WatchEventSourceManual,
		CreatedAt: time.Date(2026, 6, 15, 20, 0, 0, 0, time.UTC),
	})

	// Boundary: December 14 does NOT enqueue current year 2026
	sched.checkAnnualWrappedAt(context.Background(), time.Date(2026, time.December, 14, 12, 0, 0, 0, time.UTC))
	tasks, err := taskRepo.ListPending()
	require.NoError(t, err)
	assert.Empty(t, tasks)

	// Nominal: December 15 enqueues current year 2026
	sched.checkAnnualWrappedAt(context.Background(), time.Date(2026, time.December, 15, 0, 5, 0, 0, time.UTC))
	tasks, err = taskRepo.ListPending()
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	assert.Equal(t, model.TaskTypeGenerateWrapped, tasks[0].TaskType)
	assert.Contains(t, tasks[0].Payload, `"year":2026`)
}

func TestScheduler_RunMaintenance(t *testing.T) {
	db := setupSchedulerTestDB(t)
	sched := NewScheduler(db, nil, nil, nil, nil)

	// Insert an old dead task (> 14 days) and a recent dead task (< 14 days)
	idOld := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 1}`, nil)
	idRecent := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 2}`, nil)

	twentyDaysAgo := time.Now().Add(-20 * 24 * time.Hour)
	fiveDaysAgo := time.Now().Add(-5 * 24 * time.Hour)

	_, err := db.Exec(`UPDATE task_queue SET status = 'dead', updated_at = ? WHERE id = ?`, twentyDaysAgo, idOld)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE task_queue SET status = 'dead', updated_at = ? WHERE id = ?`, fiveDaysAgo, idRecent)
	require.NoError(t, err)

	sched.RunMaintenance(context.Background())

	taskRepo := repository.NewTaskRepository(db)
	_, err = taskRepo.GetByID(idOld)
	assert.ErrorIs(t, err, sql.ErrNoRows, "old dead task must be purged by RunMaintenance")

	alive, err := taskRepo.GetByID(idRecent)
	require.NoError(t, err)
	assert.Equal(t, idRecent, alive.ID)
}

func TestScheduler_NextDailyMaintenance(t *testing.T) {
	tests := []struct {
		name     string
		now      time.Time
		expected time.Duration
	}{
		{
			name:     "before 04:30 same day",
			now:      time.Date(2026, 10, 11, 2, 30, 0, 0, time.UTC),
			expected: 2 * time.Hour,
		},
		{
			name:     "exactly 04:30 schedules tomorrow",
			now:      time.Date(2026, 10, 11, 4, 30, 0, 0, time.UTC),
			expected: 24 * time.Hour,
		},
		{
			name:     "after 04:30 schedules tomorrow",
			now:      time.Date(2026, 10, 11, 6, 30, 0, 0, time.UTC),
			expected: 22 * time.Hour,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := nextDailyMaintenance(tt.now)
			assert.Equal(t, tt.expected, got)
		})
	}
}

func TestScheduler_JellyfinMovieSync(t *testing.T) {
	t.Run("runInitialPass and runScheduledPass invoke jellyfinSyncer before RefreshTitles", func(t *testing.T) {
		db := setupSchedulerTestDB(t)
		var order []string
		syncer := &fakeMetadataSyncer{
			onRefresh: func() { order = append(order, "refresh") },
		}
		jfSyncer := &fakeJellyfinMovieSyncer{
			summary: JellyfinMovieSyncSummary{Fetched: 2, Unwatched: 1, Created: 1},
			onSync:  func() { order = append(order, "jellyfin") },
		}

		sched := NewScheduler(db, syncer, nil, nil, nil)
		sched.SetJellyfinMovieSyncer(jfSyncer)

		sched.runInitialPass(context.Background())
		assert.Equal(t, []string{"jellyfin", "refresh"}, order)
		assert.Equal(t, int32(1), jfSyncer.calls.Load())
		assert.Equal(t, int32(1), syncer.refreshCalls.Load())

		order = nil
		sched.runScheduledPass(context.Background())
		assert.Equal(t, []string{"jellyfin", "refresh"}, order)
		assert.Equal(t, int32(2), jfSyncer.calls.Load())
		assert.Equal(t, int32(2), syncer.refreshCalls.Load())
	})

	t.Run("tolerates nil syncer and sync errors without halting scheduler", func(t *testing.T) {
		db := setupSchedulerTestDB(t)
		syncer := &fakeMetadataSyncer{}
		sched := NewScheduler(db, syncer, nil, nil, nil)

		// Nil jellyfinSyncer
		assert.NotPanics(t, func() {
			sched.runInitialPass(context.Background())
			sched.runScheduledPass(context.Background())
		})
		assert.Equal(t, int32(2), syncer.refreshCalls.Load())

		// Error from jellyfinSyncer
		jfSyncer := &fakeJellyfinMovieSyncer{
			err: fmt.Errorf("jellyfin offline"),
		}
		sched.SetJellyfinMovieSyncer(jfSyncer)
		assert.NotPanics(t, func() {
			sched.runInitialPass(context.Background())
			sched.runScheduledPass(context.Background())
		})
		assert.Equal(t, int32(2), jfSyncer.calls.Load())
		assert.Equal(t, int32(4), syncer.refreshCalls.Load())
	})

	t.Run("runs real JellyfinSyncService during initial pass using SQLite settings", func(t *testing.T) {
		db := setupSchedulerTestDB(t)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items": []map[string]any{
					{
						"Id":             "jf-sched-1",
						"Name":           "Interstellar",
						"Type":           "Movie",
						"ProductionYear": 2014,
						"ProviderIds":    map[string]string{"Tmdb": "157336"},
					},
				},
			})
		}))
		defer server.Close()

		tx, err := db.Begin()
		require.NoError(t, err)
		sw := repository.NewSettingWriter(tx)
		require.NoError(t, sw.Set(context.Background(), repository.SettingKeyJellyfinURL, server.URL))
		require.NoError(t, sw.Set(context.Background(), repository.SettingKeyJellyfinAPIKey, "sched-key"))
		require.NoError(t, sw.Set(context.Background(), repository.SettingKeyJellyfinUserID, "sched-user"))
		require.NoError(t, tx.Commit())

		jfSvc := NewJellyfinSyncService(db, JellyfinSyncConfig{HTTPClient: server.Client()}, testutil.NopLogger())
		jfSvc.SetAPILimiter(NewAPILimiter(10, 1))

		sched := NewScheduler(db, nil, nil, nil, nil)
		sched.SetJellyfinMovieSyncer(jfSvc)
		sched.runInitialPass(context.Background())

		tmdbID := int64(157336)
		movieType := model.TitleTypeMovie
		title, err := repository.NewTitleRepository(db).FindByExternalID(nil, &tmdbID, nil, nil, nil, &movieType)
		require.NoError(t, err)
		assert.Equal(t, model.TitleStatusPlanToWatch, title.Status)
		assert.NotNil(t, title.DownloadedAt)
	})

	t.Run("SetJellyfinMediaSyncer syncs both unwatched movies and series before RefreshTitles without running catchup", func(t *testing.T) {
		db := setupSchedulerTestDB(t)
		var queries []string
		var order []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			queries = append(queries, r.URL.RawQuery)
			order = append(order, "jellyfin")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items": []map[string]any{
					{
						"Id": "jf-m1", "Name": "Dune", "Type": "Movie", "ProductionYear": 2021,
						"ProviderIds": map[string]string{"Tmdb": "438631"},
					},
					{
						"Id": "jf-s1", "Name": "Severance", "Type": "Series", "ProductionYear": 2022,
						"ProviderIds": map[string]string{"Tmdb": "95396"},
					},
					{
						"Id": "jf-w-m", "Name": "Watched Movie", "Type": "Movie", "ProductionYear": 2020,
						"ProviderIds": map[string]string{"Tmdb": "999111"},
						"UserData":    map[string]any{"Played": true},
					},
				},
			})
		}))
		defer server.Close()

		testutil.SetSetting(t, db, repository.SettingKeyJellyfinURL, server.URL)
		testutil.SetSetting(t, db, repository.SettingKeyJellyfinAPIKey, "sched-key")
		testutil.SetSetting(t, db, repository.SettingKeyJellyfinUserID, "sched-user")

		syncer := &fakeMetadataSyncer{
			onRefresh: func() { order = append(order, "refresh") },
		}
		jfSvc := NewJellyfinSyncService(db, JellyfinSyncConfig{HTTPClient: server.Client()}, testutil.NopLogger())
		jfSvc.SetAPILimiter(NewAPILimiter(10, 1))

		sched := NewScheduler(db, syncer, nil, nil, nil)
		sched.SetJellyfinMediaSyncer(jfSvc)

		sched.runInitialPass(context.Background())
		assert.Equal(t, []string{"jellyfin", "refresh"}, order)

		order = nil
		sched.runScheduledPass(context.Background())
		assert.Equal(t, []string{"jellyfin", "refresh"}, order)

		require.Len(t, queries, 2)
		assert.Equal(t, "includeItemTypes=Movie,Series&recursive=true&fields=ProviderIds", queries[0])
		assert.Equal(t, "includeItemTypes=Movie,Series&recursive=true&fields=ProviderIds", queries[1])

		titleRepo := repository.NewTitleRepository(db)
		movieType := model.TitleTypeMovie
		duneTMDB := int64(438631)
		movie, err := titleRepo.FindByExternalID(nil, &duneTMDB, nil, nil, nil, &movieType)
		require.NoError(t, err)
		assert.NotNil(t, movie.DownloadedAt)

		seriesType := model.TitleTypeSeries
		sevTMDB := int64(95396)
		series, err := titleRepo.FindByExternalID(nil, &sevTMDB, nil, nil, nil, &seriesType)
		require.NoError(t, err)
		assert.Nil(t, series.DownloadedAt)
		assert.Equal(t, model.TitleStatusPlanToWatch, series.Status)

		// Played movie must NOT be touched by scheduler unwatched sync
		watchedTMDB := int64(999111)
		_, err = titleRepo.FindByExternalID(nil, &watchedTMDB, nil, nil, nil, &movieType)
		assert.ErrorIs(t, err, sql.ErrNoRows)
	})
}

type fakeSyncAndCatchUp struct {
	refreshCalls atomic.Int32
	catchUpCalls atomic.Int32
	onRefresh    func()
	onCatchUp    func()
}

func (f *fakeSyncAndCatchUp) RefreshTitles(_ context.Context) []RefreshResult {
	f.refreshCalls.Add(1)
	if f.onRefresh != nil {
		f.onRefresh()
	}
	return nil
}

func (f *fakeSyncAndCatchUp) CatchUpExtendedCredits(_ context.Context) int {
	f.catchUpCalls.Add(1)
	if f.onCatchUp != nil {
		f.onCatchUp()
	}
	return 1
}

type fakeCreditsCatchUpper struct {
	calls     atomic.Int32
	onCatchUp func()
}

func (f *fakeCreditsCatchUpper) CatchUpExtendedCredits(_ context.Context) int {
	f.calls.Add(1)
	if f.onCatchUp != nil {
		f.onCatchUp()
	}
	return 2
}

func TestScheduler_ExtendedCreditsCatchUp(t *testing.T) {
	t.Run("auto-wired syncSvc runs catch-up after RefreshTitles on initial and scheduled passes", func(t *testing.T) {
		db := setupSchedulerTestDB(t)
		var order []string
		syncer := &fakeSyncAndCatchUp{
			onRefresh: func() { order = append(order, "refresh") },
			onCatchUp: func() { order = append(order, "catchup") },
		}

		sched := NewScheduler(db, syncer, nil, nil, nil)

		sched.runInitialPass(context.Background())
		assert.Equal(t, []string{"refresh", "catchup"}, order)
		assert.Equal(t, int32(1), syncer.refreshCalls.Load())
		assert.Equal(t, int32(1), syncer.catchUpCalls.Load())

		order = nil
		sched.runScheduledPass(context.Background())
		assert.Equal(t, []string{"refresh", "catchup"}, order)
		assert.Equal(t, int32(2), syncer.refreshCalls.Load())
		assert.Equal(t, int32(2), syncer.catchUpCalls.Load())
	})

	t.Run("SetExtendedCreditsCatchUpper runs after fakeMetadataSyncer without breaking MetadataSyncer", func(t *testing.T) {
		db := setupSchedulerTestDB(t)
		var order []string
		syncer := &fakeMetadataSyncer{
			onRefresh: func() { order = append(order, "refresh") },
		}
		catchUpper := &fakeCreditsCatchUpper{
			onCatchUp: func() { order = append(order, "catchup") },
		}

		sched := NewScheduler(db, syncer, nil, nil, nil)
		sched.SetExtendedCreditsCatchUpper(catchUpper)

		sched.runInitialPass(context.Background())
		assert.Equal(t, []string{"refresh", "catchup"}, order)
		assert.Equal(t, int32(1), catchUpper.calls.Load())
	})

	t.Run("cancelled context skips catch-up", func(t *testing.T) {
		db := setupSchedulerTestDB(t)
		catchUpper := &fakeCreditsCatchUpper{}
		sched := NewScheduler(db, nil, nil, nil, nil)
		sched.SetExtendedCreditsCatchUpper(catchUpper)

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		sched.catchUpExtendedCredits(ctx)
		assert.Equal(t, int32(0), catchUpper.calls.Load())
	})

	t.Run("runs real BackgroundService catch-up during runInitialPass", func(t *testing.T) {
		db := setupSchedulerTestDB(t)
		tmdbID := int64(438631)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == fmt.Sprintf("/movie/%d", tmdbID) {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"id": tmdbID,
					"credits": map[string]any{
						"crew": []map[string]any{
							{"name": "Denis Villeneuve", "job": "Director", "department": "Directing"},
							{"name": "Jon Spaihts", "job": "Screenplay", "department": "Writing"},
							{"name": "Hans Zimmer", "job": "Original Music Composer", "department": "Sound"},
						},
					},
				})
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer server.Close()

		tmdbClient := matching.NewTMDBClient("test-key")
		tmdbClient.SetBaseURL(server.URL)

		titleRepo := repository.NewTitleRepository(db)
		settingRepo := repository.NewSettingRepository(db)
		bgSvc := NewBackgroundService(db, titleRepo, settingRepo, tmdbClient, nil, NewNoopNotifier())
		bgSvc.SetAPILimiter(NewAPILimiter(1000, 100))

		id := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2021,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &tmdbID,
		}, []model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}})

		sched := NewScheduler(db, bgSvc, nil, nil, nil)
		sched.runInitialPass(context.Background())

		got, err := titleRepo.GetByID(id)
		require.NoError(t, err)
		assert.NotNil(t, got.CreditsRefreshedAt)
		require.NotNil(t, got.Credits)
		assert.Contains(t, *got.Credits, "Jon Spaihts")
		assert.Contains(t, *got.Credits, "Hans Zimmer")
	})
}

func TestScheduler_JobStatuses(t *testing.T) {
	var nilSched *Scheduler
	assert.Empty(t, nilSched.JobStatuses())

	db := setupSchedulerTestDB(t)
	sched := NewScheduler(db, nil, nil, nil, nil)
	sched.RunMaintenance(context.Background())

	statuses := sched.JobStatuses()
	require.Len(t, statuses, 1)
	assert.Equal(t, "maintenance", statuses[0].Job)
	assert.Equal(t, "ok", statuses[0].Status)
	assert.False(t, statuses[0].LastRunAt.IsZero())
}

func TestScheduler_RunnableAllowlist(t *testing.T) {
	want := []string{
		SchedulerJobCoversFetch,
		SchedulerJobExtendedCredits,
		SchedulerJobJellyfinUnwatched,
		SchedulerJobMaintenance,
		SchedulerJobMetadataRefresh,
	}
	got := RunnableSchedulerJobs()
	assert.Equal(t, want, got)

	// Mutating the returned slice must not corrupt the allowlist.
	got[0] = "mutated"
	assert.Equal(t, want, RunnableSchedulerJobs())

	for _, job := range want {
		assert.True(t, IsRunnableSchedulerJob(job), "expected %q to be runnable", job)
	}
	for _, invalid := range []string{"", "covers_cleanup", "unknown", " covers_fetch ", "COVERS_FETCH"} {
		assert.False(t, IsRunnableSchedulerJob(invalid), "expected %q to be rejected", invalid)
	}
}

func TestScheduler_RunJobNow_ValidationAndNilSafety(t *testing.T) {
	var nilSched *Scheduler
	assert.ErrorIs(t, nilSched.RunJobNow(context.Background(), SchedulerJobMaintenance), ErrUnknownSchedulerJob)

	sched := NewScheduler(nil, nil, nil, nil, nil)
	for _, invalid := range []string{"", "covers_cleanup", "unknown", " covers_fetch "} {
		assert.ErrorIs(t, sched.RunJobNow(context.Background(), invalid), ErrUnknownSchedulerJob)
	}
}

func TestScheduler_RunJobNow_NominalAllJobs(t *testing.T) {
	db := setupSchedulerTestDB(t)
	covers := &fakeCoverSyncer{}
	catchUpper := &fakeCreditsCatchUpper{}
	jfSyncer := &fakeJellyfinMovieSyncer{summary: JellyfinMovieSyncSummary{Fetched: 3, Created: 1}}
	metaSyncer := &fakeMetadataSyncer{}

	sched := NewScheduler(db, metaSyncer, covers, nil, nil)
	sched.SetExtendedCreditsCatchUpper(catchUpper)
	sched.SetJellyfinMovieSyncer(jfSyncer)

	var wg sync.WaitGroup
	sched.SetShutdownWG(&wg)

	for _, job := range RunnableSchedulerJobs() {
		require.NoError(t, sched.RunJobNow(context.Background(), job), "job=%s", job)
	}
	wg.Wait()

	assert.Equal(t, int32(1), covers.fetchCalls.Load())
	assert.Equal(t, int32(1), catchUpper.calls.Load())
	assert.Equal(t, int32(1), jfSyncer.calls.Load())
	assert.Equal(t, int32(1), metaSyncer.refreshCalls.Load())

	statuses := sched.JobStatuses()
	require.Len(t, statuses, 5)
	for _, st := range statuses {
		assert.Equal(t, "ok", st.Status, "job=%s", st.Job)
		assert.False(t, st.LastRunAt.IsZero(), "job=%s", st.Job)
	}
}

func TestScheduler_RunJobNow_NilContextAndZeroValueSkipped(t *testing.T) {
	// Zero-value Scheduler must lazily initialize jobMu and record "skipped" for nil deps.
	var zeroSched Scheduler
	var wg sync.WaitGroup
	zeroSched.SetShutdownWG(&wg)

	for _, job := range RunnableSchedulerJobs() {
		// Pass nil context to verify fallback to context.Background().
		//nolint:staticcheck // intentionally testing nil context fallback
		require.NoError(t, zeroSched.RunJobNow(nil, job), "job=%s", job)
	}
	wg.Wait()

	statuses := zeroSched.JobStatuses()
	require.Len(t, statuses, 5)
	for _, st := range statuses {
		assert.Equal(t, "skipped", st.Status, "job=%s", st.Job)
		assert.Equal(t, "not configured", st.Summary, "job=%s", st.Job)
	}
}

func TestScheduler_RunJobNow_CancelledContextSkipsWork(t *testing.T) {
	covers := &fakeCoverSyncer{}
	sched := NewScheduler(nil, nil, covers, nil, nil)
	var wg sync.WaitGroup
	sched.SetShutdownWG(&wg)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	require.NoError(t, sched.RunJobNow(ctx, SchedulerJobCoversFetch))
	wg.Wait()

	assert.Equal(t, int32(0), covers.fetchCalls.Load())
	assert.Empty(t, sched.JobStatuses())
}

func TestScheduler_RunJobNow_SameJobConflictAndParallelDifferentJobs(t *testing.T) {
	coversStarted := make(chan struct{})
	coversRelease := make(chan struct{})
	covers := &fakeCoverSyncer{
		onFetch: func() {
			close(coversStarted)
			<-coversRelease
		},
	}

	metaStarted := make(chan struct{})
	metaRelease := make(chan struct{})
	meta := &fakeMetadataSyncer{
		onRefresh: func() {
			close(metaStarted)
			<-metaRelease
		},
	}

	sched := NewScheduler(nil, meta, covers, nil, nil)
	var wg sync.WaitGroup
	sched.SetShutdownWG(&wg)

	// Start covers_fetch manually and wait until it is executing.
	require.NoError(t, sched.RunJobNow(context.Background(), SchedulerJobCoversFetch))
	<-coversStarted

	// Same job must immediately return ErrSchedulerJobRunning.
	assert.ErrorIs(t, sched.RunJobNow(context.Background(), SchedulerJobCoversFetch), ErrSchedulerJobRunning)

	// Different job must execute concurrently while covers_fetch is still blocked.
	require.NoError(t, sched.RunJobNow(context.Background(), SchedulerJobMetadataRefresh))
	select {
	case <-metaStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("metadata_refresh did not run in parallel with covers_fetch")
	}

	close(coversRelease)
	close(metaRelease)
	wg.Wait()

	// After completion and wg.Wait(), mutex is released and the same job can run again.
	covers.onFetch = nil
	require.NoError(t, sched.RunJobNow(context.Background(), SchedulerJobCoversFetch))
	wg.Wait()
	assert.Equal(t, int32(2), covers.fetchCalls.Load())
}

func TestScheduler_RunJobNow_ScheduledAndManualLockContention(t *testing.T) {
	t.Run("scheduled skips while manual holds lock", func(t *testing.T) {
		coversStarted := make(chan struct{})
		coversRelease := make(chan struct{})
		covers := &fakeCoverSyncer{
			onFetch: func() {
				if coversStarted != nil {
					close(coversStarted)
					<-coversRelease
				}
			},
		}

		sched := NewScheduler(nil, nil, covers, nil, nil)
		var wg sync.WaitGroup
		sched.SetShutdownWG(&wg)

		require.NoError(t, sched.RunJobNow(context.Background(), SchedulerJobCoversFetch))
		<-coversStarted

		// Scheduled helper must skip without invoking FetchMissingCovers again.
		sched.fetchMissingCovers(context.Background())
		assert.Equal(t, int32(1), covers.fetchCalls.Load())

		close(coversRelease)
		wg.Wait()
	})

	t.Run("manual returns ErrSchedulerJobRunning while scheduled holds lock", func(t *testing.T) {
		cases := []struct {
			name        string
			job         string
			setup       func(t *testing.T, onStart func()) *Scheduler
			runSchedule func(s *Scheduler)
		}{
			{
				name: SchedulerJobCoversFetch,
				job:  SchedulerJobCoversFetch,
				setup: func(_ *testing.T, onStart func()) *Scheduler {
					return NewScheduler(nil, nil, &fakeCoverSyncer{onFetch: onStart}, nil, nil)
				},
				runSchedule: func(s *Scheduler) { s.fetchMissingCovers(context.Background()) },
			},
			{
				name: SchedulerJobMetadataRefresh,
				job:  SchedulerJobMetadataRefresh,
				setup: func(_ *testing.T, onStart func()) *Scheduler {
					return NewScheduler(nil, &fakeMetadataSyncer{onRefresh: onStart}, nil, nil, nil)
				},
				runSchedule: func(s *Scheduler) { s.refreshMetadata(context.Background(), "scheduled test") },
			},
			{
				name: SchedulerJobExtendedCredits,
				job:  SchedulerJobExtendedCredits,
				setup: func(_ *testing.T, onStart func()) *Scheduler {
					s := NewScheduler(nil, nil, nil, nil, nil)
					s.SetExtendedCreditsCatchUpper(&fakeCreditsCatchUpper{onCatchUp: onStart})
					return s
				},
				runSchedule: func(s *Scheduler) { s.catchUpExtendedCredits(context.Background()) },
			},
			{
				name: SchedulerJobJellyfinUnwatched,
				job:  SchedulerJobJellyfinUnwatched,
				setup: func(_ *testing.T, onStart func()) *Scheduler {
					s := NewScheduler(nil, nil, nil, nil, nil)
					s.SetJellyfinMovieSyncer(&fakeJellyfinMovieSyncer{onSync: onStart})
					return s
				},
				runSchedule: func(s *Scheduler) { s.syncJellyfinMovies(context.Background()) },
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				started := make(chan struct{})
				release := make(chan struct{})
				sched := tc.setup(t, func() {
					close(started)
					<-release
				})

				done := make(chan struct{})
				go func() {
					defer close(done)
					tc.runSchedule(sched)
				}()
				<-started

				assert.ErrorIs(t, sched.RunJobNow(context.Background(), tc.job), ErrSchedulerJobRunning)

				close(release)
				<-done
			})
		}

		// Maintenance lock contention via direct mutex hold (since RunMaintenance is fast on :memory:).
		t.Run(SchedulerJobMaintenance, func(t *testing.T) {
			db := setupSchedulerTestDB(t)
			sched := NewScheduler(db, nil, nil, nil, nil)
			mu := sched.jobLock(SchedulerJobMaintenance)
			mu.Lock()
			assert.ErrorIs(t, sched.RunJobNow(context.Background(), SchedulerJobMaintenance), ErrSchedulerJobRunning)
			sched.RunMaintenance(context.Background())
			assert.Empty(t, sched.JobStatuses(), "scheduled maintenance must skip when mutex is held")
			mu.Unlock()
		})
	})
}

func TestScheduler_RunJobNow_PanicRecoveryReleasesLockAndWG(t *testing.T) {
	shouldPanic := atomic.Bool{}
	shouldPanic.Store(true)
	covers := &fakeCoverSyncer{
		onFetch: func() {
			if shouldPanic.Load() {
				panic("boom")
			}
		},
	}

	sched := NewScheduler(nil, nil, covers, nil, nil)
	var wg sync.WaitGroup
	sched.SetShutdownWG(&wg)

	require.NoError(t, sched.RunJobNow(context.Background(), SchedulerJobCoversFetch))

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("shutdownWG did not complete after job panic")
	}

	statuses := sched.JobStatuses()
	require.Len(t, statuses, 1)
	assert.Equal(t, SchedulerJobCoversFetch, statuses[0].Job)
	assert.Equal(t, "error", statuses[0].Status)
	assert.Contains(t, statuses[0].LastError, "panic: boom")

	// Mutex must have been released so the next manual trigger succeeds.
	shouldPanic.Store(false)
	require.NoError(t, sched.RunJobNow(context.Background(), SchedulerJobCoversFetch))
	wg.Wait()

	statuses = sched.JobStatuses()
	require.Len(t, statuses, 1)
	assert.Equal(t, "ok", statuses[0].Status)
	assert.Empty(t, statuses[0].LastError)
}

type fakeNotificationDigest struct {
	calls     atomic.Int32
	onProcess func(call int32) error
}

func (f *fakeNotificationDigest) ProcessQuietHoursDigest(_ context.Context) error {
	n := f.calls.Add(1)
	if f.onProcess != nil {
		return f.onProcess(n)
	}
	return nil
}

func TestScheduler_QuietHoursTicker(t *testing.T) {
	t.Run("not exposed in manual runnable allowlist", func(t *testing.T) {
		assert.False(t, IsRunnableSchedulerJob("quiet_hours_digest"))
		assert.False(t, IsRunnableSchedulerJob("morning_digest"))
	})

	t.Run("invokes digest processor on ticks, survives errors and panics, and exits via shutdownWG", func(t *testing.T) {
		thirdTick := make(chan struct{})
		var closeOnce sync.Once
		digest := &fakeNotificationDigest{
			onProcess: func(call int32) error {
				switch call {
				case 1:
					return fmt.Errorf("transient digest failure")
				case 2:
					panic("digest boom")
				default:
					closeOnce.Do(func() { close(thirdTick) })
					return nil
				}
			},
		}

		sched := NewScheduler(nil, nil, nil, nil, nil)
		sched.SetNotificationDigest(digest)

		ctx, cancel := context.WithCancel(context.Background())
		var wg sync.WaitGroup
		sched.SetShutdownWG(&wg)

		sched.startQuietHoursTicker(ctx, 10*time.Millisecond)

		select {
		case <-thirdTick:
		case <-time.After(2 * time.Second):
			t.Fatalf("expected at least 3 digest ticks after error and panic, got %d", digest.calls.Load())
		}

		cancel()
		done := make(chan struct{})
		go func() {
			wg.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("shutdownWG did not drain after context cancellation")
		}
		assert.GreaterOrEqual(t, digest.calls.Load(), int32(3))
		assert.Empty(t, sched.JobStatuses(), "quiet hours ticker must not pollute job history")
	})

	t.Run("Start tracks quiet hours ticker in shutdownWG and cancels cleanly", func(t *testing.T) {
		digest := &fakeNotificationDigest{}
		sched := NewScheduler(nil, nil, nil, nil, nil)
		sched.SetNotificationDigest(digest)

		ctx, cancel := context.WithCancel(context.Background())
		var wg sync.WaitGroup
		sched.SetShutdownWG(&wg)

		sched.Start(ctx, time.Hour)
		cancel()

		done := make(chan struct{})
		go func() {
			wg.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("Start did not stop quiet hours ticker on context cancellation")
		}
		assert.Equal(t, int32(0), digest.calls.Load())
	})
}
