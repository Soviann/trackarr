package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Soviann/trackarr/internal/cache"
	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/handler/httputil"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/service/notifications"
	"github.com/go-chi/chi/v5"
)

const deleteTasksBatchMaxIDs = 1000

type AdminHandler struct {
	serverCtx       context.Context // lifecycle ctx — cancelled on SIGTERM so fire-and-forget goroutines stop at shutdown
	writeDB         *sql.DB
	tasks           *repository.TaskRepository
	titles          *repository.TitleRepository
	settings        *repository.SettingRepository
	bgSvc           *service.BackgroundService
	backupSvc       *service.BackupService
	notifDispatcher *notifications.Dispatcher
	shutdownWG      *sync.WaitGroup // optional — joined on shutdown so RefreshAll goroutine can finish
	dataDir         string
	backupRunMu     sync.Mutex
	readCache       *cache.Cache
	scheduler       *service.Scheduler
	clientErrors    *ClientErrorHandler
}

func NewAdminHandler(serverCtx context.Context, writeDB *sql.DB, tasks *repository.TaskRepository, titles *repository.TitleRepository, settings *repository.SettingRepository, bgSvc *service.BackgroundService, backupSvc *service.BackupService) *AdminHandler {
	return &AdminHandler{serverCtx: serverCtx, writeDB: writeDB, tasks: tasks, titles: titles, settings: settings, bgSvc: bgSvc, backupSvc: backupSvc}
}

// SetNotificationDispatcher wires the multi-channel notification dispatcher for test dispatches.
func (h *AdminHandler) SetNotificationDispatcher(d *notifications.Dispatcher) {
	h.notifDispatcher = d
}

// SetShutdownWG registers a WaitGroup that RefreshAll goroutines increment on
// dispatch and decrement on completion. cmd/serve.go waits on the same WG
// before closing the database, so the bulk refresh can finish in-flight writes
// instead of being killed mid-transaction.
func (h *AdminHandler) SetShutdownWG(wg *sync.WaitGroup) {
	h.shutdownWG = wg
}

type adminCountsResponse struct {
	DeadTasks           int  `json:"dead_tasks"`
	PendingValidations  int  `json:"pending_validations"`
	AniListTokenInvalid bool `json:"anilist_token_invalid"`
}

// Counts returns aggregate counts and status flags for the admin hub badges.
func (h *AdminHandler) Counts(w http.ResponseWriter, r *http.Request) error {
	deadCount, err := h.tasks.CountDead()
	if err != nil {
		return httputil.InternalError("count dead tasks", err)
	}

	statusCounts, err := h.titles.GetStatusCounts()
	if err != nil {
		return httputil.InternalError("count pending validations", err)
	}

	anilistTokenInvalid := false
	if h.settings != nil {
		val, err := h.settings.Get(repository.SettingKeyAniListTokenInvalid)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return httputil.InternalError("get anilist token status", err)
		}
		anilistTokenInvalid = val == "true"
	}

	httputil.WriteJSON(w, http.StatusOK, adminCountsResponse{
		DeadTasks:           deadCount,
		PendingValidations:  statusCounts.PendingReview + statusCounts.Unconfirmed,
		AniListTokenInvalid: anilistTokenInvalid,
	})
	return nil
}

// ListTasks returns all non-completed tasks (pending + dead).
func (h *AdminHandler) ListTasks(w http.ResponseWriter, r *http.Request) error {
	filter := r.URL.Query().Get("filter")
	const maxLimit = 500
	limit := min(httputil.ParseQueryInt(r, "limit", 50), maxLimit)
	if limit <= 0 {
		limit = 50
	}
	offset := max(httputil.ParseQueryInt(r, "offset", 0), 0)

	tasks, total, err := h.tasks.ListPaginated(filter, limit, offset)
	if err != nil {
		return httputil.InternalError("list tasks paginated", err)
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"tasks": tasks,
		"total": total,
	})
	return nil
}

// RetryTask resets a dead task to pending.
func (h *AdminHandler) RetryTask(w http.ResponseWriter, r *http.Request) error {
	id, err := httputil.ParseIDParam(r, "id")
	if err != nil {
		return httputil.BadRequest("Invalid task ID")
	}

	if err := database.WithTxContext(r.Context(), h.writeDB, func(tx *sql.Tx) error {
		return repository.NewTaskWriter(tx).RetryDead(r.Context(), id)
	}); err != nil {
		return httputil.InternalError("retry task", err)
	}

	w.WriteHeader(http.StatusNoContent)
	return nil
}

