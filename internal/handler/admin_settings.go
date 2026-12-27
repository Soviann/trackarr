package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/handler/httputil"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/service/matching"
	"github.com/Soviann/trackarr/internal/service/notifications"
	"github.com/Soviann/trackarr/internal/version"
	"github.com/go-chi/chi/v5"
)

type AdminSettingsHandler struct {
	writeDB  *sql.DB
	settings *repository.SettingRepository
	reloader *service.DynamicConfigReloader
}

func NewAdminSettingsHandler(
	writeDB *sql.DB,
	settings *repository.SettingRepository,
	reloader *service.DynamicConfigReloader,
) *AdminSettingsHandler {
	return &AdminSettingsHandler{
		writeDB:  writeDB,
		settings: settings,
		reloader: reloader,
	}
}

type SystemSettingsResponse struct {
	AppVersion              string `json:"app_version"`
	TMDBAPIKey              string `json:"tmdb_api_key"`
	TMDBConfigured          bool   `json:"tmdb_configured"`
	TVDBAPIKey              string `json:"tvdb_api_key"`
	TVDBConfigured          bool   `json:"tvdb_configured"`
	GeminiAPIKeys           string `json:"gemini_api_keys"`
	GeminiConfigured        bool   `json:"gemini_configured"`
	AIProvider              string `json:"ai_provider"`
	AIBaseURL               string `json:"ai_base_url"`
	AIAPIKey                string `json:"ai_api_key"`
	AIModel                 string `json:"ai_model"`
	AIConfigured            bool   `json:"ai_configured"`
	AniListClientID         string `json:"anilist_client_id"`
	AniListClientSecret     string `json:"anilist_client_secret"`
	AniListConfigured       bool   `json:"anilist_configured"`
	JellyfinWebhookSecret   string `json:"jellyfin_webhook_secret"`
	JellyfinWebhookURL      string `json:"jellyfin_webhook_url"`
	JellyfinURL             string `json:"jellyfin_url"`
	JellyfinAPIKey          string `json:"jellyfin_api_key"`
	JellyfinUserID          string `json:"jellyfin_user_id"`
	JellyfinAPIConfigured   bool   `json:"jellyfin_api_configured"`
	PlexWebhookSecret       string `json:"plex_webhook_secret"`
	PlexWebhookURL          string `json:"plex_webhook_url"`
	ArrWebhookSecret        string `json:"arr_webhook_secret"`
	ArrWebhookURL           string `json:"arr_webhook_url"`
	RadarrURL               string `json:"radarr_url"`
	RadarrExternalURL       string `json:"radarr_external_url"`
	RadarrAPIKey            string `json:"radarr_api_key"`
	RadarrConfigured        bool   `json:"radarr_configured"`
	SonarrURL               string `json:"sonarr_url"`
	SonarrExternalURL       string `json:"sonarr_external_url"`
	SonarrAPIKey            string `json:"sonarr_api_key"`
	SonarrConfigured        bool   `json:"sonarr_configured"`
	ProwlarrURL             string `json:"prowlarr_url"`
	ProwlarrAPIKey          string `json:"prowlarr_api_key"`
	ProwlarrConfigured      bool   `json:"prowlarr_configured"`
	VAPIDPublicKey          string `json:"vapid_public_key"`
	VAPIDSubject            string `json:"vapid_subject"`
	VAPIDConfigured         bool   `json:"vapid_configured"`
	MetadataLanguage        string `json:"metadata_language"`
	EnabledWatchProviders   string `json:"enabled_watch_providers"`
	SagaChronologicalNextUp bool   `json:"saga_chronological_next_up"`
	AutoOpenIMDbOnRate      bool   `json:"auto_open_imdb_on_rate"`
	ICalGroupSameDay        bool   `json:"ical_group_same_day"`
	NotifPublicURL          string `json:"notif_public_url"`
	NotifNtfyEnabled        bool   `json:"notif_ntfy_enabled"`
	NotifNtfyURL            string `json:"notif_ntfy_url"`
	NotifNtfyTopic          string `json:"notif_ntfy_topic"`
	NotifNtfyToken          string `json:"notif_ntfy_token"`
	NotifNtfyConfigured     bool   `json:"notif_ntfy_configured"`
	NotifWebhookEnabled     bool   `json:"notif_webhook_enabled"`
	NotifWebhookURL         string `json:"notif_webhook_url"`
	NotifWebhookSecret      string `json:"notif_webhook_secret"`
	NotifWebhookConfigured  bool   `json:"notif_webhook_configured"`
	NotifDiscordEnabled     bool   `json:"notif_discord_enabled"`
	NotifDiscordWebhookURL  string `json:"notif_discord_webhook_url"`
	NotifDiscordConfigured  bool   `json:"notif_discord_configured"`
	NotifGotifyEnabled      bool   `json:"notif_gotify_enabled"`
	NotifGotifyURL          string `json:"notif_gotify_url"`
	NotifGotifyToken        string `json:"notif_gotify_token"`
	NotifGotifyConfigured   bool   `json:"notif_gotify_configured"`
	NotifTelegramEnabled    bool   `json:"notif_telegram_enabled"`
	NotifTelegramBotToken   string `json:"notif_telegram_bot_token"`
	NotifTelegramChatID     string `json:"notif_telegram_chat_id"`
	NotifTelegramConfigured bool   `json:"notif_telegram_configured"`
	NotifQuietEnabled       bool   `json:"notif_quiet_enabled"`
	NotifQuietStart         string `json:"notif_quiet_start"`
	NotifQuietEnd           string `json:"notif_quiet_end"`
	NotifMorningDigest      bool   `json:"notif_morning_digest"`
}

