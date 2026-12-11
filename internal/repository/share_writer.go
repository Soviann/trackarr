package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/Soviann/trackarr/internal/model"
)

// ShareWriter performs transactional write operations on title_shares.
type ShareWriter struct {
	tx *sql.Tx
}

// NewShareWriter creates a new ShareWriter bound to an active transaction.
func NewShareWriter(tx *sql.Tx) *ShareWriter {
	return &ShareWriter{tx: tx}
}

// Create inserts a new title share record.
func (w *ShareWriter) Create(ctx context.Context, titleID int64, token, tokenHash, tokenPrefix string) (*model.TitleShare, error) {
	res, err := w.tx.ExecContext(ctx,
		`INSERT INTO title_shares (title_id, token, token_hash, token_prefix) VALUES (?, ?, ?, ?)`,
		titleID, token, tokenHash, tokenPrefix,
	)
	if err != nil {
		return nil, fmt.Errorf("create title share: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("get title share last insert id: %w", err)
	}
	return &model.TitleShare{
		ID:          id,
		TitleID:     titleID,
		Token:       token,
		TokenHash:   tokenHash,
		TokenPrefix: tokenPrefix,
		CreatedAt:   time.Now().UTC(),
	}, nil
}

// RevokeByID revokes an active share by its primary ID.
func (w *ShareWriter) RevokeByID(ctx context.Context, id int64) error {
	res, err := w.tx.ExecContext(ctx,
		`UPDATE title_shares SET revoked_at = CURRENT_TIMESTAMP WHERE id = ? AND revoked_at IS NULL`,
		id,
	)
	if err != nil {
		return fmt.Errorf("revoke title share by id: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected revoke title share: %w", err)
	}
	if rows == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// RevokeByTitleID revokes all active shares for a given title ID and returns the number revoked.
func (w *ShareWriter) RevokeByTitleID(ctx context.Context, titleID int64) (int64, error) {
	res, err := w.tx.ExecContext(ctx,
		`UPDATE title_shares SET revoked_at = CURRENT_TIMESTAMP WHERE title_id = ? AND revoked_at IS NULL`,
		titleID,
	)
	if err != nil {
		return 0, fmt.Errorf("revoke title shares by title id: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("rows affected revoke title shares: %w", err)
	}
	return rows, nil
}
