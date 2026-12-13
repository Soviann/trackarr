package service

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Soviann/trackarr/internal/config"
	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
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

// PushPayload is the queue payload for arr push tasks.
type PushPayload struct {
	TitleID        int64  `json:"title_id"`
	Monitored      bool   `json:"monitored"`
	Search         bool   `json:"search"`
	RootFolder     string `json:"root_folder"`
	QualityProfile int    `json:"quality_profile"`
}

// SonarrDeletePayload is the queue payload for sonarr deletion tasks.
type SonarrDeletePayload struct {
	TitleID                int64  `json:"title_id"`
	SonarrID               *int64 `json:"sonarr_id,omitempty"`
	TVDBID                 *int64 `json:"tvdb_id,omitempty"`
	DeleteFiles            bool   `json:"delete_files"`
	AddImportListExclusion bool   `json:"add_import_list_exclusion"`
}

// RadarrDeletePayload is the payload for Radarr deletion tasks.
type RadarrDeletePayload struct {
	TitleID            int64  `json:"title_id"`
	RadarrID           *int64 `json:"radarr_id,omitempty"`
	TMDBID             *int64 `json:"tmdb_id,omitempty"`
	DeleteFiles        bool   `json:"delete_files"`
	AddImportExclusion bool   `json:"add_import_exclusion"`
}

// EnqueuePush enqueues an arr push task and saves the arr_ignored state if pushing is bypassed.
func (s *ArrService) EnqueuePush(ctx context.Context, app string, payload PushPayload) error {
	return database.WithTxContext(ctx, s.writeDB, func(tx *sql.Tx) error {
		if app == "ignore" {
			arrIgnored := true
			update := repository.TitleUpdate{
				ArrIgnored: &arrIgnored,
			}
			if err := repository.NewTitleWriter(tx).Update(ctx, payload.TitleID, update); err != nil {
				return fmt.Errorf("update arr_ignored: %w", err)
			}
			return nil
		}

		taskType := model.TaskTypeRadarrPush
		if app == "sonarr" {
			taskType = model.TaskTypeSonarrPush
		} else if app != "radarr" {
			return fmt.Errorf("unknown arr app: %s", app)
		}

		b, _ := json.Marshal(payload)
		dedup := strconv.FormatInt(payload.TitleID, 10)
		_, err := repository.NewTaskWriter(tx).Enqueue(ctx, taskType, string(b), &dedup)
		if err != nil {
			return fmt.Errorf("enqueue push task: %w", err)
		}

		return nil
	})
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

// PushTitle pushes a title to Radarr or Sonarr directly and updates its radarr_id / sonarr_id.
func (s *ArrService) PushTitle(ctx context.Context, titleID int64, payload PushPayload) (int64, error) {
	if s.titles == nil {
		return 0, fmt.Errorf("titles repository not configured on arr service")
	}

	title, err := s.titles.GetByID(titleID)
	if err != nil {
		return 0, fmt.Errorf("get title %d: %w", titleID, err)
	}

	var app string
	externalID := ""
	var lookupEndpoint string
	if title.Type == model.TitleTypeMovie {
		app = "radarr"
		if title.TMDBID == nil || *title.TMDBID == 0 {
			return 0, fmt.Errorf("TMDB ID not found for title %d (required for Radarr)", titleID)
		}
		externalID = fmt.Sprintf("term=tmdb:%d", *title.TMDBID)
		lookupEndpoint = "/api/v3/movie/lookup?"
	} else {
		app = "sonarr"
		if title.TVDBID == nil || *title.TVDBID == 0 {
			return 0, fmt.Errorf("TVDB ID not found for title %d (required for Sonarr)", titleID)
		}
		externalID = fmt.Sprintf("term=tvdb:%d", *title.TVDBID)
		lookupEndpoint = "/api/v3/series/lookup?"
	}

	// Fetch existing entry from Arr
	resp, err := s.ProxyRequest(ctx, app, "GET", lookupEndpoint+externalID, nil)
	if err != nil {
		return 0, fmt.Errorf("lookup %s: %w", app, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return 0, fmt.Errorf("%s lookup returned %d: %s", app, resp.StatusCode, string(body))
	}

	var lookupResults []map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&lookupResults); err != nil {
		return 0, fmt.Errorf("decode lookup %s: %w", app, err)
	}
	if len(lookupResults) == 0 {
		return 0, fmt.Errorf("%s lookup returned no results for %s", app, externalID)
	}
	lookupResult := lookupResults[0]
	arrIDFloat, exists := lookupResult["id"].(float64)
	if exists && arrIDFloat > 0 {
		arrID := int64(arrIDFloat)
		// Title already exists in Radarr/Sonarr
		if err := s.saveArrID(ctx, titleID, app, arrID); err != nil {
			return 0, err
		}
		s.cleanupImportExclusion(ctx, app, title)
		return arrID, nil
	}

	// Prepare add payload
	lookupResult["monitored"] = payload.Monitored
	lookupResult["qualityProfileId"] = payload.QualityProfile
	lookupResult["rootFolderPath"] = payload.RootFolder
	lookupResult["addOptions"] = map[string]interface{}{
		"searchForMovie":           payload.Search,
		"searchForMissingEpisodes": payload.Search,
	}

	addBody, err := json.Marshal(lookupResult)
	if err != nil {
		return 0, fmt.Errorf("marshal %s add payload: %w", app, err)
	}

	endpoint := "/api/v3/movie"
	if app == "sonarr" {
		endpoint = "/api/v3/series"
	}

	addResp, err := s.ProxyRequest(ctx, app, "POST", endpoint, bytes.NewBuffer(addBody))
	if err != nil {
		return 0, fmt.Errorf("add %s: %w", app, err)
	}
	defer addResp.Body.Close()

	if addResp.StatusCode != http.StatusCreated && addResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(addResp.Body)
		return 0, fmt.Errorf("%s add returned %d: %s", app, addResp.StatusCode, string(body))
	}

	var addedResult map[string]interface{}
	if err := json.NewDecoder(addResp.Body).Decode(&addedResult); err != nil {
		return 0, fmt.Errorf("decode added %s: %w", app, err)
	}

	arrIDFloat, exists = addedResult["id"].(float64)
	if !exists || arrIDFloat == 0 {
		return 0, fmt.Errorf("%s add did not return an ID", app)
	}

	arrID := int64(arrIDFloat)
	if err := s.saveArrID(ctx, titleID, app, arrID); err != nil {
		return 0, err
	}
	s.cleanupImportExclusion(ctx, app, title)
	return arrID, nil
}

func (s *ArrService) saveArrID(ctx context.Context, titleID int64, app string, arrID int64) error {
	return database.WithTxContext(ctx, s.writeDB, func(tx *sql.Tx) error {
		update := repository.TitleUpdate{}
		switch app {
		case "radarr":
			update.RadarrID = &arrID
		case "sonarr":
			update.SonarrID = &arrID
			update.ClearSonarrDeletedAt = true
			falseVal := false
			update.ArrIgnored = &falseVal
		default:
			return fmt.Errorf("unknown app %q", app)
		}

		if err := repository.NewTitleWriter(tx).Update(ctx, titleID, update); err != nil {
			return fmt.Errorf("update %s_id: %w", app, err)
		}

		return nil
	})
}

