package service_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/service/matching"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakePushNotifier records SendNotification calls so refresh tests can
// assert the series-ended notification was triggered exactly when expected.
// The other PushNotifier methods are no-ops — the worker never invokes them
// during a refresh.
type fakePushNotifier struct {
	calls []pushCall
}

type pushCall struct{ Title, Body, URL string }

func (f *fakePushNotifier) Subscribe(_ context.Context, _ string) error { return nil }
func (f *fakePushNotifier) Unsubscribe(_ context.Context) error         { return nil }
func (f *fakePushNotifier) HasSubscription() bool                       { return true }
func (f *fakePushNotifier) SendNotification(_ context.Context, t, b, u string) error {
	f.calls = append(f.calls, pushCall{t, b, u})
	return nil
}

// newRefreshTMDBMock spins a httptest server returning canned TMDB responses
// for one TV title. Status drives the series-ended detection branch; seasons
// is the list mocked under /tv/{id}/season/{n}. Returns a TMDB client already
// pointed at the server (cleanup auto-registered).
func newRefreshTMDBMock(t *testing.T, tmdbID int64, status string) *matching.TMDBClient {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc(fmt.Sprintf("/tv/%d", tmdbID), func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(matching.TMDBTVDetails{
			ID:     tmdbID,
			Name:   "Test Series",
			Status: status,
			// No PosterPath → skips DownloadCover branch (kept out of the
			// status-change tests; cover persistence is exercised in SESSION-12).
			Seasons: nil,
		})
	})
	// Catch-all returns 404 so any unexpected fetch surfaces as a clear failure
	// rather than a hang or zero-value decode.
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	client := matching.NewTMDBClient("test-key")
	client.SetBaseURL(server.URL)
	return client
}

// newBackgroundServiceWithTMDB mirrors setupBackgroundService but plugs in a
// TMDB client + a recording PushNotifier so the SESSION-11 path can be
// exercised without HTTP outside the test process.
func newBackgroundServiceWithTMDB(t *testing.T, tmdb *matching.TMDBClient) (*service.BackgroundService, *sql.DB, *repository.TitleRepository, *fakePushNotifier) {
	t.Helper()
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	t.Cleanup(func() { db.Close() })

	titleRepo := repository.NewTitleRepository(db)
	settingRepo := repository.NewSettingRepository(db)
	push := &fakePushNotifier{}
	coverSvc := service.NewCoverService(db, titleRepo, nil, nil, t.TempDir())
	svc := service.NewBackgroundService(db, titleRepo, settingRepo, tmdb, coverSvc, push)
	return svc, db, titleRepo, push
}

// fakeAniListSeasonScoreClient stubs the GetAnimeDetails call so the
// per-season score refresh can be exercised without a real HTTP server.
// scoreByID maps an AniList media id to the averageScore the fake should
// return; errByID overrides the response with an error for that id.
type fakeAniListSeasonScoreClient struct {
	scoreByID     map[int64]int
	errByID       map[int64]error
	relErrByID    map[int64]error
	detailsByID   map[int64]*matching.AniListDetails
	searchResult  map[string][]matching.AniListSearchResult
	relationsByID map[int64][]matching.FranchiseRelationNode
	calls         []int64
	relationCalls []int64
}

func (f *fakeAniListSeasonScoreClient) GetAnimeDetails(_ context.Context, id int64) (*matching.AniListDetails, error) {
	f.calls = append(f.calls, id)
	if err, ok := f.errByID[id]; ok {
		return nil, err
	}
	if d, ok := f.detailsByID[id]; ok {
		return d, nil
	}
	if score, ok := f.scoreByID[id]; ok {
		s := score
		return &matching.AniListDetails{ID: id, AverageScore: &s}, nil
	}
	return &matching.AniListDetails{ID: id}, nil
}

func (f *fakeAniListSeasonScoreClient) SearchAnime(_ context.Context, query string) ([]matching.AniListSearchResult, error) {
	if res, ok := f.searchResult[query]; ok {
		return res, nil
	}
	return nil, nil
}

func (f *fakeAniListSeasonScoreClient) GetFranchiseRelations(_ context.Context, id int64) ([]matching.FranchiseRelationNode, error) {
	f.relationCalls = append(f.relationCalls, id)
	if err, ok := f.relErrByID[id]; ok {
		return nil, err
	}
	if f.relationsByID != nil {
		if rels, ok := f.relationsByID[id]; ok {
			return rels, nil
		}
	}
	return nil, nil
}

func setupBackgroundService(t *testing.T) (*service.BackgroundService, *sql.DB, *repository.TitleRepository, *repository.SeasonRepository, *repository.EpisodeRepository) {
	t.Helper()
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	t.Cleanup(func() { db.Close() })

	titleRepo := repository.NewTitleRepository(db)
	seasonRepo := repository.NewSeasonRepository(db)
	episodeRepo := repository.NewEpisodeRepository(db)
	settingRepo := repository.NewSettingRepository(db)

	pushSvc := service.NewPushService(db, settingRepo, "pub", "priv", "mailto:test@test.com")
	// No external API clients in tests — nil TMDB/AniList
	coverSvc := service.NewCoverService(db, titleRepo, nil, nil, t.TempDir())
	svc := service.NewBackgroundService(db, titleRepo, settingRepo, nil, coverSvc, pushSvc)
	return svc, db, titleRepo, seasonRepo, episodeRepo
}

func TestBackgroundService_DetectCompletedSeries(t *testing.T) {
	svc, db, titleRepo, _, _ := setupBackgroundService(t)

	// Create a series with status=watching, series_status=ended
	ended := model.SeriesStatusEnded
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:         model.TitleTypeSeries,
		Year:         2023,
		Status:       model.TitleStatusWatching,
		MatchStatus:  model.MatchStatusConfirmed,
		SeriesStatus: &ended,
	}, []model.TitleName{{Name: "Shogun", Language: "en", IsPrimary: true}})

	// Create 1 season with 2 episodes, all watched
	season := testutil.GetOrCreateSeason(t, db, titleID, 1)
	testutil.UpdateSeasonTotalEpisodes(t, db, season.ID, 2)

	ep1 := testutil.GetOrCreateEpisode(t, db, season.ID, 1)
	ep2 := testutil.GetOrCreateEpisode(t, db, season.ID, 2)
	now := time.Now().UTC()
	testutil.MarkEpisodeWatched(t, db, ep1.ID, now)
	testutil.MarkEpisodeWatched(t, db, ep2.ID, now)

	// Run refresh
	results := svc.RefreshTitles(context.Background())

	// Title should be auto-completed
	title, _ := titleRepo.GetByID(titleID)
	assert.Equal(t, model.TitleStatusCompleted, title.Status)
	assert.Len(t, results, 1)
	assert.True(t, results[0].AutoCompleted)
}

func TestBackgroundService_SkipCompletedTitles(t *testing.T) {
	svc, db, _, _, _ := setupBackgroundService(t)

	// Create a completed title
	testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2024,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}})

	results := svc.RefreshTitles(context.Background())
	assert.Empty(t, results)
}

func TestBackgroundService_NoAutoCompleteIfUnwatchedEpisodes(t *testing.T) {
	svc, db, titleRepo, _, _ := setupBackgroundService(t)

	ended := model.SeriesStatusEnded
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:         model.TitleTypeSeries,
		Year:         2023,
		Status:       model.TitleStatusWatching,
		MatchStatus:  model.MatchStatusConfirmed,
		SeriesStatus: &ended,
	}, []model.TitleName{{Name: "Test", Language: "en", IsPrimary: true}})

	season := testutil.GetOrCreateSeason(t, db, titleID, 1)
	testutil.UpdateSeasonTotalEpisodes(t, db, season.ID, 2)

	_ = testutil.SeedEpisode(t, db, season.ID, 1, "2024-01-01", true)
	_ = testutil.SeedEpisode(t, db, season.ID, 2, "2024-01-08", false) // ep2 unwatched

	results := svc.RefreshTitles(context.Background())

	title, _ := titleRepo.GetByID(titleID)
	assert.Equal(t, model.TitleStatusWatching, title.Status)
	assert.Len(t, results, 1)
	assert.False(t, results[0].AutoCompleted)
}

func TestBackgroundService_PlanToWatchWithWatchedEpisodesReconcilesToWatching(t *testing.T) {
	svc, db, titleRepo, _, _ := setupBackgroundService(t)

	returning := model.SeriesStatusReturning
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:         model.TitleTypeSeries,
		Year:         2023,
		Status:       model.TitleStatusPlanToWatch,
		MatchStatus:  model.MatchStatusConfirmed,
		SeriesStatus: &returning,
	}, []model.TitleName{{Name: "Returning Anime", Language: "en", IsPrimary: true}})

	s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)
	_ = testutil.SeedEpisode(t, db, s1.ID, 1, "2024-01-01", true)
	s2 := testutil.GetOrCreateSeason(t, db, titleID, 2)
	_ = testutil.SeedEpisode(t, db, s2.ID, 1, "2099-01-01", false)

	svc.RefreshTitles(context.Background())

	title, err := titleRepo.GetByID(titleID)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusWatching, title.Status)
}

func TestBackgroundService_RefreshCompletedSeriesWithNewAiredEpisodes_DoesNotMarkEpisodesWatchedAndRevertsToWatching(t *testing.T) {
	svc, db, titleRepo, _, _ := setupBackgroundService(t)
	episodeRepo := repository.NewEpisodeRepository(db)

	returning := model.SeriesStatusReturning
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:         model.TitleTypeSeries,
		Year:         2023,
		Status:       model.TitleStatusCompleted,
		MatchStatus:  model.MatchStatusConfirmed,
		SeriesStatus: &returning,
	}, []model.TitleName{{Name: "The Apothecary Diaries", Language: "en", IsPrimary: true}})

	// Season 1 already synced and completed
	s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)
	testutil.UpdateSeasonTotalEpisodes(t, db, s1.ID, 2)
	_ = testutil.SeedEpisode(t, db, s1.ID, 1, "2024-01-01", true)
	_ = testutil.SeedEpisode(t, db, s1.ID, 2, "2024-01-08", true)

	// Season 2 newly added with an already aired episode and an upcoming episode
	s2 := testutil.GetOrCreateSeason(t, db, titleID, 2)
	testutil.UpdateSeasonTotalEpisodes(t, db, s2.ID, 2)
	yesterday := time.Now().UTC().Add(-24 * time.Hour).Format("2006-01-02")
	nextWeek := time.Now().UTC().Add(7 * 24 * time.Hour).Format("2006-01-02")
	_ = testutil.SeedEpisode(t, db, s2.ID, 1, yesterday, false)
	_ = testutil.SeedEpisode(t, db, s2.ID, 2, nextWeek, false)

	// Refresh title
	err := svc.RefreshByID(context.Background(), titleID)
	require.NoError(t, err)

	eps, err := episodeRepo.GetBySeasonID(s2.ID)
	require.NoError(t, err)
	require.Len(t, eps, 2)

	// Newly aired episode must NOT be marked watched!
	assert.False(t, eps[0].Watched, "newly aired episode of new season must NOT be automatically marked watched")

	// Upcoming episode must NOT be marked watched!
	assert.False(t, eps[1].Watched, "upcoming episode must NOT be automatically marked watched")

	// Title status must revert from completed to watching because it has unwatched aired episodes
	title, err := titleRepo.GetByID(titleID)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusWatching, title.Status, "series must revert from completed to watching")
}

func TestBackgroundService_RefreshImportCompletedSeriesWithoutSyncedSeasons_MarksAiredEpisodesWatched(t *testing.T) {
	svc, db, titleRepo, _, _ := setupBackgroundService(t)
	episodeRepo := repository.NewEpisodeRepository(db)

	ended := model.SeriesStatusEnded
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:         model.TitleTypeSeries,
		Year:         2023,
		Status:       model.TitleStatusCompleted,
		MatchStatus:  model.MatchStatusConfirmed,
		SeriesStatus: &ended,
	}, []model.TitleName{{Name: "Imported Completed Show", Language: "en", IsPrimary: true}})

	// No synced seasons initially (total_episodes is NULL on season, simulating Simkl import before TMDB sync)
	s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)
	// total_episodes is not set on s1, so HasSyncedSeasons is false
	past := "2024-01-01"
	future := "2099-01-01"
	_ = testutil.SeedEpisode(t, db, s1.ID, 1, past, false)
	_ = testutil.SeedEpisode(t, db, s1.ID, 2, future, false)

	err := svc.RefreshByID(context.Background(), titleID)
	require.NoError(t, err)

	eps, err := episodeRepo.GetBySeasonID(s1.ID)
	require.NoError(t, err)
	require.Len(t, eps, 2)

	// Aired episode on imported completed title should be backfilled as watched
	assert.True(t, eps[0].Watched, "aired episode on imported completed title must be marked watched")

	// Future episode must remain unwatched
	assert.False(t, eps[1].Watched, "future episode must remain unwatched")

	// Title status stays completed
	title, err := titleRepo.GetByID(titleID)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusCompleted, title.Status)
}

