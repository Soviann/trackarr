package service_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Soviann/trackarr/internal/config"
	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestArrService_ProxyRequest_PreservesBasePath(t *testing.T) {
	var requestedURI string
	var apiKey string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestedURI = r.RequestURI
		apiKey = r.Header.Get("X-Api-Key")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`[{"id":1,"path":"/movies"}]`))
	}))
	defer ts.Close()

	// Base URL includes a subpath (e.g. ts.URL + "/radarr")
	baseURL := ts.URL + "/radarr"
	cfg := &config.Config{
		RadarrURL:    baseURL,
		RadarrAPIKey: "secret-api-key",
	}

	db := testutil.NewTestDB(t)
	defer db.Close()
	settingsRepo := repository.NewSettingRepository(db)

	arrSvc := service.NewArrService(cfg, settingsRepo, repository.NewTitleRepository(db), db)

	resp, err := arrSvc.ProxyRequest(context.Background(), "radarr", "GET", "/api/v3/rootfolder", nil)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "/radarr/api/v3/rootfolder", requestedURI)
	assert.Equal(t, "secret-api-key", apiKey)
}

func TestArrService_ProxyRequest_FallbackToDBSettings(t *testing.T) {
	var requestedURI string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestedURI = r.RequestURI
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	cfg := &config.Config{} // Empty env config
	db := testutil.NewTestDB(t)
	defer db.Close()

	ctx := context.Background()
	require.NoError(t, database.WithTx(db, func(tx *sql.Tx) error {
		writer := repository.NewSettingWriter(tx)
		if err := writer.Set(ctx, "sonarr_url", ts.URL); err != nil {
			return err
		}
		return writer.Set(ctx, "sonarr_api_key", "db-sonarr-key")
	}))

	settingsRepo := repository.NewSettingRepository(db)
	arrSvc := service.NewArrService(cfg, settingsRepo, repository.NewTitleRepository(db), db)

	resp, err := arrSvc.ProxyRequest(ctx, "sonarr", "GET", "/api/v3/qualityprofile", nil)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "/api/v3/qualityprofile", requestedURI)
}

func TestArrService_ProxyRequest_PreservesApiKeyOnRedirect(t *testing.T) {
	var finalApiKey string
	var finalURI string

	tsTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		finalApiKey = r.Header.Get("X-Api-Key")
		finalURI = r.RequestURI
		w.WriteHeader(http.StatusOK)
	}))
	defer tsTarget.Close()

	tsRedirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, tsTarget.URL+"/api/v3/rootfolder", http.StatusMovedPermanently)
	}))
	defer tsRedirect.Close()

	cfg := &config.Config{
		RadarrURL:    tsRedirect.URL,
		RadarrAPIKey: "redirect-key-123",
	}

	db := testutil.NewTestDB(t)
	defer db.Close()
	settingsRepo := repository.NewSettingRepository(db)

	arrSvc := service.NewArrService(cfg, settingsRepo, repository.NewTitleRepository(db), db)

	resp, err := arrSvc.ProxyRequest(context.Background(), "radarr", "GET", "/api/v3/rootfolder", nil)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "/api/v3/rootfolder", finalURI)
	assert.Equal(t, "redirect-key-123", finalApiKey)
}

func TestArrService_GetTitleArrDetails_And_UpdateTitle(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v3/movie/42" && r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"id":42,"titleSlug":"test-movie","monitored":true,"qualityProfileId":1,"rootFolderPath":"/movies","hasFile":true,"sizeOnDisk":1000}`))
			return
		}
		if r.URL.Path == "/api/v3/movie" && r.Method == http.MethodPut {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":42,"titleSlug":"test-movie","monitored":false,"qualityProfileId":2,"rootFolderPath":"/movies","hasFile":true,"sizeOnDisk":1000}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer ts.Close()

	cfg := &config.Config{
		RadarrURL:    ts.URL,
		RadarrAPIKey: "key-42",
	}

	db := testutil.NewTestDB(t)
	defer db.Close()
	settingsRepo := repository.NewSettingRepository(db)
	titlesRepo := repository.NewTitleRepository(db)

	radarrID := int64(42)
	tmdbID := int64(550)
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2024,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		RadarrID:    &radarrID,
		TMDBID:      &tmdbID,
	}, []model.TitleName{{Name: "Test Movie", Language: "en", IsPrimary: true}})

	arrSvc := service.NewArrService(cfg, settingsRepo, titlesRepo, db)

	details, err := arrSvc.GetTitleArrDetails(context.Background(), titleID)
	require.NoError(t, err)
	assert.True(t, details.Exists)
	assert.Equal(t, int64(42), details.ArrID)
	assert.Equal(t, "test-movie", details.TitleSlug)
	assert.Equal(t, ts.URL+"/movie/test-movie", details.WebURL)
	assert.True(t, details.Monitored)
	assert.True(t, details.HasFile)

	// Update title options
	updated, err := arrSvc.UpdateTitle(context.Background(), titleID, service.PushPayload{
		TitleID:        titleID,
		Monitored:      false,
		QualityProfile: 2,
		RootFolder:     "/movies",
	})
	require.NoError(t, err)
	assert.True(t, updated.Exists)
}

func TestArrService_DeleteSeriesFromSonarr_WithSonarrID(t *testing.T) {
	var deletedURI string
	var deleteMethod string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			deleteMethod = r.Method
			deletedURI = r.RequestURI
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))
	defer ts.Close()

	cfg := &config.Config{
		SonarrURL:    ts.URL,
		SonarrAPIKey: "sonarr-key-1",
	}

	db := testutil.NewTestDB(t)
	defer db.Close()
	settingsRepo := repository.NewSettingRepository(db)
	titlesRepo := repository.NewTitleRepository(db)

	sonarrID := int64(88)
	tvdbID := int64(12345)
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2024,
		Status:      model.TitleStatusDropped,
		MatchStatus: model.MatchStatusConfirmed,
		SonarrID:    &sonarrID,
		TVDBID:      &tvdbID,
	}, []model.TitleName{{Name: "Test Series", Language: "en", IsPrimary: true}})

	arrSvc := service.NewArrService(cfg, settingsRepo, titlesRepo, db)

	err := arrSvc.DeleteSeriesFromSonarr(context.Background(), service.SonarrDeletePayload{
		TitleID:                titleID,
		SonarrID:               &sonarrID,
		DeleteFiles:            true,
		AddImportListExclusion: true,
	})
	require.NoError(t, err)

	assert.Equal(t, http.MethodDelete, deleteMethod)
	assert.Equal(t, "/api/v3/series/88?deleteFiles=true&addImportListExclusion=true", deletedURI)

	// Verify sonarr_id was cleared in DB
	updatedTitle, err := titlesRepo.GetByID(titleID)
	require.NoError(t, err)
	assert.Nil(t, updatedTitle.SonarrID)
}

func TestArrService_DeleteSeriesFromSonarr_FallbackTVDBLookup(t *testing.T) {
	var deletedURI string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/api/v3/series" && r.URL.Query().Get("tvdbId") == "67890" {
			_, _ = w.Write([]byte(`[{"id":99,"title":"Lookup Series"}]`))
			return
		}
		if r.Method == http.MethodDelete && r.URL.Path == "/api/v3/series/99" {
			deletedURI = r.RequestURI
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))
	defer ts.Close()

	cfg := &config.Config{
		SonarrURL:    ts.URL,
		SonarrAPIKey: "sonarr-key-2",
	}

	db := testutil.NewTestDB(t)
	defer db.Close()
	settingsRepo := repository.NewSettingRepository(db)
	titlesRepo := repository.NewTitleRepository(db)

	tvdbID := int64(67890)
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2024,
		Status:      model.TitleStatusDropped,
		MatchStatus: model.MatchStatusConfirmed,
		TVDBID:      &tvdbID,
	}, []model.TitleName{{Name: "Lookup Series", Language: "en", IsPrimary: true}})

	arrSvc := service.NewArrService(cfg, settingsRepo, titlesRepo, db)

	err := arrSvc.DeleteSeriesFromSonarr(context.Background(), service.SonarrDeletePayload{
		TitleID:                titleID,
		TVDBID:                 &tvdbID,
		DeleteFiles:            true,
		AddImportListExclusion: true,
	})
	require.NoError(t, err)

	assert.Equal(t, "/api/v3/series/99?deleteFiles=true&addImportListExclusion=true", deletedURI)
}

func TestArrService_DeleteSeriesFromSonarr_NotFoundIgnored(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		http.NotFound(w, r)
	}))
	defer ts.Close()

	cfg := &config.Config{
		SonarrURL:    ts.URL,
		SonarrAPIKey: "sonarr-key-3",
	}

	db := testutil.NewTestDB(t)
	defer db.Close()
	settingsRepo := repository.NewSettingRepository(db)
	titlesRepo := repository.NewTitleRepository(db)

	tvdbID := int64(99999)
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2024,
		Status:      model.TitleStatusDropped,
		MatchStatus: model.MatchStatusConfirmed,
		TVDBID:      &tvdbID,
	}, []model.TitleName{{Name: "Missing Series", Language: "en", IsPrimary: true}})

	arrSvc := service.NewArrService(cfg, settingsRepo, titlesRepo, db)

	err := arrSvc.DeleteSeriesFromSonarr(context.Background(), service.SonarrDeletePayload{
		TitleID:                titleID,
		TVDBID:                 &tvdbID,
		DeleteFiles:            true,
		AddImportListExclusion: true,
	})
	require.NoError(t, err)
}

func TestArrService_DeleteSeriesFromSonarr_ErrorResponse(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`internal server error`))
			return
		}
		http.NotFound(w, r)
	}))
	defer ts.Close()

	cfg := &config.Config{
		SonarrURL:    ts.URL,
		SonarrAPIKey: "sonarr-key-4",
	}

	db := testutil.NewTestDB(t)
	defer db.Close()
	settingsRepo := repository.NewSettingRepository(db)
	titlesRepo := repository.NewTitleRepository(db)

	sonarrID := int64(77)
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2024,
		Status:      model.TitleStatusDropped,
		MatchStatus: model.MatchStatusConfirmed,
		SonarrID:    &sonarrID,
	}, []model.TitleName{{Name: "Error Series", Language: "en", IsPrimary: true}})

	arrSvc := service.NewArrService(cfg, settingsRepo, titlesRepo, db)

	err := arrSvc.DeleteSeriesFromSonarr(context.Background(), service.SonarrDeletePayload{
		TitleID:                titleID,
		SonarrID:               &sonarrID,
		DeleteFiles:            true,
		AddImportListExclusion: true,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "sonarr delete returned 500")
}

