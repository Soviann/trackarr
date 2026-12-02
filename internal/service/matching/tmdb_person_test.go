package matching

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Soviann/trackarr/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMapTMDBLanguage(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{input: "fr", want: "fr-FR"},
		{input: "en", want: "en-US"},
		{input: "de", want: "de-DE"},
		{input: "es", want: "es-ES"},
		{input: "it", want: "it-IT"},
		{input: "pt", want: "pt-PT"},
		{input: "ja", want: "ja-JP"},
		{input: " FR ", want: "fr-FR"},
		{input: "fr-FR", want: "fr-FR"},
		{input: "en-GB", want: "en-GB"},
		{input: "", want: "fr-FR"},
		{input: "   ", want: "fr-FR"},
		{input: "ko", want: "ko"},
	}

	for _, tt := range tests {
		assert.Equal(t, tt.want, MapTMDBLanguage(tt.input), "input=%q", tt.input)
	}
}

func TestNormalizePersonName(t *testing.T) {
	assert.Equal(t, "celine sciamma", NormalizePersonName("Céline Sciamma"))
	assert.Equal(t, "timothee chalamet", NormalizePersonName("  Timothée   CHALAMET "))
	assert.Equal(t, "denis villeneuve", NormalizePersonName("Denis Villeneuve"))
	assert.Equal(t, "", NormalizePersonName("   "))
}

func TestTMDBSearchPerson(t *testing.T) {
	t.Run("nominal searches person with mapped language and formats profile_url", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "/search/person", r.URL.Path)
			assert.Equal(t, "test-key", r.URL.Query().Get("api_key"))
			assert.Equal(t, "Denis Villeneuve", r.URL.Query().Get("query"))
			assert.Equal(t, "fr-FR", r.URL.Query().Get("language"))

			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"results": [
					{
						"id": 137427,
						"name": "Denis Villeneuve",
						"known_for_department": "Directing",
						"popularity": 24.5,
						"profile_path": "/zdDx9Xs93UIrJdyZ77xY7K1fJ9E.jpg"
					},
					{
						"id": 999,
						"name": "Denis Villeneuve Jr.",
						"known_for_department": "Acting",
						"popularity": 1.2,
						"profile_path": null
					},
					{
						"id": 1000,
						"name": "Empty Profile",
						"profile_path": ""
					}
				]
			}`))
		}))
		defer server.Close()

		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)

		results, err := client.SearchPerson(context.Background(), "  Denis Villeneuve ", "fr")
		require.NoError(t, err)
		require.Len(t, results, 3)

		assert.Equal(t, int64(137427), results[0].ID)
		assert.Equal(t, "Denis Villeneuve", results[0].Name)
		assert.Equal(t, "Directing", results[0].KnownForDepartment)
		require.NotNil(t, results[0].ProfileURL)
		assert.Equal(t, "https://image.tmdb.org/t/p/w500/zdDx9Xs93UIrJdyZ77xY7K1fJ9E.jpg", *results[0].ProfileURL)

		assert.Nil(t, results[1].ProfileURL)
		assert.Nil(t, results[2].ProfileURL)
	})

	t.Run("boundary blank query short-circuits cleanly", func(t *testing.T) {
		called := false
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer server.Close()

		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)

		results, err := client.SearchPerson(context.Background(), "   ", "en")
		require.NoError(t, err)
		assert.False(t, called)
		assert.NotNil(t, results)
		assert.Empty(t, results)
	})

	t.Run("error propagates TMDB APIError", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"status_message":"internal error"}`))
		}))
		defer server.Close()

		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)

		_, err := client.SearchPerson(context.Background(), "Nolan", "en")
		require.Error(t, err)
		var apiErr *APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusInternalServerError, apiErr.StatusCode)
	})
}

