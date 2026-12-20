package matching

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestAniListServer(t *testing.T) (*httptest.Server, *AniListClient) {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req graphqlRequest
		_ = json.NewDecoder(r.Body).Decode(&req)

		switch {
		case contains(req.Query, "Page(perPage"):
			// Search query
			malID := int64(21)
			eps := 148
			year := 2011
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"Page": map[string]any{
						"media": []any{
							map[string]any{
								"id":    21,
								"idMal": malID,
								"title": map[string]string{
									"romaji":  "One Punch Man",
									"english": "One Punch Man",
								},
								"episodes":   eps,
								"format":     "TV",
								"seasonYear": year,
							},
						},
					},
				},
			})

		case contains(req.Query, "Media(id"):
			// Details query
			malID := int64(21)
			eps := 12
			year := 2015
			startYear, startMonth, startDay := 2023, 3, 4
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"Media": map[string]any{
						"id":    21,
						"idMal": malID,
						"title": map[string]string{
							"romaji":  "One Punch Man",
							"english": "One Punch Man",
						},
						"episodes":        eps,
						"format":          "TV",
						"seasonYear":      year,
						"countryOfOrigin": "jp",
						"coverImage": map[string]string{
							"extraLarge": "https://s4.anilist.co/file/anilistcdn/media/anime/cover/large/bx21-YCDoj1EkAxFn.jpg",
							"large":      "https://s4.anilist.co/file/anilistcdn/media/anime/cover/medium/bx21-YCDoj1EkAxFn.jpg",
						},
						"startDate": map[string]any{
							"year":  startYear,
							"month": startMonth,
							"day":   startDay,
						},
					},
				},
			})

		case contains(req.Query, "SaveMediaListEntry"):
			// Sync rating mutation
			assert.Equal(t, "Bearer test-token", r.Header.Get("Authorization"))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"SaveMediaListEntry": map[string]any{
						"id":    1,
						"score": 85,
					},
				},
			})
		}
	}))
	t.Cleanup(server.Close)

	client := NewAniListClient()
	client.apiURL = server.URL

	return server, client
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && searchString(s, substr)
}

func searchString(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

func TestAniListSearchAnime(t *testing.T) {
	_, client := newTestAniListServer(t)

	results, err := client.SearchAnime(context.Background(), "One Punch Man")
	require.NoError(t, err)
	assert.Len(t, results, 1)
	assert.Equal(t, int64(21), results[0].ID)
	assert.Equal(t, "One Punch Man", results[0].RomajiTitle)
	assert.Equal(t, "One Punch Man", results[0].DisplayTitle())
	assert.NotNil(t, results[0].MALID)
	assert.Equal(t, int64(21), *results[0].MALID)
}

func TestAniListGetAnimeDetails(t *testing.T) {
	_, client := newTestAniListServer(t)

	details, err := client.GetAnimeDetails(context.Background(), 21)
	require.NoError(t, err)
	assert.Equal(t, int64(21), details.ID)
	assert.Equal(t, "TV", details.Format)
	assert.NotNil(t, details.Episodes)
	assert.Equal(t, 12, *details.Episodes)
	assert.Equal(t, "https://s4.anilist.co/file/anilistcdn/media/anime/cover/large/bx21-YCDoj1EkAxFn.jpg", details.CoverURL)
	assert.NotNil(t, details.StartDate)
	assert.Equal(t, "2023-03-04", *details.StartDate)
	assert.NotNil(t, details.CountryOfOrigin)
	assert.Equal(t, "JP", *details.CountryOfOrigin)
}

func TestAniListSyncRating(t *testing.T) {
	_, client := newTestAniListServer(t)

	err := client.SyncRating(context.Background(), 21, 85, "test-token")
	require.NoError(t, err)
}

func TestAniListGetNames(t *testing.T) {
	_, client := newTestAniListServer(t)

	names, err := client.GetNames(context.Background(), 21)
	require.NoError(t, err)
	assert.Equal(t, "One Punch Man", names.Romaji)
	assert.Equal(t, "One Punch Man", names.English)
}

func TestAniListDownloadCover(t *testing.T) {
	// Create a test HTTP server that serves a fake image
	imgServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("fake-image-data"))
	}))
	t.Cleanup(imgServer.Close)

	client := NewAniListClient()
	destDir := t.TempDir()
	filename, err := client.DownloadCover(context.Background(), imgServer.URL+"/cover/large/bx21-YCDoj1EkAxFn.jpg", destDir)
	require.NoError(t, err)
	assert.Equal(t, "al-bx21-YCDoj1EkAxFn.jpg", filename)

	data, err := os.ReadFile(filepath.Join(destDir, filename))
	require.NoError(t, err)
	assert.Equal(t, "fake-image-data", string(data))
}