func maskSecret(s string) string {
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return "••••••••"
	}
	return "••••••••" + s[len(s)-4:]
}

// GetSystemSettings returns the system configuration with masked secrets.
func (h *AdminSettingsHandler) GetSystemSettings(w http.ResponseWriter, r *http.Request) error {
	get := func(key string) string {
		if h.reloader != nil {
			return h.reloader.Get(key)
		}
		if h.settings != nil {
			val, _ := h.settings.Get(key)
			return val
		}
		return ""
	}

	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	host := r.Host
	if fwdHost := r.Header.Get("X-Forwarded-Host"); fwdHost != "" {
		host = fwdHost
	}

	jellyfinSecret := get("jellyfin_webhook_secret")
	plexSecret := get("plex_webhook_secret")
	arrSecret := get("arr_webhook_secret")
	if arrSecret == "" {
		arrSecret = get("webhook_secret")
	}

	jellyfinURL := ""
	if jellyfinSecret != "" {
		jellyfinURL = fmt.Sprintf("%s://%s/api/webhook/jellyfin/%s", scheme, host, jellyfinSecret)
	}

	plexURL := ""
	if plexSecret != "" {
		plexURL = fmt.Sprintf("%s://%s/api/webhook/plex/%s", scheme, host, plexSecret)
	}

	arrURL := ""
	if arrSecret != "" {
		arrURL = fmt.Sprintf("%s://%s/api/webhook/arr/%s", scheme, host, arrSecret)
	}

	metadataLang := get("metadata_language")
	if metadataLang == "" {
		metadataLang = "fr"
	}

	enabledWP := get("enabled_watch_providers")
	if enabledWP == "" {
		enabledWP = "netflix,prime,disney,apple,max,canal,crunchyroll,paramount,adn"
	}

	aiProvider := get("ai_provider")
	if aiProvider == "" {
		aiProvider = "gemini"
	}
	aiConfigured := get("gemini_api_keys") != ""
	if aiProvider == "ollama" || aiProvider == "openai_compat" {
		aiConfigured = get("ai_model") != ""
	}

	quietStart := strings.TrimSpace(get(repository.SettingKeyNotifQuietStart))
	if quietStart == "" {
		quietStart = notifications.DefaultQuietStart
	}
	quietEnd := strings.TrimSpace(get(repository.SettingKeyNotifQuietEnd))
	if quietEnd == "" {
		quietEnd = notifications.DefaultQuietEnd
	}

	resp := SystemSettingsResponse{
		AppVersion:              version.Version,
		TMDBAPIKey:              maskSecret(get("tmdb_api_key")),
		TMDBConfigured:          get("tmdb_api_key") != "",
		TVDBAPIKey:              maskSecret(get("tvdb_api_key")),
		TVDBConfigured:          get("tvdb_api_key") != "",
		GeminiAPIKeys:           maskSecret(get("gemini_api_keys")),
		GeminiConfigured:        get("gemini_api_keys") != "",
		AIProvider:              aiProvider,
		AIBaseURL:               get("ai_base_url"),
		AIAPIKey:                maskSecret(get("ai_api_key")),
		AIModel:                 get("ai_model"),
		AIConfigured:            aiConfigured,
		AniListClientID:         get("anilist_client_id"),
		AniListClientSecret:     maskSecret(get("anilist_client_secret")),
		AniListConfigured:       get("anilist_client_id") != "",
		JellyfinWebhookSecret:   jellyfinSecret,
		JellyfinWebhookURL:      jellyfinURL,
		JellyfinURL:             get("jellyfin_url"),
		JellyfinAPIKey:          maskSecret(get("jellyfin_api_key")),
		JellyfinUserID:          get("jellyfin_user_id"),
		JellyfinAPIConfigured:   get("jellyfin_url") != "" && get("jellyfin_api_key") != "" && get("jellyfin_user_id") != "",
		PlexWebhookSecret:       plexSecret,
		PlexWebhookURL:          plexURL,
		ArrWebhookSecret:        arrSecret,
		ArrWebhookURL:           arrURL,
		RadarrURL:               get("radarr_url"),
		RadarrExternalURL:       get("radarr_external_url"),
		RadarrAPIKey:            maskSecret(get("radarr_api_key")),
		RadarrConfigured:        get("radarr_url") != "" && get("radarr_api_key") != "",
		SonarrURL:               get("sonarr_url"),
		SonarrExternalURL:       get("sonarr_external_url"),
		SonarrAPIKey:            maskSecret(get("sonarr_api_key")),
		SonarrConfigured:        get("sonarr_url") != "" && get("sonarr_api_key") != "",
		ProwlarrURL:             get("prowlarr_url"),
		ProwlarrAPIKey:          maskSecret(get("prowlarr_api_key")),
		ProwlarrConfigured:      get("prowlarr_url") != "" && get("prowlarr_api_key") != "",
		VAPIDPublicKey:          get("vapid_public_key"),
		VAPIDSubject:            get("vapid_subject"),
		VAPIDConfigured:         get("vapid_public_key") != "",
		MetadataLanguage:        metadataLang,
		EnabledWatchProviders:   enabledWP,
		SagaChronologicalNextUp: get("saga_chronological_next_up") != "false",
		AutoOpenIMDbOnRate:      get("auto_open_imdb_on_rate") == "true",
		ICalGroupSameDay:        !strings.EqualFold(strings.TrimSpace(get(repository.SettingKeyICalGroupSameDay)), "false"),
		NotifPublicURL:          get(repository.SettingKeyNotifPublicURL),
		NotifNtfyEnabled:        get(repository.SettingKeyNotifNtfyEnabled) == "true",
		NotifNtfyURL:            get(repository.SettingKeyNotifNtfyURL),
		NotifNtfyTopic:          get(repository.SettingKeyNotifNtfyTopic),
		NotifNtfyToken:          maskSecret(get(repository.SettingKeyNotifNtfyToken)),
		NotifNtfyConfigured:     get(repository.SettingKeyNotifNtfyEnabled) == "true" && get(repository.SettingKeyNotifNtfyURL) != "" && get(repository.SettingKeyNotifNtfyTopic) != "",
		NotifWebhookEnabled:     get(repository.SettingKeyNotifWebhookEnabled) == "true",
		NotifWebhookURL:         get(repository.SettingKeyNotifWebhookURL),
		NotifWebhookSecret:      maskSecret(get(repository.SettingKeyNotifWebhookSecret)),
		NotifWebhookConfigured:  get(repository.SettingKeyNotifWebhookEnabled) == "true" && get(repository.SettingKeyNotifWebhookURL) != "",
		NotifDiscordEnabled:     get(repository.SettingKeyNotifDiscordEnabled) == "true",
		NotifDiscordWebhookURL:  maskSecret(get(repository.SettingKeyNotifDiscordWebhookURL)),
		NotifDiscordConfigured:  get(repository.SettingKeyNotifDiscordEnabled) == "true" && get(repository.SettingKeyNotifDiscordWebhookURL) != "",
		NotifGotifyEnabled:      get(repository.SettingKeyNotifGotifyEnabled) == "true",
		NotifGotifyURL:          get(repository.SettingKeyNotifGotifyURL),
		NotifGotifyToken:        maskSecret(get(repository.SettingKeyNotifGotifyToken)),
		NotifGotifyConfigured:   get(repository.SettingKeyNotifGotifyEnabled) == "true" && get(repository.SettingKeyNotifGotifyURL) != "" && get(repository.SettingKeyNotifGotifyToken) != "",
		NotifTelegramEnabled:    get(repository.SettingKeyNotifTelegramEnabled) == "true",
		NotifTelegramBotToken:   maskSecret(get(repository.SettingKeyNotifTelegramBotToken)),
		NotifTelegramChatID:     get(repository.SettingKeyNotifTelegramChatID),
		NotifTelegramConfigured: get(repository.SettingKeyNotifTelegramEnabled) == "true" && get(repository.SettingKeyNotifTelegramBotToken) != "" && get(repository.SettingKeyNotifTelegramChatID) != "",
		NotifQuietEnabled:       strings.TrimSpace(get(repository.SettingKeyNotifQuietEnabled)) == "true",
		NotifQuietStart:         quietStart,
		NotifQuietEnd:           quietEnd,
		NotifMorningDigest:      strings.TrimSpace(get(repository.SettingKeyNotifMorningDigest)) != "false",
	}

	httputil.WriteJSON(w, http.StatusOK, resp)
	return nil
}

