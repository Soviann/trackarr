package service_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Soviann/trackarr/internal/cache"
	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/service/matching"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	t.Cleanup(func() { db.Close() })
	return db
}

func ptr[T any](v T) *T {
	return &v
}

func TestJellyfinSyncService_FetchUserItems(t *testing.T) {
	t.Run("successfully queries items and verifies headers", func(t *testing.T) {
		var receivedToken string
		var receivedPath string
		var receivedQuery string

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			receivedToken = r.Header.Get("X-Emby-Token")
			receivedPath = r.URL.Path
			receivedQuery = r.URL.RawQuery

			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items": []map[string]any{
					{
						"Id":   "jf-movie-1",
						"Name": "Inception",
						"Type": "Movie",
						"ProviderIds": map[string]string{
							"Tmdb": "27205",
							"Imdb": "tt1375666",
						},
					},
				},
				"TotalRecordCount": 1,
			})
		}))
		defer server.Close()

		cfg := service.JellyfinSyncConfig{
			BaseURL:    server.URL,
			APIKey:     "test-api-key",
			UserID:     "user-123",
			HTTPClient: server.Client(),
		}
		svc := service.NewJellyfinSyncService(nil, cfg, testutil.NopLogger())

		items, err := svc.FetchUserItems(context.Background())
		require.NoError(t, err)
		require.Len(t, items, 1)

		assert.Equal(t, "test-api-key", receivedToken)
		assert.Equal(t, "/Users/user-123/Items", receivedPath)
		assert.Equal(t, "includeItemTypes=Movie,Series&recursive=true&fields=ProviderIds", receivedQuery)
		assert.Equal(t, "jf-movie-1", items[0].ID)
		assert.Equal(t, "Inception", items[0].Name)
		assert.Equal(t, "Movie", items[0].Type)
		assert.Equal(t, "27205", items[0].ProviderIds["Tmdb"])
	})

	t.Run("returns error on HTTP 401 unauthorized", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("Invalid authentication token"))
		}))
		defer server.Close()

		cfg := service.JellyfinSyncConfig{
			BaseURL:    server.URL,
			APIKey:     "bad-token",
			UserID:     "user-123",
			HTTPClient: server.Client(),
		}
		svc := service.NewJellyfinSyncService(nil, cfg, testutil.NopLogger())

		items, err := svc.FetchUserItems(context.Background())
		require.Error(t, err)
		assert.Nil(t, items)
		assert.Contains(t, err.Error(), "status 401")
	})
}

func TestJellyfinSyncService_MatchItem(t *testing.T) {
	svc := service.NewJellyfinSyncService(nil, service.JellyfinSyncConfig{}, testutil.NopLogger())

	items := []service.JellyfinLibraryItem{
		{
			ID:   "movie-tmdb",
			Name: "Interstellar",
			Type: "Movie",
			ProviderIds: map[string]string{
				"Tmdb": "157336",
				"Imdb": "tt0816692",
			},
		},
		{
			ID:   "series-tvdb",
			Name: "Breaking Bad",
			Type: "Series",
			ProviderIds: map[string]string{
				"Tvdb": "81189",
			},
		},
		{
			ID:   "movie-imdb-only",
			Name: "Classic Film",
			Type: "Movie",
			ProviderIds: map[string]string{
				"Imdb": "tt0050083",
			},
		},
	}

	t.Run("matches movie by TMDB ID", func(t *testing.T) {
		title := model.Title{
			Type:   model.TitleTypeMovie,
			TMDBID: ptr(int64(157336)),
		}
		matched := svc.MatchItem(title, items)
		require.NotNil(t, matched)
		assert.Equal(t, "movie-tmdb", matched.ID)
	})

	t.Run("matches series by TVDB ID", func(t *testing.T) {
		title := model.Title{
			Type:   model.TitleTypeSeries,
			TVDBID: ptr(int64(81189)),
		}
		matched := svc.MatchItem(title, items)
		require.NotNil(t, matched)
		assert.Equal(t, "series-tvdb", matched.ID)
	})

	t.Run("matches movie by IMDb ID with case and prefix tolerance", func(t *testing.T) {
		title := model.Title{
			Type:   model.TitleTypeMovie,
			IMDBID: ptr("TT0050083"),
		}
		matched := svc.MatchItem(title, items)
		require.NotNil(t, matched)
		assert.Equal(t, "movie-imdb-only", matched.ID)
	})

	t.Run("fails to match if media type differs", func(t *testing.T) {
		title := model.Title{
			Type:   model.TitleTypeSeries, // Should not match movie-tmdb
			TMDBID: ptr(int64(157336)),
		}
		matched := svc.MatchItem(title, items)
		assert.Nil(t, matched)
	})

	t.Run("returns nil when no provider ID matches", func(t *testing.T) {
		title := model.Title{
			Type:   model.TitleTypeMovie,
			TMDBID: ptr(int64(999999)),
		}
		matched := svc.MatchItem(title, items)
		assert.Nil(t, matched)
	})
}

func TestJellyfinSyncService_PushRating(t *testing.T) {
	t.Run("pushes rating >= 6 with likes=true", func(t *testing.T) {
		var receivedPath string
		var receivedRating string
		var receivedLikes string
		var receivedToken string

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			receivedPath = r.URL.Path
			receivedRating = r.URL.Query().Get("rating")
			receivedLikes = r.URL.Query().Get("likes")
			receivedToken = r.Header.Get("X-Emby-Token")
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		cfg := service.JellyfinSyncConfig{
			BaseURL:    server.URL,
			APIKey:     "secret-token",
			UserID:     "user-456",
			HTTPClient: server.Client(),
		}
		svc := service.NewJellyfinSyncService(nil, cfg, testutil.NopLogger())

		err := svc.PushRating(context.Background(), "item-789", 8)
		require.NoError(t, err)

		assert.Equal(t, "/Users/user-456/Items/item-789/Rating", receivedPath)
		assert.Equal(t, "8", receivedRating)
		assert.Equal(t, "true", receivedLikes)
		assert.Equal(t, "secret-token", receivedToken)
	})

	t.Run("pushes rating < 6 with likes=false", func(t *testing.T) {
		var receivedLikes string

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			receivedLikes = r.URL.Query().Get("likes")
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		cfg := service.JellyfinSyncConfig{
			BaseURL:    server.URL,
			APIKey:     "token",
			UserID:     "user-1",
			HTTPClient: server.Client(),
		}
		svc := service.NewJellyfinSyncService(nil, cfg, testutil.NopLogger())

		err := svc.PushRating(context.Background(), "item-1", 4)
		require.NoError(t, err)
		assert.Equal(t, "false", receivedLikes)
	})

	t.Run("returns error on server failure", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("database lock"))
		}))
		defer server.Close()

		cfg := service.JellyfinSyncConfig{
			BaseURL:    server.URL,
			APIKey:     "token",
			UserID:     "user-1",
			HTTPClient: server.Client(),
		}
		svc := service.NewJellyfinSyncService(nil, cfg, testutil.NopLogger())

		err := svc.PushRating(context.Background(), "item-1", 7)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "status 500")
	})
}

func TestJellyfinSyncService_SyncRatings(t *testing.T) {
	t.Run("validates missing configuration", func(t *testing.T) {
		svc := service.NewJellyfinSyncService(nil, service.JellyfinSyncConfig{}, testutil.NopLogger())
		summary, err := svc.SyncRatings(context.Background())
		require.Error(t, err)
		assert.Equal(t, 0, summary.Matched)
		assert.Contains(t, err.Error(), "missing required configuration")
	})

	t.Run("dry run mode previews updates without executing POST", func(t *testing.T) {
		db := setupTestDB(t)

		rating9 := 9
		testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2010,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			MyRating:    &rating9,
			TMDBID:      ptr(int64(27205)),
		}, []model.TitleName{{Name: "Inception", Language: "en", IsPrimary: true}})

		var postCallCount int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"Items": []map[string]any{
						{
							"Id":   "jf-inception",
							"Name": "Inception",
							"Type": "Movie",
							"ProviderIds": map[string]string{
								"Tmdb": "27205",
							},
						},
					},
					"TotalRecordCount": 1,
				})
				return
			}
			if r.Method == http.MethodPost {
				atomic.AddInt32(&postCallCount, 1)
				w.WriteHeader(http.StatusOK)
			}
		}))
		defer server.Close()

		cfg := service.JellyfinSyncConfig{
			BaseURL:       server.URL,
			APIKey:        "test-token",
			UserID:        "user-abc",
			DryRun:        true,
			HTTPClient:    server.Client(),
			ThrottleDelay: -1, // disable throttling
		}
		svc := service.NewJellyfinSyncService(db, cfg, testutil.NopLogger())

		summary, err := svc.SyncRatings(context.Background())
		require.NoError(t, err)

		assert.Equal(t, 1, summary.Matched)
		assert.Equal(t, 1, summary.Skipped)
		assert.Equal(t, 0, summary.Updated)
		assert.Equal(t, 0, summary.Missing)
		assert.Equal(t, 0, summary.Errors)
		assert.Equal(t, int32(0), atomic.LoadInt32(&postCallCount), "No POST should be performed in dry-run mode")
	})

	t.Run("live sync mode updates ratings, skips identical ratings, and tracks missing items", func(t *testing.T) {
		db := setupTestDB(t)

		rating9 := 9
		rating8 := 8
		rating7 := 7

		// Title 1: matched and needs update
		testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2014,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			MyRating:    &rating9,
			TMDBID:      ptr(int64(157336)),
		}, []model.TitleName{{Name: "Interstellar", Language: "en", IsPrimary: true}})

		// Title 2: matched and already has identical rating on Jellyfin
		testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2008,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			MyRating:    &rating8,
			TVDBID:      ptr(int64(81189)),
		}, []model.TitleName{{Name: "Breaking Bad", Language: "en", IsPrimary: true}})

		// Title 3: rated in Trackarr but missing in Jellyfin
		testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2023,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			MyRating:    &rating7,
			TMDBID:      ptr(int64(872585)),
		}, []model.TitleName{{Name: "Oppenheimer", Language: "en", IsPrimary: true}})

		var postedItemIDs []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"Items": []map[string]any{
						{
							"Id":   "jf-interstellar",
							"Name": "Interstellar",
							"Type": "Movie",
							"ProviderIds": map[string]string{
								"Tmdb": "157336",
							},
							"UserData": map[string]any{
								"Rating": 6.0, // Different rating
							},
						},
						{
							"Id":   "jf-bb",
							"Name": "Breaking Bad",
							"Type": "Series",
							"ProviderIds": map[string]string{
								"Tvdb": "81189",
							},
							"UserData": map[string]any{
								"Rating": 8.0, // Same rating -> skipped
							},
						},
					},
					"TotalRecordCount": 2,
				})
				return
			}
			if r.Method == http.MethodPost {
				postedItemIDs = append(postedItemIDs, r.URL.Path)
				w.WriteHeader(http.StatusOK)
			}
		}))
		defer server.Close()

		var sleptDurations []time.Duration
		cfg := service.JellyfinSyncConfig{
			BaseURL:       server.URL,
			APIKey:        "valid-token",
			UserID:        "user-xyz",
			DryRun:        false,
			HTTPClient:    server.Client(),
			ThrottleDelay: 10 * time.Millisecond,
		}
		svc := service.NewJellyfinSyncService(db, cfg, testutil.NopLogger())
		svc.SetSleepFn(func(d time.Duration) {
			sleptDurations = append(sleptDurations, d)
		})

		summary, err := svc.SyncRatings(context.Background())
		require.NoError(t, err)

		assert.Equal(t, 2, summary.Matched)
		assert.Equal(t, 1, summary.Updated)
		assert.Equal(t, 1, summary.Skipped)
		assert.Equal(t, 1, summary.Missing)
		assert.Equal(t, 0, summary.Errors)

		require.Len(t, postedItemIDs, 1)
		assert.Equal(t, "/Users/user-xyz/Items/jf-interstellar/Rating", postedItemIDs[0])
		assert.Equal(t, []time.Duration{10 * time.Millisecond}, sleptDurations)
	})

	t.Run("handles post rating HTTP errors gracefully", func(t *testing.T) {
		db := setupTestDB(t)

		rating9 := 9
		testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2014,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			MyRating:    &rating9,
			TMDBID:      ptr(int64(157336)),
		}, []model.TitleName{{Name: "Interstellar", Language: "en", IsPrimary: true}})

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"Items": []map[string]any{
						{
							"Id":   "jf-interstellar",
							"Name": "Interstellar",
							"Type": "Movie",
							"ProviderIds": map[string]string{
								"Tmdb": "157336",
							},
						},
					},
					"TotalRecordCount": 1,
				})
				return
			}
			if r.Method == http.MethodPost {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte("internal database error"))
			}
		}))
		defer server.Close()

		cfg := service.JellyfinSyncConfig{
			BaseURL:       server.URL,
			APIKey:        "valid-token",
			UserID:        "user-xyz",
			DryRun:        false,
			HTTPClient:    server.Client(),
			ThrottleDelay: -1,
		}
		svc := service.NewJellyfinSyncService(db, cfg, testutil.NopLogger())

		summary, err := svc.SyncRatings(context.Background())
		require.NoError(t, err) // Overall process does not fail on per-item error

		assert.Equal(t, 1, summary.Matched)
		assert.Equal(t, 0, summary.Updated)
		assert.Equal(t, 0, summary.Skipped)
		assert.Equal(t, 0, summary.Missing)
		assert.Equal(t, 1, summary.Errors)
	})
}

