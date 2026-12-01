package service_test

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/service/matching"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// anilistMedia is a minimal AniList relations node for the stub server. It only
// carries the fields ResolveSeasonChain reads: id, format, title, and PREQUEL
// edges to other nodes.
type anilistMedia struct {
	id      int64
	format  string // TV, ONA, MOVIE, ...
	title   string
	prequel int64 // 0 = none; a TV prequel to walk
}

// newAniListChainServer returns a Pipeline whose AniList client answers the
// relations query from the given media map. Resolving an id walks PREQUEL edges
// to the root, mirroring real AniList behaviour.
func newAniListChainServer(t *testing.T, media map[int64]anilistMedia) *matching.Pipeline {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Variables map[string]any `json:"variables"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		idFloat, ok := req.Variables["id"].(float64)
		if !ok {
			http.Error(w, "missing id", http.StatusBadRequest)
			return
		}
		m, found := media[int64(idFloat)]
		if !found {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}

		node := map[string]any{
			"id":        m.id,
			"format":    m.format,
			"title":     map[string]any{"english": m.title, "romaji": m.title},
			"relations": map[string]any{"edges": []any{}},
		}
		if m.prequel != 0 {
			node["relations"] = map[string]any{
				"edges": []any{
					map[string]any{
						"relationType": "PREQUEL",
						"node": map[string]any{
							"id":     m.prequel,
							"type":   "ANIME",
							"format": "TV",
							"title":  map[string]any{},
						},
					},
				},
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{"Media": node},
		})
	}))
	t.Cleanup(server.Close)

	anilist := matching.NewAniListClientWithURL(server.URL)
	return matching.NewPipeline(nil, anilist, nil, nil, t.TempDir())
}

func newSeasonAuditDB(t *testing.T) *sql.DB {
	t.Helper()
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	t.Cleanup(func() { db.Close() })
	return db
}

func TestSeasonAuditService_Scan_ProposesSeasonForStray(t *testing.T) {
	db := newSeasonAuditDB(t)

	// AniList chain: root (id 10, IsRoot) ← season 2 (id 20, PREQUEL→10).
	pipeline := newAniListChainServer(t, map[int64]anilistMedia{
		10: {id: 10, format: "TV", title: "Root Series"},
		20: {id: 20, format: "TV", title: "Root Series Season 2", prequel: 10},
	})

	shared := "tt5550000"
	var rootAniList int64 = 10
	var seasonAniList int64 = 20
	rootID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Year:        2023,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		IMDBID:      &shared,
		AniListID:   &rootAniList,
	}, []model.TitleName{{Name: "Root Series", Language: "en", IsPrimary: true}})
	strayID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Year:        2024,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		IMDBID:      &shared,
		AniListID:   &seasonAniList,
	}, []model.TitleName{{Name: "Root Series Season 2", Language: "en", IsPrimary: true}})

	svc := newSeasonAuditService(db, pipeline)

	proposals, err := svc.Scan(t.Context())
	require.NoError(t, err)
	require.Len(t, proposals, 1)

	p := proposals[0]
	assert.Equal(t, strayID, p.SourceTitleID)
	assert.Equal(t, rootID, p.TargetTitleID)
	assert.Equal(t, 2, p.SeasonNumber)
	assert.Equal(t, "imdb:"+shared, p.SharedID)
	assert.Equal(t, "Root Series Season 2", p.SourceName)
	assert.Equal(t, 2024, p.SourceYear)
	assert.Equal(t, "Root Series", p.TargetName)
	assert.Equal(t, 2023, p.TargetYear)
}

func TestSeasonAuditService_Scan_ExcludesDismissed(t *testing.T) {
	db := newSeasonAuditDB(t)
	pipeline := newAniListChainServer(t, map[int64]anilistMedia{
		10: {id: 10, format: "TV", title: "Root"},
		20: {id: 20, format: "TV", title: "Root S2", prequel: 10},
	})

	shared := "tt6660000"
	var rootAniList int64 = 10
	var seasonAniList int64 = 20
	rootID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeSeries, IsAnime: true, Year: 2023,
		Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed,
		IMDBID: &shared, AniListID: &rootAniList,
	}, []model.TitleName{{Name: "Root", Language: "en", IsPrimary: true}})
	strayID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeSeries, IsAnime: true, Year: 2024,
		Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed,
		IMDBID: &shared, AniListID: &seasonAniList,
	}, []model.TitleName{{Name: "Root S2", Language: "en", IsPrimary: true}})

	svc := newSeasonAuditService(db, pipeline)
	require.NoError(t, svc.Dismiss(t.Context(), strayID, rootID))

	proposals, err := svc.Scan(t.Context())
	require.NoError(t, err)
	assert.Empty(t, proposals)
}

func TestSeasonAuditService_Accept_MergesAndRecordsEvent(t *testing.T) {
	db := newSeasonAuditDB(t)
	pipeline := newAniListChainServer(t, map[int64]anilistMedia{
		10: {id: 10, format: "TV", title: "Root"},
		20: {id: 20, format: "TV", title: "Root S2", prequel: 10},
	})

	shared := "tt7770000"
	var rootAniList int64 = 10
	var seasonAniList int64 = 20
	rootID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeSeries, IsAnime: true, Year: 2023,
		Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed,
		IMDBID: &shared, AniListID: &rootAniList,
	}, []model.TitleName{{Name: "Root", Language: "en", IsPrimary: true}})
	rootS1 := testutil.GetOrCreateSeason(t, db, rootID, 1)
	require.NotNil(t, rootS1)

	strayID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeSeries, IsAnime: true, Year: 2024,
		Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed,
		IMDBID: &shared, AniListID: &seasonAniList,
	}, []model.TitleName{{Name: "Root S2", Language: "en", IsPrimary: true}})
	// Stray carries its own "season 1" which becomes season 2 of the root.
	straySeason := testutil.GetOrCreateSeason(t, db, strayID, 1)
	ep := testutil.GetOrCreateEpisode(t, db, straySeason.ID, 1)
	_ = testutil.ToggleEpisodeWatched(t, db, ep.ID)

	svc := newSeasonAuditService(db, pipeline)
	require.NoError(t, svc.Accept(t.Context(), strayID, rootID, 2))

	titleRepo := repository.NewTitleRepository(db)

	// Source title is gone.
	_, err := titleRepo.GetByID(strayID)
	assert.Error(t, err)

	// Target now has season 1 (its own) + season 2 (from the stray).
	root, err := titleRepo.GetByID(rootID)
	require.NoError(t, err)
	require.Len(t, root.Seasons, 2)
	assert.Equal(t, 1, root.Seasons[0].SeasonNumber)
	assert.Equal(t, 2, root.Seasons[1].SeasonNumber)

	// Exactly one season_attached event on the target.
	events, err := repository.NewMatchEventRepository(db).ListRecent(t.Context(), 10)
	require.NoError(t, err)
	var attached int
	for _, e := range events {
		if e.Kind == model.MatchEventSeasonAttached {
			attached++
			require.NotNil(t, e.TitleID)
			assert.Equal(t, rootID, *e.TitleID)
		}
	}
	assert.Equal(t, 1, attached)
}

func TestSeasonAuditService_Scan_MoviesAndNonSplitSeries(t *testing.T) {
	db := newSeasonAuditDB(t)

	// 1. Movie duplicate (confirmed + unconfirmed sharing name+year) -> direct, season 0.
	var tmdbMovie int64 = 603
	movieTarget := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        1999,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &tmdbMovie,
	}, []model.TitleName{{Name: "The Matrix", Language: "en", IsPrimary: true}})
	movieSource := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        1999,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusUnconfirmed,
	}, []model.TitleName{{Name: "The Matrix", Language: "en", IsPrimary: true}})

	// 2. Confirmed non-anime series duplicate sharing TMDB without split cues -> direct.
	var tmdbSeries int64 = 1396
	seriesA := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2008,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &tmdbSeries,
	}, []model.TitleName{{Name: "Breaking Bad", Language: "en", IsPrimary: true}})
	seriesB := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2008,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &tmdbSeries,
	}, []model.TitleName{{Name: "Breaking Bad", Language: "en", IsPrimary: true}})
	_ = testutil.GetOrCreateSeason(t, db, seriesA, 1)
	_ = testutil.GetOrCreateSeason(t, db, seriesA, 2)
	_ = testutil.GetOrCreateSeason(t, db, seriesB, 1)

	// 3. Confirmed anime split-season without pipeline (distinct AniList IDs) -> season mode.
	splitIMDB := "tt4440000"
	var al1, al2 int64 = 1001, 1002
	animeTarget := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Year:        2021,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		IMDBID:      &splitIMDB,
		AniListID:   &al1,
	}, []model.TitleName{{Name: "Anime Root", Language: "en", IsPrimary: true}})
	animeSource := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Year:        2022,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		IMDBID:      &splitIMDB,
		AniListID:   &al2,
	}, []model.TitleName{{Name: "Anime Root Season 2", Language: "en", IsPrimary: true}})
	_ = testutil.GetOrCreateSeason(t, db, animeTarget, 1)

	svc := newSeasonAuditService(db, nil)
	proposals, err := svc.Scan(t.Context())
	require.NoError(t, err)
	require.Len(t, proposals, 3)

	byTarget := map[int64]service.SeasonAuditProposal{}
	for _, p := range proposals {
		byTarget[p.TargetTitleID] = p
	}

	pMovie := byTarget[movieTarget]
	assert.Equal(t, movieSource, pMovie.SourceTitleID)
	assert.Equal(t, model.TitleTypeMovie, pMovie.TitleType)
	assert.Equal(t, service.MergeModeDirect, pMovie.MergeMode)
	assert.Equal(t, 0, pMovie.SeasonNumber)
	assert.Equal(t, model.MatchStatusUnconfirmed, pMovie.SourceMatchStatus)
	assert.Equal(t, model.MatchStatusConfirmed, pMovie.TargetMatchStatus)
	assert.Equal(t, "name:The Matrix (1999)", pMovie.SharedID)

	pSeries := byTarget[seriesA]
	assert.Equal(t, seriesB, pSeries.SourceTitleID)
	assert.Equal(t, model.TitleTypeSeries, pSeries.TitleType)
	assert.Equal(t, service.MergeModeDirect, pSeries.MergeMode)
	assert.Equal(t, 0, pSeries.SeasonNumber)

	pAnime := byTarget[animeTarget]
	assert.Equal(t, animeSource, pAnime.SourceTitleID)
	assert.Equal(t, model.TitleTypeSeries, pAnime.TitleType)
	assert.Equal(t, service.MergeModeSeason, pAnime.MergeMode)
	assert.Equal(t, 0, pAnime.SeasonNumber)
}

func TestSeasonAuditService_Scan_PickTargetPriority(t *testing.T) {
	t.Run("match_status priority beats lower ID and seasons", func(t *testing.T) {
		db := newSeasonAuditDB(t)
		var sharedTMDB int64 = 7001
		unconfID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2020,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusUnconfirmed,
			TMDBID:      &sharedTMDB,
		}, []model.TitleName{{Name: "Show", Language: "en", IsPrimary: true}})
		_ = testutil.GetOrCreateSeason(t, db, unconfID, 1)
		_ = testutil.GetOrCreateSeason(t, db, unconfID, 2)

		pendingID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2020,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusPendingReview,
			TMDBID:      &sharedTMDB,
		}, []model.TitleName{{Name: "Show", Language: "en", IsPrimary: true}})

		confID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2020,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &sharedTMDB,
		}, []model.TitleName{{Name: "Show", Language: "en", IsPrimary: true}})

		svc := newSeasonAuditService(db, nil)
		proposals, err := svc.Scan(t.Context())
		require.NoError(t, err)
		require.Len(t, proposals, 2)
		for _, p := range proposals {
			assert.Equal(t, confID, p.TargetTitleID)
			assert.Equal(t, service.MergeModeDirect, p.MergeMode)
			assert.Contains(t, []int64{unconfID, pendingID}, p.SourceTitleID)
		}
	})

	t.Run("richness beats bare lower-ID movie", func(t *testing.T) {
		db := newSeasonAuditDB(t)
		bareID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2019,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Parasite", Language: "en", IsPrimary: true}})

		var tmdbID, radarrID int64 = 496243, 88
		rating := 9
		richID := testutil.CreateTitle(t, db, &model.Title{
			Type:              model.TitleTypeMovie,
			Year:              2019,
			Status:            model.TitleStatusCompleted,
			MatchStatus:       model.MatchStatusConfirmed,
			TMDBID:            &tmdbID,
			RadarrID:          &radarrID,
			MyRating:          &rating,
			TotalWatchMinutes: 132,
		}, []model.TitleName{{Name: "Parasite", Language: "en", IsPrimary: true}})

		svc := newSeasonAuditService(db, nil)
		proposals, err := svc.Scan(t.Context())
		require.NoError(t, err)
		require.Len(t, proposals, 1)
		assert.Equal(t, richID, proposals[0].TargetTitleID)
		assert.Equal(t, bareID, proposals[0].SourceTitleID)
	})
}

func TestSeasonAuditService_Accept_DirectMovieAndCrossTypeRejection(t *testing.T) {
	db := newSeasonAuditDB(t)
	titleRepo := repository.NewTitleRepository(db)

	runtime := 115
	rating := 8
	movieTarget := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2016,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed,
		Runtime:     &runtime,
	}, []model.TitleName{{Name: "Arrival", Language: "en", IsPrimary: true}})
	movieSource := testutil.CreateTitle(t, db, &model.Title{
		Type:              model.TitleTypeMovie,
		Year:              2016,
		Status:            model.TitleStatusCompleted,
		MatchStatus:       model.MatchStatusUnconfirmed,
		Runtime:           &runtime,
		MyRating:          &rating,
		TotalWatchMinutes: 115,
	}, []model.TitleName{{Name: "Arrival", Language: "en", IsPrimary: true}})
	testutil.UpdateTitle(t, db, movieSource, repository.TitleUpdate{SetDownloadedAt: true})
	_, err := db.Exec(`INSERT INTO watch_events (title_id, source, created_at) VALUES (?, 'jellyfin', '2026-02-01 21:00:00')`, movieSource)
	require.NoError(t, err)

	seriesID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2016,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Arrival Series", Language: "en", IsPrimary: true}})

	svc := newSeasonAuditService(db, nil)

	// Cross-type merge rejected before any mutation.
	err = svc.Accept(t.Context(), movieSource, seriesID, 0)
	require.ErrorIs(t, err, service.ErrMergeTypeMismatch)
	_, err = titleRepo.GetByID(movieSource)
	require.NoError(t, err, "source must remain intact after rejected cross-type merge")

	// Direct movie merge succeeds, preserves watch stats/metadata, writes "merged into" event.
	require.NoError(t, svc.Accept(t.Context(), movieSource, movieTarget, 0))

	_, err = titleRepo.GetByID(movieSource)
	assert.Error(t, err)

	got, err := titleRepo.GetByID(movieTarget)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusCompleted, got.Status)
	assert.Equal(t, 115, got.TotalWatchMinutes)
	assert.Equal(t, 1, got.WatchCount)
	require.NotNil(t, got.DownloadedAt)
	require.NotNil(t, got.MyRating)
	assert.Equal(t, 8, *got.MyRating)

	events, err := repository.NewMatchEventRepository(db).ListRecent(t.Context(), 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	assert.Equal(t, model.MatchEventSeasonAttached, events[0].Kind)
	assert.Contains(t, events[0].Detail, "merged into")

	// Direct series merge (seasonNumber = 0) merges at offset 0 and records "merged into".
	sTarget := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2021,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Direct Series", Language: "en", IsPrimary: true}})
	sSource := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2021,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusUnconfirmed,
	}, []model.TitleName{{Name: "Direct Series Dup", Language: "en", IsPrimary: true}})
	srcS1 := testutil.GetOrCreateSeason(t, db, sSource, 1)
	_ = testutil.GetOrCreateEpisode(t, db, srcS1.ID, 1)

	require.NoError(t, svc.Accept(t.Context(), sSource, sTarget, 0))
	gotSeries, err := titleRepo.GetByID(sTarget)
	require.NoError(t, err)
	require.Len(t, gotSeries.Seasons, 1)
	assert.Equal(t, 1, gotSeries.Seasons[0].SeasonNumber)

	events2, err := repository.NewMatchEventRepository(db).ListRecent(t.Context(), 10)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(events2), 2)
	assert.Contains(t, events2[0].Detail, "merged into")
}

func newSeasonAuditService(db *sql.DB, pipeline *matching.Pipeline) *service.SeasonAuditService {
	titleRepo := repository.NewTitleRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	titleSvc := service.NewTitleService(db, titleRepo, taskRepo, pipeline)
	auditRepo := repository.NewSeasonAuditRepository(db)
	return service.NewSeasonAuditService(db, titleRepo, auditRepo, pipeline, titleSvc)
}
