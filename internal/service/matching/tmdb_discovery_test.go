package matching

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Soviann/trackarr/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordingLimiter struct {
	mu    sync.Mutex
	calls int
	err   error
	failN int // if > 0, return err on the failN-th call (1-indexed)
}

func (l *recordingLimiter) Wait(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls++
	if err := ctx.Err(); err != nil {
		return err
	}
	if l.failN > 0 && l.calls == l.failN {
		return l.err
	}
	if l.failN == 0 && l.err != nil {
		return l.err
	}
	return nil
}

func (l *recordingLimiter) Calls() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.calls
}

func TestTMDBGetRecommendations(t *testing.T) {
	t.Run("nominal movie recommendations maps fields, cover_url, language, and skips /similar", func(t *testing.T) {
		var paths []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			paths = append(paths, r.URL.Path)
			assert.Equal(t, "test-key", r.URL.Query().Get("api_key"))
			assert.Equal(t, "fr-FR", r.URL.Query().Get("language"))

			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"results": [
					{
						"id": 680,
						"media_type": "movie",
						"title": "Pulp Fiction",
						"original_title": "Pulp Fiction Original",
						"release_date": "1994-10-14",
						"poster_path": "/pulp.jpg",
						"overview": "  Crime anthology.  ",
						"vote_average": 8.5,
						"popularity": 95.2,
						"genre_ids": [80, 53]
					},
					{
						"id": 155,
						"title": "The Dark Knight",
						"release_date": "2008-07-18",
						"poster_path": "",
						"vote_average": 8.5,
						"popularity": 88.1,
						"genre_ids": [16],
						"origin_country": ["JP"]
					}
				]
			}`))
		}))
		defer server.Close()

		lim := &recordingLimiter{}
		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)
		client.SetRateLimiter(lim)

		items, err := client.GetRecommendations(context.Background(), "movie", 550, "fr")
		require.NoError(t, err)
		require.Len(t, items, 2)
		assert.Equal(t, []string{"/movie/550/recommendations"}, paths)
		assert.Equal(t, 1, lim.Calls())

		assert.Equal(t, int64(680), items[0].TMDBID)
		assert.Equal(t, "movie", items[0].MediaType)
		assert.Equal(t, model.TitleTypeMovie, items[0].Type)
		assert.Equal(t, "Pulp Fiction", items[0].Title)
		assert.Equal(t, "Pulp Fiction Original", items[0].OriginalTitle)
		assert.Equal(t, "1994-10-14", items[0].ReleaseDate)
		assert.Equal(t, 1994, items[0].Year)
		require.NotNil(t, items[0].CoverURL)
		assert.Equal(t, "https://image.tmdb.org/t/p/w500/pulp.jpg", *items[0].CoverURL)
		assert.Equal(t, "Crime anthology.", items[0].Overview)
		assert.Equal(t, 8.5, items[0].VoteAverage)
		assert.Equal(t, 95.2, items[0].Popularity)
		assert.Equal(t, []int{80, 53}, items[0].GenreIDs)
		assert.False(t, items[0].IsAnime)

		assert.Equal(t, int64(155), items[1].TMDBID)
		assert.Equal(t, "movie", items[1].MediaType)
		assert.Equal(t, model.TitleTypeMovie, items[1].Type)
		assert.Nil(t, items[1].CoverURL)
		assert.False(t, items[1].IsAnime)
	})

	t.Run("nominal tv and series normalization maps TV fields and anime detection", func(t *testing.T) {
		for _, rawType := range []string{"tv", "series", " Series "} {
			var requestedPath string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requestedPath = r.URL.Path
				assert.Equal(t, "en-US", r.URL.Query().Get("language"))

				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{
					"results": [
						{
							"id": 37854,
							"name": "One Piece",
							"original_name": "ONE PIECE",
							"first_air_date": "1999-10-20",
							"poster_path": "onepiece.jpg",
							"vote_average": 8.7,
							"popularity": 120.4,
							"genre_ids": [16, 10759],
							"origin_country": ["jp"]
						},
						{
							"id": 1396,
							"name": "Breaking Bad",
							"first_air_date": "2008-01-20",
							"genre_ids": [18],
							"origin_country": ["US"]
						}
					]
				}`))
			}))

			client := NewTMDBClient("test-key")
			client.SetBaseURL(server.URL)

			items, err := client.GetRecommendations(context.Background(), rawType, 1429, "en")
			server.Close()
			require.NoError(t, err, "mediaType=%q", rawType)
			assert.Equal(t, "/tv/1429/recommendations", requestedPath)
			require.Len(t, items, 2)

			assert.Equal(t, "tv", items[0].MediaType)
			assert.Equal(t, model.TitleTypeSeries, items[0].Type)
			assert.Equal(t, "One Piece", items[0].Title)
			assert.Equal(t, "ONE PIECE", items[0].OriginalTitle)
			assert.Equal(t, 1999, items[0].Year)
			require.NotNil(t, items[0].CoverURL)
			assert.Equal(t, "https://image.tmdb.org/t/p/w500/onepiece.jpg", *items[0].CoverURL)
			assert.True(t, items[0].IsAnime)

			assert.False(t, items[1].IsAnime)
			assert.Nil(t, items[1].CoverURL)
		}
	})

	t.Run("boundary empty /recommendations falls back to /similar and acquires 2 limiter tokens", func(t *testing.T) {
		var paths []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			paths = append(paths, r.URL.Path)
			assert.Equal(t, "ja-JP", r.URL.Query().Get("language"))
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/tv/99/recommendations":
				_, _ = w.Write([]byte(`{"results":[]}`))
			case "/tv/99/similar":
				_, _ = w.Write([]byte(`{"results":[{"id":101,"name":"Similar Show","first_air_date":"2023-01-01","poster_path":"/sim.jpg"}]}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer server.Close()

		lim := &recordingLimiter{}
		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)
		client.SetRateLimiter(lim)

		items, err := client.GetRecommendations(context.Background(), "series", 99, "ja")
		require.NoError(t, err)
		assert.Equal(t, []string{"/tv/99/recommendations", "/tv/99/similar"}, paths)
		assert.Equal(t, 2, lim.Calls())
		require.Len(t, items, 1)
		assert.Equal(t, int64(101), items[0].TMDBID)
		assert.Equal(t, "tv", items[0].MediaType)
		assert.Equal(t, model.TitleTypeSeries, items[0].Type)
	})

	t.Run("boundary /recommendations with only invalid items triggers /similar fallback", func(t *testing.T) {
		var paths []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			paths = append(paths, r.URL.Path)
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/movie/12/recommendations":
				_, _ = w.Write([]byte(`{"results":[{"id":0,"title":"Zero ID"},{"id":20,"title":"   "}]}`))
			case "/movie/12/similar":
				_, _ = w.Write([]byte(`{"results":[{"id":25,"title":"Valid Fallback","release_date":"2020-05-01"}]}`))
			}
		}))
		defer server.Close()

		lim := &recordingLimiter{}
		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)
		client.SetRateLimiter(lim)

		items, err := client.GetRecommendations(context.Background(), "movie", 12, "fr")
		require.NoError(t, err)
		assert.Equal(t, []string{"/movie/12/recommendations", "/movie/12/similar"}, paths)
		assert.Equal(t, 2, lim.Calls())
		require.Len(t, items, 1)
		assert.Equal(t, int64(25), items[0].TMDBID)
	})

	t.Run("boundary both /recommendations and /similar empty returns non-nil slice", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[]}`))
		}))
		defer server.Close()

		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)

		items, err := client.GetRecommendations(context.Background(), "movie", 50, "fr")
		require.NoError(t, err)
		assert.NotNil(t, items)
		assert.Empty(t, items)
	})

	t.Run("boundary deduplicates by (media_type, tmdb_id) and skips invalid entries", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"results": [
					{"id": -1, "title": "Negative ID"},
					{"id": 0, "title": "Zero ID"},
					{"id": 500, "title": "   "},
					{"id": 501, "media_type": "person", "name": "Person Entry"},
					{"id": 100, "media_type": "movie", "title": "First Copy", "release_date": "2020-01-01"},
					{"id": 100, "media_type": "movie", "title": "Duplicate Copy", "release_date": "2021-01-01"},
					{"id": 100, "media_type": "tv", "name": "Same ID Different Type", "first_air_date": "2022-01-01"}
				]
			}`))
		}))
		defer server.Close()

		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)

		items, err := client.GetRecommendations(context.Background(), "movie", 10, "en")
		require.NoError(t, err)
		require.Len(t, items, 2)
		assert.Equal(t, "First Copy", items[0].Title)
		assert.Equal(t, "movie", items[0].MediaType)
		assert.Equal(t, "Same ID Different Type", items[1].Title)
		assert.Equal(t, "tv", items[1].MediaType)
	})

	t.Run("error invalid inputs reject without limiter or HTTP call", func(t *testing.T) {
		called := false
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer server.Close()

		lim := &recordingLimiter{}
		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)
		client.SetRateLimiter(lim)

		_, err := client.GetRecommendations(context.Background(), "movie", 0, "fr")
		require.Error(t, err)
		_, err = client.GetRecommendations(context.Background(), "movie", -5, "fr")
		require.Error(t, err)
		_, err = client.GetRecommendations(context.Background(), "anime", 550, "fr")
		require.Error(t, err)
		_, err = client.GetRecommendations(context.Background(), "", 550, "fr")
		require.Error(t, err)

		var nilClient *TMDBClient
		_, err = nilClient.GetRecommendations(context.Background(), "movie", 550, "fr")
		require.Error(t, err)

		assert.False(t, called)
		assert.Equal(t, 0, lim.Calls())
	})

	t.Run("error primary /recommendations 500 does not call /similar", func(t *testing.T) {
		var paths []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			paths = append(paths, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"status_message":"boom"}`))
		}))
		defer server.Close()

		lim := &recordingLimiter{}
		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)
		client.SetRateLimiter(lim)

		_, err := client.GetRecommendations(context.Background(), "movie", 550, "fr")
		require.Error(t, err)
		var apiErr *APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusInternalServerError, apiErr.StatusCode)
		assert.Equal(t, []string{"/movie/550/recommendations"}, paths)
		assert.Equal(t, 1, lim.Calls())
	})

	t.Run("error fallback /similar failure propagates APIError", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/movie/550/recommendations" {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"results":[]}`))
				return
			}
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer server.Close()

		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)

		_, err := client.GetRecommendations(context.Background(), "movie", 550, "fr")
		require.Error(t, err)
		assert.True(t, IsRateLimitError(err))
	})

	t.Run("error limiter failure aborts before HTTP call", func(t *testing.T) {
		httpCalls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			httpCalls++
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[]}`))
		}))
		defer server.Close()

		limErr := errors.New("rate limit aborted")
		lim := &recordingLimiter{err: limErr, failN: 2}
		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)
		client.SetRateLimiter(lim)

		_, err := client.GetRecommendations(context.Background(), "movie", 550, "fr")
		require.Error(t, err)
		assert.ErrorIs(t, err, limErr)
		assert.Equal(t, 2, lim.Calls())
		assert.Equal(t, 1, httpCalls) // aborted before 2nd HTTP call (/similar)
	})
}

func TestTMDBGetRecommendationsWithLimiter(t *testing.T) {
	t.Run("uses override limiter without mutating client limiter and handles typed-nil safely", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[{"id":1,"title":"One","release_date":"2024-01-01"}]}`))
		}))
		defer server.Close()

		clientLim := &recordingLimiter{}
		overrideLim := &recordingLimiter{}

		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)
		client.SetRateLimiter(clientLim)

		items, err := client.GetRecommendationsWithLimiter(context.Background(), "movie", 550, "fr", overrideLim)
		require.NoError(t, err)
		require.Len(t, items, 1)
		assert.Equal(t, 1, overrideLim.Calls())
		assert.Equal(t, 0, clientLim.Calls())

		// Typed-nil pointer implementing RateLimiter must fall back to clientLim without panicking.
		var typedNil *recordingLimiter
		items, err = client.GetRecommendationsWithLimiter(context.Background(), "movie", 550, "fr", typedNil)
		require.NoError(t, err)
		require.Len(t, items, 1)
		assert.Equal(t, 1, clientLim.Calls())
	})

	t.Run("concurrent calls with override limiters are race-free", func(t *testing.T) {
		var requestCount atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requestCount.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[{"id":1,"title":"Movie","release_date":"2024-01-01"}]}`))
		}))
		defer server.Close()

		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)

		var wg sync.WaitGroup
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				lim := &recordingLimiter{}
				items, err := client.GetRecommendationsWithLimiter(context.Background(), "movie", 550, "fr", lim)
				assert.NoError(t, err)
				assert.Len(t, items, 1)
				assert.Equal(t, 1, lim.Calls())
			}()
		}
		wg.Wait()
		assert.Equal(t, int32(8), requestCount.Load())
	})
}

func TestTMDBGetTrending(t *testing.T) {
	t.Run("nominal movie fetches /trending/movie/week", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "/trending/movie/week", r.URL.Path)
			assert.Equal(t, "fr-FR", r.URL.Query().Get("language"))
			assert.Equal(t, "test-key", r.URL.Query().Get("api_key"))

			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"results": [
					{
						"id": 693134,
						"title": "Dune : Deuxième Partie",
						"original_title": "Dune: Part Two",
						"release_date": "2024-02-27",
						"poster_path": "/dune2.jpg",
						"vote_average": 8.2,
						"popularity": 450.5,
						"genre_ids": [878, 12]
					}
				]
			}`))
		}))
		defer server.Close()

		lim := &recordingLimiter{}
		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)
		client.SetRateLimiter(lim)

		items, err := client.GetTrending(context.Background(), "movie", "fr")
		require.NoError(t, err)
		assert.Equal(t, 1, lim.Calls())
		require.Len(t, items, 1)
		assert.Equal(t, int64(693134), items[0].TMDBID)
		assert.Equal(t, "movie", items[0].MediaType)
		assert.Equal(t, model.TitleTypeMovie, items[0].Type)
		assert.Equal(t, 2024, items[0].Year)
		require.NotNil(t, items[0].CoverURL)
		assert.Equal(t, "https://image.tmdb.org/t/p/w500/dune2.jpg", *items[0].CoverURL)
	})

	t.Run("nominal tv and series normalize to /trending/tv/week", func(t *testing.T) {
		for _, mediaType := range []string{"tv", "series"} {
			var path string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path = r.URL.Path
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"results":[{"id":94997,"name":"House of the Dragon","first_air_date":"2022-08-21"}]}`))
			}))

			client := NewTMDBClient("test-key")
			client.SetBaseURL(server.URL)

			items, err := client.GetTrending(context.Background(), mediaType, "en")
			server.Close()
			require.NoError(t, err)
			assert.Equal(t, "/trending/tv/week", path)
			require.Len(t, items, 1)
			assert.Equal(t, "tv", items[0].MediaType)
			assert.Equal(t, model.TitleTypeSeries, items[0].Type)
		}
	})

	t.Run("nominal anime fetches /trending/tv/week only and filters to JP + genre 16", func(t *testing.T) {
		var paths []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			paths = append(paths, r.URL.Path)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"results": [
					{
						"id": 10,
						"name": "Solo Leveling",
						"first_air_date": "2024-01-07",
						"genre_ids": [16, 10759],
						"origin_country": ["JP"]
					},
					{
						"id": 11,
						"name": "Arcane",
						"first_air_date": "2021-11-06",
						"genre_ids": [16, 10765],
						"origin_country": ["US"]
					},
					{
						"id": 12,
						"name": "Alice in Borderland",
						"first_air_date": "2020-12-10",
						"genre_ids": [18, 9648],
						"origin_country": ["JP"]
					},
					{
						"id": 13,
						"name": "Frieren",
						"first_air_date": "2023-09-29",
						"genre_ids": [16, 18],
						"origin_country": ["jp"]
					}
				]
			}`))
		}))
		defer server.Close()

		lim := &recordingLimiter{}
		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)
		client.SetRateLimiter(lim)

		items, err := client.GetTrending(context.Background(), "anime", "fr")
		require.NoError(t, err)
		assert.Equal(t, []string{"/trending/tv/week"}, paths)
		assert.Equal(t, 1, lim.Calls())
		require.Len(t, items, 2)
		assert.Equal(t, int64(10), items[0].TMDBID)
		assert.True(t, items[0].IsAnime)
		assert.Equal(t, int64(13), items[1].TMDBID)
		assert.True(t, items[1].IsAnime)
	})

	t.Run("nominal all interleaves movie and tv weekly trending 1:1 preserving rank order", func(t *testing.T) {
		var paths []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			paths = append(paths, r.URL.Path)
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/trending/movie/week":
				_, _ = w.Write([]byte(`{"results":[{"id":1,"title":"Movie 1"},{"id":2,"title":"Movie 2"},{"id":3,"title":"Movie 3"}]}`))
			case "/trending/tv/week":
				_, _ = w.Write([]byte(`{"results":[{"id":1,"name":"Series 1"}]}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer server.Close()

		lim := &recordingLimiter{}
		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)
		client.SetRateLimiter(lim)

		items, err := client.GetTrending(context.Background(), "all", "fr")
		require.NoError(t, err)
		assert.Equal(t, []string{"/trending/movie/week", "/trending/tv/week"}, paths)
		assert.Equal(t, 2, lim.Calls())
		require.Len(t, items, 4)

		assert.Equal(t, "Movie 1", items[0].Title)
		assert.Equal(t, "movie", items[0].MediaType)
		assert.Equal(t, "Series 1", items[1].Title)
		assert.Equal(t, "tv", items[1].MediaType)
		assert.Equal(t, "Movie 2", items[2].Title)
		assert.Equal(t, "Movie 3", items[3].Title)
	})

	t.Run("boundary empty results returns non-nil empty slice", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[]}`))
		}))
		defer server.Close()

		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)

		items, err := client.GetTrending(context.Background(), "all", "fr")
		require.NoError(t, err)
		assert.NotNil(t, items)
		assert.Empty(t, items)
	})

	t.Run("error unsupported media type rejects without limiter or HTTP call", func(t *testing.T) {
		called := false
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer server.Close()

		lim := &recordingLimiter{}
		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)
		client.SetRateLimiter(lim)

		for _, bad := range []string{"", "person", "episode", "invalid"} {
			_, err := client.GetTrending(context.Background(), bad, "fr")
			require.Error(t, err, "mediaType=%q", bad)
		}

		var nilClient *TMDBClient
		_, err := nilClient.GetTrending(context.Background(), "all", "fr")
		require.Error(t, err)

		assert.False(t, called)
		assert.Equal(t, 0, lim.Calls())
	})

	t.Run("error partial failure in all returns error without partial results", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/trending/movie/week" {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"results":[{"id":1,"title":"Movie 1"}]}`))
				return
			}
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`bad gateway`))
		}))
		defer server.Close()

		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)

		items, err := client.GetTrending(context.Background(), "all", "fr")
		require.Error(t, err)
		assert.Nil(t, items)
		var apiErr *APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusBadGateway, apiErr.StatusCode)
	})

	t.Run("error movie failure in all aborts before fetching tv", func(t *testing.T) {
		var paths []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			paths = append(paths, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer server.Close()

		lim := &recordingLimiter{}
		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)
		client.SetRateLimiter(lim)

		_, err := client.GetTrending(context.Background(), "all", "fr")
		require.Error(t, err)
		assert.Equal(t, []string{"/trending/movie/week"}, paths)
		assert.Equal(t, 1, lim.Calls())
	})

	t.Run("error limiter failure on second request in all aborts before second HTTP call", func(t *testing.T) {
		var paths []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			paths = append(paths, r.URL.Path)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[{"id":1,"title":"Movie 1"}]}`))
		}))
		defer server.Close()

		limErr := errors.New("canceled on second call")
		lim := &recordingLimiter{err: limErr, failN: 2}
		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)
		client.SetRateLimiter(lim)

		_, err := client.GetTrending(context.Background(), "all", "fr")
		require.Error(t, err)
		assert.ErrorIs(t, err, limErr)
		assert.Equal(t, []string{"/trending/movie/week"}, paths)
		assert.Equal(t, 2, lim.Calls())
	})

	t.Run("GetTrendingWithLimiter uses override limiter without mutating client limiter", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[{"id":1,"title":"Movie 1"}]}`))
		}))
		defer server.Close()

		clientLim := &recordingLimiter{}
		overrideLim := &recordingLimiter{}

		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)
		client.SetRateLimiter(clientLim)

		items, err := client.GetTrendingWithLimiter(context.Background(), "movie", "fr", overrideLim)
		require.NoError(t, err)
		require.Len(t, items, 1)
		assert.Equal(t, 1, overrideLim.Calls())
		assert.Equal(t, 0, clientLim.Calls())
	})
}