func TestJellyfinSyncService_TestConnectionAndSingleTitle(t *testing.T) {
	db := setupTestDB(t)
	rating8 := 8
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 2014, Status: model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed, MyRating: &rating8, TMDBID: ptr(int64(157336)),
	}, []model.TitleName{{Name: "Interstellar", Language: "en", IsPrimary: true}})

	var pushedPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.Contains(r.URL.RawQuery, "limit=1") {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"Items":[]}`))
			return
		}
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items": []map[string]any{{
					"Id":          "jf-1",
					"Name":        "Interstellar",
					"Type":        "Movie",
					"ProviderIds": map[string]string{"Tmdb": "157336"},
				}},
			})
			return
		}
		if r.Method == http.MethodPost {
			pushedPath = r.URL.Path
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer server.Close()

	svc := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{
		BaseURL: server.URL, APIKey: "tok", UserID: "u1", HTTPClient: server.Client(), ThrottleDelay: -1,
	}, testutil.NopLogger())

	require.NoError(t, svc.TestConnection(context.Background()))
	require.NoError(t, svc.SyncSingleTitle(context.Background(), titleID))
	assert.Equal(t, "/Users/u1/Items/jf-1/Rating", pushedPath)
}

func TestTitleService_Update_EnqueuesJellyfinRatingPush(t *testing.T) {
	db := setupTestDB(t)
	titleRepo := repository.NewTitleRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	titleSvc := service.NewTitleService(db, titleRepo, taskRepo, nil)

	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Test Movie", Language: "en", IsPrimary: true}})

	before, err := titleRepo.GetByID(titleID)
	require.NoError(t, err)

	// 1. Not configured -> does NOT enqueue
	r7 := 7
	require.NoError(t, titleSvc.Update(context.Background(), titleID, repository.TitleUpdate{MyRating: &r7}, before, nil, &r7, false))
	tasks, err := taskRepo.ListPending()
	require.NoError(t, err)
	assert.Empty(t, tasks)

	// 2. Configured -> enqueues TaskTypeJellyfinRatingPush on rating change
	tx, err := db.Begin()
	require.NoError(t, err)
	sw := repository.NewSettingWriter(tx)
	require.NoError(t, sw.Set(context.Background(), "jellyfin_url", "http://localhost:8096"))
	require.NoError(t, sw.Set(context.Background(), "jellyfin_api_key", "key"))
	require.NoError(t, sw.Set(context.Background(), "jellyfin_user_id", "user1"))
	require.NoError(t, tx.Commit())

	before, err = titleRepo.GetByID(titleID)
	require.NoError(t, err)
	r9 := 9
	require.NoError(t, titleSvc.Update(context.Background(), titleID, repository.TitleUpdate{MyRating: &r9}, before, nil, &r9, false))
	tasks, err = taskRepo.ListPending()
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	assert.Equal(t, model.TaskTypeJellyfinRatingPush, tasks[0].TaskType)
}

func TestJellyfinSyncService_FetchUserMovies(t *testing.T) {
	t.Run("queries Movie items and decodes ProductionYear and UserData.Played", func(t *testing.T) {
		var receivedToken, receivedAccept, receivedPath, receivedQuery string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			receivedToken = r.Header.Get("X-Emby-Token")
			receivedAccept = r.Header.Get("Accept")
			receivedPath = r.URL.Path
			receivedQuery = r.URL.RawQuery

			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items": []map[string]any{
					{
						"Id":             "jf-m1",
						"Name":           "Inception",
						"Type":           "Movie",
						"ProductionYear": 2010,
						"ProviderIds":    map[string]string{"Tmdb": "27205", "Imdb": "tt1375666"},
						"UserData":       map[string]any{"Played": false},
					},
				},
				"TotalRecordCount": 1,
			})
		}))
		defer server.Close()

		svc := service.NewJellyfinSyncService(nil, service.JellyfinSyncConfig{
			BaseURL:    server.URL,
			APIKey:     "secret-api-key",
			UserID:     "user-99",
			HTTPClient: server.Client(),
		}, testutil.NopLogger())

		items, err := svc.FetchUserMovies(context.Background())
		require.NoError(t, err)
		require.Len(t, items, 1)
		assert.Equal(t, "secret-api-key", receivedToken)
		assert.Equal(t, "application/json", receivedAccept)
		assert.Equal(t, "/Users/user-99/Items", receivedPath)
		assert.Equal(t, "includeItemTypes=Movie&recursive=true&fields=ProviderIds", receivedQuery)
		assert.Equal(t, 2010, items[0].ProductionYear)
		require.NotNil(t, items[0].UserData)
		assert.False(t, items[0].UserData.Played)
	})

	t.Run("validates baseURL scheme and host", func(t *testing.T) {
		for _, badURL := range []string{"", "   ", "/relative", "ftp://jellyfin.local:8096", "http://", "://broken"} {
			svc := service.NewJellyfinSyncService(nil, service.JellyfinSyncConfig{
				BaseURL: badURL,
				APIKey:  "api-key",
				UserID:  "user-1",
			}, testutil.NopLogger())

			items, err := svc.FetchUserMovies(context.Background())
			require.Error(t, err, "expected error for URL %q", badURL)
			assert.Nil(t, items)
		}
	})
}

func TestJellyfinSyncService_SyncUnwatchedMovies_CreatesAndIdempotent(t *testing.T) {
	db := setupTestDB(t)

	var reqCount atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqCount.Add(1)
		assert.Equal(t, "jf-token", r.Header.Get("X-Emby-Token"))
		assert.Equal(t, "/Users/u-42/Items", r.URL.Path)
		assert.Equal(t, "includeItemTypes=Movie&recursive=true&fields=ProviderIds", r.URL.RawQuery)

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Items": []map[string]any{
				{
					"Id":             "jf-unwatched-1",
					"Name":           "  The Matrix  ",
					"Type":           "Movie",
					"ProductionYear": 1999,
					"ProviderIds": map[string]string{
						"tmdb": "603",
						"IMDB": "  TT0133093  ",
						"tvdb": "155",
					},
					"UserData": map[string]any{"Played": false},
				},
				{
					"Id":             "jf-unwatched-2",
					"Name":           "Obscure Indie Film",
					"Type":           "movie",
					"ProductionYear": 2250, // out of bounds -> clamped to 0
					"ProviderIds": map[string]string{
						"Imdb": "tt9990001",
						"Tmdb": "-5", // non-positive ignored
					},
					// UserData omitted -> nil -> unwatched
				},
				{
					"Id":             "jf-watched-3",
					"Name":           "Already Watched",
					"Type":           "Movie",
					"ProductionYear": 2020,
					"ProviderIds":    map[string]string{"Tmdb": "55555"},
					"UserData":       map[string]any{"Played": true},
				},
				{
					"Id":             "jf-series-4",
					"Name":           "Some Series",
					"Type":           "Series",
					"ProductionYear": 2021,
					"ProviderIds":    map[string]string{"Tmdb": "77777"},
					"UserData":       map[string]any{"Played": false},
				},
			},
			"TotalRecordCount": 4,
		})
	}))
	defer server.Close()

	svc := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{
		BaseURL:    server.URL,
		APIKey:     "jf-token",
		UserID:     "u-42",
		HTTPClient: server.Client(),
	}, testutil.NopLogger())

	summary, err := svc.SyncUnwatchedMovies(context.Background())
	require.NoError(t, err)
	assert.Equal(t, service.JellyfinMovieSyncSummary{
		DryRun:    false,
		Fetched:   4,
		Unwatched: 2,
		Created:   2,
		Skipped:   0,
		Errors:    0,
	}, summary)

	titleRepo := repository.NewTitleRepository(db)
	titles, err := titleRepo.ListAll()
	require.NoError(t, err)
	require.Len(t, titles, 2)

	byExtID := map[string]model.Title{}
	for _, title := range titles {
		require.NotNil(t, title.ExternalSourceID)
		byExtID[*title.ExternalSourceID] = title
	}

	m1, ok := byExtID["jf-unwatched-1"]
	require.True(t, ok)
	assert.Equal(t, model.TitleTypeMovie, m1.Type)
	assert.Equal(t, 1999, m1.Year)
	assert.Equal(t, model.TitleStatusPlanToWatch, m1.Status)
	assert.Equal(t, model.MatchStatusConfirmed, m1.MatchStatus)
	require.NotNil(t, m1.MatchSource)
	assert.Equal(t, "jellyfin_sync", *m1.MatchSource)
	require.NotNil(t, m1.OriginalTitle)
	assert.Equal(t, "The Matrix", *m1.OriginalTitle)
	assert.Equal(t, "The Matrix", m1.PrimaryName())
	assert.True(t, m1.ArrIgnored)
	assert.NotNil(t, m1.DownloadedAt)
	require.NotNil(t, m1.TMDBID)
	assert.Equal(t, int64(603), *m1.TMDBID)
	require.NotNil(t, m1.IMDBID)
	assert.Equal(t, "tt0133093", *m1.IMDBID)
	require.NotNil(t, m1.TVDBID)
	assert.Equal(t, int64(155), *m1.TVDBID)

	m2, ok := byExtID["jf-unwatched-2"]
	require.True(t, ok)
	assert.Equal(t, model.TitleTypeMovie, m2.Type)
	assert.Equal(t, 0, m2.Year)
	assert.Equal(t, model.TitleStatusPlanToWatch, m2.Status)
	assert.Equal(t, model.MatchStatusPendingReview, m2.MatchStatus)
	assert.Nil(t, m2.TMDBID)
	require.NotNil(t, m2.IMDBID)
	assert.Equal(t, "tt9990001", *m2.IMDBID)
	assert.True(t, m2.ArrIgnored)
	assert.NotNil(t, m2.DownloadedAt)

	var watchEventCount int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM watch_events`).Scan(&watchEventCount))
	assert.Equal(t, 0, watchEventCount)

	taskRepo := repository.NewTaskRepository(db)
	tasks, err := taskRepo.ListPending()
	require.NoError(t, err)
	require.Len(t, tasks, 2)
	for _, task := range tasks {
		assert.Equal(t, model.TaskTypeEnrichment, task.TaskType)
		var payload service.EnrichmentPayload
		require.NoError(t, json.Unmarshal([]byte(task.Payload), &payload))
		require.NotNil(t, task.DedupKey)
		assert.Equal(t, "enrichment:"+strconv.FormatInt(payload.TitleID, 10), *task.DedupKey)
		assert.False(t, payload.PreserveMatch)
		assert.Equal(t, model.TitleTypeMovie, payload.TitleType)
	}

	// Second run must skip all existing movies without creating duplicates or new tasks
	summary2, err := svc.SyncUnwatchedMovies(context.Background())
	require.NoError(t, err)
	assert.Equal(t, service.JellyfinMovieSyncSummary{
		DryRun:    false,
		Fetched:   4,
		Unwatched: 2,
		Created:   0,
		Skipped:   2,
		Errors:    0,
	}, summary2)

	titlesAfter, err := titleRepo.ListAll()
	require.NoError(t, err)
	assert.Len(t, titlesAfter, 2)
	tasksAfter, err := taskRepo.ListPending()
	require.NoError(t, err)
	assert.Len(t, tasksAfter, 2)
	assert.Equal(t, int32(2), reqCount.Load())
}

