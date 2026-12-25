package matching

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Soviann/trackarr/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupPipelineTest creates a full test environment with mocked servers.
func setupPipelineTest(t *testing.T) (*Pipeline, string) {
	t.Helper()

	dataDir := t.TempDir()

	// TMDB mock
	tmdbMux := http.NewServeMux()
	tmdbMux.HandleFunc("/search/movie", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(tmdbSearchResponse{
			Results: []TMDBSearchResult{
				{ID: 550, Title: "Fight Club", ReleaseDate: "1999-10-15"},
			},
		})
	})
	tmdbMux.HandleFunc("/search/tv", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(tmdbSearchResponse{
			Results: []TMDBSearchResult{
				{ID: 1399, Name: "Breaking Bad", FirstAirDate: "2008-01-20"},
			},
		})
	})
	tmdbMux.HandleFunc("/movie/550", func(w http.ResponseWriter, r *http.Request) {
		poster := "/poster550.jpg"
		_ = json.NewEncoder(w).Encode(TMDBMovieDetails{
			ID: 550, Title: "Fight Club", ReleaseDate: "1999-10-15",
			IMDBID: "tt0137523", PosterPath: &poster,
			ExternalIDs: &struct {
				IMDBID string `json:"imdb_id"`
				TVDBID int64  `json:"tvdb_id"`
			}{IMDBID: "tt0137523"},
		})
	})
	tmdbMux.HandleFunc("/tv/1399", func(w http.ResponseWriter, r *http.Request) {
		poster := "/poster1399.jpg"
		_ = json.NewEncoder(w).Encode(TMDBTVDetails{
			ID: 1399, Name: "Breaking Bad", FirstAirDate: "2008-01-20",
			PosterPath: &poster,
			ExternalIDs: &struct {
				IMDBID string `json:"imdb_id"`
				TVDBID int64  `json:"tvdb_id"`
			}{IMDBID: "tt0903747", TVDBID: 81189},
		})
	})
	tmdbMux.HandleFunc("/movie/550/translations", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(tmdbTranslationsResponse{
			Translations: []TMDBTranslation{
				{ISO639: "en", Data: struct {
					Title string `json:"title"`
					Name  string `json:"name"`
				}{Title: "Fight Club"}},
				{ISO639: "fr", Data: struct {
					Title string `json:"title"`
					Name  string `json:"name"`
				}{Title: "Fight Club"}},
			},
		})
	})
	tmdbMux.HandleFunc("/tv/1399/translations", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(tmdbTranslationsResponse{
			Translations: []TMDBTranslation{
				{ISO639: "en", Data: struct {
					Title string `json:"title"`
					Name  string `json:"name"`
				}{Name: "Breaking Bad"}},
				{ISO639: "fr", Data: struct {
					Title string `json:"title"`
					Name  string `json:"name"`
				}{Name: "Breaking Bad"}},
			},
		})
	})
	tmdbMux.HandleFunc("/image/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("fake-cover"))
	})
	tmdbServer := httptest.NewServer(tmdbMux)
	t.Cleanup(tmdbServer.Close)

	tmdbClient := NewTMDBClient("test-key")
	tmdbClient.baseURL = tmdbServer.URL

	// Gemini mock
	geminiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(geminiOKResponse(`{"confirmed": true, "confidence": "high", "reason": "Exact match"}`))
	}))
	t.Cleanup(geminiServer.Close)

	geminiClient := NewGeminiClient([]string{"test-key"})
	geminiClient.apiURL = geminiServer.URL

	// AniList mock
	anilistServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req graphqlRequest
		_ = json.NewDecoder(r.Body).Decode(&req)

		if contains(req.Query, "Page(perPage") {
			eps := 12
			year := 2015
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"Page": map[string]any{
						"media": []any{
							map[string]any{
								"id":       21,
								"title":    map[string]string{"romaji": "One Punch Man", "english": "One Punch Man"},
								"episodes": eps, "format": "TV", "seasonYear": year,
							},
						},
					},
				},
			})
		} else if contains(req.Query, "Media(id") {
			eps := 12
			year := 2015
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"Media": map[string]any{
						"id": 21, "title": map[string]string{"romaji": "One Punch Man", "english": "One Punch Man"},
						"episodes": eps, "format": "TV", "seasonYear": year,
					},
				},
			})
		}
	}))
	t.Cleanup(anilistServer.Close)

	anilistClient := NewAniListClient()
	anilistClient.apiURL = anilistServer.URL

	pipeline := NewPipeline(tmdbClient, anilistClient, geminiClient, nil, dataDir)
	return pipeline, dataDir
}