func TestArrService_PushTitle_Sonarr_ClearsDeletedAtAndExclusion(t *testing.T) {
	var exclusionDeleted bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v3/series/lookup":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[{"tvdbId":54321,"title":"Readded Show"}]`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v3/series":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":88,"tvdbId":54321,"title":"Readded Show"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v3/importlistexclusion":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[{"id":10,"tvdbId":54321,"title":"Readded Show"}]`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v3/importlistexclusion/10":
			exclusionDeleted = true
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	cfg := &config.Config{
		SonarrURL:    ts.URL,
		SonarrAPIKey: "sonarr-key-5",
	}

	db := testutil.NewTestDB(t)
	defer db.Close()
	settingsRepo := repository.NewSettingRepository(db)
	titlesRepo := repository.NewTitleRepository(db)

	tvdbID := int64(54321)
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2024,
		Status:      model.TitleStatusDropped,
		MatchStatus: model.MatchStatusConfirmed,
		TVDBID:      &tvdbID,
		ArrIgnored:  true,
	}, []model.TitleName{{Name: "Readded Show", Language: "en", IsPrimary: true}})

	// Mark it as deleted from Sonarr
	err := database.WithTxContext(context.Background(), db, func(tx *sql.Tx) error {
		return repository.NewTitleWriter(tx).Update(context.Background(), titleID, repository.TitleUpdate{
			SetSonarrDeletedAt: true,
		})
	})
	require.NoError(t, err)

	titleBefore, err := titlesRepo.GetByID(titleID)
	require.NoError(t, err)
	assert.NotNil(t, titleBefore.SonarrDeletedAt)
	assert.True(t, titleBefore.ArrIgnored)

	arrSvc := service.NewArrService(cfg, settingsRepo, titlesRepo, db)

	arrID, err := arrSvc.PushTitle(context.Background(), titleID, service.PushPayload{
		Monitored:      true,
		RootFolder:     "/tv",
		QualityProfile: 1,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(88), arrID)
	assert.True(t, exclusionDeleted, "sonarr import list exclusion must be deleted on re-add")

	titleAfter, err := titlesRepo.GetByID(titleID)
	require.NoError(t, err)
	require.NotNil(t, titleAfter.SonarrID)
	assert.Equal(t, int64(88), *titleAfter.SonarrID)
	assert.Nil(t, titleAfter.SonarrDeletedAt, "sonarr_deleted_at must be cleared")
	assert.False(t, titleAfter.ArrIgnored, "arr_ignored must be reset to false")
}

func TestArrService_DeleteMovieFromRadarr_Nominal(t *testing.T) {
	cases := []struct {
		name               string
		deleteFiles        bool
		addImportExclusion bool
		statusCode         int
		arrIgnored         bool
		expectedQuery      string
	}{
		{
			name:               "200 OK with deleteFiles and addImportExclusion true",
			deleteFiles:        true,
			addImportExclusion: true,
			statusCode:         http.StatusOK,
			arrIgnored:         false,
			expectedQuery:      "/api/v3/movie/42?deleteFiles=true&addImportExclusion=true",
		},
		{
			name:               "204 No Content with flags false preserves arr_ignored",
			deleteFiles:        false,
			addImportExclusion: false,
			statusCode:         http.StatusNoContent,
			arrIgnored:         true,
			expectedQuery:      "/api/v3/movie/42?deleteFiles=false&addImportExclusion=false",
		},
		{
			name:               "404 Not Found still cleans up local DB",
			deleteFiles:        true,
			addImportExclusion: true,
			statusCode:         http.StatusNotFound,
			arrIgnored:         false,
			expectedQuery:      "/api/v3/movie/42?deleteFiles=true&addImportExclusion=true",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var requestedPath string
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requestedPath = r.URL.String()
				if r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v3/movie/42") {
					w.WriteHeader(tc.statusCode)
					return
				}
				http.NotFound(w, r)
			}))
			defer ts.Close()

			cfg := &config.Config{
				RadarrURL:    ts.URL,
				RadarrAPIKey: "radarr-key-delete",
			}

			db := testutil.NewTestDB(t)
			defer db.Close()
			settingsRepo := repository.NewSettingRepository(db)
			titlesRepo := repository.NewTitleRepository(db)
			watchEventRepo := repository.NewWatchEventRepository(db)

			radarrID := int64(42)
			rating := 9
			titleID := testutil.CreateTitle(t, db, &model.Title{
				Type:        model.TitleTypeMovie,
				Year:        2023,
				Status:      model.TitleStatusCompleted,
				MatchStatus: model.MatchStatusConfirmed,
				MyRating:    &rating,
				RadarrID:    &radarrID,
				ArrIgnored:  tc.arrIgnored,
			}, []model.TitleName{{Name: "Test Movie", Language: "en", IsPrimary: true}})

			testutil.UpdateTitle(t, db, titleID, repository.TitleUpdate{
				SetDownloadedAt: true,
			})
			require.NoError(t, database.WithTx(db, func(tx *sql.Tx) error {
				_, err := repository.NewWatchEventWriter(tx).Create(context.Background(), &model.WatchEvent{
					TitleID: titleID,
					Source:  model.WatchEventSourceManual,
				})
				return err
			}))

			before, err := titlesRepo.GetByID(titleID)
			require.NoError(t, err)
			require.NotNil(t, before.DownloadedAt, "precondition: downloaded_at must be set")

			arrSvc := service.NewArrService(cfg, settingsRepo, titlesRepo, db)

			err = arrSvc.DeleteMovieFromRadarr(context.Background(), service.RadarrDeletePayload{
				TitleID:            titleID,
				RadarrID:           &radarrID,
				DeleteFiles:        tc.deleteFiles,
				AddImportExclusion: tc.addImportExclusion,
			})
			require.NoError(t, err)
			assert.Equal(t, tc.expectedQuery, requestedPath)

			after, err := titlesRepo.GetByID(titleID)
			require.NoError(t, err)
			assert.Nil(t, after.RadarrID, "radarr_id must be cleared locally after deletion")
			assert.Nil(t, after.DownloadedAt, "downloaded_at must be cleared locally after deletion")
			assert.Equal(t, model.TitleStatusCompleted, after.Status, "watch status must be preserved")
			require.NotNil(t, after.MyRating)
			assert.Equal(t, 9, *after.MyRating, "my_rating must be preserved")
			assert.Equal(t, tc.arrIgnored, after.ArrIgnored, "arr_ignored must be preserved")

			evCount, err := watchEventRepo.CountByTitleID(titleID)
			require.NoError(t, err)
			assert.Equal(t, 1, evCount, "watch_events must be preserved")
		})
	}
}

func TestArrService_DeleteMovieFromRadarr_LookupByTMDB(t *testing.T) {
	cases := []struct {
		name               string
		movieEndpointBody  string
		lookupEndpointBody string
		lookupStatus       int
		expectDeleteCalled bool
	}{
		{
			name:               "found via primary movie?tmdbId endpoint",
			movieEndpointBody:  `[{"id":77,"title":"Found Movie"}]`,
			expectDeleteCalled: true,
		},
		{
			name:               "primary empty, found via movie/lookup fallback",
			movieEndpointBody:  `[]`,
			lookupEndpointBody: `[{"id":77,"tmdbId":9999,"title":"Found Movie"}]`,
			lookupStatus:       http.StatusOK,
			expectDeleteCalled: true,
		},
		{
			name:               "missing in Radarr (200 [] on both) clears local DB",
			movieEndpointBody:  `[]`,
			lookupEndpointBody: `[]`,
			lookupStatus:       http.StatusOK,
			expectDeleteCalled: false,
		},
		{
			name:               "missing in Radarr (200 [] + 200 entry without id) clears local DB",
			movieEndpointBody:  `[]`,
			lookupEndpointBody: `[{"tmdbId":9999,"title":"Unadded Movie"}]`,
			lookupStatus:       http.StatusOK,
			expectDeleteCalled: false,
		},
		{
			name:               "missing in Radarr (200 [] + 404 lookup) clears local DB",
			movieEndpointBody:  `[]`,
			lookupStatus:       http.StatusNotFound,
			expectDeleteCalled: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var deleteCalled bool
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/api/v3/movie":
					assert.Equal(t, "9999", r.URL.Query().Get("tmdbId"))
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(tc.movieEndpointBody))
				case r.Method == http.MethodGet && r.URL.Path == "/api/v3/movie/lookup":
					assert.Equal(t, "tmdb:9999", r.URL.Query().Get("term"))
					status := tc.lookupStatus
					if status == 0 {
						status = http.StatusOK
					}
					w.WriteHeader(status)
					if tc.lookupEndpointBody != "" {
						_, _ = w.Write([]byte(tc.lookupEndpointBody))
					}
				case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v3/movie/77"):
					deleteCalled = true
					w.WriteHeader(http.StatusOK)
				default:
					http.NotFound(w, r)
				}
			}))
			defer ts.Close()

			cfg := &config.Config{
				RadarrURL:    ts.URL,
				RadarrAPIKey: "radarr-key-delete",
			}

			db := testutil.NewTestDB(t)
			defer db.Close()
			settingsRepo := repository.NewSettingRepository(db)
			titlesRepo := repository.NewTitleRepository(db)

			staleRadarrID := int64(0)
			tmdbID := int64(9999)
			titleID := testutil.CreateTitle(t, db, &model.Title{
				Type:        model.TitleTypeMovie,
				Year:        2023,
				Status:      model.TitleStatusCompleted,
				MatchStatus: model.MatchStatusConfirmed,
				TMDBID:      &tmdbID,
				RadarrID:    &staleRadarrID,
			}, []model.TitleName{{Name: "Found Movie", Language: "en", IsPrimary: true}})
			testutil.UpdateTitle(t, db, titleID, repository.TitleUpdate{SetDownloadedAt: true})

			arrSvc := service.NewArrService(cfg, settingsRepo, titlesRepo, db)

			err := arrSvc.DeleteMovieFromRadarr(context.Background(), service.RadarrDeletePayload{
				TitleID:     titleID,
				TMDBID:      &tmdbID,
				DeleteFiles: true,
			})
			require.NoError(t, err)
			assert.Equal(t, tc.expectDeleteCalled, deleteCalled)

			after, err := titlesRepo.GetByID(titleID)
			require.NoError(t, err)
			assert.Nil(t, after.RadarrID)
			assert.Nil(t, after.DownloadedAt)
		})
	}
}

func TestArrService_DeleteMovieFromRadarr_ErrorsPreserveDB(t *testing.T) {
	radarrID := int64(42)
	tmdbID := int64(9999)

	cases := []struct {
		name         string
		payload      func(titleID int64) service.RadarrDeletePayload
		unconfigured bool
		handler      http.HandlerFunc
		errContains  string
	}{
		{
			name: "DELETE returns 500",
			payload: func(titleID int64) service.RadarrDeletePayload {
				return service.RadarrDeletePayload{TitleID: titleID, RadarrID: &radarrID, DeleteFiles: true}
			},
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"message":"Internal server error"}`))
			},
			errContains: "radarr delete returned 500",
		},
		{
			name: "DELETE returns 401 unauthorized",
			payload: func(titleID int64) service.RadarrDeletePayload {
				return service.RadarrDeletePayload{TitleID: titleID, RadarrID: &radarrID, DeleteFiles: true}
			},
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"message":"Unauthorized"}`))
			},
			errContains: "radarr delete returned 401",
		},
		{
			name: "DELETE fails when Radarr is unconfigured",
			payload: func(titleID int64) service.RadarrDeletePayload {
				return service.RadarrDeletePayload{TitleID: titleID, RadarrID: &radarrID, DeleteFiles: true}
			},
			unconfigured: true,
			errContains:  "not configured",
		},
		{
			name: "fallback lookup fails when Radarr is unconfigured",
			payload: func(titleID int64) service.RadarrDeletePayload {
				return service.RadarrDeletePayload{TitleID: titleID, TMDBID: &tmdbID, DeleteFiles: true}
			},
			unconfigured: true,
			errContains:  "not configured",
		},
		{
			name: "fallback primary lookup returns 500",
			payload: func(titleID int64) service.RadarrDeletePayload {
				return service.RadarrDeletePayload{TitleID: titleID, TMDBID: &tmdbID, DeleteFiles: true}
			},
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"message":"Radarr boom"}`))
			},
			errContains: "500",
		},
		{
			name: "fallback primary lookup returns 401",
			payload: func(titleID int64) service.RadarrDeletePayload {
				return service.RadarrDeletePayload{TitleID: titleID, TMDBID: &tmdbID, DeleteFiles: true}
			},
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"message":"Invalid API key"}`))
			},
			errContains: "401",
		},
		{
			name: "fallback secondary lookup returns 500",
			payload: func(titleID int64) service.RadarrDeletePayload {
				return service.RadarrDeletePayload{TitleID: titleID, TMDBID: &tmdbID, DeleteFiles: true}
			},
			handler: func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v3/movie" {
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(`[]`))
					return
				}
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"message":"Lookup boom"}`))
			},
			errContains: "500",
		},
		{
			name: "fallback primary lookup returns malformed JSON",
			payload: func(titleID int64) service.RadarrDeletePayload {
				return service.RadarrDeletePayload{TitleID: titleID, TMDBID: &tmdbID, DeleteFiles: true}
			},
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`<html>login</html>`))
			},
			errContains: "decode radarr lookup",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{}
			if !tc.unconfigured {
				ts := httptest.NewServer(tc.handler)
				defer ts.Close()
				cfg.RadarrURL = ts.URL
				cfg.RadarrAPIKey = "radarr-key-delete"
			}

			db := testutil.NewTestDB(t)
			defer db.Close()
			settingsRepo := repository.NewSettingRepository(db)
			titlesRepo := repository.NewTitleRepository(db)

			titleID := testutil.CreateTitle(t, db, &model.Title{
				Type:        model.TitleTypeMovie,
				Year:        2023,
				Status:      model.TitleStatusCompleted,
				MatchStatus: model.MatchStatusConfirmed,
				RadarrID:    &radarrID,
				TMDBID:      &tmdbID,
			}, []model.TitleName{{Name: "Error Movie", Language: "en", IsPrimary: true}})
			testutil.UpdateTitle(t, db, titleID, repository.TitleUpdate{SetDownloadedAt: true})

			arrSvc := service.NewArrService(cfg, settingsRepo, titlesRepo, db)

			err := arrSvc.DeleteMovieFromRadarr(context.Background(), tc.payload(titleID))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.errContains)

			after, err := titlesRepo.GetByID(titleID)
			require.NoError(t, err)
			require.NotNil(t, after.RadarrID, "radarr_id must remain untouched on error")
			assert.Equal(t, radarrID, *after.RadarrID)
			assert.NotNil(t, after.DownloadedAt, "downloaded_at must remain untouched on error")
		})
	}
}

