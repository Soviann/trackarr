package model

import "time"

type WebAuthnCredential struct {
	ID             int64      `json:"id"`
	Label          string     `json:"label"`
	CredentialID   []byte     `json:"-"`
	PublicKey      []byte     `json:"-"`
	SignCount      uint32     `json:"sign_count"`
	Transports     string     `json:"transports"`
	AAGUID         []byte     `json:"-"`
	BackupEligible bool       `json:"backup_eligible"`
	BackupState    bool       `json:"backup_state"`
	CreatedAt      time.Time  `json:"created_at"`
	LastUsedAt     *time.Time `json:"last_used_at,omitempty"`
}