func TestPipeline_Step1_PlexIDsConfirmed(t *testing.T) {
	pipeline, dataDir := setupPipelineTest(t)

	result, err := pipeline.Run(context.Background(), MatchInput{
		Title:  "Fight Club",
		Year:   1999,
		Type:   model.TitleTypeMovie,
		IMDBID: "tt0137523",
		TMDBID: 550,
	})
	require.NoError(t, err)
	assert.Equal(t, model.MatchStatusConfirmed, result.MatchStatus)
	assert.Equal(t, MatchSourcePlexIDs, result.MatchSource)
	assert.Equal(t, "tt0137523", result.IMDBID)
	assert.Equal(t, int64(550), result.TMDBID)
	assert.NotEmpty(t, result.Names)

	// Cover should be downloaded
	assert.NotEmpty(t, result.CoverFile)
	_, err = os.Stat(filepath.Join(dataDir, "covers", result.CoverFile))
	assert.NoError(t, err)
}

func TestPipeline_Step3_TMDBSearch(t *testing.T) {
	pipeline, _ := setupPipelineTest(t)

	// No Plex IDs — forces TMDB search (Step 3) then Gemini verification (Step 5)
	result, err := pipeline.Run(context.Background(), MatchInput{
		Title: "Fight Club",
		Year:  1999,
		Type:  model.TitleTypeMovie,
	})
	require.NoError(t, err)
	// Gemini confirms with high confidence → confirmed
	assert.Equal(t, model.MatchStatusConfirmed, result.MatchStatus)
	assert.Equal(t, MatchSourceTMDBSearch, result.MatchSource)
	assert.Equal(t, int64(550), result.TMDBID)
	assert.Equal(t, "tt0137523", result.IMDBID)
}

func TestPipeline_Step3_TVSearch(t *testing.T) {
	pipeline, _ := setupPipelineTest(t)

	result, err := pipeline.Run(context.Background(), MatchInput{
		Title: "Breaking Bad",
		Year:  2008,
		Type:  model.TitleTypeSeries,
	})
	require.NoError(t, err)
	assert.Equal(t, model.MatchStatusConfirmed, result.MatchStatus)
	assert.Equal(t, MatchSourceTMDBSearch, result.MatchSource)
	assert.Equal(t, int64(1399), result.TMDBID)
	assert.Equal(t, "tt0903747", result.IMDBID)
	assert.Equal(t, int64(81189), result.TVDBID)
}