func TestArrService_DeleteMovieFromRadarr_PropagatesDBError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	cfg := &config.Config{
		RadarrURL:    ts.URL,
		RadarrAPIKey: "radarr-key-db-err",
	}

	db := testutil.NewTestDB(t)
	settingsRepo := repository.NewSettingRepository(db)
	titlesRepo := repository.NewTitleRepository(db)
	radarrID := int64(42)
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2023,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		RadarrID:    &radarrID,
	}, []model.TitleName{{Name: "DB Err Movie", Language: "en", IsPrimary: true}})

	arrSvc := service.NewArrService(cfg, settingsRepo, titlesRepo, db)
	// Close the DB before invoking deletion cleanup so WithTxContext returns an error.
	require.NoError(t, db.Close())

	err := arrSvc.DeleteMovieFromRadarr(context.Background(), service.RadarrDeletePayload{
		TitleID:     titleID,
		RadarrID:    &radarrID,
		DeleteFiles: true,
	})
	require.Error(t, err)
}

func TestArrService_DeleteMovieFromRadarr_WithoutRadarrOrTMDBID(t *testing.T) {
	db := testutil.NewTestDB(t)
	defer db.Close()
	settingsRepo := repository.NewSettingRepository(db)
	titlesRepo := repository.NewTitleRepository(db)

	radarrID := int64(42)
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2023,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		RadarrID:    &radarrID,
	}, []model.TitleName{{Name: "No IDs Movie", Language: "en", IsPrimary: true}})
	testutil.UpdateTitle(t, db, titleID, repository.TitleUpdate{SetDownloadedAt: true})

	arrSvc := service.NewArrService(&config.Config{}, settingsRepo, titlesRepo, db)

	err := arrSvc.DeleteMovieFromRadarr(context.Background(), service.RadarrDeletePayload{
		TitleID: titleID,
	})
	require.NoError(t, err)

	after, err := titlesRepo.GetByID(titleID)
	require.NoError(t, err)
	assert.Nil(t, after.RadarrID)
	assert.Nil(t, after.DownloadedAt)
}

func TestArrService_DeleteMovieFromRadarr_NetworkErrorPreservesDB(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	// Close the server immediately to force a TCP connection error.
	ts.Close()

	cfg := &config.Config{
		RadarrURL:    ts.URL,
		RadarrAPIKey: "radarr-key-net-err",
	}

	db := testutil.NewTestDB(t)
	defer db.Close()
	settingsRepo := repository.NewSettingRepository(db)
	titlesRepo := repository.NewTitleRepository(db)

	radarrID := int64(42)
	tmdbID := int64(9999)
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2023,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		RadarrID:    &radarrID,
		TMDBID:      &tmdbID,
	}, []model.TitleName{{Name: "Net Err Movie", Language: "en", IsPrimary: true}})
	testutil.UpdateTitle(t, db, titleID, repository.TitleUpdate{SetDownloadedAt: true})

	arrSvc := service.NewArrService(cfg, settingsRepo, titlesRepo, db)

	// Network error on direct DELETE
	err := arrSvc.DeleteMovieFromRadarr(context.Background(), service.RadarrDeletePayload{
		TitleID:  titleID,
		RadarrID: &radarrID,
	})
	require.Error(t, err)

	after, err := titlesRepo.GetByID(titleID)
	require.NoError(t, err)
	require.NotNil(t, after.RadarrID)
	assert.NotNil(t, after.DownloadedAt)

	// Network error on fallback TMDB lookup
	err = arrSvc.DeleteMovieFromRadarr(context.Background(), service.RadarrDeletePayload{
		TitleID: titleID,
		TMDBID:  &tmdbID,
	})
	require.Error(t, err)

	after, err = titlesRepo.GetByID(titleID)
	require.NoError(t, err)
	require.NotNil(t, after.RadarrID)
	assert.NotNil(t, after.DownloadedAt)
}

func TestArrService_PushTitle_Radarr_RemovesExclusion(t *testing.T) {
	cases := []struct {
		name                 string
		lookupResponse       string
		expectPost           bool
		exclusionsStatus     int
		exclusionsBody       string
		deleteExclStatus     int
		expectedDeletedExcls []string
	}{
		{
			name:                 "post-add removes matching exclusions and ignores others",
			lookupResponse:       `[{"tmdbId":550,"title":"Fight Club"}]`,
			expectPost:           true,
			exclusionsStatus:     http.StatusOK,
			exclusionsBody:       `[{"id":11,"tmdbId":550,"movieTitle":"Fight Club"},{"id":12,"tmdbId":999,"movieTitle":"Other Movie"}]`,
			deleteExclStatus:     http.StatusOK,
			expectedDeletedExcls: []string{"/api/v3/exclusions/11"},
		},
		{
			name:                 "already-exists branch removes matching exclusions",
			lookupResponse:       `[{"id":42,"tmdbId":550,"title":"Fight Club"}]`,
			expectPost:           false,
			exclusionsStatus:     http.StatusOK,
			exclusionsBody:       `[{"id":15,"tmdbId":550,"movieTitle":"Fight Club"}]`,
			deleteExclStatus:     http.StatusNoContent,
			expectedDeletedExcls: []string{"/api/v3/exclusions/15"},
		},
		{
			name:                 "no matching exclusions is a no-op",
			lookupResponse:       `[{"tmdbId":550,"title":"Fight Club"}]`,
			expectPost:           true,
			exclusionsStatus:     http.StatusOK,
			exclusionsBody:       `[{"id":12,"tmdbId":999,"movieTitle":"Other Movie"}]`,
			expectedDeletedExcls: nil,
		},
		{
			name:                 "exclusion GET failure is best-effort and non-blocking",
			lookupResponse:       `[{"tmdbId":550,"title":"Fight Club"}]`,
			expectPost:           true,
			exclusionsStatus:     http.StatusInternalServerError,
			exclusionsBody:       `{"error":"boom"}`,
			expectedDeletedExcls: nil,
		},
		{
			name:                 "exclusion DELETE failure is best-effort and non-blocking",
			lookupResponse:       `[{"tmdbId":550,"title":"Fight Club"}]`,
			expectPost:           true,
			exclusionsStatus:     http.StatusOK,
			exclusionsBody:       `[{"id":11,"tmdbId":550,"movieTitle":"Fight Club"}]`,
			deleteExclStatus:     http.StatusInternalServerError,
			expectedDeletedExcls: []string{"/api/v3/exclusions/11"},
		},
		{
			name:                 "exclusion malformed JSON is best-effort and non-blocking",
			lookupResponse:       `[{"tmdbId":550,"title":"Fight Club"}]`,
			expectPost:           true,
			exclusionsStatus:     http.StatusOK,
			exclusionsBody:       `not-json`,
			expectedDeletedExcls: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var postCalled bool
			var exclusionsFetched bool
			var deletedExclusions []string

			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/api/v3/movie/lookup":
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(tc.lookupResponse))
				case r.Method == http.MethodPost && r.URL.Path == "/api/v3/movie":
					postCalled = true
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write([]byte(`{"id":42,"tmdbId":550,"title":"Fight Club"}`))
				case r.Method == http.MethodGet && r.URL.Path == "/api/v3/exclusions":
					exclusionsFetched = true
					w.WriteHeader(tc.exclusionsStatus)
					_, _ = w.Write([]byte(tc.exclusionsBody))
				case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v3/exclusions/"):
					deletedExclusions = append(deletedExclusions, r.URL.Path)
					status := tc.deleteExclStatus
					if status == 0 {
						status = http.StatusOK
					}
					w.WriteHeader(status)
				default:
					http.NotFound(w, r)
				}
			}))
			defer ts.Close()

			cfg := &config.Config{
				RadarrURL:    ts.URL,
				RadarrAPIKey: "radarr-key-push",
			}

			db := testutil.NewTestDB(t)
			defer db.Close()
			settingsRepo := repository.NewSettingRepository(db)
			titlesRepo := repository.NewTitleRepository(db)

			tmdbID := int64(550)
			titleID := testutil.CreateTitle(t, db, &model.Title{
				Type:        model.TitleTypeMovie,
				Year:        1999,
				Status:      model.TitleStatusCompleted,
				MatchStatus: model.MatchStatusConfirmed,
				TMDBID:      &tmdbID,
			}, []model.TitleName{{Name: "Fight Club", Language: "en", IsPrimary: true}})

			arrSvc := service.NewArrService(cfg, settingsRepo, titlesRepo, db)

			arrID, err := arrSvc.PushTitle(context.Background(), titleID, service.PushPayload{
				Monitored:      true,
				Search:         true,
				RootFolder:     "/movies",
				QualityProfile: 1,
			})
			require.NoError(t, err)
			assert.Equal(t, int64(42), arrID)
			assert.Equal(t, tc.expectPost, postCalled)
			assert.True(t, exclusionsFetched, fmt.Sprintf("GET /api/v3/exclusions must be called (%s)", tc.name))
			assert.Equal(t, tc.expectedDeletedExcls, deletedExclusions)

			after, err := titlesRepo.GetByID(titleID)
			require.NoError(t, err)
			require.NotNil(t, after.RadarrID)
			assert.Equal(t, int64(42), *after.RadarrID)
		})
	}
}

