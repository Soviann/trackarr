package matching

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Soviann/trackarr/internal/model"
)

const (
	defaultGeminiModel = "gemini-3.6-flash"
	geminiAPIURLFmt    = "https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent"
)

// ParseAPIKeys splits a comma-separated key list, trimming whitespace and dropping empty entries.
func ParseAPIKeys(raw string) []string {
	var keys []string
	for _, k := range strings.Split(raw, ",") {
		if k = strings.TrimSpace(k); k != "" {
			keys = append(keys, k)
		}
	}
	return keys
}

type GeminiClient struct {
	apiKeys    []string
	keyIndex   atomic.Int64
	httpClient *http.Client
	apiURL     string // overridable for tests
}

func NewGeminiClient(apiKeys []string) *GeminiClient {
	return NewGeminiClientWithModel(apiKeys, "")
}

func NewGeminiClientWithModel(apiKeys []string, modelName string) *GeminiClient {
	m := strings.TrimSpace(modelName)
	if m == "" {
		m = defaultGeminiModel
	}
	c := &GeminiClient{
		apiKeys: apiKeys,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
		apiURL: fmt.Sprintf(geminiAPIURLFmt, m),
	}
	// Start at len-1 so the first Add(1) in generate() yields index 0.
	if len(apiKeys) > 0 {
		c.keyIndex.Store(int64(len(apiKeys) - 1))
	}
	return c
}

// SetBaseURL overrides the Gemini base URL (for tests).
func (c *GeminiClient) SetBaseURL(u string) { c.apiURL = u }

type EpisodeHints struct {
	EpisodeName   string
	SeasonNumber  int
	EpisodeNumber int
	EpisodeIMDBID string
}

type DisambiguationCandidate struct {
	TMDBID   int64  `json:"tmdb_id"`
	Title    string `json:"title"`
	Year     int    `json:"year"`
	Overview string `json:"overview"`
}

type DisambiguationResult struct {
	MatchedTMDBID int64  `json:"matched_tmdb_id"`
	Confidence    string `json:"confidence"` // "high", "medium", "low", "none"
	Reason        string `json:"reason"`
}

type MatchVerification struct {
	Confirmed  bool   `json:"confirmed"`
	Confidence string `json:"confidence"` // "high", "medium", "low"
	Reason     string `json:"reason"`
}

type FuzzyResolution struct {
	CandidateTitle string `json:"candidate_title"`
	CandidateYear  int    `json:"candidate_year"`
	Confidence     string `json:"confidence"`
	Reason         string `json:"reason"`
}

type PlexInfo struct {
	Title string
	Year  int
	Type  string // "movie", "series", "anime"
}

type MatchCandidate struct {
	Title  string
	Year   int
	TMDBID int64
	IMDBID string
}

// VerifyMatch asks Gemini to verify whether a candidate match is correct for the source.
func (c *GeminiClient) VerifyMatch(ctx context.Context, source PlexInfo, candidate MatchCandidate, hints ...EpisodeHints) (*MatchVerification, error) {
	if c == nil {
		return nil, nil
	}
	return aiVerifyMatch(ctx, c.generate, source, candidate, hints...)
}

// DisambiguateCandidates asks Gemini to select the best match among multiple candidate search results.
func (c *GeminiClient) DisambiguateCandidates(ctx context.Context, source PlexInfo, candidates []DisambiguationCandidate, hints EpisodeHints) (*DisambiguationResult, error) {
	if c == nil || len(candidates) == 0 {
		return nil, nil
	}
	return aiDisambiguateCandidates(ctx, c.generate, source, candidates, hints)
}

// FuzzyResolve asks Gemini to identify a title from partial/ambiguous info.
func (c *GeminiClient) FuzzyResolve(ctx context.Context, source PlexInfo) (*FuzzyResolution, error) {
	if c == nil {
		return nil, nil
	}
	return aiFuzzyResolve(ctx, c.generate, source)
}

type geminiRequest struct {
	Contents []geminiContent `json:"contents"`
}

type geminiContent struct {
	Parts []geminiPart `json:"parts"`
}

type geminiPart struct {
	Text string `json:"text"`
}

