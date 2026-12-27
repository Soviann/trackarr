package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Soviann/trackarr/internal/version"
)

// Client handles HTTP communication with the Trackarr REST API.
type Client struct {
	baseURL    string
	apiKey     string
	httpClient *http.Client
}

// NewClient initializes a Trackarr API client with the given base URL and API key.
func NewClient(baseURL, apiKey string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	baseURL = strings.TrimRight(baseURL, "/")
	return &Client{
		baseURL: baseURL,
		apiKey:  apiKey,
		httpClient: &http.Client{
			Timeout: timeout,
		},
	}
}

func (c *Client) do(ctx context.Context, method, endpoint string, body any, target any) error {
	_, err := c.doWithStatus(ctx, method, endpoint, body, target)
	return err
}

func (c *Client) doWithStatus(ctx context.Context, method, endpoint string, body any, target any) (int, error) {
	var bodyReader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return 0, fmt.Errorf("marshal request body: %w", err)
		}
		bodyReader = bytes.NewReader(data)
	}

	reqURL := c.baseURL + endpoint
	req, err := http.NewRequestWithContext(ctx, method, reqURL, bodyReader)
	if err != nil {
		return 0, fmt.Errorf("create request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("User-Agent", "trackarr-mcp/"+version.Version)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("network request failed: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, fmt.Errorf("read response body: %w", err)
	}

	if resp.StatusCode >= 400 {
		var errResp struct {
			Error   string `json:"error"`
			Message string `json:"message"`
			Code    string `json:"code"`
		}
		if jsonErr := json.Unmarshal(respBytes, &errResp); jsonErr == nil && (errResp.Error != "" || errResp.Message != "") {
			errMsg := errResp.Message
			if errMsg == "" {
				errMsg = errResp.Error
			}
			return resp.StatusCode, fmt.Errorf("HTTP %d: %s", resp.StatusCode, errMsg)
		}
		return resp.StatusCode, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}

	if resp.StatusCode != http.StatusNoContent && target != nil && len(bytes.TrimSpace(respBytes)) > 0 {
		if err := json.Unmarshal(respBytes, target); err != nil {
			return resp.StatusCode, fmt.Errorf("unmarshal response body: %w", err)
		}
	}
	return resp.StatusCode, nil
}

// CompactTitle represents a token-compacted summary of a title for LLM context efficiency.
type CompactTitle struct {
	ID        int64   `json:"id"`
	Name      string  `json:"name"`
	Type      string  `json:"type"`
	Year      int     `json:"year,omitempty"`
	Status    string  `json:"status"`
	MyRating  *int    `json:"my_rating,omitempty"`
	CoverURL  *string `json:"cover_url,omitempty"`
	IMDBID    *string `json:"imdb_id,omitempty"`
	TMDBID    *int64  `json:"tmdb_id,omitempty"`
	TVDBID    *int64  `json:"tvdb_id,omitempty"`
	AniListID *int64  `json:"anilist_id,omitempty"`
	Progress  string  `json:"progress,omitempty"`
}

// RawTitle matches the JSON returned by /api/titles endpoints.
type RawTitle struct {
	ID              int64          `json:"id"`
	Type            string         `json:"type"`
	IsAnime         bool           `json:"is_anime"`
	Year            int            `json:"year"`
	Status          string         `json:"status"`
	MyRating        *int           `json:"my_rating"`
	PersonalNotes   *string        `json:"personal_notes"`
	Overview        *string        `json:"overview"`
	Genres          *string        `json:"genres"`
	CoverURL        *string        `json:"cover_url"`
	IMDBID          *string        `json:"imdb_id"`
	TMDBID          *int64         `json:"tmdb_id"`
	TVDBID          *int64         `json:"tvdb_id"`
	AniListID       *int64         `json:"anilist_id"`
	Names           []RawTitleName `json:"names"`
	Seasons         []RawSeason    `json:"seasons"`
	WatchedEpisodes int            `json:"watched_episodes"`
	TotalEpisodes   int            `json:"total_episodes"`
}

type RawTitleName struct {
	Name      string `json:"name"`
	Language  string `json:"language"`
	IsPrimary bool   `json:"is_primary"`
}

type RawSeason struct {
	ID           int64        `json:"id"`
	SeasonNumber int          `json:"season_number"`
	Name         *string      `json:"name"`
	Episodes     []RawEpisode `json:"episodes"`
}

type RawEpisode struct {
	ID            int64   `json:"id"`
	EpisodeNumber int     `json:"episode_number"`
	Name          *string `json:"name"`
	AirDate       *string `json:"air_date"`
	Watched       bool    `json:"watched"`
}

// TitleDetail is a formatted title detail for deep inspection.
type TitleDetail struct {
	ID            int64           `json:"id"`
	Name          string          `json:"name"`
	Type          string          `json:"type"`
	Year          int             `json:"year,omitempty"`
	Status        string          `json:"status"`
	MyRating      *int            `json:"my_rating,omitempty"`
	PersonalNotes *string         `json:"personal_notes,omitempty"`
	Overview      *string         `json:"overview,omitempty"`
	Genres        *string         `json:"genres,omitempty"`
	CoverURL      *string         `json:"cover_url,omitempty"`
	ExternalIDs   map[string]any  `json:"external_ids,omitempty"`
	Aliases       []string        `json:"aliases,omitempty"`
	Progress      string          `json:"progress,omitempty"`
	Seasons       []CompactSeason `json:"seasons,omitempty"`
}

