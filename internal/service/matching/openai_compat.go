package matching

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Soviann/trackarr/internal/model"
)

const DefaultOllamaBaseURL = "http://localhost:11434/v1"

// OpenAICompatClient implements AIProvider against any OpenAI-compatible
// /chat/completions endpoint (Ollama, LM Studio, OpenRouter, Mistral, Groq, OpenAI).
type OpenAICompatClient struct {
	baseURL    string
	apiKey     string
	model      string
	httpClient *http.Client
}

func NewOpenAICompatClient(baseURL, apiKey, modelName string) *OpenAICompatClient {
	cleanURL := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if cleanURL == "" {
		cleanURL = DefaultOllamaBaseURL
	}
	return &OpenAICompatClient{
		baseURL: cleanURL,
		apiKey:  strings.TrimSpace(apiKey),
		model:   strings.TrimSpace(modelName),
		httpClient: &http.Client{
			Timeout: 45 * time.Second,
		},
	}
}

func (c *OpenAICompatClient) VerifyMatch(ctx context.Context, source PlexInfo, candidate MatchCandidate, hints ...EpisodeHints) (*MatchVerification, error) {
	if c == nil {
		return nil, nil
	}
	return aiVerifyMatch(ctx, c.generate, source, candidate, hints...)
}

func (c *OpenAICompatClient) DisambiguateCandidates(ctx context.Context, source PlexInfo, candidates []DisambiguationCandidate, hints EpisodeHints) (*DisambiguationResult, error) {
	if c == nil {
		return nil, nil
	}
	return aiDisambiguateCandidates(ctx, c.generate, source, candidates, hints)
}

func (c *OpenAICompatClient) FuzzyResolve(ctx context.Context, source PlexInfo) (*FuzzyResolution, error) {
	if c == nil {
		return nil, nil
	}
	return aiFuzzyResolve(ctx, c.generate, source)
}

func (c *OpenAICompatClient) IdentifyAnimeSeason(ctx context.Context, title string, year int) (*AnimeSeasonIdentification, error) {
	if c == nil {
		return nil, nil
	}
	return aiIdentifyAnimeSeason(ctx, c.generate, title, year)
}

func (c *OpenAICompatClient) GenerateWrappedStory(ctx context.Context, stats *model.WrappedRawStats) (*model.WrappedAIPersona, error) {
	if c == nil || c.model == "" || stats == nil {
		return FallbackWrappedPersona(stats), nil
	}
	return aiGenerateWrappedStory(ctx, c.generate, stats)
}

// Ping verifies connectivity to the configured OpenAI-compatible endpoint.
func (c *OpenAICompatClient) Ping(ctx context.Context) error {
	if c == nil || c.model == "" {
		return fmt.Errorf("AI model is not configured")
	}
	_, err := c.generate(ctx, `Respond with ONLY JSON: {"ok": true}`)
	return err
}

type openAIChatRequest struct {
	Model          string                 `json:"model"`
	Messages       []openAIChatMessage    `json:"messages"`
	Temperature    float64                `json:"temperature"`
	ResponseFormat *openAIResponseFormat  `json:"response_format,omitempty"`
}

type openAIChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type openAIResponseFormat struct {
	Type string `json:"type"`
}

type openAIChatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func (c *OpenAICompatClient) generate(ctx context.Context, prompt string) (string, error) {
	if c.model == "" {
		return "", fmt.Errorf("AI model is not configured")
	}

	text, status, err := c.doChatRequest(ctx, prompt, true)
	if err != nil && status == http.StatusBadRequest {
		// Some local/older endpoints reject response_format=json_object; retry without it.
		text, _, err = c.doChatRequest(ctx, prompt, false)
	}
	return text, err
}

func (c *OpenAICompatClient) doChatRequest(ctx context.Context, prompt string, jsonMode bool) (string, int, error) {
	reqPayload := openAIChatRequest{
		Model: c.model,
		Messages: []openAIChatMessage{
			{Role: "user", Content: prompt},
		},
		Temperature: 0.1,
	}
	if jsonMode {
		reqPayload.ResponseFormat = &openAIResponseFormat{Type: "json_object"}
	}

	raw, err := json.Marshal(reqPayload)
	if err != nil {
		return "", 0, err
	}

	endpoint := c.baseURL + "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", resp.StatusCode, err
	}
	if resp.StatusCode != http.StatusOK {
		return "", resp.StatusCode, newAPIError("openai-compat", resp, body)
	}

	var parsed openAIChatResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", resp.StatusCode, fmt.Errorf("decode openai-compat response: %w", err)
	}
	if len(parsed.Choices) == 0 || strings.TrimSpace(parsed.Choices[0].Message.Content) == "" {
		return "", resp.StatusCode, fmt.Errorf("empty response from openai-compat endpoint")
	}
	return parsed.Choices[0].Message.Content, resp.StatusCode, nil
}