// DeleteTask removes a task.
func (h *AdminHandler) DeleteTask(w http.ResponseWriter, r *http.Request) error {
	id, err := httputil.ParseIDParam(r, "id")
	if err != nil {
		return httputil.BadRequest("Invalid task ID")
	}

	if err := database.WithTxContext(r.Context(), h.writeDB, func(tx *sql.Tx) error {
		return repository.NewTaskWriter(tx).Delete(r.Context(), id)
	}); err != nil {
		return httputil.InternalError("delete task", err)
	}

	w.WriteHeader(http.StatusNoContent)
	return nil
}

func parseTaskBatchIDs(r *http.Request) ([]int64, error) {
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if err := httputil.ReadJSON(r, &req, 1<<20); err != nil {
		return nil, httputil.BadRequest("Invalid JSON")
	}
	if len(req.IDs) > deleteTasksBatchMaxIDs {
		return nil, httputil.BadRequest(fmt.Sprintf("too many IDs (max %d)", deleteTasksBatchMaxIDs))
	}
	return req.IDs, nil
}

// DeleteTasksBatch removes multiple tasks.
func (h *AdminHandler) DeleteTasksBatch(w http.ResponseWriter, r *http.Request) error {
	ids, err := parseTaskBatchIDs(r)
	if err != nil {
		return err
	}

	if err := database.WithTxContext(r.Context(), h.writeDB, func(tx *sql.Tx) error {
		return repository.NewTaskWriter(tx).DeleteBatch(r.Context(), ids)
	}); err != nil {
		return httputil.InternalError("delete batch tasks", err)
	}

	w.WriteHeader(http.StatusNoContent)
	return nil
}

// RetryTasksBatch resets multiple dead tasks to pending.
func (h *AdminHandler) RetryTasksBatch(w http.ResponseWriter, r *http.Request) error {
	ids, err := parseTaskBatchIDs(r)
	if err != nil {
		return err
	}

	if err := database.WithTxContext(r.Context(), h.writeDB, func(tx *sql.Tx) error {
		return repository.NewTaskWriter(tx).RetryDeadBatch(r.Context(), ids)
	}); err != nil {
		return httputil.InternalError("retry batch tasks", err)
	}

	w.WriteHeader(http.StatusNoContent)
	return nil
}

// GetNotificationPrefs returns all notification preferences.
func (h *AdminHandler) GetNotificationPrefs(w http.ResponseWriter, r *http.Request) error {
	prefs := map[string]bool{
		service.NotifRatingPrompt:    service.IsNotificationEnabled(h.settings, service.NotifRatingPrompt),
		service.NotifDeadTask:        service.IsNotificationEnabled(h.settings, service.NotifDeadTask),
		service.NotifSeriesEnded:     service.IsNotificationEnabled(h.settings, service.NotifSeriesEnded),
		service.NotifSeriesCancelled: service.IsNotificationEnabled(h.settings, service.NotifSeriesCancelled),
		service.NotifMediaDownloaded: service.IsNotificationEnabled(h.settings, service.NotifMediaDownloaded),
	}
	httputil.WriteJSON(w, http.StatusOK, prefs)
	return nil
}

// UpdateNotificationPrefs updates notification preferences.
func (h *AdminHandler) UpdateNotificationPrefs(w http.ResponseWriter, r *http.Request) error {
	var prefs map[string]bool
	if err := httputil.ReadJSON(r, &prefs, 1<<20); err != nil {
		return httputil.BadRequest("Invalid JSON")
	}

	if err := database.WithTxContext(r.Context(), h.writeDB, func(tx *sql.Tx) error {
		writer := repository.NewSettingWriter(tx)
		for key, enabled := range prefs {
			// Only allow known keys
			switch key {
			case service.NotifRatingPrompt, service.NotifDeadTask, service.NotifSeriesEnded, service.NotifSeriesCancelled, service.NotifMediaDownloaded:
				val := "true"
				if !enabled {
					val = "false"
				}
				if err := writer.Set(r.Context(), key, val); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		return httputil.InternalError("save notification prefs", err)
	}

	w.WriteHeader(http.StatusNoContent)
	return nil
}

// TestNotificationChannel dispatches a single test alert to a specific channel.
func (h *AdminHandler) TestNotificationChannel(w http.ResponseWriter, r *http.Request) error {
	if h.notifDispatcher == nil {
		return httputil.InternalError("notification dispatcher not configured", nil)
	}

	var req struct {
		Channel string `json:"channel"`
		notifications.ChannelOverride
	}
	if err := httputil.ReadJSON(r, &req, 16*1024); err != nil {
		return httputil.BadRequest("Invalid JSON")
	}

	channel := strings.ToLower(strings.TrimSpace(req.Channel))
	if channel == "" {
		return httputil.BadRequest("channel is required")
	}

	channelLabels := map[string]string{
		notifications.ChannelWebPush:  "Web Push",
		notifications.ChannelNtfy:     "ntfy",
		notifications.ChannelWebhook:  "Webhook",
		notifications.ChannelDiscord:  "Discord",
		notifications.ChannelGotify:   "Gotify",
		notifications.ChannelTelegram: "Telegram",
	}
	label, ok := channelLabels[channel]
	if !ok {
		return httputil.BadRequest(fmt.Sprintf("Unknown notification channel: %q", req.Channel))
	}

	title, body := service.FormatTestNotification(h.settings, label)
	err := h.notifDispatcher.TestChannel(r.Context(), channel, &req.ChannelOverride, title, body, "/admin/notifications")
	if err != nil {
		if errors.Is(err, notifications.ErrInvalidChannel) || errors.Is(err, notifications.ErrInvalidURL) {
			return httputil.BadRequest(err.Error())
		}
		httputil.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":    false,
			"error": err.Error(),
		})
		return nil
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": body,
	})
	return nil
}