type geminiResponse struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"content"`
	} `json:"candidates"`
}

func (c *GeminiClient) generate(ctx context.Context, prompt string) (string, error) {
	reqBody := geminiRequest{
		Contents: []geminiContent{
			{Parts: []geminiPart{{Text: prompt}}},
		},
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		return "", err
	}

	// Try each API key on 429 or transient 5xx errors. keyIndex.Add(1) is atomic so concurrent failures
	// each claim a distinct slot rather than both landing on the same next key.
	var lastErr error
	for attempts := 0; attempts < len(c.apiKeys); attempts++ {
		idx := c.keyIndex.Add(1) % int64(len(c.apiKeys))
		apiKey := c.apiKeys[idx]

		url := fmt.Sprintf("%s?key=%s", c.apiURL, apiKey)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}

		respBody, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			lastErr = fmt.Errorf("read gemini response: %w", err)
			continue
		}

		if resp.StatusCode == http.StatusTooManyRequests ||
			resp.StatusCode == http.StatusInternalServerError ||
			resp.StatusCode == http.StatusBadGateway ||
			resp.StatusCode == http.StatusServiceUnavailable ||
			resp.StatusCode == http.StatusGatewayTimeout {
			lastErr = newAPIError("Gemini", resp, respBody)
			continue
		}

		if resp.StatusCode != http.StatusOK {
			return "", newAPIError("Gemini", resp, respBody)
		}

		var gResp geminiResponse
		if err := json.Unmarshal(respBody, &gResp); err != nil {
			return "", fmt.Errorf("decode gemini response: %w", err)
		}

		if len(gResp.Candidates) == 0 || len(gResp.Candidates[0].Content.Parts) == 0 {
			return "", fmt.Errorf("empty gemini response")
		}

		return gResp.Candidates[0].Content.Parts[0].Text, nil
	}

	if lastErr != nil {
		return "", fmt.Errorf("all API keys failed (last error: %w)", lastErr)
	}
	return "", &APIError{Service: "Gemini", StatusCode: http.StatusTooManyRequests, Body: "all API keys exhausted"}
}

type AnimeSeasonIdentification struct {
	IsSeason         bool   `json:"is_season"`
	ParentSeriesName string `json:"parent_series_name"`
	SeasonNumber     int    `json:"season_number"`
	Confidence       string `json:"confidence"`
	Reason           string `json:"reason"`
}

// IdentifyAnimeSeason asks Gemini if a title is actually a specific season of a series.
// Useful for anime where sequels have different names (e.g. "Solo Leveling: Arise from the Shadow" -> Season 2).
func (c *GeminiClient) IdentifyAnimeSeason(ctx context.Context, title string, year int) (*AnimeSeasonIdentification, error) {
	if c == nil {
		return nil, nil
	}
	return aiIdentifyAnimeSeason(ctx, c.generate, title, year)
}

// GenerateWrappedStory generates an AI-powered personality, annual summary, witty quote, and tailored fun facts.
func (c *GeminiClient) GenerateWrappedStory(ctx context.Context, stats *model.WrappedRawStats) (*model.WrappedAIPersona, error) {
	if c == nil || len(c.apiKeys) == 0 || stats == nil {
		return FallbackWrappedPersona(stats), nil
	}
	return aiGenerateWrappedStory(ctx, c.generate, stats)
}

// FallbackWrappedPersona generates deterministic personas and insights when AI is unavailable.
func FallbackWrappedPersona(stats *model.WrappedRawStats) *model.WrappedAIPersona {
	if stats == nil {
		return &model.WrappedAIPersona{
			Title:    "The Dedicated Viewer",
			Summary:  "A steady and enjoyable year of media discovery.",
			Quote:    "Another year, another watchlist conquered.",
			FunFacts: []string{"Tracked and saved for posterity."},
			Badges:   []string{"Viewer"},
		}
	}

	title := "The Eclectic Explorer"
	summary := fmt.Sprintf("You logged %d titles and %d episodes in %d, spanning rich genres and thrilling stories.", stats.TotalTitles, stats.EpisodesWatched, stats.Year)
	quote := "One more episode never hurt anyone."
	badges := []string{"Dedicated Streamer"}

	switch {
	case stats.TotalAnime > stats.TotalMovies && stats.TotalAnime > stats.TotalSeries:
		title = "The Anime Connoisseur"
		summary = fmt.Sprintf("Anime was your undisputed domain in %d with %d titles tracked and endless seasons enjoyed.", stats.Year, stats.TotalAnime)
		quote = "Subbed over dubbed, always and forever."
		badges = append(badges, "Anime Devotee")
	case stats.NightOwlPct >= 50:
		title = "The Midnight Binger"
		summary = fmt.Sprintf("You thrived in the quiet hours of the night in %d, watching %d%% of your screen time after dark.", stats.Year, stats.NightOwlPct)
		quote = "Sleep is optional, the next cliffhanger is not."
		badges = append(badges, "Night Owl")
	case stats.TotalMovies >= stats.TotalSeries && stats.TotalMovies > 0:
		title = "The Celluloid Cinephile"
		summary = fmt.Sprintf("A true lover of feature films, you immersed yourself in %d cinema gems throughout %d.", stats.TotalMovies, stats.Year)
		quote = "Cinema is a matter of what's in the frame and what's out."
		badges = append(badges, "Cinephile")
	case stats.LongestBingeEps >= 6:
		title = "The Marathon Champion"
		summary = fmt.Sprintf("When you commit to a story, nothing stops you — powering through %d episodes in a single day.", stats.LongestBingeEps)
		quote = "Are you still watching? Absolutely."
		badges = append(badges, "Binge Legend")
	}

	var funFacts []string
	if stats.NightOwlPct > 0 {
		funFacts = append(funFacts, fmt.Sprintf("%d%% of your watch sessions happened after 8 PM.", stats.NightOwlPct))
	}
	if stats.LongestBingeEps >= 3 && stats.LongestBingeTitle != "" {
		funFacts = append(funFacts, fmt.Sprintf("Your biggest binge was %d episodes of %s in a single day.", stats.LongestBingeEps, stats.LongestBingeTitle))
	} else if stats.BestStreakDays >= 3 {
		funFacts = append(funFacts, fmt.Sprintf("You maintained a peak daily watch streak of %d consecutive days.", stats.BestStreakDays))
	}
	if stats.PeakDayOfWeek != "" {
		funFacts = append(funFacts, fmt.Sprintf("%s was your favorite day of the week to watch.", stats.PeakDayOfWeek))
	} else if len(stats.TopGenres) > 0 {
		funFacts = append(funFacts, fmt.Sprintf("Your most-watched genre was %s.", stats.TopGenres[0]))
	}

	if len(funFacts) == 0 {
		funFacts = []string{
			fmt.Sprintf("Logged %d titles in %d.", stats.TotalTitles, stats.Year),
			"A dedicated year of media tracking on Trackarr.",
		}
	}

	return &model.WrappedAIPersona{
		Title:    title,
		Summary:  summary,
		Quote:    quote,
		FunFacts: funFacts,
		Badges:   badges,
	}
}
