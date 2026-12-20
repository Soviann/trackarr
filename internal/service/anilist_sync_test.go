package service_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/service/matching"
	"github.com/Soviann/trackarr/internal/service/notifications"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeAniListSyncClient struct {
	entries []matching.AniListMediaListEntry
	err     error
	calls   int
}

func (f *fakeAniListSyncClient) GetViewerMediaList(_ context.Context, _ string) ([]matching.AniListMediaListEntry, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return f.entries, nil
}

func countTableRows(t *testing.T, db *sql.DB, table string) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM `+table).Scan(&n))
	return n
}

func TestAniListSyncService_GetAniListCoverage(t *testing.T) {
	t.Run("empty_db_returns_non_nil_slices", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		svc := service.NewAniListSyncService(db, nil, &fakeAniListSyncClient{}, nil, testutil.NopLogger())

		cov, err := svc.GetAniListCoverage(context.Background())
		require.NoError(t, err)
		assert.Equal(t, 0, cov.MappedAnimeCount)
		assert.Equal(t, 0, cov.MissingSeasonsCount)
		assert.Equal(t, 0, cov.MissingMoviesCount)
		assert.NotNil(t, cov.MissingSeasons)
		assert.NotNil(t, cov.MissingMovies)
		assert.Empty(t, cov.MissingSeasons)
		assert.Empty(t, cov.MissingMovies)
	})

	t.Run("reports_mapped_and_missing_anime_only", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		_ = testutil.InsertMovieTitle(t, db, "Akira", 47)

		unmappedMovieID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			IsAnime:     true,
			Year:        2020,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Unmapped Anime Movie", Language: "en", IsPrimary: true}})

		seriesID := testutil.InsertTitle(t, db, "Frieren", true)
		s1 := testutil.InsertSeason(t, db, seriesID, 1)
		s2 := testutil.InsertSeason(t, db, seriesID, 2)
		testutil.InsertSeasonExternalID(t, db, s1, repository.ProviderAniList, "154587")

		// Non-anime titles must be ignored.
		_ = testutil.InsertTitle(t, db, "Breaking Bad", false)
		nonAnimeID := testutil.InsertTitle(t, db, "Heat", false)
		testutil.UpdateTitle(t, db, nonAnimeID, repository.TitleUpdate{
			Type: func() *model.TitleType { tt := model.TitleTypeMovie; return &tt }(),
		})

		svc := service.NewAniListSyncService(db, db, &fakeAniListSyncClient{}, nil, testutil.NopLogger())
		cov, err := svc.GetAniListCoverage(context.Background())
		require.NoError(t, err)
		assert.Equal(t, 2, cov.MappedAnimeCount)
		assert.Equal(t, 1, cov.MissingSeasonsCount)
		assert.Equal(t, 1, cov.MissingMoviesCount)
		require.Len(t, cov.MissingSeasons, 1)
		assert.Equal(t, s2, cov.MissingSeasons[0].SeasonID)
		assert.Equal(t, 2, cov.MissingSeasons[0].SeasonNumber)
		require.Len(t, cov.MissingMovies, 1)
		assert.Equal(t, unmappedMovieID, cov.MissingMovies[0].TitleID)
	})
}

func TestAniListSyncService_PushAllToAniList(t *testing.T) {
	t.Run("rejects_missing_or_invalid_token", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		svc := service.NewAniListSyncService(db, db, &fakeAniListSyncClient{}, nil, testutil.NopLogger())

		_, err := svc.PushAllToAniList(context.Background())
		assert.ErrorIs(t, err, service.ErrAniListNotConfigured)

		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "   ")
		_, err = svc.PushAllToAniList(context.Background())
		assert.ErrorIs(t, err, service.ErrAniListNotConfigured)

		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "valid-looking")
		testutil.SetSetting(t, db, repository.SettingKeyAniListTokenInvalid, "true")
		_, err = svc.PushAllToAniList(context.Background())
		assert.ErrorIs(t, err, service.ErrAniListTokenInvalid)
	})

	t.Run("queues_once_per_season_and_movie_skips_active_wakes_sleeping", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "token-123")

		// Multi-part season (2 AniList IDs on 1 season) -> must enqueue 1 task.
		sTitleID := testutil.InsertTitle(t, db, "Attack on Titan", true)
		s4 := testutil.InsertSeason(t, db, sTitleID, 4)
		testutil.InsertSeasonExternalID(t, db, s4, repository.ProviderAniList, "110277")
		testutil.InsertSeasonExternalID(t, db, s4, repository.ProviderAniList, "131681")

		// Single-part season.
		sTitle2ID := testutil.InsertTitle(t, db, "Jujutsu Kaisen", true)
		s1 := testutil.InsertSeason(t, db, sTitle2ID, 1)
		testutil.InsertSeasonExternalID(t, db, s1, repository.ProviderAniList, "113415")

		// Mapped anime movie.
		movieID := testutil.InsertMovieTitle(t, db, "Your Name", 21519)

		// Unmapped anime movie and non-anime movie with AniList ID must be ignored.
		_ = testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			IsAnime:     true,
			Year:        2021,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Unmapped", Language: "en", IsPrimary: true}})
		nonAnimeAniList := int64(99999)
		_ = testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			IsAnime:     false,
			Year:        2021,
			AniListID:   &nonAnimeAniList,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "NonAnime", Language: "en", IsPrimary: true}})

		svc := service.NewAniListSyncService(db, db, &fakeAniListSyncClient{}, nil, testutil.NopLogger())

		// 1. First push queues 2 seasons + 1 movie.
		sum1, err := svc.PushAllToAniList(context.Background())
		require.NoError(t, err)
		assert.Equal(t, service.AniListPushAllSummary{
			SeasonsQueued: 2,
			MoviesQueued:  1,
			TotalQueued:   3,
		}, sum1)
		assert.Equal(t, 3, countTableRows(t, db, "task_queue"))

		var dedupKeys []string
		rows, err := db.Query(`SELECT dedup_key FROM task_queue ORDER BY dedup_key ASC`)
		require.NoError(t, err)
		defer rows.Close()
		for rows.Next() {
			var k string
			require.NoError(t, rows.Scan(&k))
			dedupKeys = append(dedupKeys, k)
		}
		require.NoError(t, rows.Err())
		assert.Equal(t, []string{
			fmt.Sprintf("anilist_push_movie:%d", movieID),
			fmt.Sprintf("anilist_push_season:%d", s4),
			fmt.Sprintf("anilist_push_season:%d", s1),
		}, dedupKeys)

		// 2. Second push while pending skips all 3.
		sum2, err := svc.PushAllToAniList(context.Background())
		require.NoError(t, err)
		assert.Equal(t, service.AniListPushAllSummary{
			SeasonsSkipped: 2,
			MoviesSkipped:  1,
			TotalSkipped:   3,
		}, sum2)
		assert.Equal(t, 3, countTableRows(t, db, "task_queue"))

		// 3. Running task is still skipped; sleeping task wakes and counts as queued.
		_, err = db.Exec(`UPDATE task_queue SET status = 'running' WHERE dedup_key = ?`, fmt.Sprintf("anilist_push_season:%d", s4))
		require.NoError(t, err)
		_, err = db.Exec(`UPDATE task_queue SET status = 'sleeping' WHERE dedup_key = ?`, fmt.Sprintf("anilist_push_movie:%d", movieID))
		require.NoError(t, err)

		sum3, err := svc.PushAllToAniList(context.Background())
		require.NoError(t, err)
		assert.Equal(t, service.AniListPushAllSummary{
			SeasonsSkipped: 2,
			MoviesQueued:   1,
			TotalQueued:    1,
			TotalSkipped:   2,
		}, sum3)

		var movieTaskStatus string
		require.NoError(t, db.QueryRow(`SELECT status FROM task_queue WHERE dedup_key = ?`, fmt.Sprintf("anilist_push_movie:%d", movieID)).Scan(&movieTaskStatus))
		assert.Equal(t, "pending", movieTaskStatus)
	})
}

func TestAniListSyncService_SyncInbound_ErrorsAndTokenExpiry(t *testing.T) {
	t.Run("rejects_missing_or_invalid_token_without_calling_client", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		fake := &fakeAniListSyncClient{}
		svc := service.NewAniListSyncService(db, db, fake, nil, testutil.NopLogger())

		_, err := svc.SyncInboundFromAniList(context.Background(), true)
		assert.ErrorIs(t, err, service.ErrAniListNotConfigured)
		assert.Equal(t, 0, fake.calls)

		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "tok")
		testutil.SetSetting(t, db, repository.SettingKeyAniListTokenInvalid, "true")
		_, err = svc.SyncInboundFromAniList(context.Background(), true)
		assert.ErrorIs(t, err, service.ErrAniListTokenInvalid)
		assert.Equal(t, 0, fake.calls)
	})

	t.Run("upstream_error_does_not_leak_token", func(t *testing.T) {
		const secret = "ultra-secret-token-value"
		db := testutil.NewTestDB(t)
		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, secret)
		fake := &fakeAniListSyncClient{err: errors.New("upstream 502 bad gateway")}
		svc := service.NewAniListSyncService(db, db, fake, nil, testutil.NopLogger())

		_, err := svc.SyncInboundFromAniList(context.Background(), true)
		require.Error(t, err)
		assert.NotContains(t, err.Error(), secret)
		assert.NotErrorIs(t, err, service.ErrAniListTokenInvalid)
	})

	t.Run("401_flags_token_invalid_and_alerts_once_after_commit", func(t *testing.T) {
		const secret = "super-secret-anilist-oauth"
		db := testutil.NewTestDB(t)
		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, secret)
		testutil.SetSetting(t, db, repository.SettingKeyMetadataLanguage, "en")

		var committedFlag string
		notifier := &recordingPushNotifier{
			onSend: func(_ context.Context) {
				qctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				require.NoError(t, db.QueryRowContext(qctx,
					`SELECT value FROM settings WHERE key = ?`,
					repository.SettingKeyAniListTokenInvalid,
				).Scan(&committedFlag))
			},
		}
		fake := &fakeAniListSyncClient{err: matching.TokenInvalidError{}}
		svc := service.NewAniListSyncService(db, db, fake, notifier, testutil.NopLogger())

		_, err := svc.SyncInboundFromAniList(context.Background(), true)
		assert.ErrorIs(t, err, service.ErrAniListTokenInvalid)
		assert.Equal(t, "true", committedFlag)
		require.Len(t, notifier.calls, 1)
		assert.Equal(t, notifications.EventAniListTokenExpired, notifier.calls[0].event)
		assert.Equal(t, "/admin/anilist", notifier.calls[0].url)
		assert.NotContains(t, notifier.calls[0].title, secret)
		assert.NotContains(t, notifier.calls[0].body, secret)

		// Repeat call skips API and does not send another alert.
		_, err = svc.SyncInboundFromAniList(context.Background(), false)
		assert.ErrorIs(t, err, service.ErrAniListTokenInvalid)
		assert.Equal(t, 1, fake.calls)
		assert.Len(t, notifier.calls, 1)
	})

	t.Run("canceled_context_stops_processing", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "tok")
		fake := &fakeAniListSyncClient{
			entries: []matching.AniListMediaListEntry{
				{MediaID: 1, Status: "COMPLETED", Media: matching.AniListDetails{ID: 1, Format: "MOVIE", EnglishTitle: "One"}},
			},
		}
		svc := service.NewAniListSyncService(db, db, fake, nil, testutil.NopLogger())
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, err := svc.SyncInboundFromAniList(ctx, false)
		assert.ErrorIs(t, err, context.Canceled)
	})
}

func TestAniListSyncService_SyncInbound_DryRunNoWritesAndPreviewCap(t *testing.T) {
	db := testutil.NewTestDB(t)
	testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "tok")

	// Existing movie to update (plan_to_watch -> completed, missing rating).
	existingMovieID := testutil.InsertMovieTitle(t, db, "Existing Movie", 200)
	testutil.SetTitleStatus(t, db, existingMovieID, string(model.TitleStatusPlanToWatch))

	// Existing series to update (mark eps 2..3, ep 1 already watched, watching -> completed).
	existingSeriesID := testutil.InsertTitle(t, db, "Existing Series", true)
	s1 := testutil.InsertSeason(t, db, existingSeriesID, 1)
	testutil.SetSeasonEpisodeCount(t, db, s1, 3)
	testutil.InsertSeasonExternalID(t, db, s1, repository.ProviderAniList, "300")
	testutil.MarkEpisodesWatched(t, db, s1, 1)
	testutil.SetTitleStatus(t, db, existingSeriesID, string(model.TitleStatusWatching))

	year2024 := 2024
	eps12 := 12
	entries := []matching.AniListMediaListEntry{
		{
			MediaID: 200, Status: "COMPLETED", Progress: 1, ScoreRaw: 80,
			Media: matching.AniListDetails{ID: 200, Format: "MOVIE", EnglishTitle: "Existing Movie", SeasonYear: &year2024},
		},
		{
			MediaID: 300, Status: "COMPLETED", Progress: 3, ScoreRaw: 75,
			Media: matching.AniListDetails{ID: 300, Format: "TV", EnglishTitle: "Existing Series", Episodes: &eps12},
		},
	}
	// Add 55 new movies to test exact counts vs 50 preview_items cap.
	for i := 1; i <= 55; i++ {
		entries = append(entries, matching.AniListMediaListEntry{
			MediaID: int64(1000 + i), Status: "COMPLETED", Progress: 1, ScoreRaw: 90,
			Media: matching.AniListDetails{
				ID: int64(1000 + i), Format: "MOVIE", EnglishTitle: fmt.Sprintf("Movie %d", i), SeasonYear: &year2024,
			},
		})
	}

	titlesBefore := countTableRows(t, db, "titles")
	seasonsBefore := countTableRows(t, db, "seasons")
	episodesBefore := countTableRows(t, db, "episodes")
	eventsBefore := countTableRows(t, db, "watch_events")
	tasksBefore := countTableRows(t, db, "task_queue")

	svc := service.NewAniListSyncService(db, db, &fakeAniListSyncClient{entries: entries}, nil, testutil.NopLogger())
	sum, err := svc.SyncInboundFromAniList(context.Background(), true)
	require.NoError(t, err)

	assert.True(t, sum.DryRun)
	assert.Equal(t, 57, sum.Fetched)
	assert.Equal(t, 55, sum.MoviesCreated)
	assert.Equal(t, 1, sum.MoviesUpdated)
	assert.Equal(t, 2, sum.EpisodesMarked)
	assert.Equal(t, 1, sum.EpisodesSkipped)
	assert.Equal(t, 57, sum.RatingsAdded)
	assert.Equal(t, 0, sum.Errors)
	assert.Len(t, sum.PreviewItems, 50)

	assert.Equal(t, "update", sum.PreviewItems[0].Action)
	require.NotNil(t, sum.PreviewItems[0].TitleID)
	assert.Equal(t, existingMovieID, *sum.PreviewItems[0].TitleID)
	assert.Equal(t, "plan_to_watch -> completed", sum.PreviewItems[0].StatusChange)
	require.NotNil(t, sum.PreviewItems[0].RatingToAdd)
	assert.Equal(t, 8, *sum.PreviewItems[0].RatingToAdd)

	assert.Equal(t, "update", sum.PreviewItems[1].Action)
	require.NotNil(t, sum.PreviewItems[1].TitleID)
	assert.Equal(t, existingSeriesID, *sum.PreviewItems[1].TitleID)
	assert.Equal(t, 2, sum.PreviewItems[1].EpisodesCount)
	assert.Equal(t, "watching -> completed", sum.PreviewItems[1].StatusChange)
	require.NotNil(t, sum.PreviewItems[1].RatingToAdd)
	assert.Equal(t, 8, *sum.PreviewItems[1].RatingToAdd)

	assert.Equal(t, "create", sum.PreviewItems[2].Action)
	assert.Nil(t, sum.PreviewItems[2].TitleID)

	// Zero database writes.
	assert.Equal(t, titlesBefore, countTableRows(t, db, "titles"))
	assert.Equal(t, seasonsBefore, countTableRows(t, db, "seasons"))
	assert.Equal(t, episodesBefore, countTableRows(t, db, "episodes"))
	assert.Equal(t, eventsBefore, countTableRows(t, db, "watch_events"))
	assert.Equal(t, tasksBefore, countTableRows(t, db, "task_queue"))

	unchanged, err := repository.NewTitleRepository(db).GetByID(existingMovieID)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusPlanToWatch, unchanged.Status)
	assert.Nil(t, unchanged.MyRating)
}

func TestAniListSyncService_SyncInbound_ApplyAndIdempotency(t *testing.T) {
	db := testutil.NewTestDB(t)
	testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "tok")

	// 1. Existing completed movie with existing rating 9 — must never downgrade or overwrite rating.
	ratedMovieID := testutil.InsertMovieTitle(t, db, "Protected Movie", 500)
	testutil.SetTitleStatus(t, db, ratedMovieID, string(model.TitleStatusCompleted))
	testutil.SetTitleRating(t, db, ratedMovieID, 9)

	// 2. Existing dropped movie — must never overwrite dropped status or non-nil rating.
	droppedMovieID := testutil.InsertMovieTitle(t, db, "Dropped Movie", 501)
	testutil.SetTitleStatus(t, db, droppedMovieID, string(model.TitleStatusDropped))
	testutil.SetTitleRating(t, db, droppedMovieID, 4)

	// 2b. Existing watching movie — advances to dropped and backfills missing rating.
	watchDropMovieID := testutil.InsertMovieTitle(t, db, "Watching To Dropped", 503)
	testutil.SetTitleStatus(t, db, watchDropMovieID, string(model.TitleStatusWatching))

	// 3. Existing plan_to_watch movie with nil rating — advances to completed, clamps scoreRaw=1 -> 1.
	advMovieID := testutil.InsertMovieTitle(t, db, "Advance Movie", 502)
	testutil.SetTitleStatus(t, db, advMovieID, string(model.TitleStatusPlanToWatch))

	// 3b. Existing watching single-season series — marks remaining episodes, caps progress at 3, advances to completed.
	completingSeriesID := testutil.InsertTitle(t, db, "Completing Series", true)
	csS1 := testutil.InsertSeason(t, db, completingSeriesID, 1)
	testutil.SetSeasonEpisodeCount(t, db, csS1, 3)
	testutil.InsertSeasonExternalID(t, db, csS1, repository.ProviderAniList, "601")
	testutil.SetTitleStatus(t, db, completingSeriesID, string(model.TitleStatusWatching))

	// 4. Existing series matched via titles.anilist_id fallback (no season_external_ids row yet).
	fallbackAniListID := int64(600)
	fallbackSeriesID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Year:        2023,
		AniListID:   &fallbackAniListID,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Fallback Series", Language: "en", IsPrimary: true}})
	fbS1 := testutil.InsertSeason(t, db, fallbackSeriesID, 1)
	testutil.SetSeasonEpisodeCount(t, db, fbS1, 3)
	testutil.MarkEpisodesWatched(t, db, fbS1, 1) // ep 1 already watched with watch_event
	// Add a pre-existing watch event on ep 1 to ensure it is not duplicated.
	var ep1ID int64
	require.NoError(t, db.QueryRow(`SELECT id FROM episodes WHERE season_id = ? AND episode = 1`, fbS1).Scan(&ep1ID))
	require.NoError(t, database.WithTx(db, func(tx *sql.Tx) error {
		_, err := repository.NewWatchEventWriter(tx).Create(context.Background(), &model.WatchEvent{
			TitleID:   fallbackSeriesID,
			EpisodeID: &ep1ID,
			Source:    model.WatchEventSourceManual,
			CreatedAt: time.Now().UTC(),
		})
		return err
	}))
	// Season 2 has an unwatched aired episode, so completing S1 must advance to watching (not completed).
	fbS2 := testutil.InsertSeason(t, db, fallbackSeriesID, 2)
	testutil.SetSeasonEpisodeCount(t, db, fbS2, 1)
	require.NoError(t, database.WithTx(db, func(tx *sql.Tx) error {
		_, err := repository.NewEpisodeWriter(tx).GetOrCreate(context.Background(), fbS2, 1)
		return err
	}))

	// 5. Type mismatch: AniList entry says TV, local row is a movie.
	_ = testutil.InsertMovieTitle(t, db, "Movie With TV Format", 700)

	year2024 := 2024
	eps12 := 12
	eps3 := 3
	startDate := "2024-04-01"
	entries := []matching.AniListMediaListEntry{
		{
			MediaID: 500, Status: "CURRENT", ScoreRaw: 30,
			Media: matching.AniListDetails{ID: 500, Format: "MOVIE", EnglishTitle: "Protected Movie"},
		},
		{
			MediaID: 501, Status: "COMPLETED", ScoreRaw: 100,
			Media: matching.AniListDetails{ID: 501, Format: "MOVIE", EnglishTitle: "Dropped Movie"},
		},
		{
			MediaID: 502, Status: "COMPLETED", ScoreRaw: 1, UpdatedAt: 1700000000,
			Media: matching.AniListDetails{ID: 502, Format: "MOVIE", EnglishTitle: "Advance Movie"},
		},
		{
			MediaID: 503, Status: "DROPPED", ScoreRaw: 30,
			Media: matching.AniListDetails{ID: 503, Format: "MOVIE", EnglishTitle: "Watching To Dropped"},
		},
		{
			MediaID: 600, Status: "COMPLETED", Progress: 3, ScoreRaw: 150, // clamped to 10
			Media: matching.AniListDetails{ID: 600, Format: "TV", EnglishTitle: "Fallback Series", Episodes: &eps3},
		},
		{
			MediaID: 601, Status: "COMPLETED", Progress: 9, // capped to 3
			Media: matching.AniListDetails{ID: 601, Format: "OVA", EnglishTitle: "Completing Series", Episodes: &eps3},
		},
		{
			MediaID: 700, Status: "CURRENT", Progress: 2,
			Media: matching.AniListDetails{ID: 700, Format: "TV", EnglishTitle: "Movie With TV Format"},
		},
		// New movie (completed + scoreRaw=85 -> 9 + romaji alias).
		{
			MediaID: 800, Status: "COMPLETED", Progress: 1, ScoreRaw: 85, UpdatedAt: 1700000100,
			Media: matching.AniListDetails{
				ID: 800, Format: "MOVIE", EnglishTitle: "Suzume", RomajiTitle: "Suzume no Tojimari", SeasonYear: &year2024,
			},
		},
		// New series (COMPLETED with progress=0 -> marks all 12 episodes watched).
		{
			MediaID: 900, Status: "COMPLETED", Progress: 0, ScoreRaw: 90, UpdatedAt: 1700000200,
			Media: matching.AniListDetails{
				ID: 900, Format: "TV", RomajiTitle: "Sousou no Frieren", Episodes: &eps12, SeasonYear: &year2024, StartDate: &startDate,
			},
		},
		// Ignored format and unknown status.
		{
			MediaID: 950, Status: "COMPLETED",
			Media: matching.AniListDetails{ID: 950, Format: "MUSIC", EnglishTitle: "AMV"},
		},
		{
			MediaID: 951, Status: "UNKNOWN_STATUS",
			Media: matching.AniListDetails{ID: 951, Format: "TV", EnglishTitle: "Bad Status"},
		},
	}

	svc := service.NewAniListSyncService(db, db, &fakeAniListSyncClient{entries: entries}, nil, testutil.NopLogger())
	sum1, err := svc.SyncInboundFromAniList(context.Background(), false)
	require.NoError(t, err)

	assert.False(t, sum1.DryRun)
	assert.Equal(t, 1, sum1.MoviesCreated)
	assert.Equal(t, 2, sum1.MoviesUpdated)
	assert.Equal(t, 2, sum1.MoviesSkipped)
	assert.Equal(t, 1, sum1.SeriesCreated)
	assert.Equal(t, 17, sum1.EpisodesMarked) // 2 on fallback + 3 on completing + 12 on new series
	assert.Equal(t, 1, sum1.EpisodesSkipped) // ep 1 on fallback series
	assert.Equal(t, 5, sum1.RatingsAdded)    // advMovie + watchDropMovie + fallbackSeries + newMovie + newSeries
	assert.Equal(t, 0, sum1.Errors)

	titleRepo := repository.NewTitleRepository(db)
	eventRepo := repository.NewWatchEventRepository(db)

	// Verify protected & dropped movies were untouched.
	protected, err := titleRepo.GetByID(ratedMovieID)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusCompleted, protected.Status)
	require.NotNil(t, protected.MyRating)
	assert.Equal(t, 9, *protected.MyRating)

	dropped, err := titleRepo.GetByID(droppedMovieID)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusDropped, dropped.Status)
	require.NotNil(t, dropped.MyRating)
	assert.Equal(t, 4, *dropped.MyRating)

	// Verify advanced movie.
	adv, err := titleRepo.GetByID(advMovieID)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusCompleted, adv.Status)
	require.NotNil(t, adv.MyRating)
	assert.Equal(t, 1, *adv.MyRating)
	evCount, err := eventRepo.CountByTitleID(advMovieID)
	require.NoError(t, err)
	assert.Equal(t, 1, evCount)

	// Verify watching -> dropped movie creates no watch_event.
	watchDrop, err := titleRepo.GetByID(watchDropMovieID)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusDropped, watchDrop.Status)
	require.NotNil(t, watchDrop.MyRating)
	assert.Equal(t, 3, *watchDrop.MyRating)
	wdEvents, err := eventRepo.CountByTitleID(watchDropMovieID)
	require.NoError(t, err)
	assert.Equal(t, 0, wdEvents)

	// Verify completing single-season OVA series caps progress at 3 and advances watching -> completed.
	csTitle, err := titleRepo.GetByID(completingSeriesID)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusCompleted, csTitle.Status)
	require.Len(t, csTitle.Seasons, 1)
	assert.Len(t, csTitle.Seasons[0].Episodes, 3)

	// Verify fallback series stamped season_external_ids, kept ep 1 event count at 1, advanced to watching, clamped rating to 10.
	fbTitle, err := titleRepo.GetByID(fallbackSeriesID)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusWatching, fbTitle.Status)
	require.NotNil(t, fbTitle.MyRating)
	assert.Equal(t, 10, *fbTitle.MyRating)
	extID, err := testutil.GetSeasonExternalID(t, db, fbS1, repository.ProviderAniList)
	require.NoError(t, err)
	assert.Equal(t, "600", extID)
	ep1Events, _, _, err := eventRepo.SummarizeByEpisodeID(context.Background(), ep1ID)
	require.NoError(t, err)
	assert.Equal(t, 1, ep1Events)

	// Verify new movie fields, backfill watch event, aliases, and enrichment task.
	newMovieID64 := int64(800)
	newMovie, err := titleRepo.FindByExternalID(nil, nil, nil, &newMovieID64, nil, nil)
	require.NoError(t, err)
	assert.True(t, newMovie.IsAnime)
	assert.Equal(t, model.MatchStatusConfirmed, newMovie.MatchStatus)
	require.NotNil(t, newMovie.MatchSource)
	assert.Equal(t, "anilist_sync", *newMovie.MatchSource)
	require.NotNil(t, newMovie.MyRating)
	assert.Equal(t, 9, *newMovie.MyRating)
	assert.Equal(t, "Suzume", newMovie.PrimaryName())
	var hasRomaji bool
	for _, n := range newMovie.Names {
		if n.Language == "x-romaji" && n.Name == "Suzume no Tojimari" {
			hasRomaji = true
		}
	}
	assert.True(t, hasRomaji)
	movieEvents, err := eventRepo.ListByTitle(newMovie.ID)
	require.NoError(t, err)
	require.Len(t, movieEvents, 1)
	assert.Equal(t, model.WatchEventSourceBackfill, movieEvents[0].Source)

	// Verify new series fields, Season 1 mapping, 12 watched episodes with backfill events.
	newSeriesID64 := int64(900)
	newSeries, err := titleRepo.FindByExternalID(nil, nil, nil, &newSeriesID64, nil, nil)
	require.NoError(t, err)
	assert.True(t, newSeries.IsAnime)
	require.NotNil(t, newSeries.MyRating)
	assert.Equal(t, 9, *newSeries.MyRating)
	require.Len(t, newSeries.Seasons, 1)
	require.NotNil(t, newSeries.Seasons[0].TotalEpisodes)
	assert.Equal(t, 12, *newSeries.Seasons[0].TotalEpisodes)
	assert.Len(t, newSeries.Seasons[0].Episodes, 12)
	for _, ep := range newSeries.Seasons[0].Episodes {
		assert.True(t, ep.Watched)
	}
	sExtID, err := testutil.GetSeasonExternalID(t, db, newSeries.Seasons[0].ID, repository.ProviderAniList)
	require.NoError(t, err)
	assert.Equal(t, "900", sExtID)

	// Verify enrichment tasks were enqueued with LockAniList + PreserveMatch, and zero outbound push tasks.
	var pushTaskCount int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM task_queue WHERE task_type IN ('anilist_push_season', 'anilist_push_movie')`).Scan(&pushTaskCount))
	assert.Equal(t, 0, pushTaskCount)

	var enrichPayloadStr string
	require.NoError(t, db.QueryRow(`SELECT payload FROM task_queue WHERE task_type = 'enrichment' AND dedup_key = ?`, fmt.Sprintf("enrich_anilist_%d", newSeries.ID)).Scan(&enrichPayloadStr))
	var enrichPayload service.EnrichmentPayload
	require.NoError(t, json.Unmarshal([]byte(enrichPayloadStr), &enrichPayload))
	assert.Equal(t, []string{service.LockAniList}, enrichPayload.LockedIDs)
	assert.True(t, enrichPayload.PreserveMatch)
	assert.Equal(t, int64(900), enrichPayload.AniListID)

	// Second apply run against identical data must be strictly idempotent.
	sum2, err := svc.SyncInboundFromAniList(context.Background(), false)
	require.NoError(t, err)
	assert.Equal(t, 0, sum2.MoviesCreated)
	assert.Equal(t, 0, sum2.SeriesCreated)
	assert.Equal(t, 0, sum2.EpisodesMarked)
	assert.Equal(t, 0, sum2.RatingsAdded)
	assert.Equal(t, 0, sum2.MoviesUpdated)
	assert.Equal(t, 0, sum2.Errors)

	// Confirm no duplicate title created for the type-mismatched entry 700.
	var mismatchCount int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM titles WHERE anilist_id = 700`).Scan(&mismatchCount))
	assert.Equal(t, 1, mismatchCount)
}

func TestAniListSyncService_SyncInbound_MultiPartOffset(t *testing.T) {
	t.Run("offsets_episodes_using_preceding_part_count", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "tok")

		titleID := testutil.InsertTitle(t, db, "Attack on Titan Final", true)
		s4 := testutil.InsertSeason(t, db, titleID, 4)
		testutil.SetSeasonEpisodeCount(t, db, s4, 28)
		testutil.InsertSeasonExternalID(t, db, s4, repository.ProviderAniList, "100")
		testutil.InsertSeasonExternalID(t, db, s4, repository.ProviderAniList, "200")
		testutil.SetPartEpisodeCount(t, db, s4, repository.ProviderAniList, "100", 12)
		testutil.SetPartEpisodeCount(t, db, s4, repository.ProviderAniList, "200", 16)
		// Explicitly enforce order: part 100 then part 200.
		require.NoError(t, repository.NewSeasonExternalIDRepository(db).Reorder(context.Background(), s4, repository.ProviderAniList, []string{"100", "200"}))
		testutil.SetTitleStatus(t, db, titleID, string(model.TitleStatusWatching))

		eps16 := 16
		svc := service.NewAniListSyncService(db, db, &fakeAniListSyncClient{
			entries: []matching.AniListMediaListEntry{
				{
					MediaID: 200, Status: "CURRENT", Progress: 5,
					Media: matching.AniListDetails{ID: 200, Format: "TV", EnglishTitle: "AoT Final Part 2", Episodes: &eps16},
				},
			},
		}, nil, testutil.NopLogger())

		sum, err := svc.SyncInboundFromAniList(context.Background(), false)
		require.NoError(t, err)
		assert.Equal(t, 5, sum.EpisodesMarked)
		assert.Equal(t, 0, sum.Errors)

		var watchedNums []int
		rows, err := db.Query(`SELECT episode FROM episodes WHERE season_id = ? AND watched = 1 ORDER BY episode ASC`, s4)
		require.NoError(t, err)
		defer rows.Close()
		for rows.Next() {
			var ep int
			require.NoError(t, rows.Scan(&ep))
			watchedNums = append(watchedNums, ep)
		}
		require.NoError(t, rows.Err())
		assert.Equal(t, []int{13, 14, 15, 16, 17}, watchedNums)
	})

	t.Run("skips_safely_when_preceding_part_count_is_nil", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "tok")

		titleID := testutil.InsertTitle(t, db, "Unknown Split Cour", true)
		s1 := testutil.InsertSeason(t, db, titleID, 1)
		testutil.InsertSeasonExternalID(t, db, s1, repository.ProviderAniList, "101")
		testutil.InsertSeasonExternalID(t, db, s1, repository.ProviderAniList, "202")
		// Intentionally leave part 101 EpisodeCount as nil.
		testutil.SetPartEpisodeCount(t, db, s1, repository.ProviderAniList, "202", 12)
		require.NoError(t, repository.NewSeasonExternalIDRepository(db).Reorder(context.Background(), s1, repository.ProviderAniList, []string{"101", "202"}))

		eps12 := 12
		svc := service.NewAniListSyncService(db, db, &fakeAniListSyncClient{
			entries: []matching.AniListMediaListEntry{
				{
					MediaID: 202, Status: "CURRENT", Progress: 4,
					Media: matching.AniListDetails{ID: 202, Format: "TV", EnglishTitle: "Part 2", Episodes: &eps12},
				},
			},
		}, nil, testutil.NopLogger())

		sum, err := svc.SyncInboundFromAniList(context.Background(), false)
		require.NoError(t, err)
		assert.Equal(t, 0, sum.EpisodesMarked)
		assert.Equal(t, 0, sum.SeriesCreated)
		assert.Equal(t, 0, sum.Errors)
		assert.Equal(t, 0, countTableRows(t, db, "episodes"))
	})

	t.Run("skips_safely_when_preceding_part_count_is_zero", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "tok")

		titleID := testutil.InsertTitle(t, db, "Zero Count Split Cour", true)
		s1 := testutil.InsertSeason(t, db, titleID, 1)
		testutil.InsertSeasonExternalID(t, db, s1, repository.ProviderAniList, "103")
		testutil.InsertSeasonExternalID(t, db, s1, repository.ProviderAniList, "204")
		testutil.SetPartEpisodeCount(t, db, s1, repository.ProviderAniList, "103", 0)
		testutil.SetPartEpisodeCount(t, db, s1, repository.ProviderAniList, "204", 12)
		require.NoError(t, repository.NewSeasonExternalIDRepository(db).Reorder(context.Background(), s1, repository.ProviderAniList, []string{"103", "204"}))

		eps12 := 12
		svc := service.NewAniListSyncService(db, db, &fakeAniListSyncClient{
			entries: []matching.AniListMediaListEntry{
				{
					MediaID: 204, Status: "CURRENT", Progress: 4,
					Media: matching.AniListDetails{ID: 204, Format: "TV", EnglishTitle: "Part 2", Episodes: &eps12},
				},
			},
		}, nil, testutil.NopLogger())

		sum, err := svc.SyncInboundFromAniList(context.Background(), false)
		require.NoError(t, err)
		assert.Equal(t, 0, sum.EpisodesMarked)
		assert.Equal(t, 0, sum.SeriesCreated)
		assert.Equal(t, 0, sum.Errors)
		assert.Equal(t, 0, countTableRows(t, db, "episodes"))
	})
}

func TestAniListSyncService_SyncInbound_ScoreMappingAndClamping(t *testing.T) {
	tests := []struct {
		name     string
		scoreRaw int
		want     *int
	}{
		{"zero_nil", 0, nil},
		{"negative_nil", -10, nil},
		{"min_clamped_to_1", 1, ptrInt(1)},
		{"round_down", 74, ptrInt(7)},
		{"round_half_up", 75, ptrInt(8)},
		{"max_100", 100, ptrInt(10)},
		{"over_max_clamped_to_10", 150, ptrInt(10)},
	}

	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.NewTestDB(t)
			testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "tok")
			mediaID := int64(5000 + i)
			svc := service.NewAniListSyncService(db, db, &fakeAniListSyncClient{
				entries: []matching.AniListMediaListEntry{
					{
						MediaID: mediaID, Status: "COMPLETED", ScoreRaw: tt.scoreRaw,
						Media: matching.AniListDetails{ID: mediaID, Format: "MOVIE", EnglishTitle: tt.name},
					},
				},
			}, nil, testutil.NopLogger())

			_, err := svc.SyncInboundFromAniList(context.Background(), false)
			require.NoError(t, err)

			title, err := repository.NewTitleRepository(db).FindByExternalID(nil, nil, nil, &mediaID, nil, nil)
			require.NoError(t, err)
			if tt.want == nil {
				assert.Nil(t, title.MyRating)
			} else {
				require.NotNil(t, title.MyRating)
				assert.Equal(t, *tt.want, *title.MyRating)
			}
		})
	}
}
