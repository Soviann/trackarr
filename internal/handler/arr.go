package handler

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/Soviann/trackarr/internal/handler/httputil"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/go-chi/chi/v5"
)

type ArrHandler struct {
	arrSvc  *service.ArrService
	titles  *repository.TitleRepository
	writeDB *sql.DB
}

func NewArrHandler(arrSvc *service.ArrService, titles *repository.TitleRepository, writeDB *sql.DB) *ArrHandler {
	return &ArrHandler{arrSvc: arrSvc, titles: titles, writeDB: writeDB}
}

func (h *ArrHandler) ProxyRootFolder(w http.ResponseWriter, r *http.Request) error {
	app := chi.URLParam(r, "app")
	return h.proxy(r.Context(), w, app, "/api/v3/rootfolder")
}

func (h *ArrHandler) ProxyQualityProfile(w http.ResponseWriter, r *http.Request) error {
	app := chi.URLParam(r, "app")
	return h.proxy(r.Context(), w, app, "/api/v3/qualityprofile")
}

func (h *ArrHandler) proxy(ctx context.Context, w http.ResponseWriter, app, path string) error {
	resp, err := h.arrSvc.ProxyRequest(ctx, app, "GET", path, nil)
	if err != nil {
		return httputil.InternalError("Failed to proxy request", err)
	}
	defer resp.Body.Close()

	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))

	statusCode := resp.StatusCode
	if statusCode == http.StatusUnauthorized {
		statusCode = http.StatusBadGateway
	}

	w.WriteHeader(statusCode)
	_, _ = io.Copy(w, resp.Body)
	return nil
}

func (h *ArrHandler) GetTitleArr(w http.ResponseWriter, r *http.Request) error {
	titleID, err := httputil.ParseIDParam(r, "id")
	if err != nil {
		return err
	}

	details, err := h.arrSvc.GetTitleArrDetails(r.Context(), titleID)
	if err != nil {
		return httputil.InternalError("Failed to get title Arr details", err)
	}

	httputil.WriteJSON(w, http.StatusOK, details)
	return nil
}

type arrPushRequest struct {
	Monitored      bool   `json:"monitored"`
	Search         bool   `json:"search"`
	RootFolder     string `json:"root_folder"`
	QualityProfile int    `json:"quality_profile"`
}

func readPushPayload(r *http.Request, titleID int64) (service.PushPayload, error) {
	var req arrPushRequest
	if err := httputil.ReadJSON(r, &req, 1<<20); err != nil {
		return service.PushPayload{}, httputil.BadRequest("Invalid JSON")
	}
	return service.PushPayload{
		TitleID:        titleID,
		Monitored:      req.Monitored,
		Search:         req.Search,
		RootFolder:     req.RootFolder,
		QualityProfile: req.QualityProfile,
	}, nil
}

func (h *ArrHandler) UpdateTitleArr(w http.ResponseWriter, r *http.Request) error {
	titleID, err := httputil.ParseIDParam(r, "id")
	if err != nil {
		return err
	}

	payload, err := readPushPayload(r, titleID)
	if err != nil {
		return err
	}

	details, err := h.arrSvc.UpdateTitle(r.Context(), titleID, payload)
	if err != nil {
		return httputil.InternalError(fmt.Sprintf("Failed to update on Arr: %v", err), err)
	}

	httputil.WriteJSON(w, http.StatusOK, details)
	return nil
}

func (h *ArrHandler) PushToArr(w http.ResponseWriter, r *http.Request) error {
	titleID, err := httputil.ParseIDParam(r, "id")
	if err != nil {
		return err
	}

	payload, err := readPushPayload(r, titleID)
	if err != nil {
		return err
	}

	arrID, err := h.arrSvc.PushTitle(r.Context(), titleID, payload)
	if err != nil {
		return httputil.InternalError(fmt.Sprintf("Failed to push to Arr: %v", err), err)
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]interface{}{
		"status": "ok",
		"arr_id": arrID,
	})
	return nil
}

// ReconcileLibrary enqueues a background Radarr/Sonarr state reconciliation task.
func (h *ArrHandler) ReconcileLibrary(w http.ResponseWriter, r *http.Request) error {
	if h.arrSvc == nil {
		return httputil.InternalError("Arr service not configured", fmt.Errorf("missing arrSvc"))
	}
	enqueued, err := h.arrSvc.EnqueueReconcile(r.Context())
	if err != nil {
		return httputil.InternalError("Failed to enqueue arr reconciliation", err)
	}
	status := "already_queued"
	if enqueued {
		status = "queued"
	}
	httputil.WriteJSON(w, http.StatusAccepted, map[string]string{"status": status})
	return nil
}

