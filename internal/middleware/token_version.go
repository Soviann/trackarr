package middleware

import (
	"strconv"
	"sync/atomic"
)

// TokenVersionStore caches the active JWT token_version in memory for lock-free
// per-request validation without hitting SQLite on every HTTP request.
type TokenVersionStore struct {
	ver atomic.Int64
}

// NewTokenVersionStore initializes a store from the persisted version string (defaults to 0).
func NewTokenVersionStore(initial string) *TokenVersionStore {
	s := &TokenVersionStore{}
	if initial != "" {
		if v, err := strconv.ParseInt(initial, 10, 64); err == nil && v >= 0 {
			s.ver.Store(v)
		}
	}
	return s
}

// Current returns the current active token version.
func (s *TokenVersionStore) Current() int64 {
	if s == nil {
		return 0
	}
	return s.ver.Load()
}

// Set updates the cached token version after a committed database write.
func (s *TokenVersionStore) Set(v int64) {
	if s != nil {
		s.ver.Store(v)
	}
}
