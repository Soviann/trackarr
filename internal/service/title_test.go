package service_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Soviann/trackarr/internal/config"
	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/service/matching"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTitleService_CreateFromPlex_DuplicateDetection(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	defer db.Close()

	titleRepo := repository.NewTitleRepository(db)
	taskRepo := repository.NewTaskRepository(db)

	// 1. Pre-existing title (e.g. from Simkl)
	tmdbID := int64(119335)
	existingID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2022,
		Status:      model.TitleStatusCompleted,
		TMDBID:      &tmdbID,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "In the Land of Leadale", Language: "en", IsPrimary: true}})

	// 2. Setup Pipeline mock
	mux := http.NewServeMux()
	mux.HandleFunc("/search/tv", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"id":119335,"name":"In the Land of Leadale","first_air_date":"2022-01-05"}]}`))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	tmdbClient := matching.NewTMDBClient("test")
	tmdbClient.SetBaseURL(server.URL)
	pipeline := matching.NewPipeline(tmdbClient, nil, nil, nil, t.TempDir())

	svc := service.NewTitleService(db, titleRepo, taskRepo, pipeline)

	// 3. Create from Scrobble (matches existing TMDB ID)
	ids := service.ExternalIDs{} // Empty IDs, let pipeline match
	ratingKey := "plex-123"
	tx, err := db.Begin()
	require.NoError(t, err)
	defer tx.Rollback() //nolint:errcheck
	newID, err := svc.CreateFromScrobble(context.Background(), tx, "In the Land of Leadale", 2022, ids, model.TitleTypeSeries, ratingKey, nil, model.TitleStatusWatching)
	require.NoError(t, err)
	require.NoError(t, tx.Commit())

	// Verify it returned the existing ID
	assert.Equal(t, existingID, newID)

	// Verify the existing title was updated with external source key
	title, _ := titleRepo.GetByID(existingID)
	require.NotNil(t, title.ExternalSourceID)
	assert.Equal(t, "plex-123", *title.ExternalSourceID)
}

func TestTitleService_CreateFromScrobble_LocalNameFallback(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	defer db.Close()

	titleRepo := repository.NewTitleRepository(db)
	taskRepo := repository.NewTaskRepository(db)

	// Pre-existing title with English and French names, NO rating key
	existingID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        1994,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{
		{Name: "WildC.A.T.S: Covert Action Teams", Language: "en", IsPrimary: true},
		{Name: "Wild C.A.T.S: le commando galactique", Language: "fr", IsPrimary: false},
	})

	// Pipeline is nil to guarantee no external network/API call is made
	svc := service.NewTitleService(db, titleRepo, taskRepo, nil)

	ratingKey := "jellyfin-uuid-999"
	tx, err := db.Begin()
	require.NoError(t, err)
	defer tx.Rollback() //nolint:errcheck

	matchedID, err := svc.CreateFromScrobble(
		context.Background(),
		tx,
		"Wild C.A.T.S: le commando galactique",
		1994,
		service.ExternalIDs{},
		model.TitleTypeSeries,
		ratingKey,
		nil,
		model.TitleStatusWatching,
	)
	require.NoError(t, err)
	require.NoError(t, tx.Commit())

	// Returned the existing ID matching the French alias
	assert.Equal(t, existingID, matchedID)

	// Existing record has its external source key updated
	title, err := titleRepo.GetByID(existingID)
	require.NoError(t, err)
	require.NotNil(t, title.ExternalSourceID)
	assert.Equal(t, "jellyfin-uuid-999", *title.ExternalSourceID)
}

func TestMerge_OpensOwnTx(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	defer db.Close()

	titleRepo := repository.NewTitleRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	svc := service.NewTitleService(db, titleRepo, taskRepo, nil)

	destID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2020,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusUnconfirmed,
	}, []model.TitleName{{Name: "Dest Title", Language: "en", IsPrimary: true}})

	sourceID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2021,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusUnconfirmed,
	}, []model.TitleName{{Name: "Source Title", Language: "en", IsPrimary: true}})

	err = svc.Merge(context.Background(), db, destID, sourceID, nil)
	require.NoError(t, err)

	// Source title must be deleted after merge.
	_, err = titleRepo.GetByID(sourceID)
	assert.True(t, errors.Is(err, sql.ErrNoRows), "expected sql.ErrNoRows, got: %v", err)
}

func TestMerge_StampsSourceAniListOnDestSeason(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	defer db.Close()

	titleRepo := repository.NewTitleRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	svc := service.NewTitleService(db, titleRepo, taskRepo, nil)

	destID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Year:        2020,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Jujutsu Kaisen", Language: "en", IsPrimary: true}})
	_ = testutil.InsertSeason(t, db, destID, 1)

	srcAniList := int64(145064)
	sourceID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Year:        2023,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		AniListID:   &srcAniList,
	}, []model.TitleName{{Name: "JJK S2", Language: "en", IsPrimary: true}})
	_ = testutil.InsertSeason(t, db, sourceID, 1)

	offset := 1
	require.NoError(t, svc.Merge(context.Background(), db, destID, sourceID, &offset))

	var destS2 int64
	require.NoError(t, db.QueryRow(`SELECT id FROM seasons WHERE title_id = ? AND season_number = 2`, destID).Scan(&destS2))
	got, err := testutil.GetSeasonExternalID(t, db, destS2, "anilist")
	require.NoError(t, err)
	assert.Equal(t, "145064", got)
}

func TestSetExternalIDs_ClearsRoutesAniListAndLocks(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	defer db.Close()

	titleRepo := repository.NewTitleRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	svc := service.NewTitleService(db, titleRepo, taskRepo, nil)

	tmdb, imdb, tvdb, anilist := int64(316694), "tt475306", int64(475306), int64(209219)
	id := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeSeries, IsAnime: true, Year: 2020,
		Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed,
		TMDBID: &tmdb, IMDBID: &imdb, TVDBID: &tvdb, AniListID: &anilist,
	}, []model.TitleName{{Name: "Anime", Language: "en", IsPrimary: true}})
	seasonID := testutil.InsertSeason(t, db, id, 1)

	// Toggle off: clear TVDB, keep TMDB/IMDB, route AniList to the season.
	newAniList := int64(209219)
	require.NoError(t, svc.SetExternalIDs(context.Background(), db, id, service.ExternalIDEdit{
		TMDBID:          &tmdb,
		IMDBID:          &imdb,
		TVDBID:          nil, // emptied → clear
		AniListID:       &newAniList,
		AniListSeasonID: &seasonID,
		AutoFill:        false,
	}))

	got, err := titleRepo.GetByID(id)
	require.NoError(t, err)
	assert.Nil(t, got.TVDBID, "emptied TVDB cleared to NULL")
	require.NotNil(t, got.TMDBID)
	assert.Equal(t, tmdb, *got.TMDBID, "kept TMDB")
	require.NotNil(t, got.MatchSource)
	assert.Equal(t, "manual", *got.MatchSource, "marked manually matched")

	seasonAniList, err := testutil.GetSeasonExternalID(t, db, seasonID, "anilist")
	require.NoError(t, err)
	assert.Equal(t, "209219", seasonAniList, "AniList routed to the season mapping")

	// Toggle off locks every ID so the enrichment refresh can't rewrite them.
	var payloadJSON string
	require.NoError(t, db.QueryRow(
		`SELECT payload FROM task_queue WHERE task_type = 'enrichment' ORDER BY id DESC LIMIT 1`,
	).Scan(&payloadJSON))
	var payload service.EnrichmentPayload
	require.NoError(t, json.Unmarshal([]byte(payloadJSON), &payload))
	assert.True(t, payload.PreserveMatch, "manual edit preserves match state")
	assert.ElementsMatch(t,
		[]string{service.LockTMDB, service.LockIMDB, service.LockTVDB, service.LockAniList},
		payload.LockedIDs, "toggle off locks all IDs")
}

func TestSetExternalIDs_AutoFillLocksOnlyProvided(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	defer db.Close()

	titleRepo := repository.NewTitleRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	svc := service.NewTitleService(db, titleRepo, taskRepo, nil)

	id := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 2014,
		Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Movie", Language: "en", IsPrimary: true}})

	// Toggle on: provide only TMDB; leave the rest empty for back-fill.
	tmdb := int64(550)
	require.NoError(t, svc.SetExternalIDs(context.Background(), db, id, service.ExternalIDEdit{
		TMDBID:   &tmdb,
		AutoFill: true,
	}))

	var payloadJSON string
	require.NoError(t, db.QueryRow(
		`SELECT payload FROM task_queue WHERE task_type = 'enrichment' ORDER BY id DESC LIMIT 1`,
	).Scan(&payloadJSON))
	var payload service.EnrichmentPayload
	require.NoError(t, json.Unmarshal([]byte(payloadJSON), &payload))
	assert.Equal(t, []string{service.LockTMDB}, payload.LockedIDs,
		"auto-fill locks only the provided ID, leaving blanks open for matching")
}

// TestSetExternalIDs_IMDBOnlyAnchorEnqueuesEnrichment guards the share/rematch
// path where the user pastes only an IMDb id and ticks "auto-find the other
// IDs". An IMDb id is a valid enrichment anchor — TMDB's /find/{imdb_id}
// resolves the rest and plexIDStrategy short-circuits before any fuzzy name
// search — so enrichment must run even though no TMDB id was supplied.
// Previously the service bailed whenever TMDB was nil, so auto-find silently
// did nothing.
func TestSetExternalIDs_IMDBOnlyAnchorEnqueuesEnrichment(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	defer db.Close()

	titleRepo := repository.NewTitleRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	svc := service.NewTitleService(db, titleRepo, taskRepo, nil)

	id := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 2025,
		Status: model.TitleStatusPlanToWatch, MatchStatus: model.MatchStatusUnconfirmed,
	}, []model.TitleName{{Name: "Placeholder", Language: "en", IsPrimary: true}})

	imdb := "tt31974288"
	require.NoError(t, svc.SetExternalIDs(context.Background(), db, id, service.ExternalIDEdit{
		IMDBID:   &imdb,
		AutoFill: true,
	}))

	var payloadJSON string
	require.NoError(t, db.QueryRow(
		`SELECT payload FROM task_queue WHERE task_type = 'enrichment' ORDER BY id DESC LIMIT 1`,
	).Scan(&payloadJSON))
	var payload service.EnrichmentPayload
	require.NoError(t, json.Unmarshal([]byte(payloadJSON), &payload))
	assert.Equal(t, "tt31974288", payload.IMDBID,
		"IMDb id carried into the enrichment payload as the anchor")
	assert.Equal(t, []string{service.LockIMDB}, payload.LockedIDs,
		"auto-fill locks only the user-supplied IMDb id, leaving TMDB/TVDB/AniList open for back-fill")
}

func TestSetExternalIDs_SeriesWithoutSeasons_CreatesSeason1AndAttachesAniList(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	defer db.Close()

	titleRepo := repository.NewTitleRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	svc := service.NewTitleService(db, titleRepo, taskRepo, nil)

	tmdb := int64(334591)
	id := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeSeries, Year: 2027,
		TMDBID: &tmdb,
		Status: model.TitleStatusPlanToWatch, MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "SSS-Class Revival Hunter", Language: "en", IsPrimary: true}})

	// Note: No seasons inserted!

	aniListID := int64(216624)
	require.NoError(t, svc.SetExternalIDs(context.Background(), db, id, service.ExternalIDEdit{
		TMDBID:    &tmdb,
		AniListID: &aniListID,
	}))

	// Verify Season 1 was created
	fullTitle, err := titleRepo.GetByID(id)
	require.NoError(t, err)
	require.Len(t, fullTitle.Seasons, 1, "Season 1 should be created when attaching AniList to series without seasons")
	assert.Equal(t, 1, fullTitle.Seasons[0].SeasonNumber)
	require.NotNil(t, fullTitle.AniListID)
	assert.Equal(t, aniListID, *fullTitle.AniListID)
	assert.True(t, fullTitle.IsAnime)

	// Verify season_external_ids has AniList mapping
	gotPart, err := testutil.GetSeasonExternalID(t, db, fullTitle.Seasons[0].ID, "anilist")
	require.NoError(t, err)
	assert.Equal(t, "216624", gotPart)

	// Verify AniList push task enqueued
	var taskCount int
	require.NoError(t, db.QueryRow(
		`SELECT COUNT(*) FROM task_queue WHERE task_type = 'anilist_push_season'`,
	).Scan(&taskCount))
	assert.Equal(t, 1, taskCount)
}

func TestMerge_ReSearchesAniListWhenSourceLacksID(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	defer db.Close()

	// Fake AniList endpoint returning a canned top result.
	alServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"Page": map[string]any{
					"media": []any{
						map[string]any{
							"id": 123,
							"title": map[string]string{
								"romaji":  "Sequel",
								"english": "Sequel",
							},
							"format":     "TV",
							"seasonYear": 2023,
						},
					},
				},
			},
		})
	}))
	defer alServer.Close()

	alClient := matching.NewAniListClientWithURL(alServer.URL)
	pipeline := matching.NewPipeline(nil, alClient, nil, nil, t.TempDir())

	titleRepo := repository.NewTitleRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	svc := service.NewTitleService(db, titleRepo, taskRepo, pipeline)

	destID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Year:        2020,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Parent", Language: "en", IsPrimary: true}})
	_ = testutil.InsertSeason(t, db, destID, 1)

	// Source has no AniList ID — service must re-query AniList.
	sourceID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Year:        2023,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Sequel", Language: "en", IsPrimary: true}})
	_ = testutil.InsertSeason(t, db, sourceID, 1)

	offset := 1
	require.NoError(t, svc.Merge(context.Background(), db, destID, sourceID, &offset))

	var destS2 int64
	require.NoError(t, db.QueryRow(`SELECT id FROM seasons WHERE title_id = ? AND season_number = 2`, destID).Scan(&destS2))
	got, err := testutil.GetSeasonExternalID(t, db, destS2, "anilist")
	require.NoError(t, err)
	assert.Equal(t, "123", got)

	destTitle, err := titleRepo.GetByID(destID)
	require.NoError(t, err)
	require.NotNil(t, destTitle.AniListID)
	assert.Equal(t, int64(123), *destTitle.AniListID, "anilist_id backfilled on destination title row")
}

func TestMerge_CancelledContext(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	defer db.Close()

	titleRepo := repository.NewTitleRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	svc := service.NewTitleService(db, titleRepo, taskRepo, nil)

	sourceID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2021,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusUnconfirmed,
	}, []model.TitleName{{Name: "Source Title", Language: "en", IsPrimary: true}})

	destID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2020,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusUnconfirmed,
	}, []model.TitleName{{Name: "Dest Title", Language: "en", IsPrimary: true}})

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel before calling Merge

	err = svc.Merge(ctx, db, destID, sourceID, nil)
	assert.Error(t, err)

	// Source title must still exist — merge was aborted.
	src, getErr := titleRepo.GetByID(sourceID)
	require.NoError(t, getErr)
	assert.Equal(t, sourceID, src.ID)
}

func TestMerge_ReconcilesLastWatchedAt(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	defer db.Close()

	titleRepo := repository.NewTitleRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	svc := service.NewTitleService(db, titleRepo, taskRepo, nil)

	destID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2020,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Dest Title", Language: "en", IsPrimary: true}})

	sourceID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2021,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Source Title", Language: "en", IsPrimary: true}})

	// Insert watch event for source
	_, err = db.Exec(`INSERT INTO watch_events (title_id, source, created_at) VALUES (?, 'jellyfin', '2026-07-26 21:28:44')`, sourceID)
	require.NoError(t, err)

	require.NoError(t, svc.Merge(context.Background(), db, destID, sourceID, nil))

	dest, err := titleRepo.GetByID(destID)
	require.NoError(t, err)
	require.NotNil(t, dest.LastWatchedAt, "last_watched_at must be updated from moved watch_events")
	assert.Equal(t, "2026-07-26 21:28:44", dest.LastWatchedAt.Format("2006-01-02 15:04:05"))
}

func TestMerge_PreservesSourceAniListIDOnMovedSeason(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	defer db.Close()

	titleRepo := repository.NewTitleRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	svc := service.NewTitleService(db, titleRepo, taskRepo, nil)

	destAniList := int64(100000)
	destID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Year:        2024,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		AniListID:   &destAniList,
	}, []model.TitleName{{Name: "Witch Hat Atelier", Language: "en", IsPrimary: true}})
	destS1 := testutil.InsertSeason(t, db, destID, 1)

	sourceAniList := int64(185123)
	sourceID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Year:        2025,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		AniListID:   &sourceAniList,
	}, []model.TitleName{{Name: "Witch Hat Atelier Season 2", Language: "en", IsPrimary: true}})
	sourceS1 := testutil.InsertSeason(t, db, sourceID, 1)
	_ = sourceS1

	offset := 1
	require.NoError(t, svc.Merge(context.Background(), db, destID, sourceID, &offset))

	// Verify Season 1 retains destAniList (100000)
	s1AniList, err := testutil.GetSeasonExternalID(t, db, destS1, "anilist")
	require.NoError(t, err)
	assert.Equal(t, "100000", s1AniList, "Season 1 must retain dest AniList ID")

	// Verify Season 2 receives sourceAniList (185123)
	var destS2 int64
	require.NoError(t, db.QueryRow(`SELECT id FROM seasons WHERE title_id = ? AND season_number = 2`, destID).Scan(&destS2))
	s2AniList, err := testutil.GetSeasonExternalID(t, db, destS2, "anilist")
	require.NoError(t, err)
	assert.Equal(t, "185123", s2AniList, "Season 2 must receive source AniList ID")
}

func TestTitleService_Rematch_ClearsCoverURL(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	defer db.Close()

	titleRepo := repository.NewTitleRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	svc := service.NewTitleService(db, titleRepo, taskRepo, nil)

	cover := "old_cover.jpg"
	staleTVDB := int64(12345)
	staleIMDB := "tt1111111"
	radarrID := int64(55)
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		CoverURL:    &cover,
		TVDBID:      &staleTVDB,
		IMDBID:      &staleIMDB,
		RadarrID:    &radarrID,
	}, []model.TitleName{{Name: "Test Movie", Language: "en", IsPrimary: true}})

	newTMDB := int64(88879)
	err = svc.Rematch(context.Background(), db, titleID, nil, &newTMDB, nil, nil, nil, false)
	require.NoError(t, err)

	got, err := titleRepo.GetByID(titleID)
	require.NoError(t, err)
	assert.Nil(t, got.CoverURL, "CoverURL must be cleared on rematch")
	assert.Equal(t, int64(88879), *got.TMDBID)
	assert.Nil(t, got.TVDBID, "stale TVDBID must be cleared when rematching with new TMDBID")
	assert.Nil(t, got.IMDBID, "stale IMDBID must be cleared when rematching with new TMDBID")
	assert.Nil(t, got.RadarrID, "radarr_id must be unlinked on rematch")
	assert.Equal(t, model.TitleTypeMovie, got.Type)

	// Verify enrichment payload had TVDBID: 0
	tasks, err := taskRepo.ListPending()
	require.NoError(t, err)
	require.NotEmpty(t, tasks)
	var payload service.EnrichmentPayload
	err = json.Unmarshal([]byte(tasks[0].Payload), &payload)
	require.NoError(t, err)
	assert.Equal(t, int64(0), payload.TVDBID, "enrichment payload must carry 0 for TVDBID on TMDB rematch")

	// Test rematch with title type update (e.g. movie -> series)
	newType := model.TitleTypeSeries
	err = svc.Rematch(context.Background(), db, titleID, nil, &newTMDB, nil, nil, &newType, false)
	require.NoError(t, err)

	got, err = titleRepo.GetByID(titleID)
	require.NoError(t, err)
	assert.Equal(t, model.TitleTypeSeries, got.Type)
}

func TestTitleService_Rematch_DeleteFromArr(t *testing.T) {
	var deletedFromSonarr bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v3/series/99") {
			deletedFromSonarr = true
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))
	defer ts.Close()

	db := testutil.NewTestDB(t)
	defer db.Close()
	titleRepo := repository.NewTitleRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	settingsRepo := repository.NewSettingRepository(db)

	cfg := &config.Config{
		SonarrURL:    ts.URL,
		SonarrAPIKey: "sonarr-key",
	}
	arrSvc := service.NewArrService(cfg, settingsRepo, titleRepo, db)

	svc := service.NewTitleService(db, titleRepo, taskRepo, nil)
	svc.SetArrService(arrSvc)

	sonarrID := int64(99)
	tvdbID := int64(375674)
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed,
		SonarrID:    &sonarrID,
		TVDBID:      &tvdbID,
	}, []model.TitleName{{Name: "Show", Language: "en", IsPrimary: true}})

	newTMDB := int64(298754)
	err := svc.Rematch(context.Background(), db, titleID, nil, &newTMDB, nil, nil, nil, true)
	require.NoError(t, err)

	assert.True(t, deletedFromSonarr, "must have called Sonarr DELETE when deleteFromArr is true")

	after, err := titleRepo.GetByID(titleID)
	require.NoError(t, err)
	assert.Nil(t, after.SonarrID, "sonarr_id must be cleared")
	assert.Nil(t, after.TVDBID, "stale tvdb_id must be cleared")
}

func TestTitleService_SetExternalIDs_UnlinksArr(t *testing.T) {
	db := testutil.NewTestDB(t)
	defer db.Close()
	titleRepo := repository.NewTitleRepository(db)
	taskRepo := repository.NewTaskRepository(db)

	svc := service.NewTitleService(db, titleRepo, taskRepo, nil)

	sonarrID := int64(99)
	oldTVDB := int64(111)
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed,
		SonarrID:    &sonarrID,
		TVDBID:      &oldTVDB,
	}, []model.TitleName{{Name: "Show", Language: "en", IsPrimary: true}})

	newTVDB := int64(222)
	err := svc.SetExternalIDs(context.Background(), db, titleID, service.ExternalIDEdit{
		TVDBID: &newTVDB,
	})
	require.NoError(t, err)

	after, err := titleRepo.GetByID(titleID)
	require.NoError(t, err)
	assert.Nil(t, after.SonarrID, "sonarr_id must be unlinked when TVDB ID changed")
	assert.Equal(t, int64(222), *after.TVDBID)
}

func TestTitleService_BatchCreate_Nominal(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	defer db.Close()

	titleRepo := repository.NewTitleRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	svc := service.NewTitleService(db, titleRepo, taskRepo, nil)

	items := []service.BatchCreateItem{
		{
			Title: "Inception",
			Type:  model.TitleTypeMovie,
			Year:  2010,
			URL:   "https://www.imdb.com/title/tt1375666/",
		},
		{
			Title: "Breaking Bad",
			Type:  model.TitleTypeSeries,
			Year:  2008,
			URL:   "https://www.themoviedb.org/tv/1396",
		},
		{
			Title: "Frieren: Beyond Journey's End",
			URL:   "https://anilist.co/anime/154587",
		},
	}

	res, err := svc.BatchCreate(context.Background(), items)
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.Equal(t, 3, res.Total)
	assert.Equal(t, 3, res.Created)
	assert.Equal(t, 0, res.Existing)
	assert.Equal(t, 0, res.Failed)
	require.Len(t, res.Items, 3)

	for i, it := range res.Items {
		assert.Equal(t, i, it.Index)
		assert.Equal(t, "created", it.Status)
		require.NotNil(t, it.TitleID)
		assert.NotEmpty(t, it.Title)

		// Verify record exists in DB
		rec, err := titleRepo.GetByID(*it.TitleID)
		require.NoError(t, err)
		assert.Equal(t, it.Title, rec.PrimaryName())
	}

	// Verify URL extraction results
	t1, err := titleRepo.GetByID(*res.Items[0].TitleID)
	require.NoError(t, err)
	require.NotNil(t, t1.IMDBID)
	assert.Equal(t, "tt1375666", *t1.IMDBID)

	t2, err := titleRepo.GetByID(*res.Items[1].TitleID)
	require.NoError(t, err)
	require.NotNil(t, t2.TMDBID)
	assert.Equal(t, int64(1396), *t2.TMDBID)
	assert.Equal(t, model.TitleTypeSeries, t2.Type)

	t3, err := titleRepo.GetByID(*res.Items[2].TitleID)
	require.NoError(t, err)
	require.NotNil(t, t3.AniListID)
	assert.Equal(t, int64(154587), *t3.AniListID)
	assert.True(t, t3.IsAnime)

	// Verify tasks enqueued in task queue
	tasks := testutil.FetchDueTasks(t, db, 10)
	assert.Len(t, tasks, 3)
}

func TestTitleService_BatchCreate_Duplicates(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	defer db.Close()

	titleRepo := repository.NewTitleRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	svc := service.NewTitleService(db, titleRepo, taskRepo, nil)

	// Pre-create a title in DB
	tmdbID := int64(550)
	existingID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        1999,
		Status:      model.TitleStatusCompleted,
		TMDBID:      &tmdbID,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Fight Club", Language: "en", IsPrimary: true}})

	// Batch has:
	// 1. Duplicate of pre-existing title via TMDB URL
	// 2. New title
	// 3. Duplicate of item 2 within the same batch
	items := []service.BatchCreateItem{
		{
			Title: "Fight Club",
			URL:   "https://www.themoviedb.org/movie/550",
		},
		{
			Title: "The Matrix",
			Type:  model.TitleTypeMovie,
			Year:  1999,
		},
		{
			Title: "The Matrix",
			Type:  model.TitleTypeMovie,
			Year:  1999,
		},
	}

	res, err := svc.BatchCreate(context.Background(), items)
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.Equal(t, 3, res.Total)
	assert.Equal(t, 1, res.Created)
	assert.Equal(t, 2, res.Existing)
	assert.Equal(t, 0, res.Failed)

	assert.Equal(t, "existing", res.Items[0].Status)
	assert.Equal(t, existingID, *res.Items[0].TitleID)

	assert.Equal(t, "created", res.Items[1].Status)
	matrixID := *res.Items[1].TitleID

	assert.Equal(t, "existing", res.Items[2].Status)
	assert.Equal(t, matrixID, *res.Items[2].TitleID)
}

func TestTitleService_BatchCreate_BoundariesAndErrors(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	defer db.Close()

	titleRepo := repository.NewTitleRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	svc := service.NewTitleService(db, titleRepo, taskRepo, nil)

	t.Run("empty items rejected", func(t *testing.T) {
		res, err := svc.BatchCreate(context.Background(), []service.BatchCreateItem{})
		require.Error(t, err)
		assert.Nil(t, res)
		assert.Contains(t, err.Error(), "between 1 and 100 items")
	})

	t.Run("over 100 items rejected", func(t *testing.T) {
		many := make([]service.BatchCreateItem, 101)
		for i := range many {
			many[i] = service.BatchCreateItem{Title: "Title"}
		}
		res, err := svc.BatchCreate(context.Background(), many)
		require.Error(t, err)
		assert.Nil(t, res)
		assert.Contains(t, err.Error(), "maximum limit of 100 items")
	})

	t.Run("item boundary violations and SSRF guards", func(t *testing.T) {
		longTitle := string(make([]byte, 501))
		longURL := "https://example.com/" + string(make([]byte, 2050))

		items := []service.BatchCreateItem{
			{Title: longTitle},
			{Title: "Valid", URL: longURL},
			{Title: "Private IP", URL: "http://192.168.1.1/movie"},
			{Title: "Localhost", URL: "http://localhost:8080/series"},
			{Title: "", URL: ""}, // neither title nor URL
			{Title: "Valid Title", Type: model.TitleTypeMovie, Year: 2020},
		}

		res, err := svc.BatchCreate(context.Background(), items)
		require.NoError(t, err)
		require.NotNil(t, res)
		assert.Equal(t, 6, res.Total)
		assert.Equal(t, 1, res.Created)
		assert.Equal(t, 5, res.Failed)

		assert.Equal(t, "error", res.Items[0].Status)
		assert.Contains(t, res.Items[0].Error, "500 characters")

		assert.Equal(t, "error", res.Items[1].Status)
		assert.Contains(t, res.Items[1].Error, "2048 characters")

		assert.Equal(t, "error", res.Items[2].Status)
		assert.Contains(t, res.Items[2].Error, "disallowed address")

		assert.Equal(t, "error", res.Items[3].Status)
		assert.Contains(t, res.Items[3].Error, "disallowed address")

		assert.Equal(t, "error", res.Items[4].Status)
		assert.Contains(t, res.Items[4].Error, "title or valid external identifier")

		assert.Equal(t, "created", res.Items[5].Status)
	})
}

func TestTitleService_ClearsCreditsRefreshedAtOnTMDBChange(t *testing.T) {
	db := testutil.NewTestDB(t)
	defer db.Close()
	ctx := context.Background()

	titleRepo := repository.NewTitleRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	svc := service.NewTitleService(db, titleRepo, taskRepo, nil)

	refreshedAt := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)

	t.Run("Rematch clears credits_refreshed_at when TMDB ID changes and preserves when unchanged", func(t *testing.T) {
		oldTMDB := int64(100)
		id := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &oldTMDB,
		}, []model.TitleName{{Name: "Rematch Movie", Language: "en", IsPrimary: true}})
		testutil.UpdateTitle(t, db, id, repository.TitleUpdate{CreditsRefreshedAt: &refreshedAt})

		// Same TMDB ID and same type -> keeps credits_refreshed_at
		sameTMDB := int64(100)
		require.NoError(t, svc.Rematch(ctx, db, id, nil, &sameTMDB, nil, nil, nil, false))
		got, err := titleRepo.GetByID(id)
		require.NoError(t, err)
		assert.NotNil(t, got.CreditsRefreshedAt)

		// Different TMDB ID -> clears credits_refreshed_at
		newTMDB := int64(200)
		require.NoError(t, svc.Rematch(ctx, db, id, nil, &newTMDB, nil, nil, nil, false))
		got, err = titleRepo.GetByID(id)
		require.NoError(t, err)
		assert.Nil(t, got.CreditsRefreshedAt)

		// Re-stamp then flip type movie -> series with same TMDB ID -> clears credits_refreshed_at
		testutil.UpdateTitle(t, db, id, repository.TitleUpdate{CreditsRefreshedAt: &refreshedAt})
		seriesType := model.TitleTypeSeries
		require.NoError(t, svc.Rematch(ctx, db, id, nil, &newTMDB, nil, nil, &seriesType, false))
		got, err = titleRepo.GetByID(id)
		require.NoError(t, err)
		assert.Nil(t, got.CreditsRefreshedAt)
	})

	t.Run("SetExternalIDs clears credits_refreshed_at when TMDB ID is modified or cleared", func(t *testing.T) {
		tmdbID := int64(300)
		tvdbID := int64(400)
		id := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &tmdbID,
			TVDBID:      &tvdbID,
		}, []model.TitleName{{Name: "SetIDs Series", Language: "en", IsPrimary: true}})
		testutil.UpdateTitle(t, db, id, repository.TitleUpdate{CreditsRefreshedAt: &refreshedAt})

		// Unchanged TMDB ID (only TVDB changed) -> keeps credits_refreshed_at
		newTVDB := int64(401)
		require.NoError(t, svc.SetExternalIDs(ctx, db, id, service.ExternalIDEdit{
			TMDBID: &tmdbID,
			TVDBID: &newTVDB,
		}))
		got, err := titleRepo.GetByID(id)
		require.NoError(t, err)
		assert.NotNil(t, got.CreditsRefreshedAt)

		// Modified TMDB ID -> clears credits_refreshed_at
		newTMDB := int64(301)
		require.NoError(t, svc.SetExternalIDs(ctx, db, id, service.ExternalIDEdit{
			TMDBID: &newTMDB,
			TVDBID: &newTVDB,
		}))
		got, err = titleRepo.GetByID(id)
		require.NoError(t, err)
		assert.Nil(t, got.CreditsRefreshedAt)

		// Re-stamp then clear TMDB ID (nil) -> clears credits_refreshed_at
		testutil.UpdateTitle(t, db, id, repository.TitleUpdate{CreditsRefreshedAt: &refreshedAt})
		require.NoError(t, svc.SetExternalIDs(ctx, db, id, service.ExternalIDEdit{
			TMDBID: nil,
			TVDBID: &newTVDB,
		}))
		got, err = titleRepo.GetByID(id)
		require.NoError(t, err)
		assert.Nil(t, got.CreditsRefreshedAt)
	})
}

func TestTitleService_Rematch_PreservesAniListID(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	defer db.Close()

	titleRepo := repository.NewTitleRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	svc := service.NewTitleService(db, titleRepo, taskRepo, nil)

	anilistID := int64(154587)
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed,
		AniListID:   &anilistID,
	}, []model.TitleName{{Name: "Frieren", Language: "en", IsPrimary: true}})

	newTMDB := int64(209867)
	seriesType := model.TitleTypeSeries
	require.NoError(t, svc.Rematch(context.Background(), db, titleID, nil, &newTMDB, nil, nil, &seriesType, false))

	got, err := titleRepo.GetByID(titleID)
	require.NoError(t, err)
	require.NotNil(t, got.AniListID, "AniListID must be preserved on TMDB rematch")
	assert.Equal(t, anilistID, *got.AniListID)

	tasks, err := taskRepo.ListPending()
	require.NoError(t, err)
	require.NotEmpty(t, tasks)
	var payload service.EnrichmentPayload
	require.NoError(t, json.Unmarshal([]byte(tasks[0].Payload), &payload))
	assert.Equal(t, anilistID, payload.AniListID, "enrichment payload must preserve existing AniListID")
	assert.True(t, payload.IsAnime, "enrichment payload must preserve IsAnime")
}
