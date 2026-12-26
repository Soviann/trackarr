package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Soviann/trackarr/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseReleaseTitle(t *testing.T) {
	tests := []struct {
		raw       string
		wantTitle string
		wantYear  int
		wantType  string
	}{
		{
			raw:       "Gladiator.II.2024.MULTi.1080p.WEB-DL.DDP5.1.Atmos.H.264-FW",
			wantTitle: "Gladiator II",
			wantYear:  2024,
			wantType:  "movie",
		},
		{
			raw:       "Severance.S02E01.FRENCH.1080p.WEB.H264-FW",
			wantTitle: "Severance",
			wantYear:  0,
			wantType:  "series",
		},
		{
			raw:       "Fallout.S01.MULTi.1080p.Prime.WEB-DL",
			wantTitle: "Fallout",
			wantYear:  0,
			wantType:  "series",
		},
		{
			raw:       "The.Matrix.1999.2160p.UHD.Remux.HEVC",
			wantTitle: "The Matrix",
			wantYear:  1999,
			wantType:  "movie",
		},
		{
			raw:       "Stranger Things Saison 4 MULTi 1080p",
			wantTitle: "Stranger Things",
			wantYear:  0,
			wantType:  "series",
		},
	}

	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			title, year, relType := ParseReleaseTitle(tt.raw)
			assert.Equal(t, tt.wantTitle, title)
			assert.Equal(t, tt.wantYear, year)
			assert.Equal(t, tt.wantType, relType)
		})
	}
}

func TestProwlarrService_GetReleases(t *testing.T) {
	fakeReleases := []prowlarrRawItem{
		{
			GUID:        "guid-1",
			Title:       "Dune.Part.Two.2024.MULTi.1080p.WEB",
			Size:        4500000000,
			PublishDate: time.Now(),
			Seeders:     120,
			Leechers:    10,
			Indexer:     "IndexerOne",
			IndexerID:   1,
			TMDBID:      float64(693134),
			IMDBID:      "tt15239678",
			Categories: []struct {
				ID   int    `json:"id"`
				Name string `json:"name"`
			}{
				{ID: 2000, Name: "Movies"},
			},
		},
		{
			GUID:        "guid-2",
			Title:       "The.Penguin.S01.MULTi.1080p.WEB",
			Size:        15000000000,
			PublishDate: time.Now(),
			Seeders:     85,
			Leechers:    5,
			Indexer:     "IndexerOne",
			IndexerID:   1,
			TMDBID:      float64(134949),
			Categories: []struct {
				ID   int    `json:"id"`
				Name string `json:"name"`
			}{
				{ID: 5000, Name: "TV"},
			},
		},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "test-api-key", r.Header.Get("X-Api-Key"))
		assert.Contains(t, r.URL.Path, "/api/v1/search")

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(fakeReleases)
	}))
	defer server.Close()

	cfg := &config.Config{
		ProwlarrURL:    server.URL,
		ProwlarrAPIKey: "test-api-key",
	}

	svc := NewProwlarrService(cfg, nil, nil, nil)
	releases, err := svc.GetReleases(context.Background(), "all", false)
	require.NoError(t, err)
	require.Len(t, releases, 2)

	assert.Equal(t, "Dune Part Two", releases[0].CleanTitle)
	assert.Equal(t, 2024, releases[0].Year)
	assert.Equal(t, "movie", releases[0].Type)
	assert.Equal(t, int64(693134), releases[0].TMDBID)

	assert.Equal(t, "The Penguin", releases[1].CleanTitle)
	assert.Equal(t, "series", releases[1].Type)
	assert.Equal(t, int64(134949), releases[1].TMDBID)

	// Test cache hit
	cached, err := svc.GetReleases(context.Background(), "all", false)
	require.NoError(t, err)
	assert.Len(t, cached, 2)
}