// UpdateSystemSettings updates system configuration in SQLite settings table and triggers hot reload.
func (h *AdminSettingsHandler) UpdateSystemSettings(w http.ResponseWriter, r *http.Request) error {
	if h.writeDB == nil {
		return httputil.InternalError("writeDB not configured", nil)
	}

	var req map[string]string
	if err := httputil.ReadJSON(r, &req, 64*1024); err != nil {
		return httputil.BadRequest("Invalid JSON body")
	}

	allowedKeys := map[string]bool{
		"tmdb_api_key":                              true,
		"tvdb_api_key":                              true,
		"gemini_api_keys":                           true,
		"ai_provider":                               true,
		"ai_base_url":                               true,
		"ai_api_key":                                true,
		"ai_model":                                  true,
		"anilist_client_id":                         true,
		"anilist_client_secret":                     true,
		"jellyfin_webhook_secret":                   true,
		"jellyfin_url":                              true,
		"jellyfin_api_key":                          true,
		"jellyfin_user_id":                          true,
		"plex_webhook_secret":                       true,
		"arr_webhook_secret":                        true,
		"webhook_secret":                            true,
		"radarr_url":                                true,
		"radarr_external_url":                       true,
		"radarr_api_key":                            true,
		"sonarr_url":                                true,
		"sonarr_external_url":                       true,
		"sonarr_api_key":                            true,
		"prowlarr_url":                              true,
		"prowlarr_api_key":                          true,
		"vapid_public_key":                          true,
		"vapid_private_key":                         true,
		"vapid_subject":                             true,
		"metadata_language":                         true,
		"enabled_watch_providers":                   true,
		"saga_chronological_next_up":                true,
		"auto_open_imdb_on_rate":                    true,
		"spoiler_shield":                            true,
		repository.SettingKeyICalGroupSameDay:       true,
		repository.SettingKeyNotifPublicURL:         true,
		repository.SettingKeyNotifNtfyEnabled:       true,
		repository.SettingKeyNotifNtfyURL:           true,
		repository.SettingKeyNotifNtfyTopic:         true,
		repository.SettingKeyNotifNtfyToken:         true,
		repository.SettingKeyNotifWebhookEnabled:    true,
		repository.SettingKeyNotifWebhookURL:        true,
		repository.SettingKeyNotifWebhookSecret:     true,
		repository.SettingKeyNotifDiscordEnabled:    true,
		repository.SettingKeyNotifDiscordWebhookURL: true,
		repository.SettingKeyNotifGotifyEnabled:     true,
		repository.SettingKeyNotifGotifyURL:         true,
		repository.SettingKeyNotifGotifyToken:       true,
		repository.SettingKeyNotifTelegramEnabled:   true,
		repository.SettingKeyNotifTelegramBotToken:  true,
		repository.SettingKeyNotifTelegramChatID:    true,
		repository.SettingKeyNotifQuietEnabled:      true,
		repository.SettingKeyNotifQuietStart:        true,
		repository.SettingKeyNotifQuietEnd:          true,
		repository.SettingKeyNotifMorningDigest:     true,
	}

	urlValidatedKeys := map[string]bool{
		repository.SettingKeyNotifPublicURL:         true,
		repository.SettingKeyNotifNtfyURL:           true,
		repository.SettingKeyNotifWebhookURL:        true,
		repository.SettingKeyNotifDiscordWebhookURL: true,
		repository.SettingKeyNotifGotifyURL:         true,
	}
	timeValidatedKeys := map[string]bool{
		repository.SettingKeyNotifQuietStart: true,
		repository.SettingKeyNotifQuietEnd:   true,
	}
	boolValidatedKeys := map[string]bool{
		repository.SettingKeyNotifQuietEnabled:  true,
		repository.SettingKeyNotifMorningDigest: true,
	}

	for k, v := range req {
		trimmed := strings.TrimSpace(v)
		if timeValidatedKeys[k] {
			if _, _, err := notifications.ParseClockTime(trimmed); err != nil {
				return httputil.BadRequest(fmt.Sprintf("Invalid time for %s: %v", k, err))
			}
			continue
		}
		if boolValidatedKeys[k] {
			if trimmed != "true" && trimmed != "false" {
				return httputil.BadRequest(fmt.Sprintf("Invalid boolean for %s: expected \"true\" or \"false\"", k))
			}
			continue
		}
		if !urlValidatedKeys[k] || strings.HasPrefix(v, "••••") || trimmed == "" {
			continue
		}
		if _, err := notifications.ValidateChannelURL(trimmed); err != nil {
			return httputil.BadRequest(fmt.Sprintf("Invalid URL for %s: %v", k, err))
		}
	}

	if err := database.WithTxContext(r.Context(), h.writeDB, func(tx *sql.Tx) error {
		writer := repository.NewSettingWriter(tx)
		for k, v := range req {
			if !allowedKeys[k] {
				continue
			}
			// Skip masked values (user did not modify the secret)
			if strings.HasPrefix(v, "••••") {
				continue
			}
			trimmed := strings.TrimSpace(v)
			if err := writer.Set(r.Context(), k, trimmed); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return httputil.InternalError("save settings", err)
	}

	// Trigger hot reload
	if h.reloader != nil {
		if err := h.reloader.Reload(r.Context()); err != nil {
			return httputil.InternalError("reload clients", err)
		}
	}

	w.WriteHeader(http.StatusNoContent)
	return nil
}

// TestTMDB validates the TMDB API key by calling the configuration endpoint.
func (h *AdminSettingsHandler) TestTMDB(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		APIKey string `json:"api_key"`
	}
	_ = httputil.ReadJSON(r, &body, 4096)

	key := strings.TrimSpace(body.APIKey)
	if key == "" || strings.HasPrefix(key, "••••") {
		if h.reloader != nil {
			key = h.reloader.Get("tmdb_api_key")
		}
	}
	if key == "" {
		return httputil.BadRequest("Clé d'API TMDB manquante")
	}

	client := matching.NewTMDBClient(key)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	results, err := client.SearchMovie(ctx, "Inception", 2010)
	if err != nil || len(results) == 0 {
		httputil.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":    false,
			"error": fmt.Sprintf("Échec de connexion TMDB: %v", err),
		})
		return nil
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": "Connexion TMDB réussie (clé valide)",
	})
	return nil
}