type CompactSeason struct {
	SeasonNumber    int              `json:"season_number"`
	Name            *string          `json:"name,omitempty"`
	TotalEpisodes   int              `json:"total_episodes"`
	WatchedEpisodes int              `json:"watched_episodes"`
	Episodes        []CompactEpisode `json:"episodes,omitempty"`
}

type CompactEpisode struct {
	ID            int64   `json:"id"`
	EpisodeNumber int     `json:"episode_number"`
	Name          *string `json:"name,omitempty"`
	AirDate       *string `json:"air_date,omitempty"`
	Watched       bool    `json:"watched"`
}

func (r *RawTitle) PrimaryName() string {
	for _, n := range r.Names {
		if n.IsPrimary {
			return n.Name
		}
	}
	if len(r.Names) > 0 {
		return r.Names[0].Name
	}
	return "Untitled"
}

func (r *RawTitle) ToCompact() CompactTitle {
	c := CompactTitle{
		ID:        r.ID,
		Name:      r.PrimaryName(),
		Type:      r.Type,
		Year:      r.Year,
		Status:    r.Status,
		MyRating:  r.MyRating,
		CoverURL:  r.CoverURL,
		IMDBID:    r.IMDBID,
		TMDBID:    r.TMDBID,
		TVDBID:    r.TVDBID,
		AniListID: r.AniListID,
	}
	if r.Type == "series" && r.TotalEpisodes > 0 {
		c.Progress = fmt.Sprintf("%d/%d episodes", r.WatchedEpisodes, r.TotalEpisodes)
	}
	return c
}

func (r *RawTitle) ToDetail() TitleDetail {
	ext := make(map[string]any)
	if r.IMDBID != nil && *r.IMDBID != "" {
		ext["imdb_id"] = *r.IMDBID
	}
	if r.TMDBID != nil && *r.TMDBID != 0 {
		ext["tmdb_id"] = *r.TMDBID
	}
	if r.TVDBID != nil && *r.TVDBID != 0 {
		ext["tvdb_id"] = *r.TVDBID
	}
	if r.AniListID != nil && *r.AniListID != 0 {
		ext["anilist_id"] = *r.AniListID
	}

	var aliases []string
	primary := r.PrimaryName()
	for _, n := range r.Names {
		if n.Name != primary {
			aliases = append(aliases, n.Name)
		}
	}

	var seasons []CompactSeason
	for _, s := range r.Seasons {
		cs := CompactSeason{
			SeasonNumber:  s.SeasonNumber,
			Name:          s.Name,
			TotalEpisodes: len(s.Episodes),
		}
		watchedCount := 0
		for _, ep := range s.Episodes {
			if ep.Watched {
				watchedCount++
			}
			cs.Episodes = append(cs.Episodes, CompactEpisode(ep))
		}
		cs.WatchedEpisodes = watchedCount
		seasons = append(seasons, cs)
	}

	progress := ""
	if r.Type == "series" && r.TotalEpisodes > 0 {
		progress = fmt.Sprintf("%d/%d episodes watched", r.WatchedEpisodes, r.TotalEpisodes)
	}

	return TitleDetail{
		ID:            r.ID,
		Name:          primary,
		Type:          r.Type,
		Year:          r.Year,
		Status:        r.Status,
		MyRating:      r.MyRating,
		PersonalNotes: r.PersonalNotes,
		Overview:      r.Overview,
		Genres:        r.Genres,
		CoverURL:      r.CoverURL,
		ExternalIDs:   ext,
		Aliases:       aliases,
		Progress:      progress,
		Seasons:       seasons,
	}
}

// SearchResult wraps list response from Trackarr.
type SearchResult struct {
	Titles []CompactTitle `json:"titles"`
	Total  int            `json:"total"`
}

// SearchTitles queries titles with optional filtering and pagination.
func (c *Client) SearchTitles(ctx context.Context, query, titleType, status string, limit int) (*SearchResult, error) {
	if limit <= 0 {
		limit = 20
	}
	params := url.Values{}
	if query != "" {
		params.Set("search", query)
	}
	if titleType != "" {
		params.Set("type", titleType)
	}
	if status != "" {
		params.Set("status", status)
	}
	params.Set("limit", strconv.Itoa(limit))

	endpoint := "/api/titles?" + params.Encode()

	var raw struct {
		Titles []RawTitle `json:"titles"`
		Total  int        `json:"total"`
	}

	if err := c.do(ctx, http.MethodGet, endpoint, nil, &raw); err != nil {
		return nil, err
	}

	res := &SearchResult{
		Total:  raw.Total,
		Titles: make([]CompactTitle, len(raw.Titles)),
	}
	for i := range raw.Titles {
		res.Titles[i] = raw.Titles[i].ToCompact()
	}
	return res, nil
}