func TestAniListDownloadCoverEmptyURL(t *testing.T) {
	client := NewAniListClient()
	_, err := client.DownloadCover(context.Background(), "", t.TempDir())
	assert.Error(t, err)
}

func TestFilenameFromURL(t *testing.T) {
	tests := []struct {
		url      string
		expected string
	}{
		{
			"https://s4.anilist.co/file/anilistcdn/media/anime/cover/large/bx21459-nYh85uj2Fuwr.jpg",
			"al-bx21459-nYh85uj2Fuwr.jpg",
		},
		{
			"https://s4.anilist.co/file/anilistcdn/media/anime/cover/large/bx21-YCDoj1EkAxFn.png",
			"al-bx21-YCDoj1EkAxFn.png",
		},
	}

	for _, tt := range tests {
		assert.Equal(t, tt.expected, filenameFromURL(tt.url))
	}
}

func TestAniListSearchResultDisplayTitle(t *testing.T) {
	r := AniListSearchResult{RomajiTitle: "Shingeki no Kyojin", EnglishTitle: ""}
	assert.Equal(t, "Shingeki no Kyojin", r.DisplayTitle())

	r.EnglishTitle = "Attack on Titan"
	assert.Equal(t, "Attack on Titan", r.DisplayTitle())
}

func TestAniListSaveMediaListEntry_WithScoreAndProgress(t *testing.T) {
	var captured string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		captured = string(body)
		assert.Equal(t, "Bearer test-token", r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"data":{"SaveMediaListEntry":{"id":42}}}`))
	}))
	defer server.Close()

	client := NewAniListClientWithURL(server.URL)
	score := 9
	err := client.SaveMediaListEntry(context.Background(), SaveMediaListEntryInput{
		MediaID:  166240,
		Status:   "COMPLETED",
		Progress: 12,
		Score:    &score,
	}, "test-token")
	require.NoError(t, err)
	assert.Contains(t, captured, `"mediaId":166240`)
	assert.Contains(t, captured, `"status":"COMPLETED"`)
	assert.Contains(t, captured, `"progress":12`)
	assert.Contains(t, captured, `"scoreRaw":90`)
}

func TestAniListSaveMediaListEntry_OmitsScoreWhenNil(t *testing.T) {
	var captured string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		captured = string(body)
		_, _ = w.Write([]byte(`{"data":{"SaveMediaListEntry":{"id":42}}}`))
	}))
	defer server.Close()

	client := NewAniListClientWithURL(server.URL)
	err := client.SaveMediaListEntry(context.Background(), SaveMediaListEntryInput{
		MediaID:  166240,
		Status:   "CURRENT",
		Progress: 5,
		Score:    nil,
	}, "test-token")
	require.NoError(t, err)
	assert.NotContains(t, captured, `"scoreRaw"`)
}

func TestAniListSaveMediaListEntry_Returns401AsTokenInvalid(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"errors":[{"message":"invalid token"}]}`))
	}))
	defer server.Close()

	client := NewAniListClientWithURL(server.URL)
	err := client.SaveMediaListEntry(context.Background(), SaveMediaListEntryInput{
		MediaID: 1, Status: "CURRENT",
	}, "bad-token")
	var tokenInvalid TokenInvalidError
	assert.ErrorAs(t, err, &tokenInvalid)
}

func TestAniListQueryAuthenticatedJSON_RejectsEmptyToken(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := NewAniListClientWithURL(server.URL)
	for _, token := range []string{"", "   ", "\t\n"} {
		err := client.SaveMediaListEntry(context.Background(), SaveMediaListEntryInput{
			MediaID: 1, Status: "CURRENT",
		}, token)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "access token required")

		_, err = client.GetViewerMediaList(context.Background(), token)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "access token required")
	}
	assert.Equal(t, int32(0), hits.Load(), "empty token must fail before HTTP call")
}

func TestAniListSaveMediaListEntry_SurfacesGraphQLError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":null,"errors":[{"message":"Variable invalid"}]}`))
	}))
	defer server.Close()

	client := NewAniListClientWithURL(server.URL)
	err := client.SaveMediaListEntry(context.Background(), SaveMediaListEntryInput{
		MediaID: 1, Status: "CURRENT",
	}, "test-token")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "AniList GraphQL error: Variable invalid")
}

func TestAniListSaveMediaListEntry_ReturnsAPIErrorOnNonOK(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`upstream failure`))
	}))
	defer server.Close()

	client := NewAniListClientWithURL(server.URL)
	err := client.SaveMediaListEntry(context.Background(), SaveMediaListEntryInput{
		MediaID: 1, Status: "CURRENT",
	}, "test-token")
	var apiErr *APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusInternalServerError, apiErr.StatusCode)
}

