package service

import (
	"context"
	"database/sql"
	"log"
	"strings"
	"sync"

	"github.com/Soviann/trackarr/internal/config"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service/matching"
)

// DynamicConfigReloader manages thread-safe reloading of external service clients
// and webhooks when settings are modified dynamically via the admin UI.
type DynamicConfigReloader struct {
	mu             sync.RWMutex
	cfg            *config.Config
	writeDB        *sql.DB
	settings       *repository.SettingRepository
	pipeline       *matching.Pipeline
	bgSvc          *BackgroundService
	coverSvc       *CoverService
	worker         *TaskQueueWorker
	pushSvc        *PushService
	webhookSecrets func(jellyfin, plex, arr, fallback string)
}

func NewDynamicConfigReloader(
	cfg *config.Config,
	writeDB *sql.DB,
	settings *repository.SettingRepository,
	pipeline *matching.Pipeline,
	bgSvc *BackgroundService,
	coverSvc *CoverService,
	worker *TaskQueueWorker,
	pushSvc *PushService,
	webhookSecrets func(jellyfin, plex, arr, fallback string),
) *DynamicConfigReloader {
	return &DynamicConfigReloader{
		cfg:            cfg,
		writeDB:        writeDB,
		settings:       settings,
		pipeline:       pipeline,
		bgSvc:          bgSvc,
		coverSvc:       coverSvc,
		worker:         worker,
		pushSvc:        pushSvc,
		webhookSecrets: webhookSecrets,
	}
}

// Get returns the effective configuration value for a key (SQLite settings priority, env fallback).
func (d *DynamicConfigReloader) Get(key string) string {
	d.mu.RLock()
	defer d.mu.RUnlock()

	if d.settings != nil {
		if val, err := d.settings.Get(key); err == nil && val != "" {
			return val
		}
	}

	if d.cfg == nil {
		return ""
	}

	switch key {
	case "tmdb_api_key":
		return d.cfg.TMDBAPIKey
	case "tvdb_api_key":
		return d.cfg.TVDBAPIKey
	case "gemini_api_keys":
		return strings.Join(d.cfg.GeminiAPIKeys, ",")
	case "anilist_client_id":
		return d.cfg.AniListClientID
	case "anilist_client_secret":
		return d.cfg.AniListClientSecret
	case "jellyfin_webhook_secret":
		return d.cfg.JellyfinWebhookSecret
	case "plex_webhook_secret":
		return d.cfg.PlexWebhookSecret
	case "webhook_secret":
		return d.cfg.WebhookSecret
	case "radarr_url":
		return d.cfg.RadarrURL
	case "radarr_external_url":
		return d.cfg.RadarrExternalURL
	case "radarr_api_key":
		return d.cfg.RadarrAPIKey
	case "sonarr_url":
		return d.cfg.SonarrURL
	case "sonarr_external_url":
		return d.cfg.SonarrExternalURL
	case "sonarr_api_key":
		return d.cfg.SonarrAPIKey
	case "prowlarr_url":
		return d.cfg.ProwlarrURL
	case "prowlarr_api_key":
		return d.cfg.ProwlarrAPIKey
	case "vapid_public_key":
		return d.cfg.VAPIDPublicKey
	case "vapid_private_key":
		return d.cfg.VAPIDPrivateKey
	case "vapid_subject":
		return d.cfg.VAPIDSubject
	case "metadata_language":
		return d.cfg.MetadataLanguage
	default:
		return ""
	}
}