// GetTitle fetches a complete title by its Trackarr ID.
func (c *Client) GetTitle(ctx context.Context, id int64) (*TitleDetail, error) {
	endpoint := fmt.Sprintf("/api/titles/%d", id)
	var raw RawTitle
	if err := c.do(ctx, http.MethodGet, endpoint, nil, &raw); err != nil {
		return nil, err
	}
	detail := raw.ToDetail()
	return &detail, nil
}

// ContinueWatchingItem represents an in-progress series.
type ContinueWatchingItem struct {
	ID              int64   `json:"id"`
	Name            string  `json:"name"`
	Type            string  `json:"type"`
	WatchedEpisodes int     `json:"watched_episodes"`
	TotalEpisodes   int     `json:"total_episodes"`
	LastWatchedAt   *string `json:"last_watched_at,omitempty"`
	NextEpisode     *struct {
		ID            int64   `json:"id"`
		SeasonNumber  int     `json:"season_number"`
		EpisodeNumber int     `json:"episode_number"`
		Name          *string `json:"name,omitempty"`
		AirDate       *string `json:"air_date,omitempty"`
	} `json:"next_episode,omitempty"`
}

// GetContinueWatching returns the list of in-progress series.
func (c *Client) GetContinueWatching(ctx context.Context) ([]ContinueWatchingItem, error) {
	var items []ContinueWatchingItem
	if err := c.do(ctx, http.MethodGet, "/api/titles/continue-watching", nil, &items); err != nil {
		return nil, err
	}
	return items, nil
}

// ResolveResult represents resolution of an external URL.
type ResolveResult struct {
	FoundInLibrary bool          `json:"found_in_library"`
	LibraryTitle   *CompactTitle `json:"library_title,omitempty"`
	ResolvedInfo   any           `json:"resolved_info,omitempty"`
}

// ResolveURL looks up an external URL in the library first, falling back to online pipeline resolution.
func (c *Client) ResolveURL(ctx context.Context, rawURL string) (*ResolveResult, error) {
	// First check if already present in library via search
	searchRes, err := c.SearchTitles(ctx, rawURL, "", "", 1)
	if err == nil && len(searchRes.Titles) > 0 {
		return &ResolveResult{
			FoundInLibrary: true,
			LibraryTitle:   &searchRes.Titles[0],
		}, nil
	}

	// Not in library; resolve online via pipeline endpoint
	params := url.Values{}
	params.Set("q", rawURL)
	endpoint := "/api/titles/resolve?" + params.Encode()

	var resolved any
	if err := c.do(ctx, http.MethodGet, endpoint, nil, &resolved); err != nil {
		return nil, err
	}

	return &ResolveResult{
		FoundInLibrary: false,
		ResolvedInfo:   resolved,
	}, nil
}

// GetStats returns summary library statistics.
func (c *Client) GetStats(ctx context.Context) (map[string]any, error) {
	var stats map[string]any
	if err := c.do(ctx, http.MethodGet, "/api/stats", nil, &stats); err != nil {
		return nil, err
	}
	return stats, nil
}

// BatchCreateItem represents one item to ingest.
type BatchCreateItem struct {
	Title     string  `json:"title"`
	Type      string  `json:"type,omitempty"`
	Year      int     `json:"year,omitempty"`
	URL       string  `json:"url,omitempty"`
	IMDBID    *string `json:"imdb_id,omitempty"`
	TMDBID    *int64  `json:"tmdb_id,omitempty"`
	TVDBID    *int64  `json:"tvdb_id,omitempty"`
	AniListID *int64  `json:"anilist_id,omitempty"`
	IsAnime   bool    `json:"is_anime,omitempty"`
	Status    string  `json:"status,omitempty"`
}

// BatchCreateResult represents the response of /api/titles/batch.
type BatchCreateResult struct {
	Total    int                     `json:"total"`
	Created  int                     `json:"created"`
	Existing int                     `json:"existing"`
	Failed   int                     `json:"failed"`
	Items    []BatchCreateResultItem `json:"items"`
}

// BatchCreateResultItem is one entry in BatchCreateResult.
type BatchCreateResultItem struct {
	Index   int    `json:"index"`
	TitleID *int64 `json:"title_id,omitempty"`
	Title   string `json:"title,omitempty"`
	Status  string `json:"status"` // "created", "existing", "error"
	Error   string `json:"error,omitempty"`
}

