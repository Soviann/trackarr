package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupTestServer(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *Client) {
	t.Helper()
	ts := httptest.NewServer(handler)
	client := NewClient(ts.URL, "trck_live_testapikey1234567890abcdef1234567890abcdef", 5*time.Second)
	return ts, client
}

func TestClient_AuthorizationHeader(t *testing.T) {
	var authHeader string
	var userAgent string

	ts, client := setupTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		authHeader = r.Header.Get("Authorization")
		userAgent = r.Header.Get("User-Agent")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"titles":[],"total":0}`))
	})
	defer ts.Close()

	_, err := client.SearchTitles(context.Background(), "test", "", "", 10)
	require.NoError(t, err)
	assert.Equal(t, "Bearer trck_live_testapikey1234567890abcdef1234567890abcdef", authHeader)
	assert.Contains(t, userAgent, "trackarr-mcp/")
}

func TestClient_ErrorParsing(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		body       string
		errSubstr  string
	}{
		{
			name:       "401 unauthorized",
			statusCode: http.StatusUnauthorized,
			body:       `{"error":"Unauthorized","message":"Invalid token"}`,
			errSubstr:  "HTTP 401: Invalid token",
		},
		{
			name:       "403 forbidden insufficient scope",
			statusCode: http.StatusForbidden,
			body:       `{"error":"Forbidden","message":"API key lacks required scope 'library:delete'","code":"insufficient_scope"}`,
			errSubstr:  "API key lacks required scope 'library:delete'",
		},
		{
			name:       "404 not found plain text",
			statusCode: http.StatusNotFound,
			body:       "title not found",
			errSubstr:  "HTTP 404: title not found",
		},
		{
			name:       "500 internal server error",
			statusCode: http.StatusInternalServerError,
			body:       `{"error":"database disk image is malformed"}`,
			errSubstr:  "HTTP 500: database disk image is malformed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts, client := setupTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.statusCode)
				_, _ = w.Write([]byte(tt.body))
			})
			defer ts.Close()

			err := client.DeleteTitle(context.Background(), 999)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.errSubstr)
		})
	}
}

func TestTools_NominalExecution(t *testing.T) {
	mux := http.NewServeMux()

	// GET /api/titles
	mux.HandleFunc("/api/titles", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Inception", r.URL.Query().Get("search"))
		assert.Equal(t, "movie", r.URL.Query().Get("type"))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"total": 1,
			"titles": []map[string]any{
				{
					"id":     42,
					"type":   "movie",
					"year":   2010,
					"status": "completed",
					"names": []map[string]any{
						{"name": "Inception", "language": "en", "is_primary": true},
					},
				},
			},
		})
	})

	// GET /api/titles/42
	mux.HandleFunc("/api/titles/42", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		overview := "A thief who steals corporate secrets..."
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":       42,
			"type":     "movie",
			"year":     2010,
			"status":   "completed",
			"overview": overview,
			"names": []map[string]any{
				{"name": "Inception", "language": "en", "is_primary": true},
			},
		})
	})

	// GET /api/titles/continue-watching
	mux.HandleFunc("/api/titles/continue-watching", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"id":               10,
				"name":             "Breaking Bad",
				"type":             "series",
				"watched_episodes": 15,
				"total_episodes":   62,
			},
		})
	})

	// GET /api/titles/resolve
	mux.HandleFunc("/api/titles/resolve", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"title_name": "Fight Club",
			"year":       1999,
		})
	})

	// GET /api/stats
	mux.HandleFunc("/api/stats", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"total_movies": 150,
			"total_series": 45,
		})
	})

	// POST /api/titles/batch
	mux.HandleFunc("/api/titles/batch", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Items []BatchCreateItem `json:"items"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		titleID := int64(101)
		_ = json.NewEncoder(w).Encode(BatchCreateResult{
			Total:   len(req.Items),
			Created: len(req.Items),
			Items: []BatchCreateResultItem{
				{
					Index:   0,
					TitleID: &titleID,
					Title:   req.Items[0].Title,
					Status:  "created",
				},
			},
		})
	})

	// PATCH /api/titles/42
	mux.HandleFunc("/api/titles/42/episodes/batch-watch", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	})

	// POST /api/arr/push/42
	mux.HandleFunc("/api/arr/push/42", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "ok",
			"arr_id": 555,
		})
	})

	ts := httptest.NewServer(mux)
	defer ts.Close()

	client := NewClient(ts.URL, "trck_live_testkey", 5*time.Second)
	s := server.NewMCPServer("trackarr-test", "1.0.0")
	registerTools(s, client)
	registerResources(s, client)

	ctx := context.Background()

	// 1. trackarr_search
	t.Run("trackarr_search", func(t *testing.T) {
		st := s.GetTool("trackarr_search")
		require.NotNil(t, st)
		req := mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name: "trackarr_search",
				Arguments: map[string]any{
					"query": "Inception",
					"type":  "movie",
				},
			},
		}
		res, err := st.Handler(ctx, req)
		require.NoError(t, err)
		assert.False(t, res.IsError)
		textContent := res.Content[0].(mcp.TextContent).Text
		assert.Contains(t, textContent, "Inception")
	})

	// 2. trackarr_get_title
	t.Run("trackarr_get_title", func(t *testing.T) {
		gt := s.GetTool("trackarr_get_title")
		require.NotNil(t, gt)
		req := mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name: "trackarr_get_title",
				Arguments: map[string]any{
					"id": 42,
				},
			},
		}
		res, err := gt.Handler(ctx, req)
		require.NoError(t, err)
		assert.False(t, res.IsError)
		textContent := res.Content[0].(mcp.TextContent).Text
		assert.Contains(t, textContent, "Inception")
		assert.Contains(t, textContent, "A thief who steals corporate secrets")
	})

	// 3. trackarr_get_continue_watching
	t.Run("trackarr_get_continue_watching", func(t *testing.T) {
		cwt := s.GetTool("trackarr_get_continue_watching")
		require.NotNil(t, cwt)
		req := mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name: "trackarr_get_continue_watching",
			},
		}
		res, err := cwt.Handler(ctx, req)
		require.NoError(t, err)
		assert.False(t, res.IsError)
		textContent := res.Content[0].(mcp.TextContent).Text
		assert.Contains(t, textContent, "Breaking Bad")
	})

	// 4. trackarr_get_stats
	t.Run("trackarr_get_stats", func(t *testing.T) {
		stt := s.GetTool("trackarr_get_stats")
		require.NotNil(t, stt)
		req := mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name: "trackarr_get_stats",
			},
		}
		res, err := stt.Handler(ctx, req)
		require.NoError(t, err)
		assert.False(t, res.IsError)
		textContent := res.Content[0].(mcp.TextContent).Text
		assert.Contains(t, textContent, "total_movies")
	})

	// 5. trackarr_add_title
	t.Run("trackarr_add_title", func(t *testing.T) {
		at := s.GetTool("trackarr_add_title")
		require.NotNil(t, at)
		req := mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name: "trackarr_add_title",
				Arguments: map[string]any{
					"title": "Interstellar",
					"type":  "movie",
					"year":  2014,
				},
			},
		}
		res, err := at.Handler(ctx, req)
		require.NoError(t, err)
		assert.False(t, res.IsError)
		textContent := res.Content[0].(mcp.TextContent).Text
		assert.Contains(t, textContent, "created")
		assert.Contains(t, textContent, "101")
	})

	// 6. trackarr_set_episode_watched
	t.Run("trackarr_set_episode_watched", func(t *testing.T) {
		ew := s.GetTool("trackarr_set_episode_watched")
		require.NotNil(t, ew)
		req := mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name: "trackarr_set_episode_watched",
				Arguments: map[string]any{
					"title_id":   42,
					"episode_id": 105,
					"watched":    true,
				},
			},
		}
		res, err := ew.Handler(ctx, req)
		require.NoError(t, err)
		assert.False(t, res.IsError)
		textContent := res.Content[0].(mcp.TextContent).Text
		assert.Contains(t, textContent, "successfully marked as watched")
	})

	// 7. trackarr_push_to_arr
	t.Run("trackarr_push_to_arr", func(t *testing.T) {
		pa := s.GetTool("trackarr_push_to_arr")
		require.NotNil(t, pa)
		req := mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name: "trackarr_push_to_arr",
				Arguments: map[string]any{
					"id": 42,
				},
			},
		}
		res, err := pa.Handler(ctx, req)
		require.NoError(t, err)
		assert.False(t, res.IsError)
		textContent := res.Content[0].(mcp.TextContent).Text
		assert.Contains(t, textContent, "Arr ID: 555")
	})
}