func TestBackgroundService_PlanToWatchCompletedEndedSeriesReconcilesToCompleted(t *testing.T) {
	svc, db, titleRepo, _, _ := setupBackgroundService(t)

	ended := model.SeriesStatusEnded
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:         model.TitleTypeSeries,
		Year:         2023,
		Status:       model.TitleStatusPlanToWatch,
		MatchStatus:  model.MatchStatusConfirmed,
		SeriesStatus: &ended,
	}, []model.TitleName{{Name: "Ended Show", Language: "en", IsPrimary: true}})

	s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)
	_ = testutil.SeedEpisode(t, db, s1.ID, 1, "2024-01-01", true)

	results := svc.RefreshTitles(context.Background())

	title, err := titleRepo.GetByID(titleID)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusCompleted, title.Status)
	assert.Len(t, results, 1)
	assert.True(t, results[0].AutoCompleted)
}

func TestBackgroundService_NilSafe(t *testing.T) {
	var svc *service.BackgroundService
	results := svc.RefreshTitles(context.Background())
	assert.Nil(t, results)
	assert.Equal(t, 0, svc.CatchUpExtendedCredits(context.Background()))
}

func TestBackgroundService_RefreshCancelledContextStopsLoop(t *testing.T) {
	svc, db, _, _, _ := setupBackgroundService(t)

	for i := 0; i < 10; i++ {
		testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2023,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: fmt.Sprintf("Movie %d", i), Language: "en", IsPrimary: true}})
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	results := svc.RefreshTitles(ctx)
	elapsed := time.Since(start)

	assert.Less(t, elapsed, time.Second, "refresh should stop within 1s after cancel")
	assert.Less(t, len(results), 10, "not all titles should be processed after cancel")
}

// readPartScore returns the anilist_average_score persisted in
// season_external_ids for the primary (first-sorted) part of (seasonID,
// "anilist"). Returns nil if no row exists or the score is NULL.
func readPartScore(t *testing.T, db *sql.DB, seasonID int64, externalID string) *int {
	t.Helper()
	var score sql.NullInt64
	err := db.QueryRow(`
		SELECT anilist_average_score FROM season_external_ids
		WHERE season_id = ? AND provider = 'anilist' AND external_id = ?`,
		seasonID, externalID).Scan(&score)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	require.NoError(t, err)
	if !score.Valid {
		return nil
	}
	v := int(score.Int64)
	return &v
}

func TestRefreshByID_AniListOnly_SourcesMetadata(t *testing.T) {
	svc, db, titleRepo, _, _ := setupBackgroundService(t)

	anilistID := int64(555)
	id := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeSeries, IsAnime: true, Year: 2024,
		Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed,
		AniListID: &anilistID,
	}, []model.TitleName{{Name: "Wrong TMDB Name", Language: "en", IsPrimary: true}})

	score, dur := 80, 24
	svc.SetAniList(&fakeAniListSeasonScoreClient{
		detailsByID: map[int64]*matching.AniListDetails{
			anilistID: {
				ID: anilistID, EnglishTitle: "Correct Anime", RomajiTitle: "Tadashii",
				Description: "The real synopsis.", Genres: []string{"Action", "Drama"},
				AverageScore: &score, Duration: &dur,
			},
		},
	})

	require.NoError(t, svc.RefreshByID(context.Background(), id))

	got, err := titleRepo.GetByID(id)
	require.NoError(t, err)
	assert.Equal(t, "Correct Anime", got.PrimaryName(), "name sourced from AniList, overwriting the stale TMDB name")
	require.NotNil(t, got.Overview)
	assert.Equal(t, "The real synopsis.", *got.Overview)
	require.NotNil(t, got.AniListRating)
	assert.Equal(t, 80, *got.AniListRating)
	require.NotNil(t, got.Runtime)
	assert.Equal(t, 24, *got.Runtime)
}

func TestBackgroundService_AutoBackfillsAniListIDForAnime(t *testing.T) {
	svc, db, titleRepo, _, _ := setupBackgroundService(t)

	id := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeSeries, IsAnime: true, Year: 2024,
		Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Frieren", Language: "en", IsPrimary: true}})
	s1 := testutil.InsertSeason(t, db, id, 1)
	_ = s1

	svc.SetAniList(&fakeAniListSeasonScoreClient{
		searchResult: map[string][]matching.AniListSearchResult{
			"Frieren": {{ID: 154587, EnglishTitle: "Sousou no Frieren"}},
		},
	})

	require.NoError(t, svc.RefreshByID(context.Background(), id))

	got, err := titleRepo.GetByID(id)
	require.NoError(t, err)
	require.NotNil(t, got.AniListID)
	assert.Equal(t, int64(154587), *got.AniListID)
}

func TestBackgroundService_RefreshAniListScores_PersistsPerSeason(t *testing.T) {
	svc, db, _, _, _ := setupBackgroundService(t)

	titleID := testutil.InsertTitle(t, db, "Jujutsu Kaisen", true)
	s1 := testutil.InsertSeason(t, db, titleID, 1)
	s2 := testutil.InsertSeason(t, db, titleID, 2)
	testutil.InsertSeasonExternalID(t, db, s1, "anilist", "113415")
	testutil.InsertSeasonExternalID(t, db, s2, "anilist", "145064")

	fake := &fakeAniListSeasonScoreClient{
		scoreByID: map[int64]int{113415: 86, 145064: 88},
	}
	svc.SetAniList(fake)

	results := svc.RefreshTitles(context.Background())
	require.Len(t, results, 1)

	assert.ElementsMatch(t, []int64{113415, 145064}, fake.calls)
	got1 := readPartScore(t, db, s1, "113415")
	got2 := readPartScore(t, db, s2, "145064")
	require.NotNil(t, got1)
	require.NotNil(t, got2)
	assert.Equal(t, 86, *got1)
	assert.Equal(t, 88, *got2)
}

func TestBackgroundService_RefreshAniListScores_SkipsWhenTokenInvalid(t *testing.T) {
	svc, db, _, _, _ := setupBackgroundService(t)

	titleID := testutil.InsertTitle(t, db, "Anime", true)
	seasonID := testutil.InsertSeason(t, db, titleID, 1)
	testutil.InsertSeasonExternalID(t, db, seasonID, "anilist", "100")
	testutil.SetSetting(t, db, "anilist_token_invalid", "true")

	fake := &fakeAniListSeasonScoreClient{scoreByID: map[int64]int{100: 90}}
	svc.SetAniList(fake)

	_ = svc.RefreshTitles(context.Background())
	assert.Empty(t, fake.calls, "no AniList call may be issued while the token is flagged invalid")
	assert.Nil(t, readPartScore(t, db, seasonID, "100"))
}

func TestBackgroundService_RefreshAniListScores_ContinuesOnTransientError(t *testing.T) {
	svc, db, _, _, _ := setupBackgroundService(t)

	titleID := testutil.InsertTitle(t, db, "Anime", true)
	s1 := testutil.InsertSeason(t, db, titleID, 1)
	s2 := testutil.InsertSeason(t, db, titleID, 2)
	testutil.InsertSeasonExternalID(t, db, s1, "anilist", "1")
	testutil.InsertSeasonExternalID(t, db, s2, "anilist", "2")

	fake := &fakeAniListSeasonScoreClient{
		errByID:   map[int64]error{1: fmt.Errorf("network glitch")},
		scoreByID: map[int64]int{2: 77},
	}
	svc.SetAniList(fake)

	_ = svc.RefreshTitles(context.Background())

	// Token must NOT be flagged invalid for non-401 errors.
	got, _ := testutil.GetSetting(t, db, "anilist_token_invalid")
	assert.NotEqual(t, "true", got)

	// S1 score stays nil, S2 was still persisted despite S1's failure.
	assert.Nil(t, readPartScore(t, db, s1, "1"))
	require.NotNil(t, readPartScore(t, db, s2, "2"))
	assert.Equal(t, 77, *readPartScore(t, db, s2, "2"))
}

func TestBackgroundService_RefreshAniListScores_SkipsNonAnimeTitles(t *testing.T) {
	svc, db, _, _, _ := setupBackgroundService(t)

	titleID := testutil.InsertTitle(t, db, "Live action", false)
	seasonID := testutil.InsertSeason(t, db, titleID, 1)
	// Stale mapping (shouldn't normally happen on a non-anime title) — proves
	// the IsAnime guard is what keeps us from calling AniList here.
	testutil.InsertSeasonExternalID(t, db, seasonID, "anilist", "999")

	fake := &fakeAniListSeasonScoreClient{}
	svc.SetAniList(fake)

	_ = svc.RefreshTitles(context.Background())
	assert.Empty(t, fake.calls, "non-anime titles must not trigger AniList per-season fetches")
}

// TestBackgroundService_RefreshAniListScores_PersistsPerPartMeta asserts that
// when a season has two AniList parts, the refresh job persists
// score, episode count, and start date for each part independently.
func TestBackgroundService_RefreshAniListScores_PersistsPerPartMeta(t *testing.T) {
	svc, db, _, _, _ := setupBackgroundService(t)

	titleID := testutil.InsertTitle(t, db, "Sword Art Online", true)
	seasonID := testutil.InsertSeason(t, db, titleID, 1)
	// Two AniList parts for the same season (split-cour).
	testutil.InsertSeasonExternalID(t, db, seasonID, "anilist", "11757")
	testutil.InsertSeasonExternalID(t, db, seasonID, "anilist", "14833")

	eps1, eps2 := 25, 12
	date1, date2 := "2012-07-07", "2012-10-06"
	score1, score2 := 72, 68
	fake := &fakeAniListSeasonScoreClient{
		detailsByID: map[int64]*matching.AniListDetails{
			11757: {ID: 11757, AverageScore: &score1, Episodes: &eps1, StartDate: &date1},
			14833: {ID: 14833, AverageScore: &score2, Episodes: &eps2, StartDate: &date2},
		},
	}
	svc.SetAniList(fake)

	results := svc.RefreshTitles(context.Background())
	require.Len(t, results, 1)
	assert.ElementsMatch(t, []int64{11757, 14833}, fake.calls)

	extIDRepo := repository.NewSeasonExternalIDRepository(db)
	parts, err := extIDRepo.ListParts(context.Background(), seasonID, "anilist")
	require.NoError(t, err)
	require.Len(t, parts, 2)

	byID := make(map[string]model.AniListPart, len(parts))
	for _, p := range parts {
		byID[p.ExternalID] = p
	}

	p1 := byID["11757"]
	require.NotNil(t, p1.Score)
	assert.Equal(t, score1, *p1.Score)
	require.NotNil(t, p1.EpisodeCount)
	assert.Equal(t, eps1, *p1.EpisodeCount)
	require.NotNil(t, p1.StartDate)
	assert.Equal(t, date1, *p1.StartDate)

	p2 := byID["14833"]
	require.NotNil(t, p2.Score)
	assert.Equal(t, score2, *p2.Score)
	require.NotNil(t, p2.EpisodeCount)
	assert.Equal(t, eps2, *p2.EpisodeCount)
	require.NotNil(t, p2.StartDate)
	assert.Equal(t, date2, *p2.StartDate)
}

// createSeriesWithTMDBID is a tiny shim around testutil.CreateTitle that bakes
// in the fields every refreshSeriesFromTMDB test needs: confirmed match,
// watching status, TMDB ID set, and an initial SeriesStatus.
func createSeriesWithTMDBID(t *testing.T, db *sql.DB, name string, tmdbID int64, initial model.SeriesStatus) int64 {
	t.Helper()
	return testutil.CreateTitle(t, db, &model.Title{
		Type:         model.TitleTypeSeries,
		Year:         2008,
		Status:       model.TitleStatusWatching,
		MatchStatus:  model.MatchStatusConfirmed,
		TMDBID:       &tmdbID,
		SeriesStatus: &initial,
	}, []model.TitleName{{Name: name, Language: "en", IsPrimary: true}})
}

