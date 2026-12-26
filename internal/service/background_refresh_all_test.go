package service_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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

func TestRefreshAllJob_Lifecycle(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	t.Cleanup(func() { db.Close() })

	titleRepo := repository.NewTitleRepository(db)
	settingRepo := repository.NewSettingRepository(db)
	bgSvc := service.NewBackgroundService(db, titleRepo, settingRepo, nil, nil, nil)

	// Insert 2 test titles
	ctx := context.Background()
	testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2020,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Movie 1", Language: "en", IsPrimary: true}})

	testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2021,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Movie 2", Language: "en", IsPrimary: true}})

	// 1. Initial progress is idle
	prog := bgSvc.GetRefreshAllProgress()
	assert.Equal(t, service.RefreshStatusIdle, prog.Status)

	// 2. Start job
	startedProg, err := bgSvc.StartRefreshAllJob(ctx, false)
	require.NoError(t, err)
	assert.Equal(t, service.RefreshStatusRunning, startedProg.Status)

	// 3. Second start while running returns conflict
	_, err = bgSvc.StartRefreshAllJob(ctx, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already in progress")

	// Wait for job to finish 2 titles
	require.Eventually(t, func() bool {
		p := bgSvc.GetRefreshAllProgress()
		return p.Status == service.RefreshStatusCompleted
	}, 5*time.Second, 100*time.Millisecond)

	// Verify status after completion
	finalProg := bgSvc.GetRefreshAllProgress()
	assert.Equal(t, service.RefreshStatusCompleted, finalProg.Status)
	assert.Equal(t, 2, finalProg.TotalTitles)
	assert.Equal(t, 2, finalProg.ProcessedTitles)
}

func TestRefreshAllJob_Cancel(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	t.Cleanup(func() { db.Close() })

	titleRepo := repository.NewTitleRepository(db)
	settingRepo := repository.NewSettingRepository(db)
	bgSvc := service.NewBackgroundService(db, titleRepo, settingRepo, nil, nil, nil)

	// 1. Cancel on idle is a no-op
	prog, err := bgSvc.CancelRefreshAllJob()
	require.NoError(t, err)
	assert.Equal(t, service.RefreshStatusIdle, prog.Status)

	// 2. Start job then immediately cancel
	_, err = bgSvc.StartRefreshAllJob(context.Background(), false)
	require.NoError(t, err)

	cancelledProg, err := bgSvc.CancelRefreshAllJob()
	require.NoError(t, err)
	assert.Equal(t, service.RefreshStatusPaused, cancelledProg.Status)
}

func TestBackgroundService_SSEEvents(t *testing.T) {
	ctx := context.Background()
	broker := service.NewEventBroker()
	defer broker.Close()
	ch, unsub := broker.Subscribe()
	defer unsub()

	var nilSvc *service.BackgroundService
	nilSvc.SetEventBroker(broker)

	t.Run("refresh all emits progress lifecycle and single bulk title.mutated", func(t *testing.T) {
		db, _, err := database.Open(":memory:")
		require.NoError(t, err)
		require.NoError(t, database.Migrate(db))
		t.Cleanup(func() { db.Close() })

		bgSvc := service.NewBackgroundService(db, repository.NewTitleRepository(db), repository.NewSettingRepository(db), nil, nil, nil)
		bgSvc.SetAPILimiter(service.NewAPILimiter(100, 100))
		bgSvc.SetEventBroker(nil)
		bgSvc.SetEventBroker(broker)

		// Cancel on idle emits nothing.
		_, err = bgSvc.CancelRefreshAllJob()
		require.NoError(t, err)
		assert.Empty(t, drainBrokerEvents(ch))

		testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeMovie, Year: 2020, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "M1", Language: "en", IsPrimary: true}})
		testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeMovie, Year: 2021, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "M2", Language: "en", IsPrimary: true}})

		_, err = bgSvc.StartRefreshAllJob(ctx, true)
		require.NoError(t, err)

		require.Eventually(t, func() bool {
			return bgSvc.GetRefreshAllProgress().Status == service.RefreshStatusCompleted
		}, 5*time.Second, 20*time.Millisecond)

		evts := drainBrokerEvents(ch)
		var statuses []string
		var bulkEvents []map[string]any
		for _, evt := range evts {
			data := parseEventPayload(t, evt)
			switch evt.Type {
			case "refresh.progress":
				statuses = append(statuses, data["status"].(string))
			case "title.mutated":
				bulkEvents = append(bulkEvents, data)
			}
		}
		require.NotEmpty(t, statuses)
		assert.Equal(t, string(service.RefreshStatusRunning), statuses[0])
		assert.Equal(t, string(service.RefreshStatusCompleted), statuses[len(statuses)-1])
		require.Len(t, bulkEvents, 1)
		assert.Equal(t, true, bulkEvents[0]["bulk"])
		assert.Equal(t, float64(2), bulkEvents[0]["count"])
		assert.Equal(t, "background", bulkEvents[0]["source"])
	})

	t.Run("refresh all skips progress SSE when settings persistence is unavailable", func(t *testing.T) {
		db, _, err := database.Open(":memory:")
		require.NoError(t, err)
		require.NoError(t, database.Migrate(db))
		t.Cleanup(func() { db.Close() })

		bgSvc := service.NewBackgroundService(db, repository.NewTitleRepository(db), nil, nil, nil, nil)
		bgSvc.SetEventBroker(broker)

		_, err = bgSvc.StartRefreshAllJob(ctx, true)
		require.NoError(t, err)
		require.Eventually(t, func() bool {
			return bgSvc.GetRefreshAllProgress().Status == service.RefreshStatusCompleted
		}, 5*time.Second, 20*time.Millisecond)

		assert.Empty(t, drainBrokerEvents(ch))
	})

	t.Run("RefreshByID, RefreshTitles, and CatchUpExtendedCredits emit accurately", func(t *testing.T) {
		db, _, err := database.Open(":memory:")
		require.NoError(t, err)
		require.NoError(t, database.Migrate(db))
		t.Cleanup(func() { db.Close() })

		// Without clients: RefreshByID and RefreshTitles emit nothing.
		noClientSvc := service.NewBackgroundService(db, repository.NewTitleRepository(db), repository.NewSettingRepository(db), nil, nil, nil)
		noClientSvc.SetAPILimiter(service.NewAPILimiter(100, 100))
		noClientSvc.SetEventBroker(broker)

		tmdb1 := int64(501)
		tmdb2 := int64(502)
		id1 := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeMovie, Year: 2020, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed, TMDBID: &tmdb1,
		}, []model.TitleName{{Name: "No Client 1", Language: "en", IsPrimary: true}})
		id2 := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeMovie, Year: 2021, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, TMDBID: &tmdb2,
		}, []model.TitleName{{Name: "Completed Credits 2", Language: "en", IsPrimary: true}})

		require.NoError(t, noClientSvc.RefreshByID(ctx, id1))
		noClientSvc.RefreshTitles(ctx)
		assert.Empty(t, drainBrokerEvents(ch))

		// With TMDB mock returning movie details + credits.
		mux := http.NewServeMux()
		for _, tid := range []int64{tmdb1, tmdb2} {
			movieID := tid
			mux.HandleFunc(fmt.Sprintf("/movie/%d", movieID), func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"id":      movieID,
					"title":   fmt.Sprintf("Movie %d", movieID),
					"credits": map[string]any{"cast": []any{}, "crew": []any{}},
				})
			})
		}
		srv := httptest.NewServer(mux)
		defer srv.Close()

		tmdb := matching.NewTMDBClient("test-key")
		tmdb.SetBaseURL(srv.URL)
		bgSvc := service.NewBackgroundService(db, repository.NewTitleRepository(db), repository.NewSettingRepository(db), tmdb, nil, nil)
		bgSvc.SetAPILimiter(service.NewAPILimiter(100, 100))
		bgSvc.SetEventBroker(broker)

		// RefreshByID -> single title.mutated
		require.NoError(t, bgSvc.RefreshByID(ctx, id1))
		evts := drainBrokerEvents(ch)
		require.Len(t, evts, 1)
		assert.Equal(t, "title.mutated", evts[0].Type)
		data := parseEventPayload(t, evts[0])
		assert.Equal(t, float64(id1), data["title_id"])
		assert.Equal(t, "background", data["source"])

		// RefreshAllTitles (2 titles) -> single bulk title.mutated (count: 2)
		_ = bgSvc.RefreshAllTitles(ctx)
		evts = drainBrokerEvents(ch)
		require.Len(t, evts, 1)
		assert.Equal(t, "title.mutated", evts[0].Type)
		data = parseEventPayload(t, evts[0])
		assert.Equal(t, true, data["bulk"])
		assert.Equal(t, float64(2), data["count"])
		assert.Equal(t, "background", data["source"])

		// Credits catch-up: clear credits_refreshed_at on both completed/watching? Set id1 to completed too.
		_, err = db.Exec(`UPDATE titles SET status = 'completed', credits_refreshed_at = NULL WHERE id IN (?, ?)`, id1, id2)
		require.NoError(t, err)
		updated := service.CatchUpExtendedCreditsBatchForTest(bgSvc, ctx, 10)
		assert.Equal(t, 2, updated)
		evts = drainBrokerEvents(ch)
		require.Len(t, evts, 1)
		assert.Equal(t, "title.mutated", evts[0].Type)
		data = parseEventPayload(t, evts[0])
		assert.Equal(t, true, data["bulk"])
		assert.Equal(t, float64(2), data["count"])
		assert.Equal(t, "background", data["source"])

		// Running catch-up again updates 0 -> emits nothing.
		assert.Equal(t, 0, service.CatchUpExtendedCreditsBatchForTest(bgSvc, ctx, 10))
		assert.Empty(t, drainBrokerEvents(ch))
	})
}