// TestTVDB validates the TVDB API key by attempting a v4 login.
func (h *AdminSettingsHandler) TestTVDB(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		APIKey string `json:"api_key"`
	}
	_ = httputil.ReadJSON(r, &body, 4096)

	key := strings.TrimSpace(body.APIKey)
	if key == "" || strings.HasPrefix(key, "••••") {
		if h.reloader != nil {
			key = h.reloader.Get("tvdb_api_key")
		}
	}
	if key == "" {
		return httputil.BadRequest("Clé d'API TheTVDB manquante")
	}

	client := matching.NewTVDBClient(key)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	if err := client.Login(ctx); err != nil {
		httputil.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":    false,
			"error": fmt.Sprintf("Échec de connexion TheTVDB: %v", err),
		})
		return nil
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": "Connexion TheTVDB v4 réussie",
	})
	return nil
}

// TestGemini validates the Gemini API key(s).
func (h *AdminSettingsHandler) resolveMaskedSetting(raw, key string) string {
	val := strings.TrimSpace(raw)
	if (val == "" || strings.HasPrefix(val, "••••")) && h.reloader != nil {
		return h.reloader.Get(key)
	}
	return val
}

func (h *AdminSettingsHandler) resolveSetting(raw, key string) string {
	val := strings.TrimSpace(raw)
	if val == "" && h.reloader != nil {
		return h.reloader.Get(key)
	}
	return val
}