// TestBackgroundService_RefreshSeries_StatusChangeFiresPush is the canonical
// SESSION-11 test: a series that flips from "Returning Series" to "Ended" in
// TMDB must trigger exactly one push notification with the title-detail URL.
// The auto-complete branch also runs in the same iteration (no episodes →
// nothing unwatched), giving us a free regression on that branch too.
func TestBackgroundService_RefreshSeries_StatusChangeFiresPush(t *testing.T) {
	tmdb := newRefreshTMDBMock(t, 1399, "Ended")
	svc, db, titleRepo, push := newBackgroundServiceWithTMDB(t, tmdb)

	titleID := createSeriesWithTMDBID(t, db, "Breaking Bad", 1399, model.SeriesStatusReturning)

	results := svc.RefreshTitles(context.Background())
	require.Len(t, results, 1)
	assert.True(t, results[0].StatusChanged)
	assert.Equal(t, model.SeriesStatusReturning, results[0].OldStatus)
	assert.Equal(t, model.SeriesStatusEnded, results[0].NewStatus)

	require.Len(t, push.calls, 1, "exactly one series-ended push expected")
	assert.Equal(t, "Trackarr", push.calls[0].Title)
	assert.Contains(t, push.calls[0].Body, "Breaking Bad")
	assert.Contains(t, push.calls[0].Body, "Série terminée")
	assert.Equal(t, fmt.Sprintf("/title/%d", titleID), push.calls[0].URL)

	got, err := titleRepo.GetByID(titleID)
	require.NoError(t, err)
	require.NotNil(t, got.SeriesStatus)
	assert.Equal(t, model.SeriesStatusEnded, *got.SeriesStatus)
	assert.Equal(t, model.TitleStatusCompleted, got.Status, "auto-complete must run after status flips to Ended with no unwatched episodes")
}

// TestBackgroundService_RefreshSeries_NotificationToggleSilencesPush proves
// the notif_series_ended preference is honored — the toggle is the user's
// only escape hatch from a stream of "X ended" pings, so a regression here
// is user-visible and silent.
func TestBackgroundService_RefreshSeries_NotificationToggleSilencesPush(t *testing.T) {
	tmdb := newRefreshTMDBMock(t, 1399, "Ended")
	svc, db, _, push := newBackgroundServiceWithTMDB(t, tmdb)
	testutil.SetSetting(t, db, service.NotifSeriesEnded, "false")

	createSeriesWithTMDBID(t, db, "Breaking Bad", 1399, model.SeriesStatusReturning)

	_ = svc.RefreshTitles(context.Background())
	assert.Empty(t, push.calls, "notif_series_ended=false must suppress the push")
}

func TestBackgroundService_RefreshSeries_CancelledFiresCancelledPush(t *testing.T) {
	tmdb := newRefreshTMDBMock(t, 203744, "Canceled")
	svc, db, titleRepo, push := newBackgroundServiceWithTMDB(t, tmdb)
	// Disabling ended notifications must not suppress cancelled notifications.
	testutil.SetSetting(t, db, service.NotifSeriesEnded, "false")

	titleID := createSeriesWithTMDBID(t, db, "Sugar", 203744, model.SeriesStatusReturning)

	results := svc.RefreshTitles(context.Background())
	require.Len(t, results, 1)
	assert.True(t, results[0].StatusChanged)
	assert.Equal(t, model.SeriesStatusReturning, results[0].OldStatus)
	assert.Equal(t, model.SeriesStatusCancelled, results[0].NewStatus)

	require.Len(t, push.calls, 1, "exactly one series-cancelled push expected")
	assert.Equal(t, "Trackarr", push.calls[0].Title)
	assert.Equal(t, "Sugar — Série annulée", push.calls[0].Body)
	assert.Equal(t, fmt.Sprintf("/title/%d", titleID), push.calls[0].URL)

	got, err := titleRepo.GetByID(titleID)
	require.NoError(t, err)
	require.NotNil(t, got.SeriesStatus)
	assert.Equal(t, model.SeriesStatusCancelled, *got.SeriesStatus)
}

func TestBackgroundService_RefreshSeries_CancelledToggleSilencesPush(t *testing.T) {
	tmdb := newRefreshTMDBMock(t, 203744, "Canceled")
	svc, db, _, push := newBackgroundServiceWithTMDB(t, tmdb)
	testutil.SetSetting(t, db, service.NotifSeriesCancelled, "false")

	createSeriesWithTMDBID(t, db, "Sugar", 203744, model.SeriesStatusReturning)

	_ = svc.RefreshTitles(context.Background())
	assert.Empty(t, push.calls, "notif_series_cancelled=false must suppress the push")
}

// TestBackgroundService_RefreshSeries_NoStatusChangeNoPush guards against the
// other regression direction — a steady-state refresh where TMDB still says
// "Ended" must NOT fire a push. Otherwise every daily refresh would re-page
// the user about already-known endings.
func TestBackgroundService_RefreshSeries_NoStatusChangeNoPush(t *testing.T) {
	tmdb := newRefreshTMDBMock(t, 1399, "Ended")
	svc, db, _, push := newBackgroundServiceWithTMDB(t, tmdb)

	createSeriesWithTMDBID(t, db, "Breaking Bad", 1399, model.SeriesStatusEnded)

	results := svc.RefreshTitles(context.Background())
	require.Len(t, results, 1)
	assert.False(t, results[0].StatusChanged, "no status flip → no StatusChanged flag")
	assert.Empty(t, push.calls, "no status flip → no push")
}

func TestBackgroundService_RefreshSeries_DetectsJapaneseAnimationAsAnime(t *testing.T) {
	tmdbID := int64(312850)
	mux := http.NewServeMux()
	mux.HandleFunc(fmt.Sprintf("/tv/%d", tmdbID), func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(matching.TMDBTVDetails{
			ID:            tmdbID,
			Name:          "Nia Liston",
			Status:        "Returning Series",
			OriginCountry: []string{"JP"},
			Genres: []matching.TMDBGenre{
				{ID: 16, Name: "Animation"},
				{ID: 10765, Name: "Sci-Fi & Fantasy"},
			},
		})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	client := matching.NewTMDBClient("test-key")
	client.SetBaseURL(server.URL)

	svc, db, titleRepo, _ := newBackgroundServiceWithTMDB(t, client)

	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     false,
		Year:        2026,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &tmdbID,
	}, []model.TitleName{{Name: "Nia Liston", Language: "en", IsPrimary: true}})

	err := svc.RefreshByID(context.Background(), titleID)
	require.NoError(t, err)

	got, err := titleRepo.GetByID(titleID)
	require.NoError(t, err)
	assert.True(t, got.IsAnime, "Japanese animation series must be automatically marked as anime on refresh")
}

// --- Episode-list backfill for completed/dropped titles (heal) ---

// A completed series that was never TMDB-synced (no total_episodes) must NOT be
// skipped by the daily refresh — its episode list has to be fetched. And once
// processed, the "completed ⟹ every episode watched" invariant is enforced.
// This is the Goldorak case: imported completed with no episodes, then a couple
// of scrobbles created sparse rows.
func TestBackgroundService_HealsCompletedSeriesMissingEpisodeList(t *testing.T) {
	svc, db, _, _, episodeRepo := setupBackgroundService(t)

	tmdbID := int64(46252)
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeSeries, Year: 1975,
		Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed,
		TMDBID: &tmdbID,
	}, []model.TitleName{{Name: "Grendizer", Language: "en", IsPrimary: true}})

	season := testutil.GetOrCreateSeason(t, db, titleID, 1) // total_episodes stays NULL
	ep4 := testutil.GetOrCreateEpisode(t, db, season.ID, 4)
	_ = testutil.GetOrCreateEpisode(t, db, season.ID, 5)
	testutil.MarkEpisodeWatched(t, db, ep4.ID, time.Now().UTC())

	results := svc.RefreshTitles(context.Background())
	require.Len(t, results, 1, "completed series lacking a synced episode list must NOT be skipped")

	eps, _ := episodeRepo.GetBySeasonID(season.ID)
	require.Len(t, eps, 2)
	for _, e := range eps {
		assert.Truef(t, e.Watched, "completed ⟹ every episode watched (E%d)", e.Episode)
	}
}

// A completed series whose seasons already carry total_episodes (TMDB-synced)
// stays skipped — no wasted re-fetch, and its episodes are left untouched.
func TestBackgroundService_SkipsCompletedSeriesWithSyncedList(t *testing.T) {
	svc, db, _, _, episodeRepo := setupBackgroundService(t)

	tmdbID := int64(1399)
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeSeries, Year: 2011,
		Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed,
		TMDBID: &tmdbID,
	}, []model.TitleName{{Name: "GoT", Language: "en", IsPrimary: true}})

	season := testutil.GetOrCreateSeason(t, db, titleID, 1)
	testutil.UpdateSeasonTotalEpisodes(t, db, season.ID, 2) // already synced
	_ = testutil.GetOrCreateEpisode(t, db, season.ID, 1)    // unwatched

	results := svc.RefreshTitles(context.Background())
	assert.Empty(t, results, "already-synced completed series stays skipped")

	eps, _ := episodeRepo.GetBySeasonID(season.ID)
	require.Len(t, eps, 1)
	assert.False(t, eps[0].Watched, "skipped title is left untouched")
}

// A completed series with no TMDB id can't have its episode list fetched from
// anywhere, so it stays skipped (avoids re-processing it on every cron pass).
func TestBackgroundService_SkipsCompletedSeriesWithoutTMDB(t *testing.T) {
	svc, db, _, _, _ := setupBackgroundService(t)

	testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeSeries, Year: 2000,
		Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "NoTMDB", Language: "en", IsPrimary: true}})

	results := svc.RefreshTitles(context.Background())
	assert.Empty(t, results, "no TMDB id → nothing can supply the episode list → skip")
}

// A dropped series lacking a synced list is also un-skipped (so its episode list
// gets fetched), but the completed-only invariant must NOT mark its episodes
// watched.
func TestBackgroundService_DroppedSeriesNotForceWatched(t *testing.T) {
	svc, db, _, _, episodeRepo := setupBackgroundService(t)

	tmdbID := int64(999)
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeSeries, Year: 2018,
		Status: model.TitleStatusDropped, MatchStatus: model.MatchStatusConfirmed,
		TMDBID: &tmdbID,
	}, []model.TitleName{{Name: "Dropped", Language: "en", IsPrimary: true}})

	season := testutil.GetOrCreateSeason(t, db, titleID, 1)
	_ = testutil.GetOrCreateEpisode(t, db, season.ID, 1) // unwatched

	results := svc.RefreshTitles(context.Background())
	require.Len(t, results, 1, "dropped series lacking a synced list is still processed (list backfill)")

	eps, _ := episodeRepo.GetBySeasonID(season.ID)
	require.Len(t, eps, 1)
	assert.False(t, eps[0].Watched, "dropped ⟹ watched flags untouched")
}

