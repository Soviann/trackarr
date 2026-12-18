package middleware_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	mw "github.com/Soviann/trackarr/internal/middleware"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func signTestJWT(t *testing.T, secret string, claims jwt.MapClaims) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	s, err := tok.SignedString([]byte(secret))
	require.NoError(t, err)
	return s
}

func TestJWTAuth_TokenVersion(t *testing.T) {
	const secret = "test-secret-01234567890123456789"

	t.Run("nominal_matching_version", func(t *testing.T) {
		store := mw.NewTokenVersionStore("2")
		h := mw.JWTAuth(secret, mw.TrustedProxyConfig{TokenVersion: store})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		tok := signTestJWT(t, secret, jwt.MapClaims{
			"sub": "admin",
			"ver": 2,
			"exp": jwt.NewNumericDate(time.Now().Add(time.Hour)),
		})
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.AddCookie(&http.Cookie{Name: "token", Value: tok})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("boundary_legacy_cookie_without_ver_allowed_at_v0", func(t *testing.T) {
		store := mw.NewTokenVersionStore("")
		h := mw.JWTAuth(secret, mw.TrustedProxyConfig{TokenVersion: store})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		tok := signTestJWT(t, secret, jwt.MapClaims{
			"sub": "admin",
			"exp": jwt.NewNumericDate(time.Now().Add(time.Hour)),
		})
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.AddCookie(&http.Cookie{Name: "token", Value: tok})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("error_stale_version_rejected", func(t *testing.T) {
		store := mw.NewTokenVersionStore("2")
		store.Set(3)
		h := mw.JWTAuth(secret, mw.TrustedProxyConfig{TokenVersion: store})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		tok := signTestJWT(t, secret, jwt.MapClaims{
			"sub": "admin",
			"ver": 2,
			"exp": jwt.NewNumericDate(time.Now().Add(time.Hour)),
		})
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.AddCookie(&http.Cookie{Name: "token", Value: tok})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
	})
}
