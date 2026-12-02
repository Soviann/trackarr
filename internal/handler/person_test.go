package handler_test

import (
	"context"
	"database/sql"
	"encoding/json"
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
	"github.com/Soviann/trackarr/internal/service/matching"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupPersonHandler(t *testing.T, pipeline *matching.Pipeline, defaultLang string) (*handler.PersonHandler, *sql.DB, *chi.Mux) {
	t.Helper()
	db := testutil.NewTestDB(t)
	titleRepo := repository.NewTitleRepository(db)
	settingRepo := repository.NewSettingRepository(db)
	h := handler.NewPersonHandler(titleRepo, settingRepo, pipeline, defaultLang)

	r := chi.NewRouter()
	r.Get("/api/person/{name}", httputil.WrapHandler(h.GetRadar))
	return h, db, r
}

func TestPersonHandler_GetRadar(t *testing.T) {
	t.Run("nominal TMDB and local reconciliation with movie/tv distinction, stats, and AniList retention", func(t *testing.T) {
		tmdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/search/person":
				assert.Equal(t, "fr-FR", r.URL.Query().Get("language"))
				_, _ = w.Write([]byte(`{"results":[{"id":137427,"name":"Denis Villeneuve","known_for_department":"Directing","popularity":30.5,"profile_path":"/dv.jpg"}]}`))
			case "/person/137427":
				assert.Equal(t, "combined_credits", r.URL.Query().Get("append_to_response"))
				assert.Equal(t, "fr-FR", r.URL.Query().Get("language"))
				_, _ = w.Write([]byte(`{
					"id": 137427,
					"name": "Denis Villeneuve",
					"biography": "Canadian filmmaker.",
					"known_for_department": "Directing",
					"imdb_id": "nm0898288",
					"profile_path": "/dv.jpg",
					"combined_credits": {
						"cast": [
							{
								"id": 550,
								"media_type": "movie",
								"title": "Dune",
								"release_date": "2021-09-15",
								"poster_path": "/dune.jpg",
								"vote_average": 8.1,
								"popularity": 90.5,
								"character": "Voice"
							}
						],
						"crew": [
							{
								"id": 550,
								"media_type": "movie",
								"title": "Dune",
								"release_date": "2021-09-15",
								"department": "Directing",
								"job": "Director"
							},
							{
								"id": 550,
								"media_type": "tv",
								"name": "Same ID Series Missing",
								"first_air_date": "2024-11-17",
								"poster_path": "/series550.jpg",
								"vote_average": 7.6,
								"popularity": 44.2,
								"department": "Production",
								"job": "Executive Producer"
							},
							{
								"id": 329865,
								"media_type": "movie",
								"title": "Arrival",
								"release_date": "2016-11-11",
								"poster_path": "/arrival.jpg",
								"vote_average": 7.9,
								"popularity": 60.1,
								"department": "Directing",
								"job": "Director"
							}
						]
					}
				}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer tmdbSrv.Close()

		tmdbClient := matching.NewTMDBClient("test-key")
		tmdbClient.SetBaseURL(tmdbSrv.URL)
		pipeline := matching.NewPipeline(tmdbClient, nil, nil, nil, "")
		_, db, r := setupPersonHandler(t, pipeline, "fr")

		// 1. Owned movie (tmdb_id=550): completed, rated 9, credits also present
		duneTMDB := int64(550)
		rating9 := 9
		duneCredits := `[{"name":"Denis Villeneuve","role":"Director"},{"name":"Denis Villeneuve","role":"Writer"}]`
		duneID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2021,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &duneTMDB,
			MyRating:    &rating9,
			Credits:     &duneCredits,
		}, []model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}})

		// 2. Non-TMDB / AniList-only local title matched via titles.credits: completed, rated 8
		aniID := int64(777001)
		rating8 := 8
		aniCredits := `[{"name":"Denis Villeneuve","role":"Director"}]`
		localAniID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			IsAnime:     true,
			Year:        2019,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			AniListID:   &aniID,
			MyRating:    &rating8,
			Credits:     &aniCredits,
		}, []model.TitleName{{Name: "AniList Only Work", Language: "en", IsPrimary: true}})

		// 3. Another non-TMDB title matched via credits: plan_to_watch, unrated
		manualCredits := `[{"name":"Denis Villeneuve","role":"Composer"}]`
		localManualID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2010,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
			Credits:     &manualCredits,
		}, []model.TitleName{{Name: "Manual Local Work", Language: "en", IsPrimary: true}})

		req := httptest.NewRequest(http.MethodGet, "/api/person/Denis%20Villeneuve", nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		require.Equal(t, http.StatusOK, rr.Code)

		var resp handler.PersonRadarResponse
		require.NoError(t, json.NewDecoder(rr.Body).Decode(&resp))

		assert.Equal(t, "Denis Villeneuve", resp.Query)
		assert.True(t, resp.TMDBConfigured)
		assert.True(t, resp.TMDBAvailable)
		require.NotNil(t, resp.Person)
		assert.Equal(t, int64(137427), resp.Person.TMDBID)
		assert.Equal(t, "Directing", resp.Person.KnownForDepartment)
		require.NotNil(t, resp.Person.ProfileURL)
		assert.Equal(t, "https://image.tmdb.org/t/p/w500/dv.jpg", *resp.Person.ProfileURL)

		// Collection: 3 distinct local titles (Dune + AniList Only + Manual)
		require.Len(t, resp.Collection, 3)
		collectionByID := make(map[int64]handler.PersonCollectionItem, len(resp.Collection))
		for _, item := range resp.Collection {
			collectionByID[item.Title.ID] = item
		}
		require.Contains(t, collectionByID, duneID)
		assert.Equal(t, []string{"director", "writer", "actor"}, collectionByID[duneID].Roles)
		assert.Equal(t, []string{"Voice"}, collectionByID[duneID].Characters)

		require.Contains(t, collectionByID, localAniID)
		assert.Equal(t, []string{"director"}, collectionByID[localAniID].Roles)

		require.Contains(t, collectionByID, localManualID)
		assert.Equal(t, []string{"composer"}, collectionByID[localManualID].Roles)

		// Missing: Same ID Series (tv 550) + Arrival (movie 329865) — Movie 550 is NOT in missing!
		require.Len(t, resp.Missing, 2)
		assert.Equal(t, int64(550), resp.Missing[0].TMDBID)
		assert.Equal(t, "tv", resp.Missing[0].MediaType)
		assert.Equal(t, model.TitleTypeSeries, resp.Missing[0].Type)
		assert.Equal(t, []string{"crew"}, resp.Missing[0].Roles)
		assert.Equal(t, []string{"Executive Producer"}, resp.Missing[0].Jobs)

		assert.Equal(t, int64(329865), resp.Missing[1].TMDBID)
		assert.Equal(t, model.TitleTypeMovie, resp.Missing[1].Type)
		assert.Equal(t, []string{"director"}, resp.Missing[1].Roles)

		// Stats: 5 total works (3 collection + 2 missing), 3 owned, 2 completed (40%), 2 rated (8.5 avg)
		assert.Equal(t, 5, resp.Stats.TotalWorks)
		assert.Equal(t, 3, resp.Stats.OwnedCount)
		assert.Equal(t, 2, resp.Stats.CompletedCount)
		assert.Equal(t, 40, resp.Stats.CompletionPct)
		assert.Equal(t, 2, resp.Stats.RatedCount)
		require.NotNil(t, resp.Stats.AverageRating)
		assert.Equal(t, 8.5, *resp.Stats.AverageRating)
	})

	t.Run("upstream cache hit survives TitleWriter invalidation while reflecting immediate local additions and deletions", func(t *testing.T) {
		var tmdbCalls atomic.Int32
		tmdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tmdbCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/search/person":
				assert.Equal(t, "en-US", r.URL.Query().Get("language"))
				_, _ = w.Write([]byte(`{"results":[{"id":525,"name":"Christopher Nolan","known_for_department":"Directing"}]}`))
			case "/person/525":
				assert.Equal(t, "en-US", r.URL.Query().Get("language"))
				_, _ = w.Write([]byte(`{
					"id": 525,
					"name": "Christopher Nolan",
					"known_for_department": "Directing",
					"combined_credits": {
						"crew": [
							{"id": 27205, "media_type": "movie", "title": "Inception", "release_date": "2010-07-16", "job": "Director"},
							{"id": 157336, "media_type": "movie", "title": "Interstellar", "release_date": "2014-11-05", "job": "Director"}
						]
					}
				}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer tmdbSrv.Close()

		tmdbClient := matching.NewTMDBClient("test-key")
		tmdbClient.SetBaseURL(tmdbSrv.URL)
		pipeline := matching.NewPipeline(tmdbClient, nil, nil, nil, "")
		h, db, r := setupPersonHandler(t, pipeline, "fr")

		// Override metadata_language to "en" in settings
		require.NoError(t, database.WithTxContext(context.Background(), db, func(tx *sql.Tx) error {
			return repository.NewSettingWriter(tx).Set(context.Background(), repository.SettingKeyMetadataLanguage, "en")
		}))

		c := cache.New(32, 0)
		database.SetInvalidator(c)
		t.Cleanup(func() { database.SetInvalidator(nil) })
		h.SetCache(c)

		// 1. Initial call: hits TMDB (2 calls: search + person) and caches upstream under tmdb:person:en:christopher nolan
		req1 := httptest.NewRequest(http.MethodGet, "/api/person/Christopher%20Nolan", nil)
		rr1 := httptest.NewRecorder()
		r.ServeHTTP(rr1, req1)
		require.Equal(t, http.StatusOK, rr1.Code)
		assert.Equal(t, int32(2), tmdbCalls.Load())

		_, cached := c.Get("tmdb:person:en:christopher nolan")
		assert.True(t, cached)

		var resp1 handler.PersonRadarResponse
		require.NoError(t, json.NewDecoder(rr1.Body).Decode(&resp1))
		assert.Empty(t, resp1.Collection)
		assert.Len(t, resp1.Missing, 2)
		assert.Nil(t, resp1.Stats.AverageRating)

		// 2. Add Inception via TitleWriter (triggers TagTitles cache invalidation!)
		inceptionTMDB := int64(27205)
		inceptionID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2010,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &inceptionTMDB,
		}, []model.TitleName{{Name: "Inception", Language: "en", IsPrimary: true}})

		// Upstream TMDB cache must STILL be present after TitleWriter commit
		_, stillCached := c.Get("tmdb:person:en:christopher nolan")
		assert.True(t, stillCached, "TitleWriter TagTitles invalidation must not evict tmdb:person cache")

		// 3. Re-query radar: zero extra TMDB calls, Inception moved to collection, 50% completion
		req2 := httptest.NewRequest(http.MethodGet, "/api/person/christopher%20nolan", nil)
		rr2 := httptest.NewRecorder()
		r.ServeHTTP(rr2, req2)
		require.Equal(t, http.StatusOK, rr2.Code)
		assert.Equal(t, int32(2), tmdbCalls.Load(), "must serve upstream TMDB payload from cache")

		var resp2 handler.PersonRadarResponse
		require.NoError(t, json.NewDecoder(rr2.Body).Decode(&resp2))
		require.Len(t, resp2.Collection, 1)
		assert.Equal(t, inceptionID, resp2.Collection[0].Title.ID)
		require.Len(t, resp2.Missing, 1)
		assert.Equal(t, int64(157336), resp2.Missing[0].TMDBID)
		assert.Equal(t, 1, resp2.Stats.CompletedCount)
		assert.Equal(t, 50, resp2.Stats.CompletionPct)
		assert.Nil(t, resp2.Stats.AverageRating, "completed without rating keeps average_rating nil")

		// 4. Delete Inception via TitleWriter -> zero extra TMDB calls, Inception returns to missing
		require.NoError(t, database.WithTxContext(context.Background(), db, func(tx *sql.Tx) error {
			return repository.NewTitleWriter(tx).Delete(context.Background(), inceptionID)
		}))

		req3 := httptest.NewRequest(http.MethodGet, "/api/person/Christopher%20Nolan", nil)
		rr3 := httptest.NewRecorder()
		r.ServeHTTP(rr3, req3)
		require.Equal(t, http.StatusOK, rr3.Code)
		assert.Equal(t, int32(2), tmdbCalls.Load())

		var resp3 handler.PersonRadarResponse
		require.NoError(t, json.NewDecoder(rr3.Body).Decode(&resp3))
		assert.Empty(t, resp3.Collection)
		assert.Len(t, resp3.Missing, 2)
		assert.Equal(t, 0, resp3.Stats.CompletionPct)
	})

	t.Run("graceful degradation on unconfigured, upstream 500 (not cached), and not-found TMDB states", func(t *testing.T) {
		pipeline := matching.NewPipeline(nil, nil, nil, nil, "")
		h, db, r := setupPersonHandler(t, pipeline, "fr")
		c := cache.New(32, 0)
		h.SetCache(c)

		// Local credit title with accent should still appear in every degraded mode
		cSciamma := `[{"name":"Céline Sciamma","role":"Director"}]`
		rating10 := 10
		localID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2019,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			MyRating:    &rating10,
			Credits:     &cSciamma,
		}, []model.TitleName{{Name: "Portrait of a Lady on Fire", Language: "en", IsPrimary: true}})

		// 1. TMDB unconfigured
		reqUnconf := httptest.NewRequest(http.MethodGet, "/api/person/Celine%20Sciamma", nil)
		rrUnconf := httptest.NewRecorder()
		r.ServeHTTP(rrUnconf, reqUnconf)
		require.Equal(t, http.StatusOK, rrUnconf.Code)

		var respUnconf handler.PersonRadarResponse
		require.NoError(t, json.NewDecoder(rrUnconf.Body).Decode(&respUnconf))
		assert.False(t, respUnconf.TMDBConfigured)
		assert.False(t, respUnconf.TMDBAvailable)
		assert.Nil(t, respUnconf.Person)
		assert.NotNil(t, respUnconf.Missing)
		assert.Empty(t, respUnconf.Missing)
		require.Len(t, respUnconf.Collection, 1)
		assert.Equal(t, localID, respUnconf.Collection[0].Title.ID)
		assert.Equal(t, 100, respUnconf.Stats.CompletionPct)
		require.NotNil(t, respUnconf.Stats.AverageRating)
		assert.Equal(t, 10.0, *respUnconf.Stats.AverageRating)
		assert.Equal(t, 0, c.Len(), "unconfigured state must never populate cache")

		// 2. Dynamic reload configures TMDB pointing to failing 500 server -> graceful degradation, NOT cached
		var failThenRecover atomic.Bool
		tmdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if !failThenRecover.Load() {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"status_message":"tmdb down"}`))
				return
			}
			_, _ = w.Write([]byte(`{"results":[]}`))
		}))
		defer tmdbSrv.Close()

		tmdbClient := matching.NewTMDBClient("test-key")
		tmdbClient.SetBaseURL(tmdbSrv.URL)
		pipeline.SetTMDB(tmdbClient)

		reqErr := httptest.NewRequest(http.MethodGet, "/api/person/Celine%20Sciamma", nil)
		rrErr := httptest.NewRecorder()
		r.ServeHTTP(rrErr, reqErr)
		require.Equal(t, http.StatusOK, rrErr.Code)

		var respErr handler.PersonRadarResponse
		require.NoError(t, json.NewDecoder(rrErr.Body).Decode(&respErr))
		assert.True(t, respErr.TMDBConfigured)
		assert.False(t, respErr.TMDBAvailable)
		assert.Nil(t, respErr.Person)
		assert.Empty(t, respErr.Missing)
		require.Len(t, respErr.Collection, 1)
		assert.Equal(t, 0, c.Len(), "upstream TMDB error must never populate cache")

		// 3. TMDB recovers and returns empty results -> tmdb_available true, person nil
		failThenRecover.Store(true)
		reqNotFound := httptest.NewRequest(http.MethodGet, "/api/person/Celine%20Sciamma", nil)
		rrNotFound := httptest.NewRecorder()
		r.ServeHTTP(rrNotFound, reqNotFound)
		require.Equal(t, http.StatusOK, rrNotFound.Code)

		var respNF handler.PersonRadarResponse
		require.NoError(t, json.NewDecoder(rrNotFound.Body).Decode(&respNF))
		assert.True(t, respNF.TMDBConfigured)
		assert.True(t, respNF.TMDBAvailable)
		assert.Nil(t, respNF.Person)
		assert.Empty(t, respNF.Missing)
		require.Len(t, respNF.Collection, 1)
	})

	t.Run("boundary and error: blank name returns 400 and closed DB returns 500", func(t *testing.T) {
		_, _, r := setupPersonHandler(t, nil, "fr")

		reqBlank := httptest.NewRequest(http.MethodGet, "/api/person/%20%20%20", nil)
		rrBlank := httptest.NewRecorder()
		r.ServeHTTP(rrBlank, reqBlank)
		assert.Equal(t, http.StatusBadRequest, rrBlank.Code)

		db, _, err := database.Open(":memory:")
		require.NoError(t, err)
		require.NoError(t, database.Migrate(db))
		hClosed := handler.NewPersonHandler(repository.NewTitleRepository(db), repository.NewSettingRepository(db), nil, "fr")
		require.NoError(t, db.Close())

		rClosed := chi.NewRouter()
		rClosed.Get("/api/person/{name}", httputil.WrapHandler(hClosed.GetRadar))
		reqClosed := httptest.NewRequest(http.MethodGet, "/api/person/Denis%20Villeneuve", nil)
		rrClosed := httptest.NewRecorder()
		rClosed.ServeHTTP(rrClosed, reqClosed)
		assert.Equal(t, http.StatusInternalServerError, rrClosed.Code)
	})
}