func TestBackgroundService_SeriesRefresh_PrunesSurplusEpisodes(t *testing.T) {
	tmdbID := int64(12345)
	mux := http.NewServeMux()
	mux.HandleFunc(fmt.Sprintf("/tv/%d", tmdbID), func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":     tmdbID,
			"name":   "Anime Series",
			"status": "Ended",
			"seasons": []map[string]any{
				{"season_number": 1, "episode_count": 2},
			},
		})
	})
	mux.HandleFunc(fmt.Sprintf("/tv/%d/season/1", tmdbID), func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"season_number": 1,
			"episodes": []matching.TMDBEpisode{
				{EpisodeNumber: 1, Name: "Ep 1"},
				{EpisodeNumber: 2, Name: "Ep 2"},
			},
		})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	client := matching.NewTMDBClient("test-key")
	client.SetBaseURL(server.URL)

	svc, db, _, _ := newBackgroundServiceWithTMDB(t, client)
	episodeRepo := repository.NewEpisodeRepository(db)

	runtime := 20
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:              model.TitleTypeSeries,
		Year:              2024,
		Status:            model.TitleStatusWatching,
		MatchStatus:       model.MatchStatusConfirmed,
		TMDBID:            &tmdbID,
		Runtime:           &runtime,
		TotalWatchMinutes: 60,
	}, []model.TitleName{{Name: "Anime Series", Language: "en", IsPrimary: true}})

	season := testutil.GetOrCreateSeason(t, db, titleID, 1)
	ep1 := testutil.GetOrCreateEpisode(t, db, season.ID, 1)
	_ = testutil.GetOrCreateEpisode(t, db, season.ID, 2)
	ep3 := testutil.GetOrCreateEpisode(t, db, season.ID, 3)

	testutil.ToggleEpisodeWatched(t, db, ep1.ID)
	testutil.ToggleEpisodeWatched(t, db, ep3.ID)
	testutil.CreateWatchEvent(t, db, &model.WatchEvent{
		TitleID:   titleID,
		EpisodeID: &ep3.ID,
		Source:    model.WatchEventSourceManual,
	})

	err := svc.RefreshByID(context.Background(), titleID)
	require.NoError(t, err)

	eps, err := episodeRepo.GetBySeasonID(season.ID)
	require.NoError(t, err)
	require.Len(t, eps, 2, "ep3 should be pruned")
	assert.Equal(t, 1, eps[0].Episode)
	assert.Equal(t, 2, eps[1].Episode)

	// Watch event for ep3 should be pruned
	var weCount int
	err = db.QueryRow(`SELECT COUNT(*) FROM watch_events WHERE title_id = ?`, titleID).Scan(&weCount)
	require.NoError(t, err)
	assert.Equal(t, 0, weCount)

	// Total watch minutes should be decremented from 60 to 40 (pruned 1 watched episode with runtime 20)
	var totalMinutes int
	err = db.QueryRow(`SELECT total_watch_minutes FROM titles WHERE id = ?`, titleID).Scan(&totalMinutes)
	require.NoError(t, err)
	assert.Equal(t, 40, totalMinutes)
}

func TestBackgroundService_RefreshTitle_SyncsNamesAndPurgesStaleTranslations(t *testing.T) {
	tmdbID := int64(314554)
	anilistID := int64(208044)

	mux := http.NewServeMux()
	mux.HandleFunc(fmt.Sprintf("/tv/%d", tmdbID), func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":        tmdbID,
			"name":      "New English Title",
			"overview":  "Overview",
			"status":    "Returning Series",
			"seasons":   []any{},
			"genres":    []any{},
			"credits":   map[string]any{"cast": []any{}},
			"vote_avg":  6.0,
			"run_times": []int{24},
		})
	})
	mux.HandleFunc(fmt.Sprintf("/tv/%d/translations", tmdbID), func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"translations": []map[string]any{
				{
					"iso_639_1":  "en",
					"iso_3166_1": "US",
					"data":       map[string]any{"name": "New English Title"},
				},
				{
					"iso_639_1":  "fr",
					"iso_3166_1": "FR",
					"data":       map[string]any{"name": "Nouvelle Traduction FR"},
				},
			},
		})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	client := matching.NewTMDBClient("test-key")
	client.SetBaseURL(server.URL)

	svc, db, titleRepo, _ := newBackgroundServiceWithTMDB(t, client)
	svc.SetAniList(&fakeAniListSeasonScoreClient{
		detailsByID: map[int64]*matching.AniListDetails{
			anilistID: {
				ID:           anilistID,
				EnglishTitle: "New English Title",
				RomajiTitle:  "Rakudai Kenja Romaji",
			},
		},
	})

	// Initial state: old stale romaji saved as "fr", plus an old en title
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Year:        2026,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &tmdbID,
		AniListID:   &anilistID,
	}, []model.TitleName{
		{Name: "Old English", Language: "en", IsPrimary: true},
		{Name: "Old Stale Romaji In FR", Language: "fr", IsPrimary: false},
	})

	err := svc.RefreshByID(context.Background(), titleID)
	require.NoError(t, err)

	got, err := titleRepo.GetByID(titleID)
	require.NoError(t, err)
	assert.Equal(t, "New English Title", got.PrimaryName())

	// Check title_names in DB
	rows, err := db.Query(`SELECT name, language, is_primary FROM title_names WHERE title_id = ? ORDER BY language`, titleID)
	require.NoError(t, err)
	defer rows.Close()

	namesByLang := make(map[string]model.TitleName)
	for rows.Next() {
		var n model.TitleName
		require.NoError(t, rows.Scan(&n.Name, &n.Language, &n.IsPrimary))
		namesByLang[n.Language] = n
	}

	assert.Len(t, namesByLang, 3, "should have en, fr, x-romaji and nothing else")

	enName, ok := namesByLang["en"]
	require.True(t, ok)
	assert.Equal(t, "New English Title", enName.Name)
	assert.True(t, enName.IsPrimary)

	frName, ok := namesByLang["fr"]
	require.True(t, ok)
	assert.Equal(t, "Nouvelle Traduction FR", frName.Name)
	assert.False(t, frName.IsPrimary)

	romajiName, ok := namesByLang["x-romaji"]
	require.True(t, ok)
	assert.Equal(t, "Rakudai Kenja Romaji", romajiName.Name)
	assert.False(t, romajiName.IsPrimary)
}

func TestBackgroundService_RefreshAniListRelations(t *testing.T) {
	svc, db, titleRepo, _, _ := setupBackgroundService(t)
	titleID := testutil.InsertTitle(t, db, "My Hero Academia", true)
	seasonID := testutil.InsertSeason(t, db, titleID, 2)

	// Attach AniList ID 21856 to Season 2
	testutil.InsertSeasonExternalID(t, db, seasonID, repository.ProviderAniList, "21856")

	year := 2018
	score := 82
	dur := 96
	overview := "All Might and Deku visit I-Island."

	fakeAniList := &fakeAniListSeasonScoreClient{
		relationsByID: map[int64][]matching.FranchiseRelationNode{
			21856: {
				{
					ID:           101347,
					RelationType: "SIDE_STORY",
					Format:       "MOVIE",
					Title:        "My Hero Academia: Two Heroes",
					RomajiTitle:  "Boku no Hero Academia the Movie: Futari no Hero",
					Year:         &year,
					Score:        &score,
					Duration:     &dur,
					Overview:     &overview,
				},
				{
					ID:           98565,
					RelationType: "SIDE_STORY",
					Format:       "OVA",
					Title:        "Training of the Dead",
				},
			},
		},
	}
	svc.SetAniList(fakeAniList)

	require.NoError(t, svc.RefreshByID(context.Background(), titleID))

	// Verify title loaded with relations
	got, err := titleRepo.GetByID(titleID)
	require.NoError(t, err)
	require.Len(t, got.Relations, 2)

	assert.Equal(t, int64(101347), got.Relations[0].ExternalID)
	assert.Equal(t, "My Hero Academia: Two Heroes", got.Relations[0].Title)
	assert.Equal(t, "MOVIE", got.Relations[0].Format)
	assert.Equal(t, model.RelationSideStory, got.Relations[0].RelationType)
	require.NotNil(t, got.Relations[0].SeasonID)
	assert.Equal(t, seasonID, *got.Relations[0].SeasonID)
	require.NotNil(t, got.Relations[0].SeasonNumber)
	assert.Equal(t, 2, *got.Relations[0].SeasonNumber)

	assert.Equal(t, int64(98565), got.Relations[1].ExternalID)
	assert.Equal(t, "Training of the Dead", got.Relations[1].Title)
	assert.Equal(t, "OVA", got.Relations[1].Format)
}

func TestBackgroundService_TVDBEmptyEpisodes_FallsBackToTMDB(t *testing.T) {
	tmdbID := int64(334591)
	tvdbID := int64(482319)

	// Mock TMDB
	tmdbMux := http.NewServeMux()
	tmdbMux.HandleFunc(fmt.Sprintf("/tv/%d", tmdbID), func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":     tmdbID,
			"name":   "SSS-Class Revival Hunter",
			"status": "In Production",
			"seasons": []map[string]any{
				{
					"season_number": 1,
					"episode_count": 1,
				},
			},
		})
	})
	tmdbMux.HandleFunc(fmt.Sprintf("/tv/%d/season/1", tmdbID), func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"season_number": 1,
			"episodes": []map[string]any{
				{
					"episode_number": 1,
					"name":           "Episode 1",
				},
			},
		})
	})
	tmdbServer := httptest.NewServer(tmdbMux)
	t.Cleanup(tmdbServer.Close)
	tmdbClient := matching.NewTMDBClient("test-key")
	tmdbClient.SetBaseURL(tmdbServer.URL)

	// Mock TVDB returning 0 episodes
	tvdbMux := http.NewServeMux()
	tvdbMux.HandleFunc(fmt.Sprintf("/series/%d", tvdbID), func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"id":   tvdbID,
				"name": "SSS-Class Revival Hunter",
			},
		})
	})
	tvdbMux.HandleFunc(fmt.Sprintf("/series/%d/episodes/official", tvdbID), func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"episodes": []any{},
			},
		})
	})
	tvdbServer := httptest.NewServer(tvdbMux)
	t.Cleanup(tvdbServer.Close)
	tvdbClient := matching.NewTVDBClient("test-key")
	tvdbClient.SetBaseURL(tvdbServer.URL)
	tvdbClient.SetTokenForTest("test-token")

	svc, db, titleRepo, _, episodeRepo := setupBackgroundService(t)
	svc.SetTMDB(tmdbClient)
	svc.SetTVDB(tvdbClient)

	title := &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2027,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &tmdbID,
		TVDBID:      &tvdbID,
		IsAnime:     true,
	}
	titleID := testutil.CreateTitle(t, db, title, []model.TitleName{{Name: "SSS-Class Revival Hunter", Language: "en", IsPrimary: true}})

	require.NoError(t, svc.RefreshByID(context.Background(), titleID))

	gotTitle, err := titleRepo.GetByID(titleID)
	require.NoError(t, err)
	require.Len(t, gotTitle.Seasons, 1, "TMDB season 1 should be created when TVDB has 0 episodes")
	assert.Equal(t, 1, gotTitle.Seasons[0].SeasonNumber)

	episodes, err := episodeRepo.GetBySeasonID(gotTitle.Seasons[0].ID)
	require.NoError(t, err)
	require.Len(t, episodes, 1, "TMDB episode 1 should be created when TVDB has 0 episodes")
	assert.Equal(t, 1, episodes[0].Episode)
	require.NotNil(t, episodes[0].Name)
	assert.Equal(t, "Episode 1", *episodes[0].Name)
}

func TestBackgroundService_RefreshStampsCreditsRefreshedAt(t *testing.T) {
	movieTMDB := int64(438631)
	seriesTMDB := int64(1396)
	failTMDB := int64(999999)

	mux := http.NewServeMux()
	mux.HandleFunc(fmt.Sprintf("/movie/%d", movieTMDB), func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":       movieTMDB,
			"title":    "Dune",
			"overview": "Desert planet.",
			"credits": map[string]any{
				"crew": []map[string]any{
					{"name": "Denis Villeneuve", "job": "Director", "department": "Directing"},
					{"name": "Hans Zimmer", "job": "Original Music Composer", "department": "Sound"},
				},
				"cast": []map[string]any{
					{"name": "Timothée Chalamet", "character": "Paul Atreides"},
				},
			},
		})
	})
	mux.HandleFunc(fmt.Sprintf("/tv/%d", seriesTMDB), func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":         seriesTMDB,
			"name":       "Breaking Bad",
			"overview":   "Chemistry teacher.",
			"status":     "Ended",
			"created_by": []map[string]any{{"name": "Vince Gilligan"}},
			"credits": map[string]any{
				"crew": []map[string]any{
					{"name": "Dave Porter", "job": "Original Music Composer", "department": "Sound"},
				},
				"cast": []map[string]any{
					{"name": "Bryan Cranston", "character": "Walter White"},
				},
			},
		})
	})
	mux.HandleFunc(fmt.Sprintf("/movie/%d", failTMDB), func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	client := matching.NewTMDBClient("test-key")
	client.SetBaseURL(server.URL)

	svc, db, titleRepo, _ := newBackgroundServiceWithTMDB(t, client)

	movieID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2021,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &movieTMDB,
	}, []model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}})

	seriesID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2008,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &seriesTMDB,
	}, []model.TitleName{{Name: "Breaking Bad", Language: "en", IsPrimary: true}})

	failID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2020,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &failTMDB,
	}, []model.TitleName{{Name: "Failing Movie", Language: "en", IsPrimary: true}})

	require.NoError(t, svc.RefreshByID(context.Background(), movieID))
	require.NoError(t, svc.RefreshByID(context.Background(), seriesID))
	require.NoError(t, svc.RefreshByID(context.Background(), failID))

	gotMovie, err := titleRepo.GetByID(movieID)
	require.NoError(t, err)
	assert.NotNil(t, gotMovie.CreditsRefreshedAt)
	require.NotNil(t, gotMovie.Credits)
	assert.Contains(t, *gotMovie.Credits, "Hans Zimmer")

	gotSeries, err := titleRepo.GetByID(seriesID)
	require.NoError(t, err)
	assert.NotNil(t, gotSeries.CreditsRefreshedAt)
	require.NotNil(t, gotSeries.Credits)
	assert.Contains(t, *gotSeries.Credits, `"name":"Vince Gilligan","role":"Writer"`)

	gotFail, err := titleRepo.GetByID(failID)
	require.NoError(t, err)
	assert.Nil(t, gotFail.CreditsRefreshedAt, "failed TMDB fetch must not stamp credits_refreshed_at")
}