func TestPipelineSetRateLimiterPreservedAcrossSetTMDB(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"id":42,"title":"Trending Hit","release_date":"2025-01-01"}]}`))
	}))
	defer server.Close()

	t.Run("attaches to existing client and survives SetTMDB hot-reload", func(t *testing.T) {
		lim := &recordingLimiter{}
		firstClient := NewTMDBClient("old-key")
		firstClient.SetBaseURL(server.URL)

		p := NewPipeline(firstClient, nil, nil, nil, t.TempDir())
		p.SetRateLimiter(lim)
		assert.Equal(t, lim, p.RateLimiter())

		_, err := p.TMDB().GetTrending(context.Background(), "movie", "fr")
		require.NoError(t, err)
		assert.Equal(t, 1, lim.Calls())

		// Simulate DynamicConfigReloader swapping TMDBClient (with nil then fresh instance).
		p.SetTMDB(nil)
		assert.Nil(t, p.TMDB())

		reloadedClient := NewTMDBClient("new-key")
		reloadedClient.SetBaseURL(server.URL)
		p.SetTMDB(reloadedClient)

		_, err = p.TMDB().GetTrending(context.Background(), "movie", "fr")
		require.NoError(t, err)
		assert.Equal(t, 2, lim.Calls())
	})

	t.Run("SetRateLimiter before SetTMDB attaches on subsequent SetTMDB", func(t *testing.T) {
		lim := &recordingLimiter{}
		p := NewPipeline(nil, nil, nil, nil, t.TempDir())
		p.SetRateLimiter(lim)

		client := NewTMDBClient("fresh-key")
		client.SetBaseURL(server.URL)
		p.SetTMDB(client)

		_, err := p.TMDB().GetRecommendations(context.Background(), "movie", 10, "fr")
		require.NoError(t, err)
		assert.Equal(t, 1, lim.Calls())
	})

	t.Run("nil pipeline and typed-nil limiter do not panic", func(t *testing.T) {
		var nilPipeline *Pipeline
		var typedNil *recordingLimiter
		nilPipeline.SetRateLimiter(typedNil)
		nilPipeline.SetTMDB(NewTMDBClient("k"))
		assert.Nil(t, nilPipeline.RateLimiter())
		assert.Nil(t, nilPipeline.TMDB())

		var nilClient *TMDBClient
		nilClient.SetRateLimiter(typedNil)
	})
}
