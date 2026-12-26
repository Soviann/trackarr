package router_test

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Soviann/trackarr/internal/config"
	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/handler"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/router"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/service/matching"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testRouterJWTSecret = "test-router-jwt-secret-0123456789abcdef"

func signRouterTestJWT(t *testing.T, secret string, exp time.Time) string {
	t.Helper()
	claims := jwt.MapClaims{
		"sub": "admin",
		"exp": jwt.NewNumericDate(exp),
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString([]byte(secret))
	require.NoError(t, err)
	return signed
}

func TestAdminJellyfinSyncMoviesRoute_AuthAndBehavior(t *testing.T) {
	t.Run("rejects unauthenticated, API-key-only, and invalid JWT requests with 401", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		t.Cleanup(func() { database.SetInvalidator(nil) })

		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)

		cfg := &config.Config{JWTSecret: testRouterJWTSecret}
		mux := router.New(ctx, cfg, db, db, embed.FS{}, nil, nil, nil)

		apiKeySvc := service.NewAPIKeyService(db, repository.NewAPIKeyRepository(db))
		_, rawToken, err := apiKeySvc.CreateKey(ctx, "All Scopes Key", []string{
			model.ScopeLibraryRead,
			model.ScopeLibraryWrite,
			model.ScopeLibraryDelete,
			model.ScopeArrRead,
			model.ScopeArrWrite,
		})
		require.NoError(t, err)

		cases := []struct {
			name  string
			setup func(*http.Request)
		}{
			{
				name:  "unauthenticated",
				setup: func(r *http.Request) {},
			},
			{
				name: "API key in Authorization Bearer header",
				setup: func(r *http.Request) {
					r.Header.Set("Authorization", "Bearer "+rawToken)
				},
			},
			{
				name: "API key in X-Api-Key header",
				setup: func(r *http.Request) {
					r.Header.Set("X-Api-Key", rawToken)
				},
			},
			{
				name: "expired JWT cookie",
				setup: func(r *http.Request) {
					expired := signRouterTestJWT(t, testRouterJWTSecret, time.Now().Add(-time.Hour))
					r.AddCookie(&http.Cookie{Name: "token", Value: expired})
				},
			},
			{
				name: "wrong-secret JWT cookie",
				setup: func(r *http.Request) {
					wrong := signRouterTestJWT(t, "wrong-secret-0123456789abcdef0123456789", time.Now().Add(time.Hour))
					r.AddCookie(&http.Cookie{Name: "token", Value: wrong})
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/sync-movies", nil)
				tc.setup(req)
				rr := httptest.NewRecorder()

				mux.ServeHTTP(rr, req)
				assert.Equal(t, http.StatusUnauthorized, rr.Code)
			})
		}
	})

	t.Run("returns 400 when Jellyfin API settings are missing", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		t.Cleanup(func() { database.SetInvalidator(nil) })

		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)

		cfg := &config.Config{JWTSecret: testRouterJWTSecret}
		mux := router.New(ctx, cfg, db, db, embed.FS{}, nil, nil, nil)

		req := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/sync-movies", nil)
		req.AddCookie(&http.Cookie{Name: "token", Value: signRouterTestJWT(t, testRouterJWTSecret, time.Now().Add(time.Hour))})
		rr := httptest.NewRecorder()

		mux.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusBadRequest, rr.Code)
	})

	t.Run("returns 200 JSON summary with valid JWT and configured mock Jellyfin server", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		t.Cleanup(func() { database.SetInvalidator(nil) })

		jfServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Emby-Token") != "router-jf-api-key" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items": []map[string]any{
					{
						"Id":             "jf-router-1",
						"Name":           "Arrival",
						"Type":           "Movie",
						"ProductionYear": 2016,
						"ProviderIds":    map[string]string{"Tmdb": "329865", "Imdb": "tt2543164"},
						"UserData":       map[string]any{"Played": false},
					},
					{
						"Id":             "jf-router-2",
						"Name":           "Blade Runner 2049",
						"Type":           "Movie",
						"ProductionYear": 2017,
						"ProviderIds":    map[string]string{"Tmdb": "335984"},
						"UserData":       map[string]any{"Played": true},
					},
				},
			})
		}))
		defer jfServer.Close()

		testutil.SetSetting(t, db, repository.SettingKeyJellyfinURL, jfServer.URL)
		testutil.SetSetting(t, db, repository.SettingKeyJellyfinAPIKey, "router-jf-api-key")
		testutil.SetSetting(t, db, repository.SettingKeyJellyfinUserID, "user-router-1")

		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)

		cfg := &config.Config{JWTSecret: testRouterJWTSecret}
		mux := router.New(ctx, cfg, db, db, embed.FS{}, nil, nil, nil)
		jwtCookie := &http.Cookie{Name: "token", Value: signRouterTestJWT(t, testRouterJWTSecret, time.Now().Add(time.Hour))}

		// Dry run first
		dryReq := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/sync-movies", strings.NewReader(`{"dry_run":true}`))
		dryReq.AddCookie(jwtCookie)
		dryRR := httptest.NewRecorder()
		mux.ServeHTTP(dryRR, dryReq)

		require.Equal(t, http.StatusOK, dryRR.Code)
		var dryPayload map[string]any
		require.NoError(t, json.NewDecoder(dryRR.Body).Decode(&dryPayload))
		assert.Equal(t, true, dryPayload["dry_run"])
		assert.Equal(t, float64(2), dryPayload["fetched"])
		assert.Equal(t, float64(1), dryPayload["unwatched"])
		assert.Equal(t, float64(1), dryPayload["created"])
		assert.Equal(t, float64(0), dryPayload["skipped"])
		assert.Equal(t, float64(0), dryPayload["errors"])

		// Live sync
		req := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/sync-movies", nil)
		req.AddCookie(jwtCookie)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)

		require.Equal(t, http.StatusOK, rr.Code)
		var payload map[string]any
		require.NoError(t, json.NewDecoder(rr.Body).Decode(&payload))
		assert.Equal(t, false, payload["dry_run"])
		assert.Equal(t, float64(2), payload["fetched"])
		assert.Equal(t, float64(1), payload["unwatched"])
		assert.Equal(t, float64(1), payload["created"])
		assert.Equal(t, float64(0), payload["skipped"])
		assert.Equal(t, float64(0), payload["errors"])

		titles, err := repository.NewTitleRepository(db).ListAll()
		require.NoError(t, err)
		require.Len(t, titles, 1)
		assert.Equal(t, model.TitleStatusPlanToWatch, titles[0].Status)
		assert.NotNil(t, titles[0].DownloadedAt)

		events, err := repository.NewWatchEventRepository(db).CountByTitleID(titles[0].ID)
		require.NoError(t, err)
		assert.Equal(t, 0, events)
	})

	t.Run("returns 500 without leaking API key on upstream Jellyfin error", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		t.Cleanup(func() { database.SetInvalidator(nil) })

		const secretToken = "sensitive-jellyfin-token-do-not-leak"
		jfServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("internal failure echoing token " + r.Header.Get("X-Emby-Token")))
		}))
		defer jfServer.Close()

		testutil.SetSetting(t, db, repository.SettingKeyJellyfinURL, jfServer.URL)
		testutil.SetSetting(t, db, repository.SettingKeyJellyfinAPIKey, secretToken)
		testutil.SetSetting(t, db, repository.SettingKeyJellyfinUserID, "user-router-1")

		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)

		cfg := &config.Config{JWTSecret: testRouterJWTSecret}
		mux := router.New(ctx, cfg, db, db, embed.FS{}, nil, nil, nil)

		req := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/sync-movies", nil)
		req.AddCookie(&http.Cookie{Name: "token", Value: signRouterTestJWT(t, testRouterJWTSecret, time.Now().Add(time.Hour))})
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)

		assert.Equal(t, http.StatusInternalServerError, rr.Code)
		body := rr.Body.String()
		assert.Contains(t, body, "Failed to sync movies from Jellyfin")
		assert.NotContains(t, body, secretToken)
		assert.NotContains(t, body, jfServer.URL)
	})
}

