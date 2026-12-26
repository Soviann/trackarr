package handler

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Soviann/trackarr/internal/cache"
	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/handler/httputil"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/go-chi/chi/v5"
)

// SetDiagnosticsDeps wires optional runtime dependencies used by the diagnostics endpoint.
func (h *AdminHandler) SetDiagnosticsDeps(
	dataDir string,
	readCache *cache.Cache,
	scheduler *service.Scheduler,
	clientErrors *ClientErrorHandler,
) {
	h.dataDir = dataDir
	h.readCache = readCache
	h.scheduler = scheduler
	h.clientErrors = clientErrors
}

type diagnosticsDBStats struct {
	DBSizeBytes   int64 `json:"db_size_bytes"`
	WALSizeBytes  int64 `json:"wal_size_bytes"`
	PageCount     int64 `json:"page_count"`
	FreelistCount int64 `json:"freelist_count"`
	PageSize      int64 `json:"page_size"`
}

type diagnosticsCoversStats struct {
	Count      int   `json:"count"`
	TotalBytes int64 `json:"total_bytes"`
}

type diagnosticsBackupFile struct {
	Name       string    `json:"name"`
	SizeBytes  int64     `json:"size_bytes"`
	ModifiedAt time.Time `json:"modified_at"`
}

type diagnosticsBackupsStats struct {
	Count      int                     `json:"count"`
	TotalBytes int64                   `json:"total_bytes"`
	Files      []diagnosticsBackupFile `json:"files"`
}

type diagnosticsResponse struct {
	Database     diagnosticsDBStats           `json:"database"`
	Covers       diagnosticsCoversStats       `json:"covers"`
	Backups      diagnosticsBackupsStats      `json:"backups"`
	Cache        cache.Stats                  `json:"cache"`
	Scheduler    []service.SchedulerJobStatus `json:"scheduler"`
	ClientErrors []ClientErrorEntry           `json:"client_errors"`
	GeneratedAt  time.Time                    `json:"generated_at"`
}

// Diagnostics returns internal system health, storage, cache, scheduler, and client error telemetry.
func (h *AdminHandler) Diagnostics(w http.ResponseWriter, r *http.Request) error {
	resp := diagnosticsResponse{
		Backups: diagnosticsBackupsStats{
			Files: []diagnosticsBackupFile{},
		},
		Scheduler:    h.scheduler.JobStatuses(),
		ClientErrors: h.clientErrors.Recent(),
		GeneratedAt:  time.Now().UTC(),
	}

	if h.readCache != nil {
		resp.Cache = h.readCache.Stats()
	}

	if h.writeDB != nil {
		var pageCount, freelistCount, pageSize int64
		_ = h.writeDB.QueryRowContext(r.Context(), "PRAGMA page_count").Scan(&pageCount)
		_ = h.writeDB.QueryRowContext(r.Context(), "PRAGMA freelist_count").Scan(&freelistCount)
		_ = h.writeDB.QueryRowContext(r.Context(), "PRAGMA page_size").Scan(&pageSize)
		resp.Database.PageCount = pageCount
		resp.Database.FreelistCount = freelistCount
		resp.Database.PageSize = pageSize
	}

	if h.dataDir != "" {
		dbPath := database.ResolveDBPath(h.dataDir)
		if info, err := os.Stat(dbPath); err == nil {
			resp.Database.DBSizeBytes = info.Size()
		}
		if info, err := os.Stat(dbPath + "-wal"); err == nil {
			resp.Database.WALSizeBytes = info.Size()
		}

		coversDir := filepath.Join(h.dataDir, "covers")
		if entries, err := os.ReadDir(coversDir); err == nil {
			for _, entry := range entries {
				if entry.IsDir() {
					continue
				}
				if info, err := entry.Info(); err == nil {
					resp.Covers.Count++
					resp.Covers.TotalBytes += info.Size()
				}
			}
		}

		backupsDir := filepath.Join(h.dataDir, "backups")
		if entries, err := os.ReadDir(backupsDir); err == nil {
			for _, entry := range entries {
				if entry.IsDir() {
					continue
				}
				if info, err := entry.Info(); err == nil {
					resp.Backups.Count++
					resp.Backups.TotalBytes += info.Size()
					resp.Backups.Files = append(resp.Backups.Files, diagnosticsBackupFile{
						Name:       entry.Name(),
						SizeBytes:  info.Size(),
						ModifiedAt: info.ModTime().UTC(),
					})
				}
			}
			sort.Slice(resp.Backups.Files, func(i, j int) bool {
				return resp.Backups.Files[i].ModifiedAt.After(resp.Backups.Files[j].ModifiedAt)
			})
		}
	}

	httputil.WriteJSON(w, http.StatusOK, resp)
	return nil
}

// RunSchedulerJob triggers an allowlisted scheduler job asynchronously.
func (h *AdminHandler) RunSchedulerJob(w http.ResponseWriter, r *http.Request) error {
	if h.scheduler == nil {
		return httputil.NewAPIError(http.StatusServiceUnavailable, "Scheduler unavailable")
	}

	job := strings.TrimSpace(chi.URLParam(r, "job"))
	ctx := h.serverCtx
	if ctx == nil {
		ctx = context.Background()
	}

	if err := h.scheduler.RunJobNow(ctx, job); err != nil {
		switch {
		case errors.Is(err, service.ErrUnknownSchedulerJob):
			return httputil.BadRequest("Unknown or non-runnable scheduler job")
		case errors.Is(err, service.ErrSchedulerJobRunning):
			return httputil.NewAPIError(http.StatusConflict, "Scheduler job is already running")
		default:
			return httputil.InternalError("Failed to trigger scheduler job", err)
		}
	}

	httputil.WriteJSON(w, http.StatusAccepted, map[string]string{
		"job":    job,
		"status": "started",
	})
	return nil
}
