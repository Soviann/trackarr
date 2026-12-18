package repository

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
)

type WebAuthnRepository struct {
	db database.DBTX
}

func NewWebAuthnRepository(db database.DBTX) *WebAuthnRepository {
	return &WebAuthnRepository{db: db}
}

func (r *WebAuthnRepository) List(ctx context.Context) ([]model.WebAuthnCredential, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, label, credential_id, public_key, sign_count, transports, aaguid, backup_eligible, backup_state, created_at, last_used_at
		 FROM webauthn_credentials
		 ORDER BY created_at DESC, id DESC`,
	)
	if err != nil {
		return nil, fmt.Errorf("list webauthn credentials: %w", err)
	}
	defer rows.Close()

	var creds []model.WebAuthnCredential
	for rows.Next() {
		var c model.WebAuthnCredential
		var eligible, state int
		if err := rows.Scan(
			&c.ID, &c.Label, &c.CredentialID, &c.PublicKey, &c.SignCount,
			&c.Transports, &c.AAGUID, &eligible, &state, &c.CreatedAt, &c.LastUsedAt,
		); err != nil {
			return nil, fmt.Errorf("scan webauthn credential: %w", err)
		}
		c.BackupEligible = eligible != 0
		c.BackupState = state != 0
		creds = append(creds, c)
	}
	if creds == nil {
		creds = []model.WebAuthnCredential{}
	}
	return creds, rows.Err()
}

func (r *WebAuthnRepository) HasAny(ctx context.Context) (bool, error) {
	var exists bool
	if err := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM webauthn_credentials)`).Scan(&exists); err != nil {
		return false, fmt.Errorf("check webauthn credentials: %w", err)
	}
	return exists, nil
}

type WebAuthnWriter struct {
	tx *sql.Tx
}

func NewWebAuthnWriter(tx *sql.Tx) *WebAuthnWriter {
	return &WebAuthnWriter{tx: tx}
}

func (w *WebAuthnWriter) Create(ctx context.Context, c model.WebAuthnCredential) (int64, error) {
	eligible := 0
	if c.BackupEligible {
		eligible = 1
	}
	state := 0
	if c.BackupState {
		state = 1
	}
	res, err := w.tx.ExecContext(ctx,
		`INSERT INTO webauthn_credentials (label, credential_id, public_key, sign_count, transports, aaguid, backup_eligible, backup_state)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		c.Label, c.CredentialID, c.PublicKey, c.SignCount, c.Transports, c.AAGUID, eligible, state,
	)
	if err != nil {
		return 0, fmt.Errorf("insert webauthn credential: %w", err)
	}
	return res.LastInsertId()
}

func (w *WebAuthnWriter) UpdateSignCount(ctx context.Context, credentialID []byte, signCount uint32) error {
	if _, err := w.tx.ExecContext(ctx,
		`UPDATE webauthn_credentials SET sign_count = ?, last_used_at = CURRENT_TIMESTAMP WHERE credential_id = ?`,
		signCount, credentialID,
	); err != nil {
		return fmt.Errorf("update webauthn sign count: %w", err)
	}
	return nil
}

func (w *WebAuthnWriter) Delete(ctx context.Context, id int64) (bool, error) {
	res, err := w.tx.ExecContext(ctx, `DELETE FROM webauthn_credentials WHERE id = ?`, id)
	if err != nil {
		return false, fmt.Errorf("delete webauthn credential: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}
