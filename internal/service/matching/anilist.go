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
)

const anilistAPIURL = "https://graphql.anilist.co"

type AniListClient struct {
	httpClient *http.Client
	apiURL     string // overridable for tests
}

func NewAniListClient() *AniListClient {
	return &AniListClient{
		httpClient: &http.Client{Timeout: 10 * time.Second},
		apiURL:     anilistAPIURL,
	}
}

// NewAniListClientWithURL builds a client pointed at a custom endpoint —
// used by tests with httptest servers.
func NewAniListClientWithURL(url string) *AniListClient {
	c := NewAniListClient()
	c.apiURL = url
	return c
}

// TokenInvalidError is returned when AniList rejects the OAuth token (HTTP 401).
// The caller should flag the token as invalid rather than retry the request.
type TokenInvalidError struct{}

func (TokenInvalidError) Error() string { return "anilist: token invalid (401)" }

// queryAuthenticated posts a GraphQL request with a Bearer token and returns
// TokenInvalidError on 401. It still decodes GraphQL errors so mutation failures
// are never swallowed.
func (c *AniListClient) queryAuthenticated(ctx context.Context, gql string, variables map[string]any, accessToken string) error {
	return c.queryAuthenticatedJSON(ctx, gql, variables, accessToken, nil)
}

// queryAuthenticatedJSON posts a GraphQL request with a Bearer token, rejects
// empty/whitespace tokens before issuing any HTTP request, returns
// TokenInvalidError on HTTP 401 without logging or wrapping the token, surfaces
// GraphQL errors, and unmarshals data into dest when dest is non-nil.
func (c *AniListClient) queryAuthenticatedJSON(ctx context.Context, gql string, variables map[string]any, accessToken string, dest any) error {
	token := strings.TrimSpace(accessToken)
	if token == "" {
		return fmt.Errorf("anilist: access token required")
	}

	body, err := json.Marshal(graphqlRequest{
		Query:     gql,
		Variables: variables,
	})
	if err != nil {
		return fmt.Errorf("marshal query: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		return TokenInvalidError{}
	}
	if resp.StatusCode != http.StatusOK {
		respBody, err := io.ReadAll(resp.Body)
		if err != nil {
			return fmt.Errorf("AniList: read error response: %w", err)
		}
		return newAPIError("AniList", resp, respBody)
	}

	var gqlResp graphqlResponse
	if err := json.NewDecoder(resp.Body).Decode(&gqlResp); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}

	if len(gqlResp.Errors) > 0 {
		return fmt.Errorf("AniList GraphQL error: %s", gqlResp.Errors[0].Message)
	}

	if dest != nil {
		return json.Unmarshal(gqlResp.Data, dest)
	}
	return nil
}

type graphqlRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables,omitempty"`
}

type graphqlResponse struct {
	Data   json.RawMessage `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

func (c *AniListClient) query(ctx context.Context, gql string, variables map[string]any, accessToken string, dest any) error {
	body, err := json.Marshal(graphqlRequest{
		Query:     gql,
		Variables: variables,
	})
	if err != nil {
		return fmt.Errorf("marshal query: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if accessToken != "" {
		req.Header.Set("Authorization", "Bearer "+accessToken)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, err := io.ReadAll(resp.Body)
		if err != nil {
			return fmt.Errorf("AniList: read error response: %w", err)
		}
		return newAPIError("AniList", resp, respBody)
	}

	var gqlResp graphqlResponse
	if err := json.NewDecoder(resp.Body).Decode(&gqlResp); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}

	if len(gqlResp.Errors) > 0 {
		return fmt.Errorf("AniList GraphQL error: %s", gqlResp.Errors[0].Message)
	}

	return json.Unmarshal(gqlResp.Data, dest)
}
