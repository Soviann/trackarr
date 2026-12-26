package service_test

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Soviann/trackarr/internal/config"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestArrService_DiskSpace_NilAndEmptyJSON(t *testing.T) {
	t.Run("nil receiver returns non-nil empty disk_space and safe invalidation", func(t *testing.T) {
		var nilSvc *service.ArrService
		nilSvc.InvalidateActivityCache()

		res, err := nilSvc.GetActiveQueue(context.Background())
		require.NoError(t, err)
		require.NotNil(t, res.DiskSpace)
		assert.Empty(t, res.DiskSpace)

		raw, err := json.Marshal(res)
		require.NoError(t, err)
		assert.Contains(t, string(raw), `"disk_space":[]`)
	})

	t.Run("unconfigured apps emit empty array on miss and cache hit", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		defer db.Close()
		svc := service.NewArrService(&config.Config{}, repository.NewSettingRepository(db), repository.NewTitleRepository(db), db)

		for range 2 {
			res, err := svc.GetActiveQueue(context.Background())
			require.NoError(t, err)
			require.NotNil(t, res.DiskSpace)
			assert.Empty(t, res.DiskSpace)

			raw, err := json.Marshal(res)
			require.NoError(t, err)
			assert.Contains(t, string(raw), `"disk_space":[]`)
		}
	})
}

