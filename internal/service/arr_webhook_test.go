package service_test

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/service/notifications"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type capturedPushCall struct {
	ctx   context.Context
	title string
	body  string
	url   string
}

type ctxCapturingPushNotifier struct {
	calls []capturedPushCall
}

func (f *ctxCapturingPushNotifier) Subscribe(_ context.Context, _ string) error { return nil }
func (f *ctxCapturingPushNotifier) Unsubscribe(_ context.Context) error         { return nil }
func (f *ctxCapturingPushNotifier) HasSubscription() bool                       { return true }
func (f *ctxCapturingPushNotifier) SendNotification(ctx context.Context, title, body, url string) error {
	f.calls = append(f.calls, capturedPushCall{ctx: ctx, title: title, body: body, url: url})
	return nil
}

func TestArrWebhookService_RadarrDownload_Nominal(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleRepo := repository.NewTitleRepository(db)
	settingRepo := repository.NewSettingRepository(db)
	push := &fakePushNotifier{}
	svc := service.NewArrWebhookService(db, titleRepo, settingRepo, push)

	ctx := context.Background()

	// Seed movie
	var titleID int64
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		tw := repository.NewTitleWriter(tx)
		tmdbID := int64(27205)
		id, err := tw.Create(ctx, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2010,
			TMDBID:      &tmdbID,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{
			{Name: "Inception", Language: "en", IsPrimary: true},
		})
		if err != nil {
			return err
		}
		titleID = id
		return nil
	}))

	payload := &model.ArrWebhookPayload{
		EventType: "Download",
		Movie: &model.ArrMoviePayload{
			ID:     101,
			Title:  "Inception",
			Year:   2010,
			TMDBID: 27205,
		},
	}

	err := svc.ProcessArrWebhook(ctx, payload)
	require.NoError(t, err)

	updated, err := titleRepo.GetByID(titleID)
	require.NoError(t, err)
	require.NotNil(t, updated.DownloadedAt)
	require.NotNil(t, updated.RadarrID)
	assert.Equal(t, int64(101), *updated.RadarrID)

	require.Len(t, push.calls, 1)
	assert.Contains(t, push.calls[0].Body, "Inception")
	assert.Contains(t, push.calls[0].Body, "est disponible au visionnage")
}

func TestArrWebhookService_SonarrDownload_Nominal(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleRepo := repository.NewTitleRepository(db)
	settingRepo := repository.NewSettingRepository(db)
	push := &fakePushNotifier{}
	svc := service.NewArrWebhookService(db, titleRepo, settingRepo, push)

	ctx := context.Background()

	// Seed series + season + episode
	var titleID int64
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		tw := repository.NewTitleWriter(tx)
		sw := repository.NewSeasonWriter(tx)
		ew := repository.NewEpisodeWriter(tx)

		tvdbID := int64(376045)
		id, err := tw.Create(ctx, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2021,
			TVDBID:      &tvdbID,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{
			{Name: "Arcane", Language: "en", IsPrimary: true},
		})
		if err != nil {
			return err
		}
		titleID = id

		season, err := sw.GetOrCreate(ctx, titleID, 1)
		if err != nil {
			return err
		}
		_, err = ew.GetOrCreate(ctx, season.ID, 1)
		return err
	}))

	payload := &model.ArrWebhookPayload{
		EventType: "Download",
		Series: &model.ArrSeriesPayload{
			ID:     45,
			Title:  "Arcane",
			TVDBID: 376045,
		},
		Episodes: []model.ArrEpisodePayload{
			{
				ID:            1,
				EpisodeNumber: 1,
				SeasonNumber:  1,
				Title:         "Welcome to the Playground",
			},
		},
	}

	err := svc.ProcessArrWebhook(ctx, payload)
	require.NoError(t, err)

	updated, err := titleRepo.GetByID(titleID)
	require.NoError(t, err)
	require.NotNil(t, updated.SonarrID)
	assert.Equal(t, int64(45), *updated.SonarrID)

	episodes, err := repository.NewEpisodeRepository(db).GetBySeasonID(updated.Seasons[0].ID)
	require.NoError(t, err)
	require.Len(t, episodes, 1)
	require.NotNil(t, episodes[0].DownloadedAt)

	require.Len(t, push.calls, 1)
	assert.Contains(t, push.calls[0].Body, "Arcane")
	assert.Contains(t, push.calls[0].Body, "S01E01")
}