type arrDeleteRequest struct {
	DeleteFiles        *bool `json:"delete_files"`
	AddImportExclusion *bool `json:"add_import_exclusion"`
}

func (h *ArrHandler) ensureConfigured() error {
	if h.titles == nil || h.arrSvc == nil {
		return httputil.InternalError("Arr handler not properly configured", fmt.Errorf("missing dependencies"))
	}
	return nil
}

func (h *ArrHandler) loadTitle(titleID int64) (*model.Title, error) {
	title, err := h.titles.GetByID(titleID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, httputil.NotFound("Title not found")
		}
		return nil, httputil.InternalError("Failed to get title", err)
	}
	return title, nil
}

// DeleteTitleArr removes a movie from Radarr or a series from Sonarr and clears local Arr and download state.
func (h *ArrHandler) DeleteTitleArr(w http.ResponseWriter, r *http.Request) error {
	if err := h.ensureConfigured(); err != nil {
		return err
	}

	titleID, err := httputil.ParseIDParam(r, "id")
	if err != nil {
		return httputil.BadRequest("Invalid ID")
	}

	title, err := h.loadTitle(titleID)
	if err != nil {
		return err
	}

	if title.Type != model.TitleTypeMovie && title.Type != model.TitleTypeSeries {
		return httputil.BadRequest("Only movie and series titles can be deleted from Arr")
	}

	var req arrDeleteRequest
	if r.Body != nil {
		if err := httputil.ReadJSON(r, &req, 1<<20); err != nil && !errors.Is(err, io.EOF) {
			return httputil.BadRequest("Invalid JSON")
		}
	}

	deleteFiles := true
	if req.DeleteFiles != nil {
		deleteFiles = *req.DeleteFiles
	}
	addImportExclusion := true
	if req.AddImportExclusion != nil {
		addImportExclusion = *req.AddImportExclusion
	}

	switch title.Type {
	case model.TitleTypeMovie:
		err = h.arrSvc.DeleteMovieFromRadarr(r.Context(), service.RadarrDeletePayload{
			TitleID:            title.ID,
			RadarrID:           title.RadarrID,
			TMDBID:             title.TMDBID,
			DeleteFiles:        deleteFiles,
			AddImportExclusion: addImportExclusion,
		})
		if err != nil {
			return httputil.InternalError("Failed to delete from Radarr", err)
		}
	case model.TitleTypeSeries:
		err = h.arrSvc.DeleteSeriesFromSonarr(r.Context(), service.SonarrDeletePayload{
			TitleID:                title.ID,
			SonarrID:               title.SonarrID,
			TVDBID:                 title.TVDBID,
			DeleteFiles:            deleteFiles,
			AddImportListExclusion: addImportExclusion,
		})
		if err != nil {
			return httputil.InternalError("Failed to delete from Sonarr", err)
		}
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]string{
		"status": "ok",
	})
	return nil
}

type arrSeasonMonitoringRequest struct {
	Monitored *bool `json:"monitored"`
}

// UpdateSeasonMonitoring toggles the monitored state of a single Sonarr season.
func (h *ArrHandler) UpdateSeasonMonitoring(w http.ResponseWriter, r *http.Request) error {
	if err := h.ensureConfigured(); err != nil {
		return err
	}

	titleID, err := httputil.ParseIDParam(r, "id")
	if err != nil {
		return httputil.BadRequest("Invalid ID")
	}

	seasonNumber, err := strconv.Atoi(chi.URLParam(r, "seasonNumber"))
	if err != nil || seasonNumber < 0 {
		return httputil.BadRequest("Invalid season number")
	}

	if r.Body == nil {
		return httputil.BadRequest("Invalid JSON")
	}
	var req arrSeasonMonitoringRequest
	if err := httputil.ReadJSON(r, &req, 1<<20); err != nil {
		return httputil.BadRequest("Invalid JSON")
	}
	if req.Monitored == nil {
		return httputil.BadRequest("monitored is required")
	}

	title, err := h.loadTitle(titleID)
	if err != nil {
		return err
	}
	if title.Type != model.TitleTypeSeries {
		return httputil.BadRequest("Season monitoring is only supported for series titles")
	}

	details, err := h.arrSvc.UpdateSonarrSeasonMonitoring(r.Context(), title.ID, seasonNumber, *req.Monitored)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return httputil.NotFound("Title not found")
		}
		if errors.Is(err, service.ErrArrEntryNotFound) {
			return httputil.NotFound("Series not found in Sonarr")
		}
		if errors.Is(err, service.ErrArrSeasonNotFound) {
			return httputil.NotFound("Season not found in Sonarr")
		}
		return httputil.InternalError("Failed to update season monitoring in Sonarr", err)
	}

	httputil.WriteJSON(w, http.StatusOK, details)
	return nil
}