func TestArrService_DiskSpace_DeduplicationAndBounds(t *testing.T) {
	db := testutil.NewTestDB(t)
	defer db.Close()

	radarrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/queue":
			_, _ = w.Write([]byte(`{"records":[]}`))
		case "/api/v3/health":
			_, _ = w.Write([]byte(`[]`))
		case "/api/v3/diskspace":
			_, _ = w.Write([]byte(`[
				{"path":"","label":"Skip Empty","freeSpace":10,"totalSpace":100},
				{"path":"   ","label":"Skip Spaces","freeSpace":10,"totalSpace":100},
				{"path":"/volume1/media/","label":"","freeSpace":0,"totalSpace":0},
				{"path":"/volume1/media","label":"Media","freeSpace":150,"totalSpace":1000},
				{"path":"/volume1/media///","label":"Ignored Label","freeSpace":900,"totalSpace":1000},
				{"path":"/","label":"Root","freeSpace":250,"totalSpace":1000},
				{"path":"/Movies","label":"Upper","freeSpace":500,"totalSpace":1000},
				{"path":"/zero","label":"Zero Total","freeSpace":123,"totalSpace":0},
				{"path":"/neg-total","label":"Negative Total","freeSpace":50,"totalSpace":-10},
				{"path":"/over","label":"Over 100","freeSpace":1200,"totalSpace":1000},
				{"path":"/under","label":"Under 0","freeSpace":-50,"totalSpace":1000},
				{"path":"/tiny-neg","label":"Tiny Negative","freeSpace":-1,"totalSpace":10000}
			]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer radarrSrv.Close()

	sonarrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/queue":
			_, _ = w.Write([]byte(`{"records":[]}`))
		case "/api/v3/health":
			_, _ = w.Write([]byte(`[]`))
		case "/api/v3/diskspace":
			_, _ = w.Write([]byte(`[
				{"path":" /volume1/media ","label":"Duplicate Label","freeSpace":500,"totalSpace":1000},
				{"path":" /// ","label":"","freeSpace":1,"totalSpace":0},
				{"path":"/movies","label":"Lower","freeSpace":333,"totalSpace":1000},
				{"path":"/incomplete-first","label":"","freeSpace":0,"totalSpace":0}
			]`))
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
	}, repository.NewSettingRepository(db), repository.NewTitleRepository(db), db)

	res, err := svc.GetActiveQueue(context.Background())
	require.NoError(t, err)

	expected := []service.ArrDiskSpace{
		{Path: "/", Label: "Root", FreeBytes: 250, TotalBytes: 1000, FreePct: 25, Sources: []string{"radarr", "sonarr"}},
		{Path: "/Movies", Label: "Upper", FreeBytes: 500, TotalBytes: 1000, FreePct: 50, Sources: []string{"radarr"}},
		{Path: "/incomplete-first", Label: "", FreeBytes: 0, TotalBytes: 0, FreePct: 0, Sources: []string{"sonarr"}},
		{Path: "/movies", Label: "Lower", FreeBytes: 333, TotalBytes: 1000, FreePct: 33.3, Sources: []string{"sonarr"}},
		{Path: "/neg-total", Label: "Negative Total", FreeBytes: 50, TotalBytes: -10, FreePct: 0, Sources: []string{"radarr"}},
		{Path: "/over", Label: "Over 100", FreeBytes: 1200, TotalBytes: 1000, FreePct: 100, Sources: []string{"radarr"}},
		{Path: "/tiny-neg", Label: "Tiny Negative", FreeBytes: -1, TotalBytes: 10000, FreePct: 0, Sources: []string{"radarr"}},
		{Path: "/under", Label: "Under 0", FreeBytes: -50, TotalBytes: 1000, FreePct: 0, Sources: []string{"radarr"}},
		{Path: "/volume1/media", Label: "Media", FreeBytes: 150, TotalBytes: 1000, FreePct: 15, Sources: []string{"radarr", "sonarr"}},
		{Path: "/zero", Label: "Zero Total", FreeBytes: 123, TotalBytes: 0, FreePct: 0, Sources: []string{"radarr"}},
	}
	require.Equal(t, expected, res.DiskSpace)

	for _, entry := range res.DiskSpace {
		assert.False(t, math.IsNaN(entry.FreePct))
		assert.False(t, math.IsInf(entry.FreePct, 0))
		assert.False(t, math.Signbit(entry.FreePct), "free_pct for %s must not be -0.0", entry.Path)
	}

	// Verify deep-clone isolation on both cache store (res) and cache hit (res2).
	res.DiskSpace[0].Path = "/mutated"
	res.DiskSpace[0].Sources[0] = "mutated"
	res.DiskSpace = append(res.DiskSpace, service.ArrDiskSpace{Path: "/injected"})

	res2, err := svc.GetActiveQueue(context.Background())
	require.NoError(t, err)
	assert.Equal(t, expected, res2.DiskSpace)

	res2.DiskSpace[0].Sources[0] = "mutated-again"
	res3, err := svc.GetActiveQueue(context.Background())
	require.NoError(t, err)
	assert.Equal(t, expected, res3.DiskSpace)
}

func TestArrService_DiskSpace_BackfillsLabelAndPrefersCompleteCapacity(t *testing.T) {
	db := testutil.NewTestDB(t)
	defer db.Close()

	radarrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/queue":
			_, _ = w.Write([]byte(`{"records":[]}`))
		case "/api/v3/health":
			_, _ = w.Write([]byte(`[]`))
		case "/api/v3/diskspace":
			_, _ = w.Write([]byte(`[
				{"path":"/shared","label":"","freeSpace":0,"totalSpace":0},
				{"path":"/labeled-first","label":"Primary","freeSpace":0,"totalSpace":0}
			]`))
		}
	}))
	defer radarrSrv.Close()

	sonarrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/queue":
			_, _ = w.Write([]byte(`{"records":[]}`))
		case "/api/v3/health":
			_, _ = w.Write([]byte(`[]`))
		case "/api/v3/diskspace":
			_, _ = w.Write([]byte(`[
				{"path":"/shared/","label":"NAS Pool","freeSpace":400,"totalSpace":2000},
				{"path":"/labeled-first","label":"","freeSpace":750,"totalSpace":1000}
			]`))
		}
	}))
	defer sonarrSrv.Close()

	svc := service.NewArrService(&config.Config{
		RadarrURL:    radarrSrv.URL,
		RadarrAPIKey: "r-key",
		SonarrURL:    sonarrSrv.URL,
		SonarrAPIKey: "s-key",
	}, repository.NewSettingRepository(db), repository.NewTitleRepository(db), db)

	res, err := svc.GetActiveQueue(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []service.ArrDiskSpace{
		{Path: "/labeled-first", Label: "Primary", FreeBytes: 750, TotalBytes: 1000, FreePct: 75, Sources: []string{"radarr", "sonarr"}},
		{Path: "/shared", Label: "NAS Pool", FreeBytes: 400, TotalBytes: 2000, FreePct: 20, Sources: []string{"radarr", "sonarr"}},
	}, res.DiskSpace)
}

func TestArrService_DiskSpace_ReachabilityIsolation(t *testing.T) {
	cases := []struct {
		name              string
		queueStatus       int
		healthStatus      int
		diskStatus        int
		diskBody          string
		expectReachable   bool
		expectErrorEmpty  bool
		expectErrorSubstr string
		expectDiskCount   int
	}{
		{
			name:             "diskspace 500 keeps app reachable with empty error",
			queueStatus:      http.StatusOK,
			healthStatus:     http.StatusOK,
			diskStatus:       http.StatusInternalServerError,
			diskBody:         `internal error`,
			expectReachable:  true,
			expectErrorEmpty: true,
			expectDiskCount:  0,
		},
		{
			name:             "diskspace invalid json keeps app reachable with empty error",
			queueStatus:      http.StatusOK,
			healthStatus:     http.StatusOK,
			diskStatus:       http.StatusOK,
			diskBody:         `{not-json`,
			expectReachable:  true,
			expectErrorEmpty: true,
			expectDiskCount:  0,
		},
		{
			name:              "queue failure with diskspace failure does not overwrite error",
			queueStatus:       http.StatusBadGateway,
			healthStatus:      http.StatusOK,
			diskStatus:        http.StatusNotFound,
			diskBody:          `missing`,
			expectReachable:   true,
			expectErrorSubstr: "status 502",
			expectDiskCount:   0,
		},
		{
			name:              "diskspace succeeds even when queue and health both fail",
			queueStatus:       http.StatusInternalServerError,
			healthStatus:      http.StatusInternalServerError,
			diskStatus:        http.StatusOK,
			diskBody:          `[{"path":"/media","label":"Media","freeSpace":250,"totalSpace":1000}]`,
			expectReachable:   false,
			expectErrorSubstr: "status 500",
			expectDiskCount:   1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := testutil.NewTestDB(t)
			defer db.Close()

			radarrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v3/queue":
					w.WriteHeader(tc.queueStatus)
					if tc.queueStatus == http.StatusOK {
						_, _ = w.Write([]byte(`{"records":[]}`))
					}
				case "/api/v3/health":
					w.WriteHeader(tc.healthStatus)
					if tc.healthStatus == http.StatusOK {
						_, _ = w.Write([]byte(`[]`))
					}
				case "/api/v3/diskspace":
					w.WriteHeader(tc.diskStatus)
					_, _ = w.Write([]byte(tc.diskBody))
				}
			}))
			defer radarrSrv.Close()

			svc := service.NewArrService(&config.Config{
				RadarrURL:    radarrSrv.URL,
				RadarrAPIKey: "r-key",
			}, repository.NewSettingRepository(db), repository.NewTitleRepository(db), db)

			res, err := svc.GetActiveQueue(context.Background())
			require.NoError(t, err)
			assert.Equal(t, tc.expectReachable, res.Radarr.Reachable)
			if tc.expectErrorEmpty {
				assert.Empty(t, res.Radarr.Error)
			} else {
				assert.Contains(t, res.Radarr.Error, tc.expectErrorSubstr)
			}
			require.NotNil(t, res.DiskSpace)
			assert.Len(t, res.DiskSpace, tc.expectDiskCount)
		})
	}
}

func TestArrService_RemoveQueueItem(t *testing.T) {
	t.Run("validation errors and nil receiver", func(t *testing.T) {
		var nilSvc *service.ArrService
		assert.ErrorIs(t, nilSvc.RemoveQueueItem(context.Background(), "radarr", 1, true, false), service.ErrArrNotConfigured)

		db := testutil.NewTestDB(t)
		defer db.Close()
		svc := service.NewArrService(&config.Config{}, repository.NewSettingRepository(db), repository.NewTitleRepository(db), db)

		for _, badApp := range []string{"", "   ", "lidarr", "../radarr"} {
			assert.ErrorIs(t, svc.RemoveQueueItem(context.Background(), badApp, 1, true, false), service.ErrInvalidArrApp)
		}
		for _, badID := range []int64{0, -1, -42} {
			assert.ErrorIs(t, svc.RemoveQueueItem(context.Background(), "radarr", badID, true, false), service.ErrInvalidArrQueueID)
		}
		assert.ErrorIs(t, svc.RemoveQueueItem(context.Background(), "radarr", 12, true, false), service.ErrArrNotConfigured)
		assert.ErrorIs(t, svc.RemoveQueueItem(context.Background(), "sonarr", 12, true, false), service.ErrArrNotConfigured)
	})

	t.Run("200 and 204 succeed, normalize app, forward flags, and invalidate cache", func(t *testing.T) {
		cases := []struct {
			name             string
			appInput         string
			queueID          int64
			removeFromClient bool
			blocklist        bool
			statusCode       int
			expectedURI      string
			expectedKey      string
		}{
			{
				name:             "radarr 200 OK default flags",
				appInput:         " Radarr ",
				queueID:          42,
				removeFromClient: true,
				blocklist:        false,
				statusCode:       http.StatusOK,
				expectedURI:      "/api/v3/queue/42?removeFromClient=true&blocklist=false",
				expectedKey:      "r-secret",
			},
			{
				name:             "sonarr 204 No Content custom flags",
				appInput:         "SONARR",
				queueID:          99,
				removeFromClient: false,
				blocklist:        true,
				statusCode:       http.StatusNoContent,
				expectedURI:      "/api/v3/queue/99?removeFromClient=false&blocklist=true",
				expectedKey:      "s-secret",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				db := testutil.NewTestDB(t)
				defer db.Close()

				var getQueueHits atomic.Int32
				var deleteMethod, deleteURI, deleteKey string
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch r.Method {
					case http.MethodGet:
						if r.URL.Path == "/api/v3/queue" {
							getQueueHits.Add(1)
							_, _ = w.Write([]byte(`{"records":[]}`))
							return
						}
						if r.URL.Path == "/api/v3/health" || r.URL.Path == "/api/v3/diskspace" {
							_, _ = w.Write([]byte(`[]`))
							return
						}
					case http.MethodDelete:
						deleteMethod = r.Method
						deleteURI = r.URL.RequestURI()
						deleteKey = r.Header.Get("X-Api-Key")
						w.WriteHeader(tc.statusCode)
						return
					}
					w.WriteHeader(http.StatusNotFound)
				}))
				defer srv.Close()

				cfg := &config.Config{
					RadarrURL:    srv.URL,
					RadarrAPIKey: "r-secret",
					SonarrURL:    srv.URL,
					SonarrAPIKey: "s-secret",
				}
				svc := service.NewArrService(cfg, repository.NewSettingRepository(db), repository.NewTitleRepository(db), db)

				// Populate cache (both Radarr and Sonarr are configured on srv).
				_, err := svc.GetActiveQueue(context.Background())
				require.NoError(t, err)
				assert.Equal(t, int32(2), getQueueHits.Load())

				// Confirm cache hit.
				_, err = svc.GetActiveQueue(context.Background())
				require.NoError(t, err)
				assert.Equal(t, int32(2), getQueueHits.Load())

				err = svc.RemoveQueueItem(context.Background(), tc.appInput, tc.queueID, tc.removeFromClient, tc.blocklist)
				require.NoError(t, err)
				assert.Equal(t, http.MethodDelete, deleteMethod)
				assert.Equal(t, tc.expectedURI, deleteURI)
				assert.Equal(t, tc.expectedKey, deleteKey)

				// Cache must be invalidated so next call refetches upstream.
				_, err = svc.GetActiveQueue(context.Background())
				require.NoError(t, err)
				assert.Equal(t, int32(4), getQueueHits.Load())
			})
		}
	})

	t.Run("404 and upstream errors preserve cache and sanitize details", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		defer db.Close()

		var getQueueHits atomic.Int32
		var deleteStatus atomic.Int32
		deleteStatus.Store(http.StatusNotFound)

		const apiKey = "super-secret-arr-key"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				if r.URL.Path == "/api/v3/queue" {
					getQueueHits.Add(1)
					_, _ = w.Write([]byte(`{"records":[]}`))
					return
				}
				_, _ = w.Write([]byte(`[]`))
				return
			}
			if r.Method == http.MethodDelete {
				w.WriteHeader(int(deleteStatus.Load()))
				_, _ = w.Write([]byte(`{"message":"secret upstream trace with ` + apiKey + `"}`))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()

		svc := service.NewArrService(&config.Config{
			RadarrURL:    srv.URL,
			RadarrAPIKey: apiKey,
		}, repository.NewSettingRepository(db), repository.NewTitleRepository(db), db)

		_, err := svc.GetActiveQueue(context.Background())
		require.NoError(t, err)
		assert.Equal(t, int32(1), getQueueHits.Load())

		// 404 returns sentinel and keeps cache warm.
		err = svc.RemoveQueueItem(context.Background(), "radarr", 77, true, false)
		require.ErrorIs(t, err, service.ErrArrQueueItemNotFound)
		_, err = svc.GetActiveQueue(context.Background())
		require.NoError(t, err)
		assert.Equal(t, int32(1), getQueueHits.Load())

		// 500 returns sanitized error without upstream body, URL, or API key, and keeps cache warm.
		deleteStatus.Store(http.StatusInternalServerError)
		err = svc.RemoveQueueItem(context.Background(), "radarr", 77, true, true)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "radarr")
		assert.Contains(t, err.Error(), "500")
		assert.NotContains(t, err.Error(), apiKey)
		assert.NotContains(t, err.Error(), srv.URL)
		assert.NotContains(t, err.Error(), "secret upstream trace")

		_, err = svc.GetActiveQueue(context.Background())
		require.NoError(t, err)
		assert.Equal(t, int32(1), getQueueHits.Load())

		// Explicit InvalidateActivityCache forces refetch.
		svc.InvalidateActivityCache()
		_, err = svc.GetActiveQueue(context.Background())
		require.NoError(t, err)
		assert.Equal(t, int32(2), getQueueHits.Load())
	})

	t.Run("transport error sanitizes URL and API key", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		defer db.Close()

		const apiKey = "transport-secret-key"
		closedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		closedURL := closedSrv.URL
		closedSrv.Close()

		svc := service.NewArrService(&config.Config{
			SonarrURL:    closedURL,
			SonarrAPIKey: apiKey,
		}, repository.NewSettingRepository(db), repository.NewTitleRepository(db), db)

		err := svc.RemoveQueueItem(context.Background(), "sonarr", 5, true, false)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "sonarr")
		assert.NotContains(t, err.Error(), apiKey)
		assert.NotContains(t, err.Error(), closedURL)
	})
}
