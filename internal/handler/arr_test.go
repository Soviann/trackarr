package handler_test

import (
	"bytes"
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Soviann/trackarr/internal/config"
	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/handler"
	"github.com/Soviann/trackarr/internal/handler/httputil"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/router"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestArrHandler_Endpoints(t *testing.T) {
	db := testutil.NewTestDB(t)
	titlesRepo := repository.NewTitleRepository(db)
	settingsRepo := repository.NewSettingRepository(db)

	arrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v3/rootfolder" {
			_, _ = w.Write([]byte(`[{"path":"/movies"}]`))
			return
		}
		if r.URL.Path == "/api/v3/qualityprofile" {
			_, _ = w.Write([]byte(`[{"id":1,"name":"HD"}]`))
			return
		}
		if r.URL.Path == "/api/v3/movie/lookup" {
			_, _ = w.Write([]byte(`[{"title":"Movie Arr","tmdbId":1234}]`))
			return
		}
		if r.URL.Path == "/api/v3/movie" && r.Method == http.MethodPost {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":42,"title":"Movie Arr"}`))
			return
		}
		if r.URL.Path == "/api/v3/series/88" && r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{
				"id": 88,
				"titleSlug": "series-arr",
				"status": "continuing",
				"monitored": true,
				"qualityProfileId": 2,
				"rootFolderPath": "/tv",
				"statistics": {"episodeFileCount": 5, "totalEpisodeCount": 12, "sizeOnDisk": 4096},
				"seasons": [
					{"seasonNumber": 1, "monitored": true, "statistics": {"episodeFileCount": 5, "totalEpisodeCount": 12, "sizeOnDisk": 4096}}
				]
			}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer arrServer.Close()

	cfg := &config.Config{
		RadarrURL:    arrServer.URL,
		RadarrAPIKey: "fake-key",
		SonarrURL:    arrServer.URL,
		SonarrAPIKey: "fake-key",
	}
	arrSvc := service.NewArrService(cfg, settingsRepo, titlesRepo, db)
	h := handler.NewArrHandler(arrSvc, titlesRepo, db)

	r := chi.NewRouter()
	r.Get("/api/arr/{app}/rootfolder", httputil.WrapHandler(h.ProxyRootFolder))
	r.Get("/api/arr/{app}/qualityprofile", httputil.WrapHandler(h.ProxyQualityProfile))
	r.Get("/api/arr/title/{id}", httputil.WrapHandler(h.GetTitleArr))
	r.Put("/api/arr/title/{id}", httputil.WrapHandler(h.UpdateTitleArr))
	r.Post("/api/titles/{id}/arr-push", httputil.WrapHandler(h.PushToArr))

	t.Run("ProxyRootFolder forwards to Arr instance", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/arr/radarr/rootfolder", nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)

		assert.Equal(t, http.StatusOK, rr.Code)
		assert.Contains(t, rr.Body.String(), "/movies")
	})

	t.Run("ProxyQualityProfile forwards to Arr instance", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/arr/sonarr/qualityprofile", nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)

		assert.Equal(t, http.StatusOK, rr.Code)
		assert.Contains(t, rr.Body.String(), "HD")
	})

	t.Run("PushToArr pushes directly to Radarr and saves radarr_id", func(t *testing.T) {
		tmdb := int64(1234)
		movieID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2024,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &tmdb,
		}, []model.TitleName{{Name: "Movie Arr", Language: "en", IsPrimary: true}})

		body, _ := json.Marshal(map[string]any{
			"monitored":       true,
			"search":          false,
			"root_folder":     "/movies",
			"quality_profile": 1,
		})
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/titles/%d/arr-push", movieID), bytes.NewReader(body))
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)

		assert.Equal(t, http.StatusOK, rr.Code)
		var res map[string]any
		require.NoError(t, json.NewDecoder(rr.Body).Decode(&res))
		assert.Equal(t, "ok", res["status"])
		assert.Equal(t, float64(42), res["arr_id"])

		updated, err := titlesRepo.GetByID(movieID)
		require.NoError(t, err)
		require.NotNil(t, updated.RadarrID)
		assert.Equal(t, int64(42), *updated.RadarrID)

		// Test GetTitleArr
		getReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/arr/title/%d", movieID), nil)
		getRR := httptest.NewRecorder()
		r.ServeHTTP(getRR, getReq)
		assert.Equal(t, http.StatusOK, getRR.Code)
		var getRes map[string]any
		require.NoError(t, json.NewDecoder(getRR.Body).Decode(&getRes))
		assert.Equal(t, "radarr", getRes["app"])
	})

	t.Run("GetTitleArr returns Sonarr status, episode counts, and seasons", func(t *testing.T) {
		sonarrID := int64(88)
		seriesID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2024,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			SonarrID:    &sonarrID,
		}, []model.TitleName{{Name: "Series Arr", Language: "en", IsPrimary: true}})

		getReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/arr/title/%d", seriesID), nil)
		getRR := httptest.NewRecorder()
		r.ServeHTTP(getRR, getReq)
		assert.Equal(t, http.StatusOK, getRR.Code)

		var details service.ArrTitleDetails
		require.NoError(t, json.NewDecoder(getRR.Body).Decode(&details))
		assert.Equal(t, "sonarr", details.App)
		assert.True(t, details.Exists)
		assert.Equal(t, "continuing", details.Status)
		assert.Equal(t, 5, details.EpisodeFileCount)
		assert.Equal(t, 12, details.TotalEpisodeCount)
		assert.Equal(t, int64(4096), details.SizeOnDisk)
		require.Len(t, details.Seasons, 1)
		assert.Equal(t, 1, details.Seasons[0].SeasonNumber)
		assert.True(t, details.Seasons[0].Monitored)
		assert.Equal(t, 5, details.Seasons[0].EpisodeFileCount)
		assert.Equal(t, 12, details.Seasons[0].TotalEpisodeCount)
		assert.Equal(t, int64(4096), details.Seasons[0].SizeOnDisk)
	})
}

func TestArrHandler_DeleteTitleArr_Nominal(t *testing.T) {
	cases := []struct {
		name          string
		body          string
		nilBody       bool
		arrIgnored    bool
		expectedQuery string
	}{
		{
			name:          "nil body defaults deleteFiles and addImportExclusion to true",
			nilBody:       true,
			expectedQuery: "/api/v3/movie/42?deleteFiles=true&addImportExclusion=true",
		},
		{
			name:          "empty string body defaults both flags to true",
			body:          "",
			expectedQuery: "/api/v3/movie/42?deleteFiles=true&addImportExclusion=true",
		},
		{
			name:          "empty JSON object defaults both flags to true",
			body:          `{}`,
			expectedQuery: "/api/v3/movie/42?deleteFiles=true&addImportExclusion=true",
		},
		{
			name:          "explicit false flags are forwarded to Radarr",
			body:          `{"delete_files":false,"add_import_exclusion":false}`,
			arrIgnored:    true,
			expectedQuery: "/api/v3/movie/42?deleteFiles=false&addImportExclusion=false",
		},
		{
			name:          "partial payload preserves true default for omitted delete_files",
			body:          `{"add_import_exclusion":false}`,
			expectedQuery: "/api/v3/movie/42?deleteFiles=true&addImportExclusion=false",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var deletedURI string
			var deleteCalls int
			arrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodDelete && r.URL.Path == "/api/v3/movie/42" {
					deleteCalls++
					deletedURI = r.URL.String()
					w.WriteHeader(http.StatusOK)
					return
				}
				http.NotFound(w, r)
			}))
			defer arrServer.Close()

			db := testutil.NewTestDB(t)
			titlesRepo := repository.NewTitleRepository(db)
			settingsRepo := repository.NewSettingRepository(db)
			watchEventRepo := repository.NewWatchEventRepository(db)

			radarrID := int64(42)
			rating := 9
			movieID := testutil.CreateTitle(t, db, &model.Title{
				Type:        model.TitleTypeMovie,
				Year:        2024,
				Status:      model.TitleStatusCompleted,
				MatchStatus: model.MatchStatusConfirmed,
				MyRating:    &rating,
				RadarrID:    &radarrID,
				ArrIgnored:  tc.arrIgnored,
			}, []model.TitleName{{Name: "Delete Target", Language: "en", IsPrimary: true}})
			testutil.UpdateTitle(t, db, movieID, repository.TitleUpdate{SetDownloadedAt: true})
			require.NoError(t, database.WithTx(db, func(tx *sql.Tx) error {
				_, err := repository.NewWatchEventWriter(tx).Create(context.Background(), &model.WatchEvent{
					TitleID: movieID,
					Source:  model.WatchEventSourceManual,
				})
				return err
			}))

			cfg := &config.Config{
				RadarrURL:    arrServer.URL,
				RadarrAPIKey: "radarr-key",
			}
			arrSvc := service.NewArrService(cfg, settingsRepo, titlesRepo, db)
			h := handler.NewArrHandler(arrSvc, titlesRepo, db)

			r := chi.NewRouter()
			r.Delete("/api/arr/title/{id}", httputil.WrapHandler(h.DeleteTitleArr))

			var req *http.Request
			if tc.nilBody {
				req = httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/arr/title/%d", movieID), nil)
			} else {
				req = httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/arr/title/%d", movieID), strings.NewReader(tc.body))
			}
			rr := httptest.NewRecorder()
			r.ServeHTTP(rr, req)

			assert.Equal(t, http.StatusOK, rr.Code)
			var res map[string]string
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &res))
			assert.Equal(t, "ok", res["status"])
			assert.Equal(t, 1, deleteCalls)
			assert.Equal(t, tc.expectedQuery, deletedURI)

			after, err := titlesRepo.GetByID(movieID)
			require.NoError(t, err)
			assert.Nil(t, after.RadarrID)
			assert.Nil(t, after.DownloadedAt)
			assert.Equal(t, model.TitleStatusCompleted, after.Status)
			require.NotNil(t, after.MyRating)
			assert.Equal(t, 9, *after.MyRating)
			assert.Equal(t, tc.arrIgnored, after.ArrIgnored)

			evCount, err := watchEventRepo.CountByTitleID(movieID)
			require.NoError(t, err)
			assert.Equal(t, 1, evCount)
		})
	}
}

