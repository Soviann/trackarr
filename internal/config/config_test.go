package config_test

import (
	"strings"
	"testing"

	"github.com/Soviann/trackarr/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const validSecret = "a-secret-with-at-least-32-characters"

func TestLoad_Defaults(t *testing.T) {
	t.Setenv("GOOGLE_CLIENT_ID", "test-client-id")
	t.Setenv("GOOGLE_ALLOWED_EMAIL", "test@example.com")
	t.Setenv("JWT_SECRET", validSecret)
	t.Setenv("JELLYFIN_WEBHOOK_SECRET", "test-jellyfin-secret")
	t.Setenv("DATA_DIR", "")
	t.Setenv("DISABLE_BACKGROUND_TASKS", "false")

	cfg, err := config.Load()
	require.NoError(t, err)

	assert.Equal(t, "test-client-id", cfg.GoogleClientID)
	assert.Equal(t, "test@example.com", cfg.GoogleAllowedEmail)
	assert.Equal(t, "test-jellyfin-secret", cfg.JellyfinWebhookSecret)
	assert.Equal(t, ":8080", cfg.ListenAddr)
	assert.Equal(t, "/data", cfg.DataDir)
	assert.False(t, cfg.DisableBackgroundTasks)
}

func TestLoad_DisableBackgroundTasks(t *testing.T) {
	t.Setenv("GOOGLE_CLIENT_ID", "test-client-id")
	t.Setenv("GOOGLE_ALLOWED_EMAIL", "test@example.com")
	t.Setenv("JWT_SECRET", validSecret)
	t.Setenv("JELLYFIN_WEBHOOK_SECRET", "test-jellyfin-secret")
	t.Setenv("DISABLE_BACKGROUND_TASKS", "true")

	cfg, err := config.Load()
	require.NoError(t, err)

	assert.True(t, cfg.DisableBackgroundTasks)
}

func TestLoad_MissingRequired(t *testing.T) {
	// If one of Google Client ID or Google Allowed Email is set without the other, it must error
	t.Setenv("GOOGLE_CLIENT_ID", "test-client-id")
	t.Setenv("GOOGLE_ALLOWED_EMAIL", "")
	t.Setenv("JWT_SECRET", "")

	_, err := config.Load()
	assert.Error(t, err)
}

func TestLoad_DefaultJWTSecretRejected(t *testing.T) {
	t.Setenv("GOOGLE_CLIENT_ID", "client-id")
	t.Setenv("GOOGLE_ALLOWED_EMAIL", "test@example.com")
	t.Setenv("JWT_SECRET", "dev-secret-change-me")
	t.Setenv("JELLYFIN_WEBHOOK_SECRET", "test-jellyfin-secret")

	_, err := config.Load()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "JWT_SECRET")
}

func TestLoad_JWTSecretTooShortRejected(t *testing.T) {
	t.Setenv("GOOGLE_CLIENT_ID", "test-client-id")
	t.Setenv("GOOGLE_ALLOWED_EMAIL", "test@example.com")
	t.Setenv("JWT_SECRET", "short")
	t.Setenv("JELLYFIN_WEBHOOK_SECRET", "test-jellyfin-secret")

	_, err := config.Load()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "32 characters")
}

func TestLoad_JWTSecretMinLengthAccepted(t *testing.T) {
	// Exactly 32 characters — boundary case.
	secret := strings.Repeat("x", 32)
	t.Setenv("GOOGLE_CLIENT_ID", "test-client-id")
	t.Setenv("GOOGLE_ALLOWED_EMAIL", "test@example.com")
	t.Setenv("JWT_SECRET", secret)
	t.Setenv("JELLYFIN_WEBHOOK_SECRET", "test-jellyfin-secret")

	cfg, err := config.Load()
	require.NoError(t, err)
	assert.Equal(t, secret, cfg.JWTSecret)
}

// JELLYFIN_WEBHOOK_SECRET is mandatory in production (COOKIE_SECURE=true).
func TestLoad_JellyfinWebhookSecretRequiredInProd(t *testing.T) {
	t.Setenv("GOOGLE_CLIENT_ID", "test-client-id")
	t.Setenv("GOOGLE_ALLOWED_EMAIL", "test@example.com")
	t.Setenv("JWT_SECRET", validSecret)
	t.Setenv("COOKIE_SECURE", "true")
	t.Setenv("JELLYFIN_WEBHOOK_SECRET", "")
	t.Setenv("WEBHOOK_SECRET", "")

	_, err := config.Load()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "webhook secret")
}

// In local dev (COOKIE_SECURE=false), JELLYFIN_WEBHOOK_SECRET is optional.
func TestLoad_JellyfinWebhookSecretOptionalInDev(t *testing.T) {
	t.Setenv("GOOGLE_CLIENT_ID", "dev")
	t.Setenv("GOOGLE_ALLOWED_EMAIL", "test@example.com")
	t.Setenv("JWT_SECRET", validSecret)
	t.Setenv("COOKIE_SECURE", "false")
	t.Setenv("JELLYFIN_WEBHOOK_SECRET", "")
	t.Setenv("WEBHOOK_SECRET", "")

	cfg, err := config.Load()
	require.NoError(t, err)
	assert.Empty(t, cfg.JellyfinWebhookSecret)
}