func TestAdminJellyfinUnwatchedAndCatchupRoutes_AuthAndBehavior(t *testing.T) {
	t.Run("rejects unauthenticated, API-key-only, and invalid JWT requests with 401 on both endpoints", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		t.Cleanup(func() { database.SetInvalidator(nil) })

		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)

		cfg := &config.Config{JWTSecret: testRouterJWTSecret}
		mux := router.New(ctx, cfg, db, db, embed.FS{}, nil, nil, nil)

		apiKeySvc := service.NewAPIKeyService(db, repository.NewAPIKeyRepository(db))
		_, rawToken, err := apiKeySvc.CreateKey(ctx, "All Scopes Key", []string{
			model.ScopeLibraryRead,
			model.ScopeLibraryWrite,
			model.ScopeLibraryDelete,
			model.ScopeArrRead,
			model.ScopeArrWrite,
		})
		require.NoError(t, err)

		endpoints := []string{
			"/api/admin/jellyfin/sync-unwatched",
			"/api/admin/jellyfin/catchup-watched",
		}
		cases := []struct {
			name  string
			setup func(*http.Request)
		}{
			{
				name:  "unauthenticated",
				setup: func(r *http.Request) {},
			},
			{
				name: "API key in Authorization Bearer header",
				setup: func(r *http.Request) {
					r.Header.Set("Authorization", "Bearer "+rawToken)
				},
			},
			{
				name: "API key in X-Api-Key header",
				setup: func(r *http.Request) {
					r.Header.Set("X-Api-Key", rawToken)
				},
			},
			{
				name: "expired JWT cookie",
				setup: func(r *http.Request) {
					expired := signRouterTestJWT(t, testRouterJWTSecret, time.Now().Add(-time.Hour))
					r.AddCookie(&http.Cookie{Name: "token", Value: expired})
				},
			},
			{
				name: "wrong-secret JWT cookie",
				setup: func(r *http.Request) {
					wrong := signRouterTestJWT(t, "wrong-secret-0123456789abcdef0123456789", time.Now().Add(time.Hour))
					r.AddCookie(&http.Cookie{Name: "token", Value: wrong})
				},
			},
		}

		for _, ep := range endpoints {
			for _, tc := range cases {
				t.Run(ep+"_"+tc.name, func(t *testing.T) {
					req := httptest.NewRequest(http.MethodPost, ep, nil)
					tc.setup(req)
					rr := httptest.NewRecorder()
					mux.ServeHTTP(rr, req)
					assert.Equal(t, http.StatusUnauthorized, rr.Code)
				})
			}
		}
	})

	t.Run("sync-unwatched and catchup-watched work end-to-end with JWT cookie", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		t.Cleanup(func() { database.SetInvalidator(nil) })

		jfServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			includeTypes := r.URL.Query().Get("includeItemTypes")
			switch includeTypes {
			case "Movie,Series":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"Items": []map[string]any{
						{"Id": "jf-u-m", "Name": "Dune", "Type": "Movie", "ProductionYear": 2021, "ProviderIds": map[string]string{"Tmdb": "438631"}},
						{"Id": "jf-u-s", "Name": "Andor", "Type": "Series", "ProductionYear": 2022, "ProviderIds": map[string]string{"Tmdb": "83867"}},
					},
				})
			case "Movie,Episode":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"Items": []map[string]any{
						{
							"Id": "jf-w-m", "Name": "Arrival", "Type": "Movie", "ProductionYear": 2016,
							"ProviderIds": map[string]string{"Tmdb": "329865"},
							"UserData":    map[string]any{"Played": true, "LastPlayedDate": "2025-01-20T20:00:00Z"},
						},
						{
							"Id": "jf-w-ep", "Name": "Pilot", "Type": "Episode", "SeriesId": "jf-w-s", "SeriesName": "Breaking Bad",
							"ParentIndexNumber": 1, "IndexNumber": 1,
							"UserData": map[string]any{"Played": true, "LastPlayedDate": "2025-01-21T20:00:00Z"},
						},
					},
				})
			case "Series":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"Items": []map[string]any{
						{"Id": "jf-w-s", "Name": "Breaking Bad", "Type": "Series", "ProductionYear": 2008, "ProviderIds": map[string]string{"Tvdb": "81189"}},
					},
				})
			}
		}))
		defer jfServer.Close()

		testutil.SetSetting(t, db, repository.SettingKeyJellyfinURL, jfServer.URL)
		testutil.SetSetting(t, db, repository.SettingKeyJellyfinAPIKey, "router-jf-api-key")
		testutil.SetSetting(t, db, repository.SettingKeyJellyfinUserID, "user-router-1")

		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)

		cfg := &config.Config{JWTSecret: testRouterJWTSecret}
		mux := router.New(ctx, cfg, db, db, embed.FS{}, nil, nil, nil)
		jwtCookie := &http.Cookie{Name: "token", Value: signRouterTestJWT(t, testRouterJWTSecret, time.Now().Add(time.Hour))}

		// 1. sync-unwatched
		syncReq := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/sync-unwatched", nil)
		syncReq.AddCookie(jwtCookie)
		syncRR := httptest.NewRecorder()
		mux.ServeHTTP(syncRR, syncReq)
		require.Equal(t, http.StatusOK, syncRR.Code)
		var syncSum service.JellyfinMovieSyncSummary
		require.NoError(t, json.NewDecoder(syncRR.Body).Decode(&syncSum))
		assert.Equal(t, 2, syncSum.Created)

		// 2. catchup-watched with omitted body defaults to dry_run=true
		dryReq := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/catchup-watched", nil)
		dryReq.AddCookie(jwtCookie)
		dryRR := httptest.NewRecorder()
		mux.ServeHTTP(dryRR, dryReq)
		require.Equal(t, http.StatusOK, dryRR.Code)
		var dryCatchup service.JellyfinWatchedCatchupSummary
		require.NoError(t, json.NewDecoder(dryRR.Body).Decode(&dryCatchup))
		assert.True(t, dryCatchup.DryRun)
		assert.Equal(t, 1, dryCatchup.MoviesCreated)
		assert.Equal(t, 1, dryCatchup.SeriesCreated)
		assert.Equal(t, 1, dryCatchup.EpisodesMarked)

		// 3. catchup-watched with dry_run=false executes live writes
		liveReq := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/catchup-watched", strings.NewReader(`{"dry_run":false}`))
		liveReq.AddCookie(jwtCookie)
		liveRR := httptest.NewRecorder()
		mux.ServeHTTP(liveRR, liveReq)
		require.Equal(t, http.StatusOK, liveRR.Code)
		var liveCatchup service.JellyfinWatchedCatchupSummary
		require.NoError(t, json.NewDecoder(liveRR.Body).Decode(&liveCatchup))
		assert.False(t, liveCatchup.DryRun)
		assert.Equal(t, 1, liveCatchup.MoviesCreated)
		assert.Equal(t, 1, liveCatchup.SeriesCreated)
		assert.Equal(t, 1, liveCatchup.EpisodesMarked)

		titles, err := repository.NewTitleRepository(db).ListAll()
		require.NoError(t, err)
		assert.Len(t, titles, 4)

		// 4. Repeat live catchup -> 0 created, 0 episodes marked
		repeatReq := httptest.NewRequest(http.MethodPost, "/api/admin/jellyfin/catchup-watched", strings.NewReader(`{"dry_run":false}`))
		repeatReq.AddCookie(jwtCookie)
		repeatRR := httptest.NewRecorder()
		mux.ServeHTTP(repeatRR, repeatReq)
		require.Equal(t, http.StatusOK, repeatRR.Code)
		var repeatSum service.JellyfinWatchedCatchupSummary
		require.NoError(t, json.NewDecoder(repeatRR.Body).Decode(&repeatSum))
		assert.Equal(t, 0, repeatSum.MoviesCreated)
		assert.Equal(t, 0, repeatSum.SeriesCreated)
		assert.Equal(t, 0, repeatSum.EpisodesMarked)
		assert.Equal(t, 1, repeatSum.MoviesSkipped)
		assert.Equal(t, 1, repeatSum.EpisodesSkipped)
	})
}

