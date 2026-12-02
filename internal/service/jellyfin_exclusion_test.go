package service_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTitleService_Ignore_RecordsExclusionAndDeletes(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	titleRepo := repository.NewTitleRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	titleSvc := service.NewTitleService(db, titleRepo, taskRepo, nil)

	var titleID int64
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		var err error
		extID := "jf-unrecognized-123"
		titleID, err = repository.NewTitleWriter(tx).Create(ctx, &model.Title{
			Type:             model.TitleTypeMovie,
			Year:             2025,
			Status:           model.TitleStatusPlanToWatch,
			MatchStatus:      model.MatchStatusPendingReview,
			ExternalSourceID: &extID,
		}, []model.TitleName{{Name: "My Home Concert", Language: "en", IsPrimary: true}})
		return err
	}))

	require.NoError(t, titleSvc.Ignore(ctx, titleID))

	// Title must be deleted
	_, err := titleRepo.GetByID(titleID)
	require.Error(t, err)

	// Exclusion must be recorded
	exclRepo := repository.NewJellyfinExclusionRepository(db)
	excluded, err := exclRepo.IsExcluded(ctx, "jf-unrecognized-123")
	require.NoError(t, err)
	assert.True(t, excluded)

	list, err := exclRepo.List(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "My Home Concert", list[0].TitleName)
	assert.Equal(t, model.TitleTypeMovie, list[0].TitleType)
}

func TestJellyfinSyncService_SyncUnwatchedMovies_SkipsExcluded(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		return repository.NewJellyfinExclusionWriter(tx).Create(ctx, model.JellyfinExclusion{
			ExternalSourceID: "jf-ignored-movie",
			TitleName:        "Ignored Movie",
			TitleType:        model.TitleTypeMovie,
		})
	}))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Items": []map[string]any{
				{
					"Id":          "jf-ignored-movie",
					"Name":        "Ignored Movie",
					"Type":        "Movie",
					"ProviderIds": map[string]string{},
					"UserData":    map[string]any{"Played": false},
				},
				{
					"Id":          "jf-kept-movie",
					"Name":        "Kept Movie",
					"Type":        "Movie",
					"ProviderIds": map[string]string{"Tmdb": "27205"},
					"UserData":    map[string]any{"Played": false},
				},
			},
			"TotalRecordCount": 2,
		})
	}))
	defer server.Close()

	svc := service.NewJellyfinSyncService(db, service.JellyfinSyncConfig{
		BaseURL:       server.URL,
		APIKey:        "api-key",
		UserID:        "user-1",
		HTTPClient:    server.Client(),
		ThrottleDelay: -1,
	}, testutil.NopLogger())

	summary, err := svc.SyncUnwatchedMovies(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, summary.Fetched)
	assert.Equal(t, 2, summary.Unwatched)
	assert.Equal(t, 1, summary.Created)
	assert.Equal(t, 1, summary.Skipped)
	assert.Equal(t, 0, summary.Errors)
}

func TestJellyfinService_Webhooks_SkipExcluded(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		if err := repository.NewJellyfinExclusionWriter(tx).Create(ctx, model.JellyfinExclusion{
			ExternalSourceID: "jf-ignored-item",
			TitleName:        "Ignored Item",
			TitleType:        model.TitleTypeMovie,
		}); err != nil {
			return err
		}
		return repository.NewJellyfinExclusionWriter(tx).Create(ctx, model.JellyfinExclusion{
			ExternalSourceID: "jf-ignored-series",
			TitleName:        "Ignored Series",
			TitleType:        model.TitleTypeSeries,
		})
	}))

	titleRepo := repository.NewTitleRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	titleSvc := service.NewTitleService(db, titleRepo, taskRepo, nil)
	libSvc := service.NewLibraryService(db, titleRepo, nil, nil, nil, nil, nil, nil, nil)
	hub := service.NewPlaybackHubService()
	jfSvc := service.NewJellyfinService(db, nil, titleSvc, libSvc, hub)

	// ItemAdded
	require.NoError(t, jfSvc.ProcessJellyfinWebhook(ctx, &model.JellyfinPayload{
		NotificationType: "ItemAdded",
		ItemType:         "Movie",
		Name:             "Ignored Item",
		ItemID:           "jf-ignored-item",
	}, "{}"))

	// PlaybackStart
	require.NoError(t, jfSvc.ProcessJellyfinWebhook(ctx, &model.JellyfinPayload{
		NotificationType: "PlaybackStart",
		ItemType:         "Movie",
		Name:             "Ignored Item",
		ItemID:           "jf-ignored-item",
	}, "{}"))
	assert.Nil(t, hub.GetActiveSession())

	// PlaybackStop movie scrobble
	require.NoError(t, jfSvc.ProcessJellyfinWebhook(ctx, &model.JellyfinPayload{
		NotificationType:   "PlaybackStop",
		PlayedToCompletion: "true",
		ItemType:           "Movie",
		Name:               "Ignored Item",
		ItemID:             "jf-ignored-item",
	}, "{}"))

	// PlaybackStop episode scrobble
	require.NoError(t, jfSvc.ProcessJellyfinWebhook(ctx, &model.JellyfinPayload{
		NotificationType:   "PlaybackStop",
		PlayedToCompletion: "true",
		ItemType:           "Episode",
		SeriesName:         "Ignored Series",
		SeriesID:           "jf-ignored-series",
		Season:             "1",
		Episode:            "1",
	}, "{}"))

	all, err := titleRepo.ListAll()
	require.NoError(t, err)
	assert.Empty(t, all)
}

func TestTitleWriter_Merge_ExcludesDiscardedExternalSourceID(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	var destID, srcID int64
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		w := repository.NewTitleWriter(tx)
		destExt := "jf-dest-guid"
		srcExt := "jf-src-guid"
		var err error
		destID, err = w.Create(ctx, &model.Title{
			Type:             model.TitleTypeMovie,
			Year:             1967,
			Status:           model.TitleStatusPlanToWatch,
			MatchStatus:      model.MatchStatusConfirmed,
			ExternalSourceID: &destExt,
		}, []model.TitleName{{Name: "La section Anderson", Language: "fr", IsPrimary: true}})
		if err != nil {
			return err
		}
		srcID, err = w.Create(ctx, &model.Title{
			Type:             model.TitleTypeMovie,
			Year:             2019,
			Status:           model.TitleStatusPlanToWatch,
			MatchStatus:      model.MatchStatusUnconfirmed,
			ExternalSourceID: &srcExt,
		}, []model.TitleName{{Name: "La Section Anderson (2019)", Language: "en", IsPrimary: true}})
		if err != nil {
			return err
		}
		return w.Merge(ctx, destID, srcID, 0, 0, 0)
	}))

	exclRepo := repository.NewJellyfinExclusionRepository(db)
	srcExcluded, err := exclRepo.IsExcluded(ctx, "jf-src-guid")
	require.NoError(t, err)
	assert.True(t, srcExcluded)

	destExcluded, err := exclRepo.IsExcluded(ctx, "jf-dest-guid")
	require.NoError(t, err)
	assert.False(t, destExcluded)
}

