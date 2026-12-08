package middleware_test

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	mw "github.com/Soviann/trackarr/internal/middleware"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJWTAuth_ValidToken(t *testing.T) {
	secret := "test-secret"
	token := createTestToken(t, secret, "user@test.com", time.Now().Add(time.Hour))

	handler := mw.JWTAuth(secret)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(&http.Cookie{Name: "token", Value: token})
	rr := httptest.NewRecorder()

	handler.ServeHTTP(rr, req)
	assert.Equal(t, http.StatusOK, rr.Code)
}

func TestJWTAuth_MissingToken(t *testing.T) {
	handler := mw.JWTAuth("secret")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest("GET", "/", nil)
	rr := httptest.NewRecorder()

	handler.ServeHTTP(rr, req)
	assert.Equal(t, http.StatusUnauthorized, rr.Code)
}

func TestJWTAuth_ExpiredToken(t *testing.T) {
	secret := "test-secret"
	token := createTestToken(t, secret, "user@test.com", time.Now().Add(-time.Hour))

	handler := mw.JWTAuth(secret)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(&http.Cookie{Name: "token", Value: token})
	rr := httptest.NewRecorder()

	handler.ServeHTTP(rr, req)
	assert.Equal(t, http.StatusUnauthorized, rr.Code)
}

func TestJWTAuth_PasswordOnlyToken(t *testing.T) {
	secret := "test-secret"
	claims := jwt.MapClaims{"sub": "admin", "email": "", "exp": jwt.NewNumericDate(time.Now().Add(time.Hour))}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	s, err := token.SignedString([]byte(secret))
	assert.NoError(t, err)

	var receivedUser string
	handler := mw.JWTAuth(secret)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if val, ok := r.Context().Value(mw.EmailKey).(string); ok {
			receivedUser = val
		}
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(&http.Cookie{Name: "token", Value: s})
	rr := httptest.NewRecorder()

	handler.ServeHTTP(rr, req)
	assert.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, "admin", receivedUser)
}

func TestJWTAuth_EmptyIdentityToken(t *testing.T) {
	secret := "test-secret"
	claims := jwt.MapClaims{"sub": "", "email": "", "exp": jwt.NewNumericDate(time.Now().Add(time.Hour))}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	s, err := token.SignedString([]byte(secret))
	assert.NoError(t, err)

	handler := mw.JWTAuth(secret)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(&http.Cookie{Name: "token", Value: s})
	rr := httptest.NewRecorder()

	handler.ServeHTTP(rr, req)
	assert.Equal(t, http.StatusUnauthorized, rr.Code)
}

func TestJWTAuth_TrustedProxy(t *testing.T) {
	_, cidr, err := net.ParseCIDR("172.18.0.0/24")
	require.NoError(t, err)
	proxyCfg := mw.TrustedProxyConfig{
		Header:        "X-Auth-Request-Email",
		CIDRs:         []net.IPNet{*cidr},
		AllowedEmails: []string{"owner@example.com"},
	}

	var gotEmail string
	protected := mw.CaptureRawRemoteIP(
		middleware.RealIP( //nolint:staticcheck // Intentionally testing RealIP spoofing resilience
			mw.JWTAuth("test-secret", proxyCfg)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotEmail, _ = r.Context().Value(mw.EmailKey).(string)
				w.WriteHeader(http.StatusOK)
			})),
		),
	)

	t.Run("nominal trusted peer with allowed email", func(t *testing.T) {
		gotEmail = ""
		req := httptest.NewRequest(http.MethodGet, "/api/admin/auth-settings", nil)
		req.RemoteAddr = "172.18.0.5:41234"
		req.Header.Set("X-Auth-Request-Email", "Owner@Example.com")
		rr := httptest.NewRecorder()

		protected.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusOK, rr.Code)
		assert.Equal(t, "Owner@Example.com", gotEmail)
	})

	t.Run("boundary trusted bare IP without port", func(t *testing.T) {
		gotEmail = ""
		req := httptest.NewRequest(http.MethodGet, "/api/admin/auth-settings", nil)
		req.RemoteAddr = "172.18.0.10"
		req.Header.Set("X-Auth-Request-Email", "owner@example.com")
		rr := httptest.NewRecorder()

		protected.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusOK, rr.Code)
		assert.Equal(t, "owner@example.com", gotEmail)
	})

	t.Run("error untrusted peer spoofing header and X-Forwarded-For rejected with 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/admin/auth-settings", nil)
		req.RemoteAddr = "203.0.113.50:5555"
		req.Header.Set("X-Forwarded-For", "172.18.0.5")
		req.Header.Set("X-Auth-Request-Email", "owner@example.com")
		rr := httptest.NewRecorder()

		protected.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusUnauthorized, rr.Code)
	})

	t.Run("error trusted peer with unauthorized email returns 403", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/admin/auth-settings", nil)
		req.RemoteAddr = "172.18.0.5:41234"
		req.Header.Set("X-Auth-Request-Email", "intruder@example.com")
		rr := httptest.NewRecorder()

		protected.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusForbidden, rr.Code)
	})

	t.Run("error trusted peer with multiple header values returns 403", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/admin/auth-settings", nil)
		req.RemoteAddr = "172.18.0.5:41234"
		req.Header.Add("X-Auth-Request-Email", "intruder@example.com")
		req.Header.Add("X-Auth-Request-Email", "owner@example.com")
		rr := httptest.NewRecorder()

		protected.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusForbidden, rr.Code)
	})

	t.Run("error trusted peer with missing header falls back to cookie or 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/admin/auth-settings", nil)
		req.RemoteAddr = "172.18.0.5:41234"
		rr := httptest.NewRecorder()

		protected.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusUnauthorized, rr.Code)

		// Cookie fallback still succeeds
		tok := createTestToken(t, "test-secret", "owner@example.com", time.Now().Add(time.Hour))
		req2 := httptest.NewRequest(http.MethodGet, "/api/admin/auth-settings", nil)
		req2.RemoteAddr = "172.18.0.5:41234"
		req2.AddCookie(&http.Cookie{Name: "token", Value: tok})
		rr2 := httptest.NewRecorder()
		protected.ServeHTTP(rr2, req2)
		assert.Equal(t, http.StatusOK, rr2.Code)
	})
}

func createTestToken(t *testing.T, secret, email string, exp time.Time) string {
	t.Helper()
	claims := jwt.MapClaims{"email": email, "exp": jwt.NewNumericDate(exp)}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	s, err := token.SignedString([]byte(secret))
	if err != nil {
		t.Fatal(err)
	}
	return s
}