func TestPeopleAndPersonRoleRoutes_AuthAndBehavior(t *testing.T) {
	db := testutil.NewTestDB(t)
	t.Cleanup(func() { database.SetInvalidator(nil) })

	credits := `[{"name":"Denis Villeneuve","role":"Director"},{"name":"Hans Zimmer","role":"Composer"}]`
	testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2021,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		Credits:     &credits,
	}, []model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}})

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cfg := &config.Config{JWTSecret: testRouterJWTSecret}
	mux := router.New(ctx, cfg, db, db, embed.FS{}, nil, nil, nil)

	apiKeySvc := service.NewAPIKeyService(db, repository.NewAPIKeyRepository(db))
	_, readToken, err := apiKeySvc.CreateKey(ctx, "Library Read Key", []string{model.ScopeLibraryRead})
	require.NoError(t, err)
	_, arrOnlyToken, err := apiKeySvc.CreateKey(ctx, "Arr Only Key", []string{model.ScopeArrRead})
	require.NoError(t, err)

	// Unauthenticated -> 401
	reqUnauth := httptest.NewRequest(http.MethodGet, "/api/people?search=Zimmer", nil)
	rrUnauth := httptest.NewRecorder()
	mux.ServeHTTP(rrUnauth, reqUnauth)
	assert.Equal(t, http.StatusUnauthorized, rrUnauth.Code)

	// Wrong scope -> 403
	reqForbidden := httptest.NewRequest(http.MethodGet, "/api/people?search=Zimmer", nil)
	reqForbidden.Header.Set("Authorization", "Bearer "+arrOnlyToken)
	rrForbidden := httptest.NewRecorder()
	mux.ServeHTTP(rrForbidden, reqForbidden)
	assert.Equal(t, http.StatusForbidden, rrForbidden.Code)

	// Authorized via ScopeLibraryRead -> 200
	reqOK := httptest.NewRequest(http.MethodGet, "/api/people?search=Zimmer", nil)
	reqOK.Header.Set("Authorization", "Bearer "+readToken)
	rrOK := httptest.NewRecorder()
	mux.ServeHTTP(rrOK, reqOK)
	require.Equal(t, http.StatusOK, rrOK.Code)
	var people []model.PersonSearchResult
	require.NoError(t, json.NewDecoder(rrOK.Body).Decode(&people))
	require.Len(t, people, 1)
	assert.Equal(t, "Hans Zimmer", people[0].Name)
	assert.Equal(t, []string{"composer"}, people[0].Roles)
	assert.Equal(t, 1, people[0].TitleCount)

	// Cache invalidation through router after TitleWriter commit
	c2 := `[{"name":"Hans Zimmer","role":"Composer"}]`
	testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2010,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		Credits:     &c2,
	}, []model.TitleName{{Name: "Inception", Language: "en", IsPrimary: true}})

	reqAfter := httptest.NewRequest(http.MethodGet, "/api/people?search=Zimmer", nil)
	reqAfter.Header.Set("Authorization", "Bearer "+readToken)
	rrAfter := httptest.NewRecorder()
	mux.ServeHTTP(rrAfter, reqAfter)
	require.Equal(t, http.StatusOK, rrAfter.Code)
	var peopleAfter []model.PersonSearchResult
	require.NoError(t, json.NewDecoder(rrAfter.Body).Decode(&peopleAfter))
	require.Len(t, peopleAfter, 1)
	assert.Equal(t, 2, peopleAfter[0].TitleCount)

	// GET /api/titles?person=...&role=... valid and invalid
	jwtCookie := &http.Cookie{Name: "token", Value: signRouterTestJWT(t, testRouterJWTSecret, time.Now().Add(time.Hour))}
	reqTitles := httptest.NewRequest(http.MethodGet, "/api/titles?person=Denis+Villeneuve&role=director", nil)
	reqTitles.AddCookie(jwtCookie)
	rrTitles := httptest.NewRecorder()
	mux.ServeHTTP(rrTitles, reqTitles)
	require.Equal(t, http.StatusOK, rrTitles.Code)
	var titlesRes repository.PaginatedResult
	require.NoError(t, json.NewDecoder(rrTitles.Body).Decode(&titlesRes))
	require.Len(t, titlesRes.Titles, 1)
	assert.Equal(t, "Dune", titlesRes.Titles[0].PrimaryName())

	reqBadRole := httptest.NewRequest(http.MethodGet, "/api/titles?person=Denis+Villeneuve&role=invalid", nil)
	reqBadRole.AddCookie(jwtCookie)
	rrBadRole := httptest.NewRecorder()
	mux.ServeHTTP(rrBadRole, reqBadRole)
	assert.Equal(t, http.StatusBadRequest, rrBadRole.Code)

	// GET /api/person/{name}: auth scopes, blank name 400, and live collection reconciliation
	reqPersonUnauth := httptest.NewRequest(http.MethodGet, "/api/person/Denis%20Villeneuve", nil)
	rrPersonUnauth := httptest.NewRecorder()
	mux.ServeHTTP(rrPersonUnauth, reqPersonUnauth)
	assert.Equal(t, http.StatusUnauthorized, rrPersonUnauth.Code)

	reqPersonForbidden := httptest.NewRequest(http.MethodGet, "/api/person/Denis%20Villeneuve", nil)
	reqPersonForbidden.Header.Set("Authorization", "Bearer "+arrOnlyToken)
	rrPersonForbidden := httptest.NewRecorder()
	mux.ServeHTTP(rrPersonForbidden, reqPersonForbidden)
	assert.Equal(t, http.StatusForbidden, rrPersonForbidden.Code)

	reqPersonRead := httptest.NewRequest(http.MethodGet, "/api/person/Denis%20Villeneuve", nil)
	reqPersonRead.Header.Set("Authorization", "Bearer "+readToken)
	rrPersonRead := httptest.NewRecorder()
	mux.ServeHTTP(rrPersonRead, reqPersonRead)
	require.Equal(t, http.StatusOK, rrPersonRead.Code)
	var radar handler.PersonRadarResponse
	require.NoError(t, json.NewDecoder(rrPersonRead.Body).Decode(&radar))
	assert.Equal(t, "Denis Villeneuve", radar.Query)
	assert.False(t, radar.TMDBConfigured)
	require.Len(t, radar.Collection, 1)
	assert.Equal(t, "Dune", radar.Collection[0].Title.PrimaryName())
	assert.Equal(t, []string{"director"}, radar.Collection[0].Roles)

	reqPersonCookie := httptest.NewRequest(http.MethodGet, "/api/person/%20%20", nil)
	reqPersonCookie.AddCookie(jwtCookie)
	rrPersonCookie := httptest.NewRecorder()
	mux.ServeHTTP(rrPersonCookie, reqPersonCookie)
	assert.Equal(t, http.StatusBadRequest, rrPersonCookie.Code)
}

