package handler_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/handler"
	"github.com/Soviann/trackarr/internal/handler/httputil"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/service/matching"
	"github.com/Soviann/trackarr/internal/service/notifications"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordedNotif struct {
	event string
	title string
	body  string
	url   string
}

type fakeAniListNotifier struct {
	mu    sync.Mutex
	items []recordedNotif
}

func (f *fakeAniListNotifier) Subscribe(context.Context, string) error { return nil }
func (f *fakeAniListNotifier) Unsubscribe(context.Context) error       { return nil }
func (f *fakeAniListNotifier) HasSubscription() bool                   { return true }

func (f *fakeAniListNotifier) SendNotification(ctx context.Context, title, body, url string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.items = append(f.items, recordedNotif{
		event: notifications.EventFromContext(ctx),
		title: title,
		body:  body,
		url:   url,
	})
	return nil
}

func (f *fakeAniListNotifier) all() []recordedNotif {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]recordedNotif, len(f.items))
	copy(out, f.items)
	return out
}

func newAniListMockServer(t *testing.T, fn func(w http.ResponseWriter, r *http.Request, query string)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var gqlReq struct {
			Query string `json:"query"`
		}
		_ = json.Unmarshal(raw, &gqlReq)
		fn(w, r, gqlReq.Query)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func writeAniListSingleMovieResponse(w http.ResponseWriter, query string, mediaID int64, title, status string, score float64) {
	w.Header().Set("Content-Type", "application/json")
	if strings.Contains(query, "Viewer") {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"Viewer": map[string]any{"id": 42},
			},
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
								"mediaId":   mediaID,
								"status":    status,
								"progress":  1,
								"score":     score,
								"updatedAt": 1700000000,
								"media": map[string]any{
									"id":         mediaID,
									"title":      map[string]any{"romaji": title, "english": title},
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
}

func TestAdminAniListHandler_NilService(t *testing.T) {
	h := handler.NewAdminAniListHandler(nil)

	cases := []struct {
		name string
		fn   func(http.ResponseWriter, *http.Request) error
	}{
		{"Coverage", h.Coverage},
		{"PushAll", h.PushAll},
		{"SyncInbound", h.SyncInbound},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/admin/anilist/test", nil)
			err := tc.fn(rr, req)

			require.Error(t, err)
			apiErr, ok := err.(*httputil.APIError)
			require.True(t, ok)
			assert.Equal(t, http.StatusInternalServerError, apiErr.Status)
		})
	}
}

func TestAdminAniListHandler_Coverage(t *testing.T) {
	t.Run("empty database returns non-nil empty arrays", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		svc := service.NewAniListSyncService(db, db, matching.NewAniListClient(), nil, nil)
		h := handler.NewAdminAniListHandler(svc)

		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/admin/anilist/coverage", nil)
		require.NoError(t, h.Coverage(rr, req))
		assert.Equal(t, http.StatusOK, rr.Code)

		var raw map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &raw))
		assert.Equal(t, "[]", string(raw["missing_seasons"]))
		assert.Equal(t, "[]", string(raw["missing_movies"]))

		var cov repository.AniListCoverage
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &cov))
		assert.Equal(t, 0, cov.MappedAnimeCount)
		assert.Equal(t, 0, cov.MissingSeasonsCount)
		assert.Equal(t, 0, cov.MissingMoviesCount)
	})

	t.Run("returns exact counts and ignores non-anime titles", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		aniID := int64(21519)
		testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			IsAnime:     true,
			Year:        2016,
			AniListID:   &aniID,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Your Name", Language: "en", IsPrimary: true}})
		unmappedMovieID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			IsAnime:     true,
			Year:        2019,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Weathering With You", Language: "en", IsPrimary: true}})
		// Non-anime movie must be ignored.
		testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			IsAnime:     false,
			Year:        2021,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}})

		seriesID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			IsAnime:     true,
			Year:        2020,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Jujutsu Kaisen", Language: "en", IsPrimary: true}})
		s1 := testutil.InsertSeason(t, db, seriesID, 1)
		s2 := testutil.InsertSeason(t, db, seriesID, 2)
		testutil.InsertSeasonExternalID(t, db, s1, repository.ProviderAniList, "113415")

		svc := service.NewAniListSyncService(db, db, matching.NewAniListClient(), nil, nil)
		h := handler.NewAdminAniListHandler(svc)

		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/admin/anilist/coverage", nil)
		require.NoError(t, h.Coverage(rr, req))
		require.Equal(t, http.StatusOK, rr.Code)

		var cov repository.AniListCoverage
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &cov))
		assert.Equal(t, 2, cov.MappedAnimeCount)
		assert.Equal(t, 1, cov.MissingSeasonsCount)
		assert.Equal(t, 1, cov.MissingMoviesCount)
		require.Len(t, cov.MissingSeasons, 1)
		assert.Equal(t, s2, cov.MissingSeasons[0].SeasonID)
		assert.Equal(t, 2, cov.MissingSeasons[0].SeasonNumber)
		require.Len(t, cov.MissingMovies, 1)
		assert.Equal(t, unmappedMovieID, cov.MissingMovies[0].TitleID)
	})

	t.Run("closed database returns 500", func(t *testing.T) {
		db, _, err := database.Open(":memory:")
		require.NoError(t, err)
		require.NoError(t, database.Migrate(db))
		require.NoError(t, db.Close())

		svc := service.NewAniListSyncService(db, db, matching.NewAniListClient(), nil, nil)
		h := handler.NewAdminAniListHandler(svc)

		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/admin/anilist/coverage", nil)
		err = h.Coverage(rr, req)

		require.Error(t, err)
		apiErr, ok := err.(*httputil.APIError)
		require.True(t, ok)
		assert.Equal(t, http.StatusInternalServerError, apiErr.Status)
	})
}