func TestArrService_ReconcileLibrary(t *testing.T) {
	radarrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/movie":
			_, _ = w.Write([]byte(`[{"id": 101, "tmdbId": 550, "hasFile": true}]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer radarrServer.Close()

	sonarrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/series":
			_, _ = w.Write([]byte(`[{"id": 202, "tvdbId": 81189}]`))
		case "/api/v3/episode":
			_, _ = w.Write([]byte(`[{"seasonNumber": 1, "episodeNumber": 1, "hasFile": true}]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer sonarrServer.Close()

	db := testutil.NewTestDB(t)
	settingsRepo := repository.NewSettingRepository(db)
	titlesRepo := repository.NewTitleRepository(db)
	epRepo := repository.NewEpisodeRepository(db)
	cfg := &config.Config{
		RadarrURL:    radarrServer.URL,
		RadarrAPIKey: "r-key",
		SonarrURL:    sonarrServer.URL,
		SonarrAPIKey: "s-key",
	}

	// 1. Movie missing radarr_id and downloaded_at
	tmdbMovie := int64(550)
	movieID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 1999, Status: model.TitleStatusPlanToWatch, MatchStatus: model.MatchStatusConfirmed, TMDBID: &tmdbMovie,
	}, []model.TitleName{{Name: "Fight Club", Language: "en", IsPrimary: true}})

	// 2. Orphan movie no longer in Radarr
	orphanRadarrID := int64(999)
	orphanTMDB := int64(99999)
	orphanID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 2020, Status: model.TitleStatusPlanToWatch, MatchStatus: model.MatchStatusConfirmed, TMDBID: &orphanTMDB, RadarrID: &orphanRadarrID,
	}, []model.TitleName{{Name: "Removed Movie", Language: "en", IsPrimary: true}})

	// 3. Series missing sonarr_id + episode 1 downloaded
	tvdbSeries := int64(81189)
	seriesID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeSeries, Year: 2008, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed, TVDBID: &tvdbSeries,
	}, []model.TitleName{{Name: "Breaking Bad", Language: "en", IsPrimary: true}})
	s1 := testutil.GetOrCreateSeason(t, db, seriesID, 1)
	testutil.SeedEpisode(t, db, s1.ID, 1, "2008-01-20", false)

	arrSvc := service.NewArrService(cfg, settingsRepo, titlesRepo, db)
	summary, err := arrSvc.ReconcileLibrary(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, summary.MoviesLinked)
	assert.Equal(t, 1, summary.MoviesCleared)
	assert.Equal(t, 1, summary.SeriesLinked)
	assert.Equal(t, 1, summary.EpisodesUpdated)

	m, err := titlesRepo.GetByID(movieID)
	require.NoError(t, err)
	require.NotNil(t, m.RadarrID)
	assert.Equal(t, int64(101), *m.RadarrID)
	assert.NotNil(t, m.DownloadedAt)

	orphan, err := titlesRepo.GetByID(orphanID)
	require.NoError(t, err)
	assert.Nil(t, orphan.RadarrID)

	sr, err := titlesRepo.GetByID(seriesID)
	require.NoError(t, err)
	require.NotNil(t, sr.SonarrID)
	assert.Equal(t, int64(202), *sr.SonarrID)

	eps, err := epRepo.GetBySeasonID(s1.ID)
	require.NoError(t, err)
	require.Len(t, eps, 1)
	assert.NotNil(t, eps[0].DownloadedAt)
}

func TestArrService_GetTitleArrDetails_ExtendedStatusAndSeasons(t *testing.T) {
	t.Run("Radarr movie includes status and leaves seasons nil", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodGet && r.URL.Path == "/api/v3/movie/42" {
				_, _ = w.Write([]byte(`{"id":42,"titleSlug":"dune-42","status":"released","monitored":true,"qualityProfileId":2,"rootFolderPath":"/movies","hasFile":true,"sizeOnDisk":5368709120}`))
				return
			}
			http.NotFound(w, r)
		}))
		defer ts.Close()

		db := testutil.NewTestDB(t)
		defer db.Close()
		radarrID := int64(42)
		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2021,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			RadarrID:    &radarrID,
		}, []model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}})

		arrSvc := service.NewArrService(&config.Config{RadarrURL: ts.URL, RadarrAPIKey: "r-key"}, repository.NewSettingRepository(db), repository.NewTitleRepository(db), db)
		details, err := arrSvc.GetTitleArrDetails(context.Background(), titleID)
		require.NoError(t, err)
		assert.Equal(t, "radarr", details.App)
		assert.True(t, details.Exists)
		assert.Equal(t, "released", details.Status)
		assert.True(t, details.HasFile)
		assert.Equal(t, int64(5368709120), details.SizeOnDisk)
		assert.Equal(t, 0, details.EpisodeFileCount)
		assert.Equal(t, 0, details.TotalEpisodeCount)
		assert.Nil(t, details.Seasons)
	})

	t.Run("Sonarr series extracts status, statistics with episodeCount fallback, and sorted seasons", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodGet && r.URL.Path == "/api/v3/series/88" {
				_, _ = w.Write([]byte(`{
					"id": 88,
					"titleSlug": "frieren",
					"status": "continuing",
					"monitored": true,
					"qualityProfileId": 4,
					"path": "/tv/Frieren",
					"statistics": {
						"episodeFileCount": 28,
						"episodeCount": 32,
						"totalEpisodeCount": 0,
						"sizeOnDisk": 42000000000
					},
					"seasons": [
						{"seasonNumber": 2, "monitored": true, "statistics": {"episodeFileCount": 0, "totalEpisodeCount": 4, "sizeOnDisk": 0}},
						{"seasonNumber": 0, "monitored": false, "statistics": {"episodeFileCount": 1, "totalEpisodeCount": 2, "sizeOnDisk": 500000000}},
						{"seasonNumber": 1, "monitored": true, "statistics": {"episodeFileCount": 27, "episodeCount": 28, "sizeOnDisk": 41500000000}}
					]
				}`))
				return
			}
			http.NotFound(w, r)
		}))
		defer ts.Close()

		db := testutil.NewTestDB(t)
		defer db.Close()
		sonarrID := int64(88)
		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2023,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			SonarrID:    &sonarrID,
		}, []model.TitleName{{Name: "Frieren", Language: "en", IsPrimary: true}})

		arrSvc := service.NewArrService(&config.Config{SonarrURL: ts.URL, SonarrAPIKey: "s-key"}, repository.NewSettingRepository(db), repository.NewTitleRepository(db), db)
		details, err := arrSvc.GetTitleArrDetails(context.Background(), titleID)
		require.NoError(t, err)
		assert.Equal(t, "sonarr", details.App)
		assert.True(t, details.Exists)
		assert.Equal(t, int64(88), details.ArrID)
		assert.Equal(t, "continuing", details.Status)
		assert.Equal(t, ts.URL+"/series/frieren", details.WebURL)
		assert.Equal(t, "/tv/Frieren", details.RootFolderPath)
		assert.True(t, details.HasFile)
		assert.Equal(t, int64(42000000000), details.SizeOnDisk)
		assert.Equal(t, 28, details.EpisodeFileCount)
		assert.Equal(t, 32, details.TotalEpisodeCount)

		require.Len(t, details.Seasons, 3)
		assert.Equal(t, service.ArrSeasonDetails{SeasonNumber: 0, Monitored: false, EpisodeFileCount: 1, TotalEpisodeCount: 2, SizeOnDisk: 500000000}, details.Seasons[0])
		assert.Equal(t, service.ArrSeasonDetails{SeasonNumber: 1, Monitored: true, EpisodeFileCount: 27, TotalEpisodeCount: 28, SizeOnDisk: 41500000000}, details.Seasons[1])
		assert.Equal(t, service.ArrSeasonDetails{SeasonNumber: 2, Monitored: true, EpisodeFileCount: 0, TotalEpisodeCount: 4, SizeOnDisk: 0}, details.Seasons[2])
	})

	t.Run("Boundary: Sonarr series without files or seasons", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodGet && r.URL.Path == "/api/v3/series/89" {
				_, _ = w.Write([]byte(`{"id":89,"titleSlug":"upcoming-show","status":"upcoming","monitored":false,"qualityProfileId":1,"rootFolderPath":"/tv","statistics":{"episodeFileCount":0,"episodeCount":10}}`))
				return
			}
			http.NotFound(w, r)
		}))
		defer ts.Close()

		db := testutil.NewTestDB(t)
		defer db.Close()
		sonarrID := int64(89)
		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2026,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
			SonarrID:    &sonarrID,
		}, []model.TitleName{{Name: "Upcoming Show", Language: "en", IsPrimary: true}})

		arrSvc := service.NewArrService(&config.Config{SonarrURL: ts.URL, SonarrAPIKey: "s-key"}, repository.NewSettingRepository(db), repository.NewTitleRepository(db), db)
		details, err := arrSvc.GetTitleArrDetails(context.Background(), titleID)
		require.NoError(t, err)
		assert.True(t, details.Exists)
		assert.Equal(t, "upcoming", details.Status)
		assert.False(t, details.HasFile)
		assert.Equal(t, 0, details.EpisodeFileCount)
		assert.Equal(t, 10, details.TotalEpisodeCount)
		assert.Empty(t, details.Seasons)
	})
}

