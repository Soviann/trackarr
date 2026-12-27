package handler

import (
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/handler/httputil"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
)

const defaultNotificationsLimit = 50

var errNotificationNotFound = errors.New("notification not found")

type notificationsListResponse struct {
	Items       []model.NotificationLog `json:"items"`
	UnreadCount int                     `json:"unread_count"`
}

// NotificationHandler serves authenticated in-app notification log endpoints.
type NotificationHandler struct {
	writeDB *sql.DB
	readDB  *sql.DB
	broker  *service.EventBroker
}

// NewNotificationHandler creates a NotificationHandler backed by writeDB/readDB and broker.
func NewNotificationHandler(writeDB, readDB *sql.DB, broker *service.EventBroker) *NotificationHandler {
	return &NotificationHandler{
		writeDB: writeDB,
		readDB:  readDB,
		broker:  broker,
	}
}

// List returns recent notification log entries and the total unread count.
func (h *NotificationHandler) List(w http.ResponseWriter, r *http.Request) error {
	if h.readDB == nil {
		return httputil.InternalError("readDB not configured", nil)
	}

	limit := httputil.ParseQueryInt(r, "limit", defaultNotificationsLimit)
	repo := repository.NewNotificationLogRepository(h.readDB)

	items, err := repo.ListRecent(r.Context(), limit)
	if err != nil {
		return httputil.InternalError("list notifications", err)
	}

	unreadCount, err := repo.CountUnread(r.Context())
	if err != nil {
		return httputil.InternalError("count unread notifications", err)
	}

	httputil.WriteJSON(w, http.StatusOK, notificationsListResponse{
		Items:       items,
		UnreadCount: unreadCount,
	})
	return nil
}

// MarkRead marks a single notification log entry as read idempotently.
func (h *NotificationHandler) MarkRead(w http.ResponseWriter, r *http.Request) error {
	if h.writeDB == nil {
		return httputil.InternalError("writeDB not configured", nil)
	}

	id, err := httputil.ParseIDParam(r, "id")
	if err != nil || id <= 0 {
		return httputil.BadRequest("Invalid notification ID")
	}

	var (
		changed     bool
		unreadCount int
	)
	if err := database.WithTxContext(r.Context(), h.writeDB, func(tx *sql.Tx) error {
		var markErr error
		changed, markErr = repository.NewNotificationLogWriter(tx).MarkRead(r.Context(), id, time.Now().UTC())
		if markErr != nil {
			return markErr
		}

		readRepo := repository.NewNotificationLogRepository(tx)
		if !changed {
			exists, existsErr := readRepo.Exists(r.Context(), id)
			if existsErr != nil {
				return existsErr
			}
			if !exists {
				return errNotificationNotFound
			}
		}

		var countErr error
		unreadCount, countErr = readRepo.CountUnread(r.Context())
		return countErr
	}); err != nil {
		if errors.Is(err, errNotificationNotFound) {
			return httputil.NotFound("Notification not found")
		}
		return httputil.InternalError("mark notification read", err)
	}

	if changed && h.broker != nil {
		h.broker.Publish("notification.read", map[string]any{
			"id":           id,
			"unread_count": unreadCount,
		})
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]int{
		"unread_count": unreadCount,
	})
	return nil
}

// MarkAllRead marks every unread notification log entry as read.
func (h *NotificationHandler) MarkAllRead(w http.ResponseWriter, r *http.Request) error {
	if h.writeDB == nil {
		return httputil.InternalError("writeDB not configured", nil)
	}

	if err := database.WithTxContext(r.Context(), h.writeDB, func(tx *sql.Tx) error {
		_, err := repository.NewNotificationLogWriter(tx).MarkAllRead(r.Context(), time.Now().UTC())
		return err
	}); err != nil {
		return httputil.InternalError("mark all notifications read", err)
	}

	if h.broker != nil {
		h.broker.Publish("notification.read", map[string]any{
			"all":          true,
			"unread_count": 0,
		})
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]int{
		"unread_count": 0,
	})
	return nil
}