func newStubProwlarrServer(t *testing.T, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]prowlarrRawItem{
			{
				GUID:        fmt.Sprintf("guid-%d", n),
				Title:       fmt.Sprintf("Movie.%d.2024.1080p.WEB-DL", n),
				PublishDate: time.Now(),
				Categories: []struct {
					ID   int    `json:"id"`
					Name string `json:"name"`
				}{
					{ID: 2000, Name: "Movies"},
				},
			},
		})
	}))
	t.Cleanup(server.Close)
	return server
}

func TestProwlarrService_CacheLRUEviction(t *testing.T) {
	var calls atomic.Int32
	server := newStubProwlarrServer(t, &calls)

	svc := NewProwlarrService(&config.Config{
		ProwlarrURL:    server.URL,
		ProwlarrAPIKey: "test-api-key",
	}, nil, nil, nil)
	ctx := context.Background()

	// Fill cache to exact capacity (64 distinct keys).
	for i := range prowlarrMaxCacheEntries {
		_, err := svc.SearchReleases(ctx, "movie", fmt.Sprintf("query-%d", i), false)
		require.NoError(t, err)
	}
	assert.Equal(t, prowlarrMaxCacheEntries, svc.cache.Len())
	assert.Equal(t, int32(prowlarrMaxCacheEntries), calls.Load())

	// Access query-0 so it moves to MRU, making query-1 the LRU entry.
	_, err := svc.SearchReleases(ctx, "movie", "query-0", false)
	require.NoError(t, err)
	assert.Equal(t, int32(prowlarrMaxCacheEntries), calls.Load(), "query-0 should hit cache")

	// Insert the 65th distinct key; query-1 must be evicted while query-0 stays.
	_, err = svc.SearchReleases(ctx, "movie", "query-64", false)
	require.NoError(t, err)
	assert.Equal(t, prowlarrMaxCacheEntries, svc.cache.Len())
	assert.True(t, svc.cache.Contains("movie|q:query-0"), "MRU key should remain cached")
	assert.False(t, svc.cache.Contains("movie|q:query-1"), "LRU key should be evicted on overflow")
	assert.True(t, svc.cache.Contains("movie|q:query-64"))
}

func TestProwlarrService_CacheTTLExpiry(t *testing.T) {
	tests := []struct {
		name     string
		relType  string
		query    string
		cacheKey string
		age      time.Duration
	}{
		{
			name:     "default listing expires after cacheTTL",
			relType:  "all",
			query:    "",
			cacheKey: "all",
			age:      10*time.Minute + time.Second,
		},
		{
			name:     "search query expires after 2 minute TTL",
			relType:  "movie",
			query:    "dune",
			cacheKey: "movie|q:dune",
			age:      2*time.Minute + time.Second,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			server := newStubProwlarrServer(t, &calls)
			svc := NewProwlarrService(&config.Config{
				ProwlarrURL:    server.URL,
				ProwlarrAPIKey: "test-api-key",
			}, nil, nil, nil)
			ctx := context.Background()

			first, err := svc.SearchReleases(ctx, tt.relType, tt.query, false)
			require.NoError(t, err)
			require.Len(t, first, 1)
			assert.Equal(t, int32(1), calls.Load())

			// Fresh cache hit does not hit server.
			second, err := svc.SearchReleases(ctx, tt.relType, tt.query, false)
			require.NoError(t, err)
			assert.Equal(t, first[0].GUID, second[0].GUID)
			assert.Equal(t, int32(1), calls.Load())

			// Seed an expired fetchedAt directly to test TTL expiry deterministically.
			entry, ok := svc.cache.Peek(tt.cacheKey)
			require.True(t, ok)
			entry.fetchedAt = time.Now().Add(-tt.age)
			svc.cache.Add(tt.cacheKey, entry)

			refreshed, err := svc.SearchReleases(ctx, tt.relType, tt.query, false)
			require.NoError(t, err)
			require.Len(t, refreshed, 1)
			assert.Equal(t, int32(2), calls.Load(), "expired entry must trigger refetch")
			assert.NotEqual(t, first[0].GUID, refreshed[0].GUID)
		})
	}
}
