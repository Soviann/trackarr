package repository

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
)

// ShareRepository performs read operations on title_shares.
type ShareRepository struct {
	db database.DBTX
}

// NewShareRepository creates a new ShareRepository.
func NewShareRepository(db database.DBTX) *ShareRepository {
	return &ShareRepository{db: db}
}

// GetActiveByTokenHash retrieves an active (non-revoked) share by its SHA-256 token hash.
func (r *ShareRepository) GetActiveByTokenHash(ctx context.Context, tokenHash string) (*model.TitleShare, error) {
	var s model.TitleShare
	var revokedAt sql.NullTime
	err := r.db.QueryRowContext(ctx,
		`SELECT id, title_id, token, token_hash, token_prefix, created_at, revoked_at
		 FROM title_shares
		 WHERE token_hash = ? AND revoked_at IS NULL`,
		tokenHash,
	).Scan(&s.ID, &s.TitleID, &s.Token, &s.TokenHash, &s.TokenPrefix, &s.CreatedAt, &revokedAt)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("get active share by token hash: %w", err)
	}
	if revokedAt.Valid {
		s.RevokedAt = &revokedAt.Time
	}
	return &s, nil
}

// GetActiveByTitleID retrieves the active (non-revoked) share for a title, if any.
func (r *ShareRepository) GetActiveByTitleID(ctx context.Context, titleID int64) (*model.TitleShare, error) {
	var s model.TitleShare
	var revokedAt sql.NullTime
	err := r.db.QueryRowContext(ctx,
		`SELECT id, title_id, token, token_hash, token_prefix, created_at, revoked_at
		 FROM title_shares
		 WHERE title_id = ? AND revoked_at IS NULL
		 ORDER BY created_at DESC, id DESC
		 LIMIT 1`,
		titleID,
	).Scan(&s.ID, &s.TitleID, &s.Token, &s.TokenHash, &s.TokenPrefix, &s.CreatedAt, &revokedAt)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("get active share by title id: %w", err)
	}
	if revokedAt.Valid {
		s.RevokedAt = &revokedAt.Time
	}
	return &s, nil
}

// ListActiveWithTitle returns all active (non-revoked) shares joined with title metadata.
func (r *ShareRepository) ListActiveWithTitle(ctx context.Context) ([]*model.TitleShareWithTitle, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT s.id, s.title_id,
		        COALESCE(
		            (SELECT tn.name FROM title_names tn WHERE tn.title_id = t.id ORDER BY tn.is_primary DESC, tn.id ASC LIMIT 1),
		            t.original_title,
		            ''
		        ) AS title_name,
		        t.type, t.is_anime, t.year, t.cover_url,
		        s.token_prefix, s.token, s.created_at
		 FROM title_shares s
		 INNER JOIN titles t ON t.id = s.title_id
		 WHERE s.revoked_at IS NULL
		 ORDER BY s.created_at DESC, s.id DESC`,
	)
	if err != nil {
		return nil, fmt.Errorf("list active shares: %w", err)
	}
	defer rows.Close()

	var shares []*model.TitleShareWithTitle
	for rows.Next() {
		var item model.TitleShareWithTitle
		var token string
		var coverURL sql.NullString
		if err := rows.Scan(
			&item.ID, &item.TitleID, &item.TitleName,
			&item.TitleType, &item.IsAnime, &item.Year, &coverURL,
			&item.TokenPrefix, &token, &item.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan active share: %w", err)
		}
		if coverURL.Valid {
			item.CoverURL = &coverURL.String
		}
		if token != "" {
			item.ShareURL = "/s/" + token
		}
		shares = append(shares, &item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate active shares: %w", err)
	}
	return shares, nil
}
