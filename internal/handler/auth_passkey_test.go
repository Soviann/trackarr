package handler_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/handler"
	mw "github.com/Soviann/trackarr/internal/middleware"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAuth_RevokeAllSessions_And_ProxyIsolation(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))

	settings := repository.NewSettingRepository(db)
	webauthnRepo := repository.NewWebAuthnRepository(db)
	verStore := mw.NewTokenVersionStore("0")

	t.Run("nominal_revoke_all_bumps_version_and_reissues_cookie", func(t *testing.T) {
		ah := handler.NewAuthHandler(db, settings, "secret-01234567890123456789012345", "", "", false)
		ah.SetTokenVersionStore(verStore)
		ah.SetWebAuthnRepository(webauthnRepo)

		req := httptest.NewRequest(http.MethodPost, "/api/auth/sessions/revoke-all", nil)
		rec := httptest.NewRecorder()
		require.NoError(t, ah.RevokeAllSessions(rec, req))
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, int64(1), verStore.Current())
		assert.NotEmpty(t, rec.Result().Cookies())
	})

	t.Run("error_proxy_auth_blocks_passkeys_and_revoke_all", func(t *testing.T) {
		ah := handler.NewAuthHandler(db, settings, "secret-01234567890123456789012345", "", "", false).
			WithTrustedProxy(true, "/oauth2/sign_out")
		ph := handler.NewPasskeyHandler(ah, db, webauthnRepo, settings, "")

		for _, fn := range []func(http.ResponseWriter, *http.Request) error{
			ah.RevokeAllSessions,
			ph.List,
			ph.RegisterBegin,
			ph.LoginBegin,
		} {
			req := httptest.NewRequest(http.MethodPost, "/", nil)
			rec := httptest.NewRecorder()
			err := fn(rec, req)
			require.Error(t, err)
		}
	})
}