func TestArrWebhookService_Boundary_TestEvent(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleRepo := repository.NewTitleRepository(db)
	settingRepo := repository.NewSettingRepository(db)
	push := &fakePushNotifier{}
	svc := service.NewArrWebhookService(db, titleRepo, settingRepo, push)

	ctx := context.Background()
	payload := &model.ArrWebhookPayload{
		EventType:    "Test",
		InstanceName: "Radarr-Test",
	}

	err := svc.ProcessArrWebhook(ctx, payload)
	require.NoError(t, err)
	assert.Empty(t, push.calls)
}

func TestArrWebhookService_Boundary_DisabledNotification(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleRepo := repository.NewTitleRepository(db)
	settingRepo := repository.NewSettingRepository(db)
	push := &fakePushNotifier{}
	svc := service.NewArrWebhookService(db, titleRepo, settingRepo, push)

	ctx := context.Background()

	// Disable notif_media_downloaded in settings
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		sw := repository.NewSettingWriter(tx)
		return sw.Set(ctx, service.NotifMediaDownloaded, "false")
	}))

	// Seed movie
	var titleID int64
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		tw := repository.NewTitleWriter(tx)
		tmdbID := int64(100)
		id, err := tw.Create(ctx, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2024,
			TMDBID:      &tmdbID,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{
			{Name: "Silent Movie", Language: "en", IsPrimary: true},
		})
		if err != nil {
			return err
		}
		titleID = id
		return nil
	}))

	payload := &model.ArrWebhookPayload{
		EventType: "Download",
		Movie: &model.ArrMoviePayload{
			ID:     5,
			Title:  "Silent Movie",
			TMDBID: 100,
		},
	}

	err := svc.ProcessArrWebhook(ctx, payload)
	require.NoError(t, err)

	updated, err := titleRepo.GetByID(titleID)
	require.NoError(t, err)
	require.NotNil(t, updated.DownloadedAt)
	// Notification was disabled:
	assert.Empty(t, push.calls)
}

func TestArrWebhookService_Error_MediaNotFound(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleRepo := repository.NewTitleRepository(db)
	settingRepo := repository.NewSettingRepository(db)
	push := &fakePushNotifier{}
	svc := service.NewArrWebhookService(db, titleRepo, settingRepo, push)

	ctx := context.Background()
	payload := &model.ArrWebhookPayload{
		EventType: "Download",
		Movie: &model.ArrMoviePayload{
			ID:     9999,
			Title:  "Nonexistent Movie",
			TMDBID: 999999,
		},
	}

	// Must return nil without error (200 OK to Arr) and not send push
	err := svc.ProcessArrWebhook(ctx, payload)
	require.NoError(t, err)
	assert.Empty(t, push.calls)
}

