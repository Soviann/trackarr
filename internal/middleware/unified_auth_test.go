package middleware_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/middleware"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUnifiedAuth(t *testing.T) {
	writeDB, _, err := database.Open(":memory:")
	require.NoError(t, err)
	defer writeDB.Close()
	require.NoError(t, database.Migrate(writeDB))

	readRepo := repository.NewAPIKeyRepository(writeDB)
	apiKeySvc := service.NewAPIKeyService(writeDB, readRepo)
	jwtSecret := "test-secret"
	ctx := context.Background()

	// Create test API key
	key, rawToken, err := apiKeySvc.CreateKey(ctx, "Test Key", []string{model.ScopeLibraryRead, model.ScopeLibraryWrite})
	require.NoError(t, err)
	require.NotNil(t, key)

	// Handler under test requiring library:read
	handler := middleware.UnifiedAuth(jwtSecret, apiKeySvc)(
		middleware.RequireScope(model.ScopeLibraryRead)(
			http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("ok"))
			}),
		),
	)

	// 1. Nominal: Bearer token auth
	{
		req := httptest.NewRequest("GET", "/api/titles", nil)
		req.Header.Set("Authorization", "Bearer "+rawToken)
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusOK, rr.Code)
		assert.Equal(t, "120", rr.Header().Get("RateLimit-Limit"))
		assert.NotEmpty(t, rr.Header().Get("RateLimit-Remaining"))
	}

	// Nominal: X-Api-Key header
	{
		req := httptest.NewRequest("GET", "/api/titles", nil)
		req.Header.Set("X-Api-Key", rawToken)
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusOK, rr.Code)
	}

	// Nominal: Cookie JWT auth
	{
		claims := jwt.MapClaims{"email": "admin@example.com"}
		token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
		signed, err := token.SignedString([]byte(jwtSecret))
		require.NoError(t, err)

		req := httptest.NewRequest("GET", "/api/titles", nil)
		req.AddCookie(&http.Cookie{Name: "token", Value: signed})
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusOK, rr.Code)
	}

	// 2. Boundary: Insufficient Scope
	{
		deleteHandler := middleware.UnifiedAuth(jwtSecret, apiKeySvc)(
			middleware.RequireScope(model.ScopeLibraryDelete)(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusOK)
				}),
			),
		)

		req := httptest.NewRequest("DELETE", "/api/titles/1", nil)
		req.Header.Set("Authorization", "Bearer "+rawToken)
		rr := httptest.NewRecorder()
		deleteHandler.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusForbidden, rr.Code)
		assert.Contains(t, rr.Body.String(), "insufficient_scope")
		assert.Contains(t, rr.Body.String(), "library:delete")
	}

	// 3. Error: Unauthorized (no credentials, invalid token, revoked token)
	{
		// No credentials
		req := httptest.NewRequest("GET", "/api/titles", nil)
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusUnauthorized, rr.Code)
		assert.Contains(t, rr.Header().Get("WWW-Authenticate"), "invalid_token")

		// Invalid token regex in X-Api-Key
		req2 := httptest.NewRequest("GET", "/api/titles", nil)
		req2.Header.Set("X-Api-Key", "invalid_token_format")
		rr2 := httptest.NewRecorder()
		handler.ServeHTTP(rr2, req2)
		assert.Equal(t, http.StatusUnauthorized, rr2.Code)

		// Authorization header with non-matching format should fallback to cookie (and 401 if no cookie)
		req3 := httptest.NewRequest("GET", "/api/titles", nil)
		req3.Header.Set("Authorization", "Bearer not_a_real_token")
		rr3 := httptest.NewRecorder()
		handler.ServeHTTP(rr3, req3)
		assert.Equal(t, http.StatusUnauthorized, rr3.Code)

		// Revoked key
		err := apiKeySvc.RevokeKey(ctx, key.ID)
		require.NoError(t, err)

		req4 := httptest.NewRequest("GET", "/api/titles", nil)
		req4.Header.Set("Authorization", "Bearer "+rawToken)
		rr4 := httptest.NewRecorder()
		handler.ServeHTTP(rr4, req4)
		assert.Equal(t, http.StatusUnauthorized, rr4.Code)
	}
}