func TestTools_ErrorHandling_IsErrorTrue(t *testing.T) {
	mux := http.NewServeMux()

	mux.HandleFunc("/api/titles/999", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"Not Found","message":"Title 999 does not exist"}`))
	})

	mux.HandleFunc("/api/arr/push/888", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"Forbidden","message":"API key lacks required scope 'arr:write'","code":"insufficient_scope"}`))
	})

	ts := httptest.NewServer(mux)
	defer ts.Close()

	client := NewClient(ts.URL, "trck_live_testkey", 5*time.Second)
	s := server.NewMCPServer("trackarr-test", "1.0.0")
	registerTools(s, client)

	ctx := context.Background()

	// Missing ID validation error
	t.Run("validation_error_missing_id", func(t *testing.T) {
		gt := s.GetTool("trackarr_get_title")
		res, err := gt.Handler(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name:      "trackarr_get_title",
				Arguments: map[string]any{},
			},
		})
		require.NoError(t, err)
		assert.True(t, res.IsError)
		assert.Contains(t, res.Content[0].(mcp.TextContent).Text, "parameter 'id' is required")
	})

	// Backend 404 error
	t.Run("backend_404_error", func(t *testing.T) {
		gt := s.GetTool("trackarr_get_title")
		res, err := gt.Handler(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name:      "trackarr_get_title",
				Arguments: map[string]any{"id": 999},
			},
		})
		require.NoError(t, err)
		assert.True(t, res.IsError)
		assert.Contains(t, res.Content[0].(mcp.TextContent).Text, "Title 999 does not exist")
	})

	// Backend 403 Forbidden insufficient scope error
	t.Run("backend_403_insufficient_scope", func(t *testing.T) {
		pa := s.GetTool("trackarr_push_to_arr")
		res, err := pa.Handler(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name:      "trackarr_push_to_arr",
				Arguments: map[string]any{"id": 888},
			},
		})
		require.NoError(t, err)
		assert.True(t, res.IsError)
		assert.Contains(t, res.Content[0].(mcp.TextContent).Text, "API key lacks required scope 'arr:write'")
	})

	// Add title without any identifier
	t.Run("add_title_empty_identifiers", func(t *testing.T) {
		at := s.GetTool("trackarr_add_title")
		res, err := at.Handler(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name:      "trackarr_add_title",
				Arguments: map[string]any{},
			},
		})
		require.NoError(t, err)
		assert.True(t, res.IsError)
		assert.Contains(t, res.Content[0].(mcp.TextContent).Text, "at least one identifier")
	})

	// Batch add with empty items
	t.Run("batch_add_empty_items", func(t *testing.T) {
		ba := s.GetTool("trackarr_batch_add")
		res, err := ba.Handler(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name:      "trackarr_batch_add",
				Arguments: map[string]any{"items": []any{}},
			},
		})
		require.NoError(t, err)
		assert.True(t, res.IsError)
		assert.Contains(t, res.Content[0].(mcp.TextContent).Text, "between 1 and 100 items")
	})
}

func TestResources_Read(t *testing.T) {
	mux := http.NewServeMux()

	mux.HandleFunc("/api/stats", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"total_titles": 200,
		})
	})

	mux.HandleFunc("/api/titles/continue-watching", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"id": 1, "name": "Succession"},
		})
	})

	ts := httptest.NewServer(mux)
	defer ts.Close()

	client := NewClient(ts.URL, "trck_live_testkey", 5*time.Second)
	s := server.NewMCPServer("trackarr-test", "1.0.0")
	registerResources(s, client)

	ctx := context.Background()
	resources := s.ListResources()
	require.Contains(t, resources, "trackarr://library/summary")
	require.Contains(t, resources, "trackarr://continue-watching")

	// Read summary
	summaryRes, err := resources["trackarr://library/summary"].Handler(ctx, mcp.ReadResourceRequest{
		Params: mcp.ReadResourceParams{
			URI: "trackarr://library/summary",
		},
	})
	require.NoError(t, err)
	require.Len(t, summaryRes, 1)
	textContents, ok := summaryRes[0].(mcp.TextResourceContents)
	require.True(t, ok)
	assert.Contains(t, textContents.Text, "total_titles")

	// Read continue-watching
	cwRes, err := resources["trackarr://continue-watching"].Handler(ctx, mcp.ReadResourceRequest{
		Params: mcp.ReadResourceParams{
			URI: "trackarr://continue-watching",
		},
	})
	require.NoError(t, err)
	require.Len(t, cwRes, 1)
	cwTextContents, ok := cwRes[0].(mcp.TextResourceContents)
	require.True(t, ok)
	assert.Contains(t, cwTextContents.Text, "Succession")
}