func TestPipeline_Step4_AniListSearch(t *testing.T) {
	// Create pipeline with a TMDB that returns no results
	dataDir := t.TempDir()

	tmdbMux := http.NewServeMux()
	tmdbMux.HandleFunc("/search/movie", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(tmdbSearchResponse{})
	})
	tmdbMux.HandleFunc("/search/tv", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(tmdbSearchResponse{})
	})
	tmdbServer := httptest.NewServer(tmdbMux)
	defer tmdbServer.Close()

	tmdbClient := NewTMDBClient("key")
	tmdbClient.baseURL = tmdbServer.URL

	anilistServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req graphqlRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if contains(req.Query, "Page(perPage") {
			eps := 12
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"Page": map[string]any{
						"media": []any{
							map[string]any{
								"id": 21, "title": map[string]string{"romaji": "One Punch Man", "english": "One Punch Man"},
								"episodes": eps, "format": "TV",
							},
						},
					},
				},
			})
		} else {
			eps := 12
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"Media": map[string]any{
						"id": 21, "title": map[string]string{"romaji": "One Punch Man", "english": "One Punch Man"},
						"episodes": eps, "format": "TV",
					},
				},
			})
		}
	}))
	defer anilistServer.Close()

	anilistClient := NewAniListClient()
	anilistClient.apiURL = anilistServer.URL

	geminiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(geminiOKResponse(`{"confirmed": true, "confidence": "high", "reason": "match"}`))
	}))
	defer geminiServer.Close()

	geminiClient := NewGeminiClient([]string{"key"})
	geminiClient.apiURL = geminiServer.URL

	pipeline := NewPipeline(tmdbClient, anilistClient, geminiClient, nil, dataDir)

	result, err := pipeline.Run(context.Background(), MatchInput{
		Title: "One Punch Man",
		Year:  2015,
		Type:  model.TitleTypeSeries,
	})
	require.NoError(t, err)
	assert.Equal(t, MatchSourceAniListSearch, result.MatchSource)
	assert.Equal(t, int64(21), result.AniListID)
	assert.True(t, result.IsAnime)
}

func TestPipeline_NoMatch(t *testing.T) {
	dataDir := t.TempDir()

	// TMDB returns no results, no AniList (not anime)
	tmdbServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(tmdbSearchResponse{})
	}))
	defer tmdbServer.Close()

	tmdbClient := NewTMDBClient("key")
	tmdbClient.baseURL = tmdbServer.URL

	// Gemini fuzzy also fails
	geminiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(geminiOKResponse(`{"candidate_title": "", "candidate_year": 0, "confidence": "low", "reason": "unknown"}`))
	}))
	defer geminiServer.Close()

	geminiClient := NewGeminiClient([]string{"key"})
	geminiClient.apiURL = geminiServer.URL

	pipeline := NewPipeline(tmdbClient, nil, geminiClient, nil, dataDir)

	result, err := pipeline.Run(context.Background(), MatchInput{
		Title: "Some Obscure Title",
		Year:  2020,
		Type:  model.TitleTypeMovie,
	})
	require.NoError(t, err)
	assert.Equal(t, model.MatchStatusUnconfirmed, result.MatchStatus)
	assert.Equal(t, MatchSourceNone, result.MatchSource)
	assert.NotEmpty(t, result.Names)
	assert.Equal(t, "Some Obscure Title", result.Names[0].Name)
}

func TestPipeline_Step5_GeminiFuzzy(t *testing.T) {
	dataDir := t.TempDir()

	// TMDB: rejette le titre brut, accepte le titre résolu par Gemini
	tmdbMux := http.NewServeMux()
	tmdbMux.HandleFunc("/search/movie", func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query().Get("query")
		if query == "Fight Club" {
			_ = json.NewEncoder(w).Encode(tmdbSearchResponse{
				Results: []TMDBSearchResult{
					{ID: 550, Title: "Fight Club", ReleaseDate: "1999-10-15"},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(tmdbSearchResponse{})
	})
	tmdbMux.HandleFunc("/movie/550", func(w http.ResponseWriter, r *http.Request) {
		poster := "/poster550.jpg"
		_ = json.NewEncoder(w).Encode(TMDBMovieDetails{
			ID: 550, Title: "Fight Club", ReleaseDate: "1999-10-15",
			IMDBID: "tt0137523", PosterPath: &poster,
			ExternalIDs: &struct {
				IMDBID string `json:"imdb_id"`
				TVDBID int64  `json:"tvdb_id"`
			}{IMDBID: "tt0137523"},
		})
	})
	tmdbMux.HandleFunc("/movie/550/translations", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(tmdbTranslationsResponse{})
	})
	tmdbMux.HandleFunc("/image/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("cover"))
	})
	tmdbServer := httptest.NewServer(tmdbMux)
	defer tmdbServer.Close()

	tmdbClient := NewTMDBClient("key")
	tmdbClient.baseURL = tmdbServer.URL

	// Gemini: fuzzy renvoie "Fight Club" comme candidat
	geminiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(geminiOKResponse(`{"candidate_title": "Fight Club", "candidate_year": 1999, "confidence": "high", "reason": "typo"}`))
	}))
	defer geminiServer.Close()

	geminiClient := NewGeminiClient([]string{"key"})
	geminiClient.apiURL = geminiServer.URL

	pipeline := NewPipeline(tmdbClient, nil, geminiClient, nil, dataDir)

	result, err := pipeline.Run(context.Background(), MatchInput{
		Title: "FightClub",
		Year:  1999,
		Type:  model.TitleTypeMovie,
	})
	require.NoError(t, err)
	assert.Equal(t, MatchSourceGeminiFuzzy, result.MatchSource)
	assert.Equal(t, model.MatchStatusUnconfirmed, result.MatchStatus)
	assert.Equal(t, int64(550), result.TMDBID)
	assert.Equal(t, "tt0137523", result.IMDBID)
}

