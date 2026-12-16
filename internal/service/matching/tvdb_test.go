package matching

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestTVDBServer(t *testing.T) (*httptest.Server, *TVDBClient) {
	t.Helper()

	mux := http.NewServeMux()

	// Login
	mux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]string{"token": "test-jwt-token"},
		})
	})

	// Series extended
	mux.HandleFunc("/series/81189/extended", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer test-jwt-token", r.Header.Get("Authorization"))
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"id":    81189,
				"name":  "Breaking Bad",
				"score": 9.5,
				// TVDB v4 returns status as an object, not a string.
				"status": map[string]any{
					"id":         2,
					"name":       "Ended",
					"recordType": "series",
				},
				"genres": []map[string]string{
					{"name": "Drama"},
					{"name": "Crime"},
				},
				"averageRuntime": 47,
				"translations": map[string]any{
					"nameTranslations": []map[string]string{
						{"language": "eng", "name": "Breaking Bad"},
						{"language": "fra", "name": "Breaking Bad"},
					},
					"overviewTranslations": []map[string]string{
						{"language": "eng", "overview": "A chemistry teacher diagnosed with cancer..."},
					},
				},
			},
		})
	})

	// Movie extended
	mux.HandleFunc("/movies/999/extended", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"id":    999,
				"name":  "Fight Club",
				"year":  "1999",
				"score": 8.8,
				"genres": []map[string]string{
					{"name": "Drama"},
					{"name": "Thriller"},
				},
				"runtime": 139,
				"remoteIds": []map[string]any{
					{"id": "tt0137523", "sourceId": 2},
				},
				"translations": map[string]any{
					"nameTranslations": []map[string]string{
						{"language": "eng", "name": "Fight Club"},
					},
					"overviewTranslations": []map[string]string{
						{"language": "eng", "overview": "An insomniac office worker..."},
					},
				},
			},
		})
	})

	// Series by slug
	mux.HandleFunc("/series/slug/breaking-bad", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"id":   81189,
				"name": "Breaking Bad",
			},
		})
	})

	// Movie by slug
	mux.HandleFunc("/movies/slug/fight-club-1999", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"id":   999,
				"name": "Fight Club",
			},
		})
	})

	// Search
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(tvdbSearchResponse{
			Data: []tvdbSearchResult{
				{TVDBID: 81189, Name: "Breaking Bad", Type: "series"},
			},
		})
	})

	// Artwork
	mux.HandleFunc("/artwork/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("fake-tvdb-image"))
	})

	// Series episodes
	mux.HandleFunc("/series/81189/episodes/official", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data": map[string]any{
				"episodes": []map[string]any{
					{"id": 101, "seriesId": 81189, "name": "Pilot", "aired": "2008-01-20", "number": 1, "seasonNumber": 1},
					{"id": 102, "seriesId": 81189, "name": "Cat's in the Bag...", "aired": "2008-01-27", "number": 2, "seasonNumber": 1},
				},
			},
			"links": map[string]any{
				"next": nil,
			},
		})
	})

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	client := NewTVDBClient("test-tvdb-key")
	client.SetBaseURL(server.URL)

	return server, client
}

func TestTVDBGetSeriesEpisodes(t *testing.T) {
	_, client := newTestTVDBServer(t)
	require.NoError(t, client.Login(context.Background()))

	episodes, err := client.GetSeriesEpisodes(context.Background(), 81189, "en")
	require.NoError(t, err)
	require.Contains(t, episodes, 1)
	assert.Len(t, episodes[1], 2)
	assert.Equal(t, "Pilot", episodes[1][0].Name)
	assert.Equal(t, 1, episodes[1][0].Number)
}