func TestWatchHistoryAndRewatchRoutes_AuthAndBehavior(t *testing.T) {
	db := testutil.NewTestDB(t)
	t.Cleanup(func() { database.SetInvalidator(nil) })

	rt := 120
	movieID := testutil.CreateTitle(t, db, &model.Title{
		Type:              model.TitleTypeMovie,
		Year:              2024,
		Status:            model.TitleStatusCompleted,
		MatchStatus:       model.MatchStatusConfirmed,
		Runtime:           &rt,
		TotalWatchMinutes: 120,
	}, []model.TitleName{{Name: "Router Movie", Language: "en", IsPrimary: true}})
	evID := testutil.CreateWatchEvent(t, db, &model.WatchEvent{
		TitleID:   movieID,
		Source:    model.WatchEventSourcePlex,
		CreatedAt: time.Date(2026, 2, 1, 20, 0, 0, 0, time.UTC),
	})

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cfg := &config.Config{JWTSecret: testRouterJWTSecret}
	mux := router.New(ctx, cfg, db, db, embed.FS{}, nil, nil, nil)

	apiKeySvc := service.NewAPIKeyService(db, repository.NewAPIKeyRepository(db))
	_, readToken, err := apiKeySvc.CreateKey(ctx, "Library Read Key", []string{model.ScopeLibraryRead})
	require.NoError(t, err)
	_, writeToken, err := apiKeySvc.CreateKey(ctx, "Library Write Key", []string{model.ScopeLibraryWrite})
	require.NoError(t, err)

	writeEndpoints := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, fmt.Sprintf("/api/titles/%d/rewatch", movieID), `{"watched_at":"2026-04-01"}`},
		{http.MethodPatch, fmt.Sprintf("/api/titles/%d/history/%d", movieID, evID), `{"created_at":"2026-03-01"}`},
		{http.MethodDelete, fmt.Sprintf("/api/titles/%d/history/%d", movieID, evID), ``},
		{http.MethodPost, fmt.Sprintf("/api/titles/%d/history/restore", movieID), `{"source":"manual","created_at":"2026-03-01"}`},
	}

	// 1. Unauthenticated -> 401
	for _, ep := range writeEndpoints {
		req := httptest.NewRequest(ep.method, ep.path, strings.NewReader(ep.body))
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusUnauthorized, rr.Code, "%s %s", ep.method, ep.path)
	}

	// 2. Read-only key -> 403 on write endpoints, 200 on GET history
	for _, ep := range writeEndpoints {
		req := httptest.NewRequest(ep.method, ep.path, strings.NewReader(ep.body))
		req.Header.Set("Authorization", "Bearer "+readToken)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusForbidden, rr.Code, "%s %s", ep.method, ep.path)
	}
	reqGet := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/titles/%d/history", movieID), nil)
	reqGet.Header.Set("Authorization", "Bearer "+readToken)
	rrGet := httptest.NewRecorder()
	mux.ServeHTTP(rrGet, reqGet)
	require.Equal(t, http.StatusOK, rrGet.Code)

	// Warm /api/stats read cache before write mutation
	reqStatsBefore := httptest.NewRequest(http.MethodGet, "/api/stats", nil)
	reqStatsBefore.Header.Set("Authorization", "Bearer "+readToken)
	rrStatsBefore := httptest.NewRecorder()
	mux.ServeHTTP(rrStatsBefore, reqStatsBefore)
	require.Equal(t, http.StatusOK, rrStatsBefore.Code)
	var statsBefore model.StatsResponse
	require.NoError(t, json.Unmarshal(rrStatsBefore.Body.Bytes(), &statsBefore))
	assert.Equal(t, 120, statsBefore.TotalWatchMinutes)

	// 3. ScopeLibraryWrite -> rewatch succeeds and invalidates /api/stats cache
	reqRewatch := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/titles/%d/rewatch", movieID), strings.NewReader(`{"watched_at":"2026-04-01"}`))
	reqRewatch.Header.Set("Authorization", "Bearer "+writeToken)
	rrRewatch := httptest.NewRecorder()
	mux.ServeHTTP(rrRewatch, reqRewatch)
	require.Equal(t, http.StatusOK, rrRewatch.Code)
	var rewatched model.Title
	require.NoError(t, json.Unmarshal(rrRewatch.Body.Bytes(), &rewatched))
	assert.Equal(t, 240, rewatched.TotalWatchMinutes)
	assert.Equal(t, 2, rewatched.WatchCount)

	reqStatsAfter := httptest.NewRequest(http.MethodGet, "/api/stats", nil)
	reqStatsAfter.Header.Set("Authorization", "Bearer "+readToken)
	rrStatsAfter := httptest.NewRecorder()
	mux.ServeHTTP(rrStatsAfter, reqStatsAfter)
	require.Equal(t, http.StatusOK, rrStatsAfter.Code)
	var statsAfter model.StatsResponse
	require.NoError(t, json.Unmarshal(rrStatsAfter.Body.Bytes(), &statsAfter))
	assert.Equal(t, 240, statsAfter.TotalWatchMinutes)

	// 4. PATCH -> DELETE -> POST /restore end-to-end with JWT cookie
	jwtCookie := &http.Cookie{Name: "token", Value: signRouterTestJWT(t, testRouterJWTSecret, time.Now().Add(time.Hour))}

	reqPatch := httptest.NewRequest(http.MethodPatch, fmt.Sprintf("/api/titles/%d/history/%d", movieID, evID), strings.NewReader(`{"created_at":"2026-03-05"}`))
	reqPatch.AddCookie(jwtCookie)
	rrPatch := httptest.NewRecorder()
	mux.ServeHTTP(rrPatch, reqPatch)
	require.Equal(t, http.StatusOK, rrPatch.Code)

	reqDel := httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/titles/%d/history/%d", movieID, evID), nil)
	reqDel.AddCookie(jwtCookie)
	rrDel := httptest.NewRecorder()
	mux.ServeHTTP(rrDel, reqDel)
	require.Equal(t, http.StatusOK, rrDel.Code)
	var delRes service.DeleteWatchEventResult
	require.NoError(t, json.Unmarshal(rrDel.Body.Bytes(), &delRes))
	assert.Equal(t, 120, delRes.Title.TotalWatchMinutes)
	assert.Equal(t, 1, delRes.Title.WatchCount)

	restorePayload, err := json.Marshal(map[string]any{
		"episode_id":      delRes.DeletedEvent.EpisodeID,
		"source":          delRes.DeletedEvent.Source,
		"created_at":      delRes.DeletedEvent.CreatedAt,
		"raw_payload":     delRes.DeletedEvent.RawPayload,
		"previous_status": delRes.PreviousStatus,
	})
	require.NoError(t, err)
	reqRestore := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/titles/%d/history/restore", movieID), strings.NewReader(string(restorePayload)))
	reqRestore.AddCookie(jwtCookie)
	rrRestore := httptest.NewRecorder()
	mux.ServeHTTP(rrRestore, reqRestore)
	require.Equal(t, http.StatusOK, rrRestore.Code)
	var restored model.Title
	require.NoError(t, json.Unmarshal(rrRestore.Body.Bytes(), &restored))
	assert.Equal(t, 240, restored.TotalWatchMinutes)
	assert.Equal(t, 2, restored.WatchCount)
}

func TestTrustedProxyAuth_EndToEnd(t *testing.T) {
	db := testutil.NewTestDB(t)
	t.Cleanup(func() { database.SetInvalidator(nil) })

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	_, cidr, err := net.ParseCIDR("172.18.0.0/24")
	require.NoError(t, err)

	cfg := &config.Config{
		JWTSecret:                 testRouterJWTSecret,
		TrustedProxyHeader:        "X-Auth-Request-Email",
		TrustedProxyCIDRs:         []net.IPNet{*cidr},
		TrustedProxyAllowedEmails: []string{"owner@example.com"},
		TrustedProxyLogoutURL:     "https://auth.example.com/oauth2/sign_out",
	}
	mux := router.New(ctx, cfg, db, db, embed.FS{}, nil, nil, nil)

	apiKeySvc := service.NewAPIKeyService(db, repository.NewAPIKeyRepository(db))
	_, readToken, err := apiKeySvc.CreateKey(ctx, "Read Key", []string{model.ScopeLibraryRead})
	require.NoError(t, err)

	// 1. Nominal: trusted peer + allowed email reaches UnifiedAuth+RequireScope and JWTAuth routes
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/titles"},
		{http.MethodGet, "/api/admin/auth-settings"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.RemoteAddr = "172.18.0.10:55555"
		req.Header.Set("X-Auth-Request-Email", "owner@example.com")
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusOK, rr.Code, "%s %s", tc.method, tc.path)
	}

	// 2. X-Forwarded-For spoofing from untrusted peer MUST fail with 401 even after RealIP runs
	{
		req := httptest.NewRequest(http.MethodGet, "/api/titles", nil)
		req.RemoteAddr = "203.0.113.9:55555"
		req.Header.Set("X-Forwarded-For", "172.18.0.10")
		req.Header.Set("X-Auth-Request-Email", "owner@example.com")
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusUnauthorized, rr.Code)
	}

	// 3. Unauthorized email from trusted peer returns 403
	{
		req := httptest.NewRequest(http.MethodGet, "/api/titles", nil)
		req.RemoteAddr = "172.18.0.10:55555"
		req.Header.Set("X-Auth-Request-Email", "intruder@example.com")
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusForbidden, rr.Code)
	}

	// 4. API-key route works from trusted proxy without proxy email header, and respects scopes
	{
		reqOK := httptest.NewRequest(http.MethodGet, "/api/titles", nil)
		reqOK.RemoteAddr = "172.18.0.10:55555"
		reqOK.Header.Set("X-Api-Key", readToken)
		rrOK := httptest.NewRecorder()
		mux.ServeHTTP(rrOK, reqOK)
		assert.Equal(t, http.StatusOK, rrOK.Code)

		reqScope := httptest.NewRequest(http.MethodPost, "/api/titles", strings.NewReader(`{}`))
		reqScope.RemoteAddr = "172.18.0.10:55555"
		reqScope.Header.Set("X-Api-Key", readToken)
		rrScope := httptest.NewRecorder()
		mux.ServeHTTP(rrScope, reqScope)
		assert.Equal(t, http.StatusForbidden, rrScope.Code)
	}

	// 5. Setup & auth mutation endpoints return 403 in proxy mode
	for _, ep := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/auth/setup", `{"username":"admin","password":"strongpassword123"}`},
		{http.MethodPut, "/api/admin/auth-settings", `{"auth_mode":"hybrid"}`},
	} {
		req := httptest.NewRequest(ep.method, ep.path, strings.NewReader(ep.body))
		req.RemoteAddr = "172.18.0.10:55555"
		req.Header.Set("X-Auth-Request-Email", "owner@example.com")
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusForbidden, rr.Code, "%s %s", ep.method, ep.path)
	}
}

func TestNotificationsTestRoute_AuthAndDispatch(t *testing.T) {
	db := testutil.NewTestDB(t)
	t.Cleanup(func() { database.SetInvalidator(nil) })

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cfg := &config.Config{JWTSecret: testRouterJWTSecret}
	mux := router.New(ctx, cfg, db, db, embed.FS{}, nil, nil, nil)

	// 1. Unauthenticated request returns 401
	reqUnauth := httptest.NewRequest(http.MethodPost, "/api/admin/notifications/test", strings.NewReader(`{"channel":"ntfy"}`))
	rrUnauth := httptest.NewRecorder()
	mux.ServeHTTP(rrUnauth, reqUnauth)
	assert.Equal(t, http.StatusUnauthorized, rrUnauth.Code)

	// 2. API key alone is rejected on JWT-only admin route (401)
	apiKeySvc := service.NewAPIKeyService(db, repository.NewAPIKeyRepository(db))
	_, apiToken, err := apiKeySvc.CreateKey(ctx, "Script Key", []string{model.ScopeLibraryWrite})
	require.NoError(t, err)
	reqAPI := httptest.NewRequest(http.MethodPost, "/api/admin/notifications/test", strings.NewReader(`{"channel":"ntfy"}`))
	reqAPI.Header.Set("X-Api-Key", apiToken)
	rrAPI := httptest.NewRecorder()
	mux.ServeHTTP(rrAPI, reqAPI)
	assert.Equal(t, http.StatusUnauthorized, rrAPI.Code)

	// 3. Valid JWT session reaches handler (returns 200 ok=false when unconfigured, 200 ok=true with httptest target)
	token := signRouterTestJWT(t, testRouterJWTSecret, time.Now().Add(time.Hour))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	reqAuth := httptest.NewRequest(http.MethodPost, "/api/admin/notifications/test", strings.NewReader(`{
		"channel": "ntfy",
		"notif_ntfy_url": "`+srv.URL+`",
		"notif_ntfy_topic": "router-test"
	}`))
	reqAuth.AddCookie(&http.Cookie{Name: "token", Value: token})
	rrAuth := httptest.NewRecorder()
	mux.ServeHTTP(rrAuth, reqAuth)
	require.Equal(t, http.StatusOK, rrAuth.Code)

	var resp map[string]any
	require.NoError(t, json.NewDecoder(rrAuth.Body).Decode(&resp))
	assert.Equal(t, true, resp["ok"])
}

