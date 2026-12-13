package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
)

type Config struct {
	ListenAddr                string
	DataDir                   string
	GoogleClientID            string
	GoogleAllowedEmail        string
	JWTSecret                 string
	CookieSecure              bool
	TrustedProxyHeader        string
	TrustedProxyCIDRs         []net.IPNet
	TrustedProxyAllowedEmails []string
	TrustedProxyLogoutURL     string
	TMDBAPIKey                string
	AniListClientID           string
	AniListClientSecret       string
	TVDBAPIKey                string
	GeminiAPIKeys             []string // Rotation pool
	VAPIDPublicKey            string
	VAPIDPrivateKey           string
	VAPIDSubject              string
	JellyfinWebhookSecret     string
	PlexWebhookSecret         string
	ArrWebhookSecret          string
	WebhookSecret             string
	RadarrURL                 string
	RadarrExternalURL         string
	RadarrAPIKey              string
	SonarrURL                 string
	SonarrExternalURL         string
	SonarrAPIKey              string
	ProwlarrURL               string
	ProwlarrAPIKey            string
	MetadataLanguage          string
	DisableBackgroundTasks    bool
}

func Load() (*Config, error) {
	cfg := &Config{
		ListenAddr:             envOr("LISTEN_ADDR", ":8080"),
		DataDir:                envOr("DATA_DIR", "/data"),
		GoogleClientID:         os.Getenv("GOOGLE_CLIENT_ID"),
		GoogleAllowedEmail:     os.Getenv("GOOGLE_ALLOWED_EMAIL"),
		JWTSecret:              os.Getenv("JWT_SECRET"),
		CookieSecure:           os.Getenv("COOKIE_SECURE") == "true",
		TrustedProxyHeader:     strings.TrimSpace(os.Getenv("TRUSTED_PROXY_HEADER")),
		TrustedProxyLogoutURL:  strings.TrimSpace(os.Getenv("TRUSTED_PROXY_LOGOUT_URL")),
		TMDBAPIKey:             os.Getenv("TMDB_API_KEY"),
		TVDBAPIKey:             os.Getenv("TVDB_API_KEY"),
		AniListClientID:        os.Getenv("ANILIST_CLIENT_ID"),
		AniListClientSecret:    os.Getenv("ANILIST_CLIENT_SECRET"),
		VAPIDPublicKey:         os.Getenv("VAPID_PUBLIC_KEY"),
		VAPIDPrivateKey:        os.Getenv("VAPID_PRIVATE_KEY"),
		VAPIDSubject:           os.Getenv("VAPID_SUBJECT"),
		JellyfinWebhookSecret:  os.Getenv("JELLYFIN_WEBHOOK_SECRET"),
		PlexWebhookSecret:      os.Getenv("PLEX_WEBHOOK_SECRET"),
		ArrWebhookSecret:       os.Getenv("ARR_WEBHOOK_SECRET"),
		WebhookSecret:          os.Getenv("WEBHOOK_SECRET"),
		RadarrURL:              os.Getenv("RADARR_URL"),
		RadarrExternalURL:      os.Getenv("RADARR_EXTERNAL_URL"),
		RadarrAPIKey:           os.Getenv("RADARR_API_KEY"),
		SonarrURL:              os.Getenv("SONARR_URL"),
		SonarrExternalURL:      os.Getenv("SONARR_EXTERNAL_URL"),
		SonarrAPIKey:           os.Getenv("SONARR_API_KEY"),
		ProwlarrURL:            os.Getenv("PROWLARR_URL"),
		ProwlarrAPIKey:         os.Getenv("PROWLARR_API_KEY"),
		MetadataLanguage:       envOr("METADATA_LANGUAGE", "fr"),
		DisableBackgroundTasks: os.Getenv("DISABLE_BACKGROUND_TASKS") == "true",
	}

	if keys := os.Getenv("GEMINI_API_KEY"); keys != "" {
		cfg.GeminiAPIKeys = strings.Split(keys, ",")
	}

	if (cfg.GoogleClientID != "" && cfg.GoogleAllowedEmail == "") || (cfg.GoogleClientID == "" && cfg.GoogleAllowedEmail != "") {
		return nil, fmt.Errorf("both GOOGLE_CLIENT_ID and GOOGLE_ALLOWED_EMAIL must be provided if Google OAuth is configured")
	}

	// JWT_SECRET integrity is required if provided via env.
	// If not provided in env, it will be automatically loaded/generated from SQLite settings.
	// 32 bytes is the HMAC-SHA256 block size — shorter keys reduce signature strength.
	if cfg.JWTSecret != "" {
		if cfg.JWTSecret == "dev-secret-change-me" {
			return nil, fmt.Errorf("JWT_SECRET must be changed from the default value")
		}
		if len(cfg.JWTSecret) < 32 {
			return nil, fmt.Errorf("JWT_SECRET must be at least 32 characters (HMAC-SHA256 strength)")
		}
	}

	if cfg.CookieSecure && cfg.JellyfinWebhookSecret == "" && cfg.PlexWebhookSecret == "" && cfg.WebhookSecret == "" {
		return nil, fmt.Errorf("a webhook secret (JELLYFIN_WEBHOOK_SECRET, PLEX_WEBHOOK_SECRET or WEBHOOK_SECRET) is required in production (COOKIE_SECURE=true)")
	}

	if rawCIDRs := strings.TrimSpace(os.Getenv("TRUSTED_PROXY_CIDRS")); rawCIDRs != "" {
		cidrs, err := parseTrustedProxyCIDRs(rawCIDRs)
		if err != nil {
			return nil, err
		}
		cfg.TrustedProxyCIDRs = cidrs
	}

	if rawEmails := strings.TrimSpace(os.Getenv("TRUSTED_PROXY_ALLOWED_EMAILS")); rawEmails != "" {
		for _, part := range strings.Split(rawEmails, ",") {
			if email := strings.TrimSpace(part); email != "" {
				cfg.TrustedProxyAllowedEmails = append(cfg.TrustedProxyAllowedEmails, email)
			}
		}
	}

	if cfg.TrustedProxyHeader != "" {
		if len(cfg.TrustedProxyCIDRs) == 0 {
			return nil, fmt.Errorf("TRUSTED_PROXY_CIDRS must be configured with at least one valid CIDR when TRUSTED_PROXY_HEADER is set")
		}
		if len(cfg.TrustedProxyAllowedEmails) == 0 {
			return nil, fmt.Errorf("TRUSTED_PROXY_ALLOWED_EMAILS must be configured when TRUSTED_PROXY_HEADER is set")
		}
	}

	if cfg.TrustedProxyLogoutURL != "" {
		if err := validateLogoutURL(cfg.TrustedProxyLogoutURL); err != nil {
			return nil, fmt.Errorf("invalid TRUSTED_PROXY_LOGOUT_URL: %w", err)
		}
	}

	return cfg, nil
}

func parseTrustedProxyCIDRs(raw string) ([]net.IPNet, error) {
	var cidrs []net.IPNet
	for _, part := range strings.Split(raw, ",") {
		entry := strings.TrimSpace(part)
		if entry == "" {
			continue
		}
		_, ipNet, err := net.ParseCIDR(entry)
		if err != nil {
			return nil, fmt.Errorf("invalid TRUSTED_PROXY_CIDRS entry %q: %w", entry, err)
		}
		ones, _ := ipNet.Mask.Size()
		if ones == 0 {
			return nil, fmt.Errorf("TRUSTED_PROXY_CIDRS entry %q is too permissive (wildcard /0 not allowed)", entry)
		}
		cidrs = append(cidrs, *ipNet)
	}
	return cidrs, nil
}

func validateLogoutURL(raw string) error {
	if strings.HasPrefix(raw, "/") {
		if strings.HasPrefix(raw, "//") || strings.Contains(raw, "\\") {
			return fmt.Errorf("protocol-relative or backslash paths are not allowed")
		}
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("must be an http(s) URL or relative path")
	}
	return nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