func TestTools_NewExtensions(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/calendar/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"title_id": 1, "title": "Movie A", "type": "movie", "is_anime": false},
			{"title_id": 2, "title": "Anime B", "type": "series", "is_anime": true},
		})
	})
	mux.HandleFunc("/api/playback/active", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/api/titles/10", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(RawTitle{
			ID:   10,
			Type: "series",
			Seasons: []RawSeason{
				{
					ID: 1, SeasonNumber: 1,
					Episodes: []RawEpisode{
						{ID: 101, EpisodeNumber: 1, Watched: true},
						{ID: 102, EpisodeNumber: 2, Watched: false},
					},
				},
			},
		})
	})
	var markedIDs []int64
	mux.HandleFunc("/api/titles/10/episodes/batch-watch", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			EpisodeIDs []int64 `json:"episode_ids"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		markedIDs = append(markedIDs, body.EpisodeIDs...)
		w.WriteHeader(http.StatusOK)
	})

	ts := httptest.NewServer(mux)
	defer ts.Close()

	client := NewClient(ts.URL, "trck_live_testkey", 5*time.Second)
	s := server.NewMCPServer("trackarr-test", "1.0.0")
	registerTools(s, client)
	ctx := context.Background()

	// 1. trackarr_get_upcoming with anime filter
	upTool := s.GetTool("trackarr_get_upcoming")
	res, err := upTool.Handler(ctx, mcp.CallToolRequest{
		Params: mcp.CallToolParams{Name: "trackarr_get_upcoming", Arguments: map[string]any{"days": 7, "type": "anime"}},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Contains(t, res.Content[0].(mcp.TextContent).Text, "Anime B")
	assert.NotContains(t, res.Content[0].(mcp.TextContent).Text, "Movie A")

	// 2. trackarr_get_active_playback returns idle on 204
	pbTool := s.GetTool("trackarr_get_active_playback")
	res, err = pbTool.Handler(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{Name: "trackarr_get_active_playback"}})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Contains(t, res.Content[0].(mcp.TextContent).Text, "idle")

	// 3. trackarr_set_episode_watched by season_number + episode_number
	epTool := s.GetTool("trackarr_set_episode_watched")
	res, err = epTool.Handler(ctx, mcp.CallToolRequest{
		Params: mcp.CallToolParams{
			Name:      "trackarr_set_episode_watched",
			Arguments: map[string]any{"title_id": 10, "season_number": 1, "episode_number": 1, "watched": true},
		},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Contains(t, res.Content[0].(mcp.TextContent).Text, "S01E01")

	// 4. trackarr_set_episode_watched with next_unwatched=true
	res, err = epTool.Handler(ctx, mcp.CallToolRequest{
		Params: mcp.CallToolParams{
			Name:      "trackarr_set_episode_watched",
			Arguments: map[string]any{"title_id": 10, "next_unwatched": true, "watched": true},
		},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Contains(t, res.Content[0].(mcp.TextContent).Text, "S01E02")
	assert.Equal(t, []int64{101, 102}, markedIDs)
}

func TestParseTimeoutEnv(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		fallback int
		want     int
	}{
		{name: "nominal positive integer", raw: "45", fallback: 30, want: 45},
		{name: "nominal with whitespace", raw: " 60 ", fallback: 30, want: 60},
		{name: "boundary empty string", raw: "", fallback: 30, want: 30},
		{name: "boundary zero", raw: "0", fallback: 30, want: 30},
		{name: "boundary negative", raw: "-5", fallback: 30, want: 30},
		{name: "error non-numeric", raw: "abc", fallback: 30, want: 30},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, parseTimeoutEnv(tt.raw, tt.fallback))
		})
	}
}

func TestTools_V2Parity(t *testing.T) {
	mux := http.NewServeMux()

	mux.HandleFunc("/api/people", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "Nolan", r.URL.Query().Get("search"))
		assert.Equal(t, "5", r.URL.Query().Get("limit"))
		_ = json.NewEncoder(w).Encode([]PersonSearchResult{
			{Name: "Christopher Nolan", Roles: []string{"director", "writer"}, TitleCount: 8},
		})
	})

	mux.HandleFunc("/api/person/Christopher%20Nolan", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"query":           "Christopher Nolan",
			"tmdb_configured": true,
			"tmdb_available":  true,
			"person":          map[string]any{"tmdb_id": 525, "name": "Christopher Nolan"},
			"stats":           map[string]any{"total_works": 12, "owned_count": 8, "completion_pct": 67},
			"collection": []map[string]any{
				{
					"title": map[string]any{
						"id":     1,
						"type":   "movie",
						"year":   2010,
						"status": "completed",
						"names":  []map[string]any{{"name": "Inception", "is_primary": true}},
					},
					"roles":        []string{"director"},
					"release_date": "2010-07-16",
				},
			},
			"missing": []map[string]any{
				{"tmdb_id": 11224, "type": "movie", "title": "Following", "year": 1998, "roles": []string{"director"}},
			},
		})
	})

	mux.HandleFunc("/api/titles/1/history", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		_ = json.NewEncoder(w).Encode([]EpisodeHistory{
			{
				WatchCount:    2,
				LastWatchedAt: "2026-12-01T20:00:00Z",
				AllWatches:    []string{"2026-12-01T20:00:00Z", "2024-01-10T20:00:00Z"},
				Events:        []WatchEventEntry{{ID: 10, Source: "manual", CreatedAt: "2026-12-01T20:00:00Z"}},
			},
		})
	})

	mux.HandleFunc("/api/titles/1/rewatch", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		var body RewatchPayload
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		assert.Equal(t, "movie", body.Scope)
		assert.Equal(t, "2026-12-10", body.WatchedAt)
		_ = json.NewEncoder(w).Encode(RawTitle{
			ID:     1,
			Type:   "movie",
			Status: "completed",
			Names:  []RawTitleName{{Name: "Inception", IsPrimary: true}},
		})
	})

	mux.HandleFunc("/api/arr/activity", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"queue":  []map[string]any{{"title": "Dune: Part Two", "status": "downloading"}},
			"health": []any{},
		})
	})

	mux.HandleFunc("/api/arr/title/5", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		_ = json.NewEncoder(w).Encode(map[string]any{"monitored": true, "app": "sonarr"})
	})

	mux.HandleFunc("/api/arr/title/5/seasons/2", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPut, r.Method)
		var body struct {
			Monitored bool `json:"monitored"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		assert.False(t, body.Monitored)
		_ = json.NewEncoder(w).Encode(map[string]any{"season_number": 2, "monitored": false})
	})

	mux.HandleFunc("/api/arr/title/5/search", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})

	mux.HandleFunc("/api/releases", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "movie", r.URL.Query().Get("type"))
		assert.Equal(t, "true", r.URL.Query().Get("refresh"))
		_ = json.NewEncoder(w).Encode([]CompactRelease{
			{Title: "Release 1", CleanTitle: "Release 1", Type: "movie", Indexer: "Idx"},
			{Title: "Release 2", CleanTitle: "Release 2", Type: "movie", Indexer: "Idx"},
		})
	})

	ts := httptest.NewServer(mux)
	defer ts.Close()

	client := NewClient(ts.URL, "trck_live_testkey", 5*time.Second)
	s := server.NewMCPServer("trackarr-test", "1.0.0")
	registerTools(s, client)
	ctx := context.Background()

	// 1. trackarr_search_people
	res, err := s.GetTool("trackarr_search_people").Handler(ctx, mcp.CallToolRequest{
		Params: mcp.CallToolParams{Name: "trackarr_search_people", Arguments: map[string]any{"search": "Nolan", "limit": 5}},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Contains(t, res.Content[0].(mcp.TextContent).Text, "Christopher Nolan")

	// 2. trackarr_get_person_radar (nominal + missing required arg)
	res, err = s.GetTool("trackarr_get_person_radar").Handler(ctx, mcp.CallToolRequest{
		Params: mcp.CallToolParams{Name: "trackarr_get_person_radar", Arguments: map[string]any{"name": "Christopher Nolan"}},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	text := res.Content[0].(mcp.TextContent).Text
	assert.Contains(t, text, "Inception")
	assert.Contains(t, text, "Following")

	res, err = s.GetTool("trackarr_get_person_radar").Handler(ctx, mcp.CallToolRequest{
		Params: mcp.CallToolParams{Name: "trackarr_get_person_radar", Arguments: map[string]any{}},
	})
	require.NoError(t, err)
	assert.True(t, res.IsError)

	// 3. trackarr_get_history
	res, err = s.GetTool("trackarr_get_history").Handler(ctx, mcp.CallToolRequest{
		Params: mcp.CallToolParams{Name: "trackarr_get_history", Arguments: map[string]any{"id": 1}},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Contains(t, res.Content[0].(mcp.TextContent).Text, `"watch_count": 2`)

	// 4. trackarr_record_rewatch
	res, err = s.GetTool("trackarr_record_rewatch").Handler(ctx, mcp.CallToolRequest{
		Params: mcp.CallToolParams{
			Name:      "trackarr_record_rewatch",
			Arguments: map[string]any{"id": 1, "scope": "movie", "watched_at": "2026-12-10"},
		},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Contains(t, res.Content[0].(mcp.TextContent).Text, "Inception")

	// 5. trackarr_get_arr_status (global activity + per-title)
	res, err = s.GetTool("trackarr_get_arr_status").Handler(ctx, mcp.CallToolRequest{
		Params: mcp.CallToolParams{Name: "trackarr_get_arr_status", Arguments: map[string]any{}},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Contains(t, res.Content[0].(mcp.TextContent).Text, "Dune: Part Two")

	res, err = s.GetTool("trackarr_get_arr_status").Handler(ctx, mcp.CallToolRequest{
		Params: mcp.CallToolParams{Name: "trackarr_get_arr_status", Arguments: map[string]any{"title_id": 5}},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Contains(t, res.Content[0].(mcp.TextContent).Text, "sonarr")

	// 6. trackarr_set_sonarr_season_monitoring
	res, err = s.GetTool("trackarr_set_sonarr_season_monitoring").Handler(ctx, mcp.CallToolRequest{
		Params: mcp.CallToolParams{
			Name:      "trackarr_set_sonarr_season_monitoring",
			Arguments: map[string]any{"title_id": 5, "season_number": 2, "monitored": false},
		},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Contains(t, res.Content[0].(mcp.TextContent).Text, `"monitored": false`)

	// 7. trackarr_trigger_arr_search
	res, err = s.GetTool("trackarr_trigger_arr_search").Handler(ctx, mcp.CallToolRequest{
		Params: mcp.CallToolParams{Name: "trackarr_trigger_arr_search", Arguments: map[string]any{"title_id": 5}},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Contains(t, res.Content[0].(mcp.TextContent).Text, "Search triggered")

	// 8. trackarr_list_releases (with limit=1 truncation)
	res, err = s.GetTool("trackarr_list_releases").Handler(ctx, mcp.CallToolRequest{
		Params: mcp.CallToolParams{
			Name:      "trackarr_list_releases",
			Arguments: map[string]any{"type": "movie", "refresh": true, "limit": 1},
		},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	relText := res.Content[0].(mcp.TextContent).Text
	assert.Contains(t, relText, "Release 1")
	assert.NotContains(t, relText, "Release 2")
}

func TestPrompts_RegistrationAndExecution(t *testing.T) {
	s := server.NewMCPServer("trackarr-test", "1.0.0", server.WithPromptCapabilities(false))
	registerPrompts(s)
	ctx := context.Background()

	// List prompts via JSON-RPC
	listRaw := s.HandleMessage(ctx, json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"prompts/list"}`))
	listBytes, err := json.Marshal(listRaw)
	require.NoError(t, err)
	listStr := string(listBytes)
	assert.Contains(t, listStr, "nightly_pick")
	assert.Contains(t, listStr, "director_catchup")
	assert.Contains(t, listStr, "weekly_briefing")

	// nightly_pick
	resRaw := s.HandleMessage(ctx, json.RawMessage(`{"jsonrpc":"2.0","id":2,"method":"prompts/get","params":{"name":"nightly_pick","arguments":{"mood":"sci-fi","type":"movie"}}}`))
	resBytes, err := json.Marshal(resRaw)
	require.NoError(t, err)
	resStr := string(resBytes)
	assert.Contains(t, resStr, "sci-fi")
	assert.Contains(t, resStr, "trackarr_get_continue_watching")

	// director_catchup (nominal + error on missing name)
	resRaw = s.HandleMessage(ctx, json.RawMessage(`{"jsonrpc":"2.0","id":3,"method":"prompts/get","params":{"name":"director_catchup","arguments":{"name":"Denis Villeneuve"}}}`))
	resBytes, err = json.Marshal(resRaw)
	require.NoError(t, err)
	assert.Contains(t, string(resBytes), "Denis Villeneuve")

	errRaw := s.HandleMessage(ctx, json.RawMessage(`{"jsonrpc":"2.0","id":4,"method":"prompts/get","params":{"name":"director_catchup","arguments":{}}}`))
	errBytes, err := json.Marshal(errRaw)
	require.NoError(t, err)
	assert.Contains(t, string(errBytes), `"error"`)

	// weekly_briefing
	resRaw = s.HandleMessage(ctx, json.RawMessage(`{"jsonrpc":"2.0","id":5,"method":"prompts/get","params":{"name":"weekly_briefing","arguments":{"days":"14"}}}`))
	resBytes, err = json.Marshal(resRaw)
	require.NoError(t, err)
	assert.Contains(t, string(resBytes), "days=14")
	assert.Contains(t, string(resBytes), "trackarr_get_calendar")
}

func TestValidateHTTPConfig(t *testing.T) {
	tests := []struct {
		name       string
		listenAddr string
		authToken  string
		wantErr    bool
	}{
		{name: "nominal loopback ipv4 without token", listenAddr: "127.0.0.1:8090", authToken: "", wantErr: false},
		{name: "nominal localhost without token", listenAddr: "localhost:8090", authToken: "", wantErr: false},
		{name: "nominal loopback ipv6 without token", listenAddr: "[::1]:8090", authToken: "", wantErr: false},
		{name: "nominal non-loopback with token", listenAddr: "0.0.0.0:8090", authToken: "secret-token", wantErr: false},
		{name: "error non-loopback without token", listenAddr: "0.0.0.0:8090", authToken: "", wantErr: true},
		{name: "error lan ip without token", listenAddr: "192.168.1.50:8090", authToken: "", wantErr: true},
		{name: "error invalid listen address", listenAddr: "invalid-address", authToken: "secret", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateHTTPConfig(tt.listenAddr, tt.authToken)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestBearerAuthMiddleware(t *testing.T) {
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	tests := []struct {
		name          string
		expectedToken string
		authHeader    string
		wantStatus    int
	}{
		{name: "nominal matching token", expectedToken: "my-secret", authHeader: "Bearer my-secret", wantStatus: http.StatusOK},
		{name: "nominal loopback non-empty token", expectedToken: "", authHeader: "Bearer any-client-token", wantStatus: http.StatusOK},
		{name: "boundary missing header", expectedToken: "my-secret", authHeader: "", wantStatus: http.StatusUnauthorized},
		{name: "boundary empty bearer token", expectedToken: "", authHeader: "Bearer   ", wantStatus: http.StatusUnauthorized},
		{name: "error wrong scheme", expectedToken: "my-secret", authHeader: "Basic dXNlcjpwYXNz", wantStatus: http.StatusUnauthorized},
		{name: "error wrong token", expectedToken: "my-secret", authHeader: "Bearer wrong-token", wantStatus: http.StatusUnauthorized},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := bearerAuthMiddleware(tt.expectedToken, okHandler)
			req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
			if tt.authHeader != "" {
				req.Header.Set("Authorization", tt.authHeader)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			assert.Equal(t, tt.wantStatus, rec.Code)
			if tt.wantStatus == http.StatusUnauthorized {
				assert.Equal(t, "Bearer", rec.Header().Get("WWW-Authenticate"))
			}
		})
	}
}

func TestClient_DoWithStatus(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		body       string
		wantErr    bool
		errSubstr  string
	}{
		{name: "nominal 200 json", statusCode: http.StatusOK, body: `{"ok":true}`},
		{name: "nominal 202 empty", statusCode: http.StatusAccepted, body: ""},
		{name: "boundary 204 empty", statusCode: http.StatusNoContent, body: ""},
		{name: "boundary 204 whitespace", statusCode: http.StatusNoContent, body: "   \n"},
		{name: "error 403 json", statusCode: http.StatusForbidden, body: `{"message":"forbidden scope"}`, wantErr: true, errSubstr: "HTTP 403: forbidden scope"},
		{name: "error 404 plain", statusCode: http.StatusNotFound, body: "not found", wantErr: true, errSubstr: "HTTP 404: not found"},
		{name: "error 500 json", statusCode: http.StatusInternalServerError, body: `{"error":"boom"}`, wantErr: true, errSubstr: "HTTP 500: boom"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts, client := setupTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.statusCode)
				_, _ = w.Write([]byte(tt.body))
			})
			defer ts.Close()

			var out map[string]any
			status, err := client.doWithStatus(context.Background(), http.MethodGet, "/test", nil, &out)
			assert.Equal(t, tt.statusCode, status)
			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.errSubstr)
			} else {
				require.NoError(t, err)
				if tt.statusCode == http.StatusOK {
					assert.Equal(t, true, out["ok"])
				} else {
					assert.Empty(t, out)
				}
			}
		})
	}
}

func TestTools_V3ReadDiscoveryParity(t *testing.T) {
	ctx := context.Background()

	t.Run("trackarr_list_releases_query", func(t *testing.T) {
		var lastRawQuery string
		var lastHasQ bool
		var lastQ string
		ts, client := setupTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			lastRawQuery = r.URL.RawQuery
			_, lastHasQ = r.URL.Query()["q"]
			lastQ = r.URL.Query().Get("q")
			_ = json.NewEncoder(w).Encode([]CompactRelease{
				{Title: "Dune Part Two 2024", CleanTitle: "Dune Part Two", Type: "movie", Indexer: "Idx"},
			})
		})
		defer ts.Close()

		s := server.NewMCPServer("trackarr-test", "1.0.0")
		registerTools(s, client)
		tool := s.GetTool("trackarr_list_releases")

		// Nominal: query URL-encoded into ?q=
		res, err := tool.Handler(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name:      "trackarr_list_releases",
				Arguments: map[string]any{"query": "  Dune: Part Two & More  ", "type": "movie"},
			},
		})
		require.NoError(t, err)
		assert.False(t, res.IsError)
		assert.True(t, lastHasQ)
		assert.Equal(t, "Dune: Part Two & More", lastQ)
		assert.Contains(t, lastRawQuery, "q=Dune%3A+Part+Two+%26+More")

		// Boundary: whitespace-only query omits ?q=
		res, err = tool.Handler(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name:      "trackarr_list_releases",
				Arguments: map[string]any{"query": "   \t  "},
			},
		})
		require.NoError(t, err)
		assert.False(t, res.IsError)
		assert.False(t, lastHasQ)
	})

	t.Run("trackarr_get_calendar", func(t *testing.T) {
		var capturedQuery map[string][]string
		var hitCount int
		mode := "nominal"
		ts, client := setupTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			hitCount++
			capturedQuery = r.URL.Query()
			switch mode {
			case "empty":
				_, _ = w.Write([]byte(`[]`))
			case "null":
				_, _ = w.Write([]byte(`null`))
			case "403":
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"message":"API key lacks required scope 'library:read'"}`))
			case "500":
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":"calendar failed"}`))
			default:
				epID := int64(50)
				seasonNum := 1
				epNum := 2
				epName := "Pilot"
				nextAir := "S01E02"
				sonarrID := int64(7)
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{
						"id":               "ep-50",
						"title_id":         12,
						"title_name":       "Severance",
						"type":             "series",
						"is_anime":         false,
						"cover_url":        "/api/covers/heavy.jpg",
						"air_date":         "2026-12-28",
						"episode_id":       epID,
						"season_number":    seasonNum,
						"episode_number":   epNum,
						"episode_name":     epName,
						"next_air_episode": nextAir,
						"status":           "watching",
						"watch_providers":  []map[string]any{{"name": "Apple TV+"}},
						"accent_hex":       "#123456",
						"overview":         "Very long overview text",
						"sonarr_id":        sonarrID,
					},
				})
			}
		})
		defer ts.Close()

		s := server.NewMCPServer("trackarr-test", "1.0.0")
		registerTools(s, client)
		tool := s.GetTool("trackarr_get_calendar")
		require.NotNil(t, tool)

		// Nominal with start, end, type=movie
		res, err := tool.Handler(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name:      "trackarr_get_calendar",
				Arguments: map[string]any{"start": "2026-12-01", "end": "2026-12-31", "type": "movie"},
			},
		})
		require.NoError(t, err)
		assert.False(t, res.IsError)
		assert.Equal(t, "2026-12-01", capturedQuery["start"][0])
		assert.Equal(t, "2026-12-31", capturedQuery["end"][0])
		assert.Equal(t, "movie", capturedQuery["type"][0])
		text := res.Content[0].(mcp.TextContent).Text
		assert.Contains(t, text, `"title_name": "Severance"`)
		assert.Contains(t, text, `"episode_name": "Pilot"`)
		assert.Contains(t, text, `"sonarr_id": 7`)
		assert.NotContains(t, text, "cover_url")
		assert.NotContains(t, text, "accent_hex")
		assert.NotContains(t, text, "watch_providers")
		assert.NotContains(t, text, "overview")

		// Boundary: type=all omitted, start == end allowed
		res, err = tool.Handler(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name:      "trackarr_get_calendar",
				Arguments: map[string]any{"start": "2026-12-15", "end": "2026-12-15", "type": "all"},
			},
		})
		require.NoError(t, err)
		assert.False(t, res.IsError)
		_, hasType := capturedQuery["type"]
		assert.False(t, hasType)

		// Boundary: omitted type and empty/null responses return []
		for _, m := range []string{"empty", "null"} {
			mode = m
			res, err = tool.Handler(ctx, mcp.CallToolRequest{
				Params: mcp.CallToolParams{Name: "trackarr_get_calendar"},
			})
			require.NoError(t, err)
			assert.False(t, res.IsError)
			assert.Equal(t, "[]", res.Content[0].(mcp.TextContent).Text)
			_, hasType = capturedQuery["type"]
			assert.False(t, hasType)
		}

		// Validation errors (never hit backend)
		invalidCases := []struct {
			name string
			args map[string]any
		}{
			{name: "invalid start format", args: map[string]any{"start": "2026/12/01"}},
			{name: "invalid end format", args: map[string]any{"end": "2026-13-40"}},
			{name: "start after end", args: map[string]any{"start": "2026-12-20", "end": "2026-12-10"}},
			{name: "invalid type", args: map[string]any{"type": "documentary"}},
		}
		for _, tc := range invalidCases {
			mode = "nominal"
			before := hitCount
			res, err = tool.Handler(ctx, mcp.CallToolRequest{
				Params: mcp.CallToolParams{Name: "trackarr_get_calendar", Arguments: tc.args},
			})
			require.NoError(t, err)
			assert.True(t, res.IsError, tc.name)
			assert.Equal(t, before, hitCount, tc.name+" should not hit backend")
		}

		// HTTP 403 / 500 errors
		for _, m := range []string{"403", "500"} {
			mode = m
			res, err = tool.Handler(ctx, mcp.CallToolRequest{
				Params: mcp.CallToolParams{Name: "trackarr_get_calendar"},
			})
			require.NoError(t, err)
			assert.True(t, res.IsError, m)
			assert.Contains(t, res.Content[0].(mcp.TextContent).Text, "HTTP "+m)
		}
	})

	t.Run("trackarr_get_recommendations", func(t *testing.T) {
		var hitCount int
		mode := "nominal"
		ts, client := setupTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			hitCount++
			assert.Equal(t, "/api/titles/42/recommendations", r.URL.Path)
			switch mode {
			case "empty":
				_, _ = w.Write([]byte(`[]`))
			case "null":
				_, _ = w.Write([]byte(`null`))
			case "403":
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"message":"API key lacks required scope 'library:read'"}`))
			case "404":
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"message":"Title not found"}`))
			default:
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{
						"tmdb_id":        27205,
						"media_type":     "movie",
						"type":           "movie",
						"title":          "Inception",
						"original_title": "Inception",
						"release_date":   "2010-07-16",
						"year":           2010,
						"cover_url":      "https://image.tmdb.org/t/p/w500/poster.jpg",
						"overview":       "Heavy overview text omitted in compact DTO",
						"vote_average":   8.4,
						"popularity":     99.2,
						"is_anime":       false,
						"in_library":     true,
						"local_title_id": 7,
						"status":         "completed",
						"my_rating":      9,
						"imdb_id":        "tt1375666",
						"radarr_id":      11,
					},
				})
			}
		})
		defer ts.Close()

		s := server.NewMCPServer("trackarr-test", "1.0.0")
		registerTools(s, client)
		tool := s.GetTool("trackarr_get_recommendations")
		require.NotNil(t, tool)

		// Nominal compaction
		res, err := tool.Handler(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{Name: "trackarr_get_recommendations", Arguments: map[string]any{"id": 42}},
		})
		require.NoError(t, err)
		assert.False(t, res.IsError)
		text := res.Content[0].(mcp.TextContent).Text
		assert.Contains(t, text, `"tmdb_id": 27205`)
		assert.Contains(t, text, `"local_title_id": 7`)
		assert.Contains(t, text, `"radarr_id": 11`)
		assert.NotContains(t, text, "cover_url")
		assert.NotContains(t, text, "overview")

		// Boundary: empty / null returns []
		for _, m := range []string{"empty", "null"} {
			mode = m
			res, err = tool.Handler(ctx, mcp.CallToolRequest{
				Params: mcp.CallToolParams{Name: "trackarr_get_recommendations", Arguments: map[string]any{"id": 42}},
			})
			require.NoError(t, err)
			assert.False(t, res.IsError)
			assert.Equal(t, "[]", res.Content[0].(mcp.TextContent).Text)
		}

		// Validation errors: missing, 0, negative id
		for _, args := range []map[string]any{{}, {"id": 0}, {"id": -3}} {
			before := hitCount
			res, err = tool.Handler(ctx, mcp.CallToolRequest{
				Params: mcp.CallToolParams{Name: "trackarr_get_recommendations", Arguments: args},
			})
			require.NoError(t, err)
			assert.True(t, res.IsError)
			assert.Equal(t, before, hitCount)
		}

		// HTTP 403 / 404
		for _, m := range []string{"403", "404"} {
			mode = m
			res, err = tool.Handler(ctx, mcp.CallToolRequest{
				Params: mcp.CallToolParams{Name: "trackarr_get_recommendations", Arguments: map[string]any{"id": 42}},
			})
			require.NoError(t, err)
			assert.True(t, res.IsError)
			assert.Contains(t, res.Content[0].(mcp.TextContent).Text, "HTTP "+m)
		}
	})

	t.Run("trackarr_get_trending", func(t *testing.T) {
		var capturedQuery map[string][]string
		var hitCount int
		mode := "nominal"
		ts, client := setupTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			hitCount++
			assert.Equal(t, "/api/discover/trending", r.URL.Path)
			capturedQuery = r.URL.Query()
			switch mode {
			case "empty":
				_, _ = w.Write([]byte(`[]`))
			case "403":
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"message":"API key lacks required scope 'library:read'"}`))
			case "500":
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":"upstream failed"}`))
			default:
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{
						"tmdb_id":      1234,
						"media_type":   "tv",
						"type":         "series",
						"title":        "Frieren",
						"year":         2023,
						"cover_url":    "https://image.tmdb.org/t/p/w500/frieren.jpg",
						"overview":     "Elven mage journey",
						"vote_average": 9.1,
						"popularity":   120.5,
						"is_anime":     true,
						"in_library":   false,
					},
				})
			}
		})
		defer ts.Close()

		s := server.NewMCPServer("trackarr-test", "1.0.0")
		registerTools(s, client)
		tool := s.GetTool("trackarr_get_trending")
		require.NotNil(t, tool)

		// Nominal type=anime
		res, err := tool.Handler(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{Name: "trackarr_get_trending", Arguments: map[string]any{"type": "anime"}},
		})
		require.NoError(t, err)
		assert.False(t, res.IsError)
		assert.Equal(t, "anime", capturedQuery["type"][0])
		text := res.Content[0].(mcp.TextContent).Text
		assert.Contains(t, text, `"title": "Frieren"`)
		assert.NotContains(t, text, "cover_url")
		assert.NotContains(t, text, "overview")

		// Boundary: omitted type and type=all omit ?type=
		for _, args := range []map[string]any{{}, {"type": "all"}} {
			res, err = tool.Handler(ctx, mcp.CallToolRequest{
				Params: mcp.CallToolParams{Name: "trackarr_get_trending", Arguments: args},
			})
			require.NoError(t, err)
			assert.False(t, res.IsError)
			_, hasType := capturedQuery["type"]
			assert.False(t, hasType)
		}

		// Boundary: empty []
		mode = "empty"
		res, err = tool.Handler(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{Name: "trackarr_get_trending"},
		})
		require.NoError(t, err)
		assert.False(t, res.IsError)
		assert.Equal(t, "[]", res.Content[0].(mcp.TextContent).Text)

		// Error: invalid type
		mode = "nominal"
		before := hitCount
		res, err = tool.Handler(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{Name: "trackarr_get_trending", Arguments: map[string]any{"type": "book"}},
		})
		require.NoError(t, err)
		assert.True(t, res.IsError)
		assert.Equal(t, before, hitCount)

		// HTTP 403 / 500
		for _, m := range []string{"403", "500"} {
			mode = m
			res, err = tool.Handler(ctx, mcp.CallToolRequest{
				Params: mcp.CallToolParams{Name: "trackarr_get_trending"},
			})
			require.NoError(t, err)
			assert.True(t, res.IsError)
			assert.Contains(t, res.Content[0].(mcp.TextContent).Text, "HTTP "+m)
		}
	})
}