func TestArrService_DeleteSeriesFromSonarr_FullCleanup(t *testing.T) {
	cases := []struct {
		name                   string
		deleteFiles            bool
		addImportListExclusion bool
		statusCode             int
		arrIgnored             bool
		preExistingDeletedAt   bool
		expectedQuery          string
		expectDeletedAtSet     bool
	}{
		{
			name:                   "200 OK with flags true sets sonarr_deleted_at and clears title and episode downloaded_at",
			deleteFiles:            true,
			addImportListExclusion: true,
			statusCode:             http.StatusOK,
			arrIgnored:             false,
			expectedQuery:          "/api/v3/series/88?deleteFiles=true&addImportListExclusion=true",
			expectDeletedAtSet:     true,
		},
		{
			name:                   "204 No Content with exclusion false clears sonarr_deleted_at and preserves arr_ignored",
			deleteFiles:            false,
			addImportListExclusion: false,
			statusCode:             http.StatusNoContent,
			arrIgnored:             true,
			preExistingDeletedAt:   true,
			expectedQuery:          "/api/v3/series/88?deleteFiles=false&addImportListExclusion=false",
			expectDeletedAtSet:     false,
		},
		{
			name:                   "404 Not Found still cleans up local DB",
			deleteFiles:            true,
			addImportListExclusion: true,
			statusCode:             http.StatusNotFound,
			arrIgnored:             false,
			expectedQuery:          "/api/v3/series/88?deleteFiles=true&addImportListExclusion=true",
			expectDeletedAtSet:     true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var requestedPath string
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requestedPath = r.URL.String()
				if r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v3/series/88") {
					w.WriteHeader(tc.statusCode)
					return
				}
				http.NotFound(w, r)
			}))
			defer ts.Close()

			db := testutil.NewTestDB(t)
			defer db.Close()
			settingsRepo := repository.NewSettingRepository(db)
			titlesRepo := repository.NewTitleRepository(db)
			watchEventRepo := repository.NewWatchEventRepository(db)

			sonarrID := int64(88)
			rating := 8
			notes := "Keep my notes"
			titleID := testutil.CreateTitle(t, db, &model.Title{
				Type:        model.TitleTypeSeries,
				Year:        2024,
				Status:      model.TitleStatusWatching,
				MatchStatus: model.MatchStatusConfirmed,
				MyRating:    &rating,
				SonarrID:    &sonarrID,
				ArrIgnored:  tc.arrIgnored,
			}, []model.TitleName{{Name: "Cleanup Series", Language: "en", IsPrimary: true}})

			upd := repository.TitleUpdate{
				SetDownloadedAt: true,
				PersonalNotes:   &notes,
			}
			if tc.preExistingDeletedAt {
				upd.SetSonarrDeletedAt = true
			}
			testutil.UpdateTitle(t, db, titleID, upd)

			s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)
			s2 := testutil.GetOrCreateSeason(t, db, titleID, 2)
			ep1 := testutil.GetOrCreateEpisode(t, db, s1.ID, 1)
			ep2 := testutil.GetOrCreateEpisode(t, db, s2.ID, 1)

			dlTime := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)
			require.NoError(t, database.WithTx(db, func(tx *sql.Tx) error {
				ew := repository.NewEpisodeWriter(tx)
				if err := ew.MarkDownloaded(context.Background(), ep1.ID, dlTime); err != nil {
					return err
				}
				if err := ew.MarkDownloaded(context.Background(), ep2.ID, dlTime); err != nil {
					return err
				}
				_, err := repository.NewWatchEventWriter(tx).Create(context.Background(), &model.WatchEvent{
					TitleID:   titleID,
					EpisodeID: &ep1.ID,
					Source:    model.WatchEventSourceManual,
				})
				return err
			}))

			before, err := titlesRepo.GetByID(titleID)
			require.NoError(t, err)
			require.NotNil(t, before.DownloadedAt)
			require.NotNil(t, before.Seasons[0].Episodes[0].DownloadedAt)
			require.NotNil(t, before.Seasons[1].Episodes[0].DownloadedAt)

			arrSvc := service.NewArrService(&config.Config{SonarrURL: ts.URL, SonarrAPIKey: "s-key"}, settingsRepo, titlesRepo, db)
			err = arrSvc.DeleteSeriesFromSonarr(context.Background(), service.SonarrDeletePayload{
				TitleID:                titleID,
				SonarrID:               &sonarrID,
				DeleteFiles:            tc.deleteFiles,
				AddImportListExclusion: tc.addImportListExclusion,
			})
			require.NoError(t, err)
			assert.Equal(t, tc.expectedQuery, requestedPath)

			after, err := titlesRepo.GetByID(titleID)
			require.NoError(t, err)
			assert.Nil(t, after.SonarrID, "sonarr_id must be cleared")
			assert.Nil(t, after.DownloadedAt, "title downloaded_at must be cleared")
			if tc.expectDeletedAtSet {
				assert.NotNil(t, after.SonarrDeletedAt, "sonarr_deleted_at must be set when excluded")
			} else {
				assert.Nil(t, after.SonarrDeletedAt, "sonarr_deleted_at must be cleared when not excluded")
			}
			for _, season := range after.Seasons {
				for _, ep := range season.Episodes {
					assert.Nil(t, ep.DownloadedAt, "episode downloaded_at must be cleared")
				}
			}

			assert.Equal(t, model.TitleStatusWatching, after.Status, "status must be preserved")
			require.NotNil(t, after.MyRating)
			assert.Equal(t, 8, *after.MyRating, "my_rating must be preserved")
			require.NotNil(t, after.PersonalNotes)
			assert.Equal(t, "Keep my notes", *after.PersonalNotes, "personal_notes must be preserved")
			assert.Equal(t, tc.arrIgnored, after.ArrIgnored, "arr_ignored must be preserved")

			evCount, err := watchEventRepo.CountByTitleID(titleID)
			require.NoError(t, err)
			assert.Equal(t, 1, evCount, "watch_events must be preserved")
		})
	}
}

func TestArrService_DeleteSeriesFromSonarr_LookupByTVDB(t *testing.T) {
	cases := []struct {
		name               string
		seriesEndpointBody string
		lookupEndpointBody string
		lookupStatus       int
		expectDeleteCalled bool
	}{
		{
			name:               "found via primary series?tvdbId endpoint",
			seriesEndpointBody: `[{"id":99,"title":"Found Series"}]`,
			expectDeleteCalled: true,
		},
		{
			name:               "primary empty, found via series/lookup fallback",
			seriesEndpointBody: `[]`,
			lookupEndpointBody: `[{"id":99,"tvdbId":67890,"title":"Found Series"}]`,
			lookupStatus:       http.StatusOK,
			expectDeleteCalled: true,
		},
		{
			name:               "missing in Sonarr (200 [] on both) cleans up local DB",
			seriesEndpointBody: `[]`,
			lookupEndpointBody: `[]`,
			lookupStatus:       http.StatusOK,
			expectDeleteCalled: false,
		},
		{
			name:               "missing in Sonarr (200 [] + entry without id) cleans up local DB",
			seriesEndpointBody: `[]`,
			lookupEndpointBody: `[{"tvdbId":67890,"title":"Unadded Series"}]`,
			lookupStatus:       http.StatusOK,
			expectDeleteCalled: false,
		},
		{
			name:               "missing in Sonarr (200 [] + 404 lookup) cleans up local DB",
			seriesEndpointBody: `[]`,
			lookupStatus:       http.StatusNotFound,
			expectDeleteCalled: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var deleteCalled bool
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/api/v3/series":
					assert.Equal(t, "67890", r.URL.Query().Get("tvdbId"))
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(tc.seriesEndpointBody))
				case r.Method == http.MethodGet && r.URL.Path == "/api/v3/series/lookup":
					assert.Equal(t, "tvdb:67890", r.URL.Query().Get("term"))
					status := tc.lookupStatus
					if status == 0 {
						status = http.StatusOK
					}
					w.WriteHeader(status)
					if tc.lookupEndpointBody != "" {
						_, _ = w.Write([]byte(tc.lookupEndpointBody))
					}
				case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v3/series/99"):
					deleteCalled = true
					w.WriteHeader(http.StatusOK)
				default:
					http.NotFound(w, r)
				}
			}))
			defer ts.Close()

			db := testutil.NewTestDB(t)
			defer db.Close()
			titlesRepo := repository.NewTitleRepository(db)

			staleSonarrID := int64(0)
			tvdbID := int64(67890)
			titleID := testutil.CreateTitle(t, db, &model.Title{
				Type:        model.TitleTypeSeries,
				Year:        2024,
				Status:      model.TitleStatusWatching,
				MatchStatus: model.MatchStatusConfirmed,
				TVDBID:      &tvdbID,
				SonarrID:    &staleSonarrID,
			}, []model.TitleName{{Name: "Lookup Series", Language: "en", IsPrimary: true}})
			testutil.UpdateTitle(t, db, titleID, repository.TitleUpdate{SetDownloadedAt: true})
			s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)
			ep1 := testutil.GetOrCreateEpisode(t, db, s1.ID, 1)
			require.NoError(t, database.WithTx(db, func(tx *sql.Tx) error {
				return repository.NewEpisodeWriter(tx).MarkDownloaded(context.Background(), ep1.ID, time.Now().UTC())
			}))

			arrSvc := service.NewArrService(&config.Config{SonarrURL: ts.URL, SonarrAPIKey: "s-key"}, repository.NewSettingRepository(db), titlesRepo, db)
			err := arrSvc.DeleteSeriesFromSonarr(context.Background(), service.SonarrDeletePayload{
				TitleID:                titleID,
				TVDBID:                 &tvdbID,
				DeleteFiles:            true,
				AddImportListExclusion: true,
			})
			require.NoError(t, err)
			assert.Equal(t, tc.expectDeleteCalled, deleteCalled)

			after, err := titlesRepo.GetByID(titleID)
			require.NoError(t, err)
			assert.Nil(t, after.SonarrID)
			assert.Nil(t, after.DownloadedAt)
			assert.NotNil(t, after.SonarrDeletedAt)
			assert.Nil(t, after.Seasons[0].Episodes[0].DownloadedAt)
		})
	}
}

