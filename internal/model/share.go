package model

import "time"

// TitleShare represents a revocable public share link for a single title.
type TitleShare struct {
	ID          int64      `json:"id"`
	TitleID     int64      `json:"title_id"`
	Token       string     `json:"-"`
	TokenHash   string     `json:"-"`
	TokenPrefix string     `json:"token_prefix"`
	CreatedAt   time.Time  `json:"created_at"`
	RevokedAt   *time.Time `json:"revoked_at,omitempty"`
}

// TitleShareWithTitle represents an active share link joined with title metadata for Admin management.
type TitleShareWithTitle struct {
	ID          int64     `json:"id"`
	TitleID     int64     `json:"title_id"`
	TitleName   string    `json:"title_name"`
	TitleType   TitleType `json:"title_type"`
	IsAnime     bool      `json:"is_anime"`
	Year        int       `json:"year"`
	CoverURL    *string   `json:"cover_url,omitempty"`
	TokenPrefix string    `json:"token_prefix"`
	ShareURL    string    `json:"share_url"`
	CreatedAt   time.Time `json:"created_at"`
}

// CreateTitleShareResponse is returned when creating or querying a title's active share link.
type CreateTitleShareResponse struct {
	Share    *TitleShare `json:"share"`
	ShareURL string      `json:"share_url"`
}

// PublicSharedTitle is the strict whitelist DTO exposed by GET /api/share/{token}.
// It intentionally excludes personal_notes, watch history/dates/status, and all *arr IDs/state.
type PublicSharedTitle struct {
	Title          string          `json:"title"`
	OriginalTitle  *string         `json:"original_title,omitempty"`
	Year           int             `json:"year"`
	ReleaseDate    *string         `json:"release_date,omitempty"`
	Type           TitleType       `json:"type"`
	IsAnime        bool            `json:"is_anime"`
	SeriesStatus   *SeriesStatus   `json:"series_status,omitempty"`
	OriginCountry  *string         `json:"origin_country,omitempty"`
	Runtime        *int            `json:"runtime,omitempty"`
	SeasonCount    int             `json:"season_count,omitempty"`
	Overview       *string         `json:"overview,omitempty"`
	Genres         []string        `json:"genres,omitempty"`
	WatchProviders []WatchProvider `json:"watch_providers,omitempty"`
	CoverURL       *string         `json:"cover_url,omitempty"`
	AccentHex      *string         `json:"accent_hex,omitempty"`
	MyRating       *int            `json:"my_rating,omitempty"`
	TMDBRating     *float64        `json:"tmdb_rating,omitempty"`
	AniListRating  *int            `json:"anilist_rating,omitempty"`
	TMDBID         *int64          `json:"tmdb_id,omitempty"`
	IMDBID         *string         `json:"imdb_id,omitempty"`
	AniListID      *int64          `json:"anilist_id,omitempty"`
	Credits        *string         `json:"credits,omitempty"`
}