// BatchAddTitles ingests up to 100 titles in a single atomic request.
func (c *Client) BatchAddTitles(ctx context.Context, items []BatchCreateItem) (*BatchCreateResult, error) {
	wrapper := struct {
		Items []BatchCreateItem `json:"items"`
	}{
		Items: items,
	}

	var res BatchCreateResult
	if err := c.do(ctx, http.MethodPost, "/api/titles/batch", wrapper, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// AddTitle adds a single title using the atomic batch ingestion endpoint.
func (c *Client) AddTitle(ctx context.Context, item BatchCreateItem) (*BatchCreateResultItem, error) {
	res, err := c.BatchAddTitles(ctx, []BatchCreateItem{item})
	if err != nil {
		return nil, err
	}
	if len(res.Items) == 0 {
		return nil, fmt.Errorf("server returned empty result")
	}
	return &res.Items[0], nil
}

// TitleUpdatePayload contains fields for title PATCH updates.
type TitleUpdatePayload struct {
	Status        *string `json:"status,omitempty"`
	MyRating      *int    `json:"my_rating,omitempty"`
	PersonalNotes *string `json:"personal_notes,omitempty"`
	IsAnime       *bool   `json:"is_anime,omitempty"`
	ArrIgnored    *bool   `json:"arr_ignored,omitempty"`
}

// UpdateTitle updates properties of an existing title.
func (c *Client) UpdateTitle(ctx context.Context, id int64, payload TitleUpdatePayload) (*CompactTitle, error) {
	endpoint := fmt.Sprintf("/api/titles/%d", id)
	var raw RawTitle
	if err := c.do(ctx, http.MethodPatch, endpoint, payload, &raw); err != nil {
		return nil, err
	}
	compact := raw.ToCompact()
	return &compact, nil
}

const maxBatchWatchPayloadBytes = 32768

// BatchWatchEpisodes marks multiple episodes watched or unwatched in one request.
func (c *Client) BatchWatchEpisodes(ctx context.Context, titleID int64, episodeIDs []int64, watched bool) (*CompactTitle, error) {
	if titleID <= 0 {
		return nil, fmt.Errorf("parameter 'title_id' must be a positive integer")
	}
	if len(episodeIDs) == 0 {
		return nil, fmt.Errorf("parameter 'episode_ids' must contain at least one episode ID")
	}
	for _, epID := range episodeIDs {
		if epID <= 0 {
			return nil, fmt.Errorf("parameter 'episode_ids' must contain only positive integers")
		}
	}

	payload := struct {
		EpisodeIDs []int64 `json:"episode_ids"`
		Watched    bool    `json:"watched"`
	}{
		EpisodeIDs: episodeIDs,
		Watched:    watched,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal batch watch payload: %w", err)
	}
	if len(encoded) > maxBatchWatchPayloadBytes {
		return nil, fmt.Errorf("batch watch payload exceeds %d bytes (%d bytes); split episode_ids into smaller batches", maxBatchWatchPayloadBytes, len(encoded))
	}

	endpoint := fmt.Sprintf("/api/titles/%d/episodes/batch-watch", titleID)
	var raw RawTitle
	if err := c.do(ctx, http.MethodPost, endpoint, json.RawMessage(encoded), &raw); err != nil {
		return nil, err
	}
	compact := raw.ToCompact()
	return &compact, nil
}

// SetEpisodeWatched marks an episode watched or unwatched.
func (c *Client) SetEpisodeWatched(ctx context.Context, titleID, episodeID int64, watched bool) error {
	_, err := c.BatchWatchEpisodes(ctx, titleID, []int64{episodeID}, watched)
	return err
}

// DeleteTitle removes a title from the library.
func (c *Client) DeleteTitle(ctx context.Context, id int64) error {
	endpoint := fmt.Sprintf("/api/titles/%d", id)
	return c.do(ctx, http.MethodDelete, endpoint, nil, nil)
}

// PushToArr pushes a title to Radarr or Sonarr.
func (c *Client) PushToArr(ctx context.Context, id int64) (int64, error) {
	endpoint := fmt.Sprintf("/api/arr/push/%d", id)
	var res struct {
		Status string `json:"status"`
		ArrID  int64  `json:"arr_id"`
	}
	if err := c.do(ctx, http.MethodPost, endpoint, nil, &res); err != nil {
		return 0, err
	}
	return res.ArrID, nil
}

// GetUpcoming returns upcoming calendar events within the next `days` days.
func (c *Client) GetUpcoming(ctx context.Context, days int, mediaType string) (map[string]any, error) {
	if days <= 0 {
		days = 7
	}
	if days > 90 {
		days = 90
	}
	now := time.Now().UTC()
	start := now.Format("2006-01-02")
	end := now.AddDate(0, 0, days).Format("2006-01-02")

	var events []map[string]any
	endpoint := fmt.Sprintf("/api/calendar/events?start=%s&end=%s", url.QueryEscape(start), url.QueryEscape(end))
	if err := c.do(ctx, http.MethodGet, endpoint, nil, &events); err != nil {
		return nil, err
	}

	if mediaType != "" && mediaType != "all" {
		filtered := make([]map[string]any, 0, len(events))
		for _, ev := range events {
			if mediaType == "anime" {
				if isAnime, ok := ev["is_anime"].(bool); ok && isAnime {
					filtered = append(filtered, ev)
				}
				continue
			}
			if t, ok := ev["type"].(string); ok && strings.EqualFold(t, mediaType) {
				filtered = append(filtered, ev)
			}
		}
		events = filtered
	}

	return map[string]any{
		"start":  start,
		"end":    end,
		"count":  len(events),
		"events": events,
	}, nil
}

// GetActivePlayback returns the active playback session or {"status": "idle"}.
func (c *Client) GetActivePlayback(ctx context.Context) (map[string]any, error) {
	var session map[string]any
	if err := c.do(ctx, http.MethodGet, "/api/playback/active", nil, &session); err != nil {
		return nil, err
	}
	if len(session) == 0 {
		return map[string]any{"status": "idle"}, nil
	}
	return session, nil
}

// ResolveEpisodeID resolves an episode ID from a title by season/episode number or next unwatched.
func (c *Client) ResolveEpisodeID(ctx context.Context, titleID int64, seasonNum, episodeNum *int, nextUnwatched bool) (int64, int, int, error) {
	var raw RawTitle
	if err := c.do(ctx, http.MethodGet, fmt.Sprintf("/api/titles/%d", titleID), nil, &raw); err != nil {
		return 0, 0, 0, err
	}

	if nextUnwatched {
		for _, s := range raw.Seasons {
			if s.SeasonNumber == 0 {
				continue
			}
			for _, ep := range s.Episodes {
				if !ep.Watched {
					return ep.ID, s.SeasonNumber, ep.EpisodeNumber, nil
				}
			}
		}
		return 0, 0, 0, fmt.Errorf("no unwatched episodes found for title %d", titleID)
	}

	if seasonNum == nil || episodeNum == nil {
		return 0, 0, 0, fmt.Errorf("either episode_id, next_unwatched=true, or both season_number and episode_number are required")
	}

	for _, s := range raw.Seasons {
		if s.SeasonNumber == *seasonNum {
			for _, ep := range s.Episodes {
				if ep.EpisodeNumber == *episodeNum {
					return ep.ID, s.SeasonNumber, ep.EpisodeNumber, nil
				}
			}
		}
	}
	return 0, 0, 0, fmt.Errorf("episode S%02dE%02d not found for title %d", *seasonNum, *episodeNum, titleID)
}

// PersonSearchResult represents a cast or crew match across the library.
type PersonSearchResult struct {
	Name       string   `json:"name"`
	Roles      []string `json:"roles"`
	TitleCount int      `json:"title_count"`
}

// SearchPeople searches cast and crew across the Trackarr library.
func (c *Client) SearchPeople(ctx context.Context, search string, limit int) ([]PersonSearchResult, error) {
	params := url.Values{}
	if search != "" {
		params.Set("search", search)
	}
	if limit > 0 {
		if limit > 50 {
			limit = 50
		}
		params.Set("limit", strconv.Itoa(limit))
	}
	endpoint := "/api/people"
	if encoded := params.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}

	var results []PersonSearchResult
	if err := c.do(ctx, http.MethodGet, endpoint, nil, &results); err != nil {
		return nil, err
	}
	if results == nil {
		results = []PersonSearchResult{}
	}
	return results, nil
}

// CompactPersonCollectionItem is a token-compacted library work in a person's radar.
type CompactPersonCollectionItem struct {
	Title       CompactTitle `json:"title"`
	Roles       []string     `json:"roles"`
	Characters  []string     `json:"characters,omitempty"`
	Jobs        []string     `json:"jobs,omitempty"`
	ReleaseDate string       `json:"release_date,omitempty"`
}

// CompactPersonMissingWork is a token-compacted missing TMDB credit in a person's radar.
type CompactPersonMissingWork struct {
	TMDBID       int64    `json:"tmdb_id"`
	Type         string   `json:"type"`
	Title        string   `json:"title"`
	ReleaseDate  string   `json:"release_date,omitempty"`
	Year         int      `json:"year,omitempty"`
	VoteAverage  float64  `json:"vote_average,omitempty"`
	IsAnime      bool     `json:"is_anime,omitempty"`
	Roles        []string `json:"roles"`
	Characters   []string `json:"characters,omitempty"`
	Jobs         []string `json:"jobs,omitempty"`
	EpisodeCount int      `json:"episode_count,omitempty"`
}

// CompactPersonRadar represents a token-compacted filmography radar response.
type CompactPersonRadar struct {
	Query          string                        `json:"query"`
	Person         map[string]any                `json:"person,omitempty"`
	TMDBConfigured bool                          `json:"tmdb_configured"`
	TMDBAvailable  bool                          `json:"tmdb_available"`
	Stats          map[string]any                `json:"stats"`
	Collection     []CompactPersonCollectionItem `json:"collection"`
	Missing        []CompactPersonMissingWork    `json:"missing"`
}

type rawPersonRadarResponse struct {
	Query          string         `json:"query"`
	Person         map[string]any `json:"person"`
	TMDBConfigured bool           `json:"tmdb_configured"`
	TMDBAvailable  bool           `json:"tmdb_available"`
	Stats          map[string]any `json:"stats"`
	Collection     []struct {
		Title       RawTitle `json:"title"`
		Roles       []string `json:"roles"`
		Characters  []string `json:"characters"`
		Jobs        []string `json:"jobs"`
		ReleaseDate string   `json:"release_date"`
	} `json:"collection"`
	Missing []CompactPersonMissingWork `json:"missing"`
}

// GetPersonRadar fetches the filmography radar for a person by name.
func (c *Client) GetPersonRadar(ctx context.Context, name string) (*CompactPersonRadar, error) {
	endpoint := "/api/person/" + url.PathEscape(name)
	var raw rawPersonRadarResponse
	if err := c.do(ctx, http.MethodGet, endpoint, nil, &raw); err != nil {
		return nil, err
	}

	collection := make([]CompactPersonCollectionItem, 0, len(raw.Collection))
	for _, item := range raw.Collection {
		collection = append(collection, CompactPersonCollectionItem{
			Title:       item.Title.ToCompact(),
			Roles:       item.Roles,
			Characters:  item.Characters,
			Jobs:        item.Jobs,
			ReleaseDate: item.ReleaseDate,
		})
	}
	missing := raw.Missing
	if missing == nil {
		missing = []CompactPersonMissingWork{}
	}

	return &CompactPersonRadar{
		Query:          raw.Query,
		Person:         raw.Person,
		TMDBConfigured: raw.TMDBConfigured,
		TMDBAvailable:  raw.TMDBAvailable,
		Stats:          raw.Stats,
		Collection:     collection,
		Missing:        missing,
	}, nil
}

// WatchEventEntry represents a single watch event within a title's watch history.
type WatchEventEntry struct {
	ID        int64  `json:"id"`
	Source    string `json:"source"`
	CreatedAt string `json:"created_at"`
}

// EpisodeHistory represents grouped watch history for a movie or TV episode.
type EpisodeHistory struct {
	EpisodeID     *int64            `json:"episode_id,omitempty"`
	EpisodeName   *string           `json:"episode_name,omitempty"`
	SeasonNumber  *int              `json:"season_number,omitempty"`
	EpisodeNumber *int              `json:"episode_number,omitempty"`
	WatchCount    int               `json:"watch_count"`
	LastWatchedAt string            `json:"last_watched_at"`
	AllWatches    []string          `json:"watches"`
	Events        []WatchEventEntry `json:"events"`
}

// GetTitleHistory fetches watch history grouped by episode (or movie) for a title.
func (c *Client) GetTitleHistory(ctx context.Context, titleID int64) ([]EpisodeHistory, error) {
	endpoint := fmt.Sprintf("/api/titles/%d/history", titleID)
	var history []EpisodeHistory
	if err := c.do(ctx, http.MethodGet, endpoint, nil, &history); err != nil {
		return nil, err
	}
	if history == nil {
		history = []EpisodeHistory{}
	}
	return history, nil
}

// RewatchPayload specifies parameters for recording a manual rewatch.
type RewatchPayload struct {
	Scope     string `json:"scope,omitempty"`
	SeasonID  int64  `json:"season_id,omitempty"`
	EpisodeID int64  `json:"episode_id,omitempty"`
	WatchedAt string `json:"watched_at,omitempty"`
}

// RecordRewatch records a manual rewatch on a completed title.
func (c *Client) RecordRewatch(ctx context.Context, titleID int64, payload RewatchPayload) (*CompactTitle, error) {
	endpoint := fmt.Sprintf("/api/titles/%d/rewatch", titleID)
	var raw RawTitle
	if err := c.do(ctx, http.MethodPost, endpoint, payload, &raw); err != nil {
		return nil, err
	}
	compact := raw.ToCompact()
	return &compact, nil
}

// GetArrTitleStatus fetches Radarr/Sonarr status details for a specific title.
func (c *Client) GetArrTitleStatus(ctx context.Context, titleID int64) (map[string]any, error) {
	endpoint := fmt.Sprintf("/api/arr/title/%d", titleID)
	var details map[string]any
	if err := c.do(ctx, http.MethodGet, endpoint, nil, &details); err != nil {
		return nil, err
	}
	return details, nil
}

// GetArrActivity fetches the live Radarr/Sonarr download queue and health status.
func (c *Client) GetArrActivity(ctx context.Context) (map[string]any, error) {
	var activity map[string]any
	if err := c.do(ctx, http.MethodGet, "/api/arr/activity", nil, &activity); err != nil {
		return nil, err
	}
	return activity, nil
}

// SetSonarrSeasonMonitoring updates the monitored state of a Sonarr season.
func (c *Client) SetSonarrSeasonMonitoring(ctx context.Context, titleID int64, seasonNumber int, monitored bool) (map[string]any, error) {
	endpoint := fmt.Sprintf("/api/arr/title/%d/seasons/%d", titleID, seasonNumber)
	payload := struct {
		Monitored bool `json:"monitored"`
	}{
		Monitored: monitored,
	}
	var details map[string]any
	if err := c.do(ctx, http.MethodPut, endpoint, payload, &details); err != nil {
		return nil, err
	}
	return details, nil
}

// TriggerArrSearch triggers a Radarr MoviesSearch or Sonarr SeriesSearch for a title.
func (c *Client) TriggerArrSearch(ctx context.Context, titleID int64) error {
	endpoint := fmt.Sprintf("/api/arr/title/%d/search", titleID)
	return c.do(ctx, http.MethodPost, endpoint, nil, nil)
}

// CompactRelease represents a token-compacted Prowlarr release entry.
type CompactRelease struct {
	Title           string  `json:"title"`
	CleanTitle      string  `json:"clean_title"`
	Year            int     `json:"year,omitempty"`
	Type            string  `json:"type"`
	Size            int64   `json:"size"`
	PublishDate     string  `json:"publish_date"`
	Seeders         int     `json:"seeders"`
	Leechers        int     `json:"leechers"`
	Indexer         string  `json:"indexer"`
	TMDBID          int64   `json:"tmdb_id,omitempty"`
	IMDBID          string  `json:"imdb_id,omitempty"`
	ExistingTitleID *int64  `json:"existing_title_id,omitempty"`
	ExistingStatus  *string `json:"existing_status,omitempty"`
}

// ListReleases fetches recent releases from Prowlarr.
func (c *Client) ListReleases(ctx context.Context, releaseType, query string, refresh bool, limit int) ([]CompactRelease, error) {
	params := url.Values{}
	if releaseType != "" {
		params.Set("type", releaseType)
	}
	if q := strings.TrimSpace(query); q != "" {
		params.Set("q", q)
	}
	if refresh {
		params.Set("refresh", "true")
	}
	endpoint := "/api/releases"
	if encoded := params.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}

	var raw []CompactRelease
	if err := c.do(ctx, http.MethodGet, endpoint, nil, &raw); err != nil {
		return nil, err
	}
	if raw == nil {
		raw = []CompactRelease{}
	}
	if limit <= 0 {
		limit = 25
	}
	if limit > 100 {
		limit = 100
	}
	if len(raw) > limit {
		raw = raw[:limit]
	}
	return raw, nil
}