func TestPipeline_Step2_CrossRef(t *testing.T) {
	dataDir := t.TempDir()

	// Create crossref DB
	crossrefJSON := `{"data": [{"sources": ["https://anilist.co/anime/21", "https://www.themoviedb.org/tv/46298", "https://www.thetvdb.com/series/85004", "https://www.imdb.com/title/tt0388629/"], "title": "One Piece", "type": "TV", "episodes": 1000}]}`
	crossrefPath := filepath.Join(dataDir, "crossref.json")
	require.NoError(t, os.WriteFile(crossrefPath, []byte(crossrefJSON), 0o644))

	crossDB, err := LoadCrossRefDB(crossrefPath)
	require.NoError(t, err)

	// TMDB mock for enrichment
	tmdbMux := http.NewServeMux()
	tmdbMux.HandleFunc("/tv/46298", func(w http.ResponseWriter, r *http.Request) {
		poster := "/op.jpg"
		_ = json.NewEncoder(w).Encode(TMDBTVDetails{
			ID: 46298, Name: "One Piece", PosterPath: &poster,
			ExternalIDs: &struct {
				IMDBID string `json:"imdb_id"`
				TVDBID int64  `json:"tvdb_id"`
			}{IMDBID: "tt0388629", TVDBID: 85004},
		})
	})
	tmdbMux.HandleFunc("/tv/46298/translations", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(tmdbTranslationsResponse{
			Translations: []TMDBTranslation{
				{ISO639: "en", Data: struct {
					Title string `json:"title"`
					Name  string `json:"name"`
				}{Name: "One Piece"}},
			},
		})
	})
	tmdbMux.HandleFunc("/image/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("cover"))
	})
	tmdbServer := httptest.NewServer(tmdbMux)
	defer tmdbServer.Close()

	tmdbClient := NewTMDBClient("key")
	tmdbClient.baseURL = tmdbServer.URL

	pipeline := NewPipeline(tmdbClient, nil, nil, crossDB, dataDir)

	// Input: only TVDB ID known → crossref should resolve TMDB + IMDB + AniList
	result, err := pipeline.Run(context.Background(), MatchInput{
		Title:  "One Piece",
		Year:   1999,
		Type:   model.TitleTypeSeries,
		TVDBID: 85004,
	})
	require.NoError(t, err)
	assert.Equal(t, model.MatchStatusConfirmed, result.MatchStatus)
	assert.Equal(t, MatchSourceCrossRef, result.MatchSource)
	assert.Equal(t, int64(46298), result.TMDBID)
	assert.Equal(t, "tt0388629", result.IMDBID)
	assert.Equal(t, int64(21), result.AniListID)
	// Should be detected as anime due to AniList ID
	assert.True(t, result.IsAnime)
}