func TestJellyfinSyncService_SyncUnwatchedMovies_DeduplicationAndPreservation(t *testing.T) {
	db := setupTestDB(t)

	rating9 := 9
	rating8 := 8
	rating3 := 3

	idByTMDB := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 2010, Status: model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed, TMDBID: ptr(int64(27205)), MyRating: &rating9,
	}, []model.TitleName{{Name: "Inception", Language: "en", IsPrimary: true}})
	testutil.CreateWatchEvent(t, db, &model.WatchEvent{TitleID: idByTMDB, Source: model.WatchEventSourceManual})

	idByIMDB := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 1999, Status: model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed, IMDBID: ptr("tt0137523"), MyRating: &rating8,
	}, []model.TitleName{{Name: "Fight Club", Language: "en", IsPrimary: true}})

	idByExtID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 2005, Status: model.TitleStatusDropped,
		MatchStatus: model.MatchStatusConfirmed, ExternalSourceID: ptr("jf-ext-3"), MyRating: &rating3,
	}, []model.TitleName{{Name: "Dropped Movie", Language: "en", IsPrimary: true}})

	idByNameYear := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 2021, Status: model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Items": []map[string]any{
				{
					"Id": "jf-new-ext-1", "Name": "Inception Renamed", "Type": "Movie", "ProductionYear": 2010,
					"ProviderIds": map[string]string{"Tmdb": "27205"},
				},
				{
					"Id": "jf-new-ext-2", "Name": "Fight Club", "Type": "Movie", "ProductionYear": 1999,
					"ProviderIds": map[string]string{"Imdb": "TT0137523"},
				},
				{
					"Id": "jf-ext-3", "Name": "Dropped Movie", "Type": "Movie", "ProductionYear": 2005,
					"ProviderIds": map[string]string{},
				},
				{
					"Id": "jf-dune-2021", "Name": "Dune", "Type": "Movie", "ProductionYear": 2021,
					"ProviderIds": map[string]string{},
				},
				{
					// Different year -> must NOT collide with Dune (2021)
					"Id": "jf-dune-1984", "Name": "Dune", "Type": "Movie", "ProductionYear": 1984,
					"ProviderIds": map[string]string{},
				},
				{
					// Empty name and no TMDB/IMDb -> unidentifiable -> skipped
					"Id": "jf-no-identity", "Name": "   ", "Type": "", "ProductionYear": 2022,
					"ProviderIds": map[string]string{"Tvdb": "1234"},
				},
				{
					// Empty name but valid TMDB -> created with fallback name
					"Id": "jf-id-only", "Name": "", "Type": "", "ProductionYear": 2023,
					"ProviderIds": map[string]string{"Tmdb": "998877"},
				},
			},
		})
	}))
	defer server.Close()

	svc := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{
		BaseURL:    server.URL,
		APIKey:     "k",
		UserID:     "u",
		HTTPClient: server.Client(),
	}, testutil.NopLogger())

	summary, err := svc.SyncUnwatchedMovies(context.Background())
	require.NoError(t, err)
	assert.Equal(t, service.JellyfinMovieSyncSummary{
		DryRun:    false,
		Fetched:   7,
		Unwatched: 7,
		Created:   2,
		Skipped:   5,
		Errors:    0,
	}, summary)

	titleRepo := repository.NewTitleRepository(db)
	weRepo := repository.NewWatchEventRepository(db)

	// Existing titles untouched
	gotTMDB, err := titleRepo.GetByID(idByTMDB)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusCompleted, gotTMDB.Status)
	require.NotNil(t, gotTMDB.MyRating)
	assert.Equal(t, 9, *gotTMDB.MyRating)
	assert.Nil(t, gotTMDB.DownloadedAt)
	countWE, err := weRepo.CountByTitleID(idByTMDB)
	require.NoError(t, err)
	assert.Equal(t, 1, countWE)

	gotIMDB, err := titleRepo.GetByID(idByIMDB)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusWatching, gotIMDB.Status)
	require.NotNil(t, gotIMDB.MyRating)
	assert.Equal(t, 8, *gotIMDB.MyRating)

	gotExt, err := titleRepo.GetByID(idByExtID)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusDropped, gotExt.Status)
	require.NotNil(t, gotExt.MyRating)
	assert.Equal(t, 3, *gotExt.MyRating)

	gotNameYear, err := titleRepo.GetByID(idByNameYear)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusCompleted, gotNameYear.Status)

	// Dune 1984 and TMDB 998877 were created
	dune1984, err := titleRepo.FindByNameAndType("Dune", model.TitleTypeMovie, 1984)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusPlanToWatch, dune1984.Status)
	assert.Equal(t, model.MatchStatusPendingReview, dune1984.MatchStatus)

	tmdbOnlyID := int64(998877)
	movieType := model.TitleTypeMovie
	tmdbOnly, err := titleRepo.FindByExternalID(nil, &tmdbOnlyID, nil, nil, nil, &movieType)
	require.NoError(t, err)
	assert.Equal(t, "TMDB 998877", tmdbOnly.PrimaryName())
	assert.Equal(t, model.MatchStatusConfirmed, tmdbOnly.MatchStatus)
}

func TestJellyfinSyncService_SyncUnwatchedMovies_DynamicSettingsAndMissingConfig(t *testing.T) {
	var httpCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Items": []map[string]any{
				{
					"Id":          "jf-dyn-1",
					"Name":        "Dynamic Movie",
					"Type":        "Movie",
					"ProviderIds": map[string]string{"Tmdb": "101"},
				},
			},
		})
	}))
	defer server.Close()

	for _, missingKey := range []string{"none", repository.SettingKeyJellyfinURL, repository.SettingKeyJellyfinAPIKey, repository.SettingKeyJellyfinUserID} {
		db := setupTestDB(t)
		if missingKey != "none" {
			tx, err := db.Begin()
			require.NoError(t, err)
			sw := repository.NewSettingWriter(tx)
			if missingKey != repository.SettingKeyJellyfinURL {
				require.NoError(t, sw.Set(context.Background(), repository.SettingKeyJellyfinURL, server.URL))
			}
			if missingKey != repository.SettingKeyJellyfinAPIKey {
				require.NoError(t, sw.Set(context.Background(), repository.SettingKeyJellyfinAPIKey, "dyn-key"))
			}
			if missingKey != repository.SettingKeyJellyfinUserID {
				require.NoError(t, sw.Set(context.Background(), repository.SettingKeyJellyfinUserID, "dyn-user"))
			}
			require.NoError(t, tx.Commit())
		}

		svc := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{HTTPClient: server.Client()}, testutil.NopLogger())
		summary, err := svc.SyncUnwatchedMovies(context.Background())
		require.NoError(t, err)
		assert.Equal(t, service.JellyfinMovieSyncSummary{}, summary)
	}
	assert.Equal(t, int32(0), httpCalls.Load(), "no HTTP requests when any credential is missing")

	// Dynamic reload on same service instance once settings are saved
	db := setupTestDB(t)
	svc := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{HTTPClient: server.Client()}, testutil.NopLogger())

	summary, err := svc.SyncUnwatchedMovies(context.Background())
	require.NoError(t, err)
	assert.Equal(t, service.JellyfinMovieSyncSummary{}, summary)
	assert.Equal(t, int32(0), httpCalls.Load())

	tx, err := db.Begin()
	require.NoError(t, err)
	sw := repository.NewSettingWriter(tx)
	require.NoError(t, sw.Set(context.Background(), repository.SettingKeyJellyfinURL, server.URL))
	require.NoError(t, sw.Set(context.Background(), repository.SettingKeyJellyfinAPIKey, "dyn-key"))
	require.NoError(t, sw.Set(context.Background(), repository.SettingKeyJellyfinUserID, "dyn-user"))
	require.NoError(t, tx.Commit())

	summary, err = svc.SyncUnwatchedMovies(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, summary.Created)
	assert.Equal(t, int32(1), httpCalls.Load())
}

func TestJellyfinSyncService_SyncUnwatchedMovies_DryRun(t *testing.T) {
	db := setupTestDB(t)
	testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 2010, Status: model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed, TMDBID: ptr(int64(27205)),
	}, []model.TitleName{{Name: "Inception", Language: "en", IsPrimary: true}})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Items": []map[string]any{
				{"Id": "jf-1", "Name": "Inception", "Type": "Movie", "ProviderIds": map[string]string{"Tmdb": "27205"}},
				{"Id": "jf-2", "Name": "New Movie", "Type": "Movie", "ProviderIds": map[string]string{"Tmdb": "603"}},
				{"Id": "jf-3", "Name": "Watched Movie", "Type": "Movie", "ProviderIds": map[string]string{"Tmdb": "999"}, "UserData": map[string]any{"Played": true}},
				{"Id": "jf-4", "Name": "Some Series", "Type": "Series", "ProviderIds": map[string]string{"Tmdb": "888"}},
			},
		})
	}))
	defer server.Close()

	svc := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{
		BaseURL:    server.URL,
		APIKey:     "k",
		UserID:     "u",
		DryRun:     true,
		HTTPClient: server.Client(),
	}, testutil.NopLogger())

	summary, err := svc.SyncUnwatchedMovies(context.Background())
	require.NoError(t, err)
	assert.Equal(t, service.JellyfinMovieSyncSummary{
		DryRun:    true,
		Fetched:   4,
		Unwatched: 2,
		Created:   1,
		Skipped:   1,
		Errors:    0,
	}, summary)

	titles, err := repository.NewTitleRepository(db).ListAll()
	require.NoError(t, err)
	assert.Len(t, titles, 1)

	tasks, err := repository.NewTaskRepository(db).ListPending()
	require.NoError(t, err)
	assert.Empty(t, tasks)
}