func TestArrService_DeleteSeriesFromSonarr_ErrorsPreserveDB(t *testing.T) {
	sonarrID := int64(77)
	tvdbID := int64(67890)

	cases := []struct {
		name         string
		payload      func(titleID int64) service.SonarrDeletePayload
		unconfigured bool
		networkErr   bool
		handler      http.HandlerFunc
		errContains  string
	}{
		{
			name: "DELETE returns 500",
			payload: func(titleID int64) service.SonarrDeletePayload {
				return service.SonarrDeletePayload{TitleID: titleID, SonarrID: &sonarrID, DeleteFiles: true}
			},
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"message":"Sonarr failure"}`))
			},
			errContains: "sonarr delete returned 500",
		},
		{
			name: "DELETE returns 401",
			payload: func(titleID int64) service.SonarrDeletePayload {
				return service.SonarrDeletePayload{TitleID: titleID, SonarrID: &sonarrID, DeleteFiles: true}
			},
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"message":"Unauthorized"}`))
			},
			errContains: "sonarr delete returned 401",
		},
		{
			name: "DELETE fails when Sonarr is unconfigured",
			payload: func(titleID int64) service.SonarrDeletePayload {
				return service.SonarrDeletePayload{TitleID: titleID, SonarrID: &sonarrID, DeleteFiles: true}
			},
			unconfigured: true,
			errContains:  "not configured",
		},
		{
			name: "DELETE network error preserves DB",
			payload: func(titleID int64) service.SonarrDeletePayload {
				return service.SonarrDeletePayload{TitleID: titleID, SonarrID: &sonarrID, DeleteFiles: true}
			},
			networkErr:  true,
			errContains: "delete series from sonarr",
		},
		{
			name: "fallback lookup fails when Sonarr is unconfigured",
			payload: func(titleID int64) service.SonarrDeletePayload {
				return service.SonarrDeletePayload{TitleID: titleID, TVDBID: &tvdbID, DeleteFiles: true}
			},
			unconfigured: true,
			errContains:  "not configured",
		},
		{
			name: "fallback lookup network error preserves DB",
			payload: func(titleID int64) service.SonarrDeletePayload {
				return service.SonarrDeletePayload{TitleID: titleID, TVDBID: &tvdbID, DeleteFiles: true}
			},
			networkErr:  true,
			errContains: "lookup in sonarr",
		},
		{
			name: "fallback primary lookup returns 500",
			payload: func(titleID int64) service.SonarrDeletePayload {
				return service.SonarrDeletePayload{TitleID: titleID, TVDBID: &tvdbID, DeleteFiles: true}
			},
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"message":"Boom"}`))
			},
			errContains: "500",
		},
		{
			name: "fallback secondary lookup returns 500",
			payload: func(titleID int64) service.SonarrDeletePayload {
				return service.SonarrDeletePayload{TitleID: titleID, TVDBID: &tvdbID, DeleteFiles: true}
			},
			handler: func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v3/series" {
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(`[]`))
					return
				}
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"message":"Lookup boom"}`))
			},
			errContains: "500",
		},
		{
			name: "fallback primary lookup returns malformed JSON",
			payload: func(titleID int64) service.SonarrDeletePayload {
				return service.SonarrDeletePayload{TitleID: titleID, TVDBID: &tvdbID, DeleteFiles: true}
			},
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`<html>login</html>`))
			},
			errContains: "decode sonarr lookup",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{}
			if tc.networkErr {
				ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
				ts.Close()
				cfg.SonarrURL = ts.URL
				cfg.SonarrAPIKey = "s-key"
			} else if !tc.unconfigured {
				ts := httptest.NewServer(tc.handler)
				defer ts.Close()
				cfg.SonarrURL = ts.URL
				cfg.SonarrAPIKey = "s-key"
			}

			db := testutil.NewTestDB(t)
			defer db.Close()
			titlesRepo := repository.NewTitleRepository(db)

			titleID := testutil.CreateTitle(t, db, &model.Title{
				Type:        model.TitleTypeSeries,
				Year:        2024,
				Status:      model.TitleStatusWatching,
				MatchStatus: model.MatchStatusConfirmed,
				SonarrID:    &sonarrID,
				TVDBID:      &tvdbID,
			}, []model.TitleName{{Name: "Error Series", Language: "en", IsPrimary: true}})
			testutil.UpdateTitle(t, db, titleID, repository.TitleUpdate{SetDownloadedAt: true})
			s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)
			ep1 := testutil.GetOrCreateEpisode(t, db, s1.ID, 1)
			require.NoError(t, database.WithTx(db, func(tx *sql.Tx) error {
				return repository.NewEpisodeWriter(tx).MarkDownloaded(context.Background(), ep1.ID, time.Now().UTC())
			}))

			arrSvc := service.NewArrService(cfg, repository.NewSettingRepository(db), titlesRepo, db)
			err := arrSvc.DeleteSeriesFromSonarr(context.Background(), tc.payload(titleID))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.errContains)

			after, err := titlesRepo.GetByID(titleID)
			require.NoError(t, err)
			require.NotNil(t, after.SonarrID, "sonarr_id must remain untouched on error")
			assert.Equal(t, sonarrID, *after.SonarrID)
			assert.NotNil(t, after.DownloadedAt, "title downloaded_at must remain untouched on error")
			assert.Nil(t, after.SonarrDeletedAt, "sonarr_deleted_at must remain untouched on error")
			assert.NotNil(t, after.Seasons[0].Episodes[0].DownloadedAt, "episode downloaded_at must remain untouched on error")
		})
	}
}

func TestArrService_DeleteSeriesFromSonarr_PropagatesDBErrorAndWithoutIDs(t *testing.T) {
	t.Run("propagates write DB error instead of swallowing it", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer ts.Close()

		db := testutil.NewTestDB(t)
		titlesRepo := repository.NewTitleRepository(db)
		sonarrID := int64(88)
		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2024,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			SonarrID:    &sonarrID,
		}, []model.TitleName{{Name: "DB Err Series", Language: "en", IsPrimary: true}})

		arrSvc := service.NewArrService(&config.Config{SonarrURL: ts.URL, SonarrAPIKey: "s-key"}, repository.NewSettingRepository(db), titlesRepo, db)
		require.NoError(t, db.Close())

		err := arrSvc.DeleteSeriesFromSonarr(context.Background(), service.SonarrDeletePayload{
			TitleID:                titleID,
			SonarrID:               &sonarrID,
			DeleteFiles:            true,
			AddImportListExclusion: true,
		})
		require.Error(t, err)
	})

	t.Run("without SonarrID or TVDBID cleans up local state", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		defer db.Close()
		titlesRepo := repository.NewTitleRepository(db)
		sonarrID := int64(88)
		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2024,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			SonarrID:    &sonarrID,
		}, []model.TitleName{{Name: "No IDs Series", Language: "en", IsPrimary: true}})
		testutil.UpdateTitle(t, db, titleID, repository.TitleUpdate{SetDownloadedAt: true})
		s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)
		ep1 := testutil.GetOrCreateEpisode(t, db, s1.ID, 1)
		require.NoError(t, database.WithTx(db, func(tx *sql.Tx) error {
			return repository.NewEpisodeWriter(tx).MarkDownloaded(context.Background(), ep1.ID, time.Now().UTC())
		}))

		arrSvc := service.NewArrService(&config.Config{}, repository.NewSettingRepository(db), titlesRepo, db)
		err := arrSvc.DeleteSeriesFromSonarr(context.Background(), service.SonarrDeletePayload{
			TitleID:                titleID,
			AddImportListExclusion: false,
		})
		require.NoError(t, err)

		after, err := titlesRepo.GetByID(titleID)
		require.NoError(t, err)
		assert.Nil(t, after.SonarrID)
		assert.Nil(t, after.DownloadedAt)
		assert.Nil(t, after.SonarrDeletedAt)
		assert.Nil(t, after.Seasons[0].Episodes[0].DownloadedAt)
	})
}