func TestAniListGetViewerMediaList_PaginationDedupAndNormalization(t *testing.T) {
	var viewerCalls, chunk1Calls, chunk2Calls int
	const token = "super-secret-viewer-token"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer "+token, r.Header.Get("Authorization"))
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
		assert.Equal(t, "application/json", r.Header.Get("Accept"))

		var req graphqlRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))

		if contains(req.Query, "Viewer") {
			viewerCalls++
			_, _ = w.Write([]byte(`{"data":{"Viewer":{"id":777}}}`))
			return
		}

		require.True(t, contains(req.Query, "MediaListCollection"))
		assert.Equal(t, float64(777), req.Variables["userId"])
		assert.Equal(t, float64(500), req.Variables["perChunk"])

		chunk := int(req.Variables["chunk"].(float64))
		switch chunk {
		case 1:
			chunk1Calls++
			_, _ = w.Write([]byte(`{
				"data": {
					"MediaListCollection": {
						"hasNextChunk": true,
						"lists": [
							{
								"isCustomList": true,
								"entries": [
									{
										"mediaId": 100,
										"status": "COMPLETED",
										"progress": 12,
										"score": 99.0,
										"updatedAt": 500,
										"media": {
											"id": 100,
											"title": {"romaji": "Custom Copy", "english": "Custom Copy"},
											"format": "TV"
										}
									},
									{
										"mediaId": 200,
										"status": "PLANNING",
										"progress": 0,
										"score": 0,
										"updatedAt": 100,
										"media": {
											"id": 200,
											"title": {"romaji": "Tie Entry", "english": ""},
											"format": "MOVIE",
											"countryOfOrigin": ""
										}
									},
									{
										"mediaId": 0,
										"status": "PLANNING",
										"progress": 0,
										"score": 0,
										"updatedAt": 1,
										"media": {"id": 0}
									}
								]
							}
						]
					}
				}
			}`))
		case 2:
			chunk2Calls++
			_, _ = w.Write([]byte(`{
				"data": {
					"MediaListCollection": {
						"hasNextChunk": false,
						"lists": [
							{
								"isCustomList": false,
								"entries": [
									{
										"mediaId": 100,
										"status": "CURRENT",
										"progress": 7,
										"score": 84.6,
										"updatedAt": 200,
										"media": {
											"id": 100,
											"idMal": 9999,
											"title": {"romaji": "Main Romaji", "english": "Main English"},
											"format": "TV",
											"episodes": 12,
											"seasonYear": 2024,
											"duration": 24,
											"countryOfOrigin": " jp ",
											"description": "Line 1<br><i>Rock &amp; Roll</i>",
											"genres": ["Action", "Drama"],
											"coverImage": {"extraLarge": "", "large": "https://img.example.com/large.jpg"},
											"startDate": {"year": 2024, "month": null, "day": null}
										}
									}
								]
							},
							{
								"isCustomList": true,
								"entries": [
									{
										"mediaId": 100,
										"status": "DROPPED",
										"progress": 1,
										"score": 10.0,
										"updatedAt": 9999,
										"media": {
											"id": 100,
											"title": {"romaji": "Later Custom", "english": "Later Custom"},
											"format": "TV"
										}
									},
									{
										"mediaId": 200,
										"status": "COMPLETED",
										"progress": 1,
										"score": 75.5,
										"updatedAt": 300,
										"media": {
											"id": 200,
											"title": {"romaji": "Newer Tie", "english": ""},
											"format": "MOVIE",
											"coverImage": {"extraLarge": "https://img.example.com/xl.jpg", "large": "https://img.example.com/l.jpg"}
										}
									}
								]
							}
						]
					}
				}
			}`))
		default:
			t.Fatalf("unexpected chunk %d", chunk)
		}
	}))
	defer server.Close()

	client := NewAniListClientWithURL(server.URL)
	entries, err := client.GetViewerMediaList(context.Background(), token)
	require.NoError(t, err)
	assert.Equal(t, 1, viewerCalls)
	assert.Equal(t, 1, chunk1Calls)
	assert.Equal(t, 1, chunk2Calls)
	require.Len(t, entries, 2)

	// Entry 100: non-custom entry (updatedAt 200) must beat both custom entries (updatedAt 500 and 9999).
	e100 := entries[0]
	assert.Equal(t, int64(100), e100.MediaID)
	assert.Equal(t, "CURRENT", e100.Status)
	assert.Equal(t, 7, e100.Progress)
	assert.Equal(t, 85, e100.ScoreRaw)
	assert.Equal(t, int64(200), e100.UpdatedAt)
	require.NotNil(t, e100.Media.MALID)
	assert.Equal(t, int64(9999), *e100.Media.MALID)
	assert.Equal(t, "Main Romaji", e100.Media.RomajiTitle)
	assert.Equal(t, "Main English", e100.Media.EnglishTitle)
	assert.Equal(t, "TV", e100.Media.Format)
	require.NotNil(t, e100.Media.Episodes)
	assert.Equal(t, 12, *e100.Media.Episodes)
	require.NotNil(t, e100.Media.SeasonYear)
	assert.Equal(t, 2024, *e100.Media.SeasonYear)
	require.NotNil(t, e100.Media.Duration)
	assert.Equal(t, 24, *e100.Media.Duration)
	require.NotNil(t, e100.Media.CountryOfOrigin)
	assert.Equal(t, "JP", *e100.Media.CountryOfOrigin)
	assert.Equal(t, "Line 1\nRock & Roll", e100.Media.Description)
	assert.Equal(t, []string{"Action", "Drama"}, e100.Media.Genres)
	assert.Equal(t, "https://img.example.com/large.jpg", e100.Media.CoverURL)
	require.NotNil(t, e100.Media.StartDate)
	assert.Equal(t, "2024-01-01", *e100.Media.StartDate)

	// Entry 200: both custom lists -> newer updatedAt (300) wins over 100.
	e200 := entries[1]
	assert.Equal(t, int64(200), e200.MediaID)
	assert.Equal(t, "COMPLETED", e200.Status)
	assert.Equal(t, 1, e200.Progress)
	assert.Equal(t, 76, e200.ScoreRaw)
	assert.Equal(t, "https://img.example.com/xl.jpg", e200.Media.CoverURL)
	assert.Nil(t, e200.Media.CountryOfOrigin)
	assert.Nil(t, e200.Media.StartDate)
}

