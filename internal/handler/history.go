package handler

import (
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/Soviann/trackarr/internal/handler/httputil"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
)

// HistoryHandler handles requests for per-title watch history and rewatch actions.
type HistoryHandler struct {
	history *repository.HistoryRepository
	library *service.LibraryService
}

// NewHistoryHandler creates a new HistoryHandler.
func NewHistoryHandler(history *repository.HistoryRepository, library *service.LibraryService) *HistoryHandler {
	return &HistoryHandler{
		history: history,
		library: library,
	}
}

// Get handles GET /api/titles/{id}/history — returns watch history grouped by episode.
func (h *HistoryHandler) Get(w http.ResponseWriter, r *http.Request) error {
	id, err := httputil.ParseIDParam(r, "id")
	if err != nil {
		return err
	}
	history, err := h.history.GetByTitleID(r.Context(), id)
	if err != nil {
		return fmt.Errorf("history: get: %w", err)
	}
	httputil.WriteJSON(w, http.StatusOK, history)
	return nil
}

// Rewatch handles POST /api/titles/{id}/rewatch — records a manual rewatch on a completed title.
func (h *HistoryHandler) Rewatch(w http.ResponseWriter, r *http.Request) error {
	titleID, err := httputil.ParseIDParam(r, "id")
	if err != nil || titleID <= 0 {
		return httputil.BadRequest("Invalid title ID")
	}

	var body service.RewatchRequest
	if r.Body != nil {
		if err := httputil.ReadJSON(r, &body, 4096); err != nil && !errors.Is(err, io.EOF) {
			return httputil.BadRequest("Invalid request")
		}
	}

	title, err := h.library.RecordRewatchTx(r.Context(), titleID, body)
	if err != nil {
		return mapHistoryServiceErr(err)
	}

	httputil.WriteJSON(w, http.StatusOK, title)
	return nil
}

// UpdateEvent handles PATCH /api/titles/{id}/history/{eventID} — edits a watch event timestamp.
func (h *HistoryHandler) UpdateEvent(w http.ResponseWriter, r *http.Request) error {
	titleID, err := httputil.ParseIDParam(r, "id")
	if err != nil || titleID <= 0 {
		return httputil.BadRequest("Invalid title ID")
	}
	eventID, err := httputil.ParseIDParam(r, "eventID")
	if err != nil || eventID <= 0 {
		return httputil.BadRequest("Invalid event ID")
	}

	var body struct {
		CreatedAt string `json:"created_at"`
	}
	if err := httputil.ReadJSON(r, &body, 4096); err != nil {
		return httputil.BadRequest("Invalid request")
	}

	title, err := h.library.UpdateWatchEventDateTx(r.Context(), titleID, eventID, body.CreatedAt)
	if err != nil {
		return mapHistoryServiceErr(err)
	}

	httputil.WriteJSON(w, http.StatusOK, title)
	return nil
}

// DeleteEvent handles DELETE /api/titles/{id}/history/{eventID} — deletes a watch event and returns an undo snapshot.
func (h *HistoryHandler) DeleteEvent(w http.ResponseWriter, r *http.Request) error {
	titleID, err := httputil.ParseIDParam(r, "id")
	if err != nil || titleID <= 0 {
		return httputil.BadRequest("Invalid title ID")
	}
	eventID, err := httputil.ParseIDParam(r, "eventID")
	if err != nil || eventID <= 0 {
		return httputil.BadRequest("Invalid event ID")
	}

	res, err := h.library.DeleteWatchEventTx(r.Context(), titleID, eventID)
	if err != nil {
		return mapHistoryServiceErr(err)
	}

	httputil.WriteJSON(w, http.StatusOK, res)
	return nil
}

// RestoreEvent handles POST /api/titles/{id}/history/restore — restores a deleted watch event.
func (h *HistoryHandler) RestoreEvent(w http.ResponseWriter, r *http.Request) error {
	titleID, err := httputil.ParseIDParam(r, "id")
	if err != nil || titleID <= 0 {
		return httputil.BadRequest("Invalid title ID")
	}

	var body service.RestoreWatchEventRequest
	if err := httputil.ReadJSON(r, &body, 1<<20); err != nil {
		return httputil.BadRequest("Invalid request")
	}

	title, err := h.library.RestoreWatchEventTx(r.Context(), titleID, body)
	if err != nil {
		return mapHistoryServiceErr(err)
	}

	httputil.WriteJSON(w, http.StatusOK, title)
	return nil
}

func mapHistoryServiceErr(err error) error {
	switch {
	case errors.Is(err, service.ErrTitleNotFound):
		return httputil.NotFound("Title not found")
	case errors.Is(err, service.ErrSeasonNotFound):
		return httputil.NotFound("Season not found")
	case errors.Is(err, service.ErrEpisodeNotFound):
		return httputil.NotFound("Episode not found")
	case errors.Is(err, service.ErrWatchEventNotFound):
		return httputil.NotFound("Watch event not found")
	case errors.Is(err, service.ErrInvalidInput):
		return httputil.BadRequest(err.Error())
	default:
		return httputil.InternalError("Internal error", err)
	}
}