func TestJellyfinSyncService_SyncUnwatchedMovies_NoWriteLockAndEnrichmentPipeline(t *testing.T) {
	db := setupTestDB(t)
	dataDir := t.TempDir()

	// Encode a minimal valid 1x1 PNG so CoverService.ExtractAndStoreAccent succeeds
	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 20, G: 120, B: 220, A: 255})
	require.NoError(t, png.Encode(&pngBuf, img))

	tmdbMux := http.NewServeMux()
	tmdbMux.HandleFunc("/movie/27205", func(w http.ResponseWriter, r *http.Request) {
		poster := "/poster27205.png"
		rt := 148
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":           27205,
			"title":        "Inception",
			"overview":     "A thief steals secrets through dream-sharing.",
			"release_date": "2010-07-16",
			"poster_path":  poster,
			"imdb_id":      "tt1375666",
			"runtime":      rt,
			"vote_average": 8.4,
			"genres":       []map[string]any{{"id": 28, "name": "Action"}},
		})
	})
	tmdbMux.HandleFunc("/movie/27205/translations", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"translations": []map[string]any{
				{"iso_639_1": "en", "data": map[string]string{"title": "Inception"}},
				{"iso_639_1": "fr", "data": map[string]string{"title": "Inception"}},
			},
		})
	})
	tmdbMux.HandleFunc("/image/poster27205.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBuf.Bytes())
	})
	tmdbServer := httptest.NewServer(tmdbMux)
	defer tmdbServer.Close()

	tmdbClient := matching.NewTMDBClient("test-tmdb-key")
	tmdbClient.SetBaseURL(tmdbServer.URL)

	var concurrentWriteErr error
	jfServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Prove writeDB (MaxOpenConns=1) is NOT locked while FetchUserMovies executes
		txCtx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		concurrentWriteErr = database.WithTxContext(txCtx, db, func(tx *sql.Tx) error {
			return repository.NewSettingWriter(tx).Set(txCtx, "probe_key", "probe_ok")
		})

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Items": []map[string]any{
				{
					"Id":             "jf-inception",
					"Name":           "Inception",
					"Type":           "Movie",
					"ProductionYear": 2010,
					"ProviderIds":    map[string]string{"Tmdb": "27205"},
				},
			},
		})
	}))
	defer jfServer.Close()

	limiter := service.NewAPILimiter(20, 5)
	svc := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{
		BaseURL:    jfServer.URL,
		APIKey:     "k",
		UserID:     "u",
		HTTPClient: jfServer.Client(),
	}, testutil.NopLogger())
	svc.SetAPILimiter(limiter)

	summary, err := svc.SyncUnwatchedMovies(context.Background())
	require.NoError(t, err)
	require.NoError(t, concurrentWriteErr, "writeDB transaction must not block during FetchUserMovies HTTP call")
	assert.Equal(t, 1, summary.Created)

	pipeline := matching.NewPipeline(tmdbClient, nil, nil, nil, dataDir)
	titleRepo := repository.NewTitleRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	settingRepo := repository.NewSettingRepository(db)
	titleSvc := service.NewTitleService(db, titleRepo, taskRepo, pipeline)
	coverSvc := service.NewCoverService(db, titleRepo, tmdbClient, nil, dataDir)
	coverSvc.SetAPILimiter(limiter)

	worker := service.NewTaskQueueWorker(taskRepo, titleRepo, pipeline, tmdbClient, nil, nil, settingRepo, dataDir, titleSvc, db)
	worker.SetCovers(coverSvc)
	worker.SetAPILimiter(limiter)

	var due []model.Task
	require.NoError(t, database.WithTxContext(context.Background(), db, func(tx *sql.Tx) error {
		var fetchErr error
		due, fetchErr = repository.NewTaskWriter(tx).FetchDue(context.Background(), 10)
		return fetchErr
	}))
	require.Len(t, due, 1)

	require.NoError(t, limiter.Wait(context.Background()))
	worker.ProcessTask(context.Background(), due[0])

	// Enrichment task should now be completed (deleted from task_queue)
	pendingAfter, err := taskRepo.ListPending()
	require.NoError(t, err)
	assert.Empty(t, pendingAfter)

	tmdbID := int64(27205)
	movieType := model.TitleTypeMovie
	enriched, err := titleRepo.FindByExternalID(nil, &tmdbID, nil, nil, nil, &movieType)
	require.NoError(t, err)
	require.NotNil(t, enriched.Overview)
	assert.Equal(t, "A thief steals secrets through dream-sharing.", *enriched.Overview)
	require.NotNil(t, enriched.Runtime)
	assert.Equal(t, 148, *enriched.Runtime)
	require.NotNil(t, enriched.CoverURL)
	assert.Equal(t, "poster27205.png", *enriched.CoverURL)
	assert.NotNil(t, enriched.AccentHex)
	assert.Contains(t, enriched.Genres, "Action")

	_, statErr := os.Stat(filepath.Join(dataDir, "covers", "poster27205.png"))
	assert.NoError(t, statErr)
}

func TestJellyfinSyncService_SyncSingleTitle_ZeroRequestShortCircuits(t *testing.T) {
	db := setupTestDB(t)

	var httpCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpCalls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	svc := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{
		BaseURL:    server.URL,
		APIKey:     "tok",
		UserID:     "u1",
		HTTPClient: server.Client(),
	}, testutil.NopLogger())

	// Missing title ID -> nil, 0 HTTP calls
	require.NoError(t, svc.SyncSingleTitle(context.Background(), 99999))

	// Title with nil rating
	noRatingID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 2020, Status: model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed, TMDBID: ptr(int64(101)),
	}, []model.TitleName{{Name: "Unrated Movie", Language: "en", IsPrimary: true}})
	require.NoError(t, svc.SyncSingleTitle(context.Background(), noRatingID))

	// Title with rating but zero lookup identifiers (whitespace external ID / invalid imdb)
	rating8 := 8
	noIDs := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 2021, Status: model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusUnconfirmed, MyRating: &rating8,
		ExternalSourceID: ptr("   "), IMDBID: ptr("tt"),
	}, []model.TitleName{{Name: "No External IDs", Language: "en", IsPrimary: true}})
	require.NoError(t, svc.SyncSingleTitle(context.Background(), noIDs))

	// Unconfigured Jellyfin service -> nil, 0 HTTP calls
	unconfiguredSvc := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{
		HTTPClient: server.Client(),
	}, testutil.NopLogger())
	withTMDB := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 2022, Status: model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed, MyRating: &rating8, TMDBID: ptr(int64(102)),
	}, []model.TitleName{{Name: "Configured Check", Language: "en", IsPrimary: true}})
	require.NoError(t, unconfiguredSvc.SyncSingleTitle(context.Background(), withTMDB))

	assert.Equal(t, int32(0), httpCalls.Load())
}

func TestJellyfinSyncService_SyncSingleTitle_DirectByExternalSourceIDAndValidation(t *testing.T) {
	t.Run("resolves directly by external_source_id without listing library", func(t *testing.T) {
		db := setupTestDB(t)
		rating9 := 9
		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeSeries, Year: 2008, Status: model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed, MyRating: &rating9,
			ExternalSourceID: ptr("jf-bb-id"), TVDBID: ptr(int64(81189)),
		}, []model.TitleName{{Name: "Breaking Bad", Language: "en", IsPrimary: true}})

		var listCalls, directCalls, pushCalls atomic.Int32
		var pushedPath, pushedQuery string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/Users/u1/Items" {
				listCalls.Add(1)
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			if r.Method == http.MethodGet && r.URL.Path == "/Users/u1/Items/jf-bb-id" {
				directCalls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"Id":          "jf-bb-id",
					"Name":        "Breaking Bad",
					"Type":        "Series",
					"ProviderIds": map[string]string{"Tvdb": "81189", "Imdb": "tt0903747"},
					"UserData":    map[string]any{"Rating": 7.0},
				})
				return
			}
			if r.Method == http.MethodPost {
				pushCalls.Add(1)
				pushedPath = r.URL.Path
				pushedQuery = r.URL.RawQuery
				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer server.Close()

		svc := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{
			BaseURL: server.URL, APIKey: "tok", UserID: "u1", HTTPClient: server.Client(),
		}, testutil.NopLogger())

		require.NoError(t, svc.SyncSingleTitle(context.Background(), titleID))
		assert.Equal(t, int32(0), listCalls.Load())
		assert.Equal(t, int32(1), directCalls.Load())
		assert.Equal(t, int32(1), pushCalls.Load())
		assert.Equal(t, "/Users/u1/Items/jf-bb-id/Rating", pushedPath)
		assert.Equal(t, "rating=9&likes=true", pushedQuery)

		// Second run with same rating must hit cache and skip both GET and POST
		require.NoError(t, svc.SyncSingleTitle(context.Background(), titleID))
		assert.Equal(t, int32(1), directCalls.Load())
		assert.Equal(t, int32(1), pushCalls.Load())

		// Updating rating in DB reuses cached item (0 GETs) and pushes new rating
		tx, err := db.Begin()
		require.NoError(t, err)
		r5 := 5
		require.NoError(t, repository.NewTitleWriter(tx).Update(context.Background(), titleID, repository.TitleUpdate{MyRating: &r5}))
		require.NoError(t, tx.Commit())

		require.NoError(t, svc.SyncSingleTitle(context.Background(), titleID))
		assert.Equal(t, int32(1), directCalls.Load())
		assert.Equal(t, int32(2), pushCalls.Load())
		assert.Equal(t, "rating=5&likes=false", pushedQuery)
	})

	t.Run("falls through on HTTP 400/404, type mismatch, or provider conflict", func(t *testing.T) {
		cases := []struct {
			name          string
			titleType     model.TitleType
			extID         string
			tmdbID        *int64
			imdbID        *string
			directStatus  int
			directItem    map[string]any
			expectFallHit bool
		}{
			{
				name:          "plex ratingKey returns 400",
				titleType:     model.TitleTypeMovie,
				extID:         "plex-12345",
				tmdbID:        ptr(int64(603)),
				directStatus:  http.StatusBadRequest,
				expectFallHit: true,
			},
			{
				name:          "stale jellyfin ID returns 404",
				titleType:     model.TitleTypeMovie,
				extID:         "stale-jf-uuid",
				tmdbID:        ptr(int64(603)),
				directStatus:  http.StatusNotFound,
				expectFallHit: true,
			},
			{
				name:         "type mismatch Episode instead of Series",
				titleType:    model.TitleTypeSeries,
				extID:        "ep-id-1",
				tmdbID:       ptr(int64(1396)),
				directStatus: http.StatusOK,
				directItem: map[string]any{
					"Id":          "ep-id-1",
					"Name":        "Pilot",
					"Type":        "Episode",
					"ProviderIds": map[string]string{"Tmdb": "1396"},
				},
				expectFallHit: true,
			},
			{
				name:         "conflicting TMDB ID",
				titleType:    model.TitleTypeMovie,
				extID:        "wrong-movie-1",
				tmdbID:       ptr(int64(603)),
				directStatus: http.StatusOK,
				directItem: map[string]any{
					"Id":          "wrong-movie-1",
					"Name":        "Other Movie",
					"Type":        "Movie",
					"ProviderIds": map[string]string{"Tmdb": "999999"},
				},
				expectFallHit: true,
			},
			{
				name:         "conflicting IMDb ID",
				titleType:    model.TitleTypeMovie,
				extID:        "wrong-imdb-1",
				tmdbID:       ptr(int64(603)),
				imdbID:       ptr("TT0133093"),
				directStatus: http.StatusOK,
				directItem: map[string]any{
					"Id":          "wrong-imdb-1",
					"Name":        "Wrong IMDb",
					"Type":        "Movie",
					"ProviderIds": map[string]string{"Tmdb": "603", "Imdb": "tt0000001"},
				},
				expectFallHit: true,
			},
			{
				name:          "external_source_id only with 404 returns nil without catalog download",
				titleType:     model.TitleTypeMovie,
				extID:         "orphan-ext-id",
				directStatus:  http.StatusNotFound,
				expectFallHit: false,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				db := setupTestDB(t)
				rating8 := 8
				ext := tc.extID
				titleID := testutil.CreateTitle(t, db, &model.Title{
					Type: tc.titleType, Year: 1999, Status: model.TitleStatusCompleted,
					MatchStatus: model.MatchStatusConfirmed, MyRating: &rating8,
					ExternalSourceID: &ext, TMDBID: tc.tmdbID, IMDBID: tc.imdbID,
				}, []model.TitleName{{Name: "Test Title", Language: "en", IsPrimary: true}})

				var providerQueryCalled, fullCatalogCalled, pushedToReal atomic.Bool
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodGet && r.URL.Path == "/Users/u1/Items/"+tc.extID {
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(tc.directStatus)
						if tc.directItem != nil {
							_ = json.NewEncoder(w).Encode(tc.directItem)
						}
						return
					}
					if r.Method == http.MethodGet && r.URL.Path == "/Users/u1/Items" {
						if r.URL.Query().Get("AnyProviderIdEquals") != "" {
							providerQueryCalled.Store(true)
							jfType := "Movie"
							if tc.titleType == model.TitleTypeSeries {
								jfType = "Series"
							}
							_ = json.NewEncoder(w).Encode(map[string]any{
								"Items": []map[string]any{{
									"Id":          "jf-resolved-real",
									"Name":        "Test Title",
									"Type":        jfType,
									"ProviderIds": map[string]string{"Tmdb": strconv.FormatInt(*tc.tmdbID, 10)},
								}},
							})
							return
						}
						fullCatalogCalled.Store(true)
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
					if r.Method == http.MethodPost && r.URL.Path == "/Users/u1/Items/jf-resolved-real/Rating" {
						pushedToReal.Store(true)
						w.WriteHeader(http.StatusOK)
						return
					}
					w.WriteHeader(http.StatusBadRequest)
				}))
				defer server.Close()

				svc := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{
					BaseURL: server.URL, APIKey: "tok", UserID: "u1", HTTPClient: server.Client(),
				}, testutil.NopLogger())

				require.NoError(t, svc.SyncSingleTitle(context.Background(), titleID))
				assert.False(t, fullCatalogCalled.Load(), "must never download full catalog")
				assert.Equal(t, tc.expectFallHit, providerQueryCalled.Load())
				assert.Equal(t, tc.expectFallHit, pushedToReal.Load())
			})
		}
	})

	t.Run("propagates non-400/404 HTTP error from direct lookup", func(t *testing.T) {
		db := setupTestDB(t)
		rating8 := 8
		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeMovie, Year: 2020, Status: model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed, MyRating: &rating8,
			ExternalSourceID: ptr("jf-err"), TMDBID: ptr(int64(603)),
		}, []model.TitleName{{Name: "Err Movie", Language: "en", IsPrimary: true}})

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("upstream error"))
		}))
		defer server.Close()

		svc := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{
			BaseURL: server.URL, APIKey: "tok", UserID: "u1", HTTPClient: server.Client(),
		}, testutil.NopLogger())

		err := svc.SyncSingleTitle(context.Background(), titleID)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "status 500")
	})
}