func validateMediaFilterType(mediaType string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(mediaType))
	switch normalized {
	case "", "all":
		return "", nil
	case "movie", "series", "anime":
		return normalized, nil
	default:
		return "", fmt.Errorf("parameter 'type' must be one of all, movie, series, anime")
	}
}

// CompactCalendarEvent represents a token-compacted calendar event omitting heavy display fields.
type CompactCalendarEvent struct {
	ID             string  `json:"id"`
	TitleID        int64   `json:"title_id"`
	TitleName      string  `json:"title_name"`
	Type           string  `json:"type"`
	IsAnime        bool    `json:"is_anime"`
	AirDate        string  `json:"air_date"`
	EpisodeID      *int64  `json:"episode_id,omitempty"`
	SeasonNumber   *int    `json:"season_number,omitempty"`
	EpisodeNumber  *int    `json:"episode_number,omitempty"`
	EpisodeName    *string `json:"episode_name,omitempty"`
	NextAirEpisode *string `json:"next_air_episode,omitempty"`
	Status         string  `json:"status"`
	SonarrID       *int64  `json:"sonarr_id,omitempty"`
	RadarrID       *int64  `json:"radarr_id,omitempty"`
}

// GetCalendarEvents fetches calendar events for an optional YYYY-MM-DD date range and media type filter.
func (c *Client) GetCalendarEvents(ctx context.Context, start, end, mediaType string) ([]CompactCalendarEvent, error) {
	start = strings.TrimSpace(start)
	end = strings.TrimSpace(end)
	if start != "" {
		if _, err := time.Parse("2006-01-02", start); err != nil {
			return nil, fmt.Errorf("parameter 'start' must be in YYYY-MM-DD format")
		}
	}
	if end != "" {
		if _, err := time.Parse("2006-01-02", end); err != nil {
			return nil, fmt.Errorf("parameter 'end' must be in YYYY-MM-DD format")
		}
	}
	if start != "" && end != "" && start > end {
		return nil, fmt.Errorf("parameter 'start' must be on or before 'end'")
	}

	normalizedType, err := validateMediaFilterType(mediaType)
	if err != nil {
		return nil, err
	}

	params := url.Values{}
	if start != "" {
		params.Set("start", start)
	}
	if end != "" {
		params.Set("end", end)
	}
	// Omit ?type= when empty or "all" because CalendarHandler.GetEvents has no "all" case.
	if normalizedType != "" {
		params.Set("type", normalizedType)
	}

	endpoint := "/api/calendar/events"
	if encoded := params.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}

	var events []CompactCalendarEvent
	if err := c.do(ctx, http.MethodGet, endpoint, nil, &events); err != nil {
		return nil, err
	}
	if events == nil {
		events = []CompactCalendarEvent{}
	}
	return events, nil
}

