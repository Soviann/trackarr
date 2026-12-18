package handler

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/handler/httputil"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

const passkeyChallengeTTL = 2 * time.Minute

type passkeySessionEntry struct {
	data      *webauthn.SessionData
	expiresAt time.Time
}

type PasskeyHandler struct {
	auth      *AuthHandler
	writeDB   *sql.DB
	repo      *repository.WebAuthnRepository
	settings  *repository.SettingRepository
	publicURL string
	staticWA  *webauthn.WebAuthn

	mu       sync.Mutex
	sessions map[string]passkeySessionEntry
}

func NewPasskeyHandler(auth *AuthHandler, writeDB *sql.DB, repo *repository.WebAuthnRepository, settings *repository.SettingRepository, publicURL string) *PasskeyHandler {
	cleanURL := strings.TrimRight(strings.TrimSpace(publicURL), "/")
	var staticWA *webauthn.WebAuthn
	if cleanURL != "" {
		staticWA, _ = buildWebAuthn(cleanURL)
	}
	return &PasskeyHandler{
		auth:      auth,
		writeDB:   writeDB,
		repo:      repo,
		settings:  settings,
		publicURL: cleanURL,
		staticWA:  staticWA,
		sessions:  make(map[string]passkeySessionEntry),
	}
}

type trackarrWebAuthnUser struct {
	username string
	creds    []webauthn.Credential
}

func (u *trackarrWebAuthnUser) WebAuthnID() []byte                         { return []byte("trackarr-admin") }
func (u *trackarrWebAuthnUser) WebAuthnName() string                       { return u.username }
func (u *trackarrWebAuthnUser) WebAuthnDisplayName() string                { return "Trackarr Admin" }
func (u *trackarrWebAuthnUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

func (h *PasskeyHandler) loadUser(ctx context.Context) (*trackarrWebAuthnUser, error) {
	username := h.settings.AdminUsername()
	rows, err := h.repo.List(ctx)
	if err != nil {
		return nil, err
	}
	creds := make([]webauthn.Credential, 0, len(rows))
	for _, r := range rows {
		var transports []protocol.AuthenticatorTransport
		_ = json.Unmarshal([]byte(r.Transports), &transports)
		creds = append(creds, webauthn.Credential{
			ID:        r.CredentialID,
			PublicKey: r.PublicKey,
			Transport: transports,
			Flags: webauthn.CredentialFlags{
				BackupEligible: r.BackupEligible,
				BackupState:    r.BackupState,
			},
			Authenticator: webauthn.Authenticator{
				AAGUID:    r.AAGUID,
				SignCount: r.SignCount,
			},
		})
	}
	return &trackarrWebAuthnUser{username: username, creds: creds}, nil
}

func buildWebAuthn(origin string) (*webauthn.WebAuthn, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" {
		return nil, fmt.Errorf("invalid WebAuthn origin %q", origin)
	}
	return webauthn.New(&webauthn.Config{
		RPDisplayName: "Trackarr",
		RPID:          u.Hostname(),
		RPOrigins:     []string{origin},
	})
}

func (h *PasskeyHandler) newWebAuthn(r *http.Request) (*webauthn.WebAuthn, error) {
	if h.staticWA != nil {
		return h.staticWA, nil
	}
	origin := h.publicURL
	if origin == "" {
		if reqOrigin := strings.TrimRight(strings.TrimSpace(r.Header.Get("Origin")), "/"); reqOrigin != "" {
			origin = reqOrigin
		} else {
			scheme := "http"
			if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
				scheme = "https"
			}
			host := r.Header.Get("X-Forwarded-Host")
			if host == "" {
				host = r.Host
			}
			origin = scheme + "://" + host
		}
	}
	return buildWebAuthn(origin)
}

func (h *PasskeyHandler) prepareCeremony(r *http.Request) (*webauthn.WebAuthn, *trackarrWebAuthnUser, error) {
	if err := h.auth.rejectIfProxyAuth(); err != nil {
		return nil, nil, err
	}
	wa, err := h.newWebAuthn(r)
	if err != nil {
		return nil, nil, httputil.BadRequest(err.Error())
	}
	user, err := h.loadUser(r.Context())
	if err != nil {
		return nil, nil, httputil.InternalError("load passkey user", err)
	}
	return wa, user, nil
}

func (h *PasskeyHandler) respondWithChallenge(w http.ResponseWriter, opts any, session *webauthn.SessionData) error {
	challengeID, err := h.saveSession(session)
	if err != nil {
		return httputil.InternalError("save passkey challenge", err)
	}
	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"challenge_id": challengeID,
		"options":      opts,
	})
	return nil
}

func (h *PasskeyHandler) saveSession(data *webauthn.SessionData) (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	id := base64.RawURLEncoding.EncodeToString(b)

	now := time.Now()
	h.mu.Lock()
	for k, v := range h.sessions {
		if now.After(v.expiresAt) {
			delete(h.sessions, k)
		}
	}
	h.sessions[id] = passkeySessionEntry{
		data:      data,
		expiresAt: now.Add(passkeyChallengeTTL),
	}
	h.mu.Unlock()
	return id, nil
}

func (h *PasskeyHandler) consumeSession(id string) (*webauthn.SessionData, bool) {
	if id == "" {
		return nil, false
	}
	now := time.Now()
	h.mu.Lock()
	defer h.mu.Unlock()
	entry, ok := h.sessions[id]
	if ok {
		delete(h.sessions, id)
	}
	if !ok || now.After(entry.expiresAt) {
		return nil, false
	}
	return entry.data, true
}