func TestTVDBGetSeriesEpisodes_LocalizationAndFallback(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/login", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data":   map[string]string{"token": "test-jwt-token"},
		})
	})

	var fraCalls, engCalls, origCalls int
	// Series 9001: ep 1 has French name, ep 2 is empty in French (falls back to eng), ep 3 is empty in both (falls back to original)
	mux.HandleFunc("/series/9001/episodes/official/fra", func(w http.ResponseWriter, _ *http.Request) {
		fraCalls++
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data": map[string]any{
				"episodes": []map[string]any{
					{"id": 1, "seriesId": 9001, "name": "Premier combat", "aired": "2023-05-04", "number": 1, "seasonNumber": 1},
					{"id": 2, "seriesId": 9001, "name": "", "aired": "2023-05-04", "number": 2, "seasonNumber": 1},
					{"id": 3, "seriesId": 9001, "name": "", "aired": "2023-05-04", "number": 3, "seasonNumber": 1},
				},
			},
			"links": map[string]any{"next": nil},
		})
	})
	mux.HandleFunc("/series/9001/episodes/official/eng", func(w http.ResponseWriter, _ *http.Request) {
		engCalls++
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data": map[string]any{
				"episodes": []map[string]any{
					{"id": 1, "seriesId": 9001, "name": "Episode 1 EN", "aired": "2023-05-04", "number": 1, "seasonNumber": 1},
					{"id": 2, "seriesId": 9001, "name": "Episode 2 EN", "aired": "2023-05-04", "number": 2, "seasonNumber": 1},
					{"id": 3, "seriesId": 9001, "name": "", "aired": "2023-05-04", "number": 3, "seasonNumber": 1},
				},
			},
			"links": map[string]any{"next": nil},
		})
	})
	mux.HandleFunc("/series/9001/episodes/official", func(w http.ResponseWriter, _ *http.Request) {
		origCalls++
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data": map[string]any{
				"episodes": []map[string]any{
					{"id": 1, "seriesId": 9001, "name": "第一話", "aired": "2023-05-04", "number": 1, "seasonNumber": 1},
					{"id": 2, "seriesId": 9001, "name": "第二話", "aired": "2023-05-04", "number": 2, "seasonNumber": 1},
					{"id": 3, "seriesId": 9001, "name": "第三話", "aired": "2023-05-04", "number": 3, "seasonNumber": 1},
				},
			},
			"links": map[string]any{"next": nil},
		})
	})

	// Series 9002: fully translated in French -> should not call eng or original
	var s9002EngCalls, s9002OrigCalls int
	mux.HandleFunc("/series/9002/episodes/official/fra", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data": map[string]any{
				"episodes": []map[string]any{
					{"id": 10, "seriesId": 9002, "name": "Pilote", "aired": "2020-01-01", "number": 1, "seasonNumber": 1},
				},
			},
			"links": map[string]any{"next": nil},
		})
	})
	mux.HandleFunc("/series/9002/episodes/official/eng", func(w http.ResponseWriter, _ *http.Request) {
		s9002EngCalls++
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("/series/9002/episodes/official", func(w http.ResponseWriter, _ *http.Request) {
		s9002OrigCalls++
		w.WriteHeader(http.StatusNotFound)
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	client := NewTVDBClient("test-tvdb-key")
	client.SetBaseURL(srv.URL)
	require.NoError(t, client.Login(context.Background()))

	eps, err := client.GetSeriesEpisodes(context.Background(), 9001, "fr")
	require.NoError(t, err)
	require.Len(t, eps[1], 3)
	assert.Equal(t, "Premier combat", eps[1][0].Name)
	assert.Equal(t, "Episode 2 EN", eps[1][1].Name)
	assert.Equal(t, "第三話", eps[1][2].Name)
	assert.Equal(t, 1, fraCalls)
	assert.Equal(t, 1, engCalls)
	assert.Equal(t, 1, origCalls)

	eps2, err := client.GetSeriesEpisodes(context.Background(), 9002, "fr")
	require.NoError(t, err)
	require.Len(t, eps2[1], 1)
	assert.Equal(t, "Pilote", eps2[1][0].Name)
	assert.Equal(t, 0, s9002EngCalls)
	assert.Equal(t, 0, s9002OrigCalls)
}

func TestTVDBGetSeriesEpisodes_EmptyAndErrorFallbacks(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/login", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data":   map[string]string{"token": "test-jwt-token"},
		})
	})

	// Series 9003: fra returns empty episode list, eng returns actual episodes
	mux.HandleFunc("/series/9003/episodes/official/fra", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data":   map[string]any{"episodes": []any{}},
			"links":  map[string]any{"next": nil},
		})
	})
	mux.HandleFunc("/series/9003/episodes/official/eng", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data": map[string]any{
				"episodes": []map[string]any{
					{"id": 20, "seriesId": 9003, "name": "English Fallback", "aired": "2024-01-01", "number": 1, "seasonNumber": 1},
				},
			},
			"links": map[string]any{"next": nil},
		})
	})

	// Series 9004: fra and eng 404, original returns episode
	mux.HandleFunc("/series/9004/episodes/official/fra", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("/series/9004/episodes/official/eng", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("/series/9004/episodes/official", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data": map[string]any{
				"episodes": []map[string]any{
					{"id": 30, "seriesId": 9004, "name": "Original Title", "aired": "2024-01-01", "number": 1, "seasonNumber": 1},
				},
			},
			"links": map[string]any{"next": nil},
		})
	})

	// Series 9005: all fail -> error
	mux.HandleFunc("/series/9005/episodes/official/fra", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	mux.HandleFunc("/series/9005/episodes/official/eng", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	mux.HandleFunc("/series/9005/episodes/official", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	client := NewTVDBClient("test-tvdb-key")
	client.SetBaseURL(srv.URL)
	require.NoError(t, client.Login(context.Background()))

	// Empty fra -> eng
	eps3, err := client.GetSeriesEpisodes(context.Background(), 9003, "")
	require.NoError(t, err)
	require.Len(t, eps3[1], 1)
	assert.Equal(t, "English Fallback", eps3[1][0].Name)

	// 404 fra & eng -> original
	eps4, err := client.GetSeriesEpisodes(context.Background(), 9004, "fr-FR")
	require.NoError(t, err)
	require.Len(t, eps4[1], 1)
	assert.Equal(t, "Original Title", eps4[1][0].Name)

	// Unsupported language -> eng -> original
	eps4Unsupported, err := client.GetSeriesEpisodes(context.Background(), 9004, "ko")
	require.NoError(t, err)
	require.Len(t, eps4Unsupported[1], 1)
	assert.Equal(t, "Original Title", eps4Unsupported[1][0].Name)

	// All fail -> error
	_, err = client.GetSeriesEpisodes(context.Background(), 9005, "fr")
	assert.Error(t, err)
}

func TestTVDBLogin(t *testing.T) {
	_, client := newTestTVDBServer(t)
	err := client.Login(context.Background())
	require.NoError(t, err)

	client.mu.Lock()
	token := client.token
	client.mu.Unlock()
	assert.Equal(t, "test-jwt-token", token)
}

func TestTVDBGetSeriesDetails(t *testing.T) {
	_, client := newTestTVDBServer(t)
	require.NoError(t, client.Login(context.Background()))

	details, err := client.GetSeriesDetails(context.Background(), 81189)
	require.NoError(t, err)
	assert.Equal(t, int64(81189), details.ID)
	assert.Equal(t, "Breaking Bad", details.Name)
	assert.InDelta(t, 9.5, details.Score, 0.01)
	assert.Equal(t, "Ended", details.Status.Name)
	assert.Len(t, details.Genres, 2)

	genres := extractSeriesGenres(details)
	assert.Contains(t, genres, "Drama")
	assert.Contains(t, genres, "Crime")

	names := extractSeriesNames(details)
	assert.Equal(t, "Breaking Bad", names["en"])
	assert.Equal(t, "Breaking Bad", names["fr"])

	overview := extractSeriesOverview(details)
	assert.Equal(t, "A chemistry teacher diagnosed with cancer...", overview)
}

func TestTVDBGetMovieDetails(t *testing.T) {
	_, client := newTestTVDBServer(t)
	require.NoError(t, client.Login(context.Background()))

	details, err := client.GetMovieDetails(context.Background(), 999)
	require.NoError(t, err)
	assert.Equal(t, int64(999), details.ID)
	assert.Equal(t, "Fight Club", details.Name)

	imdb := extractMovieIMDB(details)
	assert.Equal(t, "tt0137523", imdb)

	genres := extractMovieGenres(details)
	assert.Contains(t, genres, "Drama")

	overview := extractMovieOverview(details)
	assert.Equal(t, "An insomniac office worker...", overview)
}

func TestTVDBGetSeriesBySlug(t *testing.T) {
	_, client := newTestTVDBServer(t)
	require.NoError(t, client.Login(context.Background()))

	details, err := client.GetSeriesBySlug(context.Background(), "breaking-bad")
	require.NoError(t, err)
	assert.Equal(t, int64(81189), details.ID)
}

func TestTVDBGetMovieBySlug(t *testing.T) {
	_, client := newTestTVDBServer(t)
	require.NoError(t, client.Login(context.Background()))

	details, err := client.GetMovieBySlug(context.Background(), "fight-club-1999")
	require.NoError(t, err)
	assert.Equal(t, int64(999), details.ID)
}

func TestTVDBSearch(t *testing.T) {
	_, client := newTestTVDBServer(t)
	require.NoError(t, client.Login(context.Background()))

	results, err := client.SearchSeries(context.Background(), "Breaking Bad", 2008)
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, int64(81189), results[0].TVDBID)
}

func TestTVDBDownloadCover(t *testing.T) {
	_, client := newTestTVDBServer(t)
	require.NoError(t, client.Login(context.Background()))

	destDir := t.TempDir()
	// Use a URL that will be rewritten to the mock server
	imageURL := tvdbArtworkBaseURL + "/banners/poster.jpg"
	filename, err := client.DownloadCover(context.Background(), imageURL, 81189, destDir)
	require.NoError(t, err)
	assert.Equal(t, "tvdb_81189.jpg", filename)

	data, err := os.ReadFile(filepath.Join(destDir, filename))
	require.NoError(t, err)
	assert.Equal(t, "fake-tvdb-image", string(data))
}

func TestTVDBDownloadCoverEmpty(t *testing.T) {
	_, client := newTestTVDBServer(t)
	_, err := client.DownloadCover(context.Background(), "", 1, t.TempDir())
	assert.Error(t, err)
}