func TestArrHandler_DeleteTitleArr_FallbackTMDBLookup(t *testing.T) {
	var deletedURI string
	arrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v3/movie" && r.URL.Query().Get("tmdbId") == "9988":
			_, _ = w.Write([]byte(`[{"id":77,"tmdbId":9988,"title":"Lookup Movie"}]`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v3/movie/77":
			deletedURI = r.URL.String()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer arrServer.Close()

	db := testutil.NewTestDB(t)
	titlesRepo := repository.NewTitleRepository(db)
	settingsRepo := repository.NewSettingRepository(db)

	tmdbID := int64(9988)
	movieID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2024,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &tmdbID,
	}, []model.TitleName{{Name: "Lookup Movie", Language: "en", IsPrimary: true}})
	testutil.UpdateTitle(t, db, movieID, repository.TitleUpdate{SetDownloadedAt: true})

	cfg := &config.Config{
		RadarrURL:    arrServer.URL,
		RadarrAPIKey: "radarr-key",
	}
	arrSvc := service.NewArrService(cfg, settingsRepo, titlesRepo, db)
	h := handler.NewArrHandler(arrSvc, titlesRepo, db)

	r := chi.NewRouter()
	r.Delete("/api/arr/title/{id}", httputil.WrapHandler(h.DeleteTitleArr))

	req := httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/arr/title/%d", movieID), nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, "/api/v3/movie/77?deleteFiles=true&addImportExclusion=true", deletedURI)

	after, err := titlesRepo.GetByID(movieID)
	require.NoError(t, err)
	assert.Nil(t, after.RadarrID)
	assert.Nil(t, after.DownloadedAt)
}

func TestArrHandler_DeleteTitleArr_Errors(t *testing.T) {
	cases := []struct {
		name           string
		pathID         string // overrides created title ID when non-empty
		titleType      model.TitleType
		noRadarrID     bool
		body           string
		radarrStatus   int
		radarrBody     string
		closeServer    bool
		unconfigured   bool
		expectedStatus int
		expectRadarr   bool
		errContains    string
		exactError     string
	}{
		{
			name:           "invalid ID param returns 400",
			pathID:         "notanumber",
			expectedStatus: http.StatusBadRequest,
			errContains:    "Invalid ID",
		},
		{
			name:           "missing title returns 404",
			pathID:         "99999",
			expectedStatus: http.StatusNotFound,
			errContains:    "not found",
		},
		{
			name:           "unsupported title type returns 400",
			titleType:      model.TitleType("anime"),
			expectedStatus: http.StatusBadRequest,
			errContains:    "movie and series",
		},
		{
			name:           "malformed JSON body returns 400",
			titleType:      model.TitleTypeMovie,
			body:           `{invalid`,
			expectedStatus: http.StatusBadRequest,
			errContains:    "Invalid JSON",
		},
		{
			name:           "truncated JSON body returns 400",
			titleType:      model.TitleTypeMovie,
			body:           `{"delete_files": `,
			expectedStatus: http.StatusBadRequest,
			errContains:    "Invalid JSON",
		},
		{
			name:           "wrong field type in JSON returns 400",
			titleType:      model.TitleTypeMovie,
			body:           `{"delete_files":"yes"}`,
			expectedStatus: http.StatusBadRequest,
			errContains:    "Invalid JSON",
		},
		{
			name:           "Radarr 500 error returns sanitized 500 and preserves DB",
			titleType:      model.TitleTypeMovie,
			radarrStatus:   http.StatusInternalServerError,
			radarrBody:     `{"message":"radarr error","path":"/nas/movies/secret"}`,
			expectedStatus: http.StatusInternalServerError,
			expectRadarr:   true,
			errContains:    "Failed to delete from Radarr",
			exactError:     "Failed to delete from Radarr",
		},
		{
			name:           "Radarr lookup failure returns sanitized 500 without leaking URL or upstream body",
			titleType:      model.TitleTypeMovie,
			noRadarrID:     true,
			radarrStatus:   http.StatusBadGateway,
			radarrBody:     `{"message":"radarr lookup failure","path":"/nas/movies/secret"}`,
			expectedStatus: http.StatusInternalServerError,
			expectRadarr:   true,
			errContains:    "Failed to delete from Radarr",
			exactError:     "Failed to delete from Radarr",
		},
		{
			name:           "Radarr network error returns sanitized 500 without leaking internal URL",
			titleType:      model.TitleTypeMovie,
			closeServer:    true,
			expectedStatus: http.StatusInternalServerError,
			errContains:    "Failed to delete from Radarr",
			exactError:     "Failed to delete from Radarr",
		},
		{
			name:           "unconfigured Radarr returns sanitized 500 and preserves DB",
			titleType:      model.TitleTypeMovie,
			unconfigured:   true,
			expectedStatus: http.StatusInternalServerError,
			errContains:    "Failed to delete from Radarr",
			exactError:     "Failed to delete from Radarr",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var radarrCalls int
			arrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				radarrCalls++
				status := tc.radarrStatus
				if status == 0 {
					status = http.StatusOK
				}
				body := tc.radarrBody
				if body == "" {
					body = `{"message":"radarr error"}`
				}
				w.WriteHeader(status)
				_, _ = w.Write([]byte(body))
			}))
			defer arrServer.Close()
			if tc.closeServer {
				arrServer.Close()
			}

			db := testutil.NewTestDB(t)
			titlesRepo := repository.NewTitleRepository(db)
			settingsRepo := repository.NewSettingRepository(db)

			var createdID int64
			arrID := int64(42)
			tmdbID := int64(9988)
			if tc.titleType != "" {
				title := &model.Title{
					Type:        tc.titleType,
					Year:        2024,
					Status:      model.TitleStatusCompleted,
					MatchStatus: model.MatchStatusConfirmed,
					TMDBID:      &tmdbID,
				}
				if tc.titleType == model.TitleTypeMovie {
					if !tc.noRadarrID {
						title.RadarrID = &arrID
					}
				} else {
					title.SonarrID = &arrID
				}
				createdID = testutil.CreateTitle(t, db, title, []model.TitleName{{Name: "Error Title", Language: "en", IsPrimary: true}})
				testutil.UpdateTitle(t, db, createdID, repository.TitleUpdate{SetDownloadedAt: true})
			}

			cfg := &config.Config{}
			if !tc.unconfigured {
				cfg.RadarrURL = arrServer.URL
				cfg.RadarrAPIKey = "radarr-key"
			}
			arrSvc := service.NewArrService(cfg, settingsRepo, titlesRepo, db)
			h := handler.NewArrHandler(arrSvc, titlesRepo, db)

			r := chi.NewRouter()
			r.Delete("/api/arr/title/{id}", httputil.WrapHandler(h.DeleteTitleArr))

			targetID := tc.pathID
			if targetID == "" {
				targetID = fmt.Sprintf("%d", createdID)
			}
			var bodyReader *strings.Reader
			if tc.body != "" {
				bodyReader = strings.NewReader(tc.body)
			}
			var req *http.Request
			if bodyReader != nil {
				req = httptest.NewRequest(http.MethodDelete, "/api/arr/title/"+targetID, bodyReader)
			} else {
				req = httptest.NewRequest(http.MethodDelete, "/api/arr/title/"+targetID, nil)
			}
			rr := httptest.NewRecorder()
			r.ServeHTTP(rr, req)

			assert.Equal(t, tc.expectedStatus, rr.Code)
			if tc.errContains != "" {
				assert.Contains(t, strings.ToLower(rr.Body.String()), strings.ToLower(tc.errContains))
			}
			if tc.exactError != "" {
				var errResp map[string]string
				require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &errResp))
				assert.Equal(t, map[string]string{"error": tc.exactError}, errResp)
				assert.NotContains(t, rr.Body.String(), arrServer.URL)
				assert.NotContains(t, rr.Body.String(), "/nas/movies/secret")
				assert.NotContains(t, rr.Body.String(), "radarr error")
				assert.NotContains(t, rr.Body.String(), "not configured")
			}
			if tc.expectRadarr {
				assert.Equal(t, 1, radarrCalls)
			} else {
				assert.Equal(t, 0, radarrCalls)
			}

			if createdID > 0 {
				after, err := titlesRepo.GetByID(createdID)
				require.NoError(t, err)
				assert.NotNil(t, after.DownloadedAt)
				if tc.titleType == model.TitleTypeMovie {
					if tc.noRadarrID {
						assert.Nil(t, after.RadarrID)
					} else {
						require.NotNil(t, after.RadarrID)
						assert.Equal(t, int64(42), *after.RadarrID)
					}
				} else {
					require.NotNil(t, after.SonarrID)
					assert.Equal(t, int64(42), *after.SonarrID)
				}
			}
		})
	}
}

func TestArrHandler_DeleteTitleArr_RouterScope(t *testing.T) {
	const testJWTSecret = "router-test-jwt-secret"

	cases := []struct {
		name           string
		authMode       string // "none", "bearer", "x_api_key", "cookie"
		scopes         []string
		expectedStatus int
		expectDeleted  bool
	}{
		{
			name:           "unauthenticated returns 401",
			authMode:       "none",
			expectedStatus: http.StatusUnauthorized,
			expectDeleted:  false,
		},
		{
			name:           "API key with arr:read only returns 403",
			authMode:       "bearer",
			scopes:         []string{model.ScopeArrRead, model.ScopeLibraryWrite},
			expectedStatus: http.StatusForbidden,
			expectDeleted:  false,
		},
		{
			name:           "API key with arr:write via Bearer succeeds",
			authMode:       "bearer",
			scopes:         []string{model.ScopeArrWrite},
			expectedStatus: http.StatusOK,
			expectDeleted:  true,
		},
		{
			name:           "API key with arr:write via X-Api-Key succeeds",
			authMode:       "x_api_key",
			scopes:         []string{model.ScopeArrWrite},
			expectedStatus: http.StatusOK,
			expectDeleted:  true,
		},
		{
			name:           "interactive session JWT cookie succeeds",
			authMode:       "cookie",
			expectedStatus: http.StatusOK,
			expectDeleted:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var deleteCalls int
			arrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodDelete && r.URL.Path == "/api/v3/movie/42" {
					deleteCalls++
					w.WriteHeader(http.StatusOK)
					return
				}
				http.NotFound(w, r)
			}))
			defer arrServer.Close()

			db := testutil.NewTestDB(t)
			t.Cleanup(func() { database.SetInvalidator(nil) })

			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)

			cfg := &config.Config{
				JWTSecret:    testJWTSecret,
				RadarrURL:    arrServer.URL,
				RadarrAPIKey: "radarr-key",
			}

			mux := router.New(ctx, cfg, db, db, embed.FS{}, nil, nil, nil)

			radarrID := int64(42)
			movieID := testutil.CreateTitle(t, db, &model.Title{
				Type:        model.TitleTypeMovie,
				Year:        2024,
				Status:      model.TitleStatusCompleted,
				MatchStatus: model.MatchStatusConfirmed,
				RadarrID:    &radarrID,
			}, []model.TitleName{{Name: "Scoped Movie", Language: "en", IsPrimary: true}})
			testutil.UpdateTitle(t, db, movieID, repository.TitleUpdate{SetDownloadedAt: true})

			req := httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/arr/title/%d", movieID), strings.NewReader(`{"add_import_exclusion":true}`))

			switch tc.authMode {
			case "bearer", "x_api_key":
				apiKeySvc := service.NewAPIKeyService(db, repository.NewAPIKeyRepository(db))
				_, rawToken, err := apiKeySvc.CreateKey(ctx, "Test Key", tc.scopes)
				require.NoError(t, err)
				if tc.authMode == "bearer" {
					req.Header.Set("Authorization", "Bearer "+rawToken)
				} else {
					req.Header.Set("X-Api-Key", rawToken)
				}
			case "cookie":
				token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"email": "admin@example.com"})
				signed, err := token.SignedString([]byte(testJWTSecret))
				require.NoError(t, err)
				req.AddCookie(&http.Cookie{Name: "token", Value: signed})
			}

			rr := httptest.NewRecorder()
			mux.ServeHTTP(rr, req)

			assert.Equal(t, tc.expectedStatus, rr.Code)

			titlesRepo := repository.NewTitleRepository(db)
			after, err := titlesRepo.GetByID(movieID)
			require.NoError(t, err)

			if tc.expectDeleted {
				assert.Equal(t, 1, deleteCalls)
				assert.Nil(t, after.RadarrID)
				assert.Nil(t, after.DownloadedAt)
			} else {
				assert.Equal(t, 0, deleteCalls)
				require.NotNil(t, after.RadarrID)
				assert.Equal(t, int64(42), *after.RadarrID)
				assert.NotNil(t, after.DownloadedAt)
				if tc.expectedStatus == http.StatusForbidden {
					assert.Contains(t, rr.Body.String(), "insufficient_scope")
					assert.Contains(t, rr.Body.String(), model.ScopeArrWrite)
				}
			}
		})
	}
}