func TestArrWebhookService_DeleteEvents(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleRepo := repository.NewTitleRepository(db)
	settingRepo := repository.NewSettingRepository(db)
	epRepo := repository.NewEpisodeRepository(db)
	svc := service.NewArrWebhookService(db, titleRepo, settingRepo, nil)
	ctx := context.Background()

	// Seed movie with radarr_id and downloaded_at
	tmdbID := int64(500)
	radarrID := int64(11)
	movieID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2024,
		TMDBID:      &tmdbID,
		RadarrID:    &radarrID,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Delete Movie", Language: "en", IsPrimary: true}})
	require.NoError(t, svc.ProcessArrWebhook(ctx, &model.ArrWebhookPayload{
		EventType: "Download",
		Movie:     &model.ArrMoviePayload{ID: radarrID, TMDBID: tmdbID},
	}))

	// 1. MovieFileDelete clears downloaded_at but keeps radarr_id
	require.NoError(t, svc.ProcessArrWebhook(ctx, &model.ArrWebhookPayload{
		EventType: "MovieFileDelete",
		Movie:     &model.ArrMoviePayload{ID: radarrID, TMDBID: tmdbID},
	}))
	m, err := titleRepo.GetByID(movieID)
	require.NoError(t, err)
	assert.Nil(t, m.DownloadedAt)
	require.NotNil(t, m.RadarrID)

	// 2. MovieDelete clears radarr_id and downloaded_at
	require.NoError(t, svc.ProcessArrWebhook(ctx, &model.ArrWebhookPayload{
		EventType: "MovieDelete",
		Movie:     &model.ArrMoviePayload{ID: radarrID, TMDBID: tmdbID},
	}))
	m, err = titleRepo.GetByID(movieID)
	require.NoError(t, err)
	assert.Nil(t, m.DownloadedAt)
	assert.Nil(t, m.RadarrID)

	// Seed series with sonarr_id and 2 downloaded episodes
	tvdbID := int64(600)
	sonarrID := int64(22)
	seriesID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2024,
		TVDBID:      &tvdbID,
		SonarrID:    &sonarrID,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Delete Series", Language: "en", IsPrimary: true}})
	s1 := testutil.GetOrCreateSeason(t, db, seriesID, 1)
	testutil.SeedEpisode(t, db, s1.ID, 1, "2024-01-01", false)
	testutil.SeedEpisode(t, db, s1.ID, 2, "2024-01-08", false)
	require.NoError(t, svc.ProcessArrWebhook(ctx, &model.ArrWebhookPayload{
		EventType: "Download",
		Series:    &model.ArrSeriesPayload{ID: sonarrID, TVDBID: tvdbID},
		Episodes: []model.ArrEpisodePayload{
			{SeasonNumber: 1, EpisodeNumber: 1},
			{SeasonNumber: 1, EpisodeNumber: 2},
		},
	}))

	// 3. EpisodeFileDelete clears only the targeted episode
	require.NoError(t, svc.ProcessArrWebhook(ctx, &model.ArrWebhookPayload{
		EventType: "EpisodeFileDelete",
		Series:    &model.ArrSeriesPayload{ID: sonarrID, TVDBID: tvdbID},
		Episodes:  []model.ArrEpisodePayload{{SeasonNumber: 1, EpisodeNumber: 1}},
	}))
	eps, err := epRepo.GetBySeasonID(s1.ID)
	require.NoError(t, err)
	require.Len(t, eps, 2)
	assert.Nil(t, eps[0].DownloadedAt)
	assert.NotNil(t, eps[1].DownloadedAt)

	// 4. SeriesDelete clears sonarr_id, sets sonarr_deleted_at, and clears all episode downloaded_at
	require.NoError(t, svc.ProcessArrWebhook(ctx, &model.ArrWebhookPayload{
		EventType: "SeriesDelete",
		Series:    &model.ArrSeriesPayload{ID: sonarrID, TVDBID: tvdbID},
	}))
	sr, err := titleRepo.GetByID(seriesID)
	require.NoError(t, err)
	assert.Nil(t, sr.SonarrID)
	assert.NotNil(t, sr.SonarrDeletedAt)
	eps, err = epRepo.GetBySeasonID(s1.ID)
	require.NoError(t, err)
	assert.Nil(t, eps[1].DownloadedAt)
}