// Reload re-instantiates and injects updated external clients into all services at runtime.
func (d *DynamicConfigReloader) Reload(ctx context.Context) error {
	d.mu.RLock()
	tmdbKey := d.getUnsafe("tmdb_api_key")
	tvdbKey := d.getUnsafe("tvdb_api_key")
	geminiKeysRaw := d.getUnsafe("gemini_api_keys")
	jellyfinSecret := d.getUnsafe("jellyfin_webhook_secret")
	plexSecret := d.getUnsafe("plex_webhook_secret")
	arrSecret := d.getUnsafe("arr_webhook_secret")
	fallbackSecret := d.getUnsafe("webhook_secret")
	vapidPub := d.getUnsafe("vapid_public_key")
	vapidPriv := d.getUnsafe("vapid_private_key")
	vapidSub := d.getUnsafe("vapid_subject")
	d.mu.RUnlock()

	// 1. TMDB Client
	var tmdbClient *matching.TMDBClient
	if tmdbKey != "" {
		tmdbClient = matching.NewTMDBClient(tmdbKey)
	}

	// 2. TVDB Client (login performed outside mutex to prevent blocking lookups)
	var tvdbClient *matching.TVDBClient
	if tvdbKey != "" {
		tvdbClient = matching.NewTVDBClient(tvdbKey)
		if err := tvdbClient.Login(ctx); err != nil {
			log.Printf("dynamic config: TVDB login failed on reload: %v", err)
		}
	}

	// 3. AI Provider (Gemini by default, or Ollama / OpenAI-compatible)
	aiProviderName := strings.TrimSpace(d.Get(repository.SettingKeyAIProvider))
	aiBaseURL := strings.TrimSpace(d.Get(repository.SettingKeyAIBaseURL))
	aiAPIKey := strings.TrimSpace(d.Get(repository.SettingKeyAIAPIKey))
	aiModel := strings.TrimSpace(d.Get(repository.SettingKeyAIModel))

	var aiClient matching.AIProvider
	switch aiProviderName {
	case "ollama", "openai_compat":
		if aiProviderName == "ollama" && aiBaseURL == "" {
			aiBaseURL = matching.DefaultOllamaBaseURL
		}
		if aiModel != "" {
			aiClient = matching.NewOpenAICompatClient(aiBaseURL, aiAPIKey, aiModel)
		}
	default:
		if cleanKeys := matching.ParseAPIKeys(geminiKeysRaw); len(cleanKeys) > 0 {
			aiClient = matching.NewGeminiClientWithModel(cleanKeys, aiModel)
		}
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	// 4. Update Pipeline
	if d.pipeline != nil {
		d.pipeline.SetTMDB(tmdbClient)
		d.pipeline.SetTVDB(tvdbClient)
		d.pipeline.SetGemini(aiClient)
	}

	// 5. Update BackgroundService
	if d.bgSvc != nil {
		d.bgSvc.SetTMDB(tmdbClient)
		d.bgSvc.SetTVDB(tvdbClient)
	}

	// 6. Update CoverService
	if d.coverSvc != nil {
		d.coverSvc.SetTMDB(tmdbClient)
	}

	// 7. Update Worker
	if d.worker != nil {
		d.worker.SetTMDB(tmdbClient)
	}

	// 8. Update Webhook Secrets
	if d.webhookSecrets != nil {
		d.webhookSecrets(jellyfinSecret, plexSecret, arrSecret, fallbackSecret)
	}

	// 9. Update PushService Keys
	if d.pushSvc != nil {
		d.pushSvc.SetKeys(vapidPub, vapidPriv, vapidSub)
	}

	log.Println("✅ DynamicConfig: Successfully reloaded external clients and secrets")
	return nil
}

func (d *DynamicConfigReloader) getUnsafe(key string) string {
	if d.settings != nil {
		if val, err := d.settings.Get(key); err == nil && val != "" {
			return val
		}
	}
	if d.cfg == nil {
		return ""
	}
	switch key {
	case "tmdb_api_key":
		return d.cfg.TMDBAPIKey
	case "tvdb_api_key":
		return d.cfg.TVDBAPIKey
	case "gemini_api_keys":
		return strings.Join(d.cfg.GeminiAPIKeys, ",")
	case "anilist_client_id":
		return d.cfg.AniListClientID
	case "anilist_client_secret":
		return d.cfg.AniListClientSecret
	case "jellyfin_webhook_secret":
		return d.cfg.JellyfinWebhookSecret
	case "plex_webhook_secret":
		return d.cfg.PlexWebhookSecret
	case "arr_webhook_secret":
		return d.cfg.ArrWebhookSecret
	case "webhook_secret":
		return d.cfg.WebhookSecret
	case "radarr_url":
		return d.cfg.RadarrURL
	case "radarr_external_url":
		return d.cfg.RadarrExternalURL
	case "radarr_api_key":
		return d.cfg.RadarrAPIKey
	case "sonarr_url":
		return d.cfg.SonarrURL
	case "sonarr_external_url":
		return d.cfg.SonarrExternalURL
	case "sonarr_api_key":
		return d.cfg.SonarrAPIKey
	case "prowlarr_url":
		return d.cfg.ProwlarrURL
	case "prowlarr_api_key":
		return d.cfg.ProwlarrAPIKey
	case "vapid_public_key":
		return d.cfg.VAPIDPublicKey
	case "vapid_private_key":
		return d.cfg.VAPIDPrivateKey
	case "vapid_subject":
		return d.cfg.VAPIDSubject
	default:
		return ""
	}
}
