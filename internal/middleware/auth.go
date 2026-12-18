package middleware

import (
	"context"
	"net/http"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

type contextKey string

const EmailKey contextKey = "email"

// JWTAuth validates the JWT token from the "token" cookie or an optional trusted proxy header.
func JWTAuth(secret string, proxy ...TrustedProxyConfig) func(http.Handler) http.Handler {
	var proxyCfg TrustedProxyConfig
	if len(proxy) > 0 {
		proxyCfg = proxy[0]
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if email, ok, forbidden := resolveTrustedProxyUser(r, proxyCfg); forbidden {
				writeForbidden(w)
				return
			} else if ok {
				ctx := context.WithValue(r.Context(), EmailKey, email)
				ctx = context.WithValue(ctx, AuthTypeContextKey, "session")
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}

			cookie, err := r.Cookie("token")
			if err != nil {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}

			userIdentifier, ok := validateSessionCookie(cookie.Value, secret, proxyCfg.TokenVersion)
			if !ok {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}
			ctx := context.WithValue(r.Context(), EmailKey, userIdentifier)
			ctx = context.WithValue(ctx, AuthTypeContextKey, "session")
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// validateSessionCookie parses a JWT session cookie, enforces HS256, non-empty identity,
// and checks the "ver" claim against verStore when configured.
func validateSessionCookie(rawToken, secret string, verStore *TokenVersionStore) (string, bool) {
	token, err := jwt.Parse(rawToken, func(t *jwt.Token) (any, error) {
		return []byte(secret), nil
	}, jwt.WithValidMethods([]string{"HS256"}), jwt.WithLeeway(30*time.Second))

	if err != nil || !token.Valid {
		return "", false
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return "", false
	}

	if verStore != nil {
		var tokenVer int64
		if rawVer, exists := claims["ver"]; exists {
			if f, ok := rawVer.(float64); ok {
				tokenVer = int64(f)
			} else {
				return "", false
			}
		}
		if tokenVer != verStore.Current() {
			return "", false
		}
	}

	email, _ := claims["email"].(string)
	sub, _ := claims["sub"].(string)
	if email == "" && sub == "" {
		return "", false
	}
	if email != "" {
		return email, true
	}
	return sub, true
}