// RefreshAll triggers or resumes a background refresh on all titles.
// If query param ?restart=true is provided, it restarts from the beginning.
func (h *AdminHandler) RefreshAll(w http.ResponseWriter, r *http.Request) error {
	if h.bgSvc == nil {
		return httputil.InternalError("refresh all", fmt.Errorf("background service not available"))
	}

	restart := r.URL.Query().Get("restart") == "true"
	progress, err := h.bgSvc.StartRefreshAllJob(h.serverCtx, restart)
	if err != nil {
		if err.Error() == "refresh already in progress" {
			httputil.WriteJSON(w, http.StatusConflict, progress)
			return nil
		}
		return httputil.InternalError("start refresh all", err)
	}

	httputil.WriteJSON(w, http.StatusAccepted, progress)
	return nil
}

// GetRefreshAllStatus returns the current progress of the library-wide metadata refresh.
func (h *AdminHandler) GetRefreshAllStatus(w http.ResponseWriter, r *http.Request) error {
	if h.bgSvc == nil {
		return httputil.InternalError("refresh all status", fmt.Errorf("background service not available"))
	}

	progress := h.bgSvc.GetRefreshAllProgress()
	httputil.WriteJSON(w, http.StatusOK, progress)
	return nil
}

// CancelRefreshAll cancels or pauses the ongoing library-wide metadata refresh.
func (h *AdminHandler) CancelRefreshAll(w http.ResponseWriter, r *http.Request) error {
	if h.bgSvc == nil {
		return httputil.InternalError("cancel refresh all", fmt.Errorf("background service not available"))
	}

	progress, err := h.bgSvc.CancelRefreshAllJob()
	if err != nil {
		return httputil.InternalError("cancel refresh all", err)
	}

	httputil.WriteJSON(w, http.StatusOK, progress)
	return nil
}

// GetArrSettings returns Radarr/Sonarr/Prowlarr default settings.
func (h *AdminHandler) GetArrSettings(w http.ResponseWriter, r *http.Request) error {
	keys := []string{
		"radarr_url", "radarr_external_url", "radarr_api_key", "sonarr_url", "sonarr_external_url", "sonarr_api_key",
		"prowlarr_url", "prowlarr_api_key",
		"radarr_std_monitored", "radarr_std_search", "radarr_std_root_folder", "radarr_std_quality_profile",
		"radarr_anime_monitored", "radarr_anime_search", "radarr_anime_root_folder", "radarr_anime_quality_profile",
		"sonarr_std_monitored", "sonarr_std_search", "sonarr_std_root_folder", "sonarr_std_quality_profile",
		"sonarr_anime_monitored", "sonarr_anime_search", "sonarr_anime_root_folder", "sonarr_anime_quality_profile",
	}

	prefs := make(map[string]string)
	for _, k := range keys {
		if val, err := h.settings.Get(k); err == nil {
			prefs[k] = val
		} else {
			prefs[k] = ""
		}
	}
	httputil.WriteJSON(w, http.StatusOK, prefs)
	return nil
}

