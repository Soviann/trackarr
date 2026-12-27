package handler_test

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Soviann/trackarr/internal/cache"
	"github.com/Soviann/trackarr/internal/config"
	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/handler"
	"github.com/Soviann/trackarr/internal/handler/httputil"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/router"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/service/notifications"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupAdminHandlerWithDB(t *testing.T) (*handler.AdminHandler, *sql.DB) {
	t.Helper()
	db := testutil.NewTestDB(t)
	taskRepo := repository.NewTaskRepository(db)
	titleRepo := repository.NewTitleRepository(db)
	settingRepo := repository.NewSettingRepository(db)
	seasonRepo := repository.NewSeasonRepository(db)
	episodeRepo := repository.NewEpisodeRepository(db)
	eventRepo := repository.NewWatchEventRepository(db)
	backupSvc := service.NewBackupService(db, titleRepo, seasonRepo, episodeRepo, eventRepo, taskRepo)
	return handler.NewAdminHandler(context.Background(), db, taskRepo, titleRepo, settingRepo, nil, backupSvc), db // bgSvc=nil
}

func setupAdminHandler(t *testing.T) *handler.AdminHandler {
	t.Helper()
	h, _ := setupAdminHandlerWithDB(t)
	return h
}

func TestAdminHandler_Counts(t *testing.T) {
	type countsResp struct {
		DeadTasks           int  `json:"dead_tasks"`
		PendingValidations  int  `json:"pending_validations"`
		AniListTokenInvalid bool `json:"anilist_token_invalid"`
	}

	t.Run("boundary_empty_database", func(t *testing.T) {
		h := setupAdminHandler(t)

		req := httptest.NewRequest(http.MethodGet, "/api/admin/counts", nil)
		rr := httptest.NewRecorder()
		require.NoError(t, h.Counts(rr, req))

		assert.Equal(t, http.StatusOK, rr.Code)
		var body countsResp
		require.NoError(t, json.NewDecoder(rr.Body).Decode(&body))
		assert.Equal(t, 0, body.DeadTasks)
		assert.Equal(t, 0, body.PendingValidations)
		assert.False(t, body.AniListTokenInvalid)
	})

	t.Run("nominal_counts_pending_review_plus_unconfirmed_and_dead_tasks", func(t *testing.T) {
		h, db := setupAdminHandlerWithDB(t)

		testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2024,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusPendingReview,
		}, []model.TitleName{{Name: "Pending Review Movie", Language: "en", IsPrimary: true}})
		testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2023,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusUnconfirmed,
		}, []model.TitleName{{Name: "Unconfirmed Movie", Language: "en", IsPrimary: true}})
		testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2022,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusUnconfirmed,
		}, []model.TitleName{{Name: "Unconfirmed Series", Language: "en", IsPrimary: true}})
		testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2021,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Confirmed Movie", Language: "en", IsPrimary: true}})

		dead1 := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 1}`, nil)
		dead2 := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 2}`, nil)
		_ = testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 3}`, nil)
		for _, id := range []int64{dead1, dead2} {
			_, err := db.Exec(`UPDATE task_queue SET status = 'dead' WHERE id = ?`, id)
			require.NoError(t, err)
		}

		req := httptest.NewRequest(http.MethodGet, "/api/admin/counts", nil)
		rr := httptest.NewRecorder()
		require.NoError(t, h.Counts(rr, req))

		assert.Equal(t, http.StatusOK, rr.Code)
		var body countsResp
		require.NoError(t, json.NewDecoder(rr.Body).Decode(&body))
		assert.Equal(t, 2, body.DeadTasks)
		assert.Equal(t, 3, body.PendingValidations)
		assert.False(t, body.AniListTokenInvalid)

		reviewCount, err := repository.NewTitleRepository(db).ReviewCount(context.Background())
		require.NoError(t, err)
		assert.Equal(t, reviewCount, body.PendingValidations)
	})

	t.Run("nominal_anilist_token_invalid_flag", func(t *testing.T) {
		h, db := setupAdminHandlerWithDB(t)

		testutil.SetSetting(t, db, repository.SettingKeyAniListTokenInvalid, "true")
		reqTrue := httptest.NewRequest(http.MethodGet, "/api/admin/counts", nil)
		rrTrue := httptest.NewRecorder()
		require.NoError(t, h.Counts(rrTrue, reqTrue))
		var bodyTrue countsResp
		require.NoError(t, json.NewDecoder(rrTrue.Body).Decode(&bodyTrue))
		assert.True(t, bodyTrue.AniListTokenInvalid)

		testutil.SetSetting(t, db, repository.SettingKeyAniListTokenInvalid, "false")
		reqFalse := httptest.NewRequest(http.MethodGet, "/api/admin/counts", nil)
		rrFalse := httptest.NewRecorder()
		require.NoError(t, h.Counts(rrFalse, reqFalse))
		var bodyFalse countsResp
		require.NoError(t, json.NewDecoder(rrFalse.Body).Decode(&bodyFalse))
		assert.False(t, bodyFalse.AniListTokenInvalid)
	})

	t.Run("boundary_nil_settings_repository", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		h := handler.NewAdminHandler(context.Background(), db, repository.NewTaskRepository(db), repository.NewTitleRepository(db), nil, nil, nil)

		req := httptest.NewRequest(http.MethodGet, "/api/admin/counts", nil)
		rr := httptest.NewRecorder()
		require.NoError(t, h.Counts(rr, req))

		assert.Equal(t, http.StatusOK, rr.Code)
		var body countsResp
		require.NoError(t, json.NewDecoder(rr.Body).Decode(&body))
		assert.False(t, body.AniListTokenInvalid)
	})

	t.Run("error_settings_read_failure", func(t *testing.T) {
		h, db := setupAdminHandlerWithDB(t)
		_, err := db.Exec(`DROP TABLE settings`)
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodGet, "/api/admin/counts", nil)
		rr := httptest.NewRecorder()
		err = h.Counts(rr, req)

		require.Error(t, err)
		apiErr, ok := err.(*httputil.APIError)
		require.True(t, ok)
		assert.Equal(t, http.StatusInternalServerError, apiErr.Status)
	})

	t.Run("error_closed_database", func(t *testing.T) {
		h, db := setupAdminHandlerWithDB(t)
		require.NoError(t, db.Close())

		req := httptest.NewRequest(http.MethodGet, "/api/admin/counts", nil)
		rr := httptest.NewRecorder()
		err := h.Counts(rr, req)

		require.Error(t, err)
		apiErr, ok := err.(*httputil.APIError)
		require.True(t, ok)
		assert.Equal(t, http.StatusInternalServerError, apiErr.Status)
	})
}

func TestAdminHandler_ListTasks(t *testing.T) {
	h := setupAdminHandler(t)

	req := httptest.NewRequest(http.MethodGet, "/api/admin/tasks?limit=10&offset=0", nil)
	rr := httptest.NewRecorder()
	require.NoError(t, h.ListTasks(rr, req))

	assert.Equal(t, http.StatusOK, rr.Code)
	var body map[string]any
	require.NoError(t, json.NewDecoder(rr.Body).Decode(&body))
	assert.Equal(t, float64(0), body["total"])
}

func TestAdminHandler_ListTasks_Filter(t *testing.T) {
	h := setupAdminHandler(t)

	req := httptest.NewRequest(http.MethodGet, "/api/admin/tasks?filter=dead", nil)
	rr := httptest.NewRecorder()
	require.NoError(t, h.ListTasks(rr, req))

	assert.Equal(t, http.StatusOK, rr.Code)
}

func TestAdminHandler_RetryTask_InvalidID(t *testing.T) {
	h := setupAdminHandler(t)

	r := chi.NewRouter()
	r.Post("/tasks/{id}/retry", httputil.WrapHandler(h.RetryTask))

	req := httptest.NewRequest(http.MethodPost, "/tasks/abc/retry", nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusBadRequest, rr.Code)
}

func TestAdminHandler_RetryTask(t *testing.T) {
	h := setupAdminHandler(t)

	r := chi.NewRouter()
	r.Post("/tasks/{id}/retry", httputil.WrapHandler(h.RetryTask))

	req := httptest.NewRequest(http.MethodPost, "/tasks/99999/retry", nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusNoContent, rr.Code)
}

func TestAdminHandler_DeleteTask_InvalidID(t *testing.T) {
	h := setupAdminHandler(t)

	r := chi.NewRouter()
	r.Delete("/tasks/{id}", httputil.WrapHandler(h.DeleteTask))

	req := httptest.NewRequest(http.MethodDelete, "/tasks/abc", nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusBadRequest, rr.Code)
}

func TestAdminHandler_DeleteTask(t *testing.T) {
	h := setupAdminHandler(t)

	r := chi.NewRouter()
	r.Delete("/tasks/{id}", httputil.WrapHandler(h.DeleteTask))

	req := httptest.NewRequest(http.MethodDelete, "/tasks/99999", nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusNoContent, rr.Code)
}

func TestAdminHandler_DeleteTasksBatch_InvalidJSON(t *testing.T) {
	h := setupAdminHandler(t)

	req := httptest.NewRequest(http.MethodDelete, "/api/admin/tasks/batch", strings.NewReader("not json"))
	rr := httptest.NewRecorder()
	err := h.DeleteTasksBatch(rr, req)

	require.Error(t, err)
	apiErr, ok := err.(*httputil.APIError)
	require.True(t, ok)
	assert.Equal(t, http.StatusBadRequest, apiErr.Status)
}

func TestAdminHandler_DeleteTasksBatch(t *testing.T) {
	h := setupAdminHandler(t)

	req := httptest.NewRequest(http.MethodDelete, "/api/admin/tasks/batch", strings.NewReader(`{"ids":[]}`))
	rr := httptest.NewRecorder()
	require.NoError(t, h.DeleteTasksBatch(rr, req))

	assert.Equal(t, http.StatusNoContent, rr.Code)
}

func TestAdminHandler_RetryTasksBatch(t *testing.T) {
	t.Run("nominal_retries_dead_tasks_and_leaves_others_untouched", func(t *testing.T) {
		h, db := setupAdminHandlerWithDB(t)
		repo := repository.NewTaskRepository(db)

		idDead1 := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 1}`, nil)
		idDead2 := testutil.EnqueueTask(t, db, model.TaskTypeRefresh, `{"title_id": 2}`, nil)
		idDeadUnselected := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 3}`, nil)
		idPending := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 4}`, nil)
		idSleeping := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 5}`, nil)

		for _, id := range []int64{idDead1, idDead2, idDeadUnselected} {
			_, err := db.Exec(`UPDATE task_queue SET status = 'dead', attempts = 5, day = 7 WHERE id = ?`, id)
			require.NoError(t, err)
		}
		_, err := db.Exec(`UPDATE task_queue SET attempts = 2, day = 2 WHERE id = ?`, idPending)
		require.NoError(t, err)
		_, err = db.Exec(`UPDATE task_queue SET status = 'sleeping', attempts = 3, day = 4 WHERE id = ?`, idSleeping)
		require.NoError(t, err)

		payload := fmt.Sprintf(`{"ids":[%d,%d,%d,%d]}`, idDead1, idDead2, idPending, idSleeping)
		req := httptest.NewRequest(http.MethodPost, "/api/admin/tasks/batch-retry", strings.NewReader(payload))
		rr := httptest.NewRecorder()
		require.NoError(t, h.RetryTasksBatch(rr, req))

		assert.Equal(t, http.StatusNoContent, rr.Code)

		for _, id := range []int64{idDead1, idDead2} {
			task, getErr := repo.GetByID(id)
			require.NoError(t, getErr)
			assert.Equal(t, model.TaskStatusPending, task.Status)
			assert.Equal(t, 0, task.Attempts)
			assert.Equal(t, 1, task.Day)
		}

		unselected, err := repo.GetByID(idDeadUnselected)
		require.NoError(t, err)
		assert.Equal(t, model.TaskStatusDead, unselected.Status)

		pending, err := repo.GetByID(idPending)
		require.NoError(t, err)
		assert.Equal(t, model.TaskStatusPending, pending.Status)
		assert.Equal(t, 2, pending.Attempts)
		assert.Equal(t, 2, pending.Day)

		sleeping, err := repo.GetByID(idSleeping)
		require.NoError(t, err)
		assert.Equal(t, model.TaskStatusSleeping, sleeping.Status)
		assert.Equal(t, 3, sleeping.Attempts)
		assert.Equal(t, 4, sleeping.Day)
	})

	t.Run("boundary_empty_ids_and_exact_max_1000_ids", func(t *testing.T) {
		h, db := setupAdminHandlerWithDB(t)
		repo := repository.NewTaskRepository(db)

		reqEmpty := httptest.NewRequest(http.MethodPost, "/api/admin/tasks/batch-retry", strings.NewReader(`{"ids":[]}`))
		rrEmpty := httptest.NewRecorder()
		require.NoError(t, h.RetryTasksBatch(rrEmpty, reqEmpty))
		assert.Equal(t, http.StatusNoContent, rrEmpty.Code)

		idDead := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 1}`, nil)
		_, err := db.Exec(`UPDATE task_queue SET status = 'dead', attempts = 5, day = 7 WHERE id = ?`, idDead)
		require.NoError(t, err)

		ids := make([]int64, 1000)
		ids[0] = idDead
		for i := 1; i < len(ids); i++ {
			ids[i] = int64(900000 + i)
		}
		raw, err := json.Marshal(map[string][]int64{"ids": ids})
		require.NoError(t, err)

		reqMax := httptest.NewRequest(http.MethodPost, "/api/admin/tasks/batch-retry", strings.NewReader(string(raw)))
		rrMax := httptest.NewRecorder()
		require.NoError(t, h.RetryTasksBatch(rrMax, reqMax))
		assert.Equal(t, http.StatusNoContent, rrMax.Code)

		retried, err := repo.GetByID(idDead)
		require.NoError(t, err)
		assert.Equal(t, model.TaskStatusPending, retried.Status)
	})

	t.Run("error_invalid_json_empty_body_and_over_1000_ids", func(t *testing.T) {
		h := setupAdminHandler(t)

		tooMany := make([]int64, 1001)
		for i := range tooMany {
			tooMany[i] = int64(i + 1)
		}
		tooManyJSON, err := json.Marshal(map[string][]int64{"ids": tooMany})
		require.NoError(t, err)

		for _, body := range []string{"not json", "", string(tooManyJSON)} {
			req := httptest.NewRequest(http.MethodPost, "/api/admin/tasks/batch-retry", strings.NewReader(body))
			rr := httptest.NewRecorder()
			err := h.RetryTasksBatch(rr, req)

			require.Error(t, err)
			apiErr, ok := err.(*httputil.APIError)
			require.True(t, ok)
			assert.Equal(t, http.StatusBadRequest, apiErr.Status)
		}
	})

	t.Run("error_canceled_context_returns_internal_error", func(t *testing.T) {
		h, db := setupAdminHandlerWithDB(t)
		idDead := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 1}`, nil)
		_, err := db.Exec(`UPDATE task_queue SET status = 'dead' WHERE id = ?`, idDead)
		require.NoError(t, err)

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		req := httptest.NewRequest(http.MethodPost, "/api/admin/tasks/batch-retry", strings.NewReader(fmt.Sprintf(`{"ids":[%d]}`, idDead))).WithContext(ctx)
		rr := httptest.NewRecorder()

		err = h.RetryTasksBatch(rr, req)
		require.Error(t, err)
		apiErr, ok := err.(*httputil.APIError)
		require.True(t, ok)
		assert.Equal(t, http.StatusInternalServerError, apiErr.Status)
	})
}

func TestAdminHandler_GetNotificationPrefs(t *testing.T) {
	h := setupAdminHandler(t)

	req := httptest.NewRequest(http.MethodGet, "/api/admin/notification-prefs", nil)
	rr := httptest.NewRecorder()
	require.NoError(t, h.GetNotificationPrefs(rr, req))

	assert.Equal(t, http.StatusOK, rr.Code)
	var body map[string]bool
	require.NoError(t, json.NewDecoder(rr.Body).Decode(&body))
	// Default when key is absent = enabled (true)
	assert.True(t, body[service.NotifRatingPrompt])
	assert.True(t, body[service.NotifDeadTask])
	assert.True(t, body[service.NotifSeriesEnded])
	assert.True(t, body[service.NotifSeriesCancelled])
}

func TestAdminHandler_UpdateNotificationPrefs_InvalidJSON(t *testing.T) {
	h := setupAdminHandler(t)

	req := httptest.NewRequest(http.MethodPut, "/api/admin/notification-prefs", strings.NewReader("{bad}"))
	rr := httptest.NewRecorder()
	err := h.UpdateNotificationPrefs(rr, req)

	require.Error(t, err)
	apiErr, ok := err.(*httputil.APIError)
	require.True(t, ok)
	assert.Equal(t, http.StatusBadRequest, apiErr.Status)
}

func TestAdminHandler_UpdateNotificationPrefs(t *testing.T) {
	h := setupAdminHandler(t)

	body := `{"notif_dead_task":true}`
	req := httptest.NewRequest(http.MethodPut, "/api/admin/notification-prefs", strings.NewReader(body))
	rr := httptest.NewRecorder()
	require.NoError(t, h.UpdateNotificationPrefs(rr, req))

	assert.Equal(t, http.StatusNoContent, rr.Code)
}

func TestAdminHandler_RefreshAll_NilBgSvc(t *testing.T) {
	h := setupAdminHandler(t) // bgSvc=nil

	req := httptest.NewRequest(http.MethodPost, "/api/admin/refresh-all", nil)
	rr := httptest.NewRecorder()
	err := h.RefreshAll(rr, req)

	require.Error(t, err)
	apiErr, ok := err.(*httputil.APIError)
	require.True(t, ok)
	assert.Equal(t, http.StatusInternalServerError, apiErr.Status)
}

func TestAdminHandler_GetRefreshAllStatus_NilBgSvc(t *testing.T) {
	h := setupAdminHandler(t) // bgSvc=nil

	req := httptest.NewRequest(http.MethodGet, "/api/admin/refresh-all/status", nil)
	rr := httptest.NewRecorder()
	err := h.GetRefreshAllStatus(rr, req)

	require.Error(t, err)
	apiErr, ok := err.(*httputil.APIError)
	require.True(t, ok)
	assert.Equal(t, http.StatusInternalServerError, apiErr.Status)
}

func TestAdminHandler_CancelRefreshAll_NilBgSvc(t *testing.T) {
	h := setupAdminHandler(t) // bgSvc=nil

	req := httptest.NewRequest(http.MethodPost, "/api/admin/refresh-all/cancel", nil)
	rr := httptest.NewRecorder()
	err := h.CancelRefreshAll(rr, req)

	require.Error(t, err)
	apiErr, ok := err.(*httputil.APIError)
	require.True(t, ok)
	assert.Equal(t, http.StatusInternalServerError, apiErr.Status)
}

func TestAdminHandler_RefreshAll_WithBgSvc(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	t.Cleanup(func() { db.Close() })

	taskRepo := repository.NewTaskRepository(db)
	titleRepo := repository.NewTitleRepository(db)
	settingRepo := repository.NewSettingRepository(db)
	seasonRepo := repository.NewSeasonRepository(db)
	episodeRepo := repository.NewEpisodeRepository(db)
	eventRepo := repository.NewWatchEventRepository(db)
	backupSvc := service.NewBackupService(db, titleRepo, seasonRepo, episodeRepo, eventRepo, taskRepo)
	bgSvc := service.NewBackgroundService(db, titleRepo, settingRepo, nil, nil, nil)
	h := handler.NewAdminHandler(context.Background(), db, taskRepo, titleRepo, settingRepo, bgSvc, backupSvc)

	// 1. Initial status is idle
	reqStatus := httptest.NewRequest(http.MethodGet, "/api/admin/refresh-all/status", nil)
	rrStatus := httptest.NewRecorder()
	require.NoError(t, h.GetRefreshAllStatus(rrStatus, reqStatus))
	assert.Equal(t, http.StatusOK, rrStatus.Code)
	var prog service.RefreshJobProgress
	require.NoError(t, json.Unmarshal(rrStatus.Body.Bytes(), &prog))
	assert.Equal(t, service.RefreshStatusIdle, prog.Status)

	// 2. Start refresh
	reqStart := httptest.NewRequest(http.MethodPost, "/api/admin/refresh-all", nil)
	rrStart := httptest.NewRecorder()
	require.NoError(t, h.RefreshAll(rrStart, reqStart))
	assert.Equal(t, http.StatusAccepted, rrStart.Code)

	// 3. Cancel refresh
	reqCancel := httptest.NewRequest(http.MethodPost, "/api/admin/refresh-all/cancel", nil)
	rrCancel := httptest.NewRecorder()
	require.NoError(t, h.CancelRefreshAll(rrCancel, reqCancel))
	assert.Equal(t, http.StatusOK, rrCancel.Code)
}

func TestAdminHandler_ExportJSON(t *testing.T) {
	h := setupAdminHandler(t)

	req := httptest.NewRequest(http.MethodGet, "/api/admin/export/json", nil)
	rr := httptest.NewRecorder()
	require.NoError(t, h.ExportJSON(rr, req))

	assert.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, "application/json; charset=utf-8", rr.Header().Get("Content-Type"))
	assert.Contains(t, rr.Header().Get("Content-Disposition"), "attachment; filename=\"trackarr-backup-")
}

func TestAdminHandler_ExportCSV(t *testing.T) {
	h := setupAdminHandler(t)

	req := httptest.NewRequest(http.MethodGet, "/api/admin/export/csv", nil)
	rr := httptest.NewRecorder()
	require.NoError(t, h.ExportCSV(rr, req))

	assert.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, "text/csv; charset=utf-8", rr.Header().Get("Content-Type"))
	assert.Contains(t, rr.Header().Get("Content-Disposition"), "attachment; filename=\"trackarr-library-")
}

func TestAdminHandler_ExportTrakt(t *testing.T) {
	h := setupAdminHandler(t)

	req := httptest.NewRequest(http.MethodGet, "/api/admin/export/trakt", nil)
	rr := httptest.NewRecorder()
	require.NoError(t, h.ExportTrakt(rr, req))

	assert.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, "application/json; charset=utf-8", rr.Header().Get("Content-Type"))
	assert.Contains(t, rr.Header().Get("Content-Disposition"), "attachment; filename=\"trackarr-trakt-sync-")
}

func TestAdminHandler_TestNotificationChannel(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	t.Cleanup(func() { db.Close() })

	taskRepo := repository.NewTaskRepository(db)
	titleRepo := repository.NewTitleRepository(db)
	settingRepo := repository.NewSettingRepository(db)
	h := handler.NewAdminHandler(context.Background(), db, taskRepo, titleRepo, settingRepo, nil, nil)

	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	dispatcher := notifications.NewDispatcher(settingRepo, nil, notifications.WithHTTPClient(srv.Client()))
	h.SetNotificationDispatcher(dispatcher)

	// 1. Nominal test using form override
	req := httptest.NewRequest(http.MethodPost, "/api/admin/notifications/test", strings.NewReader(`{
		"channel": "ntfy",
		"notif_ntfy_url": "`+srv.URL+`",
		"notif_ntfy_topic": "trackarr-test"
	}`))
	rr := httptest.NewRecorder()
	httputil.WrapHandler(h.TestNotificationChannel)(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)

	var okResp map[string]any
	require.NoError(t, json.NewDecoder(rr.Body).Decode(&okResp))
	assert.Equal(t, true, okResp["ok"])
	assert.Equal(t, "/trackarr-test", gotPath)

	// 2. Unconfigured channel returns ok=false
	reqUnconf := httptest.NewRequest(http.MethodPost, "/api/admin/notifications/test", strings.NewReader(`{"channel":"gotify"}`))
	rrUnconf := httptest.NewRecorder()
	httputil.WrapHandler(h.TestNotificationChannel)(rrUnconf, reqUnconf)
	require.Equal(t, http.StatusOK, rrUnconf.Code)
	var unconfResp map[string]any
	require.NoError(t, json.NewDecoder(rrUnconf.Body).Decode(&unconfResp))
	assert.Equal(t, false, unconfResp["ok"])

	// 3. Unknown channel and metadata IP return 400
	for _, body := range []string{
		`{"channel":"carrier_pigeon"}`,
		`{"channel":"webhook","notif_webhook_url":"http://169.254.169.254/latest"}`,
	} {
		reqBad := httptest.NewRequest(http.MethodPost, "/api/admin/notifications/test", strings.NewReader(body))
		rrBad := httptest.NewRecorder()
		httputil.WrapHandler(h.TestNotificationChannel)(rrBad, reqBad)
		assert.Equal(t, http.StatusBadRequest, rrBad.Code)
	}
}

func TestAdminHandler_Diagnostics(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	t.Cleanup(func() { db.Close() })

	dataDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dataDir, "covers"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(dataDir, "backups"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dataDir, "covers", "c1.jpg"), []byte("12345"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dataDir, "backups", "backup.json"), []byte("{}"), 0o644))

	taskRepo := repository.NewTaskRepository(db)
	titleRepo := repository.NewTitleRepository(db)
	settingRepo := repository.NewSettingRepository(db)
	h := handler.NewAdminHandler(context.Background(), db, taskRepo, titleRepo, settingRepo, nil, nil)

	c := cache.New(16, time.Minute)
	c.Set("k", "v")
	_, _ = c.Get("k")

	sched := service.NewScheduler(db, nil, nil, nil, nil)
	sched.RunMaintenance(context.Background())

	ce := &handler.ClientErrorHandler{}
	reqErr := httptest.NewRequest(http.MethodPost, "/api/client-errors", strings.NewReader(`{"message":"boom"}`))
	reqErr.Header.Set("Content-Type", "application/json")
	require.NoError(t, ce.Handle(httptest.NewRecorder(), reqErr))

	h.SetDiagnosticsDeps(dataDir, c, sched, ce)

	req := httptest.NewRequest(http.MethodGet, "/api/admin/diagnostics", nil)
	rr := httptest.NewRecorder()
	require.NoError(t, h.Diagnostics(rr, req))
	assert.Equal(t, http.StatusOK, rr.Code)

	var payload struct {
		Database struct {
			PageCount int64 `json:"page_count"`
		} `json:"database"`
		Covers struct {
			Count      int   `json:"count"`
			TotalBytes int64 `json:"total_bytes"`
		} `json:"covers"`
		Backups struct {
			Count int `json:"count"`
		} `json:"backups"`
		Cache struct {
			Hits uint64 `json:"hits"`
		} `json:"cache"`
		Scheduler []struct {
			Job    string `json:"job"`
			Status string `json:"status"`
		} `json:"scheduler"`
		ClientErrors []struct {
			Message string `json:"message"`
		} `json:"client_errors"`
	}
	require.NoError(t, json.NewDecoder(rr.Body).Decode(&payload))
	assert.Greater(t, payload.Database.PageCount, int64(0))
	assert.Equal(t, 1, payload.Covers.Count)
	assert.Equal(t, int64(5), payload.Covers.TotalBytes)
	assert.Equal(t, 1, payload.Backups.Count)
	assert.Equal(t, uint64(1), payload.Cache.Hits)
	require.Len(t, payload.Scheduler, 1)
	assert.Equal(t, "maintenance", payload.Scheduler[0].Job)
	require.Len(t, payload.ClientErrors, 1)
	assert.Equal(t, "boom", payload.ClientErrors[0].Message)
}

type blockingCoverSyncer struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockingCoverSyncer) FetchMissingCovers(_ context.Context) int {
	b.once.Do(func() { close(b.started) })
	<-b.release
	return 1
}

func (b *blockingCoverSyncer) CleanupUnusedCovers(_ context.Context, _ time.Weekday) {}

func TestAdminHandler_RunSchedulerJob(t *testing.T) {
	t.Run("nil scheduler returns 503", func(t *testing.T) {
		h := setupAdminHandler(t)
		r := chi.NewRouter()
		r.Post("/api/admin/scheduler/{job}/run", httputil.WrapHandler(h.RunSchedulerJob))

		req := httptest.NewRequest(http.MethodPost, "/api/admin/scheduler/maintenance/run", nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)

		assert.Equal(t, http.StatusServiceUnavailable, rr.Code)
	})

	t.Run("rejects unknown and non-allowlisted covers_cleanup with 400", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		sched := service.NewScheduler(db, nil, nil, nil, nil)
		h := handler.NewAdminHandler(context.Background(), db, repository.NewTaskRepository(db), repository.NewTitleRepository(db), repository.NewSettingRepository(db), nil, nil)
		h.SetDiagnosticsDeps("", nil, sched, nil)

		r := chi.NewRouter()
		r.Post("/api/admin/scheduler/{job}/run", httputil.WrapHandler(h.RunSchedulerJob))

		for _, job := range []string{"unknown_job", "covers_cleanup"} {
			req := httptest.NewRequest(http.MethodPost, "/api/admin/scheduler/"+job+"/run", nil)
			rr := httptest.NewRecorder()
			r.ServeHTTP(rr, req)

			assert.Equal(t, http.StatusBadRequest, rr.Code)
			var errResp map[string]string
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &errResp))
			assert.Equal(t, "Unknown or non-runnable scheduler job", errResp["error"])
		}
	})

	t.Run("nominal 202 response, nil serverCtx fallback, and single shutdownWG count", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		var wg sync.WaitGroup
		sched := service.NewScheduler(db, nil, nil, nil, nil)
		sched.SetShutdownWG(&wg)

		h := handler.NewAdminHandler(nil, db, repository.NewTaskRepository(db), repository.NewTitleRepository(db), repository.NewSettingRepository(db), nil, nil) //nolint:staticcheck // intentionally exercises nil serverCtx fallback
		h.SetShutdownWG(&wg)
		h.SetDiagnosticsDeps("", nil, sched, nil)

		r := chi.NewRouter()
		r.Post("/api/admin/scheduler/{job}/run", httputil.WrapHandler(h.RunSchedulerJob))

		req := httptest.NewRequest(http.MethodPost, "/api/admin/scheduler/maintenance/run", nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)

		assert.Equal(t, http.StatusAccepted, rr.Code)
		var resp map[string]string
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &resp))
		assert.Equal(t, map[string]string{"job": "maintenance", "status": "started"}, resp)

		wg.Wait()
		statuses := sched.JobStatuses()
		require.Len(t, statuses, 1)
		assert.Equal(t, service.SchedulerJobMaintenance, statuses[0].Job)
	})

	t.Run("concurrent execution returns 409 conflict", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		var wg sync.WaitGroup
		covers := &blockingCoverSyncer{
			started: make(chan struct{}),
			release: make(chan struct{}),
		}
		sched := service.NewScheduler(db, nil, covers, nil, nil)
		sched.SetShutdownWG(&wg)

		h := handler.NewAdminHandler(context.Background(), db, repository.NewTaskRepository(db), repository.NewTitleRepository(db), repository.NewSettingRepository(db), nil, nil)
		h.SetShutdownWG(&wg)
		h.SetDiagnosticsDeps("", nil, sched, nil)

		r := chi.NewRouter()
		r.Post("/api/admin/scheduler/{job}/run", httputil.WrapHandler(h.RunSchedulerJob))

		req1 := httptest.NewRequest(http.MethodPost, "/api/admin/scheduler/covers_fetch/run", nil)
		rr1 := httptest.NewRecorder()
		r.ServeHTTP(rr1, req1)
		require.Equal(t, http.StatusAccepted, rr1.Code)

		<-covers.started

		req2 := httptest.NewRequest(http.MethodPost, "/api/admin/scheduler/covers_fetch/run", nil)
		rr2 := httptest.NewRecorder()
		r.ServeHTTP(rr2, req2)
		assert.Equal(t, http.StatusConflict, rr2.Code)
		var errResp map[string]string
		require.NoError(t, json.Unmarshal(rr2.Body.Bytes(), &errResp))
		assert.Equal(t, "Scheduler job is already running", errResp["error"])

		close(covers.release)
		wg.Wait()
	})

	t.Run("router auth matrix rejects API keys even with all scopes", func(t *testing.T) {
		const testJWTSecret = "router-test-jwt-secret"
		_, loopbackNet, err := net.ParseCIDR("127.0.0.1/32")
		require.NoError(t, err)

		cases := []struct {
			name           string
			authMode       string
			expectedStatus int
			expectStarted  bool
		}{
			{
				name:           "unauthenticated returns 401",
				authMode:       "none",
				expectedStatus: http.StatusUnauthorized,
			},
			{
				name:           "API key with all scopes via Bearer returns 401",
				authMode:       "bearer_all_scopes",
				expectedStatus: http.StatusUnauthorized,
			},
			{
				name:           "API key with all scopes via X-Api-Key returns 401",
				authMode:       "x_api_key_all_scopes",
				expectedStatus: http.StatusUnauthorized,
			},
			{
				name:           "interactive JWT cookie returns 202",
				authMode:       "cookie",
				expectedStatus: http.StatusAccepted,
				expectStarted:  true,
			},
			{
				name:           "trusted proxy session returns 202",
				authMode:       "trusted_proxy",
				expectedStatus: http.StatusAccepted,
				expectStarted:  true,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				db := testutil.NewTestDB(t)
				t.Cleanup(func() { database.SetInvalidator(nil) })

				ctx, cancel := context.WithCancel(context.Background())
				t.Cleanup(cancel)

				var wg sync.WaitGroup
				sched := service.NewScheduler(db, nil, nil, nil, nil)
				sched.SetShutdownWG(&wg)

				cfg := &config.Config{
					JWTSecret:                 testJWTSecret,
					TrustedProxyHeader:        "X-Forwarded-Email",
					TrustedProxyCIDRs:         []net.IPNet{*loopbackNet},
					TrustedProxyAllowedEmails: []string{"admin@example.com"},
				}
				mux := router.NewWithDeps(ctx, cfg, db, db, embed.FS{}, nil, nil, &wg, nil, nil, sched, nil)

				req := httptest.NewRequest(http.MethodPost, "/api/admin/scheduler/maintenance/run", nil)
				switch tc.authMode {
				case "bearer_all_scopes", "x_api_key_all_scopes":
					apiKeySvc := service.NewAPIKeyService(db, repository.NewAPIKeyRepository(db))
					_, rawToken, keyErr := apiKeySvc.CreateKey(ctx, "All Scopes Key", model.AllScopes)
					require.NoError(t, keyErr)
					if tc.authMode == "bearer_all_scopes" {
						req.Header.Set("Authorization", "Bearer "+rawToken)
					} else {
						req.Header.Set("X-Api-Key", rawToken)
					}
				case "cookie":
					token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"email": "admin@example.com"})
					signed, signErr := token.SignedString([]byte(testJWTSecret))
					require.NoError(t, signErr)
					req.AddCookie(&http.Cookie{Name: "token", Value: signed})
				case "trusted_proxy":
					req.RemoteAddr = "127.0.0.1:4321"
					req.Header.Set("X-Forwarded-Email", "admin@example.com")
				}

				rr := httptest.NewRecorder()
				mux.ServeHTTP(rr, req)

				assert.Equal(t, tc.expectedStatus, rr.Code)
				wg.Wait()

				if tc.expectStarted {
					var resp map[string]string
					require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &resp))
					assert.Equal(t, map[string]string{"job": "maintenance", "status": "started"}, resp)
					assert.Len(t, sched.JobStatuses(), 1)
				} else {
					assert.Empty(t, sched.JobStatuses())
				}
			})
		}
	})
}
