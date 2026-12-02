package repository

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/Soviann/trackarr/internal/model"
)

// JellyfinExclusionWriter mutates jellyfin_exclusions inside a caller-owned transaction.
type JellyfinExclusionWriter struct {
	tx *sql.Tx
}

// NewJellyfinExclusionWriter creates a new JellyfinExclusionWriter.
func NewJellyfinExclusionWriter(tx *sql.Tx) *JellyfinExclusionWriter {
	return &JellyfinExclusionWriter{tx: tx}
}

// Create inserts a Jellyfin exclusion if its external_source_id is non-empty.
// Duplicate external_source_id entries are ignored idempotently.
func (w *JellyfinExclusionWriter) Create(ctx context.Context, excl model.JellyfinExclusion) error {
	extID := strings.TrimSpace(excl.ExternalSourceID)
	if extID == "" {
		return nil
	}
	titleType := excl.TitleType
	if titleType == "" {
		titleType = model.TitleTypeMovie
	}
	_, err := w.tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO jellyfin_exclusions (external_source_id, title_name, title_type, tmdb_id, imdb_id)
		VALUES (?, ?, ?, ?, ?)`,
		extID, strings.TrimSpace(excl.TitleName), titleType, excl.TMDBID, excl.IMDBID,
	)
	if err != nil {
		return fmt.Errorf("insert jellyfin exclusion: %w", err)
	}
	return nil
}

// Delete removes a Jellyfin exclusion by ID.
func (w *JellyfinExclusionWriter) Delete(ctx context.Context, id int64) error {
	if _, err := w.tx.ExecContext(ctx, `DELETE FROM jellyfin_exclusions WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete jellyfin exclusion: %w", err)
	}
	return nil
}
