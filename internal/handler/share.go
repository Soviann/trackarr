package handler

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/Soviann/trackarr/internal/handler/httputil"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/go-chi/chi/v5"
)

// ShareHandler handles public share resolution and authenticated share management.
type ShareHandler struct {
	shareSvc *service.ShareService
}

// NewShareHandler creates a new ShareHandler.
func NewShareHandler(shareSvc *service.ShareService) *ShareHandler {
	return &ShareHandler{shareSvc: shareSvc}
}

// GetPublicShare serves the strictly whitelisted public title DTO for a share token.
func (h *ShareHandler) GetPublicShare(w http.ResponseWriter, r *http.Request) error {
	token := chi.URLParam(r, "token")
	if token == "" {
		return httputil.NotFound("share not found")
	}

	dto, err := h.shareSvc.GetPublicTitle(r.Context(), token)
	if err != nil {
		if errors.Is(err, service.ErrShareNotFound) {
			return httputil.NotFound("share not found")
		}
		return httputil.InternalError("get public share", err)
	}

	w.Header().Set("Cache-Control", "public, max-age=60")
	httputil.WriteJSON(w, http.StatusOK, dto)
	return nil
}

// GetTitleShare returns the active share link for a title, or 204 if none is active.
func (h *ShareHandler) GetTitleShare(w http.ResponseWriter, r *http.Request) error {
	titleID, err := httputil.ParseIDParam(r, "id")
	if err != nil {
		return httputil.BadRequest("invalid title id")
	}

	res, err := h.shareSvc.GetActiveByTitleID(r.Context(), titleID)
	if err != nil {
		return httputil.InternalError("get title share", err)
	}
	if res == nil {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	httputil.WriteJSON(w, http.StatusOK, res)
	return nil
}

// CreateTitleShare creates or returns the active share link for a title.
func (h *ShareHandler) CreateTitleShare(w http.ResponseWriter, r *http.Request) error {
	titleID, err := httputil.ParseIDParam(r, "id")
	if err != nil {
		return httputil.BadRequest("invalid title id")
	}

	res, err := h.shareSvc.CreateOrGetShare(r.Context(), titleID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return httputil.NotFound("title not found")
		}
		return httputil.InternalError("create title share", err)
	}
	httputil.WriteJSON(w, http.StatusOK, res)
	return nil
}

// RevokeTitleShare revokes the active share link for a title.
func (h *ShareHandler) RevokeTitleShare(w http.ResponseWriter, r *http.Request) error {
	titleID, err := httputil.ParseIDParam(r, "id")
	if err != nil {
		return httputil.BadRequest("invalid title id")
	}

	if err := h.shareSvc.RevokeByTitleID(r.Context(), titleID); err != nil {
		return httputil.InternalError("revoke title share", err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// ListAdminShares lists all active share links with title metadata.
func (h *ShareHandler) ListAdminShares(w http.ResponseWriter, r *http.Request) error {
	shares, err := h.shareSvc.ListActive(r.Context())
	if err != nil {
		return httputil.InternalError("list admin shares", err)
	}
	httputil.WriteJSON(w, http.StatusOK, shares)
	return nil
}

// RevokeAdminShare revokes a share link by its ID.
func (h *ShareHandler) RevokeAdminShare(w http.ResponseWriter, r *http.Request) error {
	id, err := httputil.ParseIDParam(r, "id")
	if err != nil {
		return httputil.BadRequest("invalid share id")
	}

	if err := h.shareSvc.RevokeByID(r.Context(), id); err != nil {
		if errors.Is(err, service.ErrShareNotFound) {
			return httputil.NotFound("share not found")
		}
		return httputil.InternalError("revoke admin share", err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
