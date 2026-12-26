package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Soviann/trackarr/internal/config"
	"github.com/Soviann/trackarr/internal/repository"
)

type ArrService struct {
	cfg                *config.Config
	client             *http.Client
	settings           *repository.SettingRepository
	titles             *repository.TitleRepository
	writeDB            *sql.DB
	activityMu         sync.Mutex
	activityCache      *ArrActivityResponse
	activityCacheUntil time.Time
}

func NewArrService(cfg *config.Config, settings *repository.SettingRepository, titles *repository.TitleRepository, writeDB *sql.DB) *ArrService {
	client := &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("too many redirects")
			}
			if len(via) > 0 {
				if apiKey := via[0].Header.Get("X-Api-Key"); apiKey != "" {
					req.Header.Set("X-Api-Key", apiKey)
				}
			}
			return nil
		},
	}
	return &ArrService{
		cfg:      cfg,
		client:   client,
		settings: settings,
		titles:   titles,
		writeDB:  writeDB,
	}
}

func (s *ArrService) getAppConfig(app string) (baseURL string, apiKey string) {
	switch app {
	case "radarr":
		baseURL = s.cfg.RadarrURL
		apiKey = s.cfg.RadarrAPIKey
		if baseURL == "" && s.settings != nil {
			baseURL, _ = s.settings.Get("radarr_url")
		}
		if apiKey == "" && s.settings != nil {
			apiKey, _ = s.settings.Get("radarr_api_key")
		}
	case "sonarr":
		baseURL = s.cfg.SonarrURL
		apiKey = s.cfg.SonarrAPIKey
		if baseURL == "" && s.settings != nil {
			baseURL, _ = s.settings.Get("sonarr_url")
		}
		if apiKey == "" && s.settings != nil {
			apiKey, _ = s.settings.Get("sonarr_api_key")
		}
	}
	return strings.TrimSpace(baseURL), strings.TrimSpace(apiKey)
}

func (s *ArrService) getAppWebBaseURL(app string) string {
	var extURL string
	switch app {
	case "radarr":
		extURL = s.cfg.RadarrExternalURL
		if extURL == "" && s.settings != nil {
			extURL, _ = s.settings.Get(repository.SettingKeyRadarrExternalURL)
		}
	case "sonarr":
		extURL = s.cfg.SonarrExternalURL
		if extURL == "" && s.settings != nil {
			extURL, _ = s.settings.Get(repository.SettingKeySonarrExternalURL)
		}
	}
	extURL = strings.TrimSpace(extURL)
	if extURL != "" {
		return normalizeBaseURL(extURL)
	}
	baseURL, _ := s.getAppConfig(app)
	return normalizeBaseURL(baseURL)
}

func normalizeBaseURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		return raw
	}
	if strings.Contains(raw, ".") && !strings.Contains(raw, ":") && !strings.HasPrefix(raw, "127.") && !strings.HasPrefix(raw, "192.168.") && !strings.HasPrefix(raw, "10.") {
		return "https://" + raw
	}
	return "http://" + raw
}

// ProxyRequest proxies a request to Radarr or Sonarr API.
func (s *ArrService) ProxyRequest(ctx context.Context, app string, method string, path string, body io.Reader) (*http.Response, error) {
	baseURL, apiKey := s.getAppConfig(app)
	if baseURL == "" || apiKey == "" {
		return nil, fmt.Errorf("%s URL or API key not configured", app)
	}

	baseURL = normalizeBaseURL(baseURL)

	fullURL := strings.TrimRight(baseURL, "/") + "/" + strings.TrimLeft(path, "/")
	reqURL, err := url.Parse(fullURL)
	if err != nil {
		return nil, fmt.Errorf("invalid %s URL (%s): %w", app, fullURL, err)
	}

	req, err := http.NewRequestWithContext(ctx, method, reqURL.String(), body)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	req.Header.Set("X-Api-Key", apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	return s.client.Do(req)
}

var (
	// ErrArrEntryNotFound indicates the title could not be found in Radarr or Sonarr.
	ErrArrEntryNotFound = errors.New("title not found in arr")
	// ErrArrSeasonNotFound indicates the requested season does not exist in Sonarr.
	ErrArrSeasonNotFound = errors.New("season not found in sonarr")
)