type bgCreditsInvalidator struct {
	mu   sync.Mutex
	tags [][]string
}

func (i *bgCreditsInvalidator) Invalidate(tags ...string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.tags = append(i.tags, tags)
}

func TestBackgroundService_CatchUpExtendedCredits_NilTMDBNoOp(t *testing.T) {
	svc, db, titleRepo, _, _ := setupBackgroundService(t)
	tmdbID := int64(5001)
	id := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2021,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &tmdbID,
	}, []model.TitleName{{Name: "No TMDB Client", Language: "en", IsPrimary: true}})

	assert.Equal(t, 0, svc.CatchUpExtendedCredits(context.Background()))
	got, err := titleRepo.GetByID(id)
	require.NoError(t, err)
	assert.Nil(t, got.CreditsRefreshedAt)
}

func TestBackgroundService_CatchUpExtendedCredits_UpdatesCompletedAndDroppedAndPreservesState(t *testing.T) {
	ctx := context.Background()
	movieTMDB := int64(438631)
	seriesTMDB := int64(1396)

	var dbRef *sql.DB
	var mu sync.Mutex
	var requestedPaths []string
	var txCheckErr error

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requestedPaths = append(requestedPaths, r.URL.Path)
		mu.Unlock()

		// Prove TMDB HTTP I/O executes strictly outside any active SQLite write tx (MaxOpenConns=1).
		if dbRef != nil {
			txCtx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			tx, err := dbRef.BeginTx(txCtx, nil)
			cancel()
			if err != nil {
				mu.Lock()
				txCheckErr = err
				mu.Unlock()
			} else {
				_ = tx.Rollback()
			}
		}

		switch r.URL.Path {
		case fmt.Sprintf("/movie/%d", movieTMDB):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":    movieTMDB,
				"title": "Dune",
				"credits": map[string]any{
					"crew": []map[string]any{
						{"name": "Denis Villeneuve", "job": "Director", "department": "Directing"},
						{"name": "Jon Spaihts", "job": "Screenplay", "department": "Writing"},
						{"name": "Hans Zimmer", "job": "Original Music Composer", "department": "Sound"},
					},
					"cast": []map[string]any{
						{"name": "Timothée Chalamet", "character": "Paul Atreides"},
					},
				},
			})
		case fmt.Sprintf("/tv/%d", seriesTMDB):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":         seriesTMDB,
				"name":       "Breaking Bad",
				"status":     "Ended",
				"created_by": []map[string]any{{"name": "Vince Gilligan"}},
				"credits": map[string]any{
					"crew": []map[string]any{
						{"name": "Vince Gilligan", "job": "Writer", "department": "Writing"},
						{"name": "Peter Gould", "job": "Writer", "department": "Writing"},
						{"name": "Dave Porter", "job": "Original Music Composer", "department": "Sound"},
					},
					"cast": []map[string]any{
						{"name": "Bryan Cranston", "character": "Walter White"},
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	client := matching.NewTMDBClient("test-key")
	client.SetBaseURL(server.URL)

	svc, db, titleRepo, _ := newBackgroundServiceWithTMDB(t, client)
	episodeRepo := repository.NewEpisodeRepository(db)
	svc.SetAPILimiter(service.NewAPILimiter(1000, 100))
	dbRef = db

	inv := &bgCreditsInvalidator{}
	database.SetInvalidator(inv)
	defer database.SetInvalidator(nil)

	rating := 9
	oldCredits := `[{"name":"Denis Villeneuve","role":"Director"}]`
	movieID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2021,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &movieTMDB,
		MyRating:    &rating,
		Credits:     &oldCredits,
	}, []model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}})

	seriesID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2008,
		Status:      model.TitleStatusDropped,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &seriesTMDB,
	}, []model.TitleName{{Name: "Breaking Bad", Language: "en", IsPrimary: true}})

	s1 := testutil.GetOrCreateSeason(t, db, seriesID, 1)
	testutil.UpdateSeasonTotalEpisodes(t, db, s1.ID, 2)
	ep1 := testutil.SeedEpisode(t, db, s1.ID, 1, "2008-01-20", true)
	_ = testutil.SeedEpisode(t, db, s1.ID, 2, "2008-01-27", false)
	testutil.CreateWatchEvent(t, db, &model.WatchEvent{
		TitleID:   seriesID,
		EpisodeID: &ep1.ID,
		Source:    model.WatchEventSourceManual,
	})

	// Pin older timestamps to assert CatchUpExtendedCredits does not bump updated_at or last_refreshed_at.
	_, err := db.Exec(`UPDATE titles SET updated_at = '2021-01-01 00:00:00', last_refreshed_at = '2022-01-01 00:00:00' WHERE id IN (?, ?)`, movieID, seriesID)
	require.NoError(t, err)

	inv.mu.Lock()
	inv.tags = nil
	inv.mu.Unlock()

	updated := svc.CatchUpExtendedCredits(ctx)
	assert.Equal(t, 2, updated)
	require.NoError(t, txCheckErr, "TMDB HTTP call must not run inside an open SQLite write transaction")
	assert.ElementsMatch(t, []string{
		fmt.Sprintf("/movie/%d", movieTMDB),
		fmt.Sprintf("/tv/%d", seriesTMDB),
	}, requestedPaths)

	gotMovie, err := titleRepo.GetByID(movieID)
	require.NoError(t, err)
	require.NotNil(t, gotMovie.Credits)
	assert.Contains(t, *gotMovie.Credits, `"name":"Jon Spaihts","role":"Writer"`)
	assert.Contains(t, *gotMovie.Credits, `"name":"Hans Zimmer","role":"Composer"`)
	assert.NotNil(t, gotMovie.CreditsRefreshedAt)
	assert.Equal(t, model.TitleStatusCompleted, gotMovie.Status)
	require.NotNil(t, gotMovie.MyRating)
	assert.Equal(t, 9, *gotMovie.MyRating)
	assert.Equal(t, "2021-01-01 00:00:00", gotMovie.UpdatedAt.UTC().Format("2006-01-02 15:04:05"))
	require.NotNil(t, gotMovie.LastRefreshedAt)
	assert.Equal(t, "2022-01-01 00:00:00", gotMovie.LastRefreshedAt.UTC().Format("2006-01-02 15:04:05"))

	gotSeries, err := titleRepo.GetByID(seriesID)
	require.NoError(t, err)
	require.NotNil(t, gotSeries.Credits)
	assert.Contains(t, *gotSeries.Credits, `"name":"Vince Gilligan","role":"Writer"`)
	assert.Contains(t, *gotSeries.Credits, `"name":"Peter Gould","role":"Writer"`)
	assert.Contains(t, *gotSeries.Credits, `"name":"Dave Porter","role":"Composer"`)
	assert.Contains(t, *gotSeries.Credits, `"name":"Bryan Cranston","role":"Walter White"`)
	assert.NotNil(t, gotSeries.CreditsRefreshedAt)
	assert.Equal(t, model.TitleStatusDropped, gotSeries.Status)
	assert.Equal(t, "2021-01-01 00:00:00", gotSeries.UpdatedAt.UTC().Format("2006-01-02 15:04:05"))

	eps, err := episodeRepo.GetBySeasonID(s1.ID)
	require.NoError(t, err)
	require.Len(t, eps, 2)
	assert.True(t, eps[0].Watched)
	assert.False(t, eps[1].Watched)

	var watchEvents int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM watch_events WHERE title_id = ?`, seriesID).Scan(&watchEvents))
	assert.Equal(t, 1, watchEvents)

	inv.mu.Lock()
	require.Len(t, inv.tags, 2)
	for _, tags := range inv.tags {
		assert.ElementsMatch(t, []string{database.TagTitles, database.TagStats, database.TagCalendar}, tags)
	}
	inv.mu.Unlock()

	// Second pass must be a complete no-op with zero TMDB requests.
	mu.Lock()
	requestedPaths = nil
	mu.Unlock()
	assert.Equal(t, 0, svc.CatchUpExtendedCredits(ctx))
	mu.Lock()
	assert.Empty(t, requestedPaths)
	mu.Unlock()
}

func TestBackgroundService_CatchUpExtendedCredits_IdempotentOnEmptyCrewAnd404(t *testing.T) {
	ctx := context.Background()
	emptyCrewTMDB := int64(3001)
	notFoundTMDB := int64(3002)
	alreadyHasWriterTMDB := int64(3003)
	alreadyRefreshedTMDB := int64(3004)

	var mu sync.Mutex
	var requested []string

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requested = append(requested, r.URL.Path)
		mu.Unlock()

		switch r.URL.Path {
		case fmt.Sprintf("/movie/%d", emptyCrewTMDB):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":    emptyCrewTMDB,
				"title": "Silent Film",
				"credits": map[string]any{
					"crew": []map[string]any{
						{"name": "Silent Director", "job": "Director", "department": "Directing"},
					},
					"cast": []map[string]any{
						{"name": "Silent Actor", "character": "Hero"},
					},
				},
			})
		case fmt.Sprintf("/movie/%d", notFoundTMDB):
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"status_message":"Not Found"}`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	})

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	client := matching.NewTMDBClient("test-key")
	client.SetBaseURL(server.URL)

	svc, db, titleRepo, _ := newBackgroundServiceWithTMDB(t, client)
	svc.SetAPILimiter(service.NewAPILimiter(1000, 100))

	idEmptyCrew := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        1927,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &emptyCrewTMDB,
	}, []model.TitleName{{Name: "Silent Film", Language: "en", IsPrimary: true}})

	oldDirCredits := `[{"name":"Old Director","role":"Director"}]`
	idNotFound := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2000,
		Status:      model.TitleStatusDropped,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &notFoundTMDB,
		Credits:     &oldDirCredits,
	}, []model.TitleName{{Name: "Deleted TMDB", Language: "en", IsPrimary: true}})

	writerCredits := `[{"name":"Existing Writer","role":"Writer"}]`
	_ = testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2022,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &alreadyHasWriterTMDB,
		Credits:     &writerCredits,
	}, []model.TitleName{{Name: "Has Writer", Language: "en", IsPrimary: true}})

	idAlreadyRefreshed := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2022,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &alreadyRefreshedTMDB,
	}, []model.TitleName{{Name: "Already Refreshed", Language: "en", IsPrimary: true}})
	ts := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	testutil.UpdateTitle(t, db, idAlreadyRefreshed, repository.TitleUpdate{CreditsRefreshedAt: &ts})

	updated := svc.CatchUpExtendedCredits(ctx)
	assert.Equal(t, 1, updated)
	assert.ElementsMatch(t, []string{
		fmt.Sprintf("/movie/%d", emptyCrewTMDB),
		fmt.Sprintf("/movie/%d", notFoundTMDB),
	}, requested)

	gotEmpty, err := titleRepo.GetByID(idEmptyCrew)
	require.NoError(t, err)
	assert.NotNil(t, gotEmpty.CreditsRefreshedAt)
	require.NotNil(t, gotEmpty.Credits)
	assert.Contains(t, *gotEmpty.Credits, "Silent Director")

	got404, err := titleRepo.GetByID(idNotFound)
	require.NoError(t, err)
	assert.NotNil(t, got404.CreditsRefreshedAt)
	require.NotNil(t, got404.Credits)
	assert.Equal(t, oldDirCredits, *got404.Credits, "404 must preserve existing credits while stamping credits_refreshed_at")

	// Second pass must skip both empty-crew and 404 titles without making any TMDB calls.
	mu.Lock()
	requested = nil
	mu.Unlock()
	assert.Equal(t, 0, svc.CatchUpExtendedCredits(ctx))
	mu.Lock()
	assert.Empty(t, requested)
	mu.Unlock()
}

