package repository

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/Soviann/trackarr/internal/database"
)

// WatchEventEntry represents a single watch event within an EpisodeHistory group.
type WatchEventEntry struct {
	ID        int64  `json:"id"`
	Source    string `json:"source"`
	CreatedAt string `json:"created_at"`
}

// EpisodeHistory represents the watch history for an episode (or movie-level) within a title.
type EpisodeHistory struct {
	EpisodeID     *int64            `json:"episode_id,omitempty"`
	EpisodeName   *string           `json:"episode_name,omitempty"`
	SeasonNumber  *int              `json:"season_number,omitempty"`
	EpisodeNumber *int              `json:"episode_number,omitempty"`
	WatchCount    int               `json:"watch_count"`
	LastWatchedAt string            `json:"last_watched_at"`
	AllWatches    []string          `json:"watches"` // all created_at timestamps for this episode
	Events        []WatchEventEntry `json:"events"`
}

// HistoryRepository provides access to per-title watch history.
type HistoryRepository struct {
	db database.DBTX
}

// NewHistoryRepository creates a new HistoryRepository.
func NewHistoryRepository(db database.DBTX) *HistoryRepository {
	return &HistoryRepository{db: db}
}

// GetByTitleID returns watch history grouped by episode for a given title,
// with individual events ordered newest-first (created_at DESC, id DESC) and
// groups ordered by last_watched_at DESC.
func (r *HistoryRepository) GetByTitleID(ctx context.Context, titleID int64) ([]EpisodeHistory, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT
			we.id,
			we.episode_id,
			e.name,
			s.season_number,
			e.episode AS episode_number,
			we.source,
			CAST(we.created_at AS TEXT)
		FROM watch_events we
		LEFT JOIN episodes e ON e.id = we.episode_id
		LEFT JOIN seasons s ON s.id = e.season_id
		WHERE we.title_id = ?
		ORDER BY we.created_at DESC, we.id DESC
	`, titleID)
	if err != nil {
		return nil, fmt.Errorf("history: get: %w", err)
	}
	defer rows.Close()

	type rawHistoryRow struct {
		eventID       int64
		episodeID     *int64
		episodeName   *string
		seasonNumber  *int
		episodeNumber *int
		source        string
		rawCreatedAt  string
		parsedAt      time.Time
		formattedAt   string
	}

	var rawRows []rawHistoryRow
	for rows.Next() {
		var row rawHistoryRow
		if err := rows.Scan(
			&row.eventID,
			&row.episodeID,
			&row.episodeName,
			&row.seasonNumber,
			&row.episodeNumber,
			&row.source,
			&row.rawCreatedAt,
		); err != nil {
			return nil, fmt.Errorf("history: scan: %w", err)
		}
		row.parsedAt = parseSQLiteTimeVal(row.rawCreatedAt)
		if !row.parsedAt.IsZero() {
			row.formattedAt = row.parsedAt.UTC().Format(time.RFC3339)
		} else {
			row.formattedAt = row.rawCreatedAt
		}
		rawRows = append(rawRows, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("history: iterate: %w", err)
	}

	if len(rawRows) == 0 {
		return []EpisodeHistory{}, nil
	}

	// Ensure strict chronological newest-first order even across legacy formats,
	// breaking ties by id DESC.
	sort.Slice(rawRows, func(i, j int) bool {
		a, b := rawRows[i], rawRows[j]
		if a.parsedAt.IsZero() != b.parsedAt.IsZero() {
			return !a.parsedAt.IsZero()
		}
		if !a.parsedAt.IsZero() {
			if !a.parsedAt.Equal(b.parsedAt) {
				return a.parsedAt.After(b.parsedAt)
			}
		} else if a.rawCreatedAt != b.rawCreatedAt {
			return a.rawCreatedAt > b.rawCreatedAt
		}
		return a.eventID > b.eventID
	})

	type groupKey struct {
		hasEpisode bool
		episodeID  int64
	}

	groups := make([]*EpisodeHistory, 0)
	byKey := make(map[groupKey]*EpisodeHistory)

	for _, row := range rawRows {
		key := groupKey{}
		if row.episodeID != nil {
			key.hasEpisode = true
			key.episodeID = *row.episodeID
		}
		g, ok := byKey[key]
		if !ok {
			g = &EpisodeHistory{
				EpisodeID:     row.episodeID,
				EpisodeName:   row.episodeName,
				SeasonNumber:  row.seasonNumber,
				EpisodeNumber: row.episodeNumber,
				LastWatchedAt: row.formattedAt,
				AllWatches:    []string{},
				Events:        []WatchEventEntry{},
			}
			byKey[key] = g
			groups = append(groups, g)
		}
		g.WatchCount++
		g.AllWatches = append(g.AllWatches, row.formattedAt)
		g.Events = append(g.Events, WatchEventEntry{
			ID:        row.eventID,
			Source:    row.source,
			CreatedAt: row.formattedAt,
		})
	}

	results := make([]EpisodeHistory, len(groups))
	for i, g := range groups {
		results[i] = *g
	}
	return results, nil
}