// SearchTitleArr triggers a Radarr MoviesSearch or Sonarr SeriesSearch command for the title.
func (h *ArrHandler) SearchTitleArr(w http.ResponseWriter, r *http.Request) error {
	if err := h.ensureConfigured(); err != nil {
		return err
	}

	titleID, err := httputil.ParseIDParam(r, "id")
	if err != nil {
		return httputil.BadRequest("Invalid ID")
	}

	title, err := h.loadTitle(titleID)
	if err != nil {
		return err
	}
	if title.Type != model.TitleTypeMovie && title.Type != model.TitleTypeSeries {
		return httputil.BadRequest("Only movie and series titles can be searched in Arr")
	}

	if err := h.arrSvc.SearchTitleInArr(r.Context(), title.ID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return httputil.NotFound("Title not found")
		}
		if errors.Is(err, service.ErrArrEntryNotFound) {
			return httputil.NotFound("Title not found in Arr")
		}
		return httputil.InternalError("Failed to trigger Arr search", err)
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]string{
		"status": "ok",
	})
	return nil
}

// GetActivity returns live Radarr/Sonarr queue items and health status.
func (h *ArrHandler) GetActivity(w http.ResponseWriter, r *http.Request) error {
	if h.arrSvc == nil {
		return httputil.NewAPIError(http.StatusServiceUnavailable, "Arr service unavailable")
	}
	res, err := h.arrSvc.GetActiveQueue(r.Context())
	if err != nil {
		return httputil.InternalError("Failed to fetch Arr activity", err)
	}
	httputil.WriteJSON(w, http.StatusOK, res)
	return nil
}

type arrQueueDeleteRequest struct {
	RemoveFromClient *bool `json:"remove_from_client"`
	Blocklist        *bool `json:"blocklist"`
}

// RemoveQueueItem deletes an item from the Radarr or Sonarr download queue.
func (h *ArrHandler) RemoveQueueItem(w http.ResponseWriter, r *http.Request) error {
	if h.arrSvc == nil {
		return httputil.NewAPIError(http.StatusServiceUnavailable, "Arr service unavailable")
	}

	app := strings.ToLower(strings.TrimSpace(chi.URLParam(r, "app")))
	if app != "radarr" && app != "sonarr" {
		return httputil.BadRequest("Invalid arr app")
	}

	queueID, err := httputil.ParseIDParam(r, "queueID")
	if err != nil || queueID <= 0 {
		return httputil.BadRequest("Invalid queue ID")
	}

	removeFromClient := true
	blocklist := false

	q := r.URL.Query()
	if q.Has("remove_from_client") {
		v, err := strconv.ParseBool(q.Get("remove_from_client"))
		if err != nil {
			return httputil.BadRequest("Invalid remove_from_client parameter")
		}
		removeFromClient = v
	}
	if q.Has("blocklist") {
		v, err := strconv.ParseBool(q.Get("blocklist"))
		if err != nil {
			return httputil.BadRequest("Invalid blocklist parameter")
		}
		blocklist = v
	}

	if r.Body != nil && r.Body != http.NoBody {
		var req arrQueueDeleteRequest
		if err := httputil.ReadJSON(r, &req, 4096); err != nil && !errors.Is(err, io.EOF) {
			return httputil.BadRequest("Invalid JSON")
		}
		if req.RemoveFromClient != nil {
			removeFromClient = *req.RemoveFromClient
		}
		if req.Blocklist != nil {
			blocklist = *req.Blocklist
		}
	}

	if err := h.arrSvc.RemoveQueueItem(r.Context(), app, queueID, removeFromClient, blocklist); err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidArrApp):
			return httputil.BadRequest("Invalid arr app")
		case errors.Is(err, service.ErrInvalidArrQueueID):
			return httputil.BadRequest("Invalid queue ID")
		case errors.Is(err, service.ErrArrNotConfigured):
			return httputil.NewAPIError(http.StatusServiceUnavailable, "Arr service unavailable")
		case errors.Is(err, service.ErrArrQueueItemNotFound):
			return httputil.NotFound("Queue item not found")
		default:
			return httputil.InternalError("Failed to remove queue item", err)
		}
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]string{
		"status": "ok",
	})
	return nil
}