func (s *ArrService) clearArrID(ctx context.Context, titleID int64, app string) error {
	return database.WithTxContext(ctx, s.writeDB, func(tx *sql.Tx) error {
		update := repository.TitleUpdate{}
		switch app {
		case "radarr":
			update.ClearRadarrID = true
		case "sonarr":
			update.ClearSonarrID = true
		default:
			return fmt.Errorf("unknown app %q", app)
		}

		if err := repository.NewTitleWriter(tx).Update(ctx, titleID, update); err != nil {
			return fmt.Errorf("clear %s: %w", app, err)
		}

		return nil
	})
}

var (
	// ErrArrEntryNotFound indicates the title could not be found in Radarr or Sonarr.
	ErrArrEntryNotFound = errors.New("title not found in arr")
	// ErrArrSeasonNotFound indicates the requested season does not exist in Sonarr.
	ErrArrSeasonNotFound = errors.New("season not found in sonarr")
)

// ArrSeasonDetails contains live monitoring and episode statistics for a single Sonarr season.
type ArrSeasonDetails struct {
	SeasonNumber      int   `json:"season_number"`
	Monitored         bool  `json:"monitored"`
	EpisodeFileCount  int   `json:"episode_file_count"`
	TotalEpisodeCount int   `json:"total_episode_count"`
	SizeOnDisk        int64 `json:"size_on_disk"`
}

// ArrTitleDetails contains live status and options of a title in Radarr or Sonarr.
type ArrTitleDetails struct {
	App               string             `json:"app"`
	Exists            bool               `json:"exists"`
	ArrID             int64              `json:"arr_id,omitempty"`
	TitleSlug         string             `json:"title_slug,omitempty"`
	WebURL            string             `json:"web_url,omitempty"`
	Status            string             `json:"status,omitempty"`
	Monitored         bool               `json:"monitored"`
	QualityProfileID  int                `json:"quality_profile_id"`
	RootFolderPath    string             `json:"root_folder_path"`
	HasFile           bool               `json:"has_file"`
	SizeOnDisk        int64              `json:"size_on_disk,omitempty"`
	EpisodeFileCount  int                `json:"episode_file_count,omitempty"`
	TotalEpisodeCount int                `json:"total_episode_count,omitempty"`
	Seasons           []ArrSeasonDetails `json:"seasons,omitempty"`
}

func jsonInt(v interface{}) int {
	if f, ok := v.(float64); ok {
		return int(f)
	}
	return 0
}

func jsonInt64(v interface{}) int64 {
	if f, ok := v.(float64); ok {
		return int64(f)
	}
	return 0
}

func extractTotalEpisodeCount(stats map[string]interface{}) int {
	total := jsonInt(stats["totalEpisodeCount"])
	if total == 0 {
		if epCount := jsonInt(stats["episodeCount"]); epCount > 0 {
			total = epCount
		}
	}
	return total
}

func parseArrSeasons(raw interface{}) []ArrSeasonDetails {
	rawSeasons, ok := raw.([]interface{})
	if !ok {
		return nil
	}
	seasons := make([]ArrSeasonDetails, 0, len(rawSeasons))
	for _, item := range rawSeasons {
		sm, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		snF, hasSN := sm["seasonNumber"].(float64)
		if !hasSN {
			continue
		}
		mon, _ := sm["monitored"].(bool)
		var epFiles, epTotal int
		var seasonSize int64
		if sStats, ok := sm["statistics"].(map[string]interface{}); ok {
			epFiles = jsonInt(sStats["episodeFileCount"])
			epTotal = extractTotalEpisodeCount(sStats)
			seasonSize = jsonInt64(sStats["sizeOnDisk"])
		}
		seasons = append(seasons, ArrSeasonDetails{
			SeasonNumber:      int(snF),
			Monitored:         mon,
			EpisodeFileCount:  epFiles,
			TotalEpisodeCount: epTotal,
			SizeOnDisk:        seasonSize,
		})
	}
	sort.Slice(seasons, func(i, j int) bool {
		return seasons[i].SeasonNumber < seasons[j].SeasonNumber
	})
	return seasons
}

func (s *ArrService) buildArrTitleDetails(app string, title *model.Title, arrID int64, arrData map[string]interface{}) *ArrTitleDetails {
	baseURL := s.getAppWebBaseURL(app)

	isRadarr := app == "radarr"
	slug, _ := arrData["titleSlug"].(string)
	status, _ := arrData["status"].(string)
	monitored, _ := arrData["monitored"].(bool)
	qpID := jsonInt(arrData["qualityProfileId"])
	rootFolder, _ := arrData["rootFolderPath"].(string)
	if rootFolder == "" {
		rootFolder, _ = arrData["path"].(string)
	}

	var hasFile bool
	var sizeOnDisk int64
	var episodeFileCount, totalEpisodeCount int
	var seasons []ArrSeasonDetails

	if isRadarr {
		hasFile, _ = arrData["hasFile"].(bool)
		sizeOnDisk = jsonInt64(arrData["sizeOnDisk"])
	} else {
		if stats, ok := arrData["statistics"].(map[string]interface{}); ok {
			episodeFileCount = jsonInt(stats["episodeFileCount"])
			totalEpisodeCount = extractTotalEpisodeCount(stats)
			if episodeFileCount > 0 {
				hasFile = true
			}
			sizeOnDisk = jsonInt64(stats["sizeOnDisk"])
		}
		seasons = parseArrSeasons(arrData["seasons"])
	}

	var webURL string
	if baseURL != "" {
		if isRadarr {
			ref := slug
			if ref == "" && title != nil && title.TMDBID != nil {
				ref = strconv.FormatInt(*title.TMDBID, 10)
			}
			if ref != "" {
				webURL = strings.TrimRight(baseURL, "/") + "/movie/" + ref
			}
		} else if slug != "" {
			webURL = strings.TrimRight(baseURL, "/") + "/series/" + slug
		}
	}

	return &ArrTitleDetails{
		App:               app,
		Exists:            true,
		ArrID:             arrID,
		TitleSlug:         slug,
		WebURL:            webURL,
		Status:            status,
		Monitored:         monitored,
		QualityProfileID:  qpID,
		RootFolderPath:    rootFolder,
		HasFile:           hasFile,
		SizeOnDisk:        sizeOnDisk,
		EpisodeFileCount:  episodeFileCount,
		TotalEpisodeCount: totalEpisodeCount,
		Seasons:           seasons,
	}
}