func TestSelectBestPersonMatch(t *testing.T) {
	assert.Nil(t, SelectBestPersonMatch("Anyone", nil))
	assert.Nil(t, SelectBestPersonMatch("Anyone", []TMDBPersonSearchResult{}))

	t.Run("prefers accent-tolerant case-insensitive exact match over top prefix match", func(t *testing.T) {
		results := []TMDBPersonSearchResult{
			{ID: 1, Name: "Celine Sciamma Jr", Popularity: 50},
			{ID: 2, Name: "Céline Sciamma", Popularity: 12},
		}
		best := SelectBestPersonMatch("celine sciamma", results)
		require.NotNil(t, best)
		assert.Equal(t, int64(2), best.ID)
	})

	t.Run("prefers higher popularity among identical exact matches", func(t *testing.T) {
		results := []TMDBPersonSearchResult{
			{ID: 10, Name: "John Smith", Popularity: 2.0},
			{ID: 20, Name: "John Smith", Popularity: 45.0},
		}
		best := SelectBestPersonMatch("john smith", results)
		require.NotNil(t, best)
		assert.Equal(t, int64(20), best.ID)
	})

	t.Run("falls back to original_name exact match", func(t *testing.T) {
		results := []TMDBPersonSearchResult{
			{ID: 1, Name: "Other Person", Popularity: 20},
			{ID: 2, Name: "Hayao M.", OriginalName: "Hayao Miyazaki", Popularity: 10},
		}
		best := SelectBestPersonMatch("hayao miyazaki", results)
		require.NotNil(t, best)
		assert.Equal(t, int64(2), best.ID)
	})

	t.Run("falls back to top-ranked TMDB result when no exact match exists", func(t *testing.T) {
		results := []TMDBPersonSearchResult{
			{ID: 100, Name: "Christopher Nolan CBE", Popularity: 80},
			{ID: 101, Name: "Chris Nolan", Popularity: 10},
		}
		best := SelectBestPersonMatch("Nolan", results)
		require.NotNil(t, best)
		assert.Equal(t, int64(100), best.ID)
	})
}