func TestArrHandler_DeleteTitleArr_SeriesNominal(t *testing.T) {
	cases := []struct {
		name               string
		body               string
		nilBody            bool
		arrIgnored         bool
		preExistingDeleted bool
		expectedQuery      string
		expectDeletedAt    bool
	}{
		{
			name:            "nil body defaults deleteFiles and addImportListExclusion to true and sets sonarr_deleted_at",
			nilBody:         true,
			expectedQuery:   "/api/v3/series/88?deleteFiles=true&addImportListExclusion=true",
			expectDeletedAt: true,
		},
		{
			name:            "empty body defaults both flags to true and sets sonarr_deleted_at",
			body:            "",
			expectedQuery:   "/api/v3/series/88?deleteFiles=true&addImportListExclusion=true",
			expectDeletedAt: true,
		},
		{
			name:            "empty JSON object defaults both flags to true",
			body:            `{}`,
			expectedQuery:   "/api/v3/series/88?deleteFiles=true&addImportListExclusion=true",
			expectDeletedAt: true,
		},
		{
			name:               "explicit false flags clear sonarr_deleted_at and preserve arr_ignored",
			body:               `{"delete_files":false,"add_import_exclusion":false}`,
			arrIgnored:         true,
			preExistingDeleted: true,
			expectedQuery:      "/api/v3/series/88?deleteFiles=false&addImportListExclusion=false",
			expectDeletedAt:    false,
		},
		{
			name:               "partial payload keeps delete_files true default and clears sonarr_deleted_at when exclusion false",
			body:               `{"add_import_exclusion":false}`,
			preExistingDeleted: true,
			expectedQuery:      "/api/v3/series/88?deleteFiles=true&addImportListExclusion=false",
			expectDeletedAt:    false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var deletedURI string
			var deleteCalls int
			arrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodDelete && r.URL.Path == "/api/v3/series/88" {
					deleteCalls++
					deletedURI = r.URL.String()
					w.WriteHeader(http.StatusOK)
					return
				}
				http.NotFound(w, r)
			}))
			defer arrServer.Close()

			db := testutil.NewTestDB(t)
			titlesRepo := repository.NewTitleRepository(db)
			settingsRepo := repository.NewSettingRepository(db)
			watchEventRepo := repository.NewWatchEventRepository(db)

			sonarrID := int64(88)
			rating := 8
			notes := "Keep my notes"
			seriesID := testutil.CreateTitle(t, db, &model.Title{
				Type:        model.TitleTypeSeries,
				Year:        2024,
				Status:      model.TitleStatusWatching,
				MatchStatus: model.MatchStatusConfirmed,
				MyRating:    &rating,
				SonarrID:    &sonarrID,
				ArrIgnored:  tc.arrIgnored,
			}, []model.TitleName{{Name: "Delete Series Target", Language: "en", IsPrimary: true}})
			testutil.UpdateTitle(t, db, seriesID, repository.TitleUpdate{
				PersonalNotes:      &notes,
				SetDownloadedAt:    true,
				SetSonarrDeletedAt: tc.preExistingDeleted,
			})

			s1 := testutil.GetOrCreateSeason(t, db, seriesID, 1)
			ep1 := testutil.GetOrCreateEpisode(t, db, s1.ID, 1)
			ep2 := testutil.GetOrCreateEpisode(t, db, s1.ID, 2)
			require.NoError(t, database.WithTx(db, func(tx *sql.Tx) error {
				ew := repository.NewEpisodeWriter(tx)
				now := time.Now().UTC()
				if err := ew.MarkDownloaded(context.Background(), ep1.ID, now); err != nil {
					return err
				}
				if err := ew.MarkDownloaded(context.Background(), ep2.ID, now); err != nil {
					return err
				}
				_, err := repository.NewWatchEventWriter(tx).Create(context.Background(), &model.WatchEvent{
					TitleID:   seriesID,
					EpisodeID: &ep1.ID,
					Source:    model.WatchEventSourceManual,
				})
				return err
			}))

			cfg := &config.Config{
				SonarrURL:    arrServer.URL,
				SonarrAPIKey: "sonarr-key",
			}
			arrSvc := service.NewArrService(cfg, settingsRepo, titlesRepo, db)
			h := handler.NewArrHandler(arrSvc, titlesRepo, db)

			r := chi.NewRouter()
			r.Delete("/api/arr/title/{id}", httputil.WrapHandler(h.DeleteTitleArr))

			var req *http.Request
			if tc.nilBody {
				req = httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/arr/title/%d", seriesID), nil)
			} else {
				req = httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/arr/title/%d", seriesID), strings.NewReader(tc.body))
			}
			rr := httptest.NewRecorder()
			r.ServeHTTP(rr, req)

			assert.Equal(t, http.StatusOK, rr.Code)
			var res map[string]string
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &res))
			assert.Equal(t, "ok", res["status"])
			assert.Equal(t, 1, deleteCalls)
			assert.Equal(t, tc.expectedQuery, deletedURI)

			after, err := titlesRepo.GetByID(seriesID)
			require.NoError(t, err)
			assert.Nil(t, after.SonarrID)
			assert.Nil(t, after.DownloadedAt)
			if tc.expectDeletedAt {
				assert.NotNil(t, after.SonarrDeletedAt)
			} else {
				assert.Nil(t, after.SonarrDeletedAt)
			}
			assert.Equal(t, model.TitleStatusWatching, after.Status)
			require.NotNil(t, after.MyRating)
			assert.Equal(t, 8, *after.MyRating)
			require.NotNil(t, after.PersonalNotes)
			assert.Equal(t, "Keep my notes", *after.PersonalNotes)
			assert.Equal(t, tc.arrIgnored, after.ArrIgnored)

			require.Len(t, after.Seasons, 1)
			require.Len(t, after.Seasons[0].Episodes, 2)
			for _, ep := range after.Seasons[0].Episodes {
				assert.Nil(t, ep.DownloadedAt)
			}

			evCount, err := watchEventRepo.CountByTitleID(seriesID)
			require.NoError(t, err)
			assert.Equal(t, 1, evCount)
		})
	}
}

func TestArrHandler_DeleteTitleArr_SeriesFallbackTVDBLookup(t *testing.T) {
	var deletedURI string
	arrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v3/series" && r.URL.Query().Get("tvdbId") == "554433":
			_, _ = w.Write([]byte(`[{"id":66,"tvdbId":554433,"title":"Lookup Series"}]`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v3/series/66":
			deletedURI = r.URL.String()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer arrServer.Close()

	db := testutil.NewTestDB(t)
	titlesRepo := repository.NewTitleRepository(db)
	settingsRepo := repository.NewSettingRepository(db)

	tvdbID := int64(554433)
	seriesID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2024,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		TVDBID:      &tvdbID,
	}, []model.TitleName{{Name: "Lookup Series", Language: "en", IsPrimary: true}})
	testutil.UpdateTitle(t, db, seriesID, repository.TitleUpdate{SetDownloadedAt: true})
	s1 := testutil.GetOrCreateSeason(t, db, seriesID, 1)
	ep1 := testutil.GetOrCreateEpisode(t, db, s1.ID, 1)
	require.NoError(t, database.WithTx(db, func(tx *sql.Tx) error {
		return repository.NewEpisodeWriter(tx).MarkDownloaded(context.Background(), ep1.ID, time.Now().UTC())
	}))

	cfg := &config.Config{
		SonarrURL:    arrServer.URL,
		SonarrAPIKey: "sonarr-key",
	}
	arrSvc := service.NewArrService(cfg, settingsRepo, titlesRepo, db)
	h := handler.NewArrHandler(arrSvc, titlesRepo, db)

	r := chi.NewRouter()
	r.Delete("/api/arr/title/{id}", httputil.WrapHandler(h.DeleteTitleArr))

	req := httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/arr/title/%d", seriesID), nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, "/api/v3/series/66?deleteFiles=true&addImportListExclusion=true", deletedURI)

	after, err := titlesRepo.GetByID(seriesID)
	require.NoError(t, err)
	assert.Nil(t, after.SonarrID)
	assert.Nil(t, after.DownloadedAt)
	assert.NotNil(t, after.SonarrDeletedAt)
	require.Len(t, after.Seasons, 1)
	require.Len(t, after.Seasons[0].Episodes, 1)
	assert.Nil(t, after.Seasons[0].Episodes[0].DownloadedAt)
}

