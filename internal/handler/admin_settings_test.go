package handler_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Soviann/trackarr/internal/config"
	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/handler"
	"github.com/Soviann/trackarr/internal/handler/httputil"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/service/matching"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/Soviann/trackarr/internal/version"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupAdminSettingsTestEnv(t *testing.T) (*sql.DB, *repository.SettingRepository, *service.DynamicConfigReloader, *handler.AdminSettingsHandler) {
	t.Helper()
	writeDB, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(writeDB))

	t.Cleanup(func() {
		writeDB.Close()
	})

	settingRepo := repository.NewSettingRepository(writeDB)
	cfg := &config.Config{
		TMDBAPIKey:            "env-tmdb-key-12345",
		JellyfinWebhookSecret: "env-jellyfin-secret",
		PlexWebhookSecret:     "env-plex-secret",
	}

	pipeline := matching.NewPipeline(nil, nil, nil, nil, "")
	reloader := service.NewDynamicConfigReloader(cfg, writeDB, settingRepo, pipeline, nil, nil, nil, nil, nil)
	h := handler.NewAdminSettingsHandler(writeDB, settingRepo, reloader)

	return writeDB, settingRepo, reloader, h
}

func TestGetSystemSettings(t *testing.T) {
	_, _, _, h := setupAdminSettingsTestEnv(t)

	req := httptest.NewRequest("GET", "/api/admin/system-settings", nil)
	req.Host = "tracker.example.com"
	rr := httptest.NewRecorder()

	require.NoError(t, h.GetSystemSettings(rr, req))
	assert.Equal(t, http.StatusOK, rr.Code)

	var resp handler.SystemSettingsResponse
	require.NoError(t, json.NewDecoder(rr.Body).Decode(&resp))

	assert.Equal(t, version.Version, resp.AppVersion)

	// TMDB should fall back to env key (masked)
	assert.True(t, resp.TMDBConfigured)
	assert.True(t, strings.HasPrefix(resp.TMDBAPIKey, "••••••••"))

	// Webhook URLs
	assert.Equal(t, "env-jellyfin-secret", resp.JellyfinWebhookSecret)
	assert.Equal(t, "http://tracker.example.com/api/webhook/jellyfin/env-jellyfin-secret", resp.JellyfinWebhookURL)
	assert.Equal(t, "env-plex-secret", resp.PlexWebhookSecret)
	assert.Equal(t, "http://tracker.example.com/api/webhook/plex/env-plex-secret", resp.PlexWebhookURL)

	// Default metadata language is fr
	assert.Equal(t, "fr", resp.MetadataLanguage)
	assert.Equal(t, "netflix,prime,disney,apple,max,canal,crunchyroll,paramount,adn", resp.EnabledWatchProviders)
	assert.True(t, resp.SagaChronologicalNextUp)
	assert.False(t, resp.AutoOpenIMDbOnRate)
	assert.True(t, resp.ICalGroupSameDay)
}

func TestUpdateSystemSettings_AndReload(t *testing.T) {
	db, settings, reloader, h := setupAdminSettingsTestEnv(t)

	updateBody := `{
		"tmdb_api_key": "new-sqlite-tmdb-key",
		"tvdb_api_key": "new-sqlite-tvdb-key",
		"radarr_url": "http://192.168.1.50:7878",
		"radarr_api_key": "radarr-key-999",
		"metadata_language": "en",
		"enabled_watch_providers": "netflix,prime,crunchyroll",
		"saga_chronological_next_up": "false",
		"auto_open_imdb_on_rate": "true",
		"ical_group_same_day": "false"
	}`

	req := httptest.NewRequest("PUT", "/api/admin/system-settings", strings.NewReader(updateBody))
	rr := httptest.NewRecorder()

	require.NoError(t, h.UpdateSystemSettings(rr, req))
	assert.Equal(t, http.StatusNoContent, rr.Code)

	// Verify SQLite persistence
	tmdbKey, err := settings.Get("tmdb_api_key")
	require.NoError(t, err)
	assert.Equal(t, "new-sqlite-tmdb-key", tmdbKey)

	metaLang, err := settings.Get("metadata_language")
	require.NoError(t, err)
	assert.Equal(t, "en", metaLang)

	watchProviders, err := settings.Get("enabled_watch_providers")
	require.NoError(t, err)
	assert.Equal(t, "netflix,prime,crunchyroll", watchProviders)

	radarrURL, err := settings.Get("radarr_url")
	require.NoError(t, err)
	assert.Equal(t, "http://192.168.1.50:7878", radarrURL)

	sagaNextUp, err := settings.Get("saga_chronological_next_up")
	require.NoError(t, err)
	assert.Equal(t, "false", sagaNextUp)

	autoOpenIMDb, err := settings.Get("auto_open_imdb_on_rate")
	require.NoError(t, err)
	assert.Equal(t, "true", autoOpenIMDb)

	icalGroupSameDay, err := settings.Get(repository.SettingKeyICalGroupSameDay)
	require.NoError(t, err)
	assert.Equal(t, "false", icalGroupSameDay)

	// Verify dynamic reloader returns the new value
	assert.Equal(t, "new-sqlite-tmdb-key", reloader.Get("tmdb_api_key"))
	assert.Equal(t, "en", reloader.Get("metadata_language"))
	assert.Equal(t, "http://192.168.1.50:7878", reloader.Get("radarr_url"))
	assert.Equal(t, "false", reloader.Get("saga_chronological_next_up"))
	assert.Equal(t, "true", reloader.Get("auto_open_imdb_on_rate"))
	assert.Equal(t, "false", reloader.Get(repository.SettingKeyICalGroupSameDay))

	// Verify GET reflects persisted false value
	getReq := httptest.NewRequest(http.MethodGet, "/api/admin/system-settings", nil)
	getRR := httptest.NewRecorder()
	require.NoError(t, h.GetSystemSettings(getRR, getReq))
	assert.Equal(t, http.StatusOK, getRR.Code)

	var resp handler.SystemSettingsResponse
	require.NoError(t, json.NewDecoder(getRR.Body).Decode(&resp))
	assert.False(t, resp.ICalGroupSameDay)

	_ = db
}