func TestAniListGetViewerMediaList_CapsAt20Chunks(t *testing.T) {
	var collectionCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req graphqlRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		if contains(req.Query, "Viewer") {
			_, _ = w.Write([]byte(`{"data":{"Viewer":{"id":1}}}`))
			return
		}
		collectionCalls.Add(1)
		_, _ = w.Write([]byte(`{"data":{"MediaListCollection":{"hasNextChunk":true,"lists":[]}}}`))
	}))
	defer server.Close()

	client := NewAniListClientWithURL(server.URL)
	entries, err := client.GetViewerMediaList(context.Background(), "tok")
	require.NoError(t, err)
	assert.Empty(t, entries)
	assert.Equal(t, int32(20), collectionCalls.Load())
}

func TestAniListGetViewerMediaList_Errors(t *testing.T) {
	const secret = "ultra-secret-token-xyz"

	t.Run("zero viewer id", func(t *testing.T) {
		var collectionCalled atomic.Bool
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req graphqlRequest
			require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			if contains(req.Query, "MediaListCollection") {
				collectionCalled.Store(true)
			}
			_, _ = w.Write([]byte(`{"data":{"Viewer":{"id":0}}}`))
		}))
		defer server.Close()

		_, err := NewAniListClientWithURL(server.URL).GetViewerMediaList(context.Background(), secret)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "viewer id missing")
		assert.False(t, collectionCalled.Load())
		assert.NotContains(t, err.Error(), secret)
	})

	t.Run("401 on viewer returns TokenInvalidError without leaking token", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"errors":[{"message":"Invalid token"}]}`))
		}))
		defer server.Close()

		_, err := NewAniListClientWithURL(server.URL).GetViewerMediaList(context.Background(), secret)
		var tokenInvalid TokenInvalidError
		require.ErrorAs(t, err, &tokenInvalid)
		assert.NotContains(t, err.Error(), secret)
	})

	t.Run("401 on collection returns TokenInvalidError without leaking token", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req graphqlRequest
			require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			if contains(req.Query, "Viewer") {
				_, _ = w.Write([]byte(`{"data":{"Viewer":{"id":10}}}`))
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"errors":[{"message":"Invalid token"}]}`))
		}))
		defer server.Close()

		_, err := NewAniListClientWithURL(server.URL).GetViewerMediaList(context.Background(), secret)
		var tokenInvalid TokenInvalidError
		require.ErrorAs(t, err, &tokenInvalid)
		assert.NotContains(t, err.Error(), secret)
	})

	t.Run("graphql error on viewer", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"data":null,"errors":[{"message":"Temporarily unavailable"}]}`))
		}))
		defer server.Close()

		_, err := NewAniListClientWithURL(server.URL).GetViewerMediaList(context.Background(), secret)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "AniList GraphQL error: Temporarily unavailable")
		assert.NotContains(t, err.Error(), secret)
	})

	t.Run("graphql error on collection", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req graphqlRequest
			require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			if contains(req.Query, "Viewer") {
				_, _ = w.Write([]byte(`{"data":{"Viewer":{"id":10}}}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":null,"errors":[{"message":"User not found"}]}`))
		}))
		defer server.Close()

		_, err := NewAniListClientWithURL(server.URL).GetViewerMediaList(context.Background(), secret)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "AniList GraphQL error: User not found")
		assert.NotContains(t, err.Error(), secret)
	})
}