// GetTitleArrDetails retrieves the live status, options, and direct web URL for a title from Radarr or Sonarr.
func (s *ArrService) GetTitleArrDetails(ctx context.Context, titleID int64) (*ArrTitleDetails, error) {
	if s.titles == nil {
		return nil, fmt.Errorf("titles repository not configured on arr service")
	}

	title, err := s.titles.GetByID(titleID)
	if err != nil {
		return nil, fmt.Errorf("get title %d: %w", titleID, err)
	}

	isRadarr := title.Type == model.TitleTypeMovie
	app := "sonarr"
	savedArrID := title.SonarrID
	itemEndpointPrefix := "/api/v3/series/"
	if isRadarr {
		app = "radarr"
		savedArrID = title.RadarrID
		itemEndpointPrefix = "/api/v3/movie/"
	}

	var arrData map[string]interface{}
	var arrID int64

	// 1. Try to fetch by saved arr ID if present
	if savedArrID != nil && *savedArrID > 0 {
		arrID = *savedArrID
		resp, err := s.ProxyRequest(ctx, app, "GET", fmt.Sprintf("%s%d", itemEndpointPrefix, arrID), nil)
		if err == nil {
			defer resp.Body.Close()
			switch resp.StatusCode {
			case http.StatusOK:
				_ = json.NewDecoder(resp.Body).Decode(&arrData)
			case http.StatusNotFound:
				// Cleared on Arr -> clear locally
				_ = s.clearArrID(ctx, titleID, app)
				arrID = 0
			}
		}
	}

	// 2. If not found by ID, attempt lookup by TMDB / TVDB ID
	if arrData == nil {
		var lookupEndpoint string
		if isRadarr && title.TMDBID != nil && *title.TMDBID > 0 {
			lookupEndpoint = fmt.Sprintf("/api/v3/movie/lookup?term=tmdb:%d", *title.TMDBID)
		} else if !isRadarr && title.TVDBID != nil && *title.TVDBID > 0 {
			lookupEndpoint = fmt.Sprintf("/api/v3/series/lookup?term=tvdb:%d", *title.TVDBID)
		}

		if lookupEndpoint != "" {
			resp, err := s.ProxyRequest(ctx, app, "GET", lookupEndpoint, nil)
			if err == nil {
				defer resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					var results []map[string]interface{}
					if err := json.NewDecoder(resp.Body).Decode(&results); err == nil && len(results) > 0 {
						item := results[0]
						if idF, ok := item["id"].(float64); ok && idF > 0 {
							arrID = int64(idF)
							arrData = item
							_ = s.saveArrID(ctx, titleID, app, arrID)
						}
					}
				}
			}
		}
	}

	// If title doesn't exist on Arr
	if arrData == nil || arrID == 0 {
		return &ArrTitleDetails{
			App:    app,
			Exists: false,
		}, nil
	}

	return s.buildArrTitleDetails(app, title, arrID, arrData), nil
}

// UpdateTitle updates an existing title on Radarr or Sonarr (or pushes it if it didn't exist).
func (s *ArrService) UpdateTitle(ctx context.Context, titleID int64, payload PushPayload) (*ArrTitleDetails, error) {
	current, err := s.GetTitleArrDetails(ctx, titleID)
	if err != nil {
		return nil, err
	}

	if !current.Exists {
		// Not on Arr yet -> Push it
		if _, err := s.PushTitle(ctx, titleID, payload); err != nil {
			return nil, err
		}
		return s.GetTitleArrDetails(ctx, titleID)
	}

	app := current.App
	isRadarr := app == "radarr"
	endpoint := fmt.Sprintf("/api/v3/movie/%d", current.ArrID)
	if !isRadarr {
		endpoint = fmt.Sprintf("/api/v3/series/%d", current.ArrID)
	}

	// Fetch existing full JSON object from Arr
	resp, err := s.ProxyRequest(ctx, app, "GET", endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("fetch %s item %d: %w", app, current.ArrID, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("%s get returned %d: %s", app, resp.StatusCode, string(body))
	}

	var item map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&item); err != nil {
		return nil, fmt.Errorf("decode %s item: %w", app, err)
	}

	// Update configurable options
	item["monitored"] = payload.Monitored
	if payload.QualityProfile > 0 {
		item["qualityProfileId"] = payload.QualityProfile
	}
	if payload.RootFolder != "" {
		item["rootFolderPath"] = payload.RootFolder
	}

	updateBody, err := json.Marshal(item)
	if err != nil {
		return nil, fmt.Errorf("marshal %s update: %w", app, err)
	}

	putEndpoint := "/api/v3/movie"
	if !isRadarr {
		putEndpoint = "/api/v3/series"
	}

	putResp, err := s.ProxyRequest(ctx, app, "PUT", putEndpoint, bytes.NewBuffer(updateBody))
	if err != nil {
		return nil, fmt.Errorf("put %s item: %w", app, err)
	}
	defer putResp.Body.Close()

	if putResp.StatusCode != http.StatusOK && putResp.StatusCode != http.StatusAccepted {
		body, _ := io.ReadAll(putResp.Body)
		return nil, fmt.Errorf("%s update returned %d: %s", app, putResp.StatusCode, string(body))
	}

	// If search requested, trigger Arr search command (best-effort after PUT)
	if payload.Search {
		_ = s.triggerArrSearchCommand(ctx, app, current.ArrID)
	}

	return s.GetTitleArrDetails(ctx, titleID)
}

func (s *ArrService) resolveTitleArrID(ctx context.Context, title *model.Title) (string, int64, error) {
	switch title.Type {
	case model.TitleTypeMovie:
		if title.RadarrID != nil && *title.RadarrID > 0 {
			return "radarr", *title.RadarrID, nil
		}
		if title.TMDBID != nil && *title.TMDBID > 0 {
			arrID, err := s.lookupArrID(ctx, "radarr", *title.TMDBID)
			if err != nil {
				return "radarr", 0, err
			}
			return "radarr", arrID, nil
		}
		return "radarr", 0, nil
	case model.TitleTypeSeries:
		if title.SonarrID != nil && *title.SonarrID > 0 {
			return "sonarr", *title.SonarrID, nil
		}
		if title.TVDBID != nil && *title.TVDBID > 0 {
			arrID, err := s.lookupArrID(ctx, "sonarr", *title.TVDBID)
			if err != nil {
				return "sonarr", 0, err
			}
			return "sonarr", arrID, nil
		}
		return "sonarr", 0, nil
	default:
		return "", 0, fmt.Errorf("unsupported title type %q", title.Type)
	}
}