func TestArrService_UpdateSonarrSeasonMonitoring(t *testing.T) {
	t.Run("nominal: toggles season 0 Specials and returns PUT response state while preserving payload", func(t *testing.T) {
		var putPayload map[string]interface{}
		getCalls := 0
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodGet && r.URL.Path == "/api/v3/series/88" {
				getCalls++
				_, _ = w.Write([]byte(`{
					"id": 88,
					"title": "Test Show",
					"titleSlug": "test-show",
					"tvdbId": 12345,
					"status": "continuing",
					"monitored": true,
					"qualityProfileId": 3,
					"path": "/tv/Test Show",
					"statistics": {"episodeFileCount": 5, "totalEpisodeCount": 12, "sizeOnDisk": 10000},
					"seasons": [
						{"seasonNumber": 0, "monitored": false, "statistics": {"episodeFileCount": 0, "totalEpisodeCount": 2, "sizeOnDisk": 0}},
						{"seasonNumber": 1, "monitored": true, "statistics": {"episodeFileCount": 5, "totalEpisodeCount": 10, "sizeOnDisk": 10000}}
					]
				}`))
				return
			}
			if r.Method == http.MethodPut && r.URL.Path == "/api/v3/series" {
				body, err := io.ReadAll(r.Body)
				require.NoError(t, err)
				require.NoError(t, json.Unmarshal(body, &putPayload))
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(body)
				return
			}
			http.NotFound(w, r)
		}))
		defer ts.Close()

		db := testutil.NewTestDB(t)
		defer db.Close()
		sonarrID := int64(88)
		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2024,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			SonarrID:    &sonarrID,
		}, []model.TitleName{{Name: "Test Show", Language: "en", IsPrimary: true}})

		arrSvc := service.NewArrService(&config.Config{SonarrURL: ts.URL, SonarrAPIKey: "s-key"}, repository.NewSettingRepository(db), repository.NewTitleRepository(db), db)
		details, err := arrSvc.UpdateSonarrSeasonMonitoring(context.Background(), titleID, 0, true)
		require.NoError(t, err)
		assert.Equal(t, 1, getCalls, "should decode PUT response without extra GET")
		assert.Equal(t, "Test Show", putPayload["title"])
		assert.Equal(t, float64(3), putPayload["qualityProfileId"])
		assert.Equal(t, "/tv/Test Show", putPayload["path"])

		require.Len(t, details.Seasons, 2)
		assert.True(t, details.Seasons[0].Monitored, "season 0 must now be monitored")
		assert.True(t, details.Seasons[1].Monitored, "season 1 must remain monitored")
	})

	t.Run("nominal: 202 Accepted without body re-fetches GetTitleArrDetails", func(t *testing.T) {
		season1Monitored := true
		getCalls := 0
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodGet && r.URL.Path == "/api/v3/series/88" {
				getCalls++
				_, _ = fmt.Fprintf(w, `{
					"id": 88,
					"titleSlug": "test-show",
					"status": "ended",
					"monitored": true,
					"qualityProfileId": 1,
					"rootFolderPath": "/tv",
					"seasons": [{"seasonNumber": 1, "monitored": %t, "statistics": {"episodeFileCount": 1, "totalEpisodeCount": 10, "sizeOnDisk": 100}}]
				}`, season1Monitored)
				return
			}
			if r.Method == http.MethodPut && r.URL.Path == "/api/v3/series" {
				season1Monitored = false
				w.WriteHeader(http.StatusAccepted)
				return
			}
			http.NotFound(w, r)
		}))
		defer ts.Close()

		db := testutil.NewTestDB(t)
		defer db.Close()
		sonarrID := int64(88)
		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2024,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			SonarrID:    &sonarrID,
		}, []model.TitleName{{Name: "Accepted Show", Language: "en", IsPrimary: true}})

		arrSvc := service.NewArrService(&config.Config{SonarrURL: ts.URL, SonarrAPIKey: "s-key"}, repository.NewSettingRepository(db), repository.NewTitleRepository(db), db)
		details, err := arrSvc.UpdateSonarrSeasonMonitoring(context.Background(), titleID, 1, false)
		require.NoError(t, err)
		assert.Equal(t, 2, getCalls)
		require.Len(t, details.Seasons, 1)
		assert.False(t, details.Seasons[0].Monitored)
	})

	t.Run("resolves by TVDB fallback and saves sonarr_id", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/api/v3/series" && r.URL.Query().Get("tvdbId") == "55555":
				_, _ = w.Write([]byte(`[{"id": 91}]`))
			case r.Method == http.MethodGet && r.URL.Path == "/api/v3/series/91":
				_, _ = w.Write([]byte(`{"id":91,"titleSlug":"fallback-show","monitored":true,"qualityProfileId":1,"rootFolderPath":"/tv","seasons":[{"seasonNumber":1,"monitored":true}]}`))
			case r.Method == http.MethodPut && r.URL.Path == "/api/v3/series":
				body, _ := io.ReadAll(r.Body)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(body)
			default:
				http.NotFound(w, r)
			}
		}))
		defer ts.Close()

		db := testutil.NewTestDB(t)
		defer db.Close()
		titlesRepo := repository.NewTitleRepository(db)
		tvdbID := int64(55555)
		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2024,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			TVDBID:      &tvdbID,
		}, []model.TitleName{{Name: "Fallback Show", Language: "en", IsPrimary: true}})

		arrSvc := service.NewArrService(&config.Config{SonarrURL: ts.URL, SonarrAPIKey: "s-key"}, repository.NewSettingRepository(db), titlesRepo, db)
		details, err := arrSvc.UpdateSonarrSeasonMonitoring(context.Background(), titleID, 1, false)
		require.NoError(t, err)
		assert.False(t, details.Seasons[0].Monitored)

		after, err := titlesRepo.GetByID(titleID)
		require.NoError(t, err)
		require.NotNil(t, after.SonarrID)
		assert.Equal(t, int64(91), *after.SonarrID)
	})

	t.Run("boundary: 404 clears stale sonarr_id and returns ErrArrEntryNotFound", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		}))
		defer ts.Close()

		db := testutil.NewTestDB(t)
		defer db.Close()
		titlesRepo := repository.NewTitleRepository(db)
		sonarrID := int64(88)
		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2024,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			SonarrID:    &sonarrID,
		}, []model.TitleName{{Name: "Stale Show", Language: "en", IsPrimary: true}})

		arrSvc := service.NewArrService(&config.Config{SonarrURL: ts.URL, SonarrAPIKey: "s-key"}, repository.NewSettingRepository(db), titlesRepo, db)
		_, err := arrSvc.UpdateSonarrSeasonMonitoring(context.Background(), titleID, 1, false)
		require.ErrorIs(t, err, service.ErrArrEntryNotFound)

		after, err := titlesRepo.GetByID(titleID)
		require.NoError(t, err)
		assert.Nil(t, after.SonarrID, "stale sonarr_id must be cleared on 404")
	})

	t.Run("boundary: missing season returns ErrArrSeasonNotFound without PUT", func(t *testing.T) {
		putCalled := false
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/api/v3/series/88" {
				_, _ = w.Write([]byte(`{"id":88,"seasons":[{"seasonNumber":1,"monitored":true}]}`))
				return
			}
			if r.Method == http.MethodPut {
				putCalled = true
			}
			http.NotFound(w, r)
		}))
		defer ts.Close()

		db := testutil.NewTestDB(t)
		defer db.Close()
		sonarrID := int64(88)
		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2024,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			SonarrID:    &sonarrID,
		}, []model.TitleName{{Name: "Missing Season Show", Language: "en", IsPrimary: true}})

		arrSvc := service.NewArrService(&config.Config{SonarrURL: ts.URL, SonarrAPIKey: "s-key"}, repository.NewSettingRepository(db), repository.NewTitleRepository(db), db)
		_, err := arrSvc.UpdateSonarrSeasonMonitoring(context.Background(), titleID, 99, false)
		require.ErrorIs(t, err, service.ErrArrSeasonNotFound)
		assert.False(t, putCalled)
	})

	t.Run("errors: missing title, movie type, unconfigured, and PUT 500 preserve DB", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/api/v3/series/88" {
				_, _ = w.Write([]byte(`{"id":88,"seasons":[{"seasonNumber":1,"monitored":true}]}`))
				return
			}
			if r.Method == http.MethodPut && r.URL.Path == "/api/v3/series" {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"message":"sonarr error"}`))
				return
			}
			http.NotFound(w, r)
		}))
		defer ts.Close()

		db := testutil.NewTestDB(t)
		defer db.Close()
		titlesRepo := repository.NewTitleRepository(db)

		movieID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2024,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Movie", Language: "en", IsPrimary: true}})

		sonarrID := int64(88)
		seriesID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2024,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			SonarrID:    &sonarrID,
		}, []model.TitleName{{Name: "PUT Fail Show", Language: "en", IsPrimary: true}})

		noIDSeries := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2024,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "No ID Show", Language: "en", IsPrimary: true}})

		arrSvc := service.NewArrService(&config.Config{SonarrURL: ts.URL, SonarrAPIKey: "s-key"}, repository.NewSettingRepository(db), titlesRepo, db)

		_, err := arrSvc.UpdateSonarrSeasonMonitoring(context.Background(), 999999, 1, false)
		require.ErrorIs(t, err, sql.ErrNoRows)

		_, err = arrSvc.UpdateSonarrSeasonMonitoring(context.Background(), seriesID, -1, false)
		require.Error(t, err)

		_, err = arrSvc.UpdateSonarrSeasonMonitoring(context.Background(), movieID, 1, false)
		require.Error(t, err)

		_, err = arrSvc.UpdateSonarrSeasonMonitoring(context.Background(), noIDSeries, 1, false)
		require.ErrorIs(t, err, service.ErrArrEntryNotFound)

		_, err = arrSvc.UpdateSonarrSeasonMonitoring(context.Background(), seriesID, 1, false)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "sonarr update returned 500")

		after, err := titlesRepo.GetByID(seriesID)
		require.NoError(t, err)
		require.NotNil(t, after.SonarrID)
		assert.Equal(t, int64(88), *after.SonarrID)
	})
}

func TestArrService_SearchTitleInArr(t *testing.T) {
	t.Run("nominal: triggers MoviesSearch and SeriesSearch without mutating DB or Arr options", func(t *testing.T) {
		var commands []map[string]interface{}
		var putCalled bool
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
				_, _ = w.Write([]byte(`[{"id": 99}]`))
				return
			}
			http.NotFound(w, r)
		}))
		defer ts.Close()

		db := testutil.NewTestDB(t)
		defer db.Close()
		titlesRepo := repository.NewTitleRepository(db)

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
			RadarrURL:    ts.URL,
			RadarrAPIKey: "r-key",
			SonarrURL:    ts.URL,
			SonarrAPIKey: "s-key",
		}, repository.NewSettingRepository(db), titlesRepo, db)

		require.NoError(t, arrSvc.SearchTitleInArr(context.Background(), movieID))
		require.NoError(t, arrSvc.SearchTitleInArr(context.Background(), seriesID))
		assert.False(t, putCalled)

		require.Len(t, commands, 2)
		assert.Equal(t, "MoviesSearch", commands[0]["name"])
		assert.Equal(t, []interface{}{float64(42)}, commands[0]["movieIds"])
		assert.Equal(t, "SeriesSearch", commands[1]["name"])
		assert.Equal(t, float64(99), commands[1]["seriesId"])

		// Trackarr title state remains untouched when resolved via TVDB lookup.
		afterSeries, err := titlesRepo.GetByID(seriesID)
		require.NoError(t, err)
		assert.Nil(t, afterSeries.SonarrID)
	})

	t.Run("boundary and error: missing entry, missing title, unconfigured, and command failure", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				_, _ = w.Write([]byte(`[]`))
				return
			}
			if r.Method == http.MethodPost && r.URL.Path == "/api/v3/command" {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"message":"command failed"}`))
				return
			}
			http.NotFound(w, r)
		}))
		defer ts.Close()

		db := testutil.NewTestDB(t)
		defer db.Close()
		titlesRepo := repository.NewTitleRepository(db)

		tvdbMissing := int64(8888)
		missingInSonarrID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2024,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
			TVDBID:      &tvdbMissing,
		}, []model.TitleName{{Name: "Unlinked Show", Language: "en", IsPrimary: true}})

		noIDsTitle := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2024,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "No IDs Movie", Language: "en", IsPrimary: true}})

		sonarrID := int64(88)
		commandFailSeries := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2024,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			SonarrID:    &sonarrID,
		}, []model.TitleName{{Name: "Cmd Fail Series", Language: "en", IsPrimary: true}})

		arrSvc := service.NewArrService(&config.Config{SonarrURL: ts.URL, SonarrAPIKey: "s-key"}, repository.NewSettingRepository(db), titlesRepo, db)

		err := arrSvc.SearchTitleInArr(context.Background(), 999999)
		require.ErrorIs(t, err, sql.ErrNoRows)

		err = arrSvc.SearchTitleInArr(context.Background(), missingInSonarrID)
		require.ErrorIs(t, err, service.ErrArrEntryNotFound)

		err = arrSvc.SearchTitleInArr(context.Background(), noIDsTitle)
		require.ErrorIs(t, err, service.ErrArrEntryNotFound)

		err = arrSvc.SearchTitleInArr(context.Background(), commandFailSeries)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "sonarr search command returned 500")

		// Unconfigured instance returns config error.
		unconfiguredSvc := service.NewArrService(&config.Config{}, repository.NewSettingRepository(db), titlesRepo, db)
		err = unconfiguredSvc.SearchTitleInArr(context.Background(), commandFailSeries)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not configured")
	})
}