// UpdateArrSettings updates Radarr/Sonarr/Prowlarr default settings.
func (h *AdminHandler) UpdateArrSettings(w http.ResponseWriter, r *http.Request) error {
	var prefs map[string]string
	if err := httputil.ReadJSON(r, &prefs, 1<<20); err != nil {
		return httputil.BadRequest("Invalid JSON")
	}

	allowedKeys := map[string]bool{
		"radarr_url": true, "radarr_external_url": true, "radarr_api_key": true, "sonarr_url": true, "sonarr_external_url": true, "sonarr_api_key": true,
		"prowlarr_url": true, "prowlarr_api_key": true,
		"radarr_std_monitored": true, "radarr_std_search": true, "radarr_std_root_folder": true, "radarr_std_quality_profile": true,
		"radarr_anime_monitored": true, "radarr_anime_search": true, "radarr_anime_root_folder": true, "radarr_anime_quality_profile": true,
		"sonarr_std_monitored": true, "sonarr_std_search": true, "sonarr_std_root_folder": true, "sonarr_std_quality_profile": true,
		"sonarr_anime_monitored": true, "sonarr_anime_search": true, "sonarr_anime_root_folder": true, "sonarr_anime_quality_profile": true,
	}

	if err := database.WithTxContext(r.Context(), h.writeDB, func(tx *sql.Tx) error {
		writer := repository.NewSettingWriter(tx)
		for key, val := range prefs {
			if allowedKeys[key] {
				if err := writer.Set(r.Context(), key, val); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		return httputil.InternalError("save arr settings", err)
	}

	w.WriteHeader(http.StatusNoContent)
	return nil
}

// ExportJSON streams a full Trackarr JSON library backup as attachment download.
func (h *AdminHandler) ExportJSON(w http.ResponseWriter, r *http.Request) error {
	if h.backupSvc == nil {
		return httputil.InternalError("export json", fmt.Errorf("backup service not configured"))
	}
	data, err := h.backupSvc.ExportJSON(r.Context())
	if err != nil {
		return httputil.InternalError("export json", err)
	}

	filename := fmt.Sprintf("trackarr-backup-%s.json", time.Now().UTC().Format("2006-01-02"))
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
	return nil
}

// ExportCSV streams a CSV spreadsheet library export as attachment download.
func (h *AdminHandler) ExportCSV(w http.ResponseWriter, r *http.Request) error {
	if h.backupSvc == nil {
		return httputil.InternalError("export csv", fmt.Errorf("backup service not configured"))
	}
	data, err := h.backupSvc.ExportCSV(r.Context())
	if err != nil {
		return httputil.InternalError("export csv", err)
	}

	filename := fmt.Sprintf("trackarr-library-%s.csv", time.Now().UTC().Format("2006-01-02"))
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
	return nil
}

// ExportTrakt streams a Trakt.tv-compatible sync JSON as attachment download.
func (h *AdminHandler) ExportTrakt(w http.ResponseWriter, r *http.Request) error {
	if h.backupSvc == nil {
		return httputil.InternalError("export trakt", fmt.Errorf("backup service not configured"))
	}
	data, err := h.backupSvc.ExportTrakt(r.Context())
	if err != nil {
		return httputil.InternalError("export trakt", err)
	}

	filename := fmt.Sprintf("trackarr-trakt-sync-%s.json", time.Now().UTC().Format("2006-01-02"))
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
	return nil
}

// ExportSQLite streams a compacted, consistent SQLite snapshot (VACUUM INTO) as attachment download.
func (h *AdminHandler) ExportSQLite(w http.ResponseWriter, r *http.Request) error {
	if h.backupSvc == nil {
		return httputil.InternalError("export sqlite", fmt.Errorf("backup service not configured"))
	}
	tmpPath := filepath.Join(os.TempDir(), fmt.Sprintf("trackarr-export-%d.db", time.Now().UnixNano()))
	defer func() { _ = os.Remove(tmpPath) }()

	if err := h.backupSvc.ExportSQLiteToFile(r.Context(), tmpPath); err != nil {
		return httputil.InternalError("export sqlite", err)
	}

	f, err := os.Open(tmpPath)
	if err != nil {
		return httputil.InternalError("open sqlite export", err)
	}
	defer f.Close()

	filename := fmt.Sprintf("trackarr-backup-%s.db", time.Now().UTC().Format("2006-01-02"))
	w.Header().Set("Content-Type", "application/x-sqlite3")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, f)
	return nil
}

// ImportBackup parses and imports a library backup file (.zip, .json, or .csv) with dry-run support.
func (h *AdminHandler) ImportBackup(w http.ResponseWriter, r *http.Request) error {
	if h.backupSvc == nil {
		return httputil.InternalError("import backup", fmt.Errorf("backup service not configured"))
	}

	// 50MB max upload size
	if err := r.ParseMultipartForm(50 << 20); err != nil {
		return httputil.BadRequest("Failed to parse file upload: " + err.Error())
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		return httputil.BadRequest("Missing file in form data: " + err.Error())
	}
	defer file.Close()

	dryRun := r.URL.Query().Get("dry_run") == "true" || r.FormValue("dry_run") == "true"

	res, err := h.backupSvc.Import(file, header.Filename, dryRun)
	if err != nil {
		return httputil.BadRequest("Import failed: " + err.Error())
	}

	httputil.WriteJSON(w, http.StatusOK, res)
	return nil
}

func (h *AdminHandler) automatedBackupDir() (string, error) {
	if h.dataDir == "" {
		return "", fmt.Errorf("data directory not configured")
	}
	return filepath.Join(h.dataDir, "backups"), nil
}

func (h *AdminHandler) requireAutomatedBackupDir(op string) (string, error) {
	if h.backupSvc == nil {
		return "", httputil.InternalError(op, fmt.Errorf("backup service not configured"))
	}
	dir, err := h.automatedBackupDir()
	if err != nil {
		return "", httputil.InternalError(op, err)
	}
	return dir, nil
}

// ListAutomatedBackups returns the automated backup archives stored on disk.
func (h *AdminHandler) ListAutomatedBackups(w http.ResponseWriter, r *http.Request) error {
	dir, err := h.requireAutomatedBackupDir("list automated backups")
	if err != nil {
		return err
	}
	items, err := h.backupSvc.ListAutomatedBackups(dir)
	if err != nil {
		return httputil.InternalError("list automated backups", err)
	}
	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"backups": items,
	})
	return nil
}