// CompactDiscoveryItem represents a token-compacted TMDB recommendation or trending item.
type CompactDiscoveryItem struct {
	TMDBID        int64   `json:"tmdb_id"`
	MediaType     string  `json:"media_type"`
	Type          string  `json:"type"`
	Title         string  `json:"title"`
	OriginalTitle string  `json:"original_title,omitempty"`
	ReleaseDate   string  `json:"release_date,omitempty"`
	Year          int     `json:"year"`
	VoteAverage   float64 `json:"vote_average"`
	Popularity    float64 `json:"popularity"`
	IsAnime       bool    `json:"is_anime"`
	InLibrary     bool    `json:"in_library"`
	LocalTitleID  *int64  `json:"local_title_id,omitempty"`
	Status        *string `json:"status,omitempty"`
	MyRating      *int    `json:"my_rating,omitempty"`
	IMDBID        *string `json:"imdb_id,omitempty"`
	RadarrID      *int64  `json:"radarr_id,omitempty"`
	SonarrID      *int64  `json:"sonarr_id,omitempty"`
}

// GetRecommendations fetches TMDB recommendations reconciled against the local library for a title ID.
func (c *Client) GetRecommendations(ctx context.Context, titleID int64) ([]CompactDiscoveryItem, error) {
	if titleID <= 0 {
		return nil, fmt.Errorf("parameter 'id' must be a positive integer")
	}
	endpoint := fmt.Sprintf("/api/titles/%d/recommendations", titleID)
	var items []CompactDiscoveryItem
	if err := c.do(ctx, http.MethodGet, endpoint, nil, &items); err != nil {
		return nil, err
	}
	if items == nil {
		items = []CompactDiscoveryItem{}
	}
	return items, nil
}

