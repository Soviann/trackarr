package matching_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Soviann/trackarr/internal/service/matching"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenAICompatClient(t *testing.T) {
	t.Run("nominal_verify_match_and_ping", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "/chat/completions", r.URL.Path)
			assert.Equal(t, "Bearer test-key", r.Header.Get("Authorization"))
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{
					{"message": map[string]string{"content": `{"confirmed": true, "confidence": "high", "reason": "exact match"}`}},
				},
			})
		}))
		defer srv.Close()

		c := matching.NewOpenAICompatClient(srv.URL, "test-key", "qwen2.5:7b")
		require.NoError(t, c.Ping(context.Background()))

		res, err := c.VerifyMatch(context.Background(),
			matching.PlexInfo{Title: "Inception", Year: 2010, Type: "movie"},
			matching.MatchCandidate{Title: "Inception", Year: 2010, TMDBID: 27205},
		)
		require.NoError(t, err)
		assert.True(t, res.Confirmed)
		assert.Equal(t, "high", res.Confidence)
	})

	t.Run("boundary_fallback_without_json_mode_and_markdown_fences", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := calls.Add(1)
			if n == 1 {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error": "response_format not supported"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{
					{"message": map[string]string{"content": "```json\n{\"candidate_title\": \"Dune\", \"candidate_year\": 2021, \"confidence\": \"high\", \"reason\": \"ok\"}\n```"}},
				},
			})
		}))
		defer srv.Close()

		c := matching.NewOpenAICompatClient(srv.URL, "", "llama3.1:8b")
		res, err := c.FuzzyResolve(context.Background(), matching.PlexInfo{Title: "Dne", Year: 2021, Type: "movie"})
		require.NoError(t, err)
		assert.Equal(t, "Dune", res.CandidateTitle)
		assert.Equal(t, int32(2), calls.Load())
	})

	t.Run("error_missing_model_and_http_500", func(t *testing.T) {
		c := matching.NewOpenAICompatClient("http://localhost:11434/v1", "", "")
		assert.Error(t, c.Ping(context.Background()))

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer srv.Close()

		c2 := matching.NewOpenAICompatClient(srv.URL, "", "qwen2.5:7b")
		_, err := c2.VerifyMatch(context.Background(), matching.PlexInfo{Title: "X"}, matching.MatchCandidate{Title: "X"})
		assert.Error(t, err)
	})
}