func TestBackgroundService_CatchUpExtendedCredits_BatchCap(t *testing.T) {
	ctx := context.Background()
	var reqCount atomic.Int32

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		reqCount.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":    1,
			"title": "Movie",
			"credits": map[string]any{
				"crew": []map[string]any{
					{"name": "Writer Name", "job": "Writer", "department": "Writing"},
				},
			},
		})
	})

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	client := matching.NewTMDBClient("test-key")
	client.SetBaseURL(server.URL)

	svc, db, _, _ := newBackgroundServiceWithTMDB(t, client)
	svc.SetAPILimiter(service.NewAPILimiter(1000, 100))

	const total = 30
	for i := 1; i <= total; i++ {
		tmdbID := int64(4000 + i)
		testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2020,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &tmdbID,
		}, []model.TitleName{{Name: fmt.Sprintf("Movie %d", i), Language: "en", IsPrimary: true}})
	}

	pass1 := svc.CatchUpExtendedCredits(ctx)
	assert.Equal(t, service.DefaultCreditsCatchUpBatchSize, pass1)
	assert.Equal(t, int32(service.DefaultCreditsCatchUpBatchSize), reqCount.Load())

	pass2 := svc.CatchUpExtendedCredits(ctx)
	assert.Equal(t, total-service.DefaultCreditsCatchUpBatchSize, pass2)
	assert.Equal(t, int32(total), reqCount.Load())

	pass3 := svc.CatchUpExtendedCredits(ctx)
	assert.Equal(t, 0, pass3)
	assert.Equal(t, int32(total), reqCount.Load())
}

func TestBackgroundService_CatchUpExtendedCredits_ErrorHandling(t *testing.T) {
	ctx := context.Background()

	t.Run("retryable 500 leaves credits_refreshed_at nil and retries next pass", func(t *testing.T) {
		tmdbFailThenOK := int64(6001)
		tmdbOK := int64(6002)
		var firstTitleCalls atomic.Int32

		mux := http.NewServeMux()
		mux.HandleFunc(fmt.Sprintf("/movie/%d", tmdbFailThenOK), func(w http.ResponseWriter, _ *http.Request) {
			if firstTitleCalls.Add(1) == 1 {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": tmdbFailThenOK,
				"credits": map[string]any{
					"crew": []map[string]any{{"name": "Recovered Writer", "job": "Writer", "department": "Writing"}},
				},
			})
		})
		mux.HandleFunc(fmt.Sprintf("/movie/%d", tmdbOK), func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": tmdbOK,
				"credits": map[string]any{
					"crew": []map[string]any{{"name": "Healthy Composer", "job": "Composer", "department": "Sound"}},
				},
			})
		})
		server := httptest.NewServer(mux)
		t.Cleanup(server.Close)

		client := matching.NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)

		svc, db, titleRepo, _ := newBackgroundServiceWithTMDB(t, client)
		svc.SetAPILimiter(service.NewAPILimiter(1000, 100))

		idFail := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2020,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &tmdbFailThenOK,
		}, []model.TitleName{{Name: "Fail Once", Language: "en", IsPrimary: true}})
		idOK := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2020,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &tmdbOK,
		}, []model.TitleName{{Name: "Healthy", Language: "en", IsPrimary: true}})

		assert.Equal(t, 1, svc.CatchUpExtendedCredits(ctx))

		gotFail, err := titleRepo.GetByID(idFail)
		require.NoError(t, err)
		assert.Nil(t, gotFail.CreditsRefreshedAt, "500 error must leave credits_refreshed_at untouched")

		gotOK, err := titleRepo.GetByID(idOK)
		require.NoError(t, err)
		assert.NotNil(t, gotOK.CreditsRefreshedAt)

		// Second pass retries only idFail and succeeds.
		assert.Equal(t, 1, svc.CatchUpExtendedCredits(ctx))
		gotFail2, err := titleRepo.GetByID(idFail)
		require.NoError(t, err)
		assert.NotNil(t, gotFail2.CreditsRefreshedAt)
		require.NotNil(t, gotFail2.Credits)
		assert.Contains(t, *gotFail2.Credits, "Recovered Writer")
	})

	t.Run("rate limit 429 stops batch immediately without stamping remaining", func(t *testing.T) {
		tmdb1 := int64(7001)
		tmdb2 := int64(7002)
		tmdb3 := int64(7003)

		var thirdCalled atomic.Bool
		mux := http.NewServeMux()
		mux.HandleFunc(fmt.Sprintf("/movie/%d", tmdb1), func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": tmdb1,
				"credits": map[string]any{
					"crew": []map[string]any{{"name": "Writer 1", "job": "Writer", "department": "Writing"}},
				},
			})
		})
		mux.HandleFunc(fmt.Sprintf("/movie/%d", tmdb2), func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusTooManyRequests)
		})
		mux.HandleFunc(fmt.Sprintf("/movie/%d", tmdb3), func(w http.ResponseWriter, _ *http.Request) {
			thirdCalled.Store(true)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": tmdb3})
		})
		server := httptest.NewServer(mux)
		t.Cleanup(server.Close)

		client := matching.NewTMDBClient("test-key")
		client.SetBaseURL(server.URL)

		svc, db, titleRepo, _ := newBackgroundServiceWithTMDB(t, client)
		svc.SetAPILimiter(service.NewAPILimiter(1000, 100))

		id1 := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2020, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, TMDBID: &tmdb1}, []model.TitleName{{Name: "T1", Language: "en", IsPrimary: true}})
		id2 := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2020, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, TMDBID: &tmdb2}, []model.TitleName{{Name: "T2", Language: "en", IsPrimary: true}})
		id3 := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2020, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, TMDBID: &tmdb3}, []model.TitleName{{Name: "T3", Language: "en", IsPrimary: true}})

		updated := svc.CatchUpExtendedCredits(ctx)
		assert.Equal(t, 1, updated)
		assert.False(t, thirdCalled.Load(), "429 must halt the batch before requesting title 3")

		got1, _ := titleRepo.GetByID(id1)
		got2, _ := titleRepo.GetByID(id2)
		got3, _ := titleRepo.GetByID(id3)
		assert.NotNil(t, got1.CreditsRefreshedAt)
		assert.Nil(t, got2.CreditsRefreshedAt)
		assert.Nil(t, got3.CreditsRefreshedAt)
	})

	t.Run("non-404 auth error 401 leaves credits_refreshed_at nil", func(t *testing.T) {
		tmdbAuthErr := int64(8001)
		mux := http.NewServeMux()
		mux.HandleFunc(fmt.Sprintf("/movie/%d", tmdbAuthErr), func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		})
		server := httptest.NewServer(mux)
		t.Cleanup(server.Close)

		client := matching.NewTMDBClient("bad-key")
		client.SetBaseURL(server.URL)

		svc, db, titleRepo, _ := newBackgroundServiceWithTMDB(t, client)
		svc.SetAPILimiter(service.NewAPILimiter(1000, 100))

		id := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2020, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, TMDBID: &tmdbAuthErr}, []model.TitleName{{Name: "Unauthorized", Language: "en", IsPrimary: true}})

		assert.Equal(t, 0, svc.CatchUpExtendedCredits(ctx))
		got, err := titleRepo.GetByID(id)
		require.NoError(t, err)
		assert.Nil(t, got.CreditsRefreshedAt)
	})
}

func TestBackgroundService_CatchUpExtendedCredits_ContextCancellationAndRateLimit(t *testing.T) {
	var calls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": 1,
			"credits": map[string]any{
				"crew": []map[string]any{{"name": "Writer", "job": "Writer", "department": "Writing"}},
			},
		})
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	client := matching.NewTMDBClient("test-key")
	client.SetBaseURL(server.URL)

	// Keep default 2 rps / burst 1 limiter to exercise rate limiting & cancellation wait.
	svc, db, _, _ := newBackgroundServiceWithTMDB(t, client)

	for i := 1; i <= 10; i++ {
		tmdbID := int64(9000 + i)
		testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2020,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &tmdbID,
		}, []model.TitleName{{Name: fmt.Sprintf("Movie %d", i), Language: "en", IsPrimary: true}})
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	updated := svc.CatchUpExtendedCredits(ctx)
	elapsed := time.Since(start)

	assert.Less(t, elapsed, time.Second, "catch-up must stop promptly on context cancellation")
	assert.Less(t, updated, 10)
	assert.Less(t, int(calls.Load()), 10)
}

func TestBackgroundService_EpisodeLocalizationRespectsMetadataLanguage(t *testing.T) {
	tmdbID := int64(420000)
	tvdbID := int64(420001)

	tmdbMux := http.NewServeMux()
	tmdbMux.HandleFunc(fmt.Sprintf("/tv/%d", tmdbID), func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":                tmdbID,
			"name":              "Sanctuary",
			"number_of_seasons": 1,
			"seasons":           []map[string]any{{"season_number": 1, "episode_count": 1}},
		})
	})
	tmdbMux.HandleFunc(fmt.Sprintf("/tv/%d/translations", tmdbID), func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"translations": []any{}})
	})
	tmdbServer := httptest.NewServer(tmdbMux)
	t.Cleanup(tmdbServer.Close)
	tmdbClient := matching.NewTMDBClient("test-key")
	tmdbClient.SetBaseURL(tmdbServer.URL)

	tvdbMux := http.NewServeMux()
	tvdbMux.HandleFunc(fmt.Sprintf("/series/%d/extended", tvdbID), func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{"id": tvdbID, "name": "Sanctuary"},
		})
	})
	tvdbMux.HandleFunc(fmt.Sprintf("/series/%d/episodes/official/fra", tvdbID), func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"episodes": []map[string]any{
					{"id": 1, "seriesId": tvdbID, "name": "Épisode FR", "aired": "2023-05-04", "number": 1, "seasonNumber": 1},
				},
			},
		})
	})
	tvdbMux.HandleFunc(fmt.Sprintf("/series/%d/episodes/official/eng", tvdbID), func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"episodes": []map[string]any{
					{"id": 1, "seriesId": tvdbID, "name": "Episode EN", "aired": "2023-05-04", "number": 1, "seasonNumber": 1},
				},
			},
		})
	})
	tvdbServer := httptest.NewServer(tvdbMux)
	t.Cleanup(tvdbServer.Close)
	tvdbClient := matching.NewTVDBClient("test-key")
	tvdbClient.SetBaseURL(tvdbServer.URL)
	tvdbClient.SetTokenForTest("test-token")

	svc, db, titleRepo, _, episodeRepo := setupBackgroundService(t)
	svc.SetTMDB(tmdbClient)
	svc.SetTVDB(tvdbClient)

	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2023,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &tmdbID,
		TVDBID:      &tvdbID,
	}, []model.TitleName{{Name: "Sanctuary", Language: "en", IsPrimary: true}})

	// 1. Default (unset metadata_language) -> French ("fra")
	require.NoError(t, svc.RefreshByID(context.Background(), titleID))
	gotTitle, err := titleRepo.GetByID(titleID)
	require.NoError(t, err)
	require.Len(t, gotTitle.Seasons, 1)
	eps, err := episodeRepo.GetBySeasonID(gotTitle.Seasons[0].ID)
	require.NoError(t, err)
	require.Len(t, eps, 1)
	require.NotNil(t, eps[0].Name)
	assert.Equal(t, "Épisode FR", *eps[0].Name)

	// 2. Configured to "en" -> English ("eng")
	testutil.SetSetting(t, db, repository.SettingKeyMetadataLanguage, "en")
	require.NoError(t, svc.RefreshByID(context.Background(), titleID))
	eps, err = episodeRepo.GetBySeasonID(gotTitle.Seasons[0].ID)
	require.NoError(t, err)
	require.Len(t, eps, 1)
	require.NotNil(t, eps[0].Name)
	assert.Equal(t, "Episode EN", *eps[0].Name)
}

