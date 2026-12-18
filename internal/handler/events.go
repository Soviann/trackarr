package handler

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/Soviann/trackarr/internal/service"
)

const sseHeartbeatInterval = 25 * time.Second

// EventStreamHandler serves Server-Sent Events on GET /api/events.
type EventStreamHandler struct {
	serverCtx context.Context
	broker    *service.EventBroker
}

func NewEventStreamHandler(serverCtx context.Context, broker *service.EventBroker) *EventStreamHandler {
	return &EventStreamHandler{
		serverCtx: serverCtx,
		broker:    broker,
	}
}

func (h *EventStreamHandler) ServeSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	if h.broker == nil {
		return
	}

	ch, unsubscribe := h.broker.Subscribe()
	defer unsubscribe()

	ticker := time.NewTicker(sseHeartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-h.serverCtx.Done():
			return
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case evt, open := <-ch:
			if !open {
				return
			}
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", evt.Type, evt.Payload); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