func TestArrHandler_DeleteTitleArr_SeriesErrors(t *testing.T) {
	cases := []struct {
		name         string
		noSonarrID   bool
		sonarrStatus int
		sonarrBody   string
		closeServer  bool
		unconfigured bool
	}{
		{
			name:         "Sonarr 500 error returns sanitized 500 and preserves DB",
			sonarrStatus: http.StatusInternalServerError,
			sonarrBody:   `{"message":"sonarr error","path":"/nas/tv/secret","apiKey":"sonarr-secret-key"}`,
		},
		{
			name:         "Sonarr lookup failure returns sanitized 500 without leaking URL or upstream body",
			noSonarrID:   true,
			sonarrStatus: http.StatusBadGateway,
			sonarrBody:   `{"message":"sonarr lookup failure","path":"/nas/tv/secret"}`,
		},
		{
			name:        "Sonarr network error returns sanitized 500 without leaking internal URL",
			closeServer: true,
		},
		{
			name:         "unconfigured Sonarr returns sanitized 500 and preserves DB",
			unconfigured: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			arrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				status := tc.sonarrStatus
				if status == 0 {
					status = http.StatusOK
				}
				body := tc.sonarrBody
				if body == "" {
					body = `{"message":"sonarr error"}`
				}
				w.WriteHeader(status)
				_, _ = w.Write([]byte(body))
			}))
			defer arrServer.Close()
			if tc.closeServer {
				arrServer.Close()
			}

			db := testutil.NewTestDB(t)
			titlesRepo := repository.NewTitleRepository(db)
			settingsRepo := repository.NewSettingRepository(db)

			sonarrID := int64(88)
			tvdbID := int64(554433)
			title := &model.Title{
				Type:        model.TitleTypeSeries,
				Year:        2024,
				Status:      model.TitleStatusWatching,
				MatchStatus: model.MatchStatusConfirmed,
				TVDBID:      &tvdbID,
			}
			if !tc.noSonarrID {
				title.SonarrID = &sonarrID
			}
			seriesID := testutil.CreateTitle(t, db, title, []model.TitleName{{Name: "Err Series", Language: "en", IsPrimary: true}})
			testutil.UpdateTitle(t, db, seriesID, repository.TitleUpdate{SetDownloadedAt: true})
			s1 := testutil.GetOrCreateSeason(t, db, seriesID, 1)
			ep1 := testutil.GetOrCreateEpisode(t, db, s1.ID, 1)
			require.NoError(t, database.WithTx(db, func(tx *sql.Tx) error {
				return repository.NewEpisodeWriter(tx).MarkDownloaded(context.Background(), ep1.ID, time.Now().UTC())
			}))

			cfg := &config.Config{}
			if !tc.unconfigured {
				cfg.SonarrURL = arrServer.URL
				cfg.SonarrAPIKey = "sonarr-secret-key"
			}
			arrSvc := service.NewArrService(cfg, settingsRepo, titlesRepo, db)
			h := handler.NewArrHandler(arrSvc, titlesRepo, db)

			r := chi.NewRouter()
			r.Delete("/api/arr/title/{id}", httputil.WrapHandler(h.DeleteTitleArr))

			req := httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/arr/title/%d", seriesID), nil)
			rr := httptest.NewRecorder()
			r.ServeHTTP(rr, req)

			assert.Equal(t, http.StatusInternalServerError, rr.Code)
			var errResp map[string]string
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &errResp))
			assert.Equal(t, map[string]string{"error": "Failed to delete from Sonarr"}, errResp)
			assert.NotContains(t, rr.Body.String(), arrServer.URL)
			assert.NotContains(t, rr.Body.String(), "/nas/tv/secret")
			assert.NotContains(t, rr.Body.String(), "sonarr-secret-key")
			assert.NotContains(t, rr.Body.String(), "sonarr error")
			assert.NotContains(t, rr.Body.String(), "not configured")

			after, err := titlesRepo.GetByID(seriesID)
			require.NoError(t, err)
			assert.NotNil(t, after.DownloadedAt)
			assert.Nil(t, after.SonarrDeletedAt)
			if tc.noSonarrID {
				assert.Nil(t, after.SonarrID)
			} else {
				require.NotNil(t, after.SonarrID)
				assert.Equal(t, int64(88), *after.SonarrID)
			}
			require.Len(t, after.Seasons, 1)
			require.Len(t, after.Seasons[0].Episodes, 1)
			assert.NotNil(t, after.Seasons[0].Episodes[0].DownloadedAt)
		})
	}
}

func TestArrHandler_DeleteTitleArr_SeriesRouterScope(t *testing.T) {
	const testJWTSecret = "router-test-jwt-secret"

	cases := []struct {
		name           string
		authMode       string
		scopes         []string
		expectedStatus int
		expectDeleted  bool
	}{
		{
			name:           "unauthenticated returns 401",
			authMode:       "none",
			expectedStatus: http.StatusUnauthorized,
			expectDeleted:  false,
		},
		{
			name:           "API key with arr:read only returns 403",
			authMode:       "bearer",
			scopes:         []string{model.ScopeArrRead, model.ScopeLibraryWrite},
			expectedStatus: http.StatusForbidden,
			expectDeleted:  false,
		},
		{
			name:           "API key with arr:write succeeds",
			authMode:       "bearer",
			scopes:         []string{model.ScopeArrWrite},
			expectedStatus: http.StatusOK,
			expectDeleted:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var deleteCalls int
			arrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodDelete && r.URL.Path == "/api/v3/series/88" {
					deleteCalls++
					w.WriteHeader(http.StatusOK)
					return
				}
				http.NotFound(w, r)
			}))
			defer arrServer.Close()

			db := testutil.NewTestDB(t)
			t.Cleanup(func() { database.SetInvalidator(nil) })

			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)

			cfg := &config.Config{
				JWTSecret:    testJWTSecret,
				SonarrURL:    arrServer.URL,
				SonarrAPIKey: "sonarr-key",
			}

			mux := router.New(ctx, cfg, db, db, embed.FS{}, nil, nil, nil)

			sonarrID := int64(88)
			seriesID := testutil.CreateTitle(t, db, &model.Title{
				Type:        model.TitleTypeSeries,
				Year:        2024,
				Status:      model.TitleStatusWatching,
				MatchStatus: model.MatchStatusConfirmed,
				SonarrID:    &sonarrID,
			}, []model.TitleName{{Name: "Scoped Series", Language: "en", IsPrimary: true}})
			testutil.UpdateTitle(t, db, seriesID, repository.TitleUpdate{SetDownloadedAt: true})

			req := httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/arr/title/%d", seriesID), strings.NewReader(`{"add_import_exclusion":true}`))
			if tc.authMode == "bearer" {
				apiKeySvc := service.NewAPIKeyService(db, repository.NewAPIKeyRepository(db))
				_, rawToken, err := apiKeySvc.CreateKey(ctx, "Test Key", tc.scopes)
				require.NoError(t, err)
				req.Header.Set("Authorization", "Bearer "+rawToken)
			}

			rr := httptest.NewRecorder()
			mux.ServeHTTP(rr, req)

			assert.Equal(t, tc.expectedStatus, rr.Code)

			after, err := repository.NewTitleRepository(db).GetByID(seriesID)
			require.NoError(t, err)
			if tc.expectDeleted {
				assert.Equal(t, 1, deleteCalls)
				assert.Nil(t, after.SonarrID)
				assert.Nil(t, after.DownloadedAt)
				assert.NotNil(t, after.SonarrDeletedAt)
			} else {
				assert.Equal(t, 0, deleteCalls)
				require.NotNil(t, after.SonarrID)
				assert.Equal(t, int64(88), *after.SonarrID)
				assert.NotNil(t, after.DownloadedAt)
			}
		})
	}
}