// GetTrending fetches weekly TMDB trending items reconciled against the local library.
func (c *Client) GetTrending(ctx context.Context, mediaType string) ([]CompactDiscoveryItem, error) {
	normalizedType, err := validateMediaFilterType(mediaType)
	if err != nil {
		return nil, err
	}

	params := url.Values{}
	if normalizedType != "" {
		params.Set("type", normalizedType)
	}
	endpoint := "/api/discover/trending"
	if encoded := params.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}

	var items []CompactDiscoveryItem
	if err := c.do(ctx, http.MethodGet, endpoint, nil, &items); err != nil {
		return nil, err
	}
	if items == nil {
		items = []CompactDiscoveryItem{}
	}
	return items, nil
}

// TitleShareDTO matches the public metadata fields of model.TitleShare without exposing raw tokens or hashes.
type TitleShareDTO struct {
	ID          int64   `json:"id"`
	TitleID     int64   `json:"title_id"`
	TokenPrefix string  `json:"token_prefix"`
	CreatedAt   string  `json:"created_at"`
	RevokedAt   *string `json:"revoked_at,omitempty"`
}

// ShareResult is the structured MCP response for trackarr_manage_share.
type ShareResult struct {
	Active   bool           `json:"active"`
	Revoked  bool           `json:"revoked,omitempty"`
	TitleID  int64          `json:"title_id,omitempty"`
	Share    *TitleShareDTO `json:"share,omitempty"`
	ShareURL string         `json:"share_url,omitempty"`
}

