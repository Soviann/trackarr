package handler

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/Soviann/trackarr/internal/handler/httputil"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/service/matching"
)

// AdminAniListHandler serves authenticated admin endpoints for AniList mapping
// coverage, bulk outbound push queueing, and manual inbound list sync.
type AdminAniListHandler struct {
	syncSvc *service.AniListSyncService
}

// NewAdminAniListHandler creates an AdminAniListHandler backed by syncSvc.
func NewAdminAniListHandler(syncSvc *service.AniListSyncService) *AdminAniListHandler {
	return &AdminAniListHandler{syncSvc: syncSvc}
}

// Coverage returns AniList mapping counts and unmapped anime seasons/movies.
func (h *AdminAniListHandler) Coverage(w http.ResponseWriter, r *http.Request) error {
	if h.syncSvc == nil {
		return httputil.InternalError("AniList sync service is not configured", nil)
	}

	coverage, err := h.syncSvc.GetAniListCoverage(r.Context())
	if err != nil {
		return httputil.InternalError("Failed to load AniList coverage", err)
	}

	httputil.WriteJSON(w, http.StatusOK, coverage)
	return nil
}

// PushAll enqueues deduplicated outbound push tasks for all mapped anime
// seasons and anime movies.
func (h *AdminAniListHandler) PushAll(w http.ResponseWriter, r *http.Request) error {
	if h.syncSvc == nil {
		return httputil.InternalError("AniList sync service is not configured", nil)
	}

	summary, err := h.syncSvc.PushAllToAniList(r.Context())
	if err != nil {
		switch {
		case errors.Is(err, service.ErrAniListNotConfigured):
			return httputil.BadRequest("AniList access token is not configured")
		case errors.Is(err, service.ErrAniListTokenInvalid):
			return httputil.NewAPIError(http.StatusConflict, "AniList access token is invalid or expired")
		default:
			return httputil.InternalError("Failed to enqueue AniList push tasks", err)
		}
	}

	httputil.WriteJSON(w, http.StatusOK, summary)
	return nil
}

// SyncInbound fetches the authenticated viewer's AniList list and reconciles it
// into Trackarr. Defaults dry_run to true when the body or field is omitted.
func (h *AdminAniListHandler) SyncInbound(w http.ResponseWriter, r *http.Request) error {
	if h.syncSvc == nil {
		return httputil.InternalError("AniList sync service is not configured", nil)
	}

	dryRun := true
	var body struct {
		DryRun *bool `json:"dry_run"`
	}
	if r.Body != nil && r.Body != http.NoBody {
		if err := httputil.ReadJSON(r, &body, 4096); err != nil && !errors.Is(err, io.EOF) {
			return httputil.BadRequest("Invalid JSON body")
		}
	}
	if body.DryRun != nil {
		dryRun = *body.DryRun
	}

	summary, err := h.syncSvc.SyncInboundFromAniList(r.Context(), dryRun)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrAniListNotConfigured):
			return httputil.BadRequest("AniList access token is not configured")
		case errors.Is(err, service.ErrAniListTokenInvalid):
			return httputil.NewAPIError(http.StatusConflict, "AniList access token is invalid or expired")
		default:
			var apiErr *matching.APIError
			if errors.As(err, &apiErr) {
				// Never wrap or log raw upstream error bodies — they may echo Authorization headers.
				return httputil.WrapError(
					http.StatusBadGateway,
					"Failed to sync from AniList",
					fmt.Errorf("anilist upstream error: HTTP %d", apiErr.StatusCode),
				)
			}
			if strings.HasPrefix(err.Error(), "fetch anilist media list:") {
				return httputil.WrapError(
					http.StatusBadGateway,
					"Failed to sync from AniList",
					fmt.Errorf("anilist upstream request failed"),
				)
			}
			return httputil.InternalError("Failed to sync from AniList", err)
		}
	}

	httputil.WriteJSON(w, http.StatusOK, summary)
	return nil
}