func TestArrWebhookService_SSEEvents(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleRepo := repository.NewTitleRepository(db)
	settingRepo := repository.NewSettingRepository(db)
	broker := service.NewEventBroker()
	defer broker.Close()
	ch, unsub := broker.Subscribe()
	defer unsub()

	var nilSvc *service.ArrWebhookService
	nilSvc.SetEventBroker(broker)

	svc := service.NewArrWebhookService(db, titleRepo, settingRepo, nil)
	svc.SetEventBroker(nil)
	svc.SetEventBroker(broker)
	ctx := context.Background()

	assertWebhookEvent := func(wantTitleID int64) {
		t.Helper()
		evts := drainBrokerEvents(ch)
		require.Len(t, evts, 1)
		assert.Equal(t, "title.mutated", evts[0].Type)
		data := parseEventPayload(t, evts[0])
		assert.Equal(t, float64(wantTitleID), data["title_id"])
		assert.Equal(t, "arr_webhook", data["source"])
	}

	// No-op events emit nothing.
	require.NoError(t, svc.ProcessArrWebhook(ctx, &model.ArrWebhookPayload{EventType: "Test"}))
	require.NoError(t, svc.ProcessArrWebhook(ctx, &model.ArrWebhookPayload{EventType: "Grab"}))
	require.NoError(t, svc.ProcessArrWebhook(ctx, &model.ArrWebhookPayload{
		EventType: "Download",
		Movie:     &model.ArrMoviePayload{ID: 999, TMDBID: 999999},
	}))
	assert.Empty(t, drainBrokerEvents(ch))

	// Movie Download, MovieFileDelete, MovieDelete
	tmdbID := int64(801)
	radarrID := int64(41)
	movieID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2024,
		TMDBID:      &tmdbID,
		RadarrID:    &radarrID,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "SSE Movie", Language: "en", IsPrimary: true}})

	require.NoError(t, svc.ProcessArrWebhook(ctx, &model.ArrWebhookPayload{
		EventType: "Download",
		Movie:     &model.ArrMoviePayload{ID: radarrID, TMDBID: tmdbID},
	}))
	assertWebhookEvent(movieID)

	require.NoError(t, svc.ProcessArrWebhook(ctx, &model.ArrWebhookPayload{
		EventType: "MovieFileDelete",
		Movie:     &model.ArrMoviePayload{ID: radarrID, TMDBID: tmdbID},
	}))
	assertWebhookEvent(movieID)

	require.NoError(t, svc.ProcessArrWebhook(ctx, &model.ArrWebhookPayload{
		EventType: "MovieDelete",
		Movie:     &model.ArrMoviePayload{ID: radarrID, TMDBID: tmdbID},
	}))
	assertWebhookEvent(movieID)

	// Series no-op cases when SonarrID is already set and episodes list is empty/invalid.
	tvdbID := int64(901)
	sonarrID := int64(51)
	seriesID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2024,
		TVDBID:      &tvdbID,
		SonarrID:    &sonarrID,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "SSE Series", Language: "en", IsPrimary: true}})
	s1 := testutil.GetOrCreateSeason(t, db, seriesID, 1)
	testutil.SeedEpisode(t, db, s1.ID, 1, "2024-01-01", false)

	require.NoError(t, svc.ProcessArrWebhook(ctx, &model.ArrWebhookPayload{
		EventType: "Download",
		Series:    &model.ArrSeriesPayload{ID: sonarrID, TVDBID: tvdbID},
		Episodes:  nil,
	}))
	require.NoError(t, svc.ProcessArrWebhook(ctx, &model.ArrWebhookPayload{
		EventType: "EpisodeFileDelete",
		Series:    &model.ArrSeriesPayload{ID: sonarrID, TVDBID: tvdbID},
		Episodes:  nil,
	}))
	require.NoError(t, svc.ProcessArrWebhook(ctx, &model.ArrWebhookPayload{
		EventType: "EpisodeFileDelete",
		Series:    &model.ArrSeriesPayload{ID: sonarrID, TVDBID: tvdbID},
		Episodes:  []model.ArrEpisodePayload{{SeasonNumber: -1, EpisodeNumber: 0}},
	}))
	assert.Empty(t, drainBrokerEvents(ch))

	// Series Download, EpisodeFileDelete, SeriesDelete
	require.NoError(t, svc.ProcessArrWebhook(ctx, &model.ArrWebhookPayload{
		EventType: "Download",
		Series:    &model.ArrSeriesPayload{ID: sonarrID, TVDBID: tvdbID},
		Episodes:  []model.ArrEpisodePayload{{SeasonNumber: 1, EpisodeNumber: 1}},
	}))
	assertWebhookEvent(seriesID)

	require.NoError(t, svc.ProcessArrWebhook(ctx, &model.ArrWebhookPayload{
		EventType: "EpisodeFileDelete",
		Series:    &model.ArrSeriesPayload{ID: sonarrID, TVDBID: tvdbID},
		Episodes:  []model.ArrEpisodePayload{{SeasonNumber: 1, EpisodeNumber: 1}},
	}))
	assertWebhookEvent(seriesID)

	require.NoError(t, svc.ProcessArrWebhook(ctx, &model.ArrWebhookPayload{
		EventType: "SeriesDelete",
		Series:    &model.ArrSeriesPayload{ID: sonarrID, TVDBID: tvdbID},
	}))
	assertWebhookEvent(seriesID)
}