func TestArrHandler_UpdateSeasonMonitoring(t *testing.T) {
	t.Run("nominal: toggles season 1 and season 0 Specials and returns updated ArrTitleDetails", func(t *testing.T) {
		season0Monitored := false
		season1Monitored := true

		arrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodGet && r.URL.Path == "/api/v3/series/88" {
				_, _ = fmt.Fprintf(w, `{
					"id": 88,
					"title": "Season Toggle Show",
					"titleSlug": "season-toggle-show",
					"status": "continuing",
					"monitored": true,
					"qualityProfileId": 3,
					"rootFolderPath": "/tv",
					"statistics": {"episodeFileCount": 4, "totalEpisodeCount": 12, "sizeOnDisk": 5000000},
					"seasons": [
						{"seasonNumber": 0, "monitored": %t, "statistics": {"episodeFileCount": 0, "totalEpisodeCount": 2, "sizeOnDisk": 0}},
						{"seasonNumber": 1, "monitored": %t, "statistics": {"episodeFileCount": 4, "totalEpisodeCount": 10, "sizeOnDisk": 5000000}}
					]
				}`, season0Monitored, season1Monitored)
				return
			}
			if r.Method == http.MethodPut && r.URL.Path == "/api/v3/series" {
				var payload map[string]interface{}
				require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
				seasons, _ := payload["seasons"].([]interface{})
				for _, s := range seasons {
					sm, _ := s.(map[string]interface{})
					switch int(sm["seasonNumber"].(float64)) {
					case 0:
						season0Monitored, _ = sm["monitored"].(bool)
					case 1:
						season1Monitored, _ = sm["monitored"].(bool)
					}
				}
				encoded, err := json.Marshal(payload)
				require.NoError(t, err)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(encoded)
				return
			}
			http.NotFound(w, r)
		}))
		defer arrServer.Close()

		db := testutil.NewTestDB(t)
		titlesRepo := repository.NewTitleRepository(db)
		settingsRepo := repository.NewSettingRepository(db)

		sonarrID := int64(88)
		seriesID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2024,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			SonarrID:    &sonarrID,
		}, []model.TitleName{{Name: "Season Toggle Show", Language: "en", IsPrimary: true}})

		arrSvc := service.NewArrService(&config.Config{SonarrURL: arrServer.URL, SonarrAPIKey: "sonarr-key"}, settingsRepo, titlesRepo, db)
		h := handler.NewArrHandler(arrSvc, titlesRepo, db)

		r := chi.NewRouter()
		r.Put("/api/arr/title/{id}/seasons/{seasonNumber}", httputil.WrapHandler(h.UpdateSeasonMonitoring))

		// Toggle Season 1 to false
		req1 := httptest.NewRequest(http.MethodPut, fmt.Sprintf("/api/arr/title/%d/seasons/1", seriesID), strings.NewReader(`{"monitored":false}`))
		rr1 := httptest.NewRecorder()
		r.ServeHTTP(rr1, req1)

		assert.Equal(t, http.StatusOK, rr1.Code)
		var details1 service.ArrTitleDetails
		require.NoError(t, json.Unmarshal(rr1.Body.Bytes(), &details1))
		assert.Equal(t, "sonarr", details1.App)
		assert.True(t, details1.Exists)
		assert.Equal(t, "continuing", details1.Status)
		assert.Equal(t, 4, details1.EpisodeFileCount)
		assert.Equal(t, 12, details1.TotalEpisodeCount)
		require.Len(t, details1.Seasons, 2)
		assert.Equal(t, 0, details1.Seasons[0].SeasonNumber)
		assert.False(t, details1.Seasons[0].Monitored)
		assert.Equal(t, 1, details1.Seasons[1].SeasonNumber)
		assert.False(t, details1.Seasons[1].Monitored)

		// Toggle Season 0 (Specials) to true
		req0 := httptest.NewRequest(http.MethodPut, fmt.Sprintf("/api/arr/title/%d/seasons/0", seriesID), strings.NewReader(`{"monitored":true}`))
		rr0 := httptest.NewRecorder()
		r.ServeHTTP(rr0, req0)

		assert.Equal(t, http.StatusOK, rr0.Code)
		var details0 service.ArrTitleDetails
		require.NoError(t, json.Unmarshal(rr0.Body.Bytes(), &details0))
		require.Len(t, details0.Seasons, 2)
		assert.True(t, details0.Seasons[0].Monitored)
		assert.False(t, details0.Seasons[1].Monitored)
	})

	t.Run("boundary and errors: validation, 404 mapping, and sanitized 500", func(t *testing.T) {
		cases := []struct {
			name           string
			pathID         string
			seasonParam    string
			body           string
			nilBody        bool
			titleType      model.TitleType
			noSonarrID     bool
			sonarrStatus   int
			sonarrBody     string
			closeServer    bool
			unconfigured   bool
			expectedStatus int
			exactError     string
		}{
			{
				name:           "invalid title ID returns 400",
				pathID:         "abc",
				seasonParam:    "1",
				body:           `{"monitored":true}`,
				expectedStatus: http.StatusBadRequest,
			},
			{
				name:           "non-numeric seasonNumber returns 400",
				seasonParam:    "abc",
				body:           `{"monitored":true}`,
				titleType:      model.TitleTypeSeries,
				expectedStatus: http.StatusBadRequest,
			},
			{
				name:           "negative seasonNumber returns 400",
				seasonParam:    "-1",
				body:           `{"monitored":true}`,
				titleType:      model.TitleTypeSeries,
				expectedStatus: http.StatusBadRequest,
			},
			{
				name:           "float seasonNumber returns 400",
				seasonParam:    "1.5",
				body:           `{"monitored":true}`,
				titleType:      model.TitleTypeSeries,
				expectedStatus: http.StatusBadRequest,
			},
			{
				name:           "empty body returns 400",
				seasonParam:    "1",
				nilBody:        true,
				titleType:      model.TitleTypeSeries,
				expectedStatus: http.StatusBadRequest,
			},
			{
				name:           "missing monitored field returns 400",
				seasonParam:    "1",
				body:           `{}`,
				titleType:      model.TitleTypeSeries,
				expectedStatus: http.StatusBadRequest,
			},
			{
				name:           "null monitored field returns 400",
				seasonParam:    "1",
				body:           `{"monitored":null}`,
				titleType:      model.TitleTypeSeries,
				expectedStatus: http.StatusBadRequest,
			},
			{
				name:           "wrong monitored type returns 400",
				seasonParam:    "1",
				body:           `{"monitored":"true"}`,
				titleType:      model.TitleTypeSeries,
				expectedStatus: http.StatusBadRequest,
			},
			{
				name:           "malformed JSON returns 400",
				seasonParam:    "1",
				body:           `{invalid`,
				titleType:      model.TitleTypeSeries,
				expectedStatus: http.StatusBadRequest,
			},
			{
				name:           "missing title returns 404",
				pathID:         "99999",
				seasonParam:    "1",
				body:           `{"monitored":true}`,
				expectedStatus: http.StatusNotFound,
			},
			{
				name:           "movie title returns 400",
				seasonParam:    "1",
				body:           `{"monitored":true}`,
				titleType:      model.TitleTypeMovie,
				expectedStatus: http.StatusBadRequest,
			},
			{
				name:           "series missing in Sonarr returns 404",
				seasonParam:    "1",
				body:           `{"monitored":true}`,
				titleType:      model.TitleTypeSeries,
				noSonarrID:     true,
				expectedStatus: http.StatusNotFound,
			},
			{
				name:           "season missing in Sonarr returns 404",
				seasonParam:    "99",
				body:           `{"monitored":true}`,
				titleType:      model.TitleTypeSeries,
				expectedStatus: http.StatusNotFound,
			},
			{
				name:           "Sonarr PUT 500 returns sanitized 500 without leaking secrets",
				seasonParam:    "1",
				body:           `{"monitored":false}`,
				titleType:      model.TitleTypeSeries,
				sonarrStatus:   http.StatusInternalServerError,
				sonarrBody:     `{"message":"sonarr boom","path":"/nas/tv/secret","apiKey":"sonarr-secret-key"}`,
				expectedStatus: http.StatusInternalServerError,
				exactError:     "Failed to update season monitoring in Sonarr",
			},
			{
				name:           "Sonarr network error returns sanitized 500",
				seasonParam:    "1",
				body:           `{"monitored":false}`,
				titleType:      model.TitleTypeSeries,
				closeServer:    true,
				expectedStatus: http.StatusInternalServerError,
				exactError:     "Failed to update season monitoring in Sonarr",
			},
			{
				name:           "unconfigured Sonarr returns sanitized 500",
				seasonParam:    "1",
				body:           `{"monitored":false}`,
				titleType:      model.TitleTypeSeries,
				unconfigured:   true,
				expectedStatus: http.StatusInternalServerError,
				exactError:     "Failed to update season monitoring in Sonarr",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				arrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					if r.Method == http.MethodGet && r.URL.Path == "/api/v3/series/88" {
						_, _ = w.Write([]byte(`{"id":88,"seasons":[{"seasonNumber":1,"monitored":true}]}`))
						return
					}
					if r.Method == http.MethodPut && r.URL.Path == "/api/v3/series" {
						status := tc.sonarrStatus
						if status == 0 {
							status = http.StatusOK
						}
						w.WriteHeader(status)
						_, _ = w.Write([]byte(tc.sonarrBody))
						return
					}
					http.NotFound(w, r)
				}))
				defer arrServer.Close()
				if tc.closeServer {
					arrServer.Close()
				}

				db := testutil.NewTestDB(t)
				titlesRepo := repository.NewTitleRepository(db)
				settingsRepo := repository.NewSettingRepository(db)

				var createdID int64
				sonarrID := int64(88)
				if tc.titleType != "" {
					title := &model.Title{
						Type:        tc.titleType,
						Year:        2024,
						Status:      model.TitleStatusWatching,
						MatchStatus: model.MatchStatusConfirmed,
					}
					if tc.titleType == model.TitleTypeSeries && !tc.noSonarrID {
						title.SonarrID = &sonarrID
					}
					createdID = testutil.CreateTitle(t, db, title, []model.TitleName{{Name: "Season Err Show", Language: "en", IsPrimary: true}})
				}

				cfg := &config.Config{}
				if !tc.unconfigured {
					cfg.SonarrURL = arrServer.URL
					cfg.SonarrAPIKey = "sonarr-secret-key"
				}
				arrSvc := service.NewArrService(cfg, settingsRepo, titlesRepo, db)
				h := handler.NewArrHandler(arrSvc, titlesRepo, db)

				r := chi.NewRouter()
				r.Put("/api/arr/title/{id}/seasons/{seasonNumber}", httputil.WrapHandler(h.UpdateSeasonMonitoring))

				targetID := tc.pathID
				if targetID == "" {
					targetID = fmt.Sprintf("%d", createdID)
				}
				var req *http.Request
				if tc.nilBody {
					req = httptest.NewRequest(http.MethodPut, fmt.Sprintf("/api/arr/title/%s/seasons/%s", targetID, tc.seasonParam), nil)
				} else {
					req = httptest.NewRequest(http.MethodPut, fmt.Sprintf("/api/arr/title/%s/seasons/%s", targetID, tc.seasonParam), strings.NewReader(tc.body))
				}
				rr := httptest.NewRecorder()
				r.ServeHTTP(rr, req)

				assert.Equal(t, tc.expectedStatus, rr.Code)
				if tc.exactError != "" {
					var errResp map[string]string
					require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &errResp))
					assert.Equal(t, map[string]string{"error": tc.exactError}, errResp)
					assert.NotContains(t, rr.Body.String(), arrServer.URL)
					assert.NotContains(t, rr.Body.String(), "/nas/tv/secret")
					assert.NotContains(t, rr.Body.String(), "sonarr-secret-key")
					assert.NotContains(t, rr.Body.String(), "sonarr boom")
				}
			})
		}

		t.Run("missing dependencies returns 500", func(t *testing.T) {
			h := handler.NewArrHandler(nil, nil, nil)
			r := chi.NewRouter()
			r.Put("/api/arr/title/{id}/seasons/{seasonNumber}", httputil.WrapHandler(h.UpdateSeasonMonitoring))
			req := httptest.NewRequest(http.MethodPut, "/api/arr/title/1/seasons/1", strings.NewReader(`{"monitored":true}`))
			rr := httptest.NewRecorder()
			r.ServeHTTP(rr, req)
			assert.Equal(t, http.StatusInternalServerError, rr.Code)
		})
	})

	t.Run("router scope enforcement: requires arr:write", func(t *testing.T) {
		const testJWTSecret = "router-test-jwt-secret"

		cases := []struct {
			name           string
			authMode       string
			scopes         []string
			expectedStatus int
			expectUpdated  bool
		}{
			{
				name:           "unauthenticated returns 401",
				authMode:       "none",
				expectedStatus: http.StatusUnauthorized,
			},
			{
				name:           "arr:read only returns 403",
				authMode:       "bearer",
				scopes:         []string{model.ScopeArrRead, model.ScopeLibraryWrite},
				expectedStatus: http.StatusForbidden,
			},
			{
				name:           "arr:write via Bearer succeeds",
				authMode:       "bearer",
				scopes:         []string{model.ScopeArrWrite},
				expectedStatus: http.StatusOK,
				expectUpdated:  true,
			},
			{
				name:           "arr:write via X-Api-Key succeeds",
				authMode:       "x_api_key",
				scopes:         []string{model.ScopeArrWrite},
				expectedStatus: http.StatusOK,
				expectUpdated:  true,
			},
			{
				name:           "interactive JWT cookie succeeds",
				authMode:       "cookie",
				expectedStatus: http.StatusOK,
				expectUpdated:  true,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var putCalls int
				arrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					if r.Method == http.MethodGet && r.URL.Path == "/api/v3/series/88" {
						_, _ = w.Write([]byte(`{"id":88,"seasons":[{"seasonNumber":1,"monitored":true}]}`))
						return
					}
					if r.Method == http.MethodPut && r.URL.Path == "/api/v3/series" {
						putCalls++
						body := `{"id":88,"seasons":[{"seasonNumber":1,"monitored":false}]}`
						w.WriteHeader(http.StatusOK)
						_, _ = w.Write([]byte(body))
						return
					}
					http.NotFound(w, r)
				}))
				defer arrServer.Close()

				db := testutil.NewTestDB(t)
				t.Cleanup(func() { database.SetInvalidator(nil) })

				ctx, cancel := context.WithCancel(context.Background())
				t.Cleanup(cancel)

				cfg := &config.Config{
					JWTSecret:    testJWTSecret,
					SonarrURL:    arrServer.URL,
					SonarrAPIKey: "sonarr-key",
				}
				mux := router.New(ctx, cfg, db, db, embed.FS{}, nil, nil, nil)

				sonarrID := int64(88)
				seriesID := testutil.CreateTitle(t, db, &model.Title{
					Type:        model.TitleTypeSeries,
					Year:        2024,
					Status:      model.TitleStatusWatching,
					MatchStatus: model.MatchStatusConfirmed,
					SonarrID:    &sonarrID,
				}, []model.TitleName{{Name: "Scoped Season Show", Language: "en", IsPrimary: true}})

				req := httptest.NewRequest(http.MethodPut, fmt.Sprintf("/api/arr/title/%d/seasons/1", seriesID), strings.NewReader(`{"monitored":false}`))
				switch tc.authMode {
				case "bearer", "x_api_key":
					apiKeySvc := service.NewAPIKeyService(db, repository.NewAPIKeyRepository(db))
					_, rawToken, err := apiKeySvc.CreateKey(ctx, "Test Key", tc.scopes)
					require.NoError(t, err)
					if tc.authMode == "bearer" {
						req.Header.Set("Authorization", "Bearer "+rawToken)
					} else {
						req.Header.Set("X-Api-Key", rawToken)
					}
				case "cookie":
					token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"email": "admin@example.com"})
					signed, err := token.SignedString([]byte(testJWTSecret))
					require.NoError(t, err)
					req.AddCookie(&http.Cookie{Name: "token", Value: signed})
				}

				rr := httptest.NewRecorder()
				mux.ServeHTTP(rr, req)

				assert.Equal(t, tc.expectedStatus, rr.Code)
				if tc.expectUpdated {
					assert.Equal(t, 1, putCalls)
					var details service.ArrTitleDetails
					require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &details))
					require.Len(t, details.Seasons, 1)
					assert.False(t, details.Seasons[0].Monitored)
				} else {
					assert.Equal(t, 0, putCalls)
					if tc.expectedStatus == http.StatusForbidden {
						assert.Contains(t, rr.Body.String(), "insufficient_scope")
						assert.Contains(t, rr.Body.String(), model.ScopeArrWrite)
					}
				}
			})
		}
	})
}