func (h *AdminSettingsHandler) testGemini(ctx context.Context, rawKeys, modelName string) (int, int, error) {
	resolved := h.resolveMaskedSetting(rawKeys, "gemini_api_keys")
	if resolved == "" {
		return 0, http.StatusBadRequest, fmt.Errorf("missing")
	}
	var cleanKeys []string
	for _, k := range matching.ParseAPIKeys(resolved) {
		if !strings.HasPrefix(k, "••••") {
			cleanKeys = append(cleanKeys, k)
		}
	}
	if len(cleanKeys) == 0 {
		return 0, http.StatusBadRequest, fmt.Errorf("none_valid")
	}

	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	_, err := matching.NewGeminiClientWithModel(cleanKeys, modelName).VerifyMatch(probeCtx,
		matching.PlexInfo{Title: "Inception", Year: 2010, Type: "movie"},
		matching.MatchCandidate{Title: "Inception", Year: 2010, TMDBID: 27205, IMDBID: "tt1375666"},
	)
	return len(cleanKeys), http.StatusOK, err
}

func (h *AdminSettingsHandler) TestGemini(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		APIKeys string `json:"api_keys"`
	}
	_ = httputil.ReadJSON(r, &body, 4096)

	count, status, err := h.testGemini(r.Context(), body.APIKeys, "")
	if status == http.StatusBadRequest {
		if err.Error() == "missing" {
			return httputil.BadRequest("Clé d'API Gemini manquante")
		}
		return httputil.BadRequest("Aucune clé valide fournie")
	}
	if err != nil {
		httputil.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":    false,
			"error": fmt.Sprintf("Échec de validation Gemini: %v", err),
		})
		return nil
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": fmt.Sprintf("Clé(s) Gemini validée(s) (%d clé(s) active(s))", count),
	})
	return nil
}