func TestPipeline_IMDBConflict_TMDBWins(t *testing.T) {
	dataDir := t.TempDir()

	// TMDB mock: title 550 returns IMDB "tt0137523"
	tmdbMux := http.NewServeMux()
	tmdbMux.HandleFunc("/movie/550", func(w http.ResponseWriter, r *http.Request) {
		poster := "/poster550.jpg"
		_ = json.NewEncoder(w).Encode(TMDBMovieDetails{
			ID: 550, Title: "Fight Club", ReleaseDate: "1999-10-15",
			IMDBID: "tt0137523", PosterPath: &poster,
			ExternalIDs: &struct {
				IMDBID string `json:"imdb_id"`
				TVDBID int64  `json:"tvdb_id"`
			}{IMDBID: "tt0137523"},
		})
	})
	tmdbMux.HandleFunc("/movie/550/translations", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(tmdbTranslationsResponse{})
	})
	tmdbMux.HandleFunc("/image/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("fake-cover"))
	})
	tmdbServer := httptest.NewServer(tmdbMux)
	defer tmdbServer.Close()
	tmdbClient := NewTMDBClient("test-key")
	tmdbClient.baseURL = tmdbServer.URL

	// TVDB mock: TVDB ID 999 returns a CONFLICTING IMDB "tt9999999"
	tvdbMux := http.NewServeMux()
	tvdbMux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]string{"token": "test-token"},
		})
	})
	tvdbMux.HandleFunc("/movies/999/extended", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"id":   999,
				"name": "Fight Club",
				"remoteIds": []map[string]any{
					{"id": "tt9999999", "sourceId": 2}, // IMDB, conflicts with TMDB
				},
			},
		})
	})
	tvdbServer := httptest.NewServer(tvdbMux)
	defer tvdbServer.Close()
	tvdbClient := NewTVDBClient("test-key")
	tvdbClient.SetBaseURL(tvdbServer.URL)

	pipeline := NewPipeline(tmdbClient, nil, nil, nil, dataDir)
	pipeline.SetTVDB(tvdbClient)

	result, err := pipeline.Run(context.Background(), MatchInput{
		Title:  "Fight Club",
		Year:   1999,
		Type:   model.TitleTypeMovie,
		TMDBID: 550,
		TVDBID: 999,
	})
	require.NoError(t, err)
	assert.Equal(t, model.MatchStatusPendingReview, result.MatchStatus)
	assert.Equal(t, MatchSourcePlexIDs, result.MatchSource)
	assert.Equal(t, "tt0137523", result.IMDBID, "TMDB IMDB ID should win over TVDB's conflicting value")
}

// setupTMDBOnly returns a pipeline with a TMDB mock that matches "Fight Club"
// (movie/1999/TMDB 550) and the provided Gemini client (may be nil).
func setupTMDBOnly(t *testing.T, geminiClient *GeminiClient) *Pipeline {
	t.Helper()
	dataDir := t.TempDir()

	tmdbMux := http.NewServeMux()
	tmdbMux.HandleFunc("/search/movie", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(tmdbSearchResponse{
			Results: []TMDBSearchResult{
				{ID: 550, Title: "Fight Club", ReleaseDate: "1999-10-15"},
			},
		})
	})
	tmdbMux.HandleFunc("/movie/550", func(w http.ResponseWriter, r *http.Request) {
		poster := "/poster550.jpg"
		_ = json.NewEncoder(w).Encode(TMDBMovieDetails{
			ID: 550, Title: "Fight Club", ReleaseDate: "1999-10-15",
			IMDBID: "tt0137523", PosterPath: &poster,
			ExternalIDs: &struct {
				IMDBID string `json:"imdb_id"`
				TVDBID int64  `json:"tvdb_id"`
			}{IMDBID: "tt0137523"},
		})
	})
	tmdbMux.HandleFunc("/movie/550/translations", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(tmdbTranslationsResponse{})
	})
	tmdbMux.HandleFunc("/image/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("fake-cover"))
	})
	tmdbServer := httptest.NewServer(tmdbMux)
	t.Cleanup(tmdbServer.Close)

	tmdbClient := NewTMDBClient("test-key")
	tmdbClient.baseURL = tmdbServer.URL

	return NewPipeline(tmdbClient, nil, geminiClient, nil, dataDir)
}