func TestSystemSettings_ICalGroupSameDay(t *testing.T) {
	t.Run("nominal default true and toggle round-trip", func(t *testing.T) {
		_, settings, _, h := setupAdminSettingsTestEnv(t)

		getRaw := func() map[string]any {
			req := httptest.NewRequest(http.MethodGet, "/api/admin/system-settings", nil)
			rr := httptest.NewRecorder()
			httputil.WrapHandler(h.GetSystemSettings)(rr, req)
			require.Equal(t, http.StatusOK, rr.Code)

			var payload map[string]any
			require.NoError(t, json.NewDecoder(rr.Body).Decode(&payload))
			return payload
		}

		// Default when unset
		initial := getRaw()
		val, exists := initial["ical_group_same_day"]
		require.True(t, exists)
		assert.Equal(t, true, val)

		// Disable via PUT
		putFalse := httptest.NewRequest(http.MethodPut, "/api/admin/system-settings", strings.NewReader(`{"ical_group_same_day":"false"}`))
		rrFalse := httptest.NewRecorder()
		httputil.WrapHandler(h.UpdateSystemSettings)(rrFalse, putFalse)
		require.Equal(t, http.StatusNoContent, rrFalse.Code)

		stored, err := settings.Get(repository.SettingKeyICalGroupSameDay)
		require.NoError(t, err)
		assert.Equal(t, "false", stored)
		assert.Equal(t, false, getRaw()["ical_group_same_day"])

		// Re-enable via PUT
		putTrue := httptest.NewRequest(http.MethodPut, "/api/admin/system-settings", strings.NewReader(`{"ical_group_same_day":"true"}`))
		rrTrue := httptest.NewRecorder()
		httputil.WrapHandler(h.UpdateSystemSettings)(rrTrue, putTrue)
		require.Equal(t, http.StatusNoContent, rrTrue.Code)

		stored, err = settings.Get(repository.SettingKeyICalGroupSameDay)
		require.NoError(t, err)
		assert.Equal(t, "true", stored)
		assert.Equal(t, true, getRaw()["ical_group_same_day"])
	})

	t.Run("boundary values and nil reloader fallback", func(t *testing.T) {
		cases := []struct {
			name     string
			dbValue  string
			expected bool
		}{
			{name: "empty string defaults to true", dbValue: "", expected: true},
			{name: "lowercase false disables", dbValue: "false", expected: false},
			{name: "uppercase FALSE disables", dbValue: "FALSE", expected: false},
			{name: "whitespace around false disables", dbValue: " false ", expected: false},
			{name: "true enables", dbValue: "true", expected: true},
			{name: "arbitrary non-false string defaults to true", dbValue: "enabled", expected: true},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				db, settings, _, h := setupAdminSettingsTestEnv(t)
				testutil.SetSetting(t, db, repository.SettingKeyICalGroupSameDay, tc.dbValue)

				req := httptest.NewRequest(http.MethodGet, "/api/admin/system-settings", nil)
				rr := httptest.NewRecorder()
				httputil.WrapHandler(h.GetSystemSettings)(rr, req)
				require.Equal(t, http.StatusOK, rr.Code)

				var resp handler.SystemSettingsResponse
				require.NoError(t, json.NewDecoder(rr.Body).Decode(&resp))
				assert.Equal(t, tc.expected, resp.ICalGroupSameDay)

				// Also verify direct SettingRepository read when reloader is nil
				noReloaderHandler := handler.NewAdminSettingsHandler(db, settings, nil)
				req2 := httptest.NewRequest(http.MethodGet, "/api/admin/system-settings", nil)
				rr2 := httptest.NewRecorder()
				httputil.WrapHandler(noReloaderHandler.GetSystemSettings)(rr2, req2)
				require.Equal(t, http.StatusOK, rr2.Code)

				var resp2 handler.SystemSettingsResponse
				require.NoError(t, json.NewDecoder(rr2.Body).Decode(&resp2))
				assert.Equal(t, tc.expected, resp2.ICalGroupSameDay)
			})
		}

		// Whitespace passed via PUT is trimmed before saving
		_, settings, _, h := setupAdminSettingsTestEnv(t)
		putReq := httptest.NewRequest(http.MethodPut, "/api/admin/system-settings", strings.NewReader(`{"ical_group_same_day":" false "}`))
		putRR := httptest.NewRecorder()
		httputil.WrapHandler(h.UpdateSystemSettings)(putRR, putReq)
		require.Equal(t, http.StatusNoContent, putRR.Code)

		stored, err := settings.Get(repository.SettingKeyICalGroupSameDay)
		require.NoError(t, err)
		assert.Equal(t, "false", stored)
	})

	t.Run("error and rejected input handling", func(t *testing.T) {
		_, settings, _, h := setupAdminSettingsTestEnv(t)

		// Unknown keys are ignored while allowed keys are persisted
		reqUnknown := httptest.NewRequest(http.MethodPut, "/api/admin/system-settings", strings.NewReader(`{"unknown_key":"val","ical_group_same_day":"false"}`))
		rrUnknown := httptest.NewRecorder()
		httputil.WrapHandler(h.UpdateSystemSettings)(rrUnknown, reqUnknown)
		require.Equal(t, http.StatusNoContent, rrUnknown.Code)

		_, err := settings.Get("unknown_key")
		assert.True(t, errors.Is(err, sql.ErrNoRows))

		stored, err := settings.Get(repository.SettingKeyICalGroupSameDay)
		require.NoError(t, err)
		assert.Equal(t, "false", stored)

		// Non-string JSON value returns 400
		reqBadType := httptest.NewRequest(http.MethodPut, "/api/admin/system-settings", strings.NewReader(`{"ical_group_same_day":false}`))
		rrBadType := httptest.NewRecorder()
		httputil.WrapHandler(h.UpdateSystemSettings)(rrBadType, reqBadType)
		assert.Equal(t, http.StatusBadRequest, rrBadType.Code)

		// Malformed JSON returns 400
		reqMalformed := httptest.NewRequest(http.MethodPut, "/api/admin/system-settings", strings.NewReader(`{"ical_group_same_day":`))
		rrMalformed := httptest.NewRecorder()
		httputil.WrapHandler(h.UpdateSystemSettings)(rrMalformed, reqMalformed)
		assert.Equal(t, http.StatusBadRequest, rrMalformed.Code)

		// Nil writeDB returns 500
		nilDBHandler := handler.NewAdminSettingsHandler(nil, settings, nil)
		reqNilDB := httptest.NewRequest(http.MethodPut, "/api/admin/system-settings", strings.NewReader(`{"ical_group_same_day":"false"}`))
		rrNilDB := httptest.NewRecorder()
		httputil.WrapHandler(nilDBHandler.UpdateSystemSettings)(rrNilDB, reqNilDB)
		assert.Equal(t, http.StatusInternalServerError, rrNilDB.Code)
	})
}