// List returns all registered passkeys (without raw public key bytes).
func (h *PasskeyHandler) List(w http.ResponseWriter, r *http.Request) error {
	if err := h.auth.rejectIfProxyAuth(); err != nil {
		return err
	}
	creds, err := h.repo.List(r.Context())
	if err != nil {
		return httputil.InternalError("list passkeys", err)
	}
	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"passkeys": creds,
	})
	return nil
}

// Delete removes a registered passkey by ID.
func (h *PasskeyHandler) Delete(w http.ResponseWriter, r *http.Request) error {
	if err := h.auth.rejectIfProxyAuth(); err != nil {
		return err
	}
	id, err := httputil.ParseIDParam(r, "id")
	if err != nil {
		return httputil.BadRequest("Invalid passkey ID")
	}
	var deleted bool
	if err := database.WithTxContext(r.Context(), h.writeDB, func(tx *sql.Tx) error {
		var txErr error
		deleted, txErr = repository.NewWebAuthnWriter(tx).Delete(r.Context(), id)
		return txErr
	}); err != nil {
		return httputil.InternalError("delete passkey", err)
	}
	if !deleted {
		return httputil.NotFound("Passkey not found")
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// RegisterBegin starts WebAuthn passkey registration for the authenticated admin.
func (h *PasskeyHandler) RegisterBegin(w http.ResponseWriter, r *http.Request) error {
	wa, user, err := h.prepareCeremony(r)
	if err != nil {
		return err
	}

	opts, session, err := wa.BeginRegistration(user)
	if err != nil {
		return httputil.InternalError("begin passkey registration", err)
	}
	return h.respondWithChallenge(w, opts, session)
}

// RegisterFinish completes WebAuthn passkey registration and stores the credential.
func (h *PasskeyHandler) RegisterFinish(w http.ResponseWriter, r *http.Request) error {
	wa, user, err := h.prepareCeremony(r)
	if err != nil {
		return err
	}
	session, ok := h.consumeSession(r.URL.Query().Get("challenge_id"))
	if !ok {
		return httputil.BadRequest("Passkey registration challenge expired or invalid")
	}

	cred, err := wa.FinishRegistration(user, *session, r)
	if err != nil {
		return httputil.BadRequest("Passkey registration failed: " + err.Error())
	}

	label := strings.TrimSpace(r.URL.Query().Get("label"))
	if label == "" {
		label = strings.TrimSpace(r.Header.Get("X-Passkey-Label"))
	}
	if label == "" {
		label = "Passkey " + time.Now().Format("2006-01-02")
	}
	if len(label) > 64 {
		label = label[:64]
	}

	transportsJSON, _ := json.Marshal(cred.Transport)
	var insertedID int64
	if err := database.WithTxContext(r.Context(), h.writeDB, func(tx *sql.Tx) error {
		var txErr error
		insertedID, txErr = repository.NewWebAuthnWriter(tx).Create(r.Context(), model.WebAuthnCredential{
			Label:          label,
			CredentialID:   cred.ID,
			PublicKey:      cred.PublicKey,
			SignCount:      cred.Authenticator.SignCount,
			Transports:     string(transportsJSON),
			AAGUID:         cred.Authenticator.AAGUID,
			BackupEligible: cred.Flags.BackupEligible,
			BackupState:    cred.Flags.BackupState,
		})
		return txErr
	}); err != nil {
		return httputil.InternalError("store passkey credential", err)
	}

	httputil.WriteJSON(w, http.StatusCreated, map[string]any{
		"id":    insertedID,
		"label": label,
	})
	return nil
}

// LoginBegin starts WebAuthn passkey authentication.
func (h *PasskeyHandler) LoginBegin(w http.ResponseWriter, r *http.Request) error {
	wa, user, err := h.prepareCeremony(r)
	if err != nil {
		return err
	}
	if len(user.creds) == 0 {
		return httputil.BadRequest("No passkeys registered")
	}

	opts, session, err := wa.BeginLogin(user)
	if err != nil {
		return httputil.InternalError("begin passkey login", err)
	}
	return h.respondWithChallenge(w, opts, session)
}

// LoginFinish completes WebAuthn passkey authentication and issues a session JWT cookie.
func (h *PasskeyHandler) LoginFinish(w http.ResponseWriter, r *http.Request) error {
	wa, user, err := h.prepareCeremony(r)
	if err != nil {
		return err
	}
	session, ok := h.consumeSession(r.URL.Query().Get("challenge_id"))
	if !ok {
		return httputil.BadRequest("Passkey login challenge expired or invalid")
	}

	cred, err := wa.FinishLogin(user, *session, r)
	if err != nil {
		return httputil.NewAPIError(http.StatusUnauthorized, "Passkey verification failed")
	}

	if err := database.WithTxContext(r.Context(), h.writeDB, func(tx *sql.Tx) error {
		return repository.NewWebAuthnWriter(tx).UpdateSignCount(r.Context(), cred.ID, cred.Authenticator.SignCount)
	}); err != nil {
		return httputil.InternalError("update passkey sign count", err)
	}

	if err := h.auth.issueAuthCookie(w, user.username); err != nil {
		return err
	}
	httputil.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	return nil
}
