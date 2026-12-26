package service

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"
)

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