// TestAI validates the configured AI provider (Gemini, Ollama, or OpenAI-compatible).
func (h *AdminSettingsHandler) TestAI(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Provider string `json:"ai_provider"`
		BaseURL  string `json:"ai_base_url"`
		APIKey   string `json:"ai_api_key"`
		Model    string `json:"ai_model"`
		APIKeys  string `json:"gemini_api_keys"`
	}
	_ = httputil.ReadJSON(r, &body, 8192)

	provider := h.resolveSetting(body.Provider, "ai_provider")
	modelName := h.resolveSetting(body.Model, "ai_model")

	if provider == "" || provider == "gemini" {
		_, status, err := h.testGemini(r.Context(), body.APIKeys, modelName)
		if status == http.StatusBadRequest {
			if err.Error() == "missing" {
				return httputil.BadRequest("Missing Gemini API key")
			}
			return httputil.BadRequest("No valid Gemini API key provided")
		}
		if err != nil {
			httputil.WriteJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
			return nil
		}
		httputil.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Gemini OK"})
		return nil
	}

	baseURL := h.resolveSetting(body.BaseURL, "ai_base_url")
	if provider == "ollama" && baseURL == "" {
		baseURL = matching.DefaultOllamaBaseURL
	}
	apiKey := h.resolveMaskedSetting(body.APIKey, "ai_api_key")
	if modelName == "" {
		return httputil.BadRequest("AI model name is required")
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := matching.NewOpenAICompatClient(baseURL, apiKey, modelName).Ping(ctx); err != nil {
		httputil.WriteJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return nil
	}
	httputil.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "AI connection OK"})
	return nil
}

