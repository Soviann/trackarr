package model

import "time"

// JellyfinExclusion represents a Jellyfin item (by external_source_id) that the
// user chose to ignore so future Jellyfin syncs and webhooks skip it.
type JellyfinExclusion struct {
	ID               int64     `json:"id"`
	ExternalSourceID string    `json:"external_source_id"`
	TitleName        string    `json:"title_name"`
	TitleType        TitleType `json:"title_type"`
	TMDBID           *int64    `json:"tmdb_id,omitempty"`
	IMDBID           *string   `json:"imdb_id,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
}