func TestPipeline_GeminiMediumConfidence_Unconfirmed(t *testing.T) {
	geminiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(geminiOKResponse(`{"confirmed": true, "confidence": "medium", "reason": "Partial match"}`))
	}))
	t.Cleanup(geminiServer.Close)

	geminiClient := NewGeminiClient([]string{"test-key"})
	geminiClient.apiURL = geminiServer.URL

	pipeline := setupTMDBOnly(t, geminiClient)
	result, err := pipeline.Run(context.Background(), MatchInput{
		Title: "Fight Club",
		Year:  1999,
		Type:  model.TitleTypeMovie,
	})
	require.NoError(t, err)
	// Medium confidence does not auto-confirm
	assert.Equal(t, model.MatchStatusUnconfirmed, result.MatchStatus)
}

func TestPipeline_GeminiHTTPError_Unconfirmed(t *testing.T) {
	geminiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "internal error", http.StatusInternalServerError)
	}))
	t.Cleanup(geminiServer.Close)

	geminiClient := NewGeminiClient([]string{"test-key"})
	geminiClient.apiURL = geminiServer.URL

	pipeline := setupTMDBOnly(t, geminiClient)
	result, err := pipeline.Run(context.Background(), MatchInput{
		Title: "Fight Club",
		Year:  1999,
		Type:  model.TitleTypeMovie,
	})
	require.NoError(t, err)
	// Gemini HTTP error → unconfirmed, pipeline does not fail
	assert.Equal(t, model.MatchStatusUnconfirmed, result.MatchStatus)
}

func TestPipeline_NoGemini_PendingReview(t *testing.T) {
	pipeline := setupTMDBOnly(t, nil)
	result, err := pipeline.Run(context.Background(), MatchInput{
		Title: "Fight Club",
		Year:  1999,
		Type:  model.TitleTypeMovie,
	})
	require.NoError(t, err)
	// No Gemini configured → pending_review for human triage
	assert.Equal(t, model.MatchStatusPendingReview, result.MatchStatus)
}

func TestPipeline_NilClients(t *testing.T) {
	// Pipeline should work gracefully with nil optional clients
	pipeline := NewPipeline(nil, nil, nil, nil, t.TempDir())

	result, err := pipeline.Run(context.Background(), MatchInput{
		Title: "Test",
		Year:  2020,
		Type:  model.TitleTypeMovie,
	})
	require.NoError(t, err)
	assert.Equal(t, model.MatchStatusUnconfirmed, result.MatchStatus)
	assert.Equal(t, MatchSourceNone, result.MatchSource)
	assert.Equal(t, "Test", result.Names[0].Name)
}

func TestResolvePlaceholderPrimary(t *testing.T) {
	seed := func() model.TitleName {
		return model.TitleName{Name: "El libro de la selva", Language: "en", IsPrimary: true}
	}

	t.Run("demoted to alias when a fetched English name arrives", func(t *testing.T) {
		names := resolvePlaceholderPrimary([]model.TitleName{
			seed(),
			{Name: "The Jungle Book", Language: "en", IsPrimary: true},
			{Name: "Le Livre de la Jungle", Language: "fr", IsPrimary: false},
		}, "El libro de la selva")
		require.Len(t, names, 3)
		assert.False(t, names[0].IsPrimary, "placeholder must not outrank the fetched English name")
		assert.True(t, names[1].IsPrimary)
	})

	t.Run("dropped when the fetched English name duplicates it", func(t *testing.T) {
		names := resolvePlaceholderPrimary([]model.TitleName{
			seed(),
			{Name: "El libro de la selva", Language: "en", IsPrimary: true},
		}, "El libro de la selva")
		require.Len(t, names, 1)
		assert.True(t, names[0].IsPrimary)
	})

	t.Run("kept primary when no English name was fetched", func(t *testing.T) {
		names := resolvePlaceholderPrimary([]model.TitleName{
			seed(),
			{Name: "Le Livre de la Jungle", Language: "fr", IsPrimary: false},
		}, "El libro de la selva")
		require.Len(t, names, 2)
		assert.True(t, names[0].IsPrimary, "placeholder stays primary as the only display name")
	})

	t.Run("no placeholder present is a no-op", func(t *testing.T) {
		names := resolvePlaceholderPrimary([]model.TitleName{
			{Name: "The Jungle Book", Language: "en", IsPrimary: true},
		}, "El libro de la selva")
		require.Len(t, names, 1)
		assert.True(t, names[0].IsPrimary)
	})
}