func TestAdminAniListHandler_PushAll(t *testing.T) {
	t.Run("missing token returns 400", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		svc := service.NewAniListSyncService(db, db, matching.NewAniListClient(), nil, nil)
		h := handler.NewAdminAniListHandler(svc)

		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/admin/anilist/push-all", nil)
		err := h.PushAll(rr, req)

		require.Error(t, err)
		apiErr, ok := err.(*httputil.APIError)
		require.True(t, ok)
		assert.Equal(t, http.StatusBadRequest, apiErr.Status)
	})

	t.Run("invalid token flag returns 409", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "secret-token-value")
		testutil.SetSetting(t, db, repository.SettingKeyAniListTokenInvalid, "true")

		svc := service.NewAniListSyncService(db, db, matching.NewAniListClient(), nil, nil)
		h := handler.NewAdminAniListHandler(svc)

		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/admin/anilist/push-all", nil)
		err := h.PushAll(rr, req)

		require.Error(t, err)
		apiErr, ok := err.(*httputil.APIError)
		require.True(t, ok)
		assert.Equal(t, http.StatusConflict, apiErr.Status)
		assert.NotContains(t, apiErr.Message, "secret-token-value")
	})

	t.Run("nominal queues mapped items and deduplicates repeat calls", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "valid-token")

		aniID := int64(21519)
		testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			IsAnime:     true,
			Year:        2016,
			AniListID:   &aniID,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Your Name", Language: "en", IsPrimary: true}})
		seriesID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			IsAnime:     true,
			Year:        2020,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Jujutsu Kaisen", Language: "en", IsPrimary: true}})
		s1 := testutil.InsertSeason(t, db, seriesID, 1)
		testutil.InsertSeasonExternalID(t, db, s1, repository.ProviderAniList, "113415")

		svc := service.NewAniListSyncService(db, db, matching.NewAniListClient(), nil, nil)
		h := handler.NewAdminAniListHandler(svc)

		rr1 := httptest.NewRecorder()
		req1 := httptest.NewRequest(http.MethodPost, "/api/admin/anilist/push-all", nil)
		require.NoError(t, h.PushAll(rr1, req1))
		require.Equal(t, http.StatusOK, rr1.Code)

		var sum1 service.AniListPushAllSummary
		require.NoError(t, json.Unmarshal(rr1.Body.Bytes(), &sum1))
		assert.Equal(t, 1, sum1.SeasonsQueued)
		assert.Equal(t, 1, sum1.MoviesQueued)
		assert.Equal(t, 2, sum1.TotalQueued)
		assert.Equal(t, 0, sum1.TotalSkipped)

		rr2 := httptest.NewRecorder()
		req2 := httptest.NewRequest(http.MethodPost, "/api/admin/anilist/push-all", nil)
		require.NoError(t, h.PushAll(rr2, req2))
		require.Equal(t, http.StatusOK, rr2.Code)

		var sum2 service.AniListPushAllSummary
		require.NoError(t, json.Unmarshal(rr2.Body.Bytes(), &sum2))
		assert.Equal(t, 0, sum2.TotalQueued)
		assert.Equal(t, 2, sum2.TotalSkipped)
	})

	t.Run("closed database returns 500", func(t *testing.T) {
		db, _, err := database.Open(":memory:")
		require.NoError(t, err)
		require.NoError(t, database.Migrate(db))
		require.NoError(t, db.Close())

		svc := service.NewAniListSyncService(db, db, matching.NewAniListClient(), nil, nil)
		h := handler.NewAdminAniListHandler(svc)

		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/admin/anilist/push-all", nil)
		err = h.PushAll(rr, req)

		require.Error(t, err)
		apiErr, ok := err.(*httputil.APIError)
		require.True(t, ok)
		assert.Equal(t, http.StatusInternalServerError, apiErr.Status)
	})
}

