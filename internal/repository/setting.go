package repository

import (
	"fmt"

	"github.com/Soviann/trackarr/internal/database"
)

// Canonical settings keys.
const (
	SettingKeyAniListToken            = "anilist_token"
	SettingKeyAniListTokenInvalid     = "anilist_token_invalid"
	SettingKeyPushSubscription        = "push_subscription"
	SettingKeyAdminUsername           = "admin_username"
	SettingKeyAdminPasswordHash       = "admin_password_hash"
	SettingKeyAdminRecoveryKeyHash    = "admin_recovery_key_hash"
	SettingKeyAuthMode                = "auth_mode"
	SettingKeyAuthTokenVersion        = "auth_token_version"
	SettingKeyJWTSecret               = "jwt_secret"
	SettingKeyVAPIDPublicKey          = "vapid_public_key"
	SettingKeyVAPIDPrivateKey         = "vapid_private_key"
	SettingKeyVAPIDSubject            = "vapid_subject"
	SettingKeyTMDBAPIKey              = "tmdb_api_key"
	SettingKeyTVDBAPIKey              = "tvdb_api_key"
	SettingKeyGeminiAPIKeys           = "gemini_api_keys"
	SettingKeyAIProvider              = "ai_provider"
	SettingKeyAIBaseURL               = "ai_base_url"
	SettingKeyAIAPIKey                = "ai_api_key"
	SettingKeyAIModel                 = "ai_model"
	SettingKeyAniListClientID         = "anilist_client_id"
	SettingKeyAniListClientSecret     = "anilist_client_secret"
	SettingKeyJellyfinWebhookSecret   = "jellyfin_webhook_secret"
	SettingKeyJellyfinURL             = "jellyfin_url"
	SettingKeyJellyfinAPIKey          = "jellyfin_api_key"
	SettingKeyJellyfinUserID          = "jellyfin_user_id"
	SettingKeyPlexWebhookSecret       = "plex_webhook_secret"
	SettingKeyArrWebhookSecret        = "arr_webhook_secret"
	SettingKeyWebhookSecret           = "webhook_secret"
	SettingKeyNotifMediaDownloaded    = "notif_media_downloaded"
	SettingKeyRadarrURL               = "radarr_url"
	SettingKeyRadarrExternalURL       = "radarr_external_url"
	SettingKeyRadarrAPIKey            = "radarr_api_key"
	SettingKeySonarrURL               = "sonarr_url"
	SettingKeySonarrExternalURL       = "sonarr_external_url"
	SettingKeySonarrAPIKey            = "sonarr_api_key"
	SettingKeyProwlarrURL             = "prowlarr_url"
	SettingKeyProwlarrAPIKey          = "prowlarr_api_key"
	SettingKeyMetadataLanguage        = "metadata_language"
	SettingKeyEnabledWatchProviders   = "enabled_watch_providers"
	SettingKeyCalendarToken           = "calendar_token"
	SettingKeyRefreshJobProgress      = "refresh_job_progress"
	SettingKeySagaChronologicalNextUp = "saga_chronological_next_up"
	SettingKeyAutoOpenIMDbOnRate      = "auto_open_imdb_on_rate"
	SettingKeyICalGroupSameDay        = "ical_group_same_day"
	SettingKeySpoilerShield           = "spoiler_shield"

	// Multi-channel notification router settings
	SettingKeyNotifPublicURL         = "notif_public_url"
	SettingKeyNotifNtfyEnabled       = "notif_ntfy_enabled"
	SettingKeyNotifNtfyURL           = "notif_ntfy_url"
	SettingKeyNotifNtfyTopic         = "notif_ntfy_topic"
	SettingKeyNotifNtfyToken         = "notif_ntfy_token"
	SettingKeyNotifWebhookEnabled    = "notif_webhook_enabled"
	SettingKeyNotifWebhookURL        = "notif_webhook_url"
	SettingKeyNotifWebhookSecret     = "notif_webhook_secret"
	SettingKeyNotifDiscordEnabled    = "notif_discord_enabled"
	SettingKeyNotifDiscordWebhookURL = "notif_discord_webhook_url"
	SettingKeyNotifGotifyEnabled     = "notif_gotify_enabled"
	SettingKeyNotifGotifyURL         = "notif_gotify_url"
	SettingKeyNotifGotifyToken       = "notif_gotify_token"
	SettingKeyNotifTelegramEnabled   = "notif_telegram_enabled"
	SettingKeyNotifTelegramBotToken  = "notif_telegram_bot_token"
	SettingKeyNotifTelegramChatID    = "notif_telegram_chat_id"

	// Quiet hours and morning digest settings
	SettingKeyNotifQuietEnabled  = "notif_quiet_enabled"
	SettingKeyNotifQuietStart    = "notif_quiet_start"
	SettingKeyNotifQuietEnd      = "notif_quiet_end"
	SettingKeyNotifMorningDigest = "notif_morning_digest"
)

// SettingRepository reads the settings key-value store. Writes live on
// SettingWriter, which requires a *sql.Tx.
type SettingRepository struct {
	db database.DBTX
}

func NewSettingRepository(db database.DBTX) *SettingRepository {
	return &SettingRepository{db: db}
}

func (r *SettingRepository) Get(key string) (string, error) {
	var value string
	err := r.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if err != nil {
		return "", fmt.Errorf("get setting %s: %w", key, err)
	}
	return value, nil
}

// AdminUsername returns the configured admin username or "admin" if unset.
func (r *SettingRepository) AdminUsername() string {
	if r != nil {
		if u, err := r.Get(SettingKeyAdminUsername); err == nil && u != "" {
			return u
		}
	}
	return "admin"
}