func TestTools_RegisteredCount27(t *testing.T) {
	client := NewClient("http://127.0.0.1:1", "trck_live_testkey", time.Second)
	s := server.NewMCPServer("trackarr-test", "1.0.0", server.WithToolCapabilities(false))
	registerTools(s, client)

	rawResp := s.HandleMessage(context.Background(), json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	respBytes, err := json.Marshal(rawResp)
	require.NoError(t, err)

	var listResp struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal(respBytes, &listResp))

	got := make([]string, 0, len(listResp.Result.Tools))
	for _, tool := range listResp.Result.Tools {
		got = append(got, tool.Name)
	}

	expected := []string{
		"trackarr_search",
		"trackarr_get_title",
		"trackarr_get_continue_watching",
		"trackarr_resolve_url",
		"trackarr_get_stats",
		"trackarr_add_title",
		"trackarr_batch_add",
		"trackarr_update_title",
		"trackarr_set_episode_watched",
		"trackarr_delete_title",
		"trackarr_push_to_arr",
		"trackarr_get_upcoming",
		"trackarr_get_active_playback",
		"trackarr_search_people",
		"trackarr_get_person_radar",
		"trackarr_get_history",
		"trackarr_record_rewatch",
		"trackarr_get_arr_status",
		"trackarr_set_sonarr_season_monitoring",
		"trackarr_trigger_arr_search",
		"trackarr_list_releases",
		"trackarr_get_calendar",
		"trackarr_get_recommendations",
		"trackarr_get_trending",
		"trackarr_batch_watch_episodes",
		"trackarr_manage_share",
		"trackarr_refresh_title",
	}
	assert.Len(t, got, 27)
	assert.ElementsMatch(t, expected, got)
}