func TestRefreshByID_StampsSeason1AniListID(t *testing.T) {
	tmdbID := int64(209867)
	anilistID := int64(154587)

	tmdbMux := http.NewServeMux()
	tmdbMux.HandleFunc(fmt.Sprintf("/tv/%d", tmdbID), func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":                tmdbID,
			"name":              "Frieren",
			"status":            "Ended",
			"number_of_seasons": 1,
			"seasons":           []map[string]any{{"season_number": 1, "episode_count": 1}},
		})
	})
	tmdbMux.HandleFunc(fmt.Sprintf("/tv/%d/season/1", tmdbID), func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"season_number": 1,
			"episodes": []map[string]any{
				{"episode_number": 1, "name": "The Journey's End", "air_date": "2023-09-29"},
			},
		})
	})
	tmdbMux.HandleFunc(fmt.Sprintf("/tv/%d/translations", tmdbID), func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"translations": []any{}})
	})
	tmdbMux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
	tmdbServer := httptest.NewServer(tmdbMux)
	t.Cleanup(tmdbServer.Close)
	tmdbClient := matching.NewTMDBClient("test-key")
	tmdbClient.SetBaseURL(tmdbServer.URL)

	svc, db, titleRepo, _, _ := setupBackgroundService(t)
	svc.SetTMDB(tmdbClient)

	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Year:        2023,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &tmdbID,
		AniListID:   &anilistID,
	}, []model.TitleName{{Name: "Frieren", Language: "en", IsPrimary: true}})

	require.NoError(t, svc.RefreshByID(context.Background(), titleID))

	got, err := titleRepo.GetByID(titleID)
	require.NoError(t, err)
	require.Len(t, got.Seasons, 1)
	require.NotNil(t, got.Seasons[0].AniListID, "Season 1 must inherit title AniListID when created by TMDB refresh")
	assert.Equal(t, "154587", *got.Seasons[0].AniListID)

	// Boundary: an existing user-confirmed Season 1 AniList mapping must survive subsequent refreshes
	// without getting overwritten or duplicated.
	s1ID := got.Seasons[0].ID
	require.NoError(t, database.WithTxContext(context.Background(), db, func(tx *sql.Tx) error {
		w := repository.NewSeasonExternalIDWriter(tx)
		if err := w.Delete(context.Background(), s1ID, repository.ProviderAniList); err != nil {
			return err
		}
		return w.Add(context.Background(), s1ID, repository.ProviderAniList, "999999")
	}))
	require.NoError(t, svc.RefreshByID(context.Background(), titleID))
	got, err = titleRepo.GetByID(titleID)
	require.NoError(t, err)
	require.NotNil(t, got.Seasons[0].AniListID)
	assert.Equal(t, "999999", *got.Seasons[0].AniListID)
	assert.Len(t, got.Seasons[0].AniListParts, 1)
}

func newTMDBSlicingMock(t *testing.T, tmdbID int64, totalEpisodes int) *matching.TMDBClient {
	t.Helper()
	episodes := make([]map[string]any, totalEpisodes)
	for i := 0; i < totalEpisodes; i++ {
		episodes[i] = map[string]any{
			"episode_number": i + 1,
			"name":           fmt.Sprintf("Ep %d", i+1),
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc(fmt.Sprintf("/tv/%d", tmdbID), func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":                tmdbID,
			"name":              "Multi Season Anime",
			"status":            "Ended",
			"number_of_seasons": 1,
			"seasons":           []map[string]any{{"season_number": 1, "episode_count": totalEpisodes}},
		})
	})
	mux.HandleFunc(fmt.Sprintf("/tv/%d/season/1", tmdbID), func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"season_number": 1,
			"episodes":      episodes,
		})
	})
	mux.HandleFunc(fmt.Sprintf("/tv/%d/translations", tmdbID), func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"translations": []any{}})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	client := matching.NewTMDBClient("test-key")
	client.SetBaseURL(server.URL)
	return client
}

func TestBackgroundService_RefreshTMDB_EpisodeSlicingGuard(t *testing.T) {
	t.Run("shared AniList ID across 3 seasons preserves TMDB per-season counts", func(t *testing.T) {
		tmdbID := int64(269001)
		anilistID := int64(269)
		svc, db, titleRepo, _, episodeRepo := setupBackgroundService(t)
		svc.SetTMDB(newTMDBSlicingMock(t, tmdbID, 63))
		svc.SetAPILimiter(service.NewAPILimiter(1000, 100))

		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			IsAnime:     true,
			Year:        2004,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &tmdbID,
			AniListID:   &anilistID,
		}, []model.TitleName{{Name: "Long Runner", Language: "en", IsPrimary: true}})

		s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)
		s2 := testutil.GetOrCreateSeason(t, db, titleID, 2)
		s3 := testutil.GetOrCreateSeason(t, db, titleID, 3)
		testutil.UpdateSeasonTotalEpisodes(t, db, s1.ID, 20)
		testutil.UpdateSeasonTotalEpisodes(t, db, s2.ID, 21)
		testutil.UpdateSeasonTotalEpisodes(t, db, s3.ID, 22)
		for _, sid := range []int64{s1.ID, s2.ID, s3.ID} {
			testutil.InsertSeasonExternalID(t, db, sid, repository.ProviderAniList, "269")
			testutil.SetPartEpisodeCount(t, db, sid, repository.ProviderAniList, "269", 366)
		}

		require.NoError(t, svc.RefreshByID(context.Background(), titleID))

		got, err := titleRepo.GetByID(titleID)
		require.NoError(t, err)
		require.Len(t, got.Seasons, 3)

		expected := []struct {
			seasonID  int64
			count     int
			firstName string
			lastName  string
		}{
			{s1.ID, 20, "Ep 1", "Ep 20"},
			{s2.ID, 21, "Ep 21", "Ep 41"},
			{s3.ID, 22, "Ep 42", "Ep 63"},
		}
		for i, exp := range expected {
			require.NotNil(t, got.Seasons[i].TotalEpisodes)
			assert.Equal(t, exp.count, *got.Seasons[i].TotalEpisodes)
			eps, err := episodeRepo.GetBySeasonID(exp.seasonID)
			require.NoError(t, err)
			require.Len(t, eps, exp.count)
			require.NotNil(t, eps[0].Name)
			require.NotNil(t, eps[len(eps)-1].Name)
			assert.Equal(t, exp.firstName, *eps[0].Name)
			assert.Equal(t, exp.lastName, *eps[len(eps)-1].Name)
		}
	})

	t.Run("non-shared AniList ID continues to override epCount", func(t *testing.T) {
		tmdbID := int64(269002)
		svc, db, titleRepo, _, episodeRepo := setupBackgroundService(t)
		svc.SetTMDB(newTMDBSlicingMock(t, tmdbID, 7))
		svc.SetAPILimiter(service.NewAPILimiter(1000, 100))

		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			IsAnime:     true,
			Year:        2020,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &tmdbID,
		}, []model.TitleName{{Name: "Split Series", Language: "en", IsPrimary: true}})

		s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)
		s2 := testutil.GetOrCreateSeason(t, db, titleID, 2)
		testutil.UpdateSeasonTotalEpisodes(t, db, s1.ID, 2)
		testutil.UpdateSeasonTotalEpisodes(t, db, s2.ID, 5)
		testutil.InsertSeasonExternalID(t, db, s1.ID, repository.ProviderAniList, "1001")
		testutil.SetPartEpisodeCount(t, db, s1.ID, repository.ProviderAniList, "1001", 4)
		testutil.InsertSeasonExternalID(t, db, s2.ID, repository.ProviderAniList, "1002")
		testutil.SetPartEpisodeCount(t, db, s2.ID, repository.ProviderAniList, "1002", 3)

		require.NoError(t, svc.RefreshByID(context.Background(), titleID))

		got, err := titleRepo.GetByID(titleID)
		require.NoError(t, err)
		require.Len(t, got.Seasons, 2)
		require.NotNil(t, got.Seasons[0].TotalEpisodes)
		require.NotNil(t, got.Seasons[1].TotalEpisodes)
		assert.Equal(t, 4, *got.Seasons[0].TotalEpisodes)
		assert.Equal(t, 3, *got.Seasons[1].TotalEpisodes)

		eps1, err := episodeRepo.GetBySeasonID(s1.ID)
		require.NoError(t, err)
		require.Len(t, eps1, 4)
		assert.Equal(t, "Ep 4", *eps1[3].Name)

		eps2, err := episodeRepo.GetBySeasonID(s2.ID)
		require.NoError(t, err)
		require.Len(t, eps2, 3)
		assert.Equal(t, "Ep 5", *eps2[0].Name)
		assert.Equal(t, "Ep 7", *eps2[2].Name)
	})

	t.Run("shared ID with nil TotalEpisodes falls back to remaining episodes", func(t *testing.T) {
		tmdbID := int64(269003)
		svc, db, _, _, episodeRepo := setupBackgroundService(t)
		svc.SetTMDB(newTMDBSlicingMock(t, tmdbID, 5))
		svc.SetAPILimiter(service.NewAPILimiter(1000, 100))

		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			IsAnime:     true,
			Year:        2021,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &tmdbID,
		}, []model.TitleName{{Name: "Partial Total Anime", Language: "en", IsPrimary: true}})

		s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)
		s2 := testutil.GetOrCreateSeason(t, db, titleID, 2) // TotalEpisodes left NULL
		testutil.UpdateSeasonTotalEpisodes(t, db, s1.ID, 3)
		testutil.InsertSeasonExternalID(t, db, s1.ID, repository.ProviderAniList, "269")
		testutil.SetPartEpisodeCount(t, db, s1.ID, repository.ProviderAniList, "269", 366)
		testutil.InsertSeasonExternalID(t, db, s2.ID, repository.ProviderAniList, "269")
		testutil.SetPartEpisodeCount(t, db, s2.ID, repository.ProviderAniList, "269", 366)

		require.NoError(t, svc.RefreshByID(context.Background(), titleID))

		eps1, err := episodeRepo.GetBySeasonID(s1.ID)
		require.NoError(t, err)
		require.Len(t, eps1, 3)
		assert.Equal(t, "Ep 3", *eps1[2].Name)

		eps2, err := episodeRepo.GetBySeasonID(s2.ID)
		require.NoError(t, err)
		require.Len(t, eps2, 2)
		assert.Equal(t, "Ep 4", *eps2[0].Name)
		assert.Equal(t, "Ep 5", *eps2[1].Name)
	})

	t.Run("mixed shared and non-shared IDs only guard the shared ID", func(t *testing.T) {
		tmdbID := int64(269004)
		svc, db, _, _, episodeRepo := setupBackgroundService(t)
		svc.SetTMDB(newTMDBSlicingMock(t, tmdbID, 7))
		svc.SetAPILimiter(service.NewAPILimiter(1000, 100))

		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			IsAnime:     true,
			Year:        2022,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &tmdbID,
		}, []model.TitleName{{Name: "Mixed Mapping Anime", Language: "en", IsPrimary: true}})

		s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)
		s2 := testutil.GetOrCreateSeason(t, db, titleID, 2)
		s3 := testutil.GetOrCreateSeason(t, db, titleID, 3)
		testutil.UpdateSeasonTotalEpisodes(t, db, s1.ID, 2)
		testutil.UpdateSeasonTotalEpisodes(t, db, s2.ID, 2)
		testutil.UpdateSeasonTotalEpisodes(t, db, s3.ID, 1)
		testutil.InsertSeasonExternalID(t, db, s1.ID, repository.ProviderAniList, "269")
		testutil.SetPartEpisodeCount(t, db, s1.ID, repository.ProviderAniList, "269", 366)
		testutil.InsertSeasonExternalID(t, db, s2.ID, repository.ProviderAniList, "269")
		testutil.SetPartEpisodeCount(t, db, s2.ID, repository.ProviderAniList, "269", 366)
		testutil.InsertSeasonExternalID(t, db, s3.ID, repository.ProviderAniList, "300")
		testutil.SetPartEpisodeCount(t, db, s3.ID, repository.ProviderAniList, "300", 3)

		require.NoError(t, svc.RefreshByID(context.Background(), titleID))

		eps1, err := episodeRepo.GetBySeasonID(s1.ID)
		require.NoError(t, err)
		require.Len(t, eps1, 2)
		assert.Equal(t, "Ep 1", *eps1[0].Name)

		eps2, err := episodeRepo.GetBySeasonID(s2.ID)
		require.NoError(t, err)
		require.Len(t, eps2, 2)
		assert.Equal(t, "Ep 3", *eps2[0].Name)

		eps3, err := episodeRepo.GetBySeasonID(s3.ID)
		require.NoError(t, err)
		require.Len(t, eps3, 3)
		assert.Equal(t, "Ep 5", *eps3[0].Name)
		assert.Equal(t, "Ep 7", *eps3[2].Name)
	})
}