func TestJellyfinSyncService_SyncSingleTitle_ProviderQueryAndCachedFallback(t *testing.T) {
	t.Run("formats AnyProviderIdEquals and skips full catalog on clean 200 empty hit", func(t *testing.T) {
		db := setupTestDB(t)
		rating8 := 8
		titleFound := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeMovie, Year: 2010, Status: model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed, MyRating: &rating8,
			TMDBID: ptr(int64(27205)), TVDBID: ptr(int64(155)), IMDBID: ptr("TT1375666"),
		}, []model.TitleName{{Name: "Inception", Language: "en", IsPrimary: true}})

		titleMissing := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed, MyRating: &rating8,
			IMDBID: ptr("0050083"),
		}, []model.TitleName{{Name: "Missing Film", Language: "en", IsPrimary: true}})

		var providerQueries []string
		var fullCatalogCalls atomic.Int32
		var pushedIDs []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/Users/u1/Items" {
				anyProv := r.URL.Query().Get("AnyProviderIdEquals")
				if anyProv == "" {
					fullCatalogCalls.Add(1)
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				providerQueries = append(providerQueries, r.URL.RawQuery)
				w.Header().Set("Content-Type", "application/json")
				if strings.Contains(anyProv, "tmdb.27205") {
					_ = json.NewEncoder(w).Encode(map[string]any{
						"Items": []map[string]any{{
							"Id":          "jf-inception",
							"Name":        "Inception",
							"Type":        "Movie",
							"ProviderIds": map[string]string{"Tmdb": "27205"},
							"UserData":    map[string]any{"Rating": 7.6}, // rounds to 8 -> skip POST!
						}},
					})
					return
				}
				// Clean 200 empty hit for missing title
				_ = json.NewEncoder(w).Encode(map[string]any{"Items": []any{}})
				return
			}
			if r.Method == http.MethodPost {
				pushedIDs = append(pushedIDs, r.URL.Path)
				w.WriteHeader(http.StatusOK)
			}
		}))
		defer server.Close()

		svc := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{
			BaseURL: server.URL, APIKey: "tok", UserID: "u1", HTTPClient: server.Client(),
		}, testutil.NopLogger())

		require.NoError(t, svc.SyncSingleTitle(context.Background(), titleFound))
		require.NoError(t, svc.SyncSingleTitle(context.Background(), titleMissing))

		assert.Equal(t, int32(0), fullCatalogCalls.Load())
		assert.Empty(t, pushedIDs, "rounded rating 7.6 == 8 should skip PushRating")
		require.Len(t, providerQueries, 2)
		assert.Equal(t, "includeItemTypes=Movie&recursive=true&fields=ProviderIds&AnyProviderIdEquals=tmdb.27205,tvdb.155,imdb.tt1375666", providerQueries[0])
		assert.Equal(t, "includeItemTypes=Movie&recursive=true&fields=ProviderIds&AnyProviderIdEquals=imdb.tt0050083", providerQueries[1])
	})

	t.Run("falls back to short-TTL cached FetchUserItems only on non-2xx provider error", func(t *testing.T) {
		db := setupTestDB(t)
		rating8 := 8
		t1 := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeMovie, Year: 2010, Status: model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed, MyRating: &rating8, TMDBID: ptr(int64(27205)),
		}, []model.TitleName{{Name: "Inception", Language: "en", IsPrimary: true}})
		t2 := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeSeries, Year: 2008, Status: model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed, MyRating: &rating8, TVDBID: ptr(int64(81189)),
		}, []model.TitleName{{Name: "Breaking Bad", Language: "en", IsPrimary: true}})

		var catalogCalls atomic.Int32
		var pushed []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/Users/u1/Items" {
				if r.URL.Query().Get("AnyProviderIdEquals") != "" {
					// Simulate unsupported AnyProviderIdEquals on older server
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte("unsupported filter"))
					return
				}
				catalogCalls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"Items": []map[string]any{
						{
							"Id":          "jf-m1",
							"Name":        "Inception",
							"Type":        "Movie",
							"ProviderIds": map[string]string{"Tmdb": "27205"},
						},
						{
							"Id":          "jf-s1",
							"Name":        "Breaking Bad",
							"Type":        "Series",
							"ProviderIds": map[string]string{"Tvdb": "81189"},
						},
					},
				})
				return
			}
			if r.Method == http.MethodPost {
				pushed = append(pushed, r.URL.Path)
				w.WriteHeader(http.StatusOK)
			}
		}))
		defer server.Close()

		svc := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{
			BaseURL: server.URL, APIKey: "tok", UserID: "u1", HTTPClient: server.Client(),
		}, testutil.NopLogger())

		require.NoError(t, svc.SyncSingleTitle(context.Background(), t1))
		require.NoError(t, svc.SyncSingleTitle(context.Background(), t2))

		assert.Equal(t, int32(1), catalogCalls.Load(), "full catalog must only be downloaded once within TTL")
		assert.Equal(t, []string{"/Users/u1/Items/jf-m1/Rating", "/Users/u1/Items/jf-s1/Rating"}, pushed)
	})

	t.Run("returns 401 without falling back to full catalog", func(t *testing.T) {
		db := setupTestDB(t)
		rating8 := 8
		t1 := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeMovie, Year: 2010, Status: model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed, MyRating: &rating8, TMDBID: ptr(int64(27205)),
		}, []model.TitleName{{Name: "Inception", Language: "en", IsPrimary: true}})

		var catalogCalls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("AnyProviderIdEquals") == "" {
				catalogCalls.Add(1)
			}
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer server.Close()

		svc := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{
			BaseURL: server.URL, APIKey: "bad", UserID: "u1", HTTPClient: server.Client(),
		}, testutil.NopLogger())

		err := svc.SyncSingleTitle(context.Background(), t1)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "status 401")
		assert.Equal(t, int32(0), catalogCalls.Load())
	})
}

func TestJellyfinSyncService_SyncSingleTitle_Cache404EvictionTTLExpiryAndLimiter(t *testing.T) {
	t.Run("evicts cached entry when PushRating returns 404 and refreshes on next call", func(t *testing.T) {
		db := setupTestDB(t)
		rating7 := 7
		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeMovie, Year: 2010, Status: model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed, MyRating: &rating7, TMDBID: ptr(int64(27205)),
		}, []model.TitleName{{Name: "Inception", Language: "en", IsPrimary: true}})

		var phase atomic.Int32
		var providerCalls atomic.Int32
		var pushedPaths []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Query().Get("AnyProviderIdEquals") != "" {
				providerCalls.Add(1)
				id := "jf-old"
				if phase.Load() >= 1 {
					id = "jf-new"
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"Items": []map[string]any{{
						"Id":          id,
						"Name":        "Inception",
						"Type":        "Movie",
						"ProviderIds": map[string]string{"Tmdb": "27205"},
					}},
				})
				return
			}
			if r.Method == http.MethodPost {
				pushedPaths = append(pushedPaths, r.URL.Path)
				if strings.Contains(r.URL.Path, "jf-old") && phase.Load() >= 1 {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(http.StatusBadRequest)
		}))
		defer server.Close()

		svc := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{
			BaseURL: server.URL, APIKey: "tok", UserID: "u1", HTTPClient: server.Client(),
		}, testutil.NopLogger())

		// 1. Resolve jf-old and push rating 7
		require.NoError(t, svc.SyncSingleTitle(context.Background(), titleID))
		assert.Equal(t, int32(1), providerCalls.Load())

		// 2. Replace item on server & change rating to 8 -> cached jf-old gets 404 -> evicted
		phase.Store(1)
		tx, err := db.Begin()
		require.NoError(t, err)
		r8 := 8
		require.NoError(t, repository.NewTitleWriter(tx).Update(context.Background(), titleID, repository.TitleUpdate{MyRating: &r8}))
		require.NoError(t, tx.Commit())

		err = svc.SyncSingleTitle(context.Background(), titleID)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "status 404")
		assert.Equal(t, int32(1), providerCalls.Load())

		// 3. Retry -> cache evicted so re-queries provider and pushes to jf-new
		require.NoError(t, svc.SyncSingleTitle(context.Background(), titleID))
		assert.Equal(t, int32(2), providerCalls.Load())
		assert.Equal(t, []string{
			"/Users/u1/Items/jf-old/Rating",
			"/Users/u1/Items/jf-old/Rating",
			"/Users/u1/Items/jf-new/Rating",
		}, pushedPaths)
	})

	t.Run("expires cache after short TTL and invalidates on identity change", func(t *testing.T) {
		db := setupTestDB(t)
		rating7 := 7
		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeMovie, Year: 2010, Status: model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed, MyRating: &rating7, TMDBID: ptr(int64(27205)),
		}, []model.TitleName{{Name: "Inception", Language: "en", IsPrimary: true}})

		var providerCalls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				providerCalls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"Items": []map[string]any{{
						"Id":          "jf-1",
						"Name":        "Inception",
						"Type":        "Movie",
						"ProviderIds": map[string]string{"Tmdb": "27205"},
					}},
				})
				return
			}
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		svc := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{
			BaseURL: server.URL, APIKey: "tok", UserID: "u1", HTTPClient: server.Client(),
		}, testutil.NopLogger())
		svc.SetCache(cache.New(cache.DefaultMaxEntries, 25*time.Millisecond))

		require.NoError(t, svc.SyncSingleTitle(context.Background(), titleID))
		assert.Equal(t, int32(1), providerCalls.Load())

		// Wait past TTL -> must re-query
		time.Sleep(40 * time.Millisecond)
		require.NoError(t, svc.SyncSingleTitle(context.Background(), titleID))
		assert.Equal(t, int32(2), providerCalls.Load())

		// Changing TMDBID changes identity key immediately -> must re-query without waiting for TTL
		tx, err := db.Begin()
		require.NoError(t, err)
		newTMDB := int64(157336)
		require.NoError(t, repository.NewTitleWriter(tx).Update(context.Background(), titleID, repository.TitleUpdate{TMDBID: &newTMDB}))
		require.NoError(t, tx.Commit())

		require.NoError(t, svc.SyncSingleTitle(context.Background(), titleID))
		assert.Equal(t, int32(3), providerCalls.Load())
	})

	t.Run("respects APILimiter cancellation before HTTP calls", func(t *testing.T) {
		db := setupTestDB(t)
		rating8 := 8
		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeMovie, Year: 2010, Status: model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed, MyRating: &rating8, TMDBID: ptr(int64(27205)),
		}, []model.TitleName{{Name: "Inception", Language: "en", IsPrimary: true}})

		var httpCalls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			httpCalls.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		svc := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{
			BaseURL: server.URL, APIKey: "tok", UserID: "u1", HTTPClient: server.Client(),
		}, testutil.NopLogger())
		limiter := service.NewAPILimiter(0.1, 1)
		require.NoError(t, limiter.Wait(context.Background())) // drain burst
		svc.SetAPILimiter(limiter)

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Millisecond)
		defer cancel()

		err := svc.SyncSingleTitle(ctx, titleID)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "jellyfin rate limiter")
		assert.Equal(t, int32(0), httpCalls.Load())
	})
}