// TestArr validates connection to Radarr, Sonarr (/api/v3/system/status), or Prowlarr (/api/v1/system/status).
func (h *AdminSettingsHandler) TestArr(w http.ResponseWriter, r *http.Request) error {
	app := chi.URLParam(r, "app")
	if app != "radarr" && app != "sonarr" && app != "prowlarr" {
		return httputil.BadRequest("App inconnue (attendu radarr, sonarr ou prowlarr)")
	}

	var body struct {
		URL    string `json:"url"`
		APIKey string `json:"api_key"`
	}
	_ = httputil.ReadJSON(r, &body, 4096)

	baseURL := strings.TrimRight(strings.TrimSpace(body.URL), "/")
	apiKey := strings.TrimSpace(body.APIKey)

	if baseURL == "" && h.reloader != nil {
		baseURL = strings.TrimRight(strings.TrimSpace(h.reloader.Get(app+"_url")), "/")
	}
	if (apiKey == "" || strings.HasPrefix(apiKey, "••••")) && h.reloader != nil {
		apiKey = strings.TrimSpace(h.reloader.Get(app + "_api_key"))
	}

	if baseURL == "" || apiKey == "" {
		httputil.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":    false,
			"error": fmt.Sprintf("URL et clé d'API requises pour %s", app),
		})
		return nil
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	apiVersion := "v3"
	if app == "prowlarr" {
		apiVersion = "v1"
	}
	statusURL := fmt.Sprintf("%s/api/%s/system/status", baseURL, apiVersion)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, statusURL, nil)
	if err != nil {
		httputil.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":    false,
			"error": fmt.Sprintf("URL invalide: %v", err),
		})
		return nil
	}
	req.Header.Set("X-Api-Key", apiKey)

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		httputil.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":    false,
			"error": fmt.Sprintf("Échec de connexion à %s: %v", app, err),
		})
		return nil
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		httputil.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":    false,
			"error": fmt.Sprintf("%s a retourné le code HTTP %d", app, resp.StatusCode),
		})
		return nil
	}

	var statusResp struct {
		AppName string `json:"appName"`
		Version string `json:"version"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&statusResp)

	msg := fmt.Sprintf("Connexion réussie à %s", app)
	if statusResp.Version != "" {
		msg += fmt.Sprintf(" (version %s)", statusResp.Version)
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": msg,
		"version": statusResp.Version,
	})
	return nil
}

// GenerateVAPIDKeys generates a new pair of VAPID keys, saves them to SQLite, and triggers hot reload.
func (h *AdminSettingsHandler) GenerateVAPIDKeys(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Subject string `json:"subject"`
	}
	_ = httputil.ReadJSON(r, &body, 4096)

	subject := strings.TrimSpace(body.Subject)
	if subject == "" && h.reloader != nil {
		subject = h.reloader.Get("vapid_subject")
	}

	pubKey, _, sub, err := service.GenerateAndSaveVAPIDKeys(r.Context(), h.writeDB, subject)
	if err != nil {
		return httputil.InternalError("generate vapid keys", err)
	}

	if h.reloader != nil {
		_ = h.reloader.Reload(r.Context())
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"message":          "Nouvelles clés VAPID générées avec succès !",
		"vapid_public_key": pubKey,
		"vapid_subject":    sub,
	})
	return nil
}

func (h *AdminSettingsHandler) resolveJellyfinConfig(reqURL, reqAPIKey, reqUserID string) (string, string, string) {
	getSetting := func(key string) string {
		if h.reloader != nil {
			return h.reloader.Get(key)
		}
		if h.settings != nil {
			v, _ := h.settings.Get(key)
			return v
		}
		return ""
	}
	baseURL := strings.TrimSpace(reqURL)
	if baseURL == "" {
		baseURL = getSetting("jellyfin_url")
	}
	apiKey := strings.TrimSpace(reqAPIKey)
	if apiKey == "" || strings.HasPrefix(apiKey, "••••") {
		apiKey = getSetting("jellyfin_api_key")
	}
	userID := strings.TrimSpace(reqUserID)
	if userID == "" {
		userID = getSetting("jellyfin_user_id")
	}
	return baseURL, apiKey, userID
}

// TestJellyfin validates the Jellyfin URL, API key, and User ID.
func (h *AdminSettingsHandler) TestJellyfin(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		URL    string `json:"jellyfin_url"`
		APIKey string `json:"jellyfin_api_key"`
		UserID string `json:"jellyfin_user_id"`
	}
	_ = httputil.ReadJSON(r, &body, 4096)

	baseURL, apiKey, userID := h.resolveJellyfinConfig(body.URL, body.APIKey, body.UserID)
	syncSvc := service.NewJellyfinSyncService(h.writeDB, service.JellyfinSyncConfig{
		BaseURL: baseURL,
		APIKey:  apiKey,
		UserID:  userID,
	}, nil)

	if err := syncSvc.TestConnection(r.Context()); err != nil {
		httputil.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":    false,
			"error": err.Error(),
		})
		return nil
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": "Connexion Jellyfin OK",
	})
	return nil
}

// SyncJellyfinRatings runs an outbound rating sync from Trackarr to Jellyfin.
func (h *AdminSettingsHandler) SyncJellyfinRatings(w http.ResponseWriter, r *http.Request) error {
	if h.writeDB == nil {
		return httputil.InternalError("writeDB not configured", nil)
	}
	var body struct {
		DryRun bool `json:"dry_run"`
	}
	_ = httputil.ReadJSON(r, &body, 4096)

	baseURL, apiKey, userID := h.resolveJellyfinConfig("", "", "")
	if baseURL == "" || apiKey == "" || userID == "" {
		return httputil.BadRequest("Jellyfin URL, API Key, and User ID must be configured first")
	}

	syncSvc := service.NewJellyfinSyncService(h.writeDB, service.JellyfinSyncConfig{
		BaseURL: baseURL,
		APIKey:  apiKey,
		UserID:  userID,
		DryRun:  body.DryRun,
	}, nil)

	summary, err := syncSvc.SyncRatings(r.Context())
	if err != nil {
		return httputil.InternalError("Failed to sync ratings to Jellyfin", err)
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"dry_run": body.DryRun,
		"matched": summary.Matched,
		"updated": summary.Updated,
		"skipped": summary.Skipped,
		"missing": summary.Missing,
		"errors":  summary.Errors,
	})
	return nil
}

func (h *AdminSettingsHandler) runJellyfinUnwatchedSync(w http.ResponseWriter, r *http.Request, includeSeries bool) error {
	if h.writeDB == nil {
		return httputil.InternalError("writeDB not configured", nil)
	}

	var body struct {
		DryRun bool `json:"dry_run"`
	}
	if r.Body != nil && r.Body != http.NoBody {
		if err := httputil.ReadJSON(r, &body, 4096); err != nil && !errors.Is(err, io.EOF) {
			return httputil.BadRequest("Invalid JSON body")
		}
	}

	baseURL, apiKey, userID := h.resolveJellyfinConfig("", "", "")
	baseURL = strings.TrimSpace(baseURL)
	apiKey = strings.TrimSpace(apiKey)
	userID = strings.TrimSpace(userID)
	if baseURL == "" || apiKey == "" || userID == "" {
		return httputil.BadRequest("Jellyfin URL, API Key, and User ID must be configured first")
	}

	syncSvc := service.NewJellyfinSyncService(h.writeDB, service.JellyfinSyncConfig{
		BaseURL: baseURL,
		APIKey:  apiKey,
		UserID:  userID,
		DryRun:  body.DryRun,
	}, nil)

	var (
		summary service.JellyfinMovieSyncSummary
		err     error
	)
	if includeSeries {
		summary, err = syncSvc.SyncUnwatchedMedia(r.Context())
		if err != nil {
			return httputil.InternalError("Failed to sync unwatched media from Jellyfin", err)
		}
	} else {
		summary, err = syncSvc.SyncUnwatchedMovies(r.Context())
		if err != nil {
			return httputil.InternalError("Failed to sync movies from Jellyfin", err)
		}
	}

	httputil.WriteJSON(w, http.StatusOK, summary)
	return nil
}

// SyncJellyfinMovies triggers an inbound sync of unwatched movies from Jellyfin.
func (h *AdminSettingsHandler) SyncJellyfinMovies(w http.ResponseWriter, r *http.Request) error {
	return h.runJellyfinUnwatchedSync(w, r, false)
}

// SyncJellyfinUnwatched triggers an inbound sync of unwatched movies and series from Jellyfin.
func (h *AdminSettingsHandler) SyncJellyfinUnwatched(w http.ResponseWriter, r *http.Request) error {
	return h.runJellyfinUnwatchedSync(w, r, true)
}

// CatchupJellyfinWatched runs a manual catchup of already-watched Jellyfin movies and episodes.
// Defaults dry_run to true when request body or dry_run field is omitted.
func (h *AdminSettingsHandler) CatchupJellyfinWatched(w http.ResponseWriter, r *http.Request) error {
	if h.writeDB == nil {
		return httputil.InternalError("writeDB not configured", nil)
	}

	dryRun := true
	var body struct {
		DryRun *bool `json:"dry_run"`
	}
	if r.Body != nil && r.Body != http.NoBody {
		if err := httputil.ReadJSON(r, &body, 4096); err != nil && !errors.Is(err, io.EOF) {
			return httputil.BadRequest("Invalid JSON body")
		}
	}
	if body.DryRun != nil {
		dryRun = *body.DryRun
	}

	baseURL, apiKey, userID := h.resolveJellyfinConfig("", "", "")
	baseURL = strings.TrimSpace(baseURL)
	apiKey = strings.TrimSpace(apiKey)
	userID = strings.TrimSpace(userID)
	if baseURL == "" || apiKey == "" || userID == "" {
		return httputil.BadRequest("Jellyfin URL, API Key, and User ID must be configured first")
	}

	syncSvc := service.NewJellyfinSyncService(h.writeDB, service.JellyfinSyncConfig{
		BaseURL: baseURL,
		APIKey:  apiKey,
		UserID:  userID,
		DryRun:  dryRun,
	}, nil)

	summary, err := syncSvc.CatchupWatchedMedia(r.Context())
	if err != nil {
		return httputil.InternalError("Failed to catch up watched media from Jellyfin", err)
	}

	httputil.WriteJSON(w, http.StatusOK, summary)
	return nil
}

// ListJellyfinExclusions returns all ignored Jellyfin items.
func (h *AdminSettingsHandler) ListJellyfinExclusions(w http.ResponseWriter, r *http.Request) error {
	if h.writeDB == nil {
		return httputil.InternalError("writeDB not configured", nil)
	}
	items, err := repository.NewJellyfinExclusionRepository(h.writeDB).List(r.Context())
	if err != nil {
		return httputil.InternalError("Failed to list Jellyfin exclusions", err)
	}
	if items == nil {
		items = []model.JellyfinExclusion{}
	}
	httputil.WriteJSON(w, http.StatusOK, items)
	return nil
}

// DeleteJellyfinExclusion removes a Jellyfin exclusion by ID so the item can be synced again.
func (h *AdminSettingsHandler) DeleteJellyfinExclusion(w http.ResponseWriter, r *http.Request) error {
	if h.writeDB == nil {
		return httputil.InternalError("writeDB not configured", nil)
	}
	id, err := httputil.ParseIDParam(r, "id")
	if err != nil {
		return httputil.BadRequest("Invalid ID")
	}
	if err := database.WithTxContext(r.Context(), h.writeDB, func(tx *sql.Tx) error {
		return repository.NewJellyfinExclusionWriter(tx).Delete(r.Context(), id)
	}); err != nil {
		return httputil.InternalError("Failed to delete Jellyfin exclusion", err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