func TestTools_V3WriteShareRefreshParity(t *testing.T) {
	ctx := context.Background()

	t.Run("trackarr_batch_watch_episodes", func(t *testing.T) {
		var hitCount int
		var lastMethod string
		var lastBody struct {
			EpisodeIDs []int64 `json:"episode_ids"`
			Watched    *bool   `json:"watched"`
		}
		mode := "nominal"
		ts, client := setupTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			hitCount++
			lastMethod = r.Method
			assert.Equal(t, "/api/titles/15/episodes/batch-watch", r.URL.Path)
			require.NoError(t, json.NewDecoder(r.Body).Decode(&lastBody))
			switch mode {
			case "400":
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"message":"Invalid request"}`))
			case "403":
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"message":"API key lacks required scope 'library:write'"}`))
			case "500":
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":"database error"}`))
			default:
				_ = json.NewEncoder(w).Encode(map[string]any{
					"id":               15,
					"type":             "series",
					"status":           "watching",
					"watched_episodes": 2,
					"total_episodes":   10,
					"overview":         "Heavy overview omitted",
					"genres":           "Drama",
					"names":            []map[string]any{{"name": "Andor", "is_primary": true}},
					"seasons":          []map[string]any{{"id": 1, "season_number": 1}},
				})
			}
		})
		defer ts.Close()

		s := server.NewMCPServer("trackarr-test", "1.0.0")
		registerTools(s, client)
		tool := s.GetTool("trackarr_batch_watch_episodes")
		require.NotNil(t, tool)
		assert.Contains(t, tool.Tool.Description, "library:write")

		// Nominal: watched=false and watched=true
		for _, watched := range []bool{false, true} {
			res, err := tool.Handler(ctx, mcp.CallToolRequest{
				Params: mcp.CallToolParams{
					Name:      "trackarr_batch_watch_episodes",
					Arguments: map[string]any{"title_id": 15, "episode_ids": []any{101, 102}, "watched": watched},
				},
			})
			require.NoError(t, err)
			assert.False(t, res.IsError)
			assert.Equal(t, http.MethodPost, lastMethod)
			assert.Equal(t, []int64{101, 102}, lastBody.EpisodeIDs)
			require.NotNil(t, lastBody.Watched)
			assert.Equal(t, watched, *lastBody.Watched)
			text := res.Content[0].(mcp.TextContent).Text
			assert.Contains(t, text, `"name": "Andor"`)
			assert.Contains(t, text, `"progress": "2/10 episodes"`)
			assert.NotContains(t, text, "overview")
			assert.NotContains(t, text, "seasons")
		}

		// Nominal: SetEpisodeWatched delegates to BatchWatchEpisodes
		require.NoError(t, client.SetEpisodeWatched(ctx, 15, 103, false))
		assert.Equal(t, []int64{103}, lastBody.EpisodeIDs)
		require.NotNil(t, lastBody.Watched)
		assert.False(t, *lastBody.Watched)

		// Boundary: >32768-byte payload rejected client-side before HTTP request
		tooManyIDs := make([]any, 5000)
		for i := range tooManyIDs {
			tooManyIDs[i] = 100000 + i
		}
		before := hitCount
		res, err := tool.Handler(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name:      "trackarr_batch_watch_episodes",
				Arguments: map[string]any{"title_id": 15, "episode_ids": tooManyIDs, "watched": true},
			},
		})
		require.NoError(t, err)
		assert.True(t, res.IsError)
		assert.Contains(t, res.Content[0].(mcp.TextContent).Text, "32768")
		assert.Contains(t, res.Content[0].(mcp.TextContent).Text, "split")
		assert.Equal(t, before, hitCount)

		// Validation errors (never hit backend)
		invalidCases := []struct {
			name string
			args map[string]any
		}{
			{name: "missing title_id", args: map[string]any{"episode_ids": []any{1}, "watched": true}},
			{name: "zero title_id", args: map[string]any{"title_id": 0, "episode_ids": []any{1}, "watched": true}},
			{name: "negative title_id", args: map[string]any{"title_id": -2, "episode_ids": []any{1}, "watched": true}},
			{name: "missing watched", args: map[string]any{"title_id": 15, "episode_ids": []any{1}}},
			{name: "missing episode_ids", args: map[string]any{"title_id": 15, "watched": true}},
			{name: "empty episode_ids", args: map[string]any{"title_id": 15, "episode_ids": []any{}, "watched": true}},
			{name: "zero episode id", args: map[string]any{"title_id": 15, "episode_ids": []any{1, 0}, "watched": true}},
			{name: "negative episode id", args: map[string]any{"title_id": 15, "episode_ids": []any{-5}, "watched": true}},
			{name: "null episode id", args: map[string]any{"title_id": 15, "episode_ids": []any{1, nil}, "watched": true}},
			{name: "float episode id", args: map[string]any{"title_id": 15, "episode_ids": []any{1, 2.5}, "watched": true}},
			{name: "string episode id", args: map[string]any{"title_id": 15, "episode_ids": []any{1, "2"}, "watched": true}},
			{name: "non-array episode_ids", args: map[string]any{"title_id": 15, "episode_ids": "123", "watched": true}},
		}
		for _, tc := range invalidCases {
			before := hitCount
			res, err = tool.Handler(ctx, mcp.CallToolRequest{
				Params: mcp.CallToolParams{Name: "trackarr_batch_watch_episodes", Arguments: tc.args},
			})
			require.NoError(t, err)
			assert.True(t, res.IsError, tc.name)
			assert.Equal(t, before, hitCount, tc.name+" should not hit backend")
		}

		// HTTP 400 / 403 / 500
		for _, m := range []string{"400", "403", "500"} {
			mode = m
			res, err = tool.Handler(ctx, mcp.CallToolRequest{
				Params: mcp.CallToolParams{
					Name:      "trackarr_batch_watch_episodes",
					Arguments: map[string]any{"title_id": 15, "episode_ids": []any{101}, "watched": true},
				},
			})
			require.NoError(t, err)
			assert.True(t, res.IsError, m)
			assert.Contains(t, res.Content[0].(mcp.TextContent).Text, "HTTP "+m)
		}
	})

	t.Run("trackarr_manage_share", func(t *testing.T) {
		const secretToken = "SUPERSECRET_RAW_SHARE_TOKEN_987654"
		const secretShareURL = "/s/" + secretToken

		var hitCount int
		var lastMethod string
		mode := "nominal"
		ts, client := setupTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			hitCount++
			lastMethod = r.Method
			assert.Equal(t, "/api/titles/42/share", r.URL.Path)

			switch mode {
			case "get_204":
				w.WriteHeader(http.StatusNoContent)
			case "get_legacy":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"share": map[string]any{
						"id":           9,
						"title_id":     42,
						"token_prefix": "legacy01",
						"created_at":   "2026-01-01T00:00:00Z",
					},
					"share_url": "",
				})
			case "revoke_200":
				w.WriteHeader(http.StatusOK)
			case "403":
				w.WriteHeader(http.StatusForbidden)
				if r.Method == http.MethodGet {
					_, _ = w.Write([]byte(`{"message":"API key lacks required scope 'library:read'"}`))
				} else {
					_, _ = w.Write([]byte(`{"message":"API key lacks required scope 'library:write'"}`))
				}
			case "404":
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"message":"title not found"}`))
			default:
				if r.Method == http.MethodDelete {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"share": map[string]any{
						"id":           7,
						"title_id":     42,
						"token_prefix": "SUPERSEC",
						"token":        secretToken,
						"token_hash":   "should-not-appear",
						"created_at":   "2026-12-26T08:00:00Z",
					},
					"share_url": secretShareURL,
				})
			}
		})
		defer ts.Close()

		// Capture stderr across all share calls to guarantee no token/URL logging.
		origStderr := os.Stderr
		rPipe, wPipe, err := os.Pipe()
		require.NoError(t, err)
		os.Stderr = wPipe
		var stderrBuf bytes.Buffer
		stderrDone := make(chan struct{})
		go func() {
			_, _ = io.Copy(&stderrBuf, rPipe)
			close(stderrDone)
		}()
		defer func() {
			_ = wPipe.Close()
			os.Stderr = origStderr
			<-stderrDone
			_ = rPipe.Close()
		}()

		s := server.NewMCPServer("trackarr-test", "1.0.0")
		registerTools(s, client)
		tool := s.GetTool("trackarr_manage_share")
		require.NotNil(t, tool)
		assert.Contains(t, tool.Tool.Description, "library:read")
		assert.Contains(t, tool.Tool.Description, "library:write")

		// Nominal: get (200)
		res, err := tool.Handler(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{Name: "trackarr_manage_share", Arguments: map[string]any{"id": 42, "action": "get"}},
		})
		require.NoError(t, err)
		assert.False(t, res.IsError)
		assert.Equal(t, http.MethodGet, lastMethod)
		text := res.Content[0].(mcp.TextContent).Text
		assert.Contains(t, text, `"active": true`)
		assert.Contains(t, text, `"token_prefix": "SUPERSEC"`)
		assert.Contains(t, text, `"share_url": "`+secretShareURL+`"`)
		assert.NotContains(t, text, "token_hash")
		assert.NotContains(t, text, `"token":`)

		// Nominal: create (200)
		res, err = tool.Handler(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{Name: "trackarr_manage_share", Arguments: map[string]any{"id": 42, "action": "create"}},
		})
		require.NoError(t, err)
		assert.False(t, res.IsError)
		assert.Equal(t, http.MethodPost, lastMethod)
		text = res.Content[0].(mcp.TextContent).Text
		assert.Contains(t, text, `"active": true`)
		assert.Contains(t, text, `"share_url": "`+secretShareURL+`"`)

		// Nominal: revoke (204)
		res, err = tool.Handler(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{Name: "trackarr_manage_share", Arguments: map[string]any{"id": 42, "action": "revoke"}},
		})
		require.NoError(t, err)
		assert.False(t, res.IsError)
		assert.Equal(t, http.MethodDelete, lastMethod)
		text = res.Content[0].(mcp.TextContent).Text
		assert.Contains(t, text, `"active": false`)
		assert.Contains(t, text, `"revoked": true`)
		assert.Contains(t, text, `"title_id": 42`)

		// Boundary: get returning 204 No Content -> {"active": false}
		mode = "get_204"
		res, err = tool.Handler(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{Name: "trackarr_manage_share", Arguments: map[string]any{"id": 42, "action": "get"}},
		})
		require.NoError(t, err)
		assert.False(t, res.IsError)
		var inactive map[string]any
		require.NoError(t, json.Unmarshal([]byte(res.Content[0].(mcp.TextContent).Text), &inactive))
		assert.Equal(t, map[string]any{"active": false}, inactive)

		// Boundary: legacy share with empty share_url omits share_url
		mode = "get_legacy"
		res, err = tool.Handler(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{Name: "trackarr_manage_share", Arguments: map[string]any{"id": 42, "action": "get"}},
		})
		require.NoError(t, err)
		assert.False(t, res.IsError)
		text = res.Content[0].(mcp.TextContent).Text
		assert.Contains(t, text, `"active": true`)
		assert.Contains(t, text, `"token_prefix": "legacy01"`)
		assert.NotContains(t, text, "share_url")

		// Boundary: revoke returning 200 OK
		mode = "revoke_200"
		res, err = tool.Handler(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{Name: "trackarr_manage_share", Arguments: map[string]any{"id": 42, "action": "revoke"}},
		})
		require.NoError(t, err)
		assert.False(t, res.IsError)
		assert.Contains(t, res.Content[0].(mcp.TextContent).Text, `"revoked": true`)

		// Validation errors (never hit backend)
		mode = "nominal"
		invalidCases := []struct {
			name string
			args map[string]any
		}{
			{name: "invalid action", args: map[string]any{"id": 42, "action": "delete"}},
			{name: "missing action", args: map[string]any{"id": 42}},
			{name: "missing id", args: map[string]any{"action": "get"}},
			{name: "zero id", args: map[string]any{"id": 0, "action": "get"}},
			{name: "negative id", args: map[string]any{"id": -1, "action": "revoke"}},
		}
		for _, tc := range invalidCases {
			before := hitCount
			res, err = tool.Handler(ctx, mcp.CallToolRequest{
				Params: mcp.CallToolParams{Name: "trackarr_manage_share", Arguments: tc.args},
			})
			require.NoError(t, err)
			assert.True(t, res.IsError, tc.name)
			assert.Equal(t, before, hitCount, tc.name+" should not hit backend")
		}

		// HTTP 403 split scope: get -> library:read, create/revoke -> library:write
		mode = "403"
		scopeCases := []struct {
			action string
			scope  string
		}{
			{action: "get", scope: "library:read"},
			{action: "create", scope: "library:write"},
			{action: "revoke", scope: "library:write"},
		}
		for _, sc := range scopeCases {
			res, err = tool.Handler(ctx, mcp.CallToolRequest{
				Params: mcp.CallToolParams{Name: "trackarr_manage_share", Arguments: map[string]any{"id": 42, "action": sc.action}},
			})
			require.NoError(t, err)
			assert.True(t, res.IsError)
			errText := res.Content[0].(mcp.TextContent).Text
			assert.Contains(t, errText, "HTTP 403")
			assert.Contains(t, errText, sc.scope)
			assert.NotContains(t, errText, secretToken)
			assert.NotContains(t, errText, secretShareURL)
		}

		// HTTP 404 on create
		mode = "404"
		res, err = tool.Handler(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{Name: "trackarr_manage_share", Arguments: map[string]any{"id": 42, "action": "create"}},
		})
		require.NoError(t, err)
		assert.True(t, res.IsError)
		errText := res.Content[0].(mcp.TextContent).Text
		assert.Contains(t, errText, "HTTP 404")
		assert.NotContains(t, errText, secretToken)

		// Flush stderr pipe and assert zero leakage.
		_ = wPipe.Close()
		os.Stderr = origStderr
		<-stderrDone
		assert.NotContains(t, stderrBuf.String(), secretToken)
		assert.NotContains(t, stderrBuf.String(), secretShareURL)
	})

	t.Run("trackarr_refresh_title", func(t *testing.T) {
		var hitCount int
		var lastRawQuery string
		mode := "nominal"
		ts, client := setupTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			hitCount++
			assert.Equal(t, http.MethodPost, r.Method)
			assert.Equal(t, "/api/titles/42/refresh", r.URL.Path)
			lastRawQuery = r.URL.RawQuery

			switch mode {
			case "sync_empty_200":
				w.WriteHeader(http.StatusOK)
			case "400":
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"message":"invalid title id"}`))
			case "403":
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"message":"API key lacks required scope 'library:write'"}`))
			case "500":
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":"refresh failed"}`))
			default:
				if r.URL.Query().Get("sync") == "true" {
					w.WriteHeader(http.StatusOK)
					_ = json.NewEncoder(w).Encode(map[string]any{
						"id":       42,
						"type":     "movie",
						"year":     2010,
						"status":   "completed",
						"overview": "Heavy overview omitted",
						"names":    []map[string]any{{"name": "Inception", "is_primary": true}},
					})
					return
				}
				w.WriteHeader(http.StatusAccepted)
			}
		})
		defer ts.Close()

		s := server.NewMCPServer("trackarr-test", "1.0.0")
		registerTools(s, client)
		tool := s.GetTool("trackarr_refresh_title")
		require.NotNil(t, tool)
		assert.Contains(t, tool.Tool.Description, "library:write")
		assert.Contains(t, tool.Tool.Description, "30 seconds")

		// Nominal: async (omitted and sync=false)
		for _, args := range []map[string]any{{"id": 42}, {"id": 42, "sync": false}} {
			res, err := tool.Handler(ctx, mcp.CallToolRequest{
				Params: mcp.CallToolParams{Name: "trackarr_refresh_title", Arguments: args},
			})
			require.NoError(t, err)
			assert.False(t, res.IsError)
			assert.Empty(t, lastRawQuery)
			text := res.Content[0].(mcp.TextContent).Text
			assert.Contains(t, text, `"status": "accepted"`)
			assert.Contains(t, text, `"title_id": 42`)
			assert.Contains(t, text, `"sync": false`)
			assert.NotContains(t, text, `"title"`)
		}

		// Nominal: sync=true returns 200 OK with compact title
		res, err := tool.Handler(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{Name: "trackarr_refresh_title", Arguments: map[string]any{"id": 42, "sync": true}},
		})
		require.NoError(t, err)
		assert.False(t, res.IsError)
		assert.Equal(t, "sync=true", lastRawQuery)
		text := res.Content[0].(mcp.TextContent).Text
		assert.Contains(t, text, `"status": "refreshed"`)
		assert.Contains(t, text, `"title_id": 42`)
		assert.Contains(t, text, `"sync": true`)
		assert.Contains(t, text, `"name": "Inception"`)
		assert.NotContains(t, text, "overview")

		// Boundary: sync=true with empty 200 body omits title
		mode = "sync_empty_200"
		res, err = tool.Handler(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{Name: "trackarr_refresh_title", Arguments: map[string]any{"id": 42, "sync": true}},
		})
		require.NoError(t, err)
		assert.False(t, res.IsError)
		text = res.Content[0].(mcp.TextContent).Text
		assert.Contains(t, text, `"status": "refreshed"`)
		assert.Contains(t, text, `"sync": true`)
		assert.NotContains(t, text, `"title"`)

		// Validation errors (never hit backend)
		for _, args := range []map[string]any{{}, {"id": 0}, {"id": -5}} {
			before := hitCount
			res, err = tool.Handler(ctx, mcp.CallToolRequest{
				Params: mcp.CallToolParams{Name: "trackarr_refresh_title", Arguments: args},
			})
			require.NoError(t, err)
			assert.True(t, res.IsError)
			assert.Equal(t, before, hitCount)
		}

		// HTTP 400 / 403 / 500
		for _, m := range []string{"400", "403", "500"} {
			mode = m
			res, err = tool.Handler(ctx, mcp.CallToolRequest{
				Params: mcp.CallToolParams{Name: "trackarr_refresh_title", Arguments: map[string]any{"id": 42}},
			})
			require.NoError(t, err)
			assert.True(t, res.IsError, m)
			assert.Contains(t, res.Content[0].(mcp.TextContent).Text, "HTTP "+m)
		}
	})
}