func TestBackgroundService_RefreshAniList_DeduplicatesSharedExternalID(t *testing.T) {
	t.Run("shared ID across 3 seasons and root AniListID queries each endpoint once and updates all rows", func(t *testing.T) {
		svc, db, titleRepo, _, _ := setupBackgroundService(t)
		svc.SetAPILimiter(service.NewAPILimiter(1000, 100))

		anilistID := int64(269)
		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			IsAnime:     true,
			Year:        2004,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			AniListID:   &anilistID,
		}, []model.TitleName{{Name: "Long Anime", Language: "en", IsPrimary: true}})

		s1 := testutil.InsertSeason(t, db, titleID, 1)
		s2 := testutil.InsertSeason(t, db, titleID, 2)
		s3 := testutil.InsertSeason(t, db, titleID, 3)
		for _, sid := range []int64{s1, s2, s3} {
			testutil.InsertSeasonExternalID(t, db, sid, repository.ProviderAniList, "269")
		}

		score, eps, startDate := 79, 366, "2004-10-05"
		fake := &fakeAniListSeasonScoreClient{
			detailsByID: map[int64]*matching.AniListDetails{
				269: {ID: 269, AverageScore: &score, Episodes: &eps, StartDate: &startDate},
			},
			relationsByID: map[int64][]matching.FranchiseRelationNode{
				269: {
					{ID: 1686, RelationType: "SIDE_STORY", Format: "MOVIE", Title: "Memories of Nobody"},
				},
			},
		}
		svc.SetAniList(fake)

		title, err := titleRepo.GetLiteByID(context.Background(), titleID)
		require.NoError(t, err)
		var result service.RefreshResult
		service.RefreshAniListSeasonScoresForTest(svc, context.Background(), title, &result)
		service.RefreshAniListRelationsForTest(svc, context.Background(), title, &result)

		assert.True(t, result.Refreshed)
		assert.Equal(t, []int64{269}, fake.calls)
		assert.Equal(t, []int64{269}, fake.relationCalls)

		extRepo := repository.NewSeasonExternalIDRepository(db)
		for _, sid := range []int64{s1, s2, s3} {
			parts, err := extRepo.ListParts(context.Background(), sid, repository.ProviderAniList)
			require.NoError(t, err)
			require.Len(t, parts, 1)
			require.NotNil(t, parts[0].Score)
			assert.Equal(t, score, *parts[0].Score)
			require.NotNil(t, parts[0].EpisodeCount)
			assert.Equal(t, eps, *parts[0].EpisodeCount)
			require.NotNil(t, parts[0].StartDate)
			assert.Equal(t, startDate, *parts[0].StartDate)
		}

		got, err := titleRepo.GetByID(titleID)
		require.NoError(t, err)
		require.Len(t, got.Relations, 1)
		assert.Equal(t, int64(1686), got.Relations[0].ExternalID)
		require.NotNil(t, got.Relations[0].SeasonID)
		assert.Equal(t, s1, *got.Relations[0].SeasonID)
	})

	t.Run("RefreshByID deduplicates across 3 shared seasons and root fallback", func(t *testing.T) {
		svc, db, titleRepo, _, _ := setupBackgroundService(t)
		svc.SetAPILimiter(service.NewAPILimiter(1000, 100))

		anilistID := int64(269)
		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			IsAnime:     true,
			Year:        2004,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			AniListID:   &anilistID,
		}, []model.TitleName{{Name: "Long Anime", Language: "en", IsPrimary: true}})

		s1 := testutil.InsertSeason(t, db, titleID, 1)
		s2 := testutil.InsertSeason(t, db, titleID, 2)
		s3 := testutil.InsertSeason(t, db, titleID, 3)
		for _, sid := range []int64{s1, s2, s3} {
			testutil.InsertSeasonExternalID(t, db, sid, repository.ProviderAniList, "269")
		}

		score, eps, startDate := 81, 366, "2004-10-05"
		fake := &fakeAniListSeasonScoreClient{
			detailsByID: map[int64]*matching.AniListDetails{
				269: {ID: 269, AverageScore: &score, Episodes: &eps, StartDate: &startDate},
			},
			relationsByID: map[int64][]matching.FranchiseRelationNode{
				269: {
					{ID: 1686, RelationType: "SIDE_STORY", Format: "MOVIE", Title: "Memories of Nobody"},
				},
			},
		}
		svc.SetAniList(fake)

		require.NoError(t, svc.RefreshByID(context.Background(), titleID))

		// Step 1b (refreshFromAniList, TMDBID==nil) + Step 1d (deduplicated refreshAniListSeasonScores) = 2 calls, not 4.
		assert.Equal(t, []int64{269, 269}, fake.calls)
		// Season loop + root AniListID fallback = 1 call, not 4.
		assert.Equal(t, []int64{269}, fake.relationCalls)

		extRepo := repository.NewSeasonExternalIDRepository(db)
		for _, sid := range []int64{s1, s2, s3} {
			parts, err := extRepo.ListParts(context.Background(), sid, repository.ProviderAniList)
			require.NoError(t, err)
			require.Len(t, parts, 1)
			require.NotNil(t, parts[0].Score)
			assert.Equal(t, score, *parts[0].Score)
		}

		got, err := titleRepo.GetByID(titleID)
		require.NoError(t, err)
		require.Len(t, got.Relations, 1)
		assert.Equal(t, int64(1686), got.Relations[0].ExternalID)
	})

	t.Run("negative-caches errors on shared ID while non-failing IDs still refresh", func(t *testing.T) {
		svc, db, titleRepo, _, _ := setupBackgroundService(t)
		svc.SetAPILimiter(service.NewAPILimiter(1000, 100))

		anilistID := int64(269)
		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			IsAnime:     true,
			Year:        2004,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			AniListID:   &anilistID,
		}, []model.TitleName{{Name: "Mixed Anime", Language: "en", IsPrimary: true}})

		s1 := testutil.InsertSeason(t, db, titleID, 1)
		s2 := testutil.InsertSeason(t, db, titleID, 2)
		s3 := testutil.InsertSeason(t, db, titleID, 3)
		s4 := testutil.InsertSeason(t, db, titleID, 4)
		for _, sid := range []int64{s1, s2, s3} {
			testutil.InsertSeasonExternalID(t, db, sid, repository.ProviderAniList, "269")
		}
		testutil.InsertSeasonExternalID(t, db, s4, repository.ProviderAniList, "300")

		score300, eps300, date300 := 89, 13, "2022-10-11"
		fake := &fakeAniListSeasonScoreClient{
			errByID:    map[int64]error{269: errors.New("anilist 502")},
			relErrByID: map[int64]error{269: errors.New("anilist rel 502")},
			detailsByID: map[int64]*matching.AniListDetails{
				300: {ID: 300, AverageScore: &score300, Episodes: &eps300, StartDate: &date300},
			},
			relationsByID: map[int64][]matching.FranchiseRelationNode{
				300: {
					{ID: 400, RelationType: "SEQUEL", Format: "TV", Title: "Part 2"},
				},
			},
		}
		svc.SetAniList(fake)

		title, err := titleRepo.GetLiteByID(context.Background(), titleID)
		require.NoError(t, err)
		var result service.RefreshResult
		service.RefreshAniListSeasonScoresForTest(svc, context.Background(), title, &result)
		service.RefreshAniListRelationsForTest(svc, context.Background(), title, &result)

		assert.True(t, result.Refreshed)
		assert.Equal(t, []int64{269, 300}, fake.calls)
		assert.Equal(t, []int64{269, 300}, fake.relationCalls)

		for _, sid := range []int64{s1, s2, s3} {
			assert.Nil(t, readPartScore(t, db, sid, "269"))
		}
		got4 := readPartScore(t, db, s4, "300")
		require.NotNil(t, got4)
		assert.Equal(t, score300, *got4)

		got, err := titleRepo.GetByID(titleID)
		require.NoError(t, err)
		require.Len(t, got.Relations, 1)
		assert.Equal(t, int64(400), got.Relations[0].ExternalID)
		require.NotNil(t, got.Relations[0].SeasonID)
		assert.Equal(t, s4, *got.Relations[0].SeasonID)
	})

	t.Run("invalid mapping skips limiter and UpdatePartMeta failure does not abort sibling rows", func(t *testing.T) {
		svc, db, titleRepo, _, _ := setupBackgroundService(t)
		svc.SetAPILimiter(service.NewAPILimiter(0.5, 1))

		titleID := testutil.InsertTitle(t, db, "Boundary Anime", true)
		s1 := testutil.InsertSeason(t, db, titleID, 1)
		s2 := testutil.InsertSeason(t, db, titleID, 2)
		s3 := testutil.InsertSeason(t, db, titleID, 3)
		s4 := testutil.InsertSeason(t, db, titleID, 4)
		testutil.InsertSeasonExternalID(t, db, s1, repository.ProviderAniList, "not-a-number")
		for _, sid := range []int64{s2, s3, s4} {
			testutil.InsertSeasonExternalID(t, db, sid, repository.ProviderAniList, "555")
		}

		_, err := db.Exec(fmt.Sprintf(`
			CREATE TRIGGER fail_s3_part_meta BEFORE UPDATE ON season_external_ids
			WHEN NEW.season_id = %d
			BEGIN
				SELECT RAISE(ABORT, 'injected update error');
			END;`, s3))
		require.NoError(t, err)

		score, eps := 84, 24
		fake := &fakeAniListSeasonScoreClient{
			detailsByID: map[int64]*matching.AniListDetails{
				555: {ID: 555, AverageScore: &score, Episodes: &eps},
			},
		}
		svc.SetAniList(fake)

		title, err := titleRepo.GetLiteByID(context.Background(), titleID)
		require.NoError(t, err)
		var result service.RefreshResult
		start := time.Now()
		service.RefreshAniListSeasonScoresForTest(svc, context.Background(), title, &result)
		elapsed := time.Since(start)

		assert.Less(t, elapsed, time.Second, "invalid mapping must not consume the rate limiter token")
		assert.True(t, result.Refreshed)
		assert.Equal(t, []int64{555}, fake.calls)
		require.NotNil(t, readPartScore(t, db, s2, "555"))
		assert.Equal(t, score, *readPartScore(t, db, s2, "555"))
		assert.Nil(t, readPartScore(t, db, s3, "555"))
		require.NotNil(t, readPartScore(t, db, s4, "555"))
		assert.Equal(t, score, *readPartScore(t, db, s4, "555"))
	})

	t.Run("root AniListID skipped when already returned as relation node", func(t *testing.T) {
		svc, db, titleRepo, _, _ := setupBackgroundService(t)
		svc.SetAPILimiter(service.NewAPILimiter(1000, 100))

		rootID := int64(777)
		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			IsAnime:     true,
			Year:        2023,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			AniListID:   &rootID,
		}, []model.TitleName{{Name: "Root Seen Anime", Language: "en", IsPrimary: true}})

		s1 := testutil.InsertSeason(t, db, titleID, 1)
		testutil.InsertSeasonExternalID(t, db, s1, repository.ProviderAniList, "111")

		fake := &fakeAniListSeasonScoreClient{
			relationsByID: map[int64][]matching.FranchiseRelationNode{
				111: {{ID: 777, RelationType: "SEQUEL", Format: "TV", Title: "Root Season"}},
			},
		}
		svc.SetAniList(fake)

		title, err := titleRepo.GetLiteByID(context.Background(), titleID)
		require.NoError(t, err)
		var result service.RefreshResult
		service.RefreshAniListRelationsForTest(svc, context.Background(), title, &result)

		assert.Equal(t, []int64{111}, fake.relationCalls)
		assert.True(t, result.Refreshed)
	})
}