func TestDiscoverRoutes_AuthAndBehavior(t *testing.T) {
	db := testutil.NewTestDB(t)
	t.Cleanup(func() { database.SetInvalidator(nil) })

	tmdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/movie/550/recommendations":
			_, _ = w.Write([]byte(`{
				"results": [
					{"id": 550, "media_type": "movie", "title": "Self", "release_date": "1999-10-15"},
					{"id": 680, "media_type": "movie", "title": "Pulp Fiction", "release_date": "1994-10-14"}
				]
			}`))
		case "/trending/movie/week":
			_, _ = w.Write([]byte(`{"results":[{"id": 680, "title": "Pulp Fiction", "release_date": "1994-10-14"}]}`))
		case "/trending/tv/week":
			_, _ = w.Write([]byte(`{"results":[{"id": 1396, "name": "Breaking Bad", "first_air_date": "2008-01-20"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer tmdbSrv.Close()

	tmdbClient := matching.NewTMDBClient("router-test-key")
	tmdbClient.SetBaseURL(tmdbSrv.URL)
	pipeline := matching.NewPipeline(tmdbClient, nil, nil, nil, "")

	tmdb550 := int64(550)
	movieID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        1999,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &tmdb550,
	}, []model.TitleName{{Name: "Fight Club", Language: "en", IsPrimary: true}})

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cfg := &config.Config{JWTSecret: testRouterJWTSecret, MetadataLanguage: "fr"}
	limiter := service.NewAPILimiter(100, 10)
	mux := router.NewWithDeps(ctx, cfg, db, db, embed.FS{}, nil, pipeline, nil, nil, nil, nil, nil, limiter)

	apiKeySvc := service.NewAPIKeyService(db, repository.NewAPIKeyRepository(db))
	_, readToken, err := apiKeySvc.CreateKey(ctx, "Library Read Key", []string{model.ScopeLibraryRead})
	require.NoError(t, err)
	_, arrOnlyToken, err := apiKeySvc.CreateKey(ctx, "Arr Only Key", []string{model.ScopeArrRead})
	require.NoError(t, err)

	endpoints := []string{
		fmt.Sprintf("/api/titles/%d/recommendations", movieID),
		"/api/discover/trending?type=all",
	}

	// 1. Unauthenticated -> 401 and wrong scope -> 403
	for _, ep := range endpoints {
		reqUnauth := httptest.NewRequest(http.MethodGet, ep, nil)
		rrUnauth := httptest.NewRecorder()
		mux.ServeHTTP(rrUnauth, reqUnauth)
		assert.Equal(t, http.StatusUnauthorized, rrUnauth.Code, ep)

		reqForbidden := httptest.NewRequest(http.MethodGet, ep, nil)
		reqForbidden.Header.Set("Authorization", "Bearer "+arrOnlyToken)
		rrForbidden := httptest.NewRecorder()
		mux.ServeHTTP(rrForbidden, reqForbidden)
		assert.Equal(t, http.StatusForbidden, rrForbidden.Code, ep)
	}

	// 2. ScopeLibraryRead -> recommendations 200 (self excluded) and trending 200
	reqRec := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/titles/%d/recommendations", movieID), nil)
	reqRec.Header.Set("Authorization", "Bearer "+readToken)
	rrRec := httptest.NewRecorder()
	mux.ServeHTTP(rrRec, reqRec)
	require.Equal(t, http.StatusOK, rrRec.Code)
	var recs []handler.DiscoveryItemDTO
	require.NoError(t, json.NewDecoder(rrRec.Body).Decode(&recs))
	require.Len(t, recs, 1)
	assert.Equal(t, int64(680), recs[0].TMDBID)
	assert.False(t, recs[0].InLibrary)

	// 3. Create Pulp Fiction -> cached recommendations immediately reflect in_library=true and trending reconciles live
	tmdb680 := int64(680)
	pulpID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        1994,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &tmdb680,
	}, []model.TitleName{{Name: "Pulp Fiction", Language: "en", IsPrimary: true}})

	reqRecAfter := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/titles/%d/recommendations", movieID), nil)
	reqRecAfter.Header.Set("Authorization", "Bearer "+readToken)
	rrRecAfter := httptest.NewRecorder()
	mux.ServeHTTP(rrRecAfter, reqRecAfter)
	require.Equal(t, http.StatusOK, rrRecAfter.Code)
	var recsAfter []handler.DiscoveryItemDTO
	require.NoError(t, json.NewDecoder(rrRecAfter.Body).Decode(&recsAfter))
	require.Len(t, recsAfter, 1)
	assert.True(t, recsAfter[0].InLibrary)
	require.NotNil(t, recsAfter[0].LocalTitleID)
	assert.Equal(t, pulpID, *recsAfter[0].LocalTitleID)

	reqTrend := httptest.NewRequest(http.MethodGet, "/api/discover/trending", nil)
	reqTrend.Header.Set("Authorization", "Bearer "+readToken)
	rrTrend := httptest.NewRecorder()
	mux.ServeHTTP(rrTrend, reqTrend)
	require.Equal(t, http.StatusOK, rrTrend.Code)
	var trending []handler.DiscoveryItemDTO
	require.NoError(t, json.NewDecoder(rrTrend.Body).Decode(&trending))
	require.Len(t, trending, 2)
	assert.Equal(t, int64(680), trending[0].TMDBID)
	assert.True(t, trending[0].InLibrary)
	require.NotNil(t, trending[0].LocalTitleID)
	assert.Equal(t, pulpID, *trending[0].LocalTitleID)
	assert.Equal(t, int64(1396), trending[1].TMDBID)
	assert.False(t, trending[1].InLibrary)

	// 4. Boundary/error validation with JWT cookie
	jwtCookie := &http.Cookie{Name: "token", Value: signRouterTestJWT(t, testRouterJWTSecret, time.Now().Add(time.Hour))}
	reqBadType := httptest.NewRequest(http.MethodGet, "/api/discover/trending?type=invalid", nil)
	reqBadType.AddCookie(jwtCookie)
	rrBadType := httptest.NewRecorder()
	mux.ServeHTTP(rrBadType, reqBadType)
	assert.Equal(t, http.StatusBadRequest, rrBadType.Code)

	reqBadID := httptest.NewRequest(http.MethodGet, "/api/titles/bad/recommendations", nil)
	reqBadID.AddCookie(jwtCookie)
	rrBadID := httptest.NewRecorder()
	mux.ServeHTTP(rrBadID, reqBadID)
	assert.Equal(t, http.StatusBadRequest, rrBadID.Code)

	reqNotFound := httptest.NewRequest(http.MethodGet, "/api/titles/999999/recommendations", nil)
	reqNotFound.AddCookie(jwtCookie)
	rrNotFound := httptest.NewRecorder()
	mux.ServeHTTP(rrNotFound, reqNotFound)
	assert.Equal(t, http.StatusNotFound, rrNotFound.Code)
}

func TestAdminCountsAndBatchRetryRoutes_AuthAndBehavior(t *testing.T) {
	t.Run("rejects unauthenticated, API-key-only, and invalid JWT requests with 401", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		t.Cleanup(func() { database.SetInvalidator(nil) })

		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)

		cfg := &config.Config{JWTSecret: testRouterJWTSecret}
		mux := router.New(ctx, cfg, db, db, embed.FS{}, nil, nil, nil)

		apiKeySvc := service.NewAPIKeyService(db, repository.NewAPIKeyRepository(db))
		_, rawToken, err := apiKeySvc.CreateKey(ctx, "All Scopes Key", []string{
			model.ScopeLibraryRead,
			model.ScopeLibraryWrite,
			model.ScopeLibraryDelete,
			model.ScopeArrRead,
			model.ScopeArrWrite,
		})
		require.NoError(t, err)

		endpoints := []struct {
			method string
			path   string
			body   string
		}{
			{http.MethodGet, "/api/admin/counts", ""},
			{http.MethodPost, "/api/admin/tasks/batch-retry", `{"ids":[1]}`},
		}
		cases := []struct {
			name  string
			setup func(*http.Request)
		}{
			{
				name:  "unauthenticated",
				setup: func(r *http.Request) {},
			},
			{
				name: "API key in Authorization Bearer header",
				setup: func(r *http.Request) {
					r.Header.Set("Authorization", "Bearer "+rawToken)
				},
			},
			{
				name: "API key in X-Api-Key header",
				setup: func(r *http.Request) {
					r.Header.Set("X-Api-Key", rawToken)
				},
			},
			{
				name: "expired JWT cookie",
				setup: func(r *http.Request) {
					expired := signRouterTestJWT(t, testRouterJWTSecret, time.Now().Add(-time.Hour))
					r.AddCookie(&http.Cookie{Name: "token", Value: expired})
				},
			},
			{
				name: "wrong-secret JWT cookie",
				setup: func(r *http.Request) {
					wrong := signRouterTestJWT(t, "wrong-secret-0123456789abcdef0123456789", time.Now().Add(time.Hour))
					r.AddCookie(&http.Cookie{Name: "token", Value: wrong})
				},
			},
		}

		for _, ep := range endpoints {
			for _, tc := range cases {
				t.Run(ep.method+"_"+ep.path+"_"+tc.name, func(t *testing.T) {
					req := httptest.NewRequest(ep.method, ep.path, strings.NewReader(ep.body))
					tc.setup(req)
					rr := httptest.NewRecorder()
					mux.ServeHTTP(rr, req)
					assert.Equal(t, http.StatusUnauthorized, rr.Code)
				})
			}
		}
	})

	t.Run("aligns counts with review-count and batch-retries selected dead tasks end-to-end", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		t.Cleanup(func() { database.SetInvalidator(nil) })

		testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2024,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusPendingReview,
		}, []model.TitleName{{Name: "Pending Review Title", Language: "en", IsPrimary: true}})
		testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2023,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusUnconfirmed,
		}, []model.TitleName{{Name: "Unconfirmed Title", Language: "en", IsPrimary: true}})
		testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2020,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Confirmed Title", Language: "en", IsPrimary: true}})

		dead1 := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 1}`, nil)
		dead2 := testutil.EnqueueTask(t, db, model.TaskTypeRefresh, `{"title_id": 2}`, nil)
		pending := testutil.EnqueueTask(t, db, model.TaskTypeEnrichment, `{"title_id": 3}`, nil)
		for _, id := range []int64{dead1, dead2} {
			_, err := db.Exec(`UPDATE task_queue SET status = 'dead', attempts = 5, day = 7 WHERE id = ?`, id)
			require.NoError(t, err)
		}
		_, err := db.Exec(`UPDATE task_queue SET attempts = 2, day = 3 WHERE id = ?`, pending)
		require.NoError(t, err)

		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)

		_, cidr, err := net.ParseCIDR("172.18.0.0/24")
		require.NoError(t, err)
		cfg := &config.Config{
			JWTSecret:                 testRouterJWTSecret,
			TrustedProxyHeader:        "X-Auth-Request-Email",
			TrustedProxyCIDRs:         []net.IPNet{*cidr},
			TrustedProxyAllowedEmails: []string{"owner@example.com"},
		}
		mux := router.New(ctx, cfg, db, db, embed.FS{}, nil, nil, nil)
		jwtCookie := &http.Cookie{Name: "token", Value: signRouterTestJWT(t, testRouterJWTSecret, time.Now().Add(time.Hour))}

		// 1. /api/admin/counts matches /api/titles/review-count.
		reqCounts := httptest.NewRequest(http.MethodGet, "/api/admin/counts", nil)
		reqCounts.AddCookie(jwtCookie)
		rrCounts := httptest.NewRecorder()
		mux.ServeHTTP(rrCounts, reqCounts)
		require.Equal(t, http.StatusOK, rrCounts.Code)

		var adminCounts struct {
			DeadTasks           int  `json:"dead_tasks"`
			PendingValidations  int  `json:"pending_validations"`
			AniListTokenInvalid bool `json:"anilist_token_invalid"`
		}
		require.NoError(t, json.NewDecoder(rrCounts.Body).Decode(&adminCounts))
		assert.Equal(t, 2, adminCounts.DeadTasks)
		assert.Equal(t, 2, adminCounts.PendingValidations)
		assert.False(t, adminCounts.AniListTokenInvalid)

		reqReview := httptest.NewRequest(http.MethodGet, "/api/titles/review-count", nil)
		reqReview.AddCookie(jwtCookie)
		rrReview := httptest.NewRecorder()
		mux.ServeHTTP(rrReview, reqReview)
		require.Equal(t, http.StatusOK, rrReview.Code)

		var reviewBody map[string]int
		require.NoError(t, json.NewDecoder(rrReview.Body).Decode(&reviewBody))
		assert.Equal(t, reviewBody["count"], adminCounts.PendingValidations)

		// 2. Boundary & error validation on POST /api/admin/tasks/batch-retry.
		tooMany := make([]int64, 1001)
		for i := range tooMany {
			tooMany[i] = int64(i + 1)
		}
		tooManyBody, err := json.Marshal(map[string][]int64{"ids": tooMany})
		require.NoError(t, err)

		for _, badBody := range []string{"{bad", string(tooManyBody)} {
			reqBad := httptest.NewRequest(http.MethodPost, "/api/admin/tasks/batch-retry", strings.NewReader(badBody))
			reqBad.AddCookie(jwtCookie)
			rrBad := httptest.NewRecorder()
			mux.ServeHTTP(rrBad, reqBad)
			assert.Equal(t, http.StatusBadRequest, rrBad.Code)
		}

		// Empty ids returns 204 No Content.
		reqEmpty := httptest.NewRequest(http.MethodPost, "/api/admin/tasks/batch-retry", strings.NewReader(`{"ids":[]}`))
		reqEmpty.AddCookie(jwtCookie)
		rrEmpty := httptest.NewRecorder()
		mux.ServeHTTP(rrEmpty, reqEmpty)
		assert.Equal(t, http.StatusNoContent, rrEmpty.Code)

		// 3. Nominal batch-retry (via trusted proxy) resets only dead tasks.
		reqBatch := httptest.NewRequest(http.MethodPost, "/api/admin/tasks/batch-retry", strings.NewReader(fmt.Sprintf(`{"ids":[%d,%d,%d]}`, dead1, dead2, pending)))
		reqBatch.RemoteAddr = "172.18.0.10:55555"
		reqBatch.Header.Set("X-Auth-Request-Email", "owner@example.com")
		rrBatch := httptest.NewRecorder()
		mux.ServeHTTP(rrBatch, reqBatch)
		require.Equal(t, http.StatusNoContent, rrBatch.Code)

		taskRepo := repository.NewTaskRepository(db)
		for _, id := range []int64{dead1, dead2} {
			task, getErr := taskRepo.GetByID(id)
			require.NoError(t, getErr)
			assert.Equal(t, model.TaskStatusPending, task.Status)
			assert.Equal(t, 0, task.Attempts)
			assert.Equal(t, 1, task.Day)
		}
		pendingTask, err := taskRepo.GetByID(pending)
		require.NoError(t, err)
		assert.Equal(t, 2, pendingTask.Attempts)
		assert.Equal(t, 3, pendingTask.Day)

		reqCountsAfter := httptest.NewRequest(http.MethodGet, "/api/admin/counts", nil)
		reqCountsAfter.AddCookie(jwtCookie)
		rrCountsAfter := httptest.NewRecorder()
		mux.ServeHTTP(rrCountsAfter, reqCountsAfter)
		require.Equal(t, http.StatusOK, rrCountsAfter.Code)

		var afterCounts struct {
			DeadTasks           int  `json:"dead_tasks"`
			PendingValidations  int  `json:"pending_validations"`
			AniListTokenInvalid bool `json:"anilist_token_invalid"`
		}
		require.NoError(t, json.NewDecoder(rrCountsAfter.Body).Decode(&afterCounts))
		assert.Equal(t, 0, afterCounts.DeadTasks)
		assert.Equal(t, 2, afterCounts.PendingValidations)
		assert.False(t, afterCounts.AniListTokenInvalid)
	})
}