func TestPipeline_MultiCandidateDisambiguation(t *testing.T) {
	dataDir := t.TempDir()

	tmdbMux := http.NewServeMux()
	tmdbMux.HandleFunc("/search/tv", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(tmdbSearchResponse{
			Results: []TMDBSearchResult{
				{ID: 100, Name: "Sherlock Holmes", FirstAirDate: "1965-01-01"},
				{ID: 200, Name: "The Adventures of Sherlock Holmes", FirstAirDate: "1984-04-24"},
			},
		})
	})
	tmdbMux.HandleFunc("/tv/200", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(TMDBTVDetails{
			ID: 200, Name: "The Adventures of Sherlock Holmes", FirstAirDate: "1984-04-24",
			ExternalIDs: &struct {
				IMDBID string `json:"imdb_id"`
				TVDBID int64  `json:"tvdb_id"`
			}{IMDBID: "tt0086705", TVDBID: 77800},
		})
	})
	tmdbMux.HandleFunc("/tv/200/translations", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(tmdbTranslationsResponse{
			Translations: []TMDBTranslation{
				{ISO639: "en", Data: struct {
					Title string `json:"title"`
					Name  string `json:"name"`
				}{Name: "The Adventures of Sherlock Holmes"}},
			},
		})
	})
	tmdbMux.HandleFunc("/tv/100", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(TMDBTVDetails{
			ID: 100, Name: "Sherlock Holmes", FirstAirDate: "1965-01-01",
		})
	})
	tmdbMux.HandleFunc("/tv/100/translations", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(tmdbTranslationsResponse{})
	})
	tmdbServer := httptest.NewServer(tmdbMux)
	t.Cleanup(tmdbServer.Close)

	tmdbClient := NewTMDBClient("test-key")
	tmdbClient.baseURL = tmdbServer.URL

	geminiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req geminiRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		prompt := ""
		if len(req.Contents) > 0 && len(req.Contents[0].Parts) > 0 {
			prompt = req.Contents[0].Parts[0].Text
		}

		if strings.Contains(prompt, "disambiguation") {
			assert.Contains(t, prompt, "Un scandale en Bohême")
			_, _ = w.Write(geminiOKResponse(`{"matched_tmdb_id": 200, "confidence": "high", "reason": "1984 series is the exact match"}`))
		} else {
			_, _ = w.Write(geminiOKResponse(`{"confirmed": true, "confidence": "high", "reason": "matches"}`))
		}
	}))
	t.Cleanup(geminiServer.Close)

	geminiClient := NewGeminiClient([]string{"test-key"})
	geminiClient.apiURL = geminiServer.URL

	pipeline := NewPipeline(tmdbClient, nil, geminiClient, nil, dataDir)

	result, err := pipeline.Run(context.Background(), MatchInput{
		Title: "Sherlock Holmes",
		Type:  model.TitleTypeSeries,
		EpisodeHints: EpisodeHints{
			EpisodeName:   "Un scandale en Bohême",
			SeasonNumber:  1,
			EpisodeNumber: 1,
			EpisodeIMDBID: "tt0506445",
		},
	})
	require.NoError(t, err)
	assert.Equal(t, int64(200), result.TMDBID)
	assert.Equal(t, model.MatchStatusConfirmed, result.MatchStatus)
}