func TestUnifiedAuth_TrustedProxyAndAPIKeyPrecedence(t *testing.T) {
	writeDB, _, err := database.Open(":memory:")
	require.NoError(t, err)
	defer writeDB.Close()
	require.NoError(t, database.Migrate(writeDB))

	readRepo := repository.NewAPIKeyRepository(writeDB)
	apiKeySvc := service.NewAPIKeyService(writeDB, readRepo)
	jwtSecret := "test-secret"
	ctx := context.Background()

	_, readOnlyToken, err := apiKeySvc.CreateKey(ctx, "Read Key", []string{model.ScopeLibraryRead})
	require.NoError(t, err)

	_, cidr, err := net.ParseCIDR("172.18.0.0/24")
	require.NoError(t, err)
	proxyCfg := middleware.TrustedProxyConfig{
		Header:        "X-Auth-Request-Email",
		CIDRs:         []net.IPNet{*cidr},
		AllowedEmails: []string{"owner@example.com"},
	}

	wrap := func(scope string) http.Handler {
		return middleware.CaptureRawRemoteIP(
			chimw.RealIP( //nolint:staticcheck // Intentionally testing RealIP spoofing resilience
				middleware.UnifiedAuth(jwtSecret, apiKeySvc, proxyCfg)(
					middleware.RequireScope(scope)(
						http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
							authType, _ := r.Context().Value(middleware.AuthTypeContextKey).(string)
							email, _ := r.Context().Value(middleware.EmailKey).(string)
							w.Header().Set("X-Test-AuthType", authType)
							w.Header().Set("X-Test-Email", email)
							w.WriteHeader(http.StatusOK)
						}),
					),
				),
			),
		)
	}

	readHandler := wrap(model.ScopeLibraryRead)
	writeHandler := wrap(model.ScopeLibraryWrite)

	// 1. Nominal: Trusted proxy sets AuthType="session" and EmailKey, passing RequireScope
	{
		req := httptest.NewRequest(http.MethodPost, "/api/titles", nil)
		req.RemoteAddr = "172.18.0.10:12345"
		req.Header.Set("X-Auth-Request-Email", "owner@example.com")
		rr := httptest.NewRecorder()
		writeHandler.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusOK, rr.Code)
		assert.Equal(t, "session", rr.Header().Get("X-Test-AuthType"))
		assert.Equal(t, "owner@example.com", rr.Header().Get("X-Test-Email"))
	}

	// 2. API key takes precedence over proxy headers (scope enforcement still applies)
	{
		req := httptest.NewRequest(http.MethodPost, "/api/titles", nil)
		req.RemoteAddr = "172.18.0.10:12345"
		req.Header.Set("X-Api-Key", readOnlyToken)
		req.Header.Set("X-Auth-Request-Email", "owner@example.com")
		rr := httptest.NewRecorder()
		writeHandler.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusForbidden, rr.Code)
		assert.Contains(t, rr.Body.String(), "insufficient_scope")

		reqRead := httptest.NewRequest(http.MethodGet, "/api/titles", nil)
		reqRead.RemoteAddr = "172.18.0.10:12345"
		reqRead.Header.Set("Authorization", "Bearer "+readOnlyToken)
		rrRead := httptest.NewRecorder()
		readHandler.ServeHTTP(rrRead, reqRead)
		assert.Equal(t, http.StatusOK, rrRead.Code)
		assert.Equal(t, "api_key", rrRead.Header().Get("X-Test-AuthType"))
	}

	// 3. Error: Spoofed X-Forwarded-For + header from untrusted peer rejected with 401
	{
		req := httptest.NewRequest(http.MethodGet, "/api/titles", nil)
		req.RemoteAddr = "198.51.100.22:9999"
		req.Header.Set("X-Forwarded-For", "172.18.0.10")
		req.Header.Set("X-Auth-Request-Email", "owner@example.com")
		rr := httptest.NewRecorder()
		readHandler.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusUnauthorized, rr.Code)
	}

	// 4. Error: Unauthorized email from trusted proxy returns 403 even if stale cookie exists
	{
		claims := jwt.MapClaims{"email": "owner@example.com"}
		tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
		signed, err := tok.SignedString([]byte(jwtSecret))
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodGet, "/api/titles", nil)
		req.RemoteAddr = "172.18.0.10:12345"
		req.Header.Set("X-Auth-Request-Email", "other@example.com")
		req.AddCookie(&http.Cookie{Name: "token", Value: signed})
		rr := httptest.NewRecorder()
		readHandler.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusForbidden, rr.Code)
	}
}