func TestAdminAniListHandler_SyncInbound(t *testing.T) {
	t.Run("dry_run defaults to true on omitted or empty bodies and applies only when false", func(t *testing.T) {
		srv := newAniListMockServer(t, func(w http.ResponseWriter, r *http.Request, query string) {
			writeAniListSingleMovieResponse(w, query, 145064, "Suzume", "COMPLETED", 85)
		})

		cases := []struct {
			name       string
			body       io.Reader
			wantDryRun bool
			wantTitles int
		}{
			{"nil body", nil, true, 0},
			{"empty body", strings.NewReader(""), true, 0},
			{"empty object", strings.NewReader("{}"), true, 0},
			{"null dry_run", strings.NewReader(`{"dry_run":null}`), true, 0},
			{"explicit true", strings.NewReader(`{"dry_run":true}`), true, 0},
			{"explicit false", strings.NewReader(`{"dry_run":false}`), false, 1},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				db := testutil.NewTestDB(t)
				testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "valid-token")

				svc := service.NewAniListSyncService(db, db, matching.NewAniListClientWithURL(srv.URL), nil, nil)
				h := handler.NewAdminAniListHandler(svc)

				rr := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/api/admin/anilist/sync-inbound", tc.body)
				require.NoError(t, h.SyncInbound(rr, req))
				require.Equal(t, http.StatusOK, rr.Code)

				var sum service.AniListInboundSummary
				require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &sum))
				assert.Equal(t, tc.wantDryRun, sum.DryRun)
				assert.Equal(t, 1, sum.MoviesCreated)

				titles, err := repository.NewTitleRepository(db).ListAll()
				require.NoError(t, err)
				assert.Len(t, titles, tc.wantTitles)
			})
		}
	})

	t.Run("rejects malformed, wrong-type, and oversized JSON with 400", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		svc := service.NewAniListSyncService(db, db, matching.NewAniListClient(), nil, nil)
		h := handler.NewAdminAniListHandler(svc)

		oversized := `{"pad":"` + strings.Repeat("a", 4100) + `","dry_run":false}`
		for _, raw := range []string{"{bad", `{"dry_run":"yes"}`, oversized} {
			rr := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/admin/anilist/sync-inbound", strings.NewReader(raw))
			err := h.SyncInbound(rr, req)

			require.Error(t, err)
			apiErr, ok := err.(*httputil.APIError)
			require.True(t, ok)
			assert.Equal(t, http.StatusBadRequest, apiErr.Status)
		}
	})

	t.Run("token missing returns 400 and flagged invalid returns 409", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		svc := service.NewAniListSyncService(db, db, matching.NewAniListClient(), nil, nil)
		h := handler.NewAdminAniListHandler(svc)

		rrMissing := httptest.NewRecorder()
		reqMissing := httptest.NewRequest(http.MethodPost, "/api/admin/anilist/sync-inbound", nil)
		err := h.SyncInbound(rrMissing, reqMissing)
		require.Error(t, err)
		apiErr, ok := err.(*httputil.APIError)
		require.True(t, ok)
		assert.Equal(t, http.StatusBadRequest, apiErr.Status)

		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "secret-token")
		testutil.SetSetting(t, db, repository.SettingKeyAniListTokenInvalid, "true")

		rrInvalid := httptest.NewRecorder()
		reqInvalid := httptest.NewRequest(http.MethodPost, "/api/admin/anilist/sync-inbound", nil)
		err = h.SyncInbound(rrInvalid, reqInvalid)
		require.Error(t, err)
		apiErr, ok = err.(*httputil.APIError)
		require.True(t, ok)
		assert.Equal(t, http.StatusConflict, apiErr.Status)
		assert.NotContains(t, apiErr.Message, "secret-token")
	})

	t.Run("upstream 401 returns 409, sets flag, and notifies once without leaking token", func(t *testing.T) {
		const secret = "sensitive-anilist-token-401"
		srv := newAniListMockServer(t, func(w http.ResponseWriter, r *http.Request, query string) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("rejected " + r.Header.Get("Authorization")))
		})

		db := testutil.NewTestDB(t)
		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, secret)
		notifier := &fakeAniListNotifier{}
		svc := service.NewAniListSyncService(db, db, matching.NewAniListClientWithURL(srv.URL), notifier, nil)
		h := handler.NewAdminAniListHandler(svc)

		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/admin/anilist/sync-inbound", nil)
		err := h.SyncInbound(rr, req)

		require.Error(t, err)
		apiErr, ok := err.(*httputil.APIError)
		require.True(t, ok)
		assert.Equal(t, http.StatusConflict, apiErr.Status)
		assert.NotContains(t, apiErr.Message, secret)
		assert.NotContains(t, apiErr.Error(), secret)

		flag, ferr := repository.NewSettingRepository(db).Get(repository.SettingKeyAniListTokenInvalid)
		require.NoError(t, ferr)
		assert.Equal(t, "true", flag)

		notifs := notifier.all()
		require.Len(t, notifs, 1)
		assert.Equal(t, notifications.EventAniListTokenExpired, notifs[0].event)
		assert.Equal(t, "/admin/anilist", notifs[0].url)
		assert.NotContains(t, notifs[0].body, secret)
	})

	t.Run("upstream HTTP 500 and GraphQL errors return sanitized 502 without leaking token", func(t *testing.T) {
		const secret = "sensitive-anilist-token-502"

		cases := []struct {
			name string
			fn   func(w http.ResponseWriter, r *http.Request, query string)
		}{
			{
				name: "HTTP 500 echoing auth header",
				fn: func(w http.ResponseWriter, r *http.Request, query string) {
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = w.Write([]byte("boom " + r.Header.Get("Authorization")))
				},
			},
			{
				name: "GraphQL error echoing token",
				fn: func(w http.ResponseWriter, r *http.Request, query string) {
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]any{
						"errors": []map[string]any{
							{"message": "bad token " + secret},
						},
					})
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				srv := newAniListMockServer(t, tc.fn)
				db := testutil.NewTestDB(t)
				testutil.SetSetting(t, db, repository.SettingKeyAniListToken, secret)

				svc := service.NewAniListSyncService(db, db, matching.NewAniListClientWithURL(srv.URL), nil, nil)
				h := handler.NewAdminAniListHandler(svc)

				rr := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/api/admin/anilist/sync-inbound", nil)
				err := h.SyncInbound(rr, req)

				require.Error(t, err)
				apiErr, ok := err.(*httputil.APIError)
				require.True(t, ok)
				assert.Equal(t, http.StatusBadGateway, apiErr.Status)
				assert.Equal(t, "Failed to sync from AniList", apiErr.Message)
				assert.NotContains(t, apiErr.Message, secret)
				assert.NotContains(t, apiErr.Error(), secret)
				assert.NotContains(t, apiErr.Error(), srv.URL)
			})
		}
	})

	t.Run("closed database returns 500", func(t *testing.T) {
		db, _, err := database.Open(":memory:")
		require.NoError(t, err)
		require.NoError(t, database.Migrate(db))
		require.NoError(t, db.Close())

		svc := service.NewAniListSyncService(db, db, matching.NewAniListClient(), nil, nil)
		h := handler.NewAdminAniListHandler(svc)

		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/admin/anilist/sync-inbound", nil)
		err = h.SyncInbound(rr, req)

		require.Error(t, err)
		apiErr, ok := err.(*httputil.APIError)
		require.True(t, ok)
		assert.Equal(t, http.StatusInternalServerError, apiErr.Status)
	})
}