func TestPipeline_ResolveURL_TVDBSlug(t *testing.T) {
	tvdbMux := http.NewServeMux()
	tvdbMux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]string{"token": "tok"}})
	})
	tvdbMux.HandleFunc("/series/slug/saint-seiya-soul-of-gold", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(tvdbSeriesResponse{
			Data: &tvdbSeriesDetail{
				ID:   292587,
				Name: "Saint Seiya: Soul of Gold",
			},
		})
	})
	tvdbMux.HandleFunc("/series/292587/extended", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(tvdbSeriesResponse{
			Data: &tvdbSeriesDetail{
				ID:   292587,
				Name: "Saint Seiya: Soul of Gold",
			},
		})
	})
	tvdbMux.HandleFunc("/movies/slug/unknown-movie", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(tvdbMovieResponse{
			Data: &tvdbMovieDetail{
				ID:   999999,
				Name: "Unknown Movie",
			},
		})
	})
	tvdbServer := httptest.NewServer(tvdbMux)
	t.Cleanup(tvdbServer.Close)

	tvdbClient := NewTVDBClient("test-key")
	tvdbClient.baseURL = tvdbServer.URL

	t.Run("unmatched TVDB series returns error instead of empty result", func(t *testing.T) {
		pipeline := NewPipeline(nil, nil, nil, nil, t.TempDir())
		pipeline.SetTVDB(tvdbClient)

		result, err := pipeline.ResolveURL(context.Background(), "https://www.thetvdb.com/series/saint-seiya-soul-of-gold")
		assert.Nil(t, result)
		require.Error(t, err)
	})

	t.Run("unmatched TVDB movie returns error instead of empty result", func(t *testing.T) {
		pipeline := NewPipeline(nil, nil, nil, nil, t.TempDir())
		pipeline.SetTVDB(tvdbClient)

		result, err := pipeline.ResolveURL(context.Background(), "https://www.thetvdb.com/movies/unknown-movie")
		assert.Nil(t, result)
		require.Error(t, err)
	})

	t.Run("TVDB series falls back to TMDB search using slug name", func(t *testing.T) {
		tmdbMux := http.NewServeMux()
		tmdbMux.HandleFunc("/search/tv", func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "Saint Seiya: Soul of Gold", r.URL.Query().Get("query"))
			_ = json.NewEncoder(w).Encode(tmdbSearchResponse{
				Results: []TMDBSearchResult{
					{ID: 62267, Name: "Saint Seiya: Soul of Gold", FirstAirDate: "2015-04-11"},
				},
			})
		})
		tmdbMux.HandleFunc("/tv/62267", func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(TMDBTVDetails{
				ID:           62267,
				Name:         "Saint Seiya: Soul of Gold",
				FirstAirDate: "2015-04-11",
				ExternalIDs: &struct {
					IMDBID string `json:"imdb_id"`
					TVDBID int64  `json:"tvdb_id"`
				}{IMDBID: "tt4590498", TVDBID: 292587},
			})
		})
		tmdbMux.HandleFunc("/tv/62267/translations", func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(tmdbTranslationsResponse{
				Translations: []TMDBTranslation{
					{ISO639: "en", Data: struct {
						Title string `json:"title"`
						Name  string `json:"name"`
					}{Name: "Saint Seiya: Soul of Gold"}},
				},
			})
		})
		tmdbServer := httptest.NewServer(tmdbMux)
		t.Cleanup(tmdbServer.Close)

		tmdbClient := NewTMDBClient("test-key")
		tmdbClient.baseURL = tmdbServer.URL

		pipeline := NewPipeline(tmdbClient, nil, nil, nil, t.TempDir())
		pipeline.SetTVDB(tvdbClient)

		result, err := pipeline.ResolveURL(context.Background(), "https://www.thetvdb.com/series/saint-seiya-soul-of-gold")
		require.NoError(t, err)
		require.NotNil(t, result)
		assert.Equal(t, int64(292587), result.TVDBID)
		assert.Equal(t, int64(62267), result.TMDBID)
		assert.Equal(t, model.TitleTypeSeries, result.TitleType)
		assert.NotEmpty(t, result.Names)
	})
}