func TestLoad_TrustedProxy(t *testing.T) {
	t.Run("disabled by default", func(t *testing.T) {
		t.Setenv("TRUSTED_PROXY_HEADER", "")
		t.Setenv("TRUSTED_PROXY_CIDRS", "")
		t.Setenv("TRUSTED_PROXY_ALLOWED_EMAILS", "")
		t.Setenv("TRUSTED_PROXY_LOGOUT_URL", "")
		t.Setenv("GOOGLE_CLIENT_ID", "")
		t.Setenv("GOOGLE_ALLOWED_EMAIL", "")

		cfg, err := config.Load()
		require.NoError(t, err)
		assert.Empty(t, cfg.TrustedProxyHeader)
		assert.Empty(t, cfg.TrustedProxyCIDRs)
		assert.Empty(t, cfg.TrustedProxyAllowedEmails)
		assert.Empty(t, cfg.TrustedProxyLogoutURL)
	})

	t.Run("nominal configuration without Google OAuth", func(t *testing.T) {
		t.Setenv("GOOGLE_CLIENT_ID", "")
		t.Setenv("GOOGLE_ALLOWED_EMAIL", "")
		t.Setenv("TRUSTED_PROXY_HEADER", "X-Auth-Request-Email")
		t.Setenv("TRUSTED_PROXY_CIDRS", "172.18.0.0/24, 10.20.0.0/16")
		t.Setenv("TRUSTED_PROXY_ALLOWED_EMAILS", "owner@example.com, second@example.com")
		t.Setenv("TRUSTED_PROXY_LOGOUT_URL", "https://auth.example.com/oauth2/sign_out")

		cfg, err := config.Load()
		require.NoError(t, err)
		assert.Equal(t, "X-Auth-Request-Email", cfg.TrustedProxyHeader)
		assert.Len(t, cfg.TrustedProxyCIDRs, 2)
		assert.Equal(t, []string{"owner@example.com", "second@example.com"}, cfg.TrustedProxyAllowedEmails)
		assert.Equal(t, "https://auth.example.com/oauth2/sign_out", cfg.TrustedProxyLogoutURL)
	})

	t.Run("boundary relative logout URL and empty logout URL", func(t *testing.T) {
		t.Setenv("GOOGLE_CLIENT_ID", "")
		t.Setenv("GOOGLE_ALLOWED_EMAIL", "")
		t.Setenv("TRUSTED_PROXY_HEADER", "Remote-Email")
		t.Setenv("TRUSTED_PROXY_CIDRS", "10.20.0.1/32")
		t.Setenv("TRUSTED_PROXY_ALLOWED_EMAILS", "owner@example.com")
		t.Setenv("TRUSTED_PROXY_LOGOUT_URL", "/oauth2/sign_out")

		cfg, err := config.Load()
		require.NoError(t, err)
		assert.Equal(t, "/oauth2/sign_out", cfg.TrustedProxyLogoutURL)
	})

	errorCases := []struct {
		name      string
		header    string
		cidrs     string
		emails    string
		logoutURL string
		wantErr   string
	}{
		{
			name:    "header without cidrs fails closed",
			header:  "X-Auth-Request-Email",
			cidrs:   "",
			emails:  "owner@example.com",
			wantErr: "TRUSTED_PROXY_CIDRS",
		},
		{
			name:    "invalid cidr rejected",
			header:  "X-Auth-Request-Email",
			cidrs:   "172.18.0.1",
			emails:  "owner@example.com",
			wantErr: "invalid TRUSTED_PROXY_CIDRS",
		},
		{
			name:    "wildcard 0.0.0.0/0 rejected",
			header:  "X-Auth-Request-Email",
			cidrs:   "0.0.0.0/0",
			emails:  "owner@example.com",
			wantErr: "wildcard /0",
		},
		{
			name:    "wildcard ::/0 rejected",
			header:  "X-Auth-Request-Email",
			cidrs:   "::/0",
			emails:  "owner@example.com",
			wantErr: "wildcard /0",
		},
		{
			name:    "header without allowed emails fails closed",
			header:  "X-Auth-Request-Email",
			cidrs:   "172.18.0.0/24",
			emails:  "",
			wantErr: "TRUSTED_PROXY_ALLOWED_EMAILS",
		},
		{
			name:      "javascript logout URL rejected",
			header:    "X-Auth-Request-Email",
			cidrs:     "172.18.0.0/24",
			emails:    "owner@example.com",
			logoutURL: "javascript:alert(1)",
			wantErr:   "TRUSTED_PROXY_LOGOUT_URL",
		},
		{
			name:      "protocol-relative logout URL rejected",
			header:    "X-Auth-Request-Email",
			cidrs:     "172.18.0.0/24",
			emails:    "owner@example.com",
			logoutURL: "//evil.example.com/logout",
			wantErr:   "TRUSTED_PROXY_LOGOUT_URL",
		},
		{
			name:      "backslash relative logout URL rejected",
			header:    "X-Auth-Request-Email",
			cidrs:     "172.18.0.0/24",
			emails:    "owner@example.com",
			logoutURL: `/\evil.example.com/logout`,
			wantErr:   "TRUSTED_PROXY_LOGOUT_URL",
		},
	}

	for _, tc := range errorCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GOOGLE_CLIENT_ID", "")
			t.Setenv("GOOGLE_ALLOWED_EMAIL", "")
			t.Setenv("TRUSTED_PROXY_HEADER", tc.header)
			t.Setenv("TRUSTED_PROXY_CIDRS", tc.cidrs)
			t.Setenv("TRUSTED_PROXY_ALLOWED_EMAILS", tc.emails)
			t.Setenv("TRUSTED_PROXY_LOGOUT_URL", tc.logoutURL)

			_, err := config.Load()
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}
