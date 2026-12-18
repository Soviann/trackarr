package service

import (
	"encoding/json"
	"sync"
)

// ServerEvent represents an outbound Server-Sent Event pushed to connected browsers.
type ServerEvent struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"data,omitempty"`
}

// EventBroker is a lightweight, thread-safe in-memory pub/sub hub for SSE clients.
type EventBroker struct {
	mu      sync.RWMutex
	clients map[chan ServerEvent]struct{}
	closed  bool
}

// NewEventBroker creates a new SSE EventBroker.
func NewEventBroker() *EventBroker {
	return &EventBroker{
		clients: make(map[chan ServerEvent]struct{}),
	}
}

// Subscribe registers a new client channel and returns a cleanup function.
func (b *EventBroker) Subscribe() (<-chan ServerEvent, func()) {
	ch := make(chan ServerEvent, 16)
	b.mu.Lock()
	if b.closed {
		close(ch)
		b.mu.Unlock()
		return ch, func() {}
	}
	b.clients[ch] = struct{}{}
	b.mu.Unlock()

	var once sync.Once
	unsubscribe := func() {
		once.Do(func() {
			b.mu.Lock()
			if _, ok := b.clients[ch]; ok {
				delete(b.clients, ch)
				close(ch)
			}
			b.mu.Unlock()
		})
	}
	return ch, unsubscribe
}

// Publish broadcasts an event to all connected clients without blocking slow consumers.
func (b *EventBroker) Publish(eventType string, data any) {
	if b == nil {
		return
	}
	payload, err := json.Marshal(data)
	if err != nil {
		return
	}
	evt := ServerEvent{Type: eventType, Payload: payload}
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.closed {
		return
	}
	for ch := range b.clients {
		select {
		case ch <- evt:
		default:
			// Drop event for slow client to avoid blocking writers.
		}
	}
}

// ClientCount returns the number of active subscribers.
func (b *EventBroker) ClientCount() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.clients)
}

// Close disconnects all subscribers cleanly on server shutdown.
func (b *EventBroker) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for ch := range b.clients {
		close(ch)
		delete(b.clients, ch)
	}
}