func TestAdminAniListRoutes_AuthAndBehavior(t *testing.T) {
	t.Run("rejects unauthenticated, API-key-only, and invalid JWT requests with 401", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		t.Cleanup(func() { database.SetInvalidator(nil) })

		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)

		cfg := &config.Config{JWTSecret: testRouterJWTSecret}
		mux := router.New(ctx, cfg, db, db, embed.FS{}, nil, nil, nil)

		apiKeySvc := service.NewAPIKeyService(db, repository.NewAPIKeyRepository(db))
		_, rawToken, err := apiKeySvc.CreateKey(ctx, "All Scopes Key", []string{
			model.ScopeLibraryRead,
			model.ScopeLibraryWrite,
			model.ScopeLibraryDelete,
			model.ScopeArrRead,
			model.ScopeArrWrite,
		})
		require.NoError(t, err)

		endpoints := []struct {
			method string
			path   string
		}{
			{http.MethodGet, "/api/admin/anilist/coverage"},
			{http.MethodPost, "/api/admin/anilist/push-all"},
			{http.MethodPost, "/api/admin/anilist/sync-inbound"},
		}
		cases := []struct {
			name  string
			setup func(*http.Request)
		}{
			{
				name:  "unauthenticated",
				setup: func(r *http.Request) {},
			},
			{
				name: "API key in Authorization Bearer header",
				setup: func(r *http.Request) {
					r.Header.Set("Authorization", "Bearer "+rawToken)
				},
			},
			{
				name: "API key in X-Api-Key header",
				setup: func(r *http.Request) {
					r.Header.Set("X-Api-Key", rawToken)
				},
			},
			{
				name: "expired JWT cookie",
				setup: func(r *http.Request) {
					expired := signRouterTestJWT(t, testRouterJWTSecret, time.Now().Add(-time.Hour))
					r.AddCookie(&http.Cookie{Name: "token", Value: expired})
				},
			},
			{
				name: "wrong-secret JWT cookie",
				setup: func(r *http.Request) {
					wrong := signRouterTestJWT(t, "wrong-secret-0123456789abcdef0123456789", time.Now().Add(time.Hour))
					r.AddCookie(&http.Cookie{Name: "token", Value: wrong})
				},
			},
		}

		for _, ep := range endpoints {
			for _, tc := range cases {
				t.Run(ep.method+"_"+ep.path+"_"+tc.name, func(t *testing.T) {
					req := httptest.NewRequest(ep.method, ep.path, nil)
					tc.setup(req)
					rr := httptest.NewRecorder()
					mux.ServeHTTP(rr, req)
					assert.Equal(t, http.StatusUnauthorized, rr.Code)
				})
			}
		}
	})

	t.Run("coverage, push-all, sync-inbound, sanitized 502, and 401 expiry end-to-end", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		t.Cleanup(func() { database.SetInvalidator(nil) })

		const secretToken = "sensitive-router-anilist-token"
		var mode string
		aniSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch mode {
			case "500":
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte("upstream exploded with " + r.Header.Get("Authorization")))
				return
			case "401":
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte("unauthorized " + r.Header.Get("Authorization")))
				return
			}
			raw, _ := io.ReadAll(r.Body)
			var gqlReq struct {
				Query string `json:"query"`
			}
			_ = json.Unmarshal(raw, &gqlReq)
			w.Header().Set("Content-Type", "application/json")
			if strings.Contains(gqlReq.Query, "Viewer") {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"data": map[string]any{"Viewer": map[string]any{"id": 99}},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"MediaListCollection": map[string]any{
						"hasNextChunk": false,
						"lists": []map[string]any{
							{
								"isCustomList": false,
								"entries": []map[string]any{
									{
										"mediaId":   145064,
										"status":    "COMPLETED",
										"progress":  1,
										"score":     90,
										"updatedAt": 1700000000,
										"media": map[string]any{
											"id":         145064,
											"title":      map[string]any{"romaji": "Suzume", "english": "Suzume"},
											"format":     "MOVIE",
											"episodes":   1,
											"seasonYear": 2022,
										},
									},
								},
							},
						},
					},
				},
			})
		}))
		defer aniSrv.Close()

		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, secretToken)

		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)

		pipeline := matching.NewPipeline(nil, matching.NewAniListClientWithURL(aniSrv.URL), nil, nil, "")
		cfg := &config.Config{JWTSecret: testRouterJWTSecret}
		mux := router.New(ctx, cfg, db, db, embed.FS{}, nil, pipeline, nil)
		jwtCookie := &http.Cookie{Name: "token", Value: signRouterTestJWT(t, testRouterJWTSecret, time.Now().Add(time.Hour))}

		// 1. Empty coverage returns [] arrays.
		reqCovEmpty := httptest.NewRequest(http.MethodGet, "/api/admin/anilist/coverage", nil)
		reqCovEmpty.AddCookie(jwtCookie)
		rrCovEmpty := httptest.NewRecorder()
		mux.ServeHTTP(rrCovEmpty, reqCovEmpty)
		require.Equal(t, http.StatusOK, rrCovEmpty.Code)
		var covEmpty repository.AniListCoverage
		require.NoError(t, json.Unmarshal(rrCovEmpty.Body.Bytes(), &covEmpty))
		assert.Equal(t, 0, covEmpty.MappedAnimeCount)
		assert.NotNil(t, covEmpty.MissingSeasons)
		assert.NotNil(t, covEmpty.MissingMovies)

		// 2. sync-inbound with omitted body defaults to dry_run=true.
		reqDry := httptest.NewRequest(http.MethodPost, "/api/admin/anilist/sync-inbound", nil)
		reqDry.AddCookie(jwtCookie)
		rrDry := httptest.NewRecorder()
		mux.ServeHTTP(rrDry, reqDry)
		require.Equal(t, http.StatusOK, rrDry.Code)
		var drySum service.AniListInboundSummary
		require.NoError(t, json.Unmarshal(rrDry.Body.Bytes(), &drySum))
		assert.True(t, drySum.DryRun)
		assert.Equal(t, 1, drySum.MoviesCreated)

		// 3. Invalid JSON returns 400.
		reqBad := httptest.NewRequest(http.MethodPost, "/api/admin/anilist/sync-inbound", strings.NewReader("{bad"))
		reqBad.AddCookie(jwtCookie)
		rrBad := httptest.NewRecorder()
		mux.ServeHTTP(rrBad, reqBad)
		assert.Equal(t, http.StatusBadRequest, rrBad.Code)

		// 4. sync-inbound with dry_run=false creates the movie and updates coverage.
		reqApply := httptest.NewRequest(http.MethodPost, "/api/admin/anilist/sync-inbound", strings.NewReader(`{"dry_run":false}`))
		reqApply.AddCookie(jwtCookie)
		rrApply := httptest.NewRecorder()
		mux.ServeHTTP(rrApply, reqApply)
		require.Equal(t, http.StatusOK, rrApply.Code)
		var applySum service.AniListInboundSummary
		require.NoError(t, json.Unmarshal(rrApply.Body.Bytes(), &applySum))
		assert.False(t, applySum.DryRun)
		assert.Equal(t, 1, applySum.MoviesCreated)

		reqCovAfter := httptest.NewRequest(http.MethodGet, "/api/admin/anilist/coverage", nil)
		reqCovAfter.AddCookie(jwtCookie)
		rrCovAfter := httptest.NewRecorder()
		mux.ServeHTTP(rrCovAfter, reqCovAfter)
		require.Equal(t, http.StatusOK, rrCovAfter.Code)
		var covAfter repository.AniListCoverage
		require.NoError(t, json.Unmarshal(rrCovAfter.Body.Bytes(), &covAfter))
		assert.Equal(t, 1, covAfter.MappedAnimeCount)

		// 5. push-all enqueues 1 movie task, repeat call skips it.
		reqPush1 := httptest.NewRequest(http.MethodPost, "/api/admin/anilist/push-all", nil)
		reqPush1.AddCookie(jwtCookie)
		rrPush1 := httptest.NewRecorder()
		mux.ServeHTTP(rrPush1, reqPush1)
		require.Equal(t, http.StatusOK, rrPush1.Code)
		var push1 service.AniListPushAllSummary
		require.NoError(t, json.Unmarshal(rrPush1.Body.Bytes(), &push1))
		assert.Equal(t, 1, push1.MoviesQueued)
		assert.Equal(t, 1, push1.TotalQueued)

		reqPush2 := httptest.NewRequest(http.MethodPost, "/api/admin/anilist/push-all", nil)
		reqPush2.AddCookie(jwtCookie)
		rrPush2 := httptest.NewRecorder()
		mux.ServeHTTP(rrPush2, reqPush2)
		require.Equal(t, http.StatusOK, rrPush2.Code)
		var push2 service.AniListPushAllSummary
		require.NoError(t, json.Unmarshal(rrPush2.Body.Bytes(), &push2))
		assert.Equal(t, 0, push2.TotalQueued)
		assert.Equal(t, 1, push2.MoviesSkipped)

		// 6. Upstream 500 echoing token returns sanitized 502 with zero token leakage in body or logs.
		var logBuf bytes.Buffer
		origLogOut := log.Writer()
		log.SetOutput(&logBuf)
		t.Cleanup(func() { log.SetOutput(origLogOut) })

		mode = "500"
		req500 := httptest.NewRequest(http.MethodPost, "/api/admin/anilist/sync-inbound", nil)
		req500.AddCookie(jwtCookie)
		rr500 := httptest.NewRecorder()
		mux.ServeHTTP(rr500, req500)
		assert.Equal(t, http.StatusBadGateway, rr500.Code)
		assert.Contains(t, rr500.Body.String(), "Failed to sync from AniList")
		assert.NotContains(t, rr500.Body.String(), secretToken)
		assert.NotContains(t, rr500.Body.String(), aniSrv.URL)
		assert.NotContains(t, logBuf.String(), secretToken)
		assert.NotContains(t, logBuf.String(), aniSrv.URL)

		// 7. Upstream 401 returns 409, exposes anilist_token_invalid via /api/admin/counts, and blocks push-all.
		mode = "401"
		req401 := httptest.NewRequest(http.MethodPost, "/api/admin/anilist/sync-inbound", nil)
		req401.AddCookie(jwtCookie)
		rr401 := httptest.NewRecorder()
		mux.ServeHTTP(rr401, req401)
		assert.Equal(t, http.StatusConflict, rr401.Code)
		assert.NotContains(t, rr401.Body.String(), secretToken)
		assert.NotContains(t, logBuf.String(), secretToken)

		reqCounts := httptest.NewRequest(http.MethodGet, "/api/admin/counts", nil)
		reqCounts.AddCookie(jwtCookie)
		rrCounts := httptest.NewRecorder()
		mux.ServeHTTP(rrCounts, reqCounts)
		require.Equal(t, http.StatusOK, rrCounts.Code)
		var counts struct {
			AniListTokenInvalid bool `json:"anilist_token_invalid"`
		}
		require.NoError(t, json.Unmarshal(rrCounts.Body.Bytes(), &counts))
		assert.True(t, counts.AniListTokenInvalid)

		reqPushExpired := httptest.NewRequest(http.MethodPost, "/api/admin/anilist/push-all", nil)
		reqPushExpired.AddCookie(jwtCookie)
		rrPushExpired := httptest.NewRecorder()
		mux.ServeHTTP(rrPushExpired, reqPushExpired)
		assert.Equal(t, http.StatusConflict, rrPushExpired.Code)
	})
}