func (s *ArrService) triggerArrSearchCommand(ctx context.Context, app string, arrID int64) error {
	var cmdBody map[string]interface{}
	switch app {
	case "radarr":
		cmdBody = map[string]interface{}{
			"name":     "MoviesSearch",
			"movieIds": []int64{arrID},
		}
	case "sonarr":
		cmdBody = map[string]interface{}{
			"name":     "SeriesSearch",
			"seriesId": arrID,
		}
	default:
		return fmt.Errorf("unknown arr app %q", app)
	}

	cmdJSON, err := json.Marshal(cmdBody)
	if err != nil {
		return fmt.Errorf("marshal %s search command: %w", app, err)
	}

	resp, err := s.ProxyRequest(ctx, app, http.MethodPost, "/api/v3/command", bytes.NewBuffer(cmdJSON))
	if err != nil {
		return fmt.Errorf("trigger %s search command: %w", app, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusAccepted {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("%s search command returned %d: %s", app, resp.StatusCode, string(body))
	}
	return nil
}

// UpdateSonarrSeasonMonitoring toggles the monitored state of a single season in Sonarr and returns
// the updated ArrTitleDetails built from Sonarr's live state.
func (s *ArrService) UpdateSonarrSeasonMonitoring(ctx context.Context, titleID int64, seasonNumber int, monitored bool) (*ArrTitleDetails, error) {
	if seasonNumber < 0 {
		return nil, fmt.Errorf("invalid season number %d", seasonNumber)
	}
	if s.titles == nil {
		return nil, fmt.Errorf("titles repository not configured on arr service")
	}

	title, err := s.titles.GetByID(titleID)
	if err != nil {
		return nil, fmt.Errorf("get title %d: %w", titleID, err)
	}
	if title.Type != model.TitleTypeSeries {
		return nil, fmt.Errorf("season monitoring is only supported for series")
	}

	_, arrID, err := s.resolveTitleArrID(ctx, title)
	if err != nil {
		return nil, err
	}
	if arrID == 0 {
		return nil, ErrArrEntryNotFound
	}

	resp, err := s.ProxyRequest(ctx, "sonarr", http.MethodGet, fmt.Sprintf("/api/v3/series/%d", arrID), nil)
	if err != nil {
		return nil, fmt.Errorf("fetch sonarr series %d: %w", arrID, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		if title.SonarrID != nil && s.writeDB != nil {
			_ = s.clearArrID(ctx, titleID, "sonarr")
		}
		return nil, ErrArrEntryNotFound
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("sonarr get series %d returned %d: %s", arrID, resp.StatusCode, string(body))
	}

	var seriesData map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&seriesData); err != nil {
		return nil, fmt.Errorf("decode sonarr series %d: %w", arrID, err)
	}

	rawSeasons, _ := seriesData["seasons"].([]interface{})
	seasonFound := false
	for _, item := range rawSeasons {
		sm, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		snF, hasSN := sm["seasonNumber"].(float64)
		if !hasSN {
			continue
		}
		if int(snF) == seasonNumber {
			sm["monitored"] = monitored
			seasonFound = true
			break
		}
	}
	if !seasonFound {
		return nil, ErrArrSeasonNotFound
	}

	updateBody, err := json.Marshal(seriesData)
	if err != nil {
		return nil, fmt.Errorf("marshal sonarr series update: %w", err)
	}

	putResp, err := s.ProxyRequest(ctx, "sonarr", http.MethodPut, "/api/v3/series", bytes.NewBuffer(updateBody))
	if err != nil {
		return nil, fmt.Errorf("put sonarr series: %w", err)
	}
	defer putResp.Body.Close()

	if putResp.StatusCode != http.StatusOK && putResp.StatusCode != http.StatusAccepted {
		body, _ := io.ReadAll(putResp.Body)
		return nil, fmt.Errorf("sonarr update returned %d: %s", putResp.StatusCode, string(body))
	}

	putBody, readErr := io.ReadAll(putResp.Body)
	if readErr == nil && len(bytes.TrimSpace(putBody)) > 0 {
		var updatedSeries map[string]interface{}
		if err := json.Unmarshal(putBody, &updatedSeries); err == nil && updatedSeries != nil {
			idF, hasID := updatedSeries["id"].(float64)
			_, hasSeasons := updatedSeries["seasons"]
			if (hasID && idF > 0) || hasSeasons {
				resolvedID := arrID
				if hasID && idF > 0 {
					resolvedID = int64(idF)
				}
				if (title.SonarrID == nil || *title.SonarrID != resolvedID) && s.writeDB != nil {
					_ = s.saveArrID(ctx, titleID, "sonarr", resolvedID)
				}
				return s.buildArrTitleDetails("sonarr", title, resolvedID, updatedSeries), nil
			}
		}
	}

	if (title.SonarrID == nil || *title.SonarrID != arrID) && s.writeDB != nil {
		_ = s.saveArrID(ctx, titleID, "sonarr", arrID)
	}
	return s.GetTitleArrDetails(ctx, titleID)
}

// SearchTitleInArr triggers a MoviesSearch (Radarr) or SeriesSearch (Sonarr) command for the title.
func (s *ArrService) SearchTitleInArr(ctx context.Context, titleID int64) error {
	if s.titles == nil {
		return fmt.Errorf("titles repository not configured on arr service")
	}

	title, err := s.titles.GetByID(titleID)
	if err != nil {
		return fmt.Errorf("get title %d: %w", titleID, err)
	}

	app, arrID, err := s.resolveTitleArrID(ctx, title)
	if err != nil {
		return err
	}
	if arrID == 0 {
		return ErrArrEntryNotFound
	}

	return s.triggerArrSearchCommand(ctx, app, arrID)
}

// DeleteSeriesFromSonarr deletes a series from Sonarr, purges files if deleteFiles is true,
// records an import list exclusion if addImportListExclusion is true, and clears local sonarr_id,
// title/episode downloaded_at, and sets or clears sonarr_deleted_at accordingly.
func (s *ArrService) DeleteSeriesFromSonarr(ctx context.Context, payload SonarrDeletePayload) error {
	var arrID int64
	if payload.SonarrID != nil && *payload.SonarrID > 0 {
		arrID = *payload.SonarrID
	} else if payload.TVDBID != nil && *payload.TVDBID > 0 {
		var err error
		arrID, err = s.lookupArrID(ctx, "sonarr", *payload.TVDBID)
		if err != nil {
			return err
		}
	}

	if arrID == 0 {
		// Series does not exist in Sonarr; clean up local deletion state.
		if payload.TitleID > 0 {
			return s.clearSonarrDeletionState(ctx, payload.TitleID, payload.AddImportListExclusion)
		}
		return nil
	}

	deletePath := fmt.Sprintf("/api/v3/series/%d?deleteFiles=%t&addImportListExclusion=%t",
		arrID, payload.DeleteFiles, payload.AddImportListExclusion)

	resp, err := s.ProxyRequest(ctx, "sonarr", "DELETE", deletePath, nil)
	if err != nil {
		return fmt.Errorf("delete series from sonarr: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotFound {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("sonarr delete returned %d: %s", resp.StatusCode, string(body))
	}

	if payload.TitleID > 0 {
		return s.clearSonarrDeletionState(ctx, payload.TitleID, payload.AddImportListExclusion)
	}

	return nil
}

// DeleteMovieFromRadarr deletes a movie from Radarr, purges files if deleteFiles is true,
// records an import exclusion if addImportExclusion is true, and clears local radarr_id and downloaded_at.
func (s *ArrService) DeleteMovieFromRadarr(ctx context.Context, payload RadarrDeletePayload) error {
	var arrID int64
	if payload.RadarrID != nil && *payload.RadarrID > 0 {
		arrID = *payload.RadarrID
	} else if payload.TMDBID != nil && *payload.TMDBID > 0 {
		var err error
		arrID, err = s.lookupArrID(ctx, "radarr", *payload.TMDBID)
		if err != nil {
			return err
		}
	}

	if arrID == 0 {
		// Movie does not exist in Radarr; clear local radarr_id and downloaded_at.
		if payload.TitleID > 0 {
			return s.clearRadarrDeletionState(ctx, payload.TitleID)
		}
		return nil
	}

	deletePath := fmt.Sprintf("/api/v3/movie/%d?deleteFiles=%t&addImportExclusion=%t",
		arrID, payload.DeleteFiles, payload.AddImportExclusion)

	resp, err := s.ProxyRequest(ctx, "radarr", "DELETE", deletePath, nil)
	if err != nil {
		return fmt.Errorf("delete movie from radarr: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotFound {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("radarr delete returned %d: %s", resp.StatusCode, string(body))
	}

	if payload.TitleID > 0 {
		return s.clearRadarrDeletionState(ctx, payload.TitleID)
	}

	return nil
}

func (s *ArrService) lookupArrID(ctx context.Context, app string, externalID int64) (int64, error) {
	var endpoints []string
	switch app {
	case "radarr":
		endpoints = []string{
			fmt.Sprintf("/api/v3/movie?tmdbId=%d", externalID),
			fmt.Sprintf("/api/v3/movie/lookup?term=tmdb:%d", externalID),
		}
	case "sonarr":
		endpoints = []string{
			fmt.Sprintf("/api/v3/series?tvdbId=%d", externalID),
			fmt.Sprintf("/api/v3/series/lookup?term=tvdb:%d", externalID),
		}
	default:
		return 0, fmt.Errorf("unknown arr app %q", app)
	}

	for _, endpoint := range endpoints {
		arrID, err := s.fetchArrIDFromEndpoint(ctx, app, endpoint)
		if err != nil {
			return 0, err
		}
		if arrID > 0 {
			return arrID, nil
		}
	}

	return 0, nil
}

func (s *ArrService) fetchArrIDFromEndpoint(ctx context.Context, app, endpoint string) (int64, error) {
	resp, err := s.ProxyRequest(ctx, app, "GET", endpoint, nil)
	if err != nil {
		return 0, fmt.Errorf("lookup in %s (%s): %w", app, endpoint, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return 0, nil
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return 0, fmt.Errorf("%s lookup (%s) returned %d: %s", app, endpoint, resp.StatusCode, string(body))
	}

	var items []map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&items); err != nil {
		return 0, fmt.Errorf("decode %s lookup (%s): %w", app, endpoint, err)
	}
	if len(items) > 0 {
		if idF, ok := items[0]["id"].(float64); ok && idF > 0 {
			return int64(idF), nil
		}
	}
	return 0, nil
}

func (s *ArrService) clearSonarrDeletionState(ctx context.Context, titleID int64, addImportListExclusion bool) error {
	if s.writeDB == nil {
		return fmt.Errorf("write database not configured on arr service")
	}
	return database.WithTxContext(ctx, s.writeDB, func(tx *sql.Tx) error {
		update := repository.TitleUpdate{
			ClearSonarrID:     true,
			ClearDownloadedAt: true,
		}
		if addImportListExclusion {
			update.SetSonarrDeletedAt = true
		} else {
			update.ClearSonarrDeletedAt = true
		}
		if err := repository.NewTitleWriter(tx).Update(ctx, titleID, update); err != nil {
			return fmt.Errorf("clear sonarr deletion state: %w", err)
		}
		if err := repository.NewEpisodeWriter(tx).ClearDownloadedForTitle(ctx, titleID); err != nil {
			return fmt.Errorf("clear sonarr episode downloaded state: %w", err)
		}
		return nil
	})
}

func (s *ArrService) clearRadarrDeletionState(ctx context.Context, titleID int64) error {
	if s.writeDB == nil {
		return fmt.Errorf("write database not configured on arr service")
	}
	return database.WithTxContext(ctx, s.writeDB, func(tx *sql.Tx) error {
		update := repository.TitleUpdate{
			ClearRadarrID:     true,
			ClearDownloadedAt: true,
		}
		if err := repository.NewTitleWriter(tx).Update(ctx, titleID, update); err != nil {
			return fmt.Errorf("clear radarr deletion state: %w", err)
		}
		return nil
	})
}

// DeleteTitleFromArr removes a title from either Radarr or Sonarr based on its type / IDs.
func (s *ArrService) DeleteTitleFromArr(ctx context.Context, title *model.Title, deleteFiles bool) error {
	if title == nil {
		return nil
	}
	if title.Type == model.TitleTypeMovie {
		if title.RadarrID != nil && *title.RadarrID > 0 {
			return s.DeleteMovieFromRadarr(ctx, RadarrDeletePayload{
				TitleID:     title.ID,
				RadarrID:    title.RadarrID,
				TMDBID:      title.TMDBID,
				DeleteFiles: deleteFiles,
			})
		}
	} else {
		if title.SonarrID != nil && *title.SonarrID > 0 {
			return s.DeleteSeriesFromSonarr(ctx, SonarrDeletePayload{
				TitleID:     title.ID,
				SonarrID:    title.SonarrID,
				TVDBID:      title.TVDBID,
				DeleteFiles: deleteFiles,
			})
		}
	}
	return nil
}

func (s *ArrService) cleanupImportExclusion(ctx context.Context, app string, title *model.Title) {
	if title == nil {
		return
	}
	switch app {
	case "sonarr":
		if title.TVDBID != nil && *title.TVDBID > 0 {
			s.removeSonarrImportListExclusion(ctx, *title.TVDBID)
		}
	case "radarr":
		if title.TMDBID != nil && *title.TMDBID > 0 {
			s.removeRadarrImportExclusion(ctx, *title.TMDBID)
		}
	}
}

// removeSonarrImportListExclusion removes an import list exclusion for the given TVDB ID if one exists.
func (s *ArrService) removeSonarrImportListExclusion(ctx context.Context, tvdbID int64) {
	s.removeImportExclusion(ctx, "sonarr", "/api/v3/importlistexclusion", "tvdbId", tvdbID)
}

// removeRadarrImportExclusion removes an import exclusion for the given TMDB ID if one exists.
func (s *ArrService) removeRadarrImportExclusion(ctx context.Context, tmdbID int64) {
	s.removeImportExclusion(ctx, "radarr", "/api/v3/exclusions", "tmdbId", tmdbID)
}

func (s *ArrService) removeImportExclusion(ctx context.Context, app, endpoint, idField string, externalID int64) {
	resp, err := s.ProxyRequest(ctx, app, "GET", endpoint, nil)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return
	}

	var exclusions []map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&exclusions); err != nil {
		return
	}

	for _, item := range exclusions {
		extF, ok := item[idField].(float64)
		if ok && int64(extF) == externalID {
			if idF, ok := item["id"].(float64); ok && idF > 0 {
				delResp, err := s.ProxyRequest(ctx, app, "DELETE", fmt.Sprintf("%s/%d", endpoint, int64(idF)), nil)
				if err == nil && delResp != nil {
					_ = delResp.Body.Close()
				}
			}
		}
	}
}

// ArrReconcileSummary reports changes applied by ReconcileLibrary.
type ArrReconcileSummary struct {
	MoviesLinked    int `json:"movies_linked"`
	MoviesCleared   int `json:"movies_cleared"`
	SeriesLinked    int `json:"series_linked"`
	SeriesCleared   int `json:"series_cleared"`
	EpisodesUpdated int `json:"episodes_updated"`
}

type radarrMovieItem struct {
	ID      int64 `json:"id"`
	TMDBID  int64 `json:"tmdbId"`
	HasFile bool  `json:"hasFile"`
}

type sonarrSeriesItem struct {
	ID     int64 `json:"id"`
	TVDBID int64 `json:"tvdbId"`
}

type sonarrEpisodeItem struct {
	SeasonNumber  int  `json:"seasonNumber"`
	EpisodeNumber int  `json:"episodeNumber"`
	HasFile       bool `json:"hasFile"`
}

// EnqueueReconcile enqueues a deduplicated background reconciliation task.
func (s *ArrService) EnqueueReconcile(ctx context.Context) (bool, error) {
	var enqueued bool
	err := database.WithTxContext(ctx, s.writeDB, func(tx *sql.Tx) error {
		dedup := string(model.TaskTypeArrReconcile)
		id, err := repository.NewTaskWriter(tx).Enqueue(ctx, model.TaskTypeArrReconcile, "{}", &dedup)
		if err != nil {
			return err
		}
		enqueued = id > 0
		return nil
	})
	return enqueued, err
}

// ReconcileLibrary synchronizes radarr_id, sonarr_id, and downloaded_at with Radarr/Sonarr.
func (s *ArrService) ReconcileLibrary(ctx context.Context) (*ArrReconcileSummary, error) {
	summary := &ArrReconcileSummary{}
	allTitles, err := s.titles.ListAll()
	if err != nil {
		return nil, fmt.Errorf("list titles for arr reconcile: %w", err)
	}

	if radarrURL, radarrKey := s.getAppConfig("radarr"); radarrURL != "" && radarrKey != "" {
		if err := s.reconcileRadarr(ctx, allTitles, summary); err != nil {
			return nil, err
		}
	}
	if sonarrURL, sonarrKey := s.getAppConfig("sonarr"); sonarrURL != "" && sonarrKey != "" {
		if err := s.reconcileSonarr(ctx, allTitles, summary); err != nil {
			return nil, err
		}
	}
	return summary, nil
}

func (s *ArrService) reconcileRadarr(ctx context.Context, titles []model.Title, summary *ArrReconcileSummary) error {
	resp, err := s.ProxyRequest(ctx, "radarr", "GET", "/api/v3/movie", nil)
	if err != nil {
		return fmt.Errorf("fetch radarr movies: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("radarr /api/v3/movie returned %d", resp.StatusCode)
	}

	var movies []radarrMovieItem
	if err := json.NewDecoder(resp.Body).Decode(&movies); err != nil {
		return fmt.Errorf("decode radarr movies: %w", err)
	}

	byID := make(map[int64]radarrMovieItem, len(movies))
	byTMDB := make(map[int64]radarrMovieItem, len(movies))
	for _, m := range movies {
		if m.ID > 0 {
			byID[m.ID] = m
		}
		if m.TMDBID > 0 {
			byTMDB[m.TMDBID] = m
		}
	}

	now := time.Now().UTC()
	return database.WithTxContext(ctx, s.writeDB, func(tx *sql.Tx) error {
		tw := repository.NewTitleWriter(tx)
		for _, t := range titles {
			if t.Type != model.TitleTypeMovie {
				continue
			}
			var match *radarrMovieItem
			if t.RadarrID != nil {
				if m, ok := byID[*t.RadarrID]; ok {
					match = &m
				}
			}
			if match == nil && t.TMDBID != nil {
				if m, ok := byTMDB[*t.TMDBID]; ok {
					match = &m
				}
			}

			if match == nil {
				if t.RadarrID != nil || t.DownloadedAt != nil {
					if err := tw.Update(ctx, t.ID, repository.TitleUpdate{
						ClearRadarrID:     t.RadarrID != nil,
						ClearDownloadedAt: t.DownloadedAt != nil,
					}); err != nil {
						return err
					}
					if t.RadarrID != nil {
						summary.MoviesCleared++
					}
				}
				continue
			}

			upd := repository.TitleUpdate{}
			changed := false
			if t.RadarrID == nil || *t.RadarrID != match.ID {
				id := match.ID
				upd.RadarrID = &id
				changed = true
				summary.MoviesLinked++
			}
			if match.HasFile && t.DownloadedAt == nil {
				upd.DownloadedAt = &now
				changed = true
			} else if !match.HasFile && t.DownloadedAt != nil {
				upd.ClearDownloadedAt = true
				changed = true
			}
			if changed {
				if err := tw.Update(ctx, t.ID, upd); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func (s *ArrService) reconcileSonarr(ctx context.Context, titles []model.Title, summary *ArrReconcileSummary) error {
	resp, err := s.ProxyRequest(ctx, "sonarr", "GET", "/api/v3/series", nil)
	if err != nil {
		return fmt.Errorf("fetch sonarr series: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("sonarr /api/v3/series returned %d", resp.StatusCode)
	}

	var series []sonarrSeriesItem
	if err := json.NewDecoder(resp.Body).Decode(&series); err != nil {
		return fmt.Errorf("decode sonarr series: %w", err)
	}

	byID := make(map[int64]sonarrSeriesItem, len(series))
	byTVDB := make(map[int64]sonarrSeriesItem, len(series))
	for _, sr := range series {
		if sr.ID > 0 {
			byID[sr.ID] = sr
		}
		if sr.TVDBID > 0 {
			byTVDB[sr.TVDBID] = sr
		}
	}

	type seriesEpSync struct {
		titleID  int64
		episodes []sonarrEpisodeItem
	}
	var epSyncs []seriesEpSync

	// Fetch episode file status before opening the write transaction.
	for _, t := range titles {
		if t.Type != model.TitleTypeSeries {
			continue
		}
		if t.Status != model.TitleStatusWatching && t.Status != model.TitleStatusPlanToWatch {
			continue
		}
		var sonarrID int64
		if t.SonarrID != nil {
			if sr, ok := byID[*t.SonarrID]; ok {
				sonarrID = sr.ID
			}
		}
		if sonarrID == 0 && t.TVDBID != nil {
			if sr, ok := byTVDB[*t.TVDBID]; ok {
				sonarrID = sr.ID
			}
		}
		if sonarrID == 0 {
			continue
		}
		epResp, err := s.ProxyRequest(ctx, "sonarr", "GET", fmt.Sprintf("/api/v3/episode?seriesId=%d", sonarrID), nil)
		if err != nil {
			continue
		}
		if epResp.StatusCode == http.StatusOK {
			var eps []sonarrEpisodeItem
			if err := json.NewDecoder(epResp.Body).Decode(&eps); err == nil {
				epSyncs = append(epSyncs, seriesEpSync{titleID: t.ID, episodes: eps})
			}
		}
		_ = epResp.Body.Close()
	}

	now := time.Now().UTC()
	return database.WithTxContext(ctx, s.writeDB, func(tx *sql.Tx) error {
		tw := repository.NewTitleWriter(tx)
		ew := repository.NewEpisodeWriter(tx)

		for _, t := range titles {
			if t.Type != model.TitleTypeSeries {
				continue
			}
			var match *sonarrSeriesItem
			if t.SonarrID != nil {
				if sr, ok := byID[*t.SonarrID]; ok {
					match = &sr
				}
			}
			if match == nil && t.TVDBID != nil {
				if sr, ok := byTVDB[*t.TVDBID]; ok {
					match = &sr
				}
			}
			if match == nil {
				if t.SonarrID != nil {
					if err := tw.Update(ctx, t.ID, repository.TitleUpdate{
						ClearSonarrID:     true,
						ClearDownloadedAt: t.DownloadedAt != nil,
					}); err != nil {
						return err
					}
					if err := ew.ClearDownloadedForTitle(ctx, t.ID); err != nil {
						return err
					}
					summary.SeriesCleared++
				}
				continue
			}
			if t.SonarrID == nil || *t.SonarrID != match.ID {
				id := match.ID
				if err := tw.Update(ctx, t.ID, repository.TitleUpdate{SonarrID: &id}); err != nil {
					return err
				}
				summary.SeriesLinked++
			}
		}

		for _, syncItem := range epSyncs {
			for _, ep := range syncItem.episodes {
				if ep.SeasonNumber < 0 || ep.EpisodeNumber <= 0 {
					continue
				}
				if ep.HasFile {
					if _, err := ew.MarkDownloadedBySeasonAndEpisode(ctx, syncItem.titleID, ep.SeasonNumber, ep.EpisodeNumber, now); err == nil {
						summary.EpisodesUpdated++
					}
				} else {
					if err := ew.ClearDownloadedBySeasonAndEpisode(ctx, syncItem.titleID, ep.SeasonNumber, ep.EpisodeNumber); err == nil {
						summary.EpisodesUpdated++
					}
				}
			}
		}
		return nil
	})
}

const (
	arrActivityTimeout  = 4 * time.Second
	arrActivityCacheTTL = 15 * time.Second
)

type ArrHealthIssue struct {
	Source  string `json:"source"`
	Type    string `json:"type"`
	Message string `json:"message"`
	WikiURL string `json:"wiki_url,omitempty"`
}

type ArrAppStatus struct {
	Configured bool             `json:"configured"`
	Reachable  bool             `json:"reachable"`
	Error      string           `json:"error,omitempty"`
	Health     []ArrHealthIssue `json:"health"`
}

type ArrQueueItem struct {
	App                   string  `json:"app"`
	ID                    int64   `json:"id"`
	TitleID               *int64  `json:"title_id,omitempty"`
	Title                 string  `json:"title"`
	Status                string  `json:"status"`
	TrackedDownloadStatus string  `json:"tracked_download_status,omitempty"`
	TrackedDownloadState  string  `json:"tracked_download_state,omitempty"`
	ProgressPercent       float64 `json:"progress_percent"`
	SizeBytes             int64   `json:"size_bytes"`
	SizeLeftBytes         int64   `json:"size_left_bytes"`
	TimeLeft              string  `json:"time_left,omitempty"`
	EstimatedCompletion   string  `json:"estimated_completion_at,omitempty"`
	Protocol              string  `json:"protocol,omitempty"`
	DownloadClient        string  `json:"download_client,omitempty"`
	SeasonNumber          *int    `json:"season_number,omitempty"`
	EpisodeNumber         *int    `json:"episode_number,omitempty"`
	EpisodeTitle          string  `json:"episode_title,omitempty"`
	ErrorMessage          string  `json:"error_message,omitempty"`
}

type ArrActivityResponse struct {
	Radarr    ArrAppStatus   `json:"radarr"`
	Sonarr    ArrAppStatus   `json:"sonarr"`
	Queue     []ArrQueueItem `json:"queue"`
	FetchedAt time.Time      `json:"fetched_at"`
}

type arrQueuePayload struct {
	Records []arrQueueRecord `json:"records"`
}

type arrQueueRecord struct {
	ID                    int64   `json:"id"`
	MovieID               *int64  `json:"movieId"`
	SeriesID              *int64  `json:"seriesId"`
	Title                 string  `json:"title"`
	Status                string  `json:"status"`
	TrackedDownloadStatus string  `json:"trackedDownloadStatus"`
	TrackedDownloadState  string  `json:"trackedDownloadState"`
	Size                  float64 `json:"size"`
	SizeLeft              float64 `json:"sizeleft"`
	TimeLeft              string  `json:"timeleft"`
	EstimatedCompletion   string  `json:"estimatedCompletionTime"`
	Protocol              string  `json:"protocol"`
	DownloadClient        string  `json:"downloadClient"`
	ErrorMessage          string  `json:"errorMessage"`
	Movie                 *struct {
		ID     int64  `json:"id"`
		TMDBID int64  `json:"tmdbId"`
		Title  string `json:"title"`
	} `json:"movie"`
	Series *struct {
		ID     int64  `json:"id"`
		TVDBID int64  `json:"tvdbId"`
		Title  string `json:"title"`
	} `json:"series"`
	Episode *struct {
		SeasonNumber  int    `json:"seasonNumber"`
		EpisodeNumber int    `json:"episodeNumber"`
		Title         string `json:"title"`
	} `json:"episode"`
}

type arrHealthRecord struct {
	Source  string `json:"source"`
	Type    string `json:"type"`
	Message string `json:"message"`
	WikiURL string `json:"wikiUrl"`
}

// GetActiveQueue queries Radarr and Sonarr queues and health endpoints in parallel
// with a 4s per-request timeout and a 15s in-memory cache.
func (s *ArrService) GetActiveQueue(ctx context.Context) (*ArrActivityResponse, error) {
	if s == nil {
		return &ArrActivityResponse{
			Radarr:    ArrAppStatus{Health: []ArrHealthIssue{}},
			Sonarr:    ArrAppStatus{Health: []ArrHealthIssue{}},
			Queue:     []ArrQueueItem{},
			FetchedAt: time.Now().UTC(),
		}, nil
	}

	s.activityMu.Lock()
	if s.activityCache != nil && time.Now().Before(s.activityCacheUntil) {
		cached := *s.activityCache
		cached.Queue = cloneSlice(s.activityCache.Queue)
		cached.Radarr.Health = cloneSlice(s.activityCache.Radarr.Health)
		cached.Sonarr.Health = cloneSlice(s.activityCache.Sonarr.Health)
		s.activityMu.Unlock()
		return &cached, nil
	}
	s.activityMu.Unlock()

	radarrURL, radarrKey := s.getAppConfig("radarr")
	sonarrURL, sonarrKey := s.getAppConfig("sonarr")

	res := &ArrActivityResponse{
		Radarr:    ArrAppStatus{Configured: radarrURL != "" && radarrKey != "", Health: []ArrHealthIssue{}},
		Sonarr:    ArrAppStatus{Configured: sonarrURL != "" && sonarrKey != "", Health: []ArrHealthIssue{}},
		Queue:     []ArrQueueItem{},
		FetchedAt: time.Now().UTC(),
	}

	var (
		wg         sync.WaitGroup
		mu         sync.Mutex
		radarrRecs []arrQueueRecord
		sonarrRecs []arrQueueRecord
	)

	fetchApp := func(app string, queuePath string, statusOut *ArrAppStatus, recsOut *[]arrQueueRecord) {
		defer wg.Done()
		reqCtx, cancel := context.WithTimeout(ctx, arrActivityTimeout)
		defer cancel()

		var innerWG sync.WaitGroup
		var qErr, hErr error
		var recs []arrQueueRecord
		var health []ArrHealthIssue

		innerWG.Add(2)
		go func() {
			defer innerWG.Done()
			resp, err := s.ProxyRequest(reqCtx, app, "GET", queuePath, nil)
			if err != nil {
				qErr = err
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				qErr = fmt.Errorf("status %d", resp.StatusCode)
				return
			}
			var payload arrQueuePayload
			if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
				qErr = fmt.Errorf("decode queue: %w", err)
				return
			}
			recs = payload.Records
		}()

		go func() {
			defer innerWG.Done()
			resp, err := s.ProxyRequest(reqCtx, app, "GET", "/api/v3/health", nil)
			if err != nil {
				hErr = err
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				hErr = fmt.Errorf("health status %d", resp.StatusCode)
				return
			}
			var rawHealth []arrHealthRecord
			if err := json.NewDecoder(resp.Body).Decode(&rawHealth); err != nil {
				hErr = fmt.Errorf("decode health: %w", err)
				return
			}
			health = make([]ArrHealthIssue, 0, len(rawHealth))
			for _, h := range rawHealth {
				health = append(health, ArrHealthIssue{
					Source:  h.Source,
					Type:    strings.ToLower(h.Type),
					Message: h.Message,
					WikiURL: h.WikiURL,
				})
			}
		}()

		innerWG.Wait()

		mu.Lock()
		defer mu.Unlock()
		if qErr != nil && hErr != nil {
			statusOut.Reachable = false
			statusOut.Error = qErr.Error()
			return
		}
		statusOut.Reachable = true
		if qErr != nil {
			statusOut.Error = qErr.Error()
		} else if hErr != nil {
			statusOut.Error = hErr.Error()
		}
		if health != nil {
			statusOut.Health = health
		}
		*recsOut = recs
	}

	if res.Radarr.Configured {
		wg.Add(1)
		go fetchApp("radarr", "/api/v3/queue?pageSize=50&includeUnknownMovieItems=false", &res.Radarr, &radarrRecs)
	}
	if res.Sonarr.Configured {
		wg.Add(1)
		go fetchApp("sonarr", "/api/v3/queue?pageSize=50&includeUnknownSeriesItems=false", &res.Sonarr, &sonarrRecs)
	}
	wg.Wait()

	if len(radarrRecs) > 0 || len(sonarrRecs) > 0 {
		byRadarr, bySonarr, byTMDB, byTVDB := s.buildTitleLookupMaps()
		for _, rec := range radarrRecs {
			item := mapArrQueueRecord("radarr", rec)
			if rec.MovieID != nil {
				if tid, ok := byRadarr[*rec.MovieID]; ok {
					item.TitleID = &tid
				}
			}
			if item.TitleID == nil && rec.Movie != nil && rec.Movie.TMDBID > 0 {
				if tid, ok := byTMDB[rec.Movie.TMDBID]; ok {
					item.TitleID = &tid
				}
			}
			res.Queue = append(res.Queue, item)
		}
		for _, rec := range sonarrRecs {
			item := mapArrQueueRecord("sonarr", rec)
			if rec.SeriesID != nil {
				if tid, ok := bySonarr[*rec.SeriesID]; ok {
					item.TitleID = &tid
				}
			}
			if item.TitleID == nil && rec.Series != nil && rec.Series.TVDBID > 0 {
				if tid, ok := byTVDB[rec.Series.TVDBID]; ok {
					item.TitleID = &tid
				}
			}
			res.Queue = append(res.Queue, item)
		}
	}

	s.activityMu.Lock()
	s.activityCache = &ArrActivityResponse{
		Radarr:    res.Radarr,
		Sonarr:    res.Sonarr,
		Queue:     cloneSlice(res.Queue),
		FetchedAt: res.FetchedAt,
	}
	s.activityCache.Radarr.Health = cloneSlice(res.Radarr.Health)
	s.activityCache.Sonarr.Health = cloneSlice(res.Sonarr.Health)
	s.activityCacheUntil = time.Now().Add(arrActivityCacheTTL)
	s.activityMu.Unlock()

	return res, nil
}

// cloneSlice returns a non-nil shallow copy of src so JSON serialization always emits [] rather than null.
func cloneSlice[T any](src []T) []T {
	out := make([]T, len(src))
	copy(out, src)
	return out
}

func (s *ArrService) buildTitleLookupMaps() (byRadarr, bySonarr, byTMDB, byTVDB map[int64]int64) {
	byRadarr = make(map[int64]int64)
	bySonarr = make(map[int64]int64)
	byTMDB = make(map[int64]int64)
	byTVDB = make(map[int64]int64)
	if s.titles == nil {
		return
	}
	titles, err := s.titles.ListAll()
	if err != nil {
		return
	}
	for _, t := range titles {
		if t.RadarrID != nil && *t.RadarrID > 0 {
			byRadarr[*t.RadarrID] = t.ID
		}
		if t.SonarrID != nil && *t.SonarrID > 0 {
			bySonarr[*t.SonarrID] = t.ID
		}
		if t.TMDBID != nil && *t.TMDBID > 0 {
			byTMDB[*t.TMDBID] = t.ID
		}
		if t.TVDBID != nil && *t.TVDBID > 0 {
			byTVDB[*t.TVDBID] = t.ID
		}
	}
	return
}

func mapArrQueueRecord(app string, rec arrQueueRecord) ArrQueueItem {
	size := int64(rec.Size)
	sizeLeft := int64(rec.SizeLeft)
	var pct float64
	if rec.Size > 0 {
		pct = math.Round(((rec.Size-rec.SizeLeft)/rec.Size)*1000) / 10
		if pct < 0 {
			pct = 0
		} else if pct > 100 {
			pct = 100
		}
	}

	title := rec.Title
	if rec.Movie != nil && rec.Movie.Title != "" {
		title = rec.Movie.Title
	} else if rec.Series != nil && rec.Series.Title != "" {
		title = rec.Series.Title
	}

	item := ArrQueueItem{
		App:                   app,
		ID:                    rec.ID,
		Title:                 title,
		Status:                rec.Status,
		TrackedDownloadStatus: rec.TrackedDownloadStatus,
		TrackedDownloadState:  rec.TrackedDownloadState,
		ProgressPercent:       pct,
		SizeBytes:             size,
		SizeLeftBytes:         sizeLeft,
		TimeLeft:              rec.TimeLeft,
		EstimatedCompletion:   rec.EstimatedCompletion,
		Protocol:              rec.Protocol,
		DownloadClient:        rec.DownloadClient,
		ErrorMessage:          rec.ErrorMessage,
	}
	if rec.Episode != nil {
		sNum := rec.Episode.SeasonNumber
		eNum := rec.Episode.EpisodeNumber
		item.SeasonNumber = &sNum
		item.EpisodeNumber = &eNum
		item.EpisodeTitle = rec.Episode.Title
	}
	return item
}