func TestTMDBGetPersonWithCredits(t *testing.T) {
	t.Run("nominal deduplicates multi-role credits and preserves movie vs tv IDs", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "/person/137427", r.URL.Path)
			assert.Equal(t, "test-key", r.URL.Query().Get("api_key"))
			assert.Equal(t, "combined_credits", r.URL.Query().Get("append_to_response"))
			assert.Equal(t, "en-US", r.URL.Query().Get("language"))

			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"id": 137427,
				"name": "Multi Role Artist",
				"biography": "A prolific filmmaker.",
				"birthday": "1967-10-03",
				"place_of_birth": "Canada",
				"known_for_department": "Directing",
				"imdb_id": "nm0898288",
				"popularity": 25.4,
				"profile_path": "/portrait.jpg",
				"combined_credits": {
					"cast": [
						{
							"id": 550,
							"media_type": "movie",
							"title": "Dual Role Movie",
							"original_title": "Dual Role Movie Original",
							"release_date": "2021-09-15",
							"poster_path": null,
							"vote_average": 0,
							"popularity": 10.5,
							"character": "Cameo Hero"
						},
						{
							"id": 550,
							"media_type": "tv",
							"name": "Same ID Anime Series",
							"original_name": "Anime Original",
							"first_air_date": "2022-04-01",
							"poster_path": "/anime.jpg",
							"vote_average": 8.6,
							"popularity": 55.2,
							"genre_ids": [16, 10759],
							"origin_country": ["JP"],
							"character": "   ",
							"episode_count": 24
						},
						{
							"id": 0,
							"media_type": "movie",
							"title": "Invalid Zero ID"
						},
						{
							"id": 777,
							"media_type": "person",
							"name": "Invalid Media Type"
						}
					],
					"crew": [
						{
							"id": 550,
							"media_type": "movie",
							"title": "Dual Role Movie",
							"release_date": "2021-09-15",
							"poster_path": "/dune.jpg",
							"vote_average": 8.1,
							"popularity": 88.4,
							"department": "Directing",
							"job": "director"
						},
						{
							"id": 550,
							"media_type": "movie",
							"title": "Dual Role Movie",
							"department": "Writing",
							"job": "Screenplay"
						},
						{
							"id": 550,
							"media_type": "movie",
							"title": "Dual Role Movie",
							"department": "Sound",
							"job": "Original Music Composer"
						},
						{
							"id": 550,
							"media_type": "movie",
							"title": "Dual Role Movie",
							"department": "Production",
							"job": "Producer"
						},
						{
							"id": 550,
							"media_type": "movie",
							"title": "Dual Role Movie",
							"department": "Production",
							"job": "producer"
						},
						{
							"id": 550,
							"media_type": "movie",
							"title": "Dual Role Movie",
							"department": "Editing",
							"job": "Editor"
						},
						{
							"id": 888,
							"media_type": "tv",
							"name": "Western Animated Show",
							"first_air_date": "2020-02-02",
							"poster_path": "",
							"genre_ids": [16],
							"origin_country": ["US"],
							"department": "Writing",
							"job": "Staff Writer"
						},
						{
							"id": 889,
							"media_type": "movie",
							"title": "Japanese Animation Movie",
							"release_date": "2016-08-26",
							"genre_ids": [16],
							"origin_country": ["JP"],
							"department": "Sound",
							"job": "Music"
						}
					]
				}
			}`))
		}))
		defer server.Close()

		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)

		details, err := client.GetPersonWithCredits(context.Background(), 137427, "en")
		require.NoError(t, err)
		require.NotNil(t, details)

		assert.Equal(t, int64(137427), details.ID)
		assert.Equal(t, "Multi Role Artist", details.Name)
		assert.Equal(t, "A prolific filmmaker.", details.Biography)
		assert.Equal(t, "1967-10-03", details.Birthday)
		assert.Equal(t, "Canada", details.PlaceOfBirth)
		assert.Equal(t, "Directing", details.KnownForDepartment)
		assert.Equal(t, "nm0898288", details.IMDBID)
		require.NotNil(t, details.ProfileURL)
		assert.Equal(t, "https://image.tmdb.org/t/p/w500/portrait.jpg", *details.ProfileURL)

		require.Len(t, details.Credits, 4)

		// 1. Movie 550 merged across cast + 6 crew entries
		movie550 := details.Credits[0]
		assert.Equal(t, int64(550), movie550.TMDBID)
		assert.Equal(t, "movie", movie550.MediaType)
		assert.Equal(t, model.TitleTypeMovie, movie550.TitleType())
		assert.Equal(t, "Dual Role Movie", movie550.Title)
		assert.Equal(t, 2021, movie550.Year)
		require.NotNil(t, movie550.CoverURL)
		assert.Equal(t, "https://image.tmdb.org/t/p/w500/dune.jpg", *movie550.CoverURL)
		assert.Equal(t, 8.1, movie550.VoteAverage)
		assert.Equal(t, 88.4, movie550.Popularity)
		assert.Equal(t, []string{"director", "writer", "composer", "actor", "crew"}, movie550.Roles)
		assert.Equal(t, []string{"Cameo Hero"}, movie550.Characters)
		assert.Equal(t, []string{"Producer", "Editor"}, movie550.Jobs)
		assert.False(t, movie550.IsAnime)

		// 2. TV 550 kept separate from Movie 550 and flagged as anime
		tv550 := details.Credits[1]
		assert.Equal(t, int64(550), tv550.TMDBID)
		assert.Equal(t, "tv", tv550.MediaType)
		assert.Equal(t, model.TitleTypeSeries, tv550.TitleType())
		assert.Equal(t, "Same ID Anime Series", tv550.Title)
		assert.Equal(t, 2022, tv550.Year)
		require.NotNil(t, tv550.CoverURL)
		assert.Equal(t, "https://image.tmdb.org/t/p/w500/anime.jpg", *tv550.CoverURL)
		assert.True(t, tv550.IsAnime)
		assert.Equal(t, []string{"actor"}, tv550.Roles)
		assert.Empty(t, tv550.Characters)
		assert.Equal(t, 24, tv550.EpisodeCount)

		// 3. Western animated TV show: IsAnime false, empty poster_path -> nil CoverURL, dept Writing -> writer
		tv888 := details.Credits[2]
		assert.Equal(t, int64(888), tv888.TMDBID)
		assert.Equal(t, "tv", tv888.MediaType)
		assert.False(t, tv888.IsAnime)
		assert.Nil(t, tv888.CoverURL)
		assert.Equal(t, []string{"writer"}, tv888.Roles)

		// 4. Japanese animated movie: IsAnime false (only TV works use IsJapaneseAnimeSeries), job Music -> composer
		movie889 := details.Credits[3]
		assert.Equal(t, int64(889), movie889.TMDBID)
		assert.Equal(t, "movie", movie889.MediaType)
		assert.False(t, movie889.IsAnime)
		assert.Equal(t, []string{"composer"}, movie889.Roles)
	})

	t.Run("boundary missing profile and nil combined_credits yields empty slice", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"id": 42,
				"name": "No Credits",
				"profile_path": null
			}`))
		}))
		defer server.Close()

		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)

		details, err := client.GetPersonWithCredits(context.Background(), 42, "")
		require.NoError(t, err)
		assert.Nil(t, details.ProfileURL)
		assert.NotNil(t, details.Credits)
		assert.Empty(t, details.Credits)
	})

	t.Run("error invalid personID rejects without HTTP request", func(t *testing.T) {
		client := NewTMDBClient("test-key")
		_, err := client.GetPersonWithCredits(context.Background(), 0, "fr")
		require.Error(t, err)
	})

	t.Run("error HTTP 404 propagates APIError", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"status_message":"not found"}`))
		}))
		defer server.Close()

		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)

		_, err := client.GetPersonWithCredits(context.Background(), 999999, "fr")
		require.Error(t, err)
		var apiErr *APIError
		require.True(t, errors.As(err, &apiErr))
		assert.Equal(t, http.StatusNotFound, apiErr.StatusCode)
	})
}

func TestTMDBResolvePersonWithCredits(t *testing.T) {
	t.Run("nominal resolves best match and fetches credits", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/search/person":
				_, _ = w.Write([]byte(`{"results":[{"id":10,"name":"Celine Lookalike","popularity":30},{"id":20,"name":"Céline Sciamma","popularity":15}]}`))
			case "/person/20":
				_, _ = w.Write([]byte(`{"id":20,"name":"Céline Sciamma","known_for_department":"Directing","combined_credits":{"crew":[{"id":531428,"media_type":"movie","title":"Portrait de la jeune fille en feu","release_date":"2019-09-18","job":"Director"}]}}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer server.Close()

		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)

		details, err := client.ResolvePersonWithCredits(context.Background(), "Celine Sciamma", "fr")
		require.NoError(t, err)
		require.NotNil(t, details)
		assert.Equal(t, int64(20), details.ID)
		require.Len(t, details.Credits, 1)
		assert.Equal(t, []string{"director"}, details.Credits[0].Roles)
	})

	t.Run("boundary returns nil, nil when search returns zero results", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "/search/person", r.URL.Path)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[]}`))
		}))
		defer server.Close()

		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)

		details, err := client.ResolvePersonWithCredits(context.Background(), "Unknown Person", "fr")
		require.NoError(t, err)
		assert.Nil(t, details)
	})

	t.Run("error propagates search failure", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer server.Close()

		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)

		_, err := client.ResolvePersonWithCredits(context.Background(), "Anyone", "fr")
		require.Error(t, err)
		assert.True(t, IsRateLimitError(err))
	})
}

func TestTMDBGetTVExternalIDs(t *testing.T) {
	t.Run("nominal returns tvdb_id and imdb_id", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "/tv/1399/external_ids", r.URL.Path)
			assert.Equal(t, "test-key", r.URL.Query().Get("api_key"))

			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":1399,"imdb_id":"tt0903747","tvdb_id":81189}`))
		}))
		defer server.Close()

		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)

		ids, err := client.GetTVExternalIDs(context.Background(), 1399)
		require.NoError(t, err)
		require.NotNil(t, ids)
		assert.Equal(t, int64(1399), ids.ID)
		assert.Equal(t, "tt0903747", ids.IMDBID)
		assert.Equal(t, int64(81189), ids.TVDBID)
	})

	t.Run("boundary null tvdb_id and imdb_id resolve to zero values", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":444,"imdb_id":null,"tvdb_id":null}`))
		}))
		defer server.Close()

		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)

		ids, err := client.GetTVExternalIDs(context.Background(), 444)
		require.NoError(t, err)
		require.NotNil(t, ids)
		assert.Equal(t, int64(444), ids.ID)
		assert.Equal(t, "", ids.IMDBID)
		assert.Equal(t, int64(0), ids.TVDBID)
	})

	t.Run("error invalid tmdbID rejects without HTTP call", func(t *testing.T) {
		client := NewTMDBClient("test-key")
		_, err := client.GetTVExternalIDs(context.Background(), 0)
		require.Error(t, err)
	})

	t.Run("error HTTP 502 propagates APIError", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`bad gateway`))
		}))
		defer server.Close()

		client := NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)

		_, err := client.GetTVExternalIDs(context.Background(), 1399)
		require.Error(t, err)
		var apiErr *APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusBadGateway, apiErr.StatusCode)
	})
}
