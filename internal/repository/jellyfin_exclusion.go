package repository

import (
	"context"
	"fmt"
	"strings"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
)

// JellyfinExclusionRepository reads ignored Jellyfin items.
type JellyfinExclusionRepository struct {
	db database.DBTX
}

// NewJellyfinExclusionRepository creates a new JellyfinExclusionRepository.
func NewJellyfinExclusionRepository(db database.DBTX) *JellyfinExclusionRepository {
	return &JellyfinExclusionRepository{db: db}
}

// IsExcluded returns true when externalSourceID is recorded in jellyfin_exclusions.
func (r *JellyfinExclusionRepository) IsExcluded(ctx context.Context, externalSourceID string) (bool, error) {
	trimmed := strings.TrimSpace(externalSourceID)
	if trimmed == "" {
		return false, nil
	}
	var exists bool
	if err := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM jellyfin_exclusions WHERE external_source_id = ?)`, trimmed).Scan(&exists); err != nil {
		return false, fmt.Errorf("check jellyfin exclusion: %w", err)
	}
	return exists, nil
}

// List returns all ignored Jellyfin items ordered newest first.
func (r *JellyfinExclusionRepository) List(ctx context.Context) ([]model.JellyfinExclusion, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, external_source_id, title_name, title_type, tmdb_id, imdb_id, created_at
		FROM jellyfin_exclusions
		ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, fmt.Errorf("list jellyfin exclusions: %w", err)
	}
	defer rows.Close()

	var items []model.JellyfinExclusion
	for rows.Next() {
		var item model.JellyfinExclusion
		if err := rows.Scan(&item.ID, &item.ExternalSourceID, &item.TitleName, &item.TitleType, &item.TMDBID, &item.IMDBID, &item.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan jellyfin exclusion: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate jellyfin exclusions: %w", err)
	}
	return items, nil
}