func TestSystemSettings_NotificationChannels_MaskingAndValidation(t *testing.T) {
	db, settings, _, h := setupAdminSettingsTestEnv(t)

	// 1. Save external channel settings including secrets
	putBody := `{
		"notif_public_url": "https://trackarr.example.com",
		"notif_ntfy_enabled": "true",
		"notif_ntfy_url": "http://192.168.1.50:8085",
		"notif_ntfy_topic": "trackarr",
		"notif_ntfy_token": "tk_ntfy_secret_9876",
		"notif_webhook_enabled": "true",
		"notif_webhook_url": "http://127.0.0.1:9000/hook",
		"notif_webhook_secret": "hmac_secret_4321",
		"notif_discord_enabled": "true",
		"notif_discord_webhook_url": "https://discord.com/api/webhooks/12345/supersecretabcd",
		"notif_gotify_enabled": "true",
		"notif_gotify_url": "http://localhost:8081",
		"notif_gotify_token": "gotify_tok_5555",
		"notif_telegram_enabled": "true",
		"notif_telegram_bot_token": "123456:botsecret1111",
		"notif_telegram_chat_id": "-100123456"
	}`
	req := httptest.NewRequest(http.MethodPut, "/api/admin/system-settings", strings.NewReader(putBody))
	rr := httptest.NewRecorder()
	require.NoError(t, h.UpdateSystemSettings(rr, req))
	assert.Equal(t, http.StatusNoContent, rr.Code)

	// 2. GET returns masked secrets and configured flags
	getReq := httptest.NewRequest(http.MethodGet, "/api/admin/system-settings", nil)
	getRR := httptest.NewRecorder()
	require.NoError(t, h.GetSystemSettings(getRR, getReq))
	assert.Equal(t, http.StatusOK, getRR.Code)

	var resp handler.SystemSettingsResponse
	require.NoError(t, json.NewDecoder(getRR.Body).Decode(&resp))
	assert.Equal(t, "https://trackarr.example.com", resp.NotifPublicURL)
	assert.True(t, resp.NotifNtfyEnabled)
	assert.True(t, resp.NotifNtfyConfigured)
	assert.Equal(t, "••••••••9876", resp.NotifNtfyToken)
	assert.Equal(t, "••••••••4321", resp.NotifWebhookSecret)
	assert.Equal(t, "••••••••abcd", resp.NotifDiscordWebhookURL)
	assert.Equal(t, "••••••••5555", resp.NotifGotifyToken)
	assert.Equal(t, "••••••••1111", resp.NotifTelegramBotToken)
	assert.Equal(t, "-100123456", resp.NotifTelegramChatID)

	// 3. Re-saving masked values preserves stored unmasked secrets
	maskedPut := `{"notif_ntfy_token":"••••••••9876","notif_discord_webhook_url":"••••••••abcd"}`
	reqMasked := httptest.NewRequest(http.MethodPut, "/api/admin/system-settings", strings.NewReader(maskedPut))
	rrMasked := httptest.NewRecorder()
	require.NoError(t, h.UpdateSystemSettings(rrMasked, reqMasked))
	assert.Equal(t, http.StatusNoContent, rrMasked.Code)

	storedNtfyTok, err := settings.Get(repository.SettingKeyNotifNtfyToken)
	require.NoError(t, err)
	assert.Equal(t, "tk_ntfy_secret_9876", storedNtfyTok)
	storedDiscordURL, err := settings.Get(repository.SettingKeyNotifDiscordWebhookURL)
	require.NoError(t, err)
	assert.Equal(t, "https://discord.com/api/webhooks/12345/supersecretabcd", storedDiscordURL)

	// 4. Reject invalid scheme and cloud metadata IPs
	for _, badURL := range []string{"http://169.254.169.254/latest/meta-data/", "ftp://ntfy.sh/topic"} {
		badReq := httptest.NewRequest(http.MethodPut, "/api/admin/system-settings", strings.NewReader(`{"notif_ntfy_url":"`+badURL+`"}`))
		badRR := httptest.NewRecorder()
		httputil.WrapHandler(h.UpdateSystemSettings)(badRR, badReq)
		assert.Equal(t, http.StatusBadRequest, badRR.Code, "expected 400 for %s", badURL)
	}
	_ = db
}

func TestTestArr_Validation(t *testing.T) {
	_, _, _, h := setupAdminSettingsTestEnv(t)

	r := chi.NewRouter()
	r.Post("/api/admin/system-settings/test/{app}", func(w http.ResponseWriter, req *http.Request) {
		_ = h.TestArr(w, req)
	})

	// Missing URL/Key
	req := httptest.NewRequest("POST", "/api/admin/system-settings/test/radarr", strings.NewReader(`{"url":"","api_key":""}`))
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusOK, rr.Code)
	var resp map[string]any
	require.NoError(t, json.NewDecoder(rr.Body).Decode(&resp))
	assert.Equal(t, false, resp["ok"])
	assert.Contains(t, resp["error"], "URL et clé d'API requises")
}