// RunAutomatedBackup triggers an immediate automated backup snapshot (.db.gz + .json.gz).
func (h *AdminHandler) RunAutomatedBackup(w http.ResponseWriter, r *http.Request) error {
	dir, err := h.requireAutomatedBackupDir("run automated backup")
	if err != nil {
		return err
	}
	if !h.backupRunMu.TryLock() {
		return httputil.NewAPIError(http.StatusConflict, "A backup is already running")
	}
	defer h.backupRunMu.Unlock()

	if err := h.backupSvc.WriteAutomatedBackups(r.Context(), dir, 7); err != nil {
		return httputil.InternalError("run automated backup", err)
	}
	items, err := h.backupSvc.ListAutomatedBackups(dir)
	if err != nil {
		return httputil.InternalError("list automated backups after run", err)
	}
	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"backups": items,
	})
	return nil
}

// DownloadAutomatedBackup streams a validated automated backup archive to the client.
func (h *AdminHandler) DownloadAutomatedBackup(w http.ResponseWriter, r *http.Request) error {
	dir, err := h.automatedBackupDir()
	if err != nil {
		return httputil.InternalError("download automated backup", err)
	}
	filename := chi.URLParam(r, "filename")
	path, err := service.ResolveAutomatedBackupPath(dir, filename)
	if err != nil {
		return httputil.BadRequest(err.Error())
	}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return httputil.NotFound("Backup archive not found")
		}
		return httputil.InternalError("open automated backup", err)
	}
	defer f.Close()

	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, f)
	return nil
}

// DeleteAutomatedBackup deletes a validated automated backup archive from disk.
func (h *AdminHandler) DeleteAutomatedBackup(w http.ResponseWriter, r *http.Request) error {
	dir, err := h.requireAutomatedBackupDir("delete automated backup")
	if err != nil {
		return err
	}
	filename := chi.URLParam(r, "filename")
	if err := h.backupSvc.DeleteAutomatedBackup(dir, filename); err != nil {
		if os.IsNotExist(err) {
			return httputil.NotFound("Backup archive not found")
		}
		return httputil.BadRequest(err.Error())
	}
	httputil.WriteJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
	return nil
}

// RestoreAutomatedBackup previews (dry_run) or restores an automated .json.gz backup archive.
func (h *AdminHandler) RestoreAutomatedBackup(w http.ResponseWriter, r *http.Request) error {
	dir, err := h.requireAutomatedBackupDir("restore automated backup")
	if err != nil {
		return err
	}
	filename := chi.URLParam(r, "filename")

	var body struct {
		DryRun *bool `json:"dry_run"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	dryRun := true
	if body.DryRun != nil {
		dryRun = *body.DryRun
	}

	res, err := h.backupSvc.RestoreAutomatedJSONBackup(dir, filename, dryRun)
	if err != nil {
		if os.IsNotExist(err) {
			return httputil.NotFound("Backup archive not found")
		}
		return httputil.BadRequest("Restore failed: " + err.Error())
	}
	httputil.WriteJSON(w, http.StatusOK, res)
	return nil
}