type rawTitleShareResponse struct {
	Share    *TitleShareDTO `json:"share"`
	ShareURL string         `json:"share_url"`
}

// ManageShare gets, creates, or revokes a public share link for a title.
func (c *Client) ManageShare(ctx context.Context, titleID int64, action string) (*ShareResult, error) {
	if titleID <= 0 {
		return nil, fmt.Errorf("parameter 'id' must be a positive integer")
	}
	endpoint := fmt.Sprintf("/api/titles/%d/share", titleID)

	switch strings.ToLower(strings.TrimSpace(action)) {
	case "get":
		var raw rawTitleShareResponse
		status, err := c.doWithStatus(ctx, http.MethodGet, endpoint, nil, &raw)
		if err != nil {
			return nil, err
		}
		if status == http.StatusNoContent {
			return &ShareResult{Active: false}, nil
		}
		return &ShareResult{
			Active:   true,
			Share:    raw.Share,
			ShareURL: raw.ShareURL,
		}, nil
	case "create":
		var raw rawTitleShareResponse
		if _, err := c.doWithStatus(ctx, http.MethodPost, endpoint, nil, &raw); err != nil {
			return nil, err
		}
		return &ShareResult{
			Active:   true,
			Share:    raw.Share,
			ShareURL: raw.ShareURL,
		}, nil
	case "revoke":
		if _, err := c.doWithStatus(ctx, http.MethodDelete, endpoint, nil, nil); err != nil {
			return nil, err
		}
		return &ShareResult{
			Active:  false,
			Revoked: true,
			TitleID: titleID,
		}, nil
	default:
		return nil, fmt.Errorf("parameter 'action' must be one of get, create, revoke")
	}
}

// RefreshTitleResult is the structured MCP response for trackarr_refresh_title.
type RefreshTitleResult struct {
	Status  string        `json:"status"`
	TitleID int64         `json:"title_id"`
	Sync    bool          `json:"sync"`
	Title   *CompactTitle `json:"title,omitempty"`
}

// RefreshTitle triggers an async (default) or synchronous metadata refresh for a title.
func (c *Client) RefreshTitle(ctx context.Context, titleID int64, sync bool) (*RefreshTitleResult, error) {
	if titleID <= 0 {
		return nil, fmt.Errorf("parameter 'id' must be a positive integer")
	}
	endpoint := fmt.Sprintf("/api/titles/%d/refresh", titleID)
	if sync {
		endpoint += "?sync=true"
	}

	var raw RawTitle
	var target any
	if sync {
		target = &raw
	}
	status, err := c.doWithStatus(ctx, http.MethodPost, endpoint, nil, target)
	if err != nil {
		return nil, err
	}
	if status == http.StatusAccepted || !sync {
		return &RefreshTitleResult{
			Status:  "accepted",
			TitleID: titleID,
			Sync:    false,
		}, nil
	}

	res := &RefreshTitleResult{
		Status:  "refreshed",
		TitleID: titleID,
		Sync:    true,
	}
	if raw.ID != 0 {
		compact := raw.ToCompact()
		res.Title = &compact
	}
	return res, nil
}
