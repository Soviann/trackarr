package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Soviann/trackarr/internal/cache"
	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/handler"
	"github.com/Soviann/trackarr/internal/handler/httputil"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/service/notifications"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupAdminHandler(t *testing.T) *handler.AdminHandler {
	t.Helper()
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
	return handler.NewAdminHandler(context.Background(), db, taskRepo, titleRepo, settingRepo, nil, backupSvc) // bgSvc=nil
}

func TestAdminHandler_Counts(t *testing.T) {
	h := setupAdminHandler(t)

	req := httptest.NewRequest(http.MethodGet, "/api/admin/counts", nil)
	rr := httptest.NewRecorder()
	require.NoError(t, h.Counts(rr, req))

	assert.Equal(t, http.StatusOK, rr.Code)
	var body map[string]int
	require.NoError(t, json.NewDecoder(rr.Body).Decode(&body))
	assert.Equal(t, 0, body["dead_tasks"])
	assert.Equal(t, 0, body["pending_validations"])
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
