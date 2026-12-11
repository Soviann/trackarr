package handler

import (
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Soviann/trackarr/internal/handler/httputil"
)

const maxClientErrorEntries = 50

// ClientErrorEntry stores a sanitized frontend error report in memory.
type ClientErrorEntry struct {
	Timestamp time.Time `json:"timestamp"`
	Message   string    `json:"message"`
	Stack     string    `json:"stack,omitempty"`
}

type ClientErrorHandler struct {
	mu      sync.Mutex
	entries []ClientErrorEntry
}

type clientErrorPayload struct {
	Message string `json:"message"`
	Stack   string `json:"stack,omitempty"`
}

func (h *ClientErrorHandler) Handle(w http.ResponseWriter, r *http.Request) error {
	var payload clientErrorPayload
	if err := httputil.ReadJSON(r, &payload, 1<<16); err != nil {
		return httputil.NewAPIError(http.StatusBadRequest, "invalid body")
	}
	if payload.Message == "" {
		return httputil.NewAPIError(http.StatusBadRequest, "message is required")
	}
	msg := sanitizeLogLine(payload.Message)
	stack := sanitizeLogLine(payload.Stack)
	slog.WarnContext(r.Context(), "[client-error]",
		"message", msg,
		"stack", stack,
	)
	h.record(msg, stack)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h *ClientErrorHandler) record(msg, stack string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.entries = append(h.entries, ClientErrorEntry{
		Timestamp: time.Now().UTC(),
		Message:   msg,
		Stack:     stack,
	})
	if len(h.entries) > maxClientErrorEntries {
		h.entries = h.entries[len(h.entries)-maxClientErrorEntries:]
	}
}

// Recent returns up to the last 50 client errors in reverse chronological order.
func (h *ClientErrorHandler) Recent() []ClientErrorEntry {
	if h == nil {
		return []ClientErrorEntry{}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]ClientErrorEntry, 0, len(h.entries))
	for i := len(h.entries) - 1; i >= 0; i-- {
		out = append(out, h.entries[i])
	}
	return out
}

// sanitizeLogLine collapses CR/LF to spaces so a rogue tab or compromised
// service worker cannot inject fake log lines into our slog output.
func sanitizeLogLine(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
}