func TestTestArr_StatusEndpoints(t *testing.T) {
	_, _, _, h := setupAdminSettingsTestEnv(t)

	r := chi.NewRouter()
	r.Post("/api/admin/system-settings/test/{app}", func(w http.ResponseWriter, req *http.Request) {
		_ = h.TestArr(w, req)
	})

	t.Run("nominal: prowlarr uses /api/v1/system/status while radarr and sonarr use /api/v3/system/status", func(t *testing.T) {
		for _, tc := range []struct {
			app      string
			wantPath string
		}{
			{app: "prowlarr", wantPath: "/api/v1/system/status"},
			{app: "radarr", wantPath: "/api/v3/system/status"},
			{app: "sonarr", wantPath: "/api/v3/system/status"},
		} {
			t.Run(tc.app, func(t *testing.T) {
				var gotPath, gotKey string
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					gotPath = req.URL.Path
					gotKey = req.Header.Get("X-Api-Key")
					if req.URL.Path != tc.wantPath {
						w.WriteHeader(http.StatusNotFound)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"appName":"` + tc.app + `","version":"1.2.3"}`))
				}))
				defer srv.Close()

				body := `{"url":"` + srv.URL + `","api_key":"secret-key"}`
				req := httptest.NewRequest("POST", "/api/admin/system-settings/test/"+tc.app, strings.NewReader(body))
				rr := httptest.NewRecorder()
				r.ServeHTTP(rr, req)

				assert.Equal(t, http.StatusOK, rr.Code)
				var resp map[string]any
				require.NoError(t, json.NewDecoder(rr.Body).Decode(&resp))
				assert.Equal(t, tc.wantPath, gotPath)
				assert.Equal(t, "secret-key", gotKey)
				assert.Equal(t, true, resp["ok"])
				assert.Equal(t, "1.2.3", resp["version"])
			})
		}
	})

	t.Run("error: upstream 404 returns ok=false with HTTP code", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()

		body := `{"url":"` + srv.URL + `","api_key":"secret-key"}`
		req := httptest.NewRequest("POST", "/api/admin/system-settings/test/prowlarr", strings.NewReader(body))
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)

		assert.Equal(t, http.StatusOK, rr.Code)
		var resp map[string]any
		require.NoError(t, json.NewDecoder(rr.Body).Decode(&resp))
		assert.Equal(t, false, resp["ok"])
		assert.Contains(t, resp["error"], "404")
	})
}

func TestGenerateVAPIDKeys(t *testing.T) {
	_, settings, _, h := setupAdminSettingsTestEnv(t)

	req := httptest.NewRequest("POST", "/api/admin/system-settings/vapid/generate", strings.NewReader(`{"subject":"mailto:admin@domain.com"}`))
	rr := httptest.NewRecorder()

	require.NoError(t, h.GenerateVAPIDKeys(rr, req))
	assert.Equal(t, http.StatusOK, rr.Code)

	var resp map[string]any
	require.NoError(t, json.NewDecoder(rr.Body).Decode(&resp))
	assert.Equal(t, true, resp["ok"])
	assert.NotEmpty(t, resp["vapid_public_key"])
	assert.Equal(t, "mailto:admin@domain.com", resp["vapid_subject"])

	// Check DB persistence
	pubKey, err := settings.Get("vapid_public_key")
	require.NoError(t, err)
	assert.NotEmpty(t, pubKey)

	privKey, err := settings.Get("vapid_private_key")
	require.NoError(t, err)
	assert.NotEmpty(t, privKey)
}

func TestSyncJellyfinMovies(t *testing.T) {
	t.Run("nominal sync with empty body creates unwatched movies and skips idempotently", func(t *testing.T) {
		db, _, _, h := setupAdminSettingsTestEnv(t)

		var gotToken, gotPath, gotQuery string
		jfServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotToken = r.Header.Get("X-Emby-Token")
			gotPath = r.URL.Path
			gotQuery = r.URL.RawQuery

			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items": []map[string]any{
					{
						"Id":             "jf-m1",
						"Name":           "Dune: Part Two",
						"Type":           "Movie",
						"ProductionYear": 2024,
						"ProviderIds":    map[string]string{"Tmdb": "693134", "Imdb": "tt15239678"},
						"UserData":       map[string]any{"Played": false},
					},
					{
						"Id":             "jf-m2",
						"Name":           "Watched Film",
						"Type":           "Movie",
						"ProductionYear": 2020,
						"ProviderIds":    map[string]string{"Tmdb": "111"},
						"UserData":       map[string]any{"Played": true},
					},
					{
						"Id":             "jf-s1",
						"Name":           "Some Series",
						"Type":           "Series",
						"ProductionYear": 2023,
						"ProviderIds":    map[string]string{"Tmdb": "222"},
					},
				},
				"TotalRecordCount": 3,
			})
		}))
		defer jfServer.Close()

		testutil.SetSetting(t, db, repository.SettingKeyJellyfinURL, jfServer.URL)
		testutil.SetSetting(t, db, repository.SettingKeyJellyfinAPIKey, "jf-secret-token")
		testutil.SetSetting(t, db, repository.SettingKeyJellyfinUserID, "user-42")

		req := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/sync-movies", nil)
		rr := httptest.NewRecorder()
		httputil.WrapHandler(h.SyncJellyfinMovies)(rr, req)

		require.Equal(t, http.StatusOK, rr.Code)
		assert.Equal(t, "jf-secret-token", gotToken)
		assert.Equal(t, "/Users/user-42/Items", gotPath)
		assert.Equal(t, "includeItemTypes=Movie&recursive=true&fields=ProviderIds", gotQuery)

		var summary service.JellyfinMovieSyncSummary
		require.NoError(t, json.NewDecoder(rr.Body).Decode(&summary))
		assert.False(t, summary.DryRun)
		assert.Equal(t, 3, summary.Fetched)
		assert.Equal(t, 1, summary.Unwatched)
		assert.Equal(t, 1, summary.Created)
		assert.Equal(t, 0, summary.Skipped)
		assert.Equal(t, 0, summary.Errors)

		// Second call skips existing movie
		req2 := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/sync-movies", strings.NewReader(""))
		rr2 := httptest.NewRecorder()
		httputil.WrapHandler(h.SyncJellyfinMovies)(rr2, req2)
		require.Equal(t, http.StatusOK, rr2.Code)

		var summary2 service.JellyfinMovieSyncSummary
		require.NoError(t, json.NewDecoder(rr2.Body).Decode(&summary2))
		assert.Equal(t, 0, summary2.Created)
		assert.Equal(t, 1, summary2.Skipped)

		titles, err := repository.NewTitleRepository(db).ListAll()
		require.NoError(t, err)
		require.Len(t, titles, 1)
		assert.Equal(t, model.TitleStatusPlanToWatch, titles[0].Status)
		assert.NotNil(t, titles[0].DownloadedAt)
		assert.True(t, titles[0].ArrIgnored)

		tasks, err := repository.NewTaskRepository(db).ListPending()
		require.NoError(t, err)
		require.Len(t, tasks, 1)
		assert.Equal(t, model.TaskTypeEnrichment, tasks[0].TaskType)
	})

	t.Run("dry_run true counts without persisting", func(t *testing.T) {
		db, _, _, h := setupAdminSettingsTestEnv(t)

		jfServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items": []map[string]any{
					{
						"Id":             "jf-dry-1",
						"Name":           "Dry Movie",
						"Type":           "Movie",
						"ProductionYear": 2024,
						"ProviderIds":    map[string]string{"Tmdb": "99999"},
					},
				},
			})
		}))
		defer jfServer.Close()

		testutil.SetSetting(t, db, repository.SettingKeyJellyfinURL, jfServer.URL)
		testutil.SetSetting(t, db, repository.SettingKeyJellyfinAPIKey, "jf-secret-token")
		testutil.SetSetting(t, db, repository.SettingKeyJellyfinUserID, "user-42")

		req := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/sync-movies", strings.NewReader(`{"dry_run":true}`))
		rr := httptest.NewRecorder()
		httputil.WrapHandler(h.SyncJellyfinMovies)(rr, req)

		require.Equal(t, http.StatusOK, rr.Code)
		var summary service.JellyfinMovieSyncSummary
		require.NoError(t, json.NewDecoder(rr.Body).Decode(&summary))
		assert.True(t, summary.DryRun)
		assert.Equal(t, 1, summary.Fetched)
		assert.Equal(t, 1, summary.Unwatched)
		assert.Equal(t, 1, summary.Created)
		assert.Equal(t, 0, summary.Skipped)

		titles, err := repository.NewTitleRepository(db).ListAll()
		require.NoError(t, err)
		assert.Empty(t, titles)

		tasks, err := repository.NewTaskRepository(db).ListPending()
		require.NoError(t, err)
		assert.Empty(t, tasks)
	})

	t.Run("missing or partial Jellyfin credentials return 400", func(t *testing.T) {
		cases := []struct {
			name   string
			url    string
			apiKey string
			userID string
		}{
			{name: "all empty"},
			{name: "missing api key", url: "http://jellyfin.local", userID: "u1"},
			{name: "missing user id", url: "http://jellyfin.local", apiKey: "k1"},
			{name: "whitespace only", url: "   ", apiKey: "k1", userID: "u1"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				db, _, _, h := setupAdminSettingsTestEnv(t)
				if tc.url != "" {
					testutil.SetSetting(t, db, repository.SettingKeyJellyfinURL, tc.url)
				}
				if tc.apiKey != "" {
					testutil.SetSetting(t, db, repository.SettingKeyJellyfinAPIKey, tc.apiKey)
				}
				if tc.userID != "" {
					testutil.SetSetting(t, db, repository.SettingKeyJellyfinUserID, tc.userID)
				}

				req := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/sync-movies", nil)
				rr := httptest.NewRecorder()
				httputil.WrapHandler(h.SyncJellyfinMovies)(rr, req)
				assert.Equal(t, http.StatusBadRequest, rr.Code)
			})
		}
	})

	t.Run("malformed JSON body returns 400", func(t *testing.T) {
		db, _, _, h := setupAdminSettingsTestEnv(t)
		testutil.SetSetting(t, db, repository.SettingKeyJellyfinURL, "http://jellyfin.local")
		testutil.SetSetting(t, db, repository.SettingKeyJellyfinAPIKey, "jf-secret-token")
		testutil.SetSetting(t, db, repository.SettingKeyJellyfinUserID, "user-42")

		req := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/sync-movies", strings.NewReader(`{"dry_run":`))
		rr := httptest.NewRecorder()
		httputil.WrapHandler(h.SyncJellyfinMovies)(rr, req)
		assert.Equal(t, http.StatusBadRequest, rr.Code)
	})

	t.Run("upstream Jellyfin failure returns 500 without leaking secrets", func(t *testing.T) {
		db, _, _, h := setupAdminSettingsTestEnv(t)
		secretKey := "super-secret-jellyfin-api-key-999"

		jfServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("invalid token: " + r.Header.Get("X-Emby-Token")))
		}))
		defer jfServer.Close()

		testutil.SetSetting(t, db, repository.SettingKeyJellyfinURL, jfServer.URL)
		testutil.SetSetting(t, db, repository.SettingKeyJellyfinAPIKey, secretKey)
		testutil.SetSetting(t, db, repository.SettingKeyJellyfinUserID, "user-42")

		req := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/sync-movies", nil)
		rr := httptest.NewRecorder()
		httputil.WrapHandler(h.SyncJellyfinMovies)(rr, req)

		assert.Equal(t, http.StatusInternalServerError, rr.Code)
		body := rr.Body.String()
		assert.Contains(t, body, "Failed to sync movies from Jellyfin")
		assert.NotContains(t, body, secretKey)
		assert.NotContains(t, body, jfServer.URL)
	})

	t.Run("nil writeDB returns 500", func(t *testing.T) {
		h := handler.NewAdminSettingsHandler(nil, nil, nil)
		req := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/sync-movies", nil)
		rr := httptest.NewRecorder()
		httputil.WrapHandler(h.SyncJellyfinMovies)(rr, req)
		assert.Equal(t, http.StatusInternalServerError, rr.Code)
	})
}

func TestSyncJellyfinUnwatched(t *testing.T) {
	t.Run("syncs unwatched movies and series, supports dry_run, and keeps downloaded_at movie-only", func(t *testing.T) {
		db, _, _, h := setupAdminSettingsTestEnv(t)

		var gotQuery string
		jfServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotQuery = r.URL.RawQuery
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items": []map[string]any{
					{
						"Id": "jf-m1", "Name": "Arrival", "Type": "Movie", "ProductionYear": 2016,
						"ProviderIds": map[string]string{"Tmdb": "329865"},
						"UserData":    map[string]any{"Played": false},
					},
					{
						"Id": "jf-s1", "Name": "Severance", "Type": "Series", "ProductionYear": 2022,
						"ProviderIds": map[string]string{"Tmdb": "95396", "Tvdb": "371980"},
					},
					{
						"Id": "jf-s2", "Name": "Watched Series", "Type": "Series", "ProductionYear": 2020,
						"ProviderIds": map[string]string{"Tmdb": "111"},
						"UserData":    map[string]any{"Played": true},
					},
				},
			})
		}))
		defer jfServer.Close()

		testutil.SetSetting(t, db, repository.SettingKeyJellyfinURL, jfServer.URL)
		testutil.SetSetting(t, db, repository.SettingKeyJellyfinAPIKey, "jf-secret-token")
		testutil.SetSetting(t, db, repository.SettingKeyJellyfinUserID, "user-42")

		// Dry run first
		dryReq := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/sync-unwatched", strings.NewReader(`{"dry_run":true}`))
		dryRR := httptest.NewRecorder()
		httputil.WrapHandler(h.SyncJellyfinUnwatched)(dryRR, dryReq)
		require.Equal(t, http.StatusOK, dryRR.Code)
		assert.Equal(t, "includeItemTypes=Movie,Series&recursive=true&fields=ProviderIds", gotQuery)

		var drySummary service.JellyfinMovieSyncSummary
		require.NoError(t, json.NewDecoder(dryRR.Body).Decode(&drySummary))
		assert.True(t, drySummary.DryRun)
		assert.Equal(t, 3, drySummary.Fetched)
		assert.Equal(t, 2, drySummary.Unwatched)
		assert.Equal(t, 2, drySummary.Created)

		titlesBefore, err := repository.NewTitleRepository(db).ListAll()
		require.NoError(t, err)
		assert.Empty(t, titlesBefore)

		// Live run with empty body
		req := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/sync-unwatched", nil)
		rr := httptest.NewRecorder()
		httputil.WrapHandler(h.SyncJellyfinUnwatched)(rr, req)
		require.Equal(t, http.StatusOK, rr.Code)

		var summary service.JellyfinMovieSyncSummary
		require.NoError(t, json.NewDecoder(rr.Body).Decode(&summary))
		assert.False(t, summary.DryRun)
		assert.Equal(t, 2, summary.Created)

		titleRepo := repository.NewTitleRepository(db)
		movieType := model.TitleTypeMovie
		movie, err := titleRepo.FindByExternalID(nil, ptr(int64(329865)), nil, nil, nil, &movieType)
		require.NoError(t, err)
		assert.NotNil(t, movie.DownloadedAt)

		seriesType := model.TitleTypeSeries
		series, err := titleRepo.FindByExternalID(nil, ptr(int64(95396)), nil, nil, nil, &seriesType)
		require.NoError(t, err)
		assert.Nil(t, series.DownloadedAt)
		assert.Equal(t, model.TitleStatusPlanToWatch, series.Status)
	})

	t.Run("validation and sanitized errors", func(t *testing.T) {
		db, _, _, h := setupAdminSettingsTestEnv(t)

		// Missing config -> 400
		reqMissing := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/sync-unwatched", nil)
		rrMissing := httptest.NewRecorder()
		httputil.WrapHandler(h.SyncJellyfinUnwatched)(rrMissing, reqMissing)
		assert.Equal(t, http.StatusBadRequest, rrMissing.Code)

		// Malformed JSON -> 400
		reqBad := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/sync-unwatched", strings.NewReader(`{"dry_run":`))
		rrBad := httptest.NewRecorder()
		httputil.WrapHandler(h.SyncJellyfinUnwatched)(rrBad, reqBad)
		assert.Equal(t, http.StatusBadRequest, rrBad.Code)

		// Upstream failure -> 500 without leaking secret
		secretKey := "unwatched-secret-999"
		jfErrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("bad token " + r.Header.Get("X-Emby-Token")))
		}))
		defer jfErrServer.Close()

		testutil.SetSetting(t, db, repository.SettingKeyJellyfinURL, jfErrServer.URL)
		testutil.SetSetting(t, db, repository.SettingKeyJellyfinAPIKey, secretKey)
		testutil.SetSetting(t, db, repository.SettingKeyJellyfinUserID, "u1")

		reqErr := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/sync-unwatched", nil)
		rrErr := httptest.NewRecorder()
		httputil.WrapHandler(h.SyncJellyfinUnwatched)(rrErr, reqErr)
		assert.Equal(t, http.StatusInternalServerError, rrErr.Code)
		assert.Contains(t, rrErr.Body.String(), "Failed to sync unwatched media from Jellyfin")
		assert.NotContains(t, rrErr.Body.String(), secretKey)
		assert.NotContains(t, rrErr.Body.String(), jfErrServer.URL)
	})
}

func TestCatchupJellyfinWatched(t *testing.T) {
	t.Run("defaults dry_run to true when body or field is omitted and executes only on explicit false", func(t *testing.T) {
		db, _, _, h := setupAdminSettingsTestEnv(t)

		jfServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("includeItemTypes") == "Series" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"Items": []map[string]any{{
						"Id": "jf-s1", "Name": "Andor", "Type": "Series", "ProductionYear": 2022,
						"ProviderIds": map[string]string{"Tmdb": "83867"},
					}},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items": []map[string]any{
					{
						"Id": "jf-m1", "Name": "Whiplash", "Type": "Movie", "ProductionYear": 2014,
						"ProviderIds": map[string]string{"Tmdb": "244786"},
						"UserData":    map[string]any{"Played": true, "LastPlayedDate": "2025-02-10T21:00:00Z"},
					},
					{
						"Id": "jf-ep1", "Name": "Kassa", "Type": "Episode", "SeriesId": "jf-s1", "SeriesName": "Andor",
						"ParentIndexNumber": 1, "IndexNumber": 1,
						"UserData": map[string]any{"Played": true, "LastPlayedDate": "2025-02-11T21:00:00Z"},
					},
				},
			})
		}))
		defer jfServer.Close()

		testutil.SetSetting(t, db, repository.SettingKeyJellyfinURL, jfServer.URL)
		testutil.SetSetting(t, db, repository.SettingKeyJellyfinAPIKey, "jf-secret-token")
		testutil.SetSetting(t, db, repository.SettingKeyJellyfinUserID, "user-42")

		// Empty body, empty string, and {} all default to dry_run=true
		for _, body := range []string{"", "{}"} {
			var req *http.Request
			if body == "" {
				req = httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/catchup-watched", nil)
			} else {
				req = httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/catchup-watched", strings.NewReader(body))
			}
			rr := httptest.NewRecorder()
			httputil.WrapHandler(h.CatchupJellyfinWatched)(rr, req)
			require.Equal(t, http.StatusOK, rr.Code)

			var sum service.JellyfinWatchedCatchupSummary
			require.NoError(t, json.NewDecoder(rr.Body).Decode(&sum))
			assert.True(t, sum.DryRun)
			assert.Equal(t, 1, sum.MoviesCreated)
			assert.Equal(t, 1, sum.SeriesCreated)
			assert.Equal(t, 1, sum.EpisodesMarked)
			assert.Len(t, sum.PreviewItems, 2)

			titles, err := repository.NewTitleRepository(db).ListAll()
			require.NoError(t, err)
			assert.Empty(t, titles, "dry_run default must not write to DB")
		}

		// Explicit {"dry_run": false} executes live catchup
		liveReq := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/catchup-watched", strings.NewReader(`{"dry_run":false}`))
		liveRR := httptest.NewRecorder()
		httputil.WrapHandler(h.CatchupJellyfinWatched)(liveRR, liveReq)
		require.Equal(t, http.StatusOK, liveRR.Code)

		var liveSum service.JellyfinWatchedCatchupSummary
		require.NoError(t, json.NewDecoder(liveRR.Body).Decode(&liveSum))
		assert.False(t, liveSum.DryRun)
		assert.Equal(t, 1, liveSum.MoviesCreated)
		assert.Equal(t, 1, liveSum.SeriesCreated)
		assert.Equal(t, 1, liveSum.EpisodesMarked)

		titles, err := repository.NewTitleRepository(db).ListAll()
		require.NoError(t, err)
		assert.Len(t, titles, 2)
	})

	t.Run("validation and sanitized error responses", func(t *testing.T) {
		db, _, _, h := setupAdminSettingsTestEnv(t)

		// Missing config -> 400
		reqMissing := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/catchup-watched", nil)
		rrMissing := httptest.NewRecorder()
		httputil.WrapHandler(h.CatchupJellyfinWatched)(rrMissing, reqMissing)
		assert.Equal(t, http.StatusBadRequest, rrMissing.Code)

		// Wrong JSON type / malformed JSON -> 400
		for _, badBody := range []string{`{"dry_run":"false"}`, `{"dry_run":`} {
			reqBad := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/catchup-watched", strings.NewReader(badBody))
			rrBad := httptest.NewRecorder()
			httputil.WrapHandler(h.CatchupJellyfinWatched)(rrBad, reqBad)
			assert.Equal(t, http.StatusBadRequest, rrBad.Code)
		}

		// Upstream failure -> 500 without leaking secret or URL
		secretKey := "catchup-secret-999"
		jfErrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("failed with token " + r.Header.Get("X-Emby-Token")))
		}))
		defer jfErrServer.Close()

		testutil.SetSetting(t, db, repository.SettingKeyJellyfinURL, jfErrServer.URL)
		testutil.SetSetting(t, db, repository.SettingKeyJellyfinAPIKey, secretKey)
		testutil.SetSetting(t, db, repository.SettingKeyJellyfinUserID, "u1")

		reqErr := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/catchup-watched", strings.NewReader(`{"dry_run":false}`))
		rrErr := httptest.NewRecorder()
		httputil.WrapHandler(h.CatchupJellyfinWatched)(rrErr, reqErr)
		assert.Equal(t, http.StatusInternalServerError, rrErr.Code)
		assert.Contains(t, rrErr.Body.String(), "Failed to catch up watched media from Jellyfin")
		assert.NotContains(t, rrErr.Body.String(), secretKey)
		assert.NotContains(t, rrErr.Body.String(), jfErrServer.URL)

		// Nil writeDB -> 500
		nilH := handler.NewAdminSettingsHandler(nil, nil, nil)
		reqNil := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/catchup-watched", nil)
		rrNil := httptest.NewRecorder()
		httputil.WrapHandler(nilH.CatchupJellyfinWatched)(rrNil, reqNil)
		assert.Equal(t, http.StatusInternalServerError, rrNil.Code)
	})
}

func TestSystemSettings_QuietHours(t *testing.T) {
	t.Run("defaults when unset", func(t *testing.T) {
		_, _, _, h := setupAdminSettingsTestEnv(t)

		req := httptest.NewRequest(http.MethodGet, "/api/admin/system-settings", nil)
		rr := httptest.NewRecorder()
		httputil.WrapHandler(h.GetSystemSettings)(rr, req)
		require.Equal(t, http.StatusOK, rr.Code)

		var resp handler.SystemSettingsResponse
		require.NoError(t, json.NewDecoder(rr.Body).Decode(&resp))
		assert.False(t, resp.NotifQuietEnabled)
		assert.Equal(t, "23:00", resp.NotifQuietStart)
		assert.Equal(t, "08:00", resp.NotifQuietEnd)
		assert.True(t, resp.NotifMorningDigest)
	})

	t.Run("save and read roundtrip including boundaries", func(t *testing.T) {
		db, settings, _, h := setupAdminSettingsTestEnv(t)

		putBody := `{
			"notif_quiet_enabled": " true ",
			"notif_quiet_start": " 00:00 ",
			"notif_quiet_end": "23:59",
			"notif_morning_digest": "false"
		}`
		putReq := httptest.NewRequest(http.MethodPut, "/api/admin/system-settings", strings.NewReader(putBody))
		putRR := httptest.NewRecorder()
		httputil.WrapHandler(h.UpdateSystemSettings)(putRR, putReq)
		require.Equal(t, http.StatusNoContent, putRR.Code)

		getReq := httptest.NewRequest(http.MethodGet, "/api/admin/system-settings", nil)
		getRR := httptest.NewRecorder()
		httputil.WrapHandler(h.GetSystemSettings)(getRR, getReq)
		require.Equal(t, http.StatusOK, getRR.Code)

		var resp handler.SystemSettingsResponse
		require.NoError(t, json.NewDecoder(getRR.Body).Decode(&resp))
		assert.True(t, resp.NotifQuietEnabled)
		assert.Equal(t, "00:00", resp.NotifQuietStart)
		assert.Equal(t, "23:59", resp.NotifQuietEnd)
		assert.False(t, resp.NotifMorningDigest)

		// Also verify nil reloader fallback reads trimmed defaults for blank values.
		testutil.SetSetting(t, db, repository.SettingKeyNotifQuietStart, "   ")
		testutil.SetSetting(t, db, repository.SettingKeyNotifQuietEnd, "")
		noReloader := handler.NewAdminSettingsHandler(db, settings, nil)
		req2 := httptest.NewRequest(http.MethodGet, "/api/admin/system-settings", nil)
		rr2 := httptest.NewRecorder()
		httputil.WrapHandler(noReloader.GetSystemSettings)(rr2, req2)
		require.Equal(t, http.StatusOK, rr2.Code)

		var resp2 handler.SystemSettingsResponse
		require.NoError(t, json.NewDecoder(rr2.Body).Decode(&resp2))
		assert.Equal(t, "23:00", resp2.NotifQuietStart)
		assert.Equal(t, "08:00", resp2.NotifQuietEnd)
	})

	t.Run("rejects invalid times and booleans atomically with 400", func(t *testing.T) {
		badCases := []struct {
			name string
			body string
		}{
			{name: "start hour 25", body: `{"notif_quiet_enabled":"true","notif_quiet_start":"25:00"}`},
			{name: "start hour 24", body: `{"notif_quiet_start":"24:00"}`},
			{name: "single digit hour", body: `{"notif_quiet_start":"8:00"}`},
			{name: "end minute 60", body: `{"notif_quiet_end":"12:60"}`},
			{name: "seconds included", body: `{"notif_quiet_end":"23:00:00"}`},
			{name: "non-time string", body: `{"notif_quiet_start":"bad"}`},
			{name: "empty start string", body: `{"notif_quiet_start":""}`},
			{name: "masked start rejected", body: `{"notif_quiet_start":"••••"}`},
			{name: "quiet enabled yes", body: `{"notif_quiet_enabled":"yes"}`},
			{name: "quiet enabled uppercase", body: `{"notif_quiet_enabled":"TRUE"}`},
			{name: "quiet enabled numeric", body: `{"notif_quiet_enabled":"1"}`},
			{name: "quiet enabled empty", body: `{"notif_quiet_enabled":""}`},
			{name: "quiet enabled masked", body: `{"notif_quiet_enabled":"••••"}`},
			{name: "morning digest invalid", body: `{"notif_morning_digest":"maybe"}`},
		}

		for _, tc := range badCases {
			t.Run(tc.name, func(t *testing.T) {
				_, settings, _, h := setupAdminSettingsTestEnv(t)
				req := httptest.NewRequest(http.MethodPut, "/api/admin/system-settings", strings.NewReader(tc.body))
				rr := httptest.NewRecorder()
				httputil.WrapHandler(h.UpdateSystemSettings)(rr, req)
				assert.Equal(t, http.StatusBadRequest, rr.Code)

				// Validation must abort before writing any field in the request.
				_, err := settings.Get(repository.SettingKeyNotifQuietEnabled)
				assert.ErrorIs(t, err, sql.ErrNoRows)
				_, err = settings.Get(repository.SettingKeyNotifQuietStart)
				assert.ErrorIs(t, err, sql.ErrNoRows)
				_, err = settings.Get(repository.SettingKeyNotifQuietEnd)
				assert.ErrorIs(t, err, sql.ErrNoRows)
				_, err = settings.Get(repository.SettingKeyNotifMorningDigest)
				assert.ErrorIs(t, err, sql.ErrNoRows)
			})
		}
	})
}