func TestArrHandler_SearchTitleArr(t *testing.T) {
	t.Run("nominal: triggers MoviesSearch and SeriesSearch without mutating DB or Arr options", func(t *testing.T) {
		var commands []map[string]interface{}
		var putCalled bool
		arrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodPut {
				putCalled = true
			}
			if r.Method == http.MethodPost && r.URL.Path == "/api/v3/command" {
				var cmd map[string]interface{}
				require.NoError(t, json.NewDecoder(r.Body).Decode(&cmd))
				commands = append(commands, cmd)
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{"id":1}`))
				return
			}
			if r.Method == http.MethodGet && r.URL.Path == "/api/v3/series" && r.URL.Query().Get("tvdbId") == "7777" {
				_, _ = w.Write([]byte(`[{"id":99}]`))
				return
			}
			http.NotFound(w, r)
		}))
		defer arrServer.Close()

		db := testutil.NewTestDB(t)
		titlesRepo := repository.NewTitleRepository(db)
		settingsRepo := repository.NewSettingRepository(db)

		radarrID := int64(42)
		movieID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2024,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
			RadarrID:    &radarrID,
		}, []model.TitleName{{Name: "Search Movie", Language: "en", IsPrimary: true}})

		tvdbID := int64(7777)
		seriesID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2024,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			TVDBID:      &tvdbID,
		}, []model.TitleName{{Name: "Search Series", Language: "en", IsPrimary: true}})

		arrSvc := service.NewArrService(&config.Config{
			RadarrURL:    arrServer.URL,
			RadarrAPIKey: "r-key",
			SonarrURL:    arrServer.URL,
			SonarrAPIKey: "s-key",
		}, settingsRepo, titlesRepo, db)
		h := handler.NewArrHandler(arrSvc, titlesRepo, db)

		r := chi.NewRouter()
		r.Post("/api/arr/title/{id}/search", httputil.WrapHandler(h.SearchTitleArr))

		for _, id := range []int64{movieID, seriesID} {
			req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/arr/title/%d/search", id), nil)
			rr := httptest.NewRecorder()
			r.ServeHTTP(rr, req)
			assert.Equal(t, http.StatusOK, rr.Code)
			var res map[string]string
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &res))
			assert.Equal(t, "ok", res["status"])
		}

		assert.False(t, putCalled)
		require.Len(t, commands, 2)
		assert.Equal(t, "MoviesSearch", commands[0]["name"])
		assert.Equal(t, []interface{}{float64(42)}, commands[0]["movieIds"])
		assert.Equal(t, "SeriesSearch", commands[1]["name"])
		assert.Equal(t, float64(99), commands[1]["seriesId"])

		afterSeries, err := titlesRepo.GetByID(seriesID)
		require.NoError(t, err)
		assert.Nil(t, afterSeries.SonarrID)
	})

	t.Run("boundary and errors: invalid id, missing title, unlinked entry, unsupported type, and sanitized 500", func(t *testing.T) {
		cases := []struct {
			name           string
			pathID         string
			titleType      model.TitleType
			noArrID        bool
			arrStatus      int
			arrBody        string
			closeServer    bool
			unconfigured   bool
			expectedStatus int
			exactError     string
		}{
			{
				name:           "invalid ID returns 400",
				pathID:         "notanumber",
				expectedStatus: http.StatusBadRequest,
			},
			{
				name:           "missing title returns 404",
				pathID:         "99999",
				expectedStatus: http.StatusNotFound,
			},
			{
				name:           "unsupported title type returns 400",
				titleType:      model.TitleType("anime"),
				expectedStatus: http.StatusBadRequest,
			},
			{
				name:           "unlinked title without Arr or external ID returns 404",
				titleType:      model.TitleTypeSeries,
				noArrID:        true,
				expectedStatus: http.StatusNotFound,
			},
			{
				name:           "Arr command 500 returns sanitized 500 without leaking secrets",
				titleType:      model.TitleTypeSeries,
				arrStatus:      http.StatusInternalServerError,
				arrBody:        `{"message":"command boom","path":"/nas/tv/secret","apiKey":"arr-secret-key"}`,
				expectedStatus: http.StatusInternalServerError,
				exactError:     "Failed to trigger Arr search",
			},
			{
				name:           "Arr network error returns sanitized 500",
				titleType:      model.TitleTypeMovie,
				closeServer:    true,
				expectedStatus: http.StatusInternalServerError,
				exactError:     "Failed to trigger Arr search",
			},
			{
				name:           "unconfigured Arr returns sanitized 500",
				titleType:      model.TitleTypeSeries,
				unconfigured:   true,
				expectedStatus: http.StatusInternalServerError,
				exactError:     "Failed to trigger Arr search",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				arrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodPost && r.URL.Path == "/api/v3/command" {
						status := tc.arrStatus
						if status == 0 {
							status = http.StatusCreated
						}
						w.WriteHeader(status)
						_, _ = w.Write([]byte(tc.arrBody))
						return
					}
					http.NotFound(w, r)
				}))
				defer arrServer.Close()
				if tc.closeServer {
					arrServer.Close()
				}

				db := testutil.NewTestDB(t)
				titlesRepo := repository.NewTitleRepository(db)
				settingsRepo := repository.NewSettingRepository(db)

				var createdID int64
				arrID := int64(88)
				if tc.titleType != "" {
					title := &model.Title{
						Type:        tc.titleType,
						Year:        2024,
						Status:      model.TitleStatusWatching,
						MatchStatus: model.MatchStatusConfirmed,
					}
					if !tc.noArrID {
						if tc.titleType == model.TitleTypeMovie {
							title.RadarrID = &arrID
						} else {
							title.SonarrID = &arrID
						}
					}
					createdID = testutil.CreateTitle(t, db, title, []model.TitleName{{Name: "Search Err Title", Language: "en", IsPrimary: true}})
				}

				cfg := &config.Config{}
				if !tc.unconfigured {
					cfg.RadarrURL = arrServer.URL
					cfg.RadarrAPIKey = "arr-secret-key"
					cfg.SonarrURL = arrServer.URL
					cfg.SonarrAPIKey = "arr-secret-key"
				}
				arrSvc := service.NewArrService(cfg, settingsRepo, titlesRepo, db)
				h := handler.NewArrHandler(arrSvc, titlesRepo, db)

				r := chi.NewRouter()
				r.Post("/api/arr/title/{id}/search", httputil.WrapHandler(h.SearchTitleArr))

				targetID := tc.pathID
				if targetID == "" {
					targetID = fmt.Sprintf("%d", createdID)
				}
				req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/arr/title/%s/search", targetID), nil)
				rr := httptest.NewRecorder()
				r.ServeHTTP(rr, req)

				assert.Equal(t, tc.expectedStatus, rr.Code)
				if tc.exactError != "" {
					var errResp map[string]string
					require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &errResp))
					assert.Equal(t, map[string]string{"error": tc.exactError}, errResp)
					assert.NotContains(t, rr.Body.String(), arrServer.URL)
					assert.NotContains(t, rr.Body.String(), "/nas/tv/secret")
					assert.NotContains(t, rr.Body.String(), "arr-secret-key")
					assert.NotContains(t, rr.Body.String(), "command boom")
				}
			})
		}

		t.Run("missing dependencies returns 500", func(t *testing.T) {
			h := handler.NewArrHandler(nil, nil, nil)
			r := chi.NewRouter()
			r.Post("/api/arr/title/{id}/search", httputil.WrapHandler(h.SearchTitleArr))
			req := httptest.NewRequest(http.MethodPost, "/api/arr/title/1/search", nil)
			rr := httptest.NewRecorder()
			r.ServeHTTP(rr, req)
			assert.Equal(t, http.StatusInternalServerError, rr.Code)
		})
	})

	t.Run("router scope enforcement: requires arr:write", func(t *testing.T) {
		const testJWTSecret = "router-test-jwt-secret"

		cases := []struct {
			name           string
			authMode       string
			scopes         []string
			expectedStatus int
			expectSearched bool
		}{
			{
				name:           "unauthenticated returns 401",
				authMode:       "none",
				expectedStatus: http.StatusUnauthorized,
			},
			{
				name:           "arr:read only returns 403",
				authMode:       "bearer",
				scopes:         []string{model.ScopeArrRead, model.ScopeLibraryWrite},
				expectedStatus: http.StatusForbidden,
			},
			{
				name:           "arr:write via Bearer succeeds",
				authMode:       "bearer",
				scopes:         []string{model.ScopeArrWrite},
				expectedStatus: http.StatusOK,
				expectSearched: true,
			},
			{
				name:           "arr:write via X-Api-Key succeeds",
				authMode:       "x_api_key",
				scopes:         []string{model.ScopeArrWrite},
				expectedStatus: http.StatusOK,
				expectSearched: true,
			},
			{
				name:           "interactive JWT cookie succeeds",
				authMode:       "cookie",
				expectedStatus: http.StatusOK,
				expectSearched: true,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var commandCalls int
				arrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodPost && r.URL.Path == "/api/v3/command" {
						commandCalls++
						w.WriteHeader(http.StatusCreated)
						_, _ = w.Write([]byte(`{"id":1}`))
						return
					}
					http.NotFound(w, r)
				}))
				defer arrServer.Close()

				db := testutil.NewTestDB(t)
				t.Cleanup(func() { database.SetInvalidator(nil) })

				ctx, cancel := context.WithCancel(context.Background())
				t.Cleanup(cancel)

				cfg := &config.Config{
					JWTSecret:    testJWTSecret,
					SonarrURL:    arrServer.URL,
					SonarrAPIKey: "sonarr-key",
				}
				mux := router.New(ctx, cfg, db, db, embed.FS{}, nil, nil, nil)

				sonarrID := int64(88)
				seriesID := testutil.CreateTitle(t, db, &model.Title{
					Type:        model.TitleTypeSeries,
					Year:        2024,
					Status:      model.TitleStatusWatching,
					MatchStatus: model.MatchStatusConfirmed,
					SonarrID:    &sonarrID,
				}, []model.TitleName{{Name: "Scoped Search Show", Language: "en", IsPrimary: true}})

				req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/arr/title/%d/search", seriesID), nil)
				switch tc.authMode {
				case "bearer", "x_api_key":
					apiKeySvc := service.NewAPIKeyService(db, repository.NewAPIKeyRepository(db))
					_, rawToken, err := apiKeySvc.CreateKey(ctx, "Test Key", tc.scopes)
					require.NoError(t, err)
					if tc.authMode == "bearer" {
						req.Header.Set("Authorization", "Bearer "+rawToken)
					} else {
						req.Header.Set("X-Api-Key", rawToken)
					}
				case "cookie":
					token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"email": "admin@example.com"})
					signed, err := token.SignedString([]byte(testJWTSecret))
					require.NoError(t, err)
					req.AddCookie(&http.Cookie{Name: "token", Value: signed})
				}

				rr := httptest.NewRecorder()
				mux.ServeHTTP(rr, req)

				assert.Equal(t, tc.expectedStatus, rr.Code)
				if tc.expectSearched {
					assert.Equal(t, 1, commandCalls)
				} else {
					assert.Equal(t, 0, commandCalls)
					if tc.expectedStatus == http.StatusForbidden {
						assert.Contains(t, rr.Body.String(), "insufficient_scope")
						assert.Contains(t, rr.Body.String(), model.ScopeArrWrite)
					}
				}
			})
		}
	})
}

func TestArrHandler_GetActivity(t *testing.T) {
	t.Run("nil service returns 503", func(t *testing.T) {
		h := handler.NewArrHandler(nil, nil, nil)
		r := chi.NewRouter()
		r.Get("/api/arr/activity", httputil.WrapHandler(h.GetActivity))

		req := httptest.NewRequest(http.MethodGet, "/api/arr/activity", nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)

		assert.Equal(t, http.StatusServiceUnavailable, rr.Code)
	})

	t.Run("unconfigured service returns non-nil empty disk_space array", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		arrSvc := service.NewArrService(&config.Config{}, repository.NewSettingRepository(db), repository.NewTitleRepository(db), db)
		h := handler.NewArrHandler(arrSvc, repository.NewTitleRepository(db), db)

		r := chi.NewRouter()
		r.Get("/api/arr/activity", httputil.WrapHandler(h.GetActivity))

		req := httptest.NewRequest(http.MethodGet, "/api/arr/activity", nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)

		assert.Equal(t, http.StatusOK, rr.Code)
		assert.Contains(t, rr.Body.String(), `"disk_space":[]`)
	})

	t.Run("configured upstream returns deduplicated disk_space", func(t *testing.T) {
		arrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/v3/queue":
				_, _ = w.Write([]byte(`{"records":[]}`))
			case "/api/v3/health":
				_, _ = w.Write([]byte(`[]`))
			case "/api/v3/diskspace":
				_, _ = w.Write([]byte(`[{"path":"/volume1/media/","label":"Media","freeSpace":200,"totalSpace":1000}]`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer arrServer.Close()

		db := testutil.NewTestDB(t)
		arrSvc := service.NewArrService(&config.Config{
			RadarrURL:    arrServer.URL,
			RadarrAPIKey: "r-key",
			SonarrURL:    arrServer.URL,
			SonarrAPIKey: "s-key",
		}, repository.NewSettingRepository(db), repository.NewTitleRepository(db), db)
		h := handler.NewArrHandler(arrSvc, repository.NewTitleRepository(db), db)

		r := chi.NewRouter()
		r.Get("/api/arr/activity", httputil.WrapHandler(h.GetActivity))

		req := httptest.NewRequest(http.MethodGet, "/api/arr/activity", nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)

		assert.Equal(t, http.StatusOK, rr.Code)
		var resp service.ArrActivityResponse
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &resp))
		require.Len(t, resp.DiskSpace, 1)
		assert.Equal(t, "/volume1/media", resp.DiskSpace[0].Path)
		assert.Equal(t, "Media", resp.DiskSpace[0].Label)
		assert.Equal(t, []string{"radarr", "sonarr"}, resp.DiskSpace[0].Sources)
		assert.Equal(t, float64(20), resp.DiskSpace[0].FreePct)
	})
}

func TestArrHandler_RemoveQueueItem(t *testing.T) {
	t.Run("nominal defaults, query params, JSON precedence, and cache invalidation", func(t *testing.T) {
		cases := []struct {
			name          string
			appParam      string
			queueID       string
			query         string
			body          string
			nilBody       bool
			arrStatus     int
			expectedApp   string
			expectedQuery string
		}{
			{
				name:          "nil body and no query uses defaults",
				appParam:      "radarr",
				queueID:       "42",
				nilBody:       true,
				arrStatus:     http.StatusOK,
				expectedApp:   "radarr",
				expectedQuery: "/api/v3/queue/42?removeFromClient=true&blocklist=false",
			},
			{
				name:          "empty string body uses defaults",
				appParam:      "sonarr",
				queueID:       "7",
				body:          "",
				arrStatus:     http.StatusNoContent,
				expectedApp:   "sonarr",
				expectedQuery: "/api/v3/queue/7?removeFromClient=true&blocklist=false",
			},
			{
				name:          "empty JSON object uses defaults",
				appParam:      "radarr",
				queueID:       "9",
				body:          `{}`,
				arrStatus:     http.StatusOK,
				expectedApp:   "radarr",
				expectedQuery: "/api/v3/queue/9?removeFromClient=true&blocklist=false",
			},
			{
				name:          "uppercase and whitespace-padded app is normalized",
				appParam:      "%20SONARR%20",
				queueID:       "11",
				nilBody:       true,
				arrStatus:     http.StatusOK,
				expectedApp:   "sonarr",
				expectedQuery: "/api/v3/queue/11?removeFromClient=true&blocklist=false",
			},
			{
				name:          "query params override defaults",
				appParam:      "radarr",
				queueID:       "12",
				query:         "?remove_from_client=false&blocklist=true",
				nilBody:       true,
				arrStatus:     http.StatusOK,
				expectedApp:   "radarr",
				expectedQuery: "/api/v3/queue/12?removeFromClient=false&blocklist=true",
			},
			{
				name:          "JSON body overrides defaults",
				appParam:      "sonarr",
				queueID:       "13",
				body:          `{"remove_from_client":false,"blocklist":true}`,
				arrStatus:     http.StatusOK,
				expectedApp:   "sonarr",
				expectedQuery: "/api/v3/queue/13?removeFromClient=false&blocklist=true",
			},
			{
				name:          "partial JSON overrides only specified query field",
				appParam:      "radarr",
				queueID:       "14",
				query:         "?remove_from_client=true&blocklist=true",
				body:          `{"remove_from_client":false}`,
				arrStatus:     http.StatusOK,
				expectedApp:   "radarr",
				expectedQuery: "/api/v3/queue/14?removeFromClient=false&blocklist=true",
			},
			{
				name:          "full JSON overrides both query params",
				appParam:      "radarr",
				queueID:       "15",
				query:         "?remove_from_client=false&blocklist=false",
				body:          `{"remove_from_client":true,"blocklist":true}`,
				arrStatus:     http.StatusOK,
				expectedApp:   "radarr",
				expectedQuery: "/api/v3/queue/15?removeFromClient=true&blocklist=true",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var (
					queueFetches atomic.Int32
					deleteCalls  atomic.Int32
					deletedURI   string
					deletedKey   string
				)
				arrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch {
					case r.Method == http.MethodGet && r.URL.Path == "/api/v3/queue":
						queueFetches.Add(1)
						w.Header().Set("Content-Type", "application/json")
						_, _ = w.Write([]byte(`{"records":[]}`))
					case r.Method == http.MethodGet && r.URL.Path == "/api/v3/health":
						w.Header().Set("Content-Type", "application/json")
						_, _ = w.Write([]byte(`[]`))
					case r.Method == http.MethodGet && r.URL.Path == "/api/v3/diskspace":
						w.Header().Set("Content-Type", "application/json")
						_, _ = w.Write([]byte(`[]`))
					case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v3/queue/"):
						deleteCalls.Add(1)
						deletedURI = r.URL.String()
						deletedKey = r.Header.Get("X-Api-Key")
						w.WriteHeader(tc.arrStatus)
					default:
						http.NotFound(w, r)
					}
				}))
				defer arrServer.Close()

				db := testutil.NewTestDB(t)
				titlesRepo := repository.NewTitleRepository(db)
				arrSvc := service.NewArrService(&config.Config{
					RadarrURL:    arrServer.URL,
					RadarrAPIKey: "radarr-key",
					SonarrURL:    arrServer.URL,
					SonarrAPIKey: "sonarr-key",
				}, repository.NewSettingRepository(db), titlesRepo, db)
				h := handler.NewArrHandler(arrSvc, titlesRepo, db)

				r := chi.NewRouter()
				r.Get("/api/arr/activity", httputil.WrapHandler(h.GetActivity))
				r.Delete("/api/arr/queue/{app}/{queueID}", httputil.WrapHandler(h.RemoveQueueItem))

				// Warm the activity cache once.
				warmRR := httptest.NewRecorder()
				r.ServeHTTP(warmRR, httptest.NewRequest(http.MethodGet, "/api/arr/activity", nil))
				require.Equal(t, http.StatusOK, warmRR.Code)
				initialFetches := queueFetches.Load()
				require.Equal(t, int32(2), initialFetches)

				target := fmt.Sprintf("/api/arr/queue/%s/%s%s", tc.appParam, tc.queueID, tc.query)
				var req *http.Request
				if tc.nilBody {
					req = httptest.NewRequest(http.MethodDelete, target, nil)
				} else {
					req = httptest.NewRequest(http.MethodDelete, target, strings.NewReader(tc.body))
				}
				rr := httptest.NewRecorder()
				r.ServeHTTP(rr, req)

				assert.Equal(t, http.StatusOK, rr.Code)
				var resp map[string]string
				require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &resp))
				assert.Equal(t, map[string]string{"status": "ok"}, resp)
				assert.Equal(t, int32(1), deleteCalls.Load())
				assert.Equal(t, tc.expectedQuery, deletedURI)
				assert.Equal(t, tc.expectedApp+"-key", deletedKey)

				// Cache must be invalidated so the next activity read refetches upstream.
				afterRR := httptest.NewRecorder()
				r.ServeHTTP(afterRR, httptest.NewRequest(http.MethodGet, "/api/arr/activity", nil))
				require.Equal(t, http.StatusOK, afterRR.Code)
				assert.Equal(t, initialFetches+2, queueFetches.Load())
			})
		}
	})

	t.Run("errors and validation", func(t *testing.T) {
		t.Run("nil service returns 503", func(t *testing.T) {
			h := handler.NewArrHandler(nil, nil, nil)
			r := chi.NewRouter()
			r.Delete("/api/arr/queue/{app}/{queueID}", httputil.WrapHandler(h.RemoveQueueItem))

			req := httptest.NewRequest(http.MethodDelete, "/api/arr/queue/radarr/1", nil)
			rr := httptest.NewRecorder()
			r.ServeHTTP(rr, req)

			assert.Equal(t, http.StatusServiceUnavailable, rr.Code)
		})

		cases := []struct {
			name           string
			appParam       string
			queueID        string
			query          string
			body           string
			unconfigured   bool
			closeServer    bool
			arrStatus      int
			arrBody        string
			expectedStatus int
			expectUpstream bool
			exactError     string
		}{
			{
				name:           "invalid app returns 400",
				appParam:       "prowlarr",
				queueID:        "10",
				expectedStatus: http.StatusBadRequest,
			},
			{
				name:           "non-numeric queueID returns 400",
				appParam:       "radarr",
				queueID:        "abc",
				expectedStatus: http.StatusBadRequest,
			},
			{
				name:           "zero queueID returns 400",
				appParam:       "radarr",
				queueID:        "0",
				expectedStatus: http.StatusBadRequest,
			},
			{
				name:           "negative queueID returns 400",
				appParam:       "sonarr",
				queueID:        "-5",
				expectedStatus: http.StatusBadRequest,
			},
			{
				name:           "invalid remove_from_client query param returns 400",
				appParam:       "radarr",
				queueID:        "10",
				query:          "?remove_from_client=maybe",
				expectedStatus: http.StatusBadRequest,
			},
			{
				name:           "empty remove_from_client query param returns 400",
				appParam:       "radarr",
				queueID:        "10",
				query:          "?remove_from_client=",
				expectedStatus: http.StatusBadRequest,
			},
			{
				name:           "invalid blocklist query param returns 400",
				appParam:       "sonarr",
				queueID:        "10",
				query:          "?blocklist=2",
				expectedStatus: http.StatusBadRequest,
			},
			{
				name:           "malformed JSON body returns 400",
				appParam:       "radarr",
				queueID:        "10",
				body:           `{invalid`,
				expectedStatus: http.StatusBadRequest,
			},
			{
				name:           "wrong-typed JSON body returns 400",
				appParam:       "radarr",
				queueID:        "10",
				body:           `{"blocklist":"yes"}`,
				expectedStatus: http.StatusBadRequest,
			},
			{
				name:           "oversized JSON body returns 400",
				appParam:       "radarr",
				queueID:        "10",
				body:           `{"remove_from_client":false,"pad":"` + strings.Repeat("a", 5000) + `"}`,
				expectedStatus: http.StatusBadRequest,
			},
			{
				name:           "unconfigured app returns 503",
				appParam:       "radarr",
				queueID:        "10",
				unconfigured:   true,
				expectedStatus: http.StatusServiceUnavailable,
			},
			{
				name:           "upstream 404 returns 404",
				appParam:       "radarr",
				queueID:        "404",
				arrStatus:      http.StatusNotFound,
				arrBody:        `{"message":"missing queue item"}`,
				expectedStatus: http.StatusNotFound,
				expectUpstream: true,
			},
			{
				name:           "upstream 500 returns sanitized 500",
				appParam:       "sonarr",
				queueID:        "500",
				arrStatus:      http.StatusInternalServerError,
				arrBody:        `{"message":"upstream secret boom","apiKey":"super-secret-key","path":"/volume1/private"}`,
				expectedStatus: http.StatusInternalServerError,
				expectUpstream: true,
				exactError:     "Failed to remove queue item",
			},
			{
				name:           "upstream network failure returns sanitized 500",
				appParam:       "radarr",
				queueID:        "503",
				closeServer:    true,
				expectedStatus: http.StatusInternalServerError,
				exactError:     "Failed to remove queue item",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var deleteCalls atomic.Int32
				arrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodDelete {
						deleteCalls.Add(1)
						w.WriteHeader(tc.arrStatus)
						_, _ = w.Write([]byte(tc.arrBody))
						return
					}
					http.NotFound(w, r)
				}))
				defer arrServer.Close()
				if tc.closeServer {
					arrServer.Close()
				}

				db := testutil.NewTestDB(t)
				titlesRepo := repository.NewTitleRepository(db)
				cfg := &config.Config{}
				if !tc.unconfigured {
					cfg.RadarrURL = arrServer.URL
					cfg.RadarrAPIKey = "super-secret-key"
					cfg.SonarrURL = arrServer.URL
					cfg.SonarrAPIKey = "super-secret-key"
				}
				arrSvc := service.NewArrService(cfg, repository.NewSettingRepository(db), titlesRepo, db)
				h := handler.NewArrHandler(arrSvc, titlesRepo, db)

				r := chi.NewRouter()
				r.Delete("/api/arr/queue/{app}/{queueID}", httputil.WrapHandler(h.RemoveQueueItem))

				target := fmt.Sprintf("/api/arr/queue/%s/%s%s", tc.appParam, tc.queueID, tc.query)
				var req *http.Request
				if tc.body != "" {
					req = httptest.NewRequest(http.MethodDelete, target, strings.NewReader(tc.body))
				} else {
					req = httptest.NewRequest(http.MethodDelete, target, nil)
				}
				rr := httptest.NewRecorder()
				r.ServeHTTP(rr, req)

				assert.Equal(t, tc.expectedStatus, rr.Code)
				if tc.expectUpstream {
					assert.Equal(t, int32(1), deleteCalls.Load())
				} else {
					assert.Equal(t, int32(0), deleteCalls.Load())
				}
				if tc.exactError != "" {
					var errResp map[string]string
					require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &errResp))
					assert.Equal(t, map[string]string{"error": tc.exactError}, errResp)
					assert.NotContains(t, rr.Body.String(), arrServer.URL)
					assert.NotContains(t, rr.Body.String(), "super-secret-key")
					assert.NotContains(t, rr.Body.String(), "upstream secret boom")
					assert.NotContains(t, rr.Body.String(), "/volume1/private")
				}
			})
		}
	})

	t.Run("router auth and scope matrix", func(t *testing.T) {
		const testJWTSecret = "router-test-jwt-secret"

		cases := []struct {
			name           string
			authMode       string
			scopes         []string
			expectedStatus int
			expectDeleted  bool
		}{
			{
				name:           "unauthenticated returns 401",
				authMode:       "none",
				expectedStatus: http.StatusUnauthorized,
			},
			{
				name:           "API key with arr:read only returns 403",
				authMode:       "bearer",
				scopes:         []string{model.ScopeArrRead, model.ScopeLibraryWrite},
				expectedStatus: http.StatusForbidden,
			},
			{
				name:           "API key with arr:write via Bearer succeeds",
				authMode:       "bearer",
				scopes:         []string{model.ScopeArrWrite},
				expectedStatus: http.StatusOK,
				expectDeleted:  true,
			},
			{
				name:           "API key with arr:write via X-Api-Key succeeds",
				authMode:       "x_api_key",
				scopes:         []string{model.ScopeArrWrite},
				expectedStatus: http.StatusOK,
				expectDeleted:  true,
			},
			{
				name:           "interactive JWT cookie succeeds",
				authMode:       "cookie",
				expectedStatus: http.StatusOK,
				expectDeleted:  true,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var deleteCalls atomic.Int32
				arrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodDelete && r.URL.Path == "/api/v3/queue/42" {
						deleteCalls.Add(1)
						w.WriteHeader(http.StatusOK)
						return
					}
					http.NotFound(w, r)
				}))
				defer arrServer.Close()

				db := testutil.NewTestDB(t)
				t.Cleanup(func() { database.SetInvalidator(nil) })

				ctx, cancel := context.WithCancel(context.Background())
				t.Cleanup(cancel)

				cfg := &config.Config{
					JWTSecret:    testJWTSecret,
					RadarrURL:    arrServer.URL,
					RadarrAPIKey: "radarr-key",
				}
				mux := router.New(ctx, cfg, db, db, embed.FS{}, nil, nil, nil)

				req := httptest.NewRequest(http.MethodDelete, "/api/arr/queue/radarr/42", strings.NewReader(`{"blocklist":true}`))
				switch tc.authMode {
				case "bearer", "x_api_key":
					apiKeySvc := service.NewAPIKeyService(db, repository.NewAPIKeyRepository(db))
					_, rawToken, err := apiKeySvc.CreateKey(ctx, "Test Key", tc.scopes)
					require.NoError(t, err)
					if tc.authMode == "bearer" {
						req.Header.Set("Authorization", "Bearer "+rawToken)
					} else {
						req.Header.Set("X-Api-Key", rawToken)
					}
				case "cookie":
					token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"email": "admin@example.com"})
					signed, err := token.SignedString([]byte(testJWTSecret))
					require.NoError(t, err)
					req.AddCookie(&http.Cookie{Name: "token", Value: signed})
				}

				rr := httptest.NewRecorder()
				mux.ServeHTTP(rr, req)

				assert.Equal(t, tc.expectedStatus, rr.Code)
				if tc.expectDeleted {
					assert.Equal(t, int32(1), deleteCalls.Load())
					var resp map[string]string
					require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &resp))
					assert.Equal(t, map[string]string{"status": "ok"}, resp)
				} else {
					assert.Equal(t, int32(0), deleteCalls.Load())
					if tc.expectedStatus == http.StatusForbidden {
						assert.Contains(t, rr.Body.String(), "insufficient_scope")
						assert.Contains(t, rr.Body.String(), model.ScopeArrWrite)
					}
				}
			})
		}
	})
}