func TestArrWebhookService_DownloadNotificationContextMetadata(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleRepo := repository.NewTitleRepository(db)
	settingRepo := repository.NewSettingRepository(db)
	push := &ctxCapturingPushNotifier{}
	svc := service.NewArrWebhookService(db, titleRepo, settingRepo, push)
	ctx := context.Background()

	// Seed movie
	movieTMDB := int64(701)
	movieID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2025,
		TMDBID:      &movieTMDB,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Interstellar", Language: "en", IsPrimary: true}})

	// Seed series with two episodes
	seriesTVDB := int64(702)
	seriesID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2025,
		TVDBID:      &seriesTVDB,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Andor", Language: "en", IsPrimary: true}})
	s1 := testutil.GetOrCreateSeason(t, db, seriesID, 1)
	testutil.SeedEpisode(t, db, s1.ID, 1, "2025-01-01", false)
	testutil.SeedEpisode(t, db, s1.ID, 2, "2025-01-08", false)

	// Movie Download + Upgrade share event, tag, and IsMovie metadata
	require.NoError(t, svc.ProcessArrWebhook(ctx, &model.ArrWebhookPayload{
		EventType: "Download",
		Movie:     &model.ArrMoviePayload{ID: 10, Title: "Fallback", TMDBID: movieTMDB},
	}))
	require.NoError(t, svc.ProcessArrWebhook(ctx, &model.ArrWebhookPayload{
		EventType: "Upgrade",
		Movie:     &model.ArrMoviePayload{ID: 10, Title: "Fallback", TMDBID: movieTMDB},
	}))

	// Series single-episode and multi-episode Download
	require.NoError(t, svc.ProcessArrWebhook(ctx, &model.ArrWebhookPayload{
		EventType: "Download",
		Series:    &model.ArrSeriesPayload{ID: 20, Title: "Fallback Series", TVDBID: seriesTVDB},
		Episodes:  []model.ArrEpisodePayload{{SeasonNumber: 1, EpisodeNumber: 1}},
	}))
	require.NoError(t, svc.ProcessArrWebhook(ctx, &model.ArrWebhookPayload{
		EventType: "Download",
		Series:    &model.ArrSeriesPayload{ID: 20, Title: "Fallback Series", TVDBID: seriesTVDB},
		Episodes: []model.ArrEpisodePayload{
			{SeasonNumber: 1, EpisodeNumber: 1},
			{SeasonNumber: 1, EpisodeNumber: 2},
		},
	}))

	require.Len(t, push.calls, 4)

	for _, idx := range []int{0, 1} {
		call := push.calls[idx]
		assert.Equal(t, notifications.EventMediaDownloaded, notifications.EventFromContext(call.ctx))
		assert.Equal(t, fmt.Sprintf("media_downloaded:%d", movieID), notifications.TagFromContext(call.ctx))
		meta, ok := notifications.DownloadMetaFromContext(call.ctx)
		require.True(t, ok)
		assert.Equal(t, notifications.DownloadMeta{
			TitleID:      movieID,
			TitleName:    "Interstellar",
			EpisodeCount: 0,
			IsMovie:      true,
		}, meta)
		assert.Equal(t, fmt.Sprintf("/title/%d", movieID), call.url)
	}

	singleSeriesCall := push.calls[2]
	assert.Equal(t, notifications.EventMediaDownloaded, notifications.EventFromContext(singleSeriesCall.ctx))
	assert.Equal(t, fmt.Sprintf("media_downloaded:%d", seriesID), notifications.TagFromContext(singleSeriesCall.ctx))
	singleMeta, ok := notifications.DownloadMetaFromContext(singleSeriesCall.ctx)
	require.True(t, ok)
	assert.Equal(t, notifications.DownloadMeta{
		TitleID:      seriesID,
		TitleName:    "Andor",
		EpisodeCount: 1,
		IsMovie:      false,
	}, singleMeta)
	assert.Equal(t, fmt.Sprintf("/title/%d", seriesID), singleSeriesCall.url)

	multiSeriesCall := push.calls[3]
	assert.Equal(t, notifications.EventMediaDownloaded, notifications.EventFromContext(multiSeriesCall.ctx))
	assert.Equal(t, fmt.Sprintf("media_downloaded:%d", seriesID), notifications.TagFromContext(multiSeriesCall.ctx))
	multiMeta, ok := notifications.DownloadMetaFromContext(multiSeriesCall.ctx)
	require.True(t, ok)
	assert.Equal(t, notifications.DownloadMeta{
		TitleID:      seriesID,
		TitleName:    "Andor",
		EpisodeCount: 2,
		IsMovie:      false,
	}, multiMeta)
	assert.Equal(t, fmt.Sprintf("/title/%d", seriesID), multiSeriesCall.url)
}