func TestJellyfinSyncService_SyncUnwatchedMedia(t *testing.T) {
	t.Run("imports unwatched movies and series with distinct downloaded_at, TVDB dedup, and idempotency", func(t *testing.T) {
		db := setupTestDB(t)

		// Existing series matched by TVDB ID -> must be skipped & untouched
		rating9 := 9
		existingSeriesID := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeSeries, Year: 2008, Status: model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed, TVDBID: ptr(int64(81189)), MyRating: &rating9,
		}, []model.TitleName{{Name: "Breaking Bad", Language: "en", IsPrimary: true}})

		// Existing movie matched by TMDB ID -> must be skipped & untouched
		testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeMovie, Year: 2010, Status: model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed, TMDBID: ptr(int64(27205)),
		}, []model.TitleName{{Name: "Inception", Language: "en", IsPrimary: true}})

		var gotQuery string
		var reqCount atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reqCount.Add(1)
			gotQuery = r.URL.RawQuery
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items": []map[string]any{
					{
						"Id": "jf-m-new", "Name": "Arrival", "Type": "Movie", "ProductionYear": 2016,
						"ProviderIds": map[string]string{"Tmdb": "329865", "Imdb": "tt2543164"},
						"UserData":    map[string]any{"Played": false},
					},
					{
						"Id": "jf-s-new", "Name": "Severance", "Type": "Series", "ProductionYear": 2022,
						"ProviderIds": map[string]string{"Tmdb": "95396", "Tvdb": "371980"},
						"UserData":    map[string]any{"Played": false},
					},
					{
						"Id": "jf-s-tvdb-only", "Name": "", "Type": "Series", "ProductionYear": 2023,
						"ProviderIds": map[string]string{"Tvdb": "412345"},
					},
					{
						// Existing series by TVDB -> skipped
						"Id": "jf-s-existing", "Name": "Breaking Bad", "Type": "Series", "ProductionYear": 2008,
						"ProviderIds": map[string]string{"Tvdb": "81189"},
					},
					{
						// Existing movie by TMDB -> skipped
						"Id": "jf-m-existing", "Name": "Inception", "Type": "Movie", "ProductionYear": 2010,
						"ProviderIds": map[string]string{"Tmdb": "27205"},
					},
					{
						// Played series -> filtered out of Unwatched
						"Id": "jf-s-played", "Name": "Watched Show", "Type": "Series", "ProductionYear": 2019,
						"ProviderIds": map[string]string{"Tmdb": "555"},
						"UserData":    map[string]any{"Played": true},
					},
					{
						// Unidentifiable series (no name, TMDB, IMDb, or TVDB) -> skipped
						"Id": "jf-s-anon", "Name": "   ", "Type": "Series", "ProductionYear": 2024,
						"ProviderIds": map[string]string{},
					},
					{
						// Non-movie/series item -> ignored
						"Id": "jf-ep-ignored", "Name": "Pilot", "Type": "Episode",
						"ProviderIds": map[string]string{"Tmdb": "777"},
					},
				},
			})
		}))
		defer server.Close()

		svc := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{
			BaseURL: server.URL, APIKey: "tok", UserID: "u1", HTTPClient: server.Client(),
		}, testutil.NopLogger())

		summary, err := svc.SyncUnwatchedMedia(context.Background())
		require.NoError(t, err)
		assert.Equal(t, "includeItemTypes=Movie,Series&recursive=true&fields=ProviderIds", gotQuery)
		assert.Equal(t, service.JellyfinMovieSyncSummary{
			DryRun:    false,
			Fetched:   8,
			Unwatched: 6,
			Created:   3,
			Skipped:   3,
			Errors:    0,
		}, summary)

		titleRepo := repository.NewTitleRepository(db)

		// Movie has downloaded_at set
		movieType := model.TitleTypeMovie
		arrival, err := titleRepo.FindByExternalID(nil, ptr(int64(329865)), nil, nil, nil, &movieType)
		require.NoError(t, err)
		assert.Equal(t, model.TitleStatusPlanToWatch, arrival.Status)
		assert.Equal(t, model.MatchStatusConfirmed, arrival.MatchStatus)
		assert.True(t, arrival.ArrIgnored)
		assert.NotNil(t, arrival.DownloadedAt)
		require.NotNil(t, arrival.MatchSource)
		assert.Equal(t, "jellyfin_sync", *arrival.MatchSource)

		// Series with TMDB has downloaded_at == nil and confirmed match_status
		seriesType := model.TitleTypeSeries
		severance, err := titleRepo.FindByExternalID(nil, ptr(int64(95396)), nil, nil, nil, &seriesType)
		require.NoError(t, err)
		assert.Equal(t, model.TitleStatusPlanToWatch, severance.Status)
		assert.Equal(t, model.MatchStatusConfirmed, severance.MatchStatus)
		assert.True(t, severance.ArrIgnored)
		assert.Nil(t, severance.DownloadedAt)

		// Series with TVDB-only and empty name has pending_review and synthetic name
		tvdbOnly, err := titleRepo.FindByExternalID(nil, nil, nil, nil, ptr(int64(412345)), &seriesType)
		require.NoError(t, err)
		assert.Equal(t, "TVDB 412345", tvdbOnly.PrimaryName())
		assert.Equal(t, model.MatchStatusPendingReview, tvdbOnly.MatchStatus)
		assert.Nil(t, tvdbOnly.DownloadedAt)

		// Existing series untouched
		existingBB, err := titleRepo.GetByID(existingSeriesID)
		require.NoError(t, err)
		assert.Equal(t, model.TitleStatusWatching, existingBB.Status)
		require.NotNil(t, existingBB.MyRating)
		assert.Equal(t, 9, *existingBB.MyRating)

		// 0 watch events and 3 enrichment tasks
		var weCount int
		require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM watch_events`).Scan(&weCount))
		assert.Equal(t, 0, weCount)

		tasks, err := repository.NewTaskRepository(db).ListPending()
		require.NoError(t, err)
		assert.Len(t, tasks, 3)

		// Second run is idempotent
		summary2, err := svc.SyncUnwatchedMedia(context.Background())
		require.NoError(t, err)
		assert.Equal(t, service.JellyfinMovieSyncSummary{
			DryRun:    false,
			Fetched:   8,
			Unwatched: 6,
			Created:   0,
			Skipped:   6,
			Errors:    0,
		}, summary2)
		assert.Equal(t, int32(2), reqCount.Load())
	})

	t.Run("dry run counts without DB writes and HTTP finishes before write lock", func(t *testing.T) {
		db := setupTestDB(t)
		var concurrentWriteErr error

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			txCtx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer cancel()
			concurrentWriteErr = database.WithTxContext(txCtx, db, func(tx *sql.Tx) error {
				return repository.NewSettingWriter(tx).Set(txCtx, "probe_unwatched_media", "ok")
			})
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items": []map[string]any{
					{"Id": "jf-s1", "Name": "Andor", "Type": "Series", "ProductionYear": 2022, "ProviderIds": map[string]string{"Tmdb": "83867"}},
				},
			})
		}))
		defer server.Close()

		svc := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{
			BaseURL: server.URL, APIKey: "k", UserID: "u", DryRun: true, HTTPClient: server.Client(),
		}, testutil.NopLogger())

		summary, err := svc.SyncUnwatchedMedia(context.Background())
		require.NoError(t, err)
		require.NoError(t, concurrentWriteErr)
		assert.Equal(t, 1, summary.Created)
		assert.True(t, summary.DryRun)

		titles, err := repository.NewTitleRepository(db).ListAll()
		require.NoError(t, err)
		assert.Empty(t, titles)

		tasks, err := repository.NewTaskRepository(db).ListPending()
		require.NoError(t, err)
		assert.Empty(t, tasks)
	})

	t.Run("respects missing config, upstream error, and APILimiter cancellation", func(t *testing.T) {
		db := setupTestDB(t)
		svcNoCfg := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{}, testutil.NopLogger())
		sum, err := svcNoCfg.SyncUnwatchedMedia(context.Background())
		require.NoError(t, err)
		assert.Equal(t, service.JellyfinMovieSyncSummary{}, sum)

		errServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}))
		defer errServer.Close()

		svcErr := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{
			BaseURL: errServer.URL, APIKey: "k", UserID: "u", HTTPClient: errServer.Client(),
		}, testutil.NopLogger())
		_, err = svcErr.SyncUnwatchedMedia(context.Background())
		require.Error(t, err)

		limiter := service.NewAPILimiter(0.1, 1)
		require.NoError(t, limiter.Wait(context.Background()))
		svcErr.SetAPILimiter(limiter)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Millisecond)
		defer cancel()
		_, err = svcErr.SyncUnwatchedMedia(ctx)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "jellyfin rate limiter")
	})
}

func TestJellyfinSyncService_CatchupWatchedMedia_MoviesAndIdempotency(t *testing.T) {
	db := setupTestDB(t)

	// 1. Existing plan_to_watch movie with runtime=120, rating=9, no watch_events, nil downloaded_at
	rt120 := 120
	rating9 := 9
	existingPlanID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 2014, Status: model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed, TMDBID: ptr(int64(157336)),
		Runtime: &rt120, MyRating: &rating9,
	}, []model.TitleName{{Name: "Interstellar", Language: "en", IsPrimary: true}})

	// 2. Existing watching movie with runtime=100 and 1 existing watch_event (must not double-insert)
	rt100 := 100
	existingWatchingID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 2019, Status: model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed, TMDBID: ptr(int64(496243)),
		Runtime: &rt100, TotalWatchMinutes: 100,
	}, []model.TitleName{{Name: "Parasite", Language: "en", IsPrimary: true}})
	testutil.CreateWatchEvent(t, db, &model.WatchEvent{
		TitleID: existingWatchingID, Source: model.WatchEventSourceManual,
		CreatedAt: time.Date(2024, 1, 5, 20, 0, 0, 0, time.UTC),
	})

	// 3. Existing completed movie with rating=8 and 140 watch minutes (must be completely skipped)
	rt140 := 140
	rating8 := 8
	existingCompletedID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 2010, Status: model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed, TMDBID: ptr(int64(27205)),
		Runtime: &rt140, TotalWatchMinutes: 140, MyRating: &rating8,
	}, []model.TitleName{{Name: "Inception", Language: "en", IsPrimary: true}})
	testutil.CreateWatchEvent(t, db, &model.WatchEvent{
		TitleID: existingCompletedID, Source: model.WatchEventSourcePlex,
		CreatedAt: time.Date(2023, 5, 1, 20, 0, 0, 0, time.UTC),
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Items": []map[string]any{
				{
					// Missing movie -> created completed with LastPlayedDate
					"Id": "jf-m-missing", "Name": "Whiplash", "Type": "Movie", "ProductionYear": 2014,
					"ProviderIds": map[string]string{"Tmdb": "244786", "Imdb": "tt2582802"},
					"UserData":    map[string]any{"Played": true, "LastPlayedDate": "2025-02-10T21:30:00Z"},
				},
				{
					// Existing plan_to_watch -> updated to completed + 1 watch event + downloaded_at set
					"Id": "jf-m-plan", "Name": "Interstellar", "Type": "Movie", "ProductionYear": 2014,
					"ProviderIds": map[string]string{"Tmdb": "157336"},
					"UserData":    map[string]any{"Played": true, "LastPlayedDate": "2025-03-01T19:00:00Z"},
				},
				{
					// Existing watching with 1 watch event -> updated to completed, 0 new watch events
					"Id": "jf-m-watching", "Name": "Parasite", "Type": "Movie", "ProductionYear": 2019,
					"ProviderIds": map[string]string{"Tmdb": "496243"},
					"UserData":    map[string]any{"Played": true, "LastPlayedDate": "2025-03-02T20:00:00Z"},
				},
				{
					// Existing completed -> skipped
					"Id": "jf-m-done", "Name": "Inception", "Type": "Movie", "ProductionYear": 2010,
					"ProviderIds": map[string]string{"Tmdb": "27205"},
					"UserData":    map[string]any{"Played": true, "LastPlayedDate": "2025-03-03T20:00:00Z"},
				},
				{
					// Unplayed movie returned by mock despite isPlayed=true -> ignored in Go
					"Id": "jf-m-unplayed", "Name": "Unplayed Movie", "Type": "Movie", "ProductionYear": 2024,
					"ProviderIds": map[string]string{"Tmdb": "999991"},
					"UserData":    map[string]any{"Played": false},
				},
			},
		})
	}))
	defer server.Close()

	svc := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{
		BaseURL: server.URL, APIKey: "tok", UserID: "u1", HTTPClient: server.Client(),
	}, testutil.NopLogger())

	summary, err := svc.CatchupWatchedMedia(context.Background())
	require.NoError(t, err)
	assert.False(t, summary.DryRun)
	assert.Equal(t, 1, summary.MoviesCreated)
	assert.Equal(t, 2, summary.MoviesUpdated)
	assert.Equal(t, 1, summary.MoviesSkipped)
	assert.Equal(t, 0, summary.SeriesCreated)
	assert.Equal(t, 0, summary.EpisodesMarked)
	assert.Equal(t, 0, summary.Errors)
	require.Len(t, summary.PreviewItems, 3)

	titleRepo := repository.NewTitleRepository(db)
	weRepo := repository.NewWatchEventRepository(db)

	// Missing movie created completed with 1 watch event at LastPlayedDate and enrichment enqueued
	movieType := model.TitleTypeMovie
	whiplash, err := titleRepo.FindByExternalID(nil, ptr(int64(244786)), nil, nil, nil, &movieType)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusCompleted, whiplash.Status)
	assert.NotNil(t, whiplash.DownloadedAt)
	assert.True(t, whiplash.ArrIgnored)
	require.NotNil(t, whiplash.MatchSource)
	assert.Equal(t, "jellyfin_sync", *whiplash.MatchSource)
	whiplashEvents, err := weRepo.ListByTitle(whiplash.ID)
	require.NoError(t, err)
	require.Len(t, whiplashEvents, 1)
	assert.Equal(t, model.WatchEventSourceJellyfin, whiplashEvents[0].Source)
	assert.Equal(t, "2025-02-10T21:30:00Z", whiplashEvents[0].CreatedAt.UTC().Format(time.RFC3339))

	// Existing plan_to_watch updated -> completed, rating=9 preserved, 1 event, 120 minutes
	interstellar, err := titleRepo.GetByID(existingPlanID)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusCompleted, interstellar.Status)
	assert.NotNil(t, interstellar.DownloadedAt)
	require.NotNil(t, interstellar.MyRating)
	assert.Equal(t, 9, *interstellar.MyRating)
	assert.Equal(t, 120, interstellar.TotalWatchMinutes)
	interCount, err := weRepo.CountByTitleID(existingPlanID)
	require.NoError(t, err)
	assert.Equal(t, 1, interCount)

	// Existing watching updated -> completed, still 1 watch event, 100 minutes
	parasite, err := titleRepo.GetByID(existingWatchingID)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusCompleted, parasite.Status)
	assert.Equal(t, 100, parasite.TotalWatchMinutes)
	parasiteCount, err := weRepo.CountByTitleID(existingWatchingID)
	require.NoError(t, err)
	assert.Equal(t, 1, parasiteCount)

	// Existing completed -> untouched
	inception, err := titleRepo.GetByID(existingCompletedID)
	require.NoError(t, err)
	assert.Equal(t, 140, inception.TotalWatchMinutes)
	require.NotNil(t, inception.MyRating)
	assert.Equal(t, 8, *inception.MyRating)
	incCount, err := weRepo.CountByTitleID(existingCompletedID)
	require.NoError(t, err)
	assert.Equal(t, 1, incCount)

	// Enrichment enqueued only for Whiplash
	tasks, err := repository.NewTaskRepository(db).ListPending()
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	assert.Equal(t, model.TaskTypeEnrichment, tasks[0].TaskType)

	// Second run: completely idempotent
	summary2, err := svc.CatchupWatchedMedia(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 0, summary2.MoviesCreated)
	assert.Equal(t, 0, summary2.MoviesUpdated)
	assert.Equal(t, 4, summary2.MoviesSkipped)
	assert.Empty(t, summary2.PreviewItems)

	whiplashCount2, err := weRepo.CountByTitleID(whiplash.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, whiplashCount2)
	inter2, err := titleRepo.GetByID(existingPlanID)
	require.NoError(t, err)
	assert.Equal(t, 120, inter2.TotalWatchMinutes)
}

func TestJellyfinSyncService_CatchupWatchedMedia_SeriesEpisodesAndStatus(t *testing.T) {
	db := setupTestDB(t)

	// 1. Existing series (plan_to_watch, runtime=45, rating=7): S01E01 already watched, S01E02 blank meta unwatched, S01E03 existing name unwatched
	rt45 := 45
	rating7 := 7
	existingSeriesID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeSeries, Year: 2008, Status: model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed, TVDBID: ptr(int64(81189)),
		Runtime: &rt45, MyRating: &rating7, TotalWatchMinutes: 45,
	}, []model.TitleName{{Name: "Breaking Bad", Language: "en", IsPrimary: true}})
	bbSeason := testutil.UpsertSeason(t, db, existingSeriesID, 1, 3)
	testutil.UpsertEpisodesBatch(t, db, bbSeason.ID, []repository.EpisodeUpsert{
		{EpisodeNumber: 1, Name: "Pilot", AirDate: "2008-01-20"},
		{EpisodeNumber: 2, Name: "", AirDate: ""},
		{EpisodeNumber: 3, Name: "Keep Existing Name", AirDate: "2008-02-10"},
	})
	bbEps, err := repository.NewEpisodeRepository(db).GetBySeasonID(bbSeason.ID)
	require.NoError(t, err)
	require.NoError(t, database.WithTxContext(context.Background(), db, func(tx *sql.Tx) error {
		if err := repository.NewEpisodeWriter(tx).MarkWatched(context.Background(), bbEps[0].ID, time.Date(2024, 1, 1, 20, 0, 0, 0, time.UTC)); err != nil {
			return err
		}
		_, err := repository.NewWatchEventWriter(tx).Create(context.Background(), &model.WatchEvent{
			TitleID: existingSeriesID, EpisodeID: &bbEps[0].ID, Source: model.WatchEventSourceManual,
			CreatedAt: time.Date(2024, 1, 1, 20, 0, 0, 0, time.UTC),
		})
		return err
	}))

	// 2. Existing ended anime series -> all episodes marked -> promotes to completed + enqueues AniList season push
	endedStatus := model.SeriesStatusEnded
	rt24 := 24
	animeID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeSeries, IsAnime: true, Year: 2022, Status: model.TitleStatusPlanToWatch,
		SeriesStatus: &endedStatus, MatchStatus: model.MatchStatusConfirmed,
		TMDBID: ptr(int64(114410)), Runtime: &rt24,
	}, []model.TitleName{{Name: "Chainsaw Man", Language: "en", IsPrimary: true}})
	animeSeason := testutil.UpsertSeason(t, db, animeID, 1, 2)
	testutil.UpsertEpisodesBatch(t, db, animeSeason.ID, []repository.EpisodeUpsert{
		{EpisodeNumber: 1, Name: "Dog & Chainsaw", AirDate: "2022-10-12"},
		{EpisodeNumber: 2, Name: "Arrival in Tokyo", AirDate: "2022-10-19"},
	})

	// 3. Existing dropped series -> status must NEVER be overridden
	droppedID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeSeries, Year: 2020, Status: model.TitleStatusDropped,
		SeriesStatus: &endedStatus, MatchStatus: model.MatchStatusConfirmed,
		TMDBID: ptr(int64(777888)),
	}, []model.TitleName{{Name: "Dropped Show", Language: "en", IsPrimary: true}})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		includeTypes := r.URL.Query().Get("includeItemTypes")
		if includeTypes == "Series" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items": []map[string]any{
					{"Id": "jf-bb", "Name": "Breaking Bad", "Type": "Series", "ProductionYear": 2008, "ProviderIds": map[string]string{"Tvdb": "81189"}},
					{"Id": "jf-csm", "Name": "Chainsaw Man", "Type": "Series", "ProductionYear": 2022, "ProviderIds": map[string]string{"Tmdb": "114410"}},
					{"Id": "jf-drop", "Name": "Dropped Show", "Type": "Series", "ProductionYear": 2020, "ProviderIds": map[string]string{"Tmdb": "777888"}},
					{"Id": "jf-new-s", "Name": "Andor", "Type": "Series", "ProductionYear": 2022, "ProviderIds": map[string]string{"Tmdb": "83867", "Tvdb": "391065"}},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Items": []map[string]any{
				// Missing series: Special S00E01 + S01E01 + duplicate S01E01
				{
					"Id": "ep-andor-0", "Name": "Look Back", "Type": "Episode", "SeriesId": "jf-new-s", "SeriesName": "Andor",
					"ParentIndexNumber": 0, "IndexNumber": 1, "PremiereDate": "2022-09-21T00:00:00Z",
					"UserData": map[string]any{"Played": true, "LastPlayedDate": "2025-01-10T20:00:00Z"},
				},
				{
					"Id": "ep-andor-1", "Name": "Kassa", "Type": "Episode", "SeriesId": "jf-new-s", "SeriesName": "Andor",
					"ParentIndexNumber": 1, "IndexNumber": 1, "PremiereDate": "2022-09-21T00:00:00Z",
					"UserData": map[string]any{"Played": true, "LastPlayedDate": "2025-01-11T20:00:00Z"},
				},
				{
					"Id": "ep-andor-1-dup", "Name": "Kassa", "Type": "Episode", "SeriesId": "jf-new-s", "SeriesName": "Andor",
					"ParentIndexNumber": 1, "IndexNumber": 1,
					"UserData": map[string]any{"Played": true, "LastPlayedDate": "2025-01-11T20:00:00Z"},
				},
				// Invalid episodes -> skipped
				{
					"Id": "ep-bad-epnum", "Name": "Bad", "Type": "Episode", "SeriesId": "jf-new-s", "SeriesName": "Andor",
					"ParentIndexNumber": 1, "IndexNumber": 0,
					"UserData": map[string]any{"Played": true},
				},
				{
					"Id": "ep-missing-season", "Name": "No Season", "Type": "Episode", "SeriesId": "jf-new-s", "SeriesName": "Andor",
					"IndexNumber": 2,
					"UserData":    map[string]any{"Played": true},
				},
				// Breaking Bad: S01E01 (already watched), S01E02 (blank meta filled), S01E03 (existing name preserved)
				{
					"Id": "ep-bb-1", "Name": "Pilot", "Type": "Episode", "SeriesId": "jf-bb", "SeriesName": "Breaking Bad",
					"ParentIndexNumber": 1, "IndexNumber": 1,
					"UserData": map[string]any{"Played": true, "LastPlayedDate": "2025-02-01T20:00:00Z"},
				},
				{
					"Id": "ep-bb-2", "Name": "Cat's in the Bag...", "Type": "Episode", "SeriesId": "jf-bb", "SeriesName": "Breaking Bad",
					"ParentIndexNumber": 1, "IndexNumber": 2, "PremiereDate": "2008-01-27T00:00:00Z",
					"UserData": map[string]any{"Played": true, "LastPlayedDate": "2025-02-02T20:00:00Z"},
				},
				{
					"Id": "ep-bb-3", "Name": "Overwrite Attempt", "Type": "Episode", "SeriesId": "jf-bb", "SeriesName": "Breaking Bad",
					"ParentIndexNumber": 1, "IndexNumber": 3, "PremiereDate": "2008-02-10T00:00:00Z",
					"UserData": map[string]any{"Played": true, "LastPlayedDate": "2025-02-03T20:00:00Z"},
				},
				// Chainsaw Man (ended anime): both played
				{
					"Id": "ep-csm-1", "Name": "Dog & Chainsaw", "Type": "Episode", "SeriesId": "jf-csm", "SeriesName": "Chainsaw Man",
					"ParentIndexNumber": 1, "IndexNumber": 1,
					"UserData": map[string]any{"Played": true},
				},
				{
					"Id": "ep-csm-2", "Name": "Arrival in Tokyo", "Type": "Episode", "SeriesId": "jf-csm", "SeriesName": "Chainsaw Man",
					"ParentIndexNumber": 1, "IndexNumber": 2,
					"UserData": map[string]any{"Played": true},
				},
				// Dropped show: S01E01 played -> must stay dropped
				{
					"Id": "ep-drop-1", "Name": "Ep 1", "Type": "Episode", "SeriesId": "jf-drop", "SeriesName": "Dropped Show",
					"ParentIndexNumber": 1, "IndexNumber": 1,
					"UserData": map[string]any{"Played": true},
				},
			},
		})
	}))
	defer server.Close()

	svc := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{
		BaseURL: server.URL, APIKey: "tok", UserID: "u1", HTTPClient: server.Client(),
	}, testutil.NopLogger())

	summary, err := svc.CatchupWatchedMedia(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, summary.SeriesCreated)
	assert.Equal(t, 7, summary.EpisodesMarked)  // Andor (2) + BB (2) + CSM (2) + Dropped (1)
	assert.Equal(t, 4, summary.EpisodesSkipped) // 2 invalid + 1 dup + 1 already watched (BB S01E01)
	assert.Equal(t, 0, summary.Errors)

	titleRepo := repository.NewTitleRepository(db)
	weRepo := repository.NewWatchEventRepository(db)

	// Missing parent series created as watching with downloaded_at == nil
	seriesType := model.TitleTypeSeries
	andor, err := titleRepo.FindByExternalID(nil, ptr(int64(83867)), nil, nil, nil, &seriesType)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusWatching, andor.Status)
	assert.Nil(t, andor.DownloadedAt)
	assert.True(t, andor.ArrIgnored)
	require.Len(t, andor.Seasons, 2)
	assert.Equal(t, 0, andor.Seasons[0].SeasonNumber)
	assert.Equal(t, 1, andor.Seasons[1].SeasonNumber)
	andorCount, err := weRepo.CountByTitleID(andor.ID)
	require.NoError(t, err)
	assert.Equal(t, 2, andorCount)

	// Breaking Bad: plan_to_watch -> watching, rating preserved, blank meta filled, non-blank preserved, 3*45=135 min
	bb, err := titleRepo.GetByID(existingSeriesID)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusWatching, bb.Status)
	require.NotNil(t, bb.MyRating)
	assert.Equal(t, 7, *bb.MyRating)
	assert.Equal(t, 135, bb.TotalWatchMinutes)
	require.Len(t, bb.Seasons, 1)
	require.Len(t, bb.Seasons[0].Episodes, 3)
	require.NotNil(t, bb.Seasons[0].Episodes[1].Name)
	assert.Equal(t, "Cat's in the Bag...", *bb.Seasons[0].Episodes[1].Name)
	require.NotNil(t, bb.Seasons[0].Episodes[1].AirDate)
	assert.Equal(t, "2008-01-27", *bb.Seasons[0].Episodes[1].AirDate)
	require.NotNil(t, bb.Seasons[0].Episodes[2].Name)
	assert.Equal(t, "Keep Existing Name", *bb.Seasons[0].Episodes[2].Name)
	bbCount, err := weRepo.CountByTitleID(existingSeriesID)
	require.NoError(t, err)
	assert.Equal(t, 3, bbCount)

	// Ended anime series promoted to completed, 48 min, AniListPushSeason enqueued
	csm, err := titleRepo.GetByID(animeID)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusCompleted, csm.Status)
	assert.Equal(t, 48, csm.TotalWatchMinutes)

	// Dropped series status stays dropped
	dropped, err := titleRepo.GetByID(droppedID)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusDropped, dropped.Status)

	// Tasks: 1 enrichment (Andor) + 1 anilist_push_season (Chainsaw Man only; non-anime skipped)
	tasks, err := repository.NewTaskRepository(db).ListPending()
	require.NoError(t, err)
	require.Len(t, tasks, 2)
	taskTypes := map[model.TaskType]int{}
	for _, tk := range tasks {
		taskTypes[tk.TaskType]++
	}
	assert.Equal(t, 1, taskTypes[model.TaskTypeEnrichment])
	assert.Equal(t, 1, taskTypes[model.TaskTypeAniListPushSeason])

	// Repeated run is idempotent: 0 newly marked, 0 new watch events, same watch minutes
	summary2, err := svc.CatchupWatchedMedia(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 0, summary2.SeriesCreated)
	assert.Equal(t, 0, summary2.EpisodesMarked)
	assert.Equal(t, 11, summary2.EpisodesSkipped)
	assert.Empty(t, summary2.PreviewItems)

	bbCount2, err := weRepo.CountByTitleID(existingSeriesID)
	require.NoError(t, err)
	assert.Equal(t, 3, bbCount2)
	bb2, err := titleRepo.GetByID(existingSeriesID)
	require.NoError(t, err)
	assert.Equal(t, 135, bb2.TotalWatchMinutes)
}

func TestJellyfinSyncService_CatchupWatchedMedia_DryRunPreviewLimitAndGuards(t *testing.T) {
	t.Run("dry_run caps preview_items at 50, makes 0 DB writes, and completes HTTP before write lock", func(t *testing.T) {
		db := setupTestDB(t)
		var items []map[string]any
		for i := 1; i <= 55; i++ {
			items = append(items, map[string]any{
				"Id":             fmt.Sprintf("jf-m-%d", i),
				"Name":           fmt.Sprintf("Movie %d", i),
				"Type":           "Movie",
				"ProductionYear": 2020,
				"ProviderIds":    map[string]string{"Tmdb": strconv.Itoa(10000 + i)},
				"UserData":       map[string]any{"Played": true},
			})
		}

		var concurrentWriteErr error
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			txCtx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer cancel()
			concurrentWriteErr = database.WithTxContext(txCtx, db, func(tx *sql.Tx) error {
				return repository.NewSettingWriter(tx).Set(txCtx, "probe_catchup", "ok")
			})
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"Items": items})
		}))
		defer server.Close()

		svc := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{
			BaseURL: server.URL, APIKey: "k", UserID: "u", DryRun: true, HTTPClient: server.Client(),
		}, testutil.NopLogger())

		summary, err := svc.CatchupWatchedMedia(context.Background())
		require.NoError(t, err)
		require.NoError(t, concurrentWriteErr)
		assert.True(t, summary.DryRun)
		assert.Equal(t, 55, summary.MoviesCreated)
		assert.Len(t, summary.PreviewItems, 50)

		titles, err := repository.NewTitleRepository(db).ListAll()
		require.NoError(t, err)
		assert.Empty(t, titles)

		var weCount int
		require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM watch_events`).Scan(&weCount))
		assert.Equal(t, 0, weCount)
		tasks, err := repository.NewTaskRepository(db).ListPending()
		require.NoError(t, err)
		assert.Empty(t, tasks)
	})

	t.Run("error on missing config, upstream error, and APILimiter cancellation", func(t *testing.T) {
		db := setupTestDB(t)
		svcNoCfg := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{}, testutil.NopLogger())
		_, err := svcNoCfg.CatchupWatchedMedia(context.Background())
		require.Error(t, err)

		errServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("includeItemTypes") == "Series" {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items": []map[string]any{{
					"Id": "ep-1", "Name": "Ep 1", "Type": "Episode", "SeriesId": "s-1", "SeriesName": "Show",
					"ParentIndexNumber": 1, "IndexNumber": 1, "UserData": map[string]any{"Played": true},
				}},
			})
		}))
		defer errServer.Close()

		svcSeriesErr := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{
			BaseURL: errServer.URL, APIKey: "k", UserID: "u", HTTPClient: errServer.Client(),
		}, testutil.NopLogger())
		_, err = svcSeriesErr.CatchupWatchedMedia(context.Background())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "fetch series")

		limiter := service.NewAPILimiter(0.1, 1)
		require.NoError(t, limiter.Wait(context.Background()))
		svcSeriesErr.SetAPILimiter(limiter)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Millisecond)
		defer cancel()
		_, err = svcSeriesErr.CatchupWatchedMedia(ctx)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "jellyfin rate limiter")
	})

	t.Run("avoids duplicate watch_event when unwatched episode already has an event and falls back on invalid LastPlayedDate", func(t *testing.T) {
		db := setupTestDB(t)
		rt40 := 40
		sid := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeSeries, Year: 2021, Status: model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed, TMDBID: ptr(int64(66732)), Runtime: &rt40,
		}, []model.TitleName{{Name: "Stranger Things", Language: "en", IsPrimary: true}})
		season := testutil.UpsertSeason(t, db, sid, 1, 1)
		testutil.UpsertEpisodesBatch(t, db, season.ID, []repository.EpisodeUpsert{{EpisodeNumber: 1, Name: "Chapter One"}})
		eps, err := repository.NewEpisodeRepository(db).GetBySeasonID(season.ID)
		require.NoError(t, err)

		// Pre-insert an orphaned watch_event for the unwatched episode
		require.NoError(t, database.WithTxContext(context.Background(), db, func(tx *sql.Tx) error {
			_, err := repository.NewWatchEventWriter(tx).Create(context.Background(), &model.WatchEvent{
				TitleID: sid, EpisodeID: &eps[0].ID, Source: model.WatchEventSourceManual,
				CreatedAt: time.Date(2024, 6, 1, 20, 0, 0, 0, time.UTC),
			})
			return err
		}))

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("includeItemTypes") == "Series" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"Items": []map[string]any{{
						"Id": "jf-st", "Name": "Stranger Things", "Type": "Series", "ProductionYear": 2016,
						"ProviderIds": map[string]string{"Tmdb": "66732"},
					}},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items": []map[string]any{{
					"Id": "jf-ep1", "Name": "Chapter One", "Type": "Episode", "SeriesId": "jf-st", "SeriesName": "Stranger Things",
					"ParentIndexNumber": 1, "IndexNumber": 1,
					"UserData": map[string]any{"Played": true, "LastPlayedDate": "0001-01-01T00:00:00Z"},
				}},
			})
		}))
		defer server.Close()

		before := time.Now().UTC().Add(-2 * time.Second)
		svc := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{
			BaseURL: server.URL, APIKey: "k", UserID: "u", HTTPClient: server.Client(),
		}, testutil.NopLogger())

		sum, err := svc.CatchupWatchedMedia(context.Background())
		require.NoError(t, err)
		assert.Equal(t, 1, sum.EpisodesMarked)

		evCount, err := repository.NewWatchEventRepository(db).CountByTitleID(sid)
		require.NoError(t, err)
		assert.Equal(t, 1, evCount, "must not insert duplicate watch_event when episode already has one")

		gotEp, err := repository.NewEpisodeRepository(db).GetByIDAndTitleID(context.Background(), eps[0].ID, sid)
		require.NoError(t, err)
		assert.True(t, gotEp.Watched)
		require.NotNil(t, gotEp.LastWatchedAt)
		assert.True(t, gotEp.LastWatchedAt.After(before), "invalid zero date should fall back to now")
	})
}