func TestArrService_GetActiveQueue(t *testing.T) {
	t.Run("nominal parallel fetch and title reconciliation", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		defer db.Close()
		titlesRepo := repository.NewTitleRepository(db)

		radarrID := int64(101)
		tvdbID := int64(81189)
		movieTitleID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
			RadarrID:    &radarrID,
		}, []model.TitleName{{Name: "Inception", Language: "en", IsPrimary: true}})
		seriesTitleID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			TVDBID:      &tvdbID,
		}, []model.TitleName{{Name: "Breaking Bad", Language: "en", IsPrimary: true}})

		var radarrCalls atomic.Int32
		radarrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			radarrCalls.Add(1)
			switch r.URL.Path {
			case "/api/v3/queue":
				_, _ = w.Write([]byte(`{"records":[{"id":1,"movieId":101,"title":"Inception.2010","status":"downloading","trackedDownloadStatus":"ok","trackedDownloadState":"downloading","size":1000,"sizeleft":250,"timeleft":"00:03:00","protocol":"torrent","downloadClient":"qBittorrent","movie":{"id":101,"tmdbId":27205,"title":"Inception"}}]}`))
			case "/api/v3/health":
				_, _ = w.Write([]byte(`[{"source":"IndexerStatusCheck","type":"warning","message":"Indexer slow"}]`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer radarrSrv.Close()

		sonarrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v3/queue":
				_, _ = w.Write([]byte(`{"records":[{"id":2,"seriesId":555,"title":"Breaking.Bad.S01E01","status":"downloading","size":2000,"sizeleft":1000,"series":{"id":555,"tvdbId":81189,"title":"Breaking Bad"},"episode":{"seasonNumber":1,"episodeNumber":1,"title":"Pilot"}}]}`))
			case "/api/v3/health":
				_, _ = w.Write([]byte(`[]`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer sonarrSrv.Close()

		svc := service.NewArrService(&config.Config{
			RadarrURL:    radarrSrv.URL,
			RadarrAPIKey: "r-key",
			SonarrURL:    sonarrSrv.URL,
			SonarrAPIKey: "s-key",
		}, repository.NewSettingRepository(db), titlesRepo, db)

		res, err := svc.GetActiveQueue(context.Background())
		require.NoError(t, err)
		assert.True(t, res.Radarr.Configured)
		assert.True(t, res.Radarr.Reachable)
		assert.Len(t, res.Radarr.Health, 1)
		assert.True(t, res.Sonarr.Configured)
		assert.True(t, res.Sonarr.Reachable)
		require.Len(t, res.Queue, 2)

		assert.Equal(t, "radarr", res.Queue[0].App)
		require.NotNil(t, res.Queue[0].TitleID)
		assert.Equal(t, movieTitleID, *res.Queue[0].TitleID)
		assert.InDelta(t, 75.0, res.Queue[0].ProgressPercent, 0.1)

		assert.Equal(t, "sonarr", res.Queue[1].App)
		require.NotNil(t, res.Queue[1].TitleID)
		assert.Equal(t, seriesTitleID, *res.Queue[1].TitleID)
		require.NotNil(t, res.Queue[1].SeasonNumber)
		assert.Equal(t, 1, *res.Queue[1].SeasonNumber)

		// Second call within 15s hits cache (no extra HTTP requests)
		callsBefore := radarrCalls.Load()
		res2, err := svc.GetActiveQueue(context.Background())
		require.NoError(t, err)
		assert.Equal(t, callsBefore, radarrCalls.Load())
		assert.Len(t, res2.Queue, 2)
	})

	t.Run("partial outage degrades gracefully", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		defer db.Close()
		titlesRepo := repository.NewTitleRepository(db)

		badRadarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer badRadarr.Close()

		goodSonarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v3/queue":
				_, _ = w.Write([]byte(`{"records":[{"id":9,"seriesId":1,"title":"Show.S01E02","status":"queued","size":100,"sizeleft":100}]}`))
			case "/api/v3/health":
				_, _ = w.Write([]byte(`[]`))
			}
		}))
		defer goodSonarr.Close()

		svc := service.NewArrService(&config.Config{
			RadarrURL:    badRadarr.URL,
			RadarrAPIKey: "r-key",
			SonarrURL:    goodSonarr.URL,
			SonarrAPIKey: "s-key",
		}, repository.NewSettingRepository(db), titlesRepo, db)

		res, err := svc.GetActiveQueue(context.Background())
		require.NoError(t, err)
		assert.False(t, res.Radarr.Reachable)
		assert.NotEmpty(t, res.Radarr.Error)
		assert.True(t, res.Sonarr.Reachable)
		require.Len(t, res.Queue, 1)
		assert.Equal(t, "sonarr", res.Queue[0].App)
	})

	t.Run("unconfigured apps return empty status", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		defer db.Close()
		svc := service.NewArrService(&config.Config{}, repository.NewSettingRepository(db), repository.NewTitleRepository(db), db)

		res, err := svc.GetActiveQueue(context.Background())
		require.NoError(t, err)
		assert.False(t, res.Radarr.Configured)
		assert.False(t, res.Sonarr.Configured)
		assert.NotNil(t, res.Queue)
		assert.Empty(t, res.Queue)
		assert.NotNil(t, res.Radarr.Health)
		assert.NotNil(t, res.Sonarr.Health)

		// Second call within cache TTL must preserve non-nil empty slices so JSON serializes [] instead of null
		res2, err := svc.GetActiveQueue(context.Background())
		require.NoError(t, err)
		assert.NotNil(t, res2.Queue)
		assert.Empty(t, res2.Queue)
		assert.NotNil(t, res2.Radarr.Health)
		assert.NotNil(t, res2.Sonarr.Health)
	})
}

func TestArrService_GetTitleArrDetails_ExternalWebURL(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v3/movie/10":
			_, _ = w.Write([]byte(`{"id":10,"titleSlug":"dune-2021","monitored":true,"qualityProfileId":1,"rootFolderPath":"/movies","hasFile":true}`))
		case "/api/v3/series/20":
			_, _ = w.Write([]byte(`{"id":20,"titleSlug":"severance","status":"continuing","monitored":true,"qualityProfileId":1,"rootFolderPath":"/tv","statistics":{"episodeFileCount":10,"episodeCount":10}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	db := testutil.NewTestDB(t)
	defer db.Close()
	titlesRepo := repository.NewTitleRepository(db)
	settingsRepo := repository.NewSettingRepository(db)

	radarrID := int64(10)
	sonarrID := int64(20)
	movieID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 2021, Status: model.TitleStatusPlanToWatch, MatchStatus: model.MatchStatusConfirmed, RadarrID: &radarrID,
	}, []model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}})
	seriesID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeSeries, Year: 2022, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed, SonarrID: &sonarrID,
	}, []model.TitleName{{Name: "Severance", Language: "en", IsPrimary: true}})

	t.Run("Nominal: config external URLs override internal API URLs", func(t *testing.T) {
		svc := service.NewArrService(&config.Config{
			RadarrURL:         ts.URL,
			RadarrExternalURL: "https://radarr.example.com/",
			RadarrAPIKey:      "r-key",
			SonarrURL:         ts.URL,
			SonarrExternalURL: "https://sonarr.example.com/",
			SonarrAPIKey:      "s-key",
		}, settingsRepo, titlesRepo, db)

		movieDetails, err := svc.GetTitleArrDetails(context.Background(), movieID)
		require.NoError(t, err)
		assert.Equal(t, "https://radarr.example.com/movie/dune-2021", movieDetails.WebURL)

		seriesDetails, err := svc.GetTitleArrDetails(context.Background(), seriesID)
		require.NoError(t, err)
		assert.Equal(t, "https://sonarr.example.com/series/severance", seriesDetails.WebURL)
	})

	t.Run("Nominal: DB external URLs override internal API URLs when env unset", func(t *testing.T) {
		require.NoError(t, database.WithTx(db, func(tx *sql.Tx) error {
			w := repository.NewSettingWriter(tx)
			if err := w.Set(context.Background(), repository.SettingKeyRadarrExternalURL, "radarr.example.com/"); err != nil {
				return err
			}
			return w.Set(context.Background(), repository.SettingKeySonarrExternalURL, "https://sonarr.example.com")
		}))

		svc := service.NewArrService(&config.Config{
			RadarrURL:    ts.URL,
			RadarrAPIKey: "r-key",
			SonarrURL:    ts.URL,
			SonarrAPIKey: "s-key",
		}, settingsRepo, titlesRepo, db)

		movieDetails, err := svc.GetTitleArrDetails(context.Background(), movieID)
		require.NoError(t, err)
		assert.Equal(t, "https://radarr.example.com/movie/dune-2021", movieDetails.WebURL)

		seriesDetails, err := svc.GetTitleArrDetails(context.Background(), seriesID)
		require.NoError(t, err)
		assert.Equal(t, "https://sonarr.example.com/series/severance", seriesDetails.WebURL)
	})

	t.Run("Boundary: whitespace-only external URL falls back to internal URL", func(t *testing.T) {
		svc := service.NewArrService(&config.Config{
			RadarrURL:         ts.URL,
			RadarrExternalURL: "   ",
			RadarrAPIKey:      "r-key",
			SonarrURL:         ts.URL,
			SonarrExternalURL: "   ",
			SonarrAPIKey:      "s-key",
		}, settingsRepo, titlesRepo, db)

		// Clear DB overrides first
		require.NoError(t, database.WithTx(db, func(tx *sql.Tx) error {
			w := repository.NewSettingWriter(tx)
			if err := w.Set(context.Background(), repository.SettingKeyRadarrExternalURL, "   "); err != nil {
				return err
			}
			return w.Set(context.Background(), repository.SettingKeySonarrExternalURL, "")
		}))

		movieDetails, err := svc.GetTitleArrDetails(context.Background(), movieID)
		require.NoError(t, err)
		assert.Equal(t, ts.URL+"/movie/dune-2021", movieDetails.WebURL)

		seriesDetails, err := svc.GetTitleArrDetails(context.Background(), seriesID)
		require.NoError(t, err)
		assert.Equal(t, ts.URL+"/series/severance", seriesDetails.WebURL)
	})
}