func TestAniListSpanPreviewAndBatchLinkRoutes_AuthScopeAndRateLimit(t *testing.T) {
	db := testutil.NewTestDB(t)
	t.Cleanup(func() { database.SetInvalidator(nil) })

	titleID := testutil.InsertTitle(t, db, "Bleach", true)
	s1 := testutil.UpsertSeason(t, db, titleID, 1, 20).ID
	s2 := testutil.UpsertSeason(t, db, titleID, 2, 21).ID
	otherTitleID := testutil.InsertTitle(t, db, "Other", true)
	otherS1 := testutil.UpsertSeason(t, db, otherTitleID, 1, 12).ID

	aniSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"Media": map[string]any{
					"id":       269,
					"episodes": 41,
					"title":    map[string]any{"romaji": "BLEACH", "english": "Bleach"},
				},
			},
		})
	}))
	defer aniSrv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	pipeline := matching.NewPipeline(nil, matching.NewAniListClientWithURL(aniSrv.URL), nil, nil, "")
	cfg := &config.Config{JWTSecret: testRouterJWTSecret}
	mux := router.New(ctx, cfg, db, db, embed.FS{}, nil, pipeline, nil)

	apiKeySvc := service.NewAPIKeyService(db, repository.NewAPIKeyRepository(db))
	_, readToken, err := apiKeySvc.CreateKey(ctx, "Read Key", []string{model.ScopeLibraryRead})
	require.NoError(t, err)
	_, writeToken, err := apiKeySvc.CreateKey(ctx, "Write Key", []string{model.ScopeLibraryWrite})
	require.NoError(t, err)
	_, arrReadToken, err := apiKeySvc.CreateKey(ctx, "Arr Read Key", []string{model.ScopeArrRead})
	require.NoError(t, err)

	previewPath := fmt.Sprintf("/api/titles/%d/seasons/%d/anilist/span-preview?anilist_id=269", titleID, s1)
	linkPath := fmt.Sprintf("/api/titles/%d/seasons/%d/anilist", titleID, s1)

	// 1. Unauthenticated -> 401
	reqUnauth := httptest.NewRequest(http.MethodGet, previewPath, nil)
	rrUnauth := httptest.NewRecorder()
	mux.ServeHTTP(rrUnauth, reqUnauth)
	assert.Equal(t, http.StatusUnauthorized, rrUnauth.Code)

	// 2. Wrong scopes -> 403
	for _, tok := range []string{arrReadToken, writeToken} {
		req := httptest.NewRequest(http.MethodGet, previewPath, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusForbidden, rr.Code)
	}

	// 3. ScopeLibraryRead -> 200 with wired AniListClient and readDB
	reqPreview := httptest.NewRequest(http.MethodGet, previewPath, nil)
	reqPreview.Header.Set("Authorization", "Bearer "+readToken)
	rrPreview := httptest.NewRecorder()
	mux.ServeHTTP(rrPreview, reqPreview)
	require.Equal(t, http.StatusOK, rrPreview.Code)
	var preview struct {
		ShouldSpan         bool   `json:"should_span"`
		ExactMatch         bool   `json:"exact_match"`
		CumulativeEpisodes int    `json:"cumulative_episodes"`
		StoppedReason      string `json:"stopped_reason"`
		ProposedSeasons    []struct {
			ID int64 `json:"id"`
		} `json:"proposed_seasons"`
	}
	require.NoError(t, json.Unmarshal(rrPreview.Body.Bytes(), &preview))
	assert.True(t, preview.ShouldSpan)
	assert.True(t, preview.ExactMatch)
	assert.Equal(t, 41, preview.CumulativeEpisodes)
	assert.Equal(t, "matched", preview.StoppedReason)
	require.Len(t, preview.ProposedSeasons, 2)
	assert.Equal(t, s1, preview.ProposedSeasons[0].ID)
	assert.Equal(t, s2, preview.ProposedSeasons[1].ID)

	// 4. POST .../anilist rejects read-only token (403), rejects foreign season (400), accepts batch link (204)
	reqLinkRead := httptest.NewRequest(http.MethodPost, linkPath, strings.NewReader(`{"anilist_id":"269"}`))
	reqLinkRead.Header.Set("Authorization", "Bearer "+readToken)
	rrLinkRead := httptest.NewRecorder()
	mux.ServeHTTP(rrLinkRead, reqLinkRead)
	assert.Equal(t, http.StatusForbidden, rrLinkRead.Code)

	foreignBody := fmt.Sprintf(`{"anilist_id":"269","season_ids":[%d]}`, otherS1)
	reqLinkForeign := httptest.NewRequest(http.MethodPost, linkPath, strings.NewReader(foreignBody))
	reqLinkForeign.Header.Set("Authorization", "Bearer "+writeToken)
	rrLinkForeign := httptest.NewRecorder()
	mux.ServeHTTP(rrLinkForeign, reqLinkForeign)
	assert.Equal(t, http.StatusBadRequest, rrLinkForeign.Code)

	linkBody := fmt.Sprintf(`{"anilist_id":"269","season_ids":[%d,%d]}`, s1, s2)
	reqLink := httptest.NewRequest(http.MethodPost, linkPath, strings.NewReader(linkBody))
	reqLink.Header.Set("Authorization", "Bearer "+writeToken)
	rrLink := httptest.NewRecorder()
	mux.ServeHTTP(rrLink, reqLink)
	assert.Equal(t, http.StatusNoContent, rrLink.Code)

	partsBySeason, err := repository.NewSeasonExternalIDRepository(db).ListPartsForTitle(ctx, titleID, repository.ProviderAniList)
	require.NoError(t, err)
	assert.Len(t, partsBySeason[s1], 1)
	assert.Len(t, partsBySeason[s2], 1)

	// 5. Rate limit on span-preview (30/min): isolated router instance returns 429 on 31st request.
	rlMux := router.New(ctx, cfg, db, db, embed.FS{}, nil, pipeline, nil)
	rlPath := fmt.Sprintf("/api/titles/%d/seasons/0/anilist/span-preview?anilist_id=269", titleID)
	for i := range 30 {
		req := httptest.NewRequest(http.MethodGet, rlPath, nil)
		req.RemoteAddr = "198.51.100.42:12345"
		req.Header.Set("Authorization", "Bearer "+readToken)
		rr := httptest.NewRecorder()
		rlMux.ServeHTTP(rr, req)
		require.Equal(t, http.StatusOK, rr.Code, "request %d should pass rate limit", i+1)
	}
	req31 := httptest.NewRequest(http.MethodGet, rlPath, nil)
	req31.RemoteAddr = "198.51.100.42:12345"
	req31.Header.Set("Authorization", "Bearer "+readToken)
	rr31 := httptest.NewRecorder()
	rlMux.ServeHTTP(rr31, req31)
	assert.Equal(t, http.StatusTooManyRequests, rr31.Code)
}
