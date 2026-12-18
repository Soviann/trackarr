package handler_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Soviann/trackarr/internal/cache"
	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/handler"
	"github.com/Soviann/trackarr/internal/handler/httputil"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/service/matching"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type spyRateLimiter struct {
	calls atomic.Int32
}

func (s *spyRateLimiter) Wait(ctx context.Context) error {
	s.calls.Add(1)
	return ctx.Err()
}

func setupDiscoverHandler(
	t *testing.T,
	pipeline *matching.Pipeline,
	limiter matching.RateLimiter,
	defaultLang string,
) (*handler.DiscoverHandler, *sql.DB, *chi.Mux) {
	t.Helper()
	db := testutil.NewTestDB(t)
	titleRepo := repository.NewTitleRepository(db)
	settingRepo := repository.NewSettingRepository(db)
	h := handler.NewDiscoverHandler(titleRepo, settingRepo, pipeline, limiter, defaultLang)

	r := chi.NewRouter()
	r.Get("/api/titles/{id}/recommendations", httputil.WrapHandler(h.GetRecommendations))
	r.Get("/api/discover/trending", httputil.WrapHandler(h.GetTrending))
	return h, db, r
}

func TestDiscoverHandler_GetRecommendations(t *testing.T) {
	t.Run("nominal reconciliation with composite key, self-exclusion, similar fallback, language, and limiter", func(t *testing.T) {
		var tmdbCalls atomic.Int32
		tmdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tmdbCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/movie/550/recommendations":
				assert.Equal(t, "fr-FR", r.URL.Query().Get("language"))
				_, _ = w.Write([]byte(`{
					"results": [
						{
							"id": 550,
							"media_type": "movie",
							"title": "Fight Club",
							"release_date": "1999-10-15",
							"poster_path": "/self.jpg",
							"vote_average": 8.4,
							"popularity": 75.0
						},
						{
							"id": 550,
							"media_type": "tv",
							"name": "Same ID Series",
							"first_air_date": "2022-01-01",
							"poster_path": "/tv550.jpg",
							"vote_average": 7.1,
							"popularity": 20.0
						},
						{
							"id": 680,
							"media_type": "movie",
							"title": "Pulp Fiction",
							"original_title": "Pulp Fiction",
							"release_date": "1994-10-14",
							"poster_path": "/pulp.jpg",
							"overview": "Hitmen in LA.",
							"vote_average": 8.5,
							"popularity": 80.2
						},
						{
							"id": 1396,
							"media_type": "tv",
							"name": "Breaking Bad",
							"first_air_date": "2008-01-20",
							"poster_path": "/bb.jpg",
							"vote_average": 8.9,
							"popularity": 120.5
						},
						{
							"id": 999,
							"media_type": "tv",
							"name": "Unowned TV With Movie ID Collision",
							"first_air_date": "2021-05-01",
							"poster_path": "/tv999.jpg",
							"vote_average": 7.3,
							"popularity": 15.4
						}
					]
				}`))
			case "/tv/444/recommendations":
				assert.Equal(t, "fr-FR", r.URL.Query().Get("language"))
				_, _ = w.Write([]byte(`{"results":[]}`))
			case "/tv/444/similar":
				assert.Equal(t, "fr-FR", r.URL.Query().Get("language"))
				_, _ = w.Write([]byte(`{
					"results": [
						{
							"id": 1429,
							"name": "Attack on Titan",
							"original_name": "進撃の巨人",
							"first_air_date": "2013-04-07",
							"poster_path": "/aot.jpg",
							"vote_average": 8.7,
							"popularity": 150.0,
							"genre_ids": [16, 10759],
							"origin_country": ["JP"]
						}
					]
				}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer tmdbSrv.Close()

		tmdbClient := matching.NewTMDBClient("test-key")
		tmdbClient.SetBaseURL(tmdbSrv.URL)
		pipeline := matching.NewPipeline(tmdbClient, nil, nil, nil, "")
		limiter := &spyRateLimiter{}
		_, db, r := setupDiscoverHandler(t, pipeline, limiter, "fr")

		// Source movie (tmdb_id=550) -> self must be excluded from recommendations
		tmdb550 := int64(550)
		sourceMovieID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        1999,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &tmdb550,
		}, []model.TitleName{{Name: "Fight Club", Language: "en", IsPrimary: true}})

		// Owned movie (tmdb_id=680) with rating, imdb_id, radarr_id
		tmdb680 := int64(680)
		rating9 := 9
		imdb680 := "tt0110912"
		radarr680 := int64(77)
		pulpID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        1994,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &tmdb680,
			MyRating:    &rating9,
			IMDBID:      &imdb680,
			RadarrID:    &radarr680,
		}, []model.TitleName{{Name: "Pulp Fiction", Language: "en", IsPrimary: true}})

		// Owned series (tmdb_id=1396) with sonarr_id and imdb_id
		tmdb1396 := int64(1396)
		imdb1396 := "tt0903747"
		sonarr1396 := int64(88)
		bbID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2008,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &tmdb1396,
			IMDBID:      &imdb1396,
			SonarrID:    &sonarr1396,
		}, []model.TitleName{{Name: "Breaking Bad", Language: "en", IsPrimary: true}})

		// Owned movie with tmdb_id=999 must NOT match TV series tmdb_id=999
		tmdb999 := int64(999)
		testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2020,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &tmdb999,
		}, []model.TitleName{{Name: "Movie 999", Language: "en", IsPrimary: true}})

		// Series source title for /similar fallback check (tmdb_id=444)
		tmdb444 := int64(444)
		seriesSourceID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2020,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &tmdb444,
		}, []model.TitleName{{Name: "Fallback Series", Language: "en", IsPrimary: true}})

		// 1. Movie recommendations
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/titles/%d/recommendations", sourceMovieID), nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		require.Equal(t, http.StatusOK, rr.Code)

		var items []handler.DiscoveryItemDTO
		require.NoError(t, json.NewDecoder(rr.Body).Decode(&items))
		require.Len(t, items, 4, "movie self (550) excluded, tv (550) kept")

		// Item 0: TV 550 (unowned despite movie 550 existing in DB)
		assert.Equal(t, int64(550), items[0].TMDBID)
		assert.Equal(t, "tv", items[0].MediaType)
		assert.Equal(t, model.TitleTypeSeries, items[0].Type)
		assert.False(t, items[0].InLibrary)
		assert.Nil(t, items[0].LocalTitleID)
		assert.Nil(t, items[0].Status)
		assert.Nil(t, items[0].RadarrID)
		assert.Nil(t, items[0].SonarrID)

		// Item 1: Owned movie 680
		assert.Equal(t, int64(680), items[1].TMDBID)
		assert.True(t, items[1].InLibrary)
		require.NotNil(t, items[1].LocalTitleID)
		assert.Equal(t, pulpID, *items[1].LocalTitleID)
		require.NotNil(t, items[1].Status)
		assert.Equal(t, model.TitleStatusCompleted, *items[1].Status)
		require.NotNil(t, items[1].MyRating)
		assert.Equal(t, 9, *items[1].MyRating)
		require.NotNil(t, items[1].IMDBID)
		assert.Equal(t, imdb680, *items[1].IMDBID)
		require.NotNil(t, items[1].RadarrID)
		assert.Equal(t, radarr680, *items[1].RadarrID)
		assert.Nil(t, items[1].SonarrID)
		require.NotNil(t, items[1].CoverURL)
		assert.Equal(t, "https://image.tmdb.org/t/p/w500/pulp.jpg", *items[1].CoverURL)

		// Item 2: Owned series 1396
		assert.Equal(t, int64(1396), items[2].TMDBID)
		assert.True(t, items[2].InLibrary)
		require.NotNil(t, items[2].LocalTitleID)
		assert.Equal(t, bbID, *items[2].LocalTitleID)
		require.NotNil(t, items[2].SonarrID)
		assert.Equal(t, sonarr1396, *items[2].SonarrID)
		assert.Nil(t, items[2].MyRating)

		// Item 3: TV 999 must NOT collide with local movie 999
		assert.Equal(t, int64(999), items[3].TMDBID)
		assert.Equal(t, model.TitleTypeSeries, items[3].Type)
		assert.False(t, items[3].InLibrary)
		assert.Nil(t, items[3].LocalTitleID)

		// 2. Series /similar fallback with anime classification
		reqSeries := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/titles/%d/recommendations", seriesSourceID), nil)
		rrSeries := httptest.NewRecorder()
		r.ServeHTTP(rrSeries, reqSeries)
		require.Equal(t, http.StatusOK, rrSeries.Code)

		var simItems []handler.DiscoveryItemDTO
		require.NoError(t, json.NewDecoder(rrSeries.Body).Decode(&simItems))
		require.Len(t, simItems, 1)
		assert.Equal(t, int64(1429), simItems[0].TMDBID)
		assert.Equal(t, "tv", simItems[0].MediaType)
		assert.Equal(t, model.TitleTypeSeries, simItems[0].Type)
		assert.True(t, simItems[0].IsAnime)
		assert.Equal(t, 2013, simItems[0].Year)

		// 1 call for movie/550/recommendations + 2 calls for tv/444 (/recommendations + /similar)
		assert.Equal(t, int32(3), tmdbCalls.Load())
		assert.Equal(t, int32(3), limiter.calls.Load())

		// Direct call on tmdbClient must not use DiscoverHandler's limiter (TMDBClient was not mutated)
		_, err := tmdbClient.GetRecommendations(context.Background(), "movie", 550, "fr")
		require.NoError(t, err)
		assert.Equal(t, int32(4), tmdbCalls.Load())
		assert.Equal(t, int32(3), limiter.calls.Load(), "DiscoverHandler must not mutate TMDBClient limiter")

		// Verify exact snake_case JSON contract fields on owned movie 680
		reqRaw := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/titles/%d/recommendations", sourceMovieID), nil)
		rrRaw := httptest.NewRecorder()
		r.ServeHTTP(rrRaw, reqRaw)
		require.Equal(t, http.StatusOK, rrRaw.Code)
		var rawItems []map[string]any
		require.NoError(t, json.NewDecoder(rrRaw.Body).Decode(&rawItems))
		require.Len(t, rawItems, 4)
		assert.Equal(t, true, rawItems[1]["in_library"])
		assert.Equal(t, float64(pulpID), rawItems[1]["local_title_id"])
		assert.Equal(t, "completed", rawItems[1]["status"])
		assert.Equal(t, float64(9), rawItems[1]["my_rating"])
		assert.Equal(t, imdb680, rawItems[1]["imdb_id"])
		assert.Equal(t, float64(radarr680), rawItems[1]["radarr_id"])
	})

	t.Run("6h cache hit survives TagTitles invalidation and reconciles live DB changes", func(t *testing.T) {
		var tmdbCalls atomic.Int32
		tmdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tmdbCalls.Add(1)
			assert.Equal(t, "en-US", r.URL.Query().Get("language"))
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"results": [
					{"id": 157336, "media_type": "movie", "title": "Interstellar", "release_date": "2014-11-05", "poster_path": "/inter.jpg"}
				]
			}`))
		}))
		defer tmdbSrv.Close()

		tmdbClient := matching.NewTMDBClient("test-key")
		tmdbClient.SetBaseURL(tmdbSrv.URL)
		pipeline := matching.NewPipeline(tmdbClient, nil, nil, nil, "")
		limiter := &spyRateLimiter{}
		h, db, r := setupDiscoverHandler(t, pipeline, limiter, "fr")

		require.NoError(t, database.WithTxContext(context.Background(), db, func(tx *sql.Tx) error {
			return repository.NewSettingWriter(tx).Set(context.Background(), repository.SettingKeyMetadataLanguage, "en")
		}))

		c := cache.New(32, 0)
		database.SetInvalidator(c)
		t.Cleanup(func() { database.SetInvalidator(nil) })
		h.SetCache(c)

		tmdbInception := int64(27205)
		inceptionID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2010,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &tmdbInception,
		}, []model.TitleName{{Name: "Inception", Language: "en", IsPrimary: true}})

		// 1. Initial call: hits TMDB and caches under tmdb:recommendations:movie:27205:en
		req1 := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/titles/%d/recommendations", inceptionID), nil)
		rr1 := httptest.NewRecorder()
		r.ServeHTTP(rr1, req1)
		require.Equal(t, http.StatusOK, rr1.Code)
		assert.Equal(t, int32(1), tmdbCalls.Load())
		assert.Equal(t, int32(1), limiter.calls.Load())

		_, cached := c.Get("tmdb:recommendations:movie:27205:en")
		assert.True(t, cached)

		var resp1 []handler.DiscoveryItemDTO
		require.NoError(t, json.NewDecoder(rr1.Body).Decode(&resp1))
		require.Len(t, resp1, 1)
		assert.False(t, resp1[0].InLibrary)

		// 2. Create Interstellar locally (fires TagTitles invalidation)
		tmdbInter := int64(157336)
		rating10 := 10
		interID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2014,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &tmdbInter,
			MyRating:    &rating10,
		}, []model.TitleName{{Name: "Interstellar", Language: "en", IsPrimary: true}})

		// Explicit TagTitles invalidation must NOT evict the upstream recommendations cache
		c.Invalidate(cache.TagTitles)
		_, stillCached := c.Get("tmdb:recommendations:movie:27205:en")
		assert.True(t, stillCached, "TagTitles invalidation must not evict tmdb:recommendations cache")

		// 3. Repeat request: 0 extra TMDB calls, live DB shows in_library=true
		req2 := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/titles/%d/recommendations", inceptionID), nil)
		rr2 := httptest.NewRecorder()
		r.ServeHTTP(rr2, req2)
		require.Equal(t, http.StatusOK, rr2.Code)
		assert.Equal(t, int32(1), tmdbCalls.Load())
		assert.Equal(t, int32(1), limiter.calls.Load())

		var resp2 []handler.DiscoveryItemDTO
		require.NoError(t, json.NewDecoder(rr2.Body).Decode(&resp2))
		require.Len(t, resp2, 1)
		assert.True(t, resp2[0].InLibrary)
		require.NotNil(t, resp2[0].LocalTitleID)
		assert.Equal(t, interID, *resp2[0].LocalTitleID)
		require.NotNil(t, resp2[0].MyRating)
		assert.Equal(t, 10, *resp2[0].MyRating)

		// 4. Delete Interstellar locally -> repeat still uses cache, reflects in_library=false
		testutil.DeleteTitle(t, db, interID)
		req3 := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/titles/%d/recommendations", inceptionID), nil)
		rr3 := httptest.NewRecorder()
		r.ServeHTTP(rr3, req3)
		require.Equal(t, http.StatusOK, rr3.Code)
		assert.Equal(t, int32(1), tmdbCalls.Load())

		var resp3 []handler.DiscoveryItemDTO
		require.NoError(t, json.NewDecoder(rr3.Body).Decode(&resp3))
		require.Len(t, resp3, 1)
		assert.False(t, resp3[0].InLibrary)
		assert.Nil(t, resp3[0].LocalTitleID)
	})

	t.Run("boundary and error cases: missing tmdb_id, nil/5xx TMDB, invalid ID, 404, closed DB", func(t *testing.T) {
		var failUpstream atomic.Bool
		failUpstream.Store(true)
		tmdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if failUpstream.Load() {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"status_message":"error"}`))
				return
			}
			_, _ = w.Write([]byte(`{"results":[{"id":101,"title":"Recovered","release_date":"2024-01-01"}]}`))
		}))
		defer tmdbSrv.Close()

		pipeline := matching.NewPipeline(nil, nil, nil, nil, "")
		h, db, r := setupDiscoverHandler(t, pipeline, (*service.APILimiter)(nil), "")
		c := cache.New(32, 0)
		h.SetCache(c)

		// Title without TMDB ID -> 200 [] and no cache
		noTMDBID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2024,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusUnconfirmed,
		}, []model.TitleName{{Name: "No TMDB", Language: "en", IsPrimary: true}})

		reqNoTMDB := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/titles/%d/recommendations", noTMDBID), nil)
		rrNoTMDB := httptest.NewRecorder()
		r.ServeHTTP(rrNoTMDB, reqNoTMDB)
		require.Equal(t, http.StatusOK, rrNoTMDB.Code)
		assert.Equal(t, "[]\n", rrNoTMDB.Body.String())
		assert.Equal(t, 0, c.Len())

		// Title with TMDB ID but TMDB unconfigured -> 200 [] and no cache
		tmdb550 := int64(550)
		withTMDBID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        1999,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &tmdb550,
		}, []model.TitleName{{Name: "Fight Club", Language: "en", IsPrimary: true}})

		reqUnconf := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/titles/%d/recommendations", withTMDBID), nil)
		rrUnconf := httptest.NewRecorder()
		r.ServeHTTP(rrUnconf, reqUnconf)
		require.Equal(t, http.StatusOK, rrUnconf.Code)
		assert.Equal(t, "[]\n", rrUnconf.Body.String())
		assert.Equal(t, 0, c.Len())

		// Hot-reload TMDB pointing to 500 server -> 200 [] and NOT cached
		tmdbClient := matching.NewTMDBClient("test-key")
		tmdbClient.SetBaseURL(tmdbSrv.URL)
		pipeline.SetTMDB(tmdbClient)

		req500 := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/titles/%d/recommendations", withTMDBID), nil)
		rr500 := httptest.NewRecorder()
		r.ServeHTTP(rr500, req500)
		require.Equal(t, http.StatusOK, rr500.Code)
		assert.Equal(t, "[]\n", rr500.Body.String())
		assert.Equal(t, 0, c.Len(), "upstream TMDB error must not be cached")

		// Upstream recovers -> returns item and caches
		failUpstream.Store(false)
		reqOK := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/titles/%d/recommendations", withTMDBID), nil)
		rrOK := httptest.NewRecorder()
		r.ServeHTTP(rrOK, reqOK)
		require.Equal(t, http.StatusOK, rrOK.Code)
		var dtos []handler.DiscoveryItemDTO
		require.NoError(t, json.NewDecoder(rrOK.Body).Decode(&dtos))
		require.Len(t, dtos, 1)
		assert.Equal(t, int64(101), dtos[0].TMDBID)
		assert.Equal(t, 1, c.Len())

		// Invalid IDs -> 400
		for _, badID := range []string{"abc", "0", "-1"} {
			reqBad := httptest.NewRequest(http.MethodGet, "/api/titles/"+badID+"/recommendations", nil)
			rrBad := httptest.NewRecorder()
			r.ServeHTTP(rrBad, reqBad)
			assert.Equal(t, http.StatusBadRequest, rrBad.Code, "id=%s", badID)
		}

		// Missing title -> 404
		reqNF := httptest.NewRequest(http.MethodGet, "/api/titles/999999/recommendations", nil)
		rrNF := httptest.NewRecorder()
		r.ServeHTTP(rrNF, reqNF)
		assert.Equal(t, http.StatusNotFound, rrNF.Code)

		// Closed DB -> 500
		require.NoError(t, db.Close())
		reqErr := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/titles/%d/recommendations", withTMDBID), nil)
		rrErr := httptest.NewRecorder()
		r.ServeHTTP(rrErr, reqErr)
		assert.Equal(t, http.StatusInternalServerError, rrErr.Code)
	})
}

func TestDiscoverHandler_GetTrending(t *testing.T) {
	t.Run("nominal all, movie, series, anime tabs with default all and 1h cache surviving TagTitles", func(t *testing.T) {
		var tmdbCalls atomic.Int32
		tmdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tmdbCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/trending/movie/week":
				_, _ = w.Write([]byte(`{
					"results": [
						{"id": 10, "title": "Trending Movie 1", "release_date": "2026-01-10", "poster_path": "/m1.jpg", "vote_average": 7.8, "popularity": 200.0},
						{"id": 20, "title": "Trending Movie 2", "release_date": "2026-02-01", "poster_path": "/m2.jpg", "vote_average": 6.9, "popularity": 150.0}
					]
				}`))
			case "/trending/tv/week":
				_, _ = w.Write([]byte(`{
					"results": [
						{"id": 10, "name": "Collision TV 10", "first_air_date": "2026-01-15", "poster_path": "/t10.jpg", "vote_average": 8.0, "popularity": 180.0, "genre_ids": [18], "origin_country": ["US"]},
						{"id": 30, "name": "Trending Anime", "first_air_date": "2026-03-01", "poster_path": "/a30.jpg", "vote_average": 8.8, "popularity": 300.0, "genre_ids": [16, 10759], "origin_country": ["JP"]}
					]
				}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer tmdbSrv.Close()

		tmdbClient := matching.NewTMDBClient("test-key")
		tmdbClient.SetBaseURL(tmdbSrv.URL)
		pipeline := matching.NewPipeline(tmdbClient, nil, nil, nil, "")
		limiter := &spyRateLimiter{}
		h, db, r := setupDiscoverHandler(t, pipeline, limiter, "fr")

		c := cache.New(32, 0)
		database.SetInvalidator(c)
		t.Cleanup(func() { database.SetInvalidator(nil) })
		h.SetCache(c)

		// Local movie tmdb_id=10 only (TV tmdb_id=10 must stay in_library=false)
		tmdb10 := int64(10)
		rating8 := 8
		localMovie10 := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2026,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &tmdb10,
			MyRating:    &rating8,
		}, []model.TitleName{{Name: "Trending Movie 1", Language: "en", IsPrimary: true}})

		// 1. Default (omitted type -> "all") interleaves movie1, tv10, movie2, tv30
		reqAll := httptest.NewRequest(http.MethodGet, "/api/discover/trending", nil)
		rrAll := httptest.NewRecorder()
		r.ServeHTTP(rrAll, reqAll)
		require.Equal(t, http.StatusOK, rrAll.Code)
		assert.Equal(t, int32(2), tmdbCalls.Load())
		assert.Equal(t, int32(2), limiter.calls.Load())

		var allItems []handler.DiscoveryItemDTO
		require.NoError(t, json.NewDecoder(rrAll.Body).Decode(&allItems))
		require.Len(t, allItems, 4)

		assert.Equal(t, int64(10), allItems[0].TMDBID)
		assert.Equal(t, model.TitleTypeMovie, allItems[0].Type)
		assert.True(t, allItems[0].InLibrary)
		require.NotNil(t, allItems[0].LocalTitleID)
		assert.Equal(t, localMovie10, *allItems[0].LocalTitleID)
		require.NotNil(t, allItems[0].MyRating)
		assert.Equal(t, 8, *allItems[0].MyRating)

		assert.Equal(t, int64(10), allItems[1].TMDBID)
		assert.Equal(t, model.TitleTypeSeries, allItems[1].Type)
		assert.False(t, allItems[1].InLibrary, "local movie 10 must not match trending TV 10")

		assert.Equal(t, int64(20), allItems[2].TMDBID)
		assert.Equal(t, int64(30), allItems[3].TMDBID)
		assert.True(t, allItems[3].IsAnime)

		// Add local anime tmdb_id=30 via TitleWriter (triggers TagTitles invalidation)
		tmdb30 := int64(30)
		localAnime30 := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			IsAnime:     true,
			Year:        2026,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &tmdb30,
		}, []model.TitleName{{Name: "Trending Anime", Language: "en", IsPrimary: true}})

		_, cachedAll := c.Get("tmdb:trending:all:fr")
		assert.True(t, cachedAll, "TitleWriter invalidation must not evict tmdb:trending:all:fr")

		// Repeat "all" -> cache hit (0 new TMDB calls) + live reconciliation shows anime 30 in library
		reqAll2 := httptest.NewRequest(http.MethodGet, "/api/discover/trending?type=ALL", nil)
		rrAll2 := httptest.NewRecorder()
		r.ServeHTTP(rrAll2, reqAll2)
		require.Equal(t, http.StatusOK, rrAll2.Code)
		assert.Equal(t, int32(2), tmdbCalls.Load())

		var allItems2 []handler.DiscoveryItemDTO
		require.NoError(t, json.NewDecoder(rrAll2.Body).Decode(&allItems2))
		require.Len(t, allItems2, 4)
		assert.True(t, allItems2[3].InLibrary)
		require.NotNil(t, allItems2[3].LocalTitleID)
		assert.Equal(t, localAnime30, *allItems2[3].LocalTitleID)

		// 2. Movie tab
		reqMovie := httptest.NewRequest(http.MethodGet, "/api/discover/trending?type=movie", nil)
		rrMovie := httptest.NewRecorder()
		r.ServeHTTP(rrMovie, reqMovie)
		require.Equal(t, http.StatusOK, rrMovie.Code)
		var movieItems []handler.DiscoveryItemDTO
		require.NoError(t, json.NewDecoder(rrMovie.Body).Decode(&movieItems))
		require.Len(t, movieItems, 2)
		assert.Equal(t, model.TitleTypeMovie, movieItems[0].Type)

		// 3. Series tab (trimmed + uppercase)
		reqSeries := httptest.NewRequest(http.MethodGet, "/api/discover/trending?type=%20Series%20", nil)
		rrSeries := httptest.NewRecorder()
		r.ServeHTTP(rrSeries, reqSeries)
		require.Equal(t, http.StatusOK, rrSeries.Code)
		var seriesItems []handler.DiscoveryItemDTO
		require.NoError(t, json.NewDecoder(rrSeries.Body).Decode(&seriesItems))
		require.Len(t, seriesItems, 2)
		assert.Equal(t, model.TitleTypeSeries, seriesItems[0].Type)
		_, cachedSeries := c.Get("tmdb:trending:series:fr")
		assert.True(t, cachedSeries)

		// 4. Anime tab -> only JP + genre 16
		reqAnime := httptest.NewRequest(http.MethodGet, "/api/discover/trending?type=anime", nil)
		rrAnime := httptest.NewRecorder()
		r.ServeHTTP(rrAnime, reqAnime)
		require.Equal(t, http.StatusOK, rrAnime.Code)
		var animeItems []handler.DiscoveryItemDTO
		require.NoError(t, json.NewDecoder(rrAnime.Body).Decode(&animeItems))
		require.Len(t, animeItems, 1)
		assert.Equal(t, int64(30), animeItems[0].TMDBID)
		assert.True(t, animeItems[0].IsAnime)
		assert.True(t, animeItems[0].InLibrary)
	})

	t.Run("boundary and error cases: invalid type 400, nil/5xx TMDB 200 [], closed DB 500", func(t *testing.T) {
		var failUpstream atomic.Bool
		failUpstream.Store(true)
		tmdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if failUpstream.Load() {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte(`{}`))
				return
			}
			_, _ = w.Write([]byte(`{"results":[{"id":505,"title":"Trend OK","release_date":"2026-01-01"}]}`))
		}))
		defer tmdbSrv.Close()

		pipeline := matching.NewPipeline(nil, nil, nil, nil, "")
		h, db, r := setupDiscoverHandler(t, pipeline, nil, "fr")
		c := cache.New(32, 0)
		h.SetCache(c)

		// Unsupported types -> 400 Bad Request
		for _, badType := range []string{"tv", "unknown", "person"} {
			reqBad := httptest.NewRequest(http.MethodGet, "/api/discover/trending?type="+badType, nil)
			rrBad := httptest.NewRecorder()
			r.ServeHTTP(rrBad, reqBad)
			assert.Equal(t, http.StatusBadRequest, rrBad.Code, "type=%s", badType)
		}

		// Nil TMDB client -> 200 [] without caching
		reqNil := httptest.NewRequest(http.MethodGet, "/api/discover/trending?type=movie", nil)
		rrNil := httptest.NewRecorder()
		r.ServeHTTP(rrNil, reqNil)
		require.Equal(t, http.StatusOK, rrNil.Code)
		assert.Equal(t, "[]\n", rrNil.Body.String())
		assert.Equal(t, 0, c.Len())

		// Configure failing TMDB -> 200 [] without caching
		tmdbClient := matching.NewTMDBClient("test-key")
		tmdbClient.SetBaseURL(tmdbSrv.URL)
		pipeline.SetTMDB(tmdbClient)

		req502 := httptest.NewRequest(http.MethodGet, "/api/discover/trending?type=movie", nil)
		rr502 := httptest.NewRecorder()
		r.ServeHTTP(rr502, req502)
		require.Equal(t, http.StatusOK, rr502.Code)
		assert.Equal(t, "[]\n", rr502.Body.String())
		assert.Equal(t, 0, c.Len(), "upstream TMDB failure must not populate cache")

		// Upstream recovers -> caches result, then closed DB during ListByTMDBIDs returns 500
		failUpstream.Store(false)
		reqOK := httptest.NewRequest(http.MethodGet, "/api/discover/trending?type=movie", nil)
		rrOK := httptest.NewRecorder()
		r.ServeHTTP(rrOK, reqOK)
		require.Equal(t, http.StatusOK, rrOK.Code)
		assert.Equal(t, 1, c.Len())

		require.NoError(t, db.Close())
		reqDBErr := httptest.NewRequest(http.MethodGet, "/api/discover/trending?type=movie", nil)
		rrDBErr := httptest.NewRecorder()
		r.ServeHTTP(rrDBErr, reqDBErr)
		assert.Equal(t, http.StatusInternalServerError, rrDBErr.Code)
	})
}
