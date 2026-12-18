package repository_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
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

// createTestTitle inserts a minimal title and returns it with its assigned ID.
func createTestTitle(t *testing.T, db *sql.DB, titleType string, runtime int) *model.Title {
	t.Helper()
	title := &model.Title{
		Type:        model.TitleType(titleType),
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		Runtime:     &runtime,
	}
	id := testutil.CreateTitle(t, db, title, []model.TitleName{{Name: "Test Title", Language: "en", IsPrimary: true}})
	title.ID = id
	return title
}

func TestTitleRepository_CreateAndGet(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	title := &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2024,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}
	names := []model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}}

	id := testutil.CreateTitle(t, db, title, names)
	assert.Greater(t, id, int64(0))

	got, err := repo.GetByID(id)
	require.NoError(t, err)
	assert.Equal(t, "Dune", got.PrimaryName())
	assert.Equal(t, model.TitleTypeMovie, got.Type)
	assert.Equal(t, 2024, got.Year)
}

func TestTitleRepository_GetByID_NotFound(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	_, err := repo.GetByID(99999)
	assert.Error(t, err)
}

func TestTitleRepository_CaughtUp(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	// caughtUp: anime series, both aired episodes watched → caught up
	caughtUp := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeSeries, IsAnime: true, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "CaughtUp", Language: "en", IsPrimary: true}})
	sCU := testutil.GetOrCreateSeason(t, db, caughtUp, 1)
	testutil.SeedEpisode(t, db, sCU.ID, 1, "2020-01-01", true)
	testutil.SeedEpisode(t, db, sCU.ID, 2, "2020-01-08", true)

	// behind: series with an aired, unwatched episode → not caught up
	behind := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeSeries, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "Behind", Language: "en", IsPrimary: true}})
	sB := testutil.GetOrCreateSeason(t, db, behind, 1)
	testutil.SeedEpisode(t, db, sB.ID, 1, "2020-01-01", false)

	// future: all aired watched + one not-yet-aired unwatched → caught up (future ignored)
	future := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeSeries, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "Future", Language: "en", IsPrimary: true}})
	sF := testutil.GetOrCreateSeason(t, db, future, 1)
	testutil.SeedEpisode(t, db, sF.ID, 1, "2020-01-01", true)
	testutil.SeedEpisode(t, db, sF.ID, 2, "2099-01-01", false)

	// unknownDate: aired watched + unwatched with empty air_date → caught up (unknown ignored)
	unknownDate := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeSeries, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "Unknown", Language: "en", IsPrimary: true}})
	sU := testutil.GetOrCreateSeason(t, db, unknownDate, 1)
	testutil.SeedEpisode(t, db, sU.ID, 1, "2020-01-01", true)
	testutil.SeedEpisode(t, db, sU.ID, 2, "", false)

	// movie: watching movie → never caught up
	_ = testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "Movie", Language: "en", IsPrimary: true}})

	want := map[string]bool{"CaughtUp": true, "Behind": false, "Future": true, "Unknown": true, "Movie": false}

	res, err := repo.List(repository.TitleFilter{})
	require.NoError(t, err)
	got := map[string]bool{}
	for _, tt := range res.Titles {
		got[tt.PrimaryName()] = tt.CaughtUp
	}
	for name, exp := range want {
		assert.Equal(t, exp, got[name], "CaughtUp for %s", name)
	}

	// up_to_date filter == titles whose CaughtUp is true
	utd, err := repo.List(repository.TitleFilter{UpToDate: true})
	require.NoError(t, err)
	utdNames := map[string]bool{}
	for _, tt := range utd.Titles {
		utdNames[tt.PrimaryName()] = true
		assert.True(t, tt.CaughtUp, "up_to_date result %s should be CaughtUp", tt.PrimaryName())
	}
	assert.True(t, utdNames["CaughtUp"] && utdNames["Future"] && utdNames["Unknown"])
	assert.False(t, utdNames["Behind"] || utdNames["Movie"])

	// watching_behind is the complement over watching titles
	wb, err := repo.List(repository.TitleFilter{WatchingBehind: true})
	require.NoError(t, err)
	wbNames := map[string]bool{}
	for _, tt := range wb.Titles {
		wbNames[tt.PrimaryName()] = true
	}
	assert.True(t, wbNames["Behind"] && wbNames["Movie"])
}

func TestTitleRepository_HasWatchedAndUnwatchedEpisodes(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Test Series", Language: "en", IsPrimary: true}})

	season := testutil.GetOrCreateSeason(t, db, titleID, 1)

	// No episodes
	hasWatched, err := repo.HasWatchedEpisodes(titleID)
	require.NoError(t, err)
	assert.False(t, hasWatched)
	hasUnwatched, err := repo.HasUnwatchedEpisodes(titleID)
	require.NoError(t, err)
	assert.False(t, hasUnwatched)

	// Add aired unwatched episode
	ep1 := testutil.SeedEpisode(t, db, season.ID, 1, "2020-01-01", false)
	hasWatched, err = repo.HasWatchedEpisodes(titleID)
	require.NoError(t, err)
	assert.False(t, hasWatched)
	hasUnwatched, err = repo.HasUnwatchedEpisodes(titleID)
	require.NoError(t, err)
	assert.True(t, hasUnwatched)

	// Add future unwatched episode
	_ = testutil.SeedEpisode(t, db, season.ID, 2, "2099-01-01", false)

	// Mark ep1 watched — only future episode remains unwatched, so HasUnwatchedEpisodes is false
	_, err = db.Exec(`UPDATE episodes SET watched = 1 WHERE id = ?`, ep1.ID)
	require.NoError(t, err)

	hasWatched, err = repo.HasWatchedEpisodes(titleID)
	require.NoError(t, err)
	assert.True(t, hasWatched)
	hasUnwatched, err = repo.HasUnwatchedEpisodes(titleID)
	require.NoError(t, err)
	assert.False(t, hasUnwatched, "future unaired episode should not count as unwatched")

	// Add unwatched episode with unknown/empty air date (not TBA) — HasUnwatchedEpisodes should be true
	testutil.UpsertEpisodesBatch(t, db, season.ID, []repository.EpisodeUpsert{
		{EpisodeNumber: 3, Name: "Episode 3", AirDate: ""},
	})
	hasUnwatched, err = repo.HasUnwatchedEpisodes(titleID)
	require.NoError(t, err)
	assert.True(t, hasUnwatched, "episode with empty air date should count as unwatched")

	// Mark ep3 watched, add TBA episode — HasUnwatchedEpisodes should be false
	_, err = db.Exec(`UPDATE episodes SET watched = 1 WHERE season_id = ? AND episode = 3`, season.ID)
	require.NoError(t, err)
	testutil.UpsertEpisodesBatch(t, db, season.ID, []repository.EpisodeUpsert{
		{EpisodeNumber: 4, Name: "TBA", AirDate: "2020-01-01"},
	})
	hasUnwatched, err = repo.HasUnwatchedEpisodes(titleID)
	require.NoError(t, err)
	assert.False(t, hasUnwatched, "TBA episode should not count as unwatched")
}

func TestTitleRepository_List(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	// Create test data
	idA := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}})
	idB := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeSeries, Year: 2023, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusPendingReview}, []model.TitleName{{Name: "Shogun", Language: "en", IsPrimary: true}})
	idC := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeSeries, IsAnime: true, Year: 2022, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "Naruto", Language: "en", IsPrimary: true}})

	// Create episodes for "up to date" and "watching behind" tests
	// Naruto: 1 season, 2 aired episodes, all watched → "up to date"
	sN := testutil.GetOrCreateSeason(t, db, idC, 1)
	testutil.SeedEpisode(t, db, sN.ID, 1, "2020-01-01", true)
	testutil.SeedEpisode(t, db, sN.ID, 2, "2020-01-08", true)

	// Add a series "watching behind": series with an aired, unwatched episode
	idD := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeSeries, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "The Bear", Language: "en", IsPrimary: true}})
	sD := testutil.GetOrCreateSeason(t, db, idD, 1)
	testutil.SeedEpisode(t, db, sD.ID, 1, "2020-01-01", false) // aired, unwatched

	_ = idA
	_ = idB

	tests := []struct {
		name     string
		filter   repository.TitleFilter
		wantLen  int
		wantName string // first result name (if wantLen > 0)
	}{
		{
			name:    "filter by status watching",
			filter:  repository.TitleFilter{Status: ptr(model.TitleStatusWatching)},
			wantLen: 3,
		},
		{
			name:     "filter by status completed",
			filter:   repository.TitleFilter{Status: ptr(model.TitleStatusCompleted)},
			wantLen:  1,
			wantName: "Shogun",
		},
		{
			name:     "filter by type movie",
			filter:   repository.TitleFilter{Type: ptr(model.TitleTypeMovie)},
			wantLen:  1,
			wantName: "Dune",
		},
		{
			name:     "filter by match_status pending_review",
			filter:   repository.TitleFilter{MatchStatus: ptr(model.MatchStatusPendingReview)},
			wantLen:  1,
			wantName: "Shogun",
		},
		{
			name:    "pagination limit",
			filter:  repository.TitleFilter{Limit: 2},
			wantLen: 2,
		},
		{
			name:    "pagination offset past end",
			filter:  repository.TitleFilter{Offset: 100},
			wantLen: 0,
		},
		{
			name:     "up to date filter",
			filter:   repository.TitleFilter{UpToDate: true},
			wantLen:  1,
			wantName: "Naruto",
		},
		{
			name:    "watching behind filter",
			filter:  repository.TitleFilter{WatchingBehind: true},
			wantLen: 2, // Dune (movie) + The Bear (has unwatched)
		},
		{
			name:    "no results for dropped",
			filter:  repository.TitleFilter{Status: ptr(model.TitleStatusDropped)},
			wantLen: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result, err := repo.List(tc.filter)
			require.NoError(t, err)
			assert.Len(t, result.Titles, tc.wantLen)
			if tc.wantLen > 0 && tc.wantName != "" {
				assert.Equal(t, tc.wantName, result.Titles[0].PrimaryName())
			}
		})
	}
}

func TestTitleRepository_ListBySearch(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "Dune: Part Two", Language: "en", IsPrimary: true}})
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2023, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "Oppenheimer", Language: "en", IsPrimary: true}})

	result, err := repo.List(repository.TitleFilter{Search: ptr("dune")})
	require.NoError(t, err)
	assert.Len(t, result.Titles, 1)
	assert.Equal(t, "Dune: Part Two", result.Titles[0].PrimaryName())
}

func TestTitleRepository_Update(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	id := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "Test", Language: "en", IsPrimary: true}})

	testutil.UpdateTitle(t, db, id, repository.TitleUpdate{Status: ptr(model.TitleStatusCompleted), MyRating: ptr(8)})

	got, _ := repo.GetByID(id)
	assert.Equal(t, model.TitleStatusCompleted, got.Status)
	assert.Equal(t, 8, *got.MyRating)
}

func TestTitleRepository_Update_SetsOriginCountry(t *testing.T) {
	db := setupTestDB(t)

	id := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "Test", Language: "en", IsPrimary: true}})

	kr := "KR"
	testutil.UpdateTitle(t, db, id, repository.TitleUpdate{OriginCountry: &kr})

	var got *string
	require.NoError(t, db.QueryRow(`SELECT origin_country FROM titles WHERE id = ?`, id).Scan(&got))
	require.NotNil(t, got)
	assert.Equal(t, "KR", *got)
}

func TestTitleRepository_AddMissingNames(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	id := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeSeries, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed},
		[]model.TitleName{
			{Name: "DanMachi", Language: "en", IsPrimary: true},
			{Name: "Dungeon ni Deai", Language: "x-romaji"},
		})

	// Backfill: one new (fr), one already present case-insensitively (en),
	// and a duplicate within the same batch.
	err := database.WithTxContext(context.Background(), db, func(tx *sql.Tx) error {
		return repository.NewTitleWriter(tx).AddMissingNames(context.Background(), id, []model.TitleName{
			{Name: "La légende des Familias", Language: "fr"},
			{Name: "danmachi", Language: "en"},                // dup of primary (different case) → skipped
			{Name: "La légende des Familias", Language: "fr"}, // dup within batch → inserted once
		})
	})
	require.NoError(t, err)

	got, err := repo.GetByID(id)
	require.NoError(t, err)

	// romaji preserved, fr added once, en not duplicated → 3 total.
	assert.Len(t, got.Names, 3)

	var fr []model.TitleName
	var primaries int
	for _, n := range got.Names {
		if n.Language == "fr" {
			fr = append(fr, n)
		}
		if n.IsPrimary {
			primaries++
		}
	}
	require.Len(t, fr, 1)
	assert.Equal(t, "La légende des Familias", fr[0].Name)
	assert.False(t, fr[0].IsPrimary, "backfilled names must not be primary")
	assert.Equal(t, 1, primaries, "the original primary stays the only primary")
}

func TestTitleRepository_UpdateNoFields(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	id := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "Test", Language: "en", IsPrimary: true}})

	// Update with no fields should be a no-op
	testutil.UpdateTitle(t, db, id, repository.TitleUpdate{})

	got, _ := repo.GetByID(id)
	assert.Equal(t, model.TitleStatusWatching, got.Status)
}

func TestTitleRepository_Update_ClearsExternalIDsToNull(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	imdb, tmdb, anilist, tvdb := "tt1234567", int64(550), int64(21), int64(81189)
	id := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed,
		IMDBID: &imdb, TMDBID: &tmdb, AniListID: &anilist, TVDBID: &tvdb,
	}, []model.TitleName{{Name: "Test", Language: "en", IsPrimary: true}})

	// Clear TVDB + IMDB, keep TMDB, reassign AniList — the three states in one Update.
	newAnilist := int64(99)
	testutil.UpdateTitle(t, db, id, repository.TitleUpdate{
		ClearTVDBID: true,
		ClearIMDBID: true,
		AniListID:   &newAnilist,
	})

	got, _ := repo.GetByID(id)
	assert.Nil(t, got.TVDBID, "TVDB cleared to NULL")
	assert.Nil(t, got.IMDBID, "IMDB cleared to NULL")
	require.NotNil(t, got.TMDBID)
	assert.Equal(t, int64(550), *got.TMDBID, "untouched TMDB preserved")
	require.NotNil(t, got.AniListID)
	assert.Equal(t, int64(99), *got.AniListID, "AniList reassigned")
}

func TestTitleRepository_FindByExternalID(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	imdb := "tt1234567"
	tmdb := int64(12345)
	anilist := int64(67890)
	tvdb := int64(54321)
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed, IMDBID: &imdb, TMDBID: &tmdb, AniListID: &anilist, TVDBID: &tvdb}, []model.TitleName{{Name: "Test Movie", Language: "en", IsPrimary: true}})

	tests := []struct {
		name      string
		imdbID    *string
		tmdbID    *int64
		anilistID *int64
		tvdbID    *int64
		plexKey   *string
		wantErr   bool
		wantTitle string
	}{
		{
			name:      "find by IMDB",
			imdbID:    &imdb,
			wantTitle: "Test Movie",
		},
		{
			name:      "find by TMDB",
			tmdbID:    &tmdb,
			wantTitle: "Test Movie",
		},
		{
			name:      "find by AniList",
			anilistID: &anilist,
			wantTitle: "Test Movie",
		},
		{
			name:      "find by TVDB",
			tvdbID:    &tvdb,
			wantTitle: "Test Movie",
		},
		{
			name:    "not found",
			imdbID:  ptr("tt9999999"),
			wantErr: true,
		},
		{
			name:    "no IDs provided",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := repo.FindByExternalID(tc.imdbID, tc.tmdbID, tc.plexKey, tc.anilistID, tc.tvdbID, nil)
			if tc.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantTitle, got.PrimaryName())
		})
	}
}

func TestTitleRepository_FindByExternalID_TypeFilter(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	// Same TMDB ID for a movie and a series (real-world: TMDB 1891 = "The Empire Strikes Back" movie + "Rome" series)
	tmdb := int64(1891)
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 1980, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, TMDBID: &tmdb}, []model.TitleName{{Name: "The Empire Strikes Back", Language: "en", IsPrimary: true}})
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeSeries, Year: 2005, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, TMDBID: &tmdb}, []model.TitleName{{Name: "Rome", Language: "en", IsPrimary: true}})
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeSeries, IsAnime: true, Year: 2002, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "Naruto", Language: "en", IsPrimary: true}})

	movieType := model.TitleTypeMovie
	seriesType := model.TitleTypeSeries

	t.Run("without type filter returns first match", func(t *testing.T) {
		got, err := repo.FindByExternalID(nil, &tmdb, nil, nil, nil, nil)
		require.NoError(t, err)
		assert.Contains(t, []string{"The Empire Strikes Back", "Rome"}, got.PrimaryName())
	})

	t.Run("filter by movie type", func(t *testing.T) {
		got, err := repo.FindByExternalID(nil, &tmdb, nil, nil, nil, &movieType)
		require.NoError(t, err)
		assert.Equal(t, "The Empire Strikes Back", got.PrimaryName())
	})

	t.Run("filter by series type", func(t *testing.T) {
		got, err := repo.FindByExternalID(nil, &tmdb, nil, nil, nil, &seriesType)
		require.NoError(t, err)
		assert.Equal(t, "Rome", got.PrimaryName())
	})

	t.Run("filter by anime via is_anime", func(t *testing.T) {
		// Naruto was created with IsAnime: true
		isAnime := true
		result, err := repo.List(repository.TitleFilter{IsAnime: &isAnime})
		require.NoError(t, err)
		assert.Len(t, result.Titles, 1)
		assert.Equal(t, "Naruto", result.Titles[0].PrimaryName())
	})
}

func TestTitleRepository_FindByNameAndType(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	// Create a series with both English and French names
	testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        1994,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{
		{Name: "WildC.A.T.S: Covert Action Teams", Language: "en", IsPrimary: true},
		{Name: "Wild C.A.T.S: le commando galactique", Language: "fr", IsPrimary: false},
	})

	// Create a movie with same/similar name to test type discrimination
	testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        1985,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{
		{Name: "Commando", Language: "en", IsPrimary: true},
		{Name: "Commando", Language: "fr", IsPrimary: false},
	})

	// Create a reboot series with different year
	testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2024,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{
		{Name: "The Flash", Language: "en", IsPrimary: true},
	})
	testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        1990,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{
		{Name: "The Flash", Language: "en", IsPrimary: true},
	})

	t.Run("matches primary English name case-insensitively", func(t *testing.T) {
		got, err := repo.FindByNameAndType("wildc.a.t.s: covert action teams", model.TitleTypeSeries, 1994)
		require.NoError(t, err)
		assert.Equal(t, "WildC.A.T.S: Covert Action Teams", got.PrimaryName())
	})

	t.Run("matches secondary French alias", func(t *testing.T) {
		got, err := repo.FindByNameAndType("Wild C.A.T.S: le commando galactique", model.TitleTypeSeries, 1994)
		require.NoError(t, err)
		assert.Equal(t, "WildC.A.T.S: Covert Action Teams", got.PrimaryName())
	})

	t.Run("type must match", func(t *testing.T) {
		_, err := repo.FindByNameAndType("Commando", model.TitleTypeSeries, 1985)
		assert.ErrorIs(t, err, sql.ErrNoRows)

		got, err := repo.FindByNameAndType("Commando", model.TitleTypeMovie, 1985)
		require.NoError(t, err)
		assert.Equal(t, "Commando", got.PrimaryName())
	})

	t.Run("matches exact year when multiple titles exist", func(t *testing.T) {
		got1990, err := repo.FindByNameAndType("The Flash", model.TitleTypeSeries, 1990)
		require.NoError(t, err)
		assert.Equal(t, 1990, got1990.Year)

		got2024, err := repo.FindByNameAndType("The Flash", model.TitleTypeSeries, 2024)
		require.NoError(t, err)
		assert.Equal(t, 2024, got2024.Year)
	})

	t.Run("matches by name and type when year is 0 (unspecified)", func(t *testing.T) {
		got, err := repo.FindByNameAndType("WildC.A.T.S: Covert Action Teams", model.TitleTypeSeries, 0)
		require.NoError(t, err)
		assert.Equal(t, "WildC.A.T.S: Covert Action Teams", got.PrimaryName())
	})

	t.Run("returns ErrNoRows when year is 0 and multiple titles exist with that name", func(t *testing.T) {
		_, err := repo.FindByNameAndType("The Flash", model.TitleTypeSeries, 0)
		assert.ErrorIs(t, err, sql.ErrNoRows)
	})

	t.Run("does not match title with different year when year is specified", func(t *testing.T) {
		_, err := repo.FindByNameAndType("The Flash", model.TitleTypeSeries, 2014)
		assert.ErrorIs(t, err, sql.ErrNoRows)
	})

	t.Run("returns ErrNoRows on empty name or non-existing title", func(t *testing.T) {
		_, err := repo.FindByNameAndType("", model.TitleTypeSeries, 0)
		assert.ErrorIs(t, err, sql.ErrNoRows)

		_, err = repo.FindByNameAndType("Non Existent Title", model.TitleTypeSeries, 2020)
		assert.ErrorIs(t, err, sql.ErrNoRows)
	})
}

func TestTitleRepository_GetStatusCounts(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "A", Language: "en", IsPrimary: true}})
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusPendingReview}, []model.TitleName{{Name: "B", Language: "en", IsPrimary: true}})
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusUnconfirmed}, []model.TitleName{{Name: "C", Language: "en", IsPrimary: true}})
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusUnconfirmed}, []model.TitleName{{Name: "D", Language: "en", IsPrimary: true}})

	counts, err := repo.GetStatusCounts()
	require.NoError(t, err)
	assert.Equal(t, 1, counts.PendingReview)
	assert.Equal(t, 2, counts.Unconfirmed)
}

func TestTitleRepository_List_SortByYear(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2020, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "Old", Language: "en", IsPrimary: true}})
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "New", Language: "en", IsPrimary: true}})

	result, err := repo.List(repository.TitleFilter{
		Status: ptr(model.TitleStatusCompleted),
		Sort:   "year",
		Order:  "asc",
	})
	require.NoError(t, err)
	require.Len(t, result.Titles, 2)
	assert.Equal(t, "Old", result.Titles[0].PrimaryName())
	assert.Equal(t, "New", result.Titles[1].PrimaryName())
}

func TestTitleRepository_List_SortByRating_NullsLast(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	rating := 8
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, MyRating: &rating}, []model.TitleName{{Name: "Rated", Language: "en", IsPrimary: true}})
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2023, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "Unrated", Language: "en", IsPrimary: true}})

	result, err := repo.List(repository.TitleFilter{
		Status: ptr(model.TitleStatusCompleted),
		Sort:   "my_rating",
		Order:  "desc",
	})
	require.NoError(t, err)
	require.Len(t, result.Titles, 2)
	assert.Equal(t, "Rated", result.Titles[0].PrimaryName())
	assert.Equal(t, "Unrated", result.Titles[1].PrimaryName())
}

func TestTitleRepository_List_SortByReleaseDate(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	rd1 := "2020-03-15"
	rd2 := "2024-11-01"
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2020, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, ReleaseDate: &rd1}, []model.TitleName{{Name: "Old Movie", Language: "en", IsPrimary: true}})
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, ReleaseDate: &rd2}, []model.TitleName{{Name: "New Movie", Language: "en", IsPrimary: true}})

	result, err := repo.List(repository.TitleFilter{
		Status: ptr(model.TitleStatusCompleted),
		Sort:   "release_date",
		Order:  "asc",
	})
	require.NoError(t, err)
	require.Len(t, result.Titles, 2)
	assert.Equal(t, "Old Movie", result.Titles[0].PrimaryName())
	assert.Equal(t, "New Movie", result.Titles[1].PrimaryName())
}

func TestTitleRepository_List_SortByReleaseDate_NullsLast(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	rd := "2024-06-01"
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, ReleaseDate: &rd}, []model.TitleName{{Name: "With Date", Language: "en", IsPrimary: true}})
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2023, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "No Date", Language: "en", IsPrimary: true}})

	result, err := repo.List(repository.TitleFilter{
		Status: ptr(model.TitleStatusCompleted),
		Sort:   "release_date",
		Order:  "desc",
	})
	require.NoError(t, err)
	require.Len(t, result.Titles, 2)
	assert.Equal(t, "With Date", result.Titles[0].PrimaryName())
	assert.Equal(t, "No Date", result.Titles[1].PrimaryName())
}

func TestTitleRepository_List_FilterByDecade(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2015, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "2010s Movie", Language: "en", IsPrimary: true}})
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2022, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "2020s Movie", Language: "en", IsPrimary: true}})

	decade := 2020
	result, err := repo.List(repository.TitleFilter{
		Status: ptr(model.TitleStatusCompleted),
		Decade: &decade,
	})
	require.NoError(t, err)
	require.Len(t, result.Titles, 1)
	assert.Equal(t, "2020s Movie", result.Titles[0].PrimaryName())
}

func TestTitleRepository_List_FilterByDateRange(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	rd1 := "2023-01-15"
	rd2 := "2024-06-20"
	rd3 := "2025-01-01"
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2023, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, ReleaseDate: &rd1}, []model.TitleName{{Name: "Early", Language: "en", IsPrimary: true}})
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, ReleaseDate: &rd2}, []model.TitleName{{Name: "Mid", Language: "en", IsPrimary: true}})
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2025, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, ReleaseDate: &rd3}, []model.TitleName{{Name: "Late", Language: "en", IsPrimary: true}})

	from := "2024-01-01"
	to := "2024-12-31"
	result, err := repo.List(repository.TitleFilter{
		Status:      ptr(model.TitleStatusCompleted),
		ReleaseFrom: &from,
		ReleaseTo:   &to,
	})
	require.NoError(t, err)
	require.Len(t, result.Titles, 1)
	assert.Equal(t, "Mid", result.Titles[0].PrimaryName())
}

func TestTitleRepository_List_FilterByDateRange_ExcludeNoRelease(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	rd := "2024-06-20"
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, ReleaseDate: &rd}, []model.TitleName{{Name: "With Date", Language: "en", IsPrimary: true}})
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "No Date", Language: "en", IsPrimary: true}})

	from := "2024-01-01"
	// IncludeNoRelease = true → include NULL release_date
	result, err := repo.List(repository.TitleFilter{
		Status:           ptr(model.TitleStatusCompleted),
		ReleaseFrom:      &from,
		IncludeNoRelease: true,
	})
	require.NoError(t, err)
	require.Len(t, result.Titles, 2)

	// IncludeNoRelease = false → exclude NULL release_date
	result2, err := repo.List(repository.TitleFilter{
		Status:           ptr(model.TitleStatusCompleted),
		ReleaseFrom:      &from,
		IncludeNoRelease: false,
	})
	require.NoError(t, err)
	require.Len(t, result2.Titles, 1)
	assert.Equal(t, "With Date", result2.Titles[0].PrimaryName())
}

func TestTitleRepository_MetadataRoundTrip(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	credits := `[{"name":"Jack Arnold","role":"Director"},{"name":"Michel Ray","role":"Bud"}]`
	overview := "A mysterious brain from space..."
	runtime := 69
	tmdbRating := 5.2

	title := &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        1958,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		Overview:    &overview,
		Runtime:     &runtime,
		TMDBRating:  &tmdbRating,
		Credits:     &credits,
	}

	id := testutil.CreateTitle(t, db, title, []model.TitleName{{Name: "The Space Children", Language: "en", IsPrimary: true}})

	// Insert genres via title_genres table
	_, _ = db.Exec(`INSERT INTO title_genres (title_id, genre) VALUES (?, 'Science Fiction'), (?, 'Drama')`, id, id)

	got, err := repo.GetByID(id)
	require.NoError(t, err)
	assert.Equal(t, &overview, got.Overview)
	assert.Equal(t, []string{"Drama", "Science Fiction"}, got.Genres)
	assert.Equal(t, &runtime, got.Runtime)
	assert.Equal(t, &tmdbRating, got.TMDBRating)
	assert.Equal(t, &credits, got.Credits)
}

func TestTitleRepository_UpdateMetadata(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	title := &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        1958,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
	}

	id := testutil.CreateTitle(t, db, title, []model.TitleName{{Name: "Test", Language: "en", IsPrimary: true}})

	overview := "Updated overview"
	runtime := 120
	tmdbRating := 7.5
	credits := `[{"name":"Director","role":"Director"}]`

	testutil.UpdateTitle(t, db, id, repository.TitleUpdate{
		Overview:   &overview,
		Runtime:    &runtime,
		TMDBRating: &tmdbRating,
		Credits:    &credits,
	})

	// Genres now stored in title_genres
	testutil.ReplaceGenres(t, db, id, []string{"Action"})

	got, err := repo.GetByID(id)
	require.NoError(t, err)
	assert.Equal(t, &overview, got.Overview)
	assert.Equal(t, []string{"Action"}, got.Genres)
	assert.Equal(t, &runtime, got.Runtime)
	assert.Equal(t, &tmdbRating, got.TMDBRating)
	assert.Equal(t, &credits, got.Credits)
}

func TestTitleRepository_List_SortByLastWatched(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	idA := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "A", Language: "en", IsPrimary: true}})
	idB := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "B", Language: "en", IsPrimary: true}})
	idC := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "C", Language: "en", IsPrimary: true}})

	// Set last_watched_at in specific order: C (older), then A (newer), then B (not watched)
	dateC, _ := time.Parse(time.RFC3339, "2024-01-01T10:00:00Z")
	dateA, _ := time.Parse(time.RFC3339, "2024-01-02T10:00:00Z")
	testutil.UpdateTitleLastWatchedAt(t, db, idC, dateC)
	testutil.UpdateTitleLastWatchedAt(t, db, idA, dateA)
	_ = idB // explicitly ignore idB as it has no events

	// Sort DESC: A (newest), then C (older), then B (null)
	result, err := repo.List(repository.TitleFilter{
		Sort:  "last_watched_at",
		Order: "desc",
	})
	require.NoError(t, err)
	require.Len(t, result.Titles, 3)
	assert.Equal(t, "A", result.Titles[0].PrimaryName())
	assert.Equal(t, "C", result.Titles[1].PrimaryName())
	assert.Equal(t, "B", result.Titles[2].PrimaryName())
	assert.NotNil(t, result.Titles[0].LastWatchedAt)
	assert.NotNil(t, result.Titles[1].LastWatchedAt)
	assert.Nil(t, result.Titles[2].LastWatchedAt)

	// Sort ASC: C (older), then A (newer), then B (null last)
	result2, err := repo.List(repository.TitleFilter{
		Sort:  "last_watched_at",
		Order: "asc",
	})
	require.NoError(t, err)
	require.Len(t, result2.Titles, 3)
	assert.Equal(t, "C", result2.Titles[0].PrimaryName())
	assert.Equal(t, "A", result2.Titles[1].PrimaryName())
	assert.Equal(t, "B", result2.Titles[2].PrimaryName())
}

func TestTitleRepository_GetByID_EpisodesMultiSeason(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	id := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2020,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "MultiSeason Show", Language: "en", IsPrimary: true}})

	for sn := 1; sn <= 3; sn++ {
		s := testutil.GetOrCreateSeason(t, db, id, sn)
		for ep := 1; ep <= 5; ep++ {
			_ = testutil.GetOrCreateEpisode(t, db, s.ID, ep)
		}
	}

	got, err := repo.GetByID(id)
	require.NoError(t, err)
	require.Len(t, got.Seasons, 3)
	for i, s := range got.Seasons {
		assert.Len(t, s.Episodes, 5, "season %d should have 5 episodes", i+1)
	}
}

func TestTitleRepository_GetByID_EpisodeDownloadedAt(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)
	ctx := t.Context()

	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2024,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Downloaded Show", Language: "en", IsPrimary: true}})

	s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)
	s2 := testutil.GetOrCreateSeason(t, db, titleID, 2)

	ep1 := testutil.GetOrCreateEpisode(t, db, s1.ID, 1)
	_ = testutil.GetOrCreateEpisode(t, db, s1.ID, 2) // remains NULL
	ep3 := testutil.GetOrCreateEpisode(t, db, s2.ID, 1)

	dl1 := time.Date(2026, 3, 1, 12, 34, 56, 0, time.UTC)
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		return repository.NewEpisodeWriter(tx).MarkDownloaded(ctx, ep1.ID, dl1)
	}))

	// Verify RFC3339 format stored directly in SQLite also parses cleanly via CAST(... AS TEXT).
	_, err := db.Exec(`UPDATE episodes SET downloaded_at = ? WHERE id = ?`, "2026-03-02T08:09:10Z", ep3.ID)
	require.NoError(t, err)

	got, err := repo.GetByID(titleID)
	require.NoError(t, err)
	require.Len(t, got.Seasons, 2)

	require.Len(t, got.Seasons[0].Episodes, 2)
	require.NotNil(t, got.Seasons[0].Episodes[0].DownloadedAt)
	assert.Equal(t, dl1, *got.Seasons[0].Episodes[0].DownloadedAt)
	assert.Nil(t, got.Seasons[0].Episodes[1].DownloadedAt)

	require.Len(t, got.Seasons[1].Episodes, 1)
	require.NotNil(t, got.Seasons[1].Episodes[0].DownloadedAt)
	assert.Equal(t, time.Date(2026, 3, 2, 8, 9, 10, 0, time.UTC), *got.Seasons[1].Episodes[0].DownloadedAt)

	// Boundary: clearing downloaded_at across the title yields nil for all episodes.
	require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		return repository.NewEpisodeWriter(tx).ClearDownloadedForTitle(ctx, titleID)
	}))

	afterClear, err := repo.GetByID(titleID)
	require.NoError(t, err)
	for _, s := range afterClear.Seasons {
		for _, ep := range s.Episodes {
			assert.Nil(t, ep.DownloadedAt, "downloaded_at should be nil after ClearDownloadedForTitle")
		}
	}

	// Boundary: empty/unparseable timestamp string yields nil without failing GetByID.
	_, err = db.Exec(`UPDATE episodes SET downloaded_at = '' WHERE id = ?`, ep1.ID)
	require.NoError(t, err)
	afterEmpty, err := repo.GetByID(titleID)
	require.NoError(t, err)
	assert.Nil(t, afterEmpty.Seasons[0].Episodes[0].DownloadedAt)

	// Error: missing title ID returns sql.ErrNoRows.
	_, err = repo.GetByID(999999)
	assert.ErrorIs(t, err, sql.ErrNoRows)
}

func TestTitleRepository_GetByID_HydratesAniListSeasonFields(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)
	seiRepo := repository.NewSeasonExternalIDRepository(db)
	ctx := t.Context()

	titleID := testutil.InsertTitle(t, db, "Jujutsu Kaisen", true)

	// S1 has an AniList mapping AND a community score → both fields populated.
	s1 := testutil.InsertSeason(t, db, titleID, 1)
	testutil.InsertSeasonExternalID(t, db, s1, "anilist", "113415")
	score := 86
	require.NoError(t, seiRepo.UpdatePartMeta(ctx, s1, "anilist", "113415", &score, nil, nil))

	// S2 has no mapping → both fields nil.
	s2 := testutil.InsertSeason(t, db, titleID, 2)
	_ = s2

	got, err := repo.GetByID(titleID)
	require.NoError(t, err)
	require.Len(t, got.Seasons, 2)

	// Season 1 — mapped + scored; primary aliases derived from the single part.
	require.NotNil(t, got.Seasons[0].AniListID)
	assert.Equal(t, "113415", *got.Seasons[0].AniListID)
	require.NotNil(t, got.Seasons[0].AniListAverageScore)
	assert.Equal(t, 86, *got.Seasons[0].AniListAverageScore)

	// Season 2 — unmapped, both fields stay nil
	assert.Nil(t, got.Seasons[1].AniListID)
	assert.Nil(t, got.Seasons[1].AniListAverageScore)
}

func TestTitleRepository_GetByID_HydratesMultiPartAniListSeason(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)
	seiRepo := repository.NewSeasonExternalIDRepository(db)
	ctx := t.Context()

	titleID := testutil.InsertTitle(t, db, "Overlord", true)
	s1 := testutil.InsertSeason(t, db, titleID, 1)

	// Two parts: part B has an earlier start date than part A (to verify ordering).
	testutil.InsertSeasonExternalID(t, db, s1, "anilist", "29722") // part A
	testutil.InsertSeasonExternalID(t, db, s1, "anilist", "20000") // part B — earlier date

	scoreA, epA := 85, 13
	dateA := "2015-07-07"
	require.NoError(t, seiRepo.UpdatePartMeta(ctx, s1, "anilist", "29722", &scoreA, &epA, &dateA))

	scoreB, epB := 80, 13
	dateB := "2014-01-07"
	require.NoError(t, seiRepo.UpdatePartMeta(ctx, s1, "anilist", "20000", &scoreB, &epB, &dateB))

	got, err := repo.GetByID(titleID)
	require.NoError(t, err)
	require.Len(t, got.Seasons, 1)

	parts := got.Seasons[0].AniListParts
	require.Len(t, parts, 2, "season must expose two AniList parts")

	// Ordered by start_date asc: part B (2014) before part A (2015).
	assert.Equal(t, "20000", parts[0].ExternalID)
	assert.Equal(t, "29722", parts[1].ExternalID)

	// Primary aliases derived from first part.
	require.NotNil(t, got.Seasons[0].AniListID)
	assert.Equal(t, "20000", *got.Seasons[0].AniListID)
	require.NotNil(t, got.Seasons[0].AniListAverageScore)
	assert.Equal(t, scoreB, *got.Seasons[0].AniListAverageScore)
}

func TestTitleRepository_List_PersonFilter(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	credits := `[{"name":"John Doe","role":"Director"}]`
	idA := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2024,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		Credits:     &credits,
	}, []model.TitleName{{Name: "Film A", Language: "en", IsPrimary: true}})

	testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2023,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Film B", Language: "en", IsPrimary: true}})

	person := "John Doe"
	result, err := repo.List(repository.TitleFilter{Person: &person})
	require.NoError(t, err)
	require.Len(t, result.Titles, 1)
	assert.Equal(t, idA, result.Titles[0].ID)
}

func TestTitleRepository_Merge_TransfersMissingExternalIDs(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	destID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        1989,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Poirot (Simkl)", Language: "en", IsPrimary: true}})

	imdb := "tt0094525"
	var tmdb int64 = 790
	var tvdb int64 = 77623
	var anilist int64 = 9999
	plexKey := "19908"
	sourceID := testutil.CreateTitle(t, db, &model.Title{
		Type:             model.TitleTypeSeries,
		Year:             1989,
		Status:           model.TitleStatusWatching,
		MatchStatus:      model.MatchStatusConfirmed,
		IMDBID:           &imdb,
		TMDBID:           &tmdb,
		TVDBID:           &tvdb,
		AniListID:        &anilist,
		ExternalSourceID: &plexKey,
	}, []model.TitleName{{Name: "Poirot (Plex)", Language: "en", IsPrimary: true}})

	testutil.MergeTitles(t, db, destID, sourceID, 0)

	got, err := repo.GetByID(destID)
	require.NoError(t, err)
	require.NotNil(t, got.IMDBID)
	assert.Equal(t, imdb, *got.IMDBID)
	require.NotNil(t, got.TMDBID)
	assert.Equal(t, tmdb, *got.TMDBID)
	require.NotNil(t, got.TVDBID)
	assert.Equal(t, tvdb, *got.TVDBID)
	require.NotNil(t, got.AniListID)
	assert.Equal(t, anilist, *got.AniListID)
	require.NotNil(t, got.ExternalSourceID)
	assert.Equal(t, plexKey, *got.ExternalSourceID)
}

func TestTitleRepository_Merge_DoesNotCopySourceNames(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	destID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2009,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Show", Language: "en", IsPrimary: true}})

	sourceID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2010,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Show Season 2", Language: "en", IsPrimary: true}})

	testutil.MergeTitles(t, db, destID, sourceID, 1)

	got, err := repo.GetByID(destID)
	require.NoError(t, err)
	for _, n := range got.Names {
		assert.NotEqual(t, "Show Season 2", n.Name, "source season name must not be copied onto the merged title")
	}
}

func TestTitleRepository_Merge_PreservesExistingExternalIDs(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	destImdb := "tt-dest"
	var destTmdb int64 = 111
	destExtKey := "dest-key"
	destID := testutil.CreateTitle(t, db, &model.Title{
		Type:             model.TitleTypeSeries,
		Year:             1989,
		Status:           model.TitleStatusWatching,
		MatchStatus:      model.MatchStatusConfirmed,
		IMDBID:           &destImdb,
		TMDBID:           &destTmdb,
		ExternalSourceID: &destExtKey,
	}, []model.TitleName{{Name: "Dest", Language: "en", IsPrimary: true}})

	srcImdb := "tt-src"
	var srcTmdb int64 = 222
	var srcTvdb int64 = 333
	srcExtKey := "src-key"
	sourceID := testutil.CreateTitle(t, db, &model.Title{
		Type:             model.TitleTypeSeries,
		Year:             1989,
		Status:           model.TitleStatusWatching,
		MatchStatus:      model.MatchStatusConfirmed,
		IMDBID:           &srcImdb,
		TMDBID:           &srcTmdb,
		TVDBID:           &srcTvdb,
		ExternalSourceID: &srcExtKey,
	}, []model.TitleName{{Name: "Source", Language: "en", IsPrimary: true}})

	testutil.MergeTitles(t, db, destID, sourceID, 0)

	got, err := repo.GetByID(destID)
	require.NoError(t, err)
	// Non-NULL dest values must be preserved.
	require.NotNil(t, got.IMDBID)
	assert.Equal(t, destImdb, *got.IMDBID)
	require.NotNil(t, got.TMDBID)
	assert.Equal(t, destTmdb, *got.TMDBID)
	require.NotNil(t, got.ExternalSourceID)
	assert.Equal(t, destExtKey, *got.ExternalSourceID)
	// NULL dest value must be filled from source.
	require.NotNil(t, got.TVDBID)
	assert.Equal(t, srcTvdb, *got.TVDBID)
}

func TestTitleRepository_Merge_TransfersMetadataAndArrIDs(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	destID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        1994,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusPendingReview,
		ArrIgnored:  true,
	}, []model.TitleName{{Name: "Wild C.A.T.S", Language: "en", IsPrimary: true}})

	sonarrID := int64(1234)
	myRating := 9
	overview := "Wild C.A.T.S superhero series"
	sourceID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        1994,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		SonarrID:    &sonarrID,
		MyRating:    &myRating,
		Overview:    &overview,
		ArrIgnored:  false, // in queue
	}, []model.TitleName{{Name: "Wild C.A.T.S: le commando galactique", Language: "fr", IsPrimary: true}})

	// Add a genre on source
	_, err := db.Exec(`INSERT INTO title_genres (title_id, genre) VALUES (?, 'Animation')`, sourceID)
	require.NoError(t, err)

	testutil.MergeTitles(t, db, destID, sourceID, 0)

	got, err := repo.GetByID(destID)
	require.NoError(t, err)
	require.NotNil(t, got.SonarrID)
	assert.Equal(t, sonarrID, *got.SonarrID)
	require.NotNil(t, got.MyRating)
	assert.Equal(t, myRating, *got.MyRating)
	require.NotNil(t, got.Overview)
	assert.Equal(t, overview, *got.Overview)
	assert.False(t, got.ArrIgnored, "arr_ignored must be false if source was in queue")
	assert.Equal(t, model.MatchStatusConfirmed, got.MatchStatus, "match_status must upgrade to confirmed")
	assert.Contains(t, got.Genres, "Animation", "genre must be transferred")
}

func TestTitleRepository_Merge_CollidingSeasonPreservesWatchedStatusAndEvents(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	runtime := 25
	destID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2020,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		Runtime:     &runtime,
	}, []model.TitleName{{Name: "Series Dest", Language: "en", IsPrimary: true}})
	destS1 := testutil.GetOrCreateSeason(t, db, destID, 1)
	// Dest ep 1 is unwatched
	testutil.SeedEpisode(t, db, destS1.ID, 1, "2020-01-01", false)

	sourceID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2020,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		Runtime:     &runtime,
	}, []model.TitleName{{Name: "Series Source", Language: "en", IsPrimary: true}})
	srcS1 := testutil.GetOrCreateSeason(t, db, sourceID, 1)
	// Source ep 1 is watched
	srcEp1 := testutil.SeedEpisode(t, db, srcS1.ID, 1, "2020-01-01", true)
	// Source ep 2 is unwatched (new ep)
	testutil.SeedEpisode(t, db, srcS1.ID, 2, "2020-01-08", false)

	// Create a watch event pointing to source ep 1
	var weID int64
	err := db.QueryRow(`INSERT INTO watch_events (title_id, episode_id, source, created_at) VALUES (?, ?, 'plex', '2020-01-02 20:00:00') RETURNING id`, sourceID, srcEp1.ID).Scan(&weID)
	require.NoError(t, err)

	testutil.MergeTitles(t, db, destID, sourceID, 0)

	got, err := repo.GetByID(destID)
	require.NoError(t, err)
	require.Len(t, got.Seasons, 1)
	require.Len(t, got.Seasons[0].Episodes, 2)

	ep1 := got.Seasons[0].Episodes[0]
	assert.Equal(t, 1, ep1.Episode)
	assert.True(t, ep1.Watched, "dest ep 1 must be updated to watched=true from source")

	ep2 := got.Seasons[0].Episodes[1]
	assert.Equal(t, 2, ep2.Episode)
	assert.False(t, ep2.Watched)

	// Verify watch event was re-parented to dest title and dest ep 1
	var weTitleID, weEpID int64
	err = db.QueryRow(`SELECT title_id, episode_id FROM watch_events WHERE id = ?`, weID).Scan(&weTitleID, &weEpID)
	require.NoError(t, err)
	assert.Equal(t, destID, weTitleID)
	assert.Equal(t, ep1.ID, weEpID, "watch_event must point to dest ep 1 ID")

	// Total watch minutes must equal runtime * 1 watched episode = 25
	assert.Equal(t, 25, got.TotalWatchMinutes)
}

func TestTitleRepository_Merge_StampsAniListOnMovedSeason(t *testing.T) {
	db := setupTestDB(t)

	destID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Jujutsu Kaisen", Language: "en", IsPrimary: true}})

	// Dest S1 pre-exists with its own anilist mapping (backfill from migration 020).
	destS1 := testutil.InsertSeason(t, db, destID, 1)
	testutil.InsertSeasonExternalID(t, db, destS1, "anilist", "113415")

	// Source is an S2 sequel carrying AniList ID 145064.
	sourceID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Jujutsu Kaisen S2", Language: "en", IsPrimary: true}})
	_ = testutil.InsertSeason(t, db, sourceID, 1) // source S1 will shift to dest S2

	// seasonOffset = 1 → source S1 becomes dest S2; anilist ID 145064 is stamped on it.
	testutil.MergeTitlesWithAniList(t, db, destID, sourceID, 1, 145064)

	// Dest S1 mapping untouched.
	got, err := testutil.GetSeasonExternalID(t, db, destS1, "anilist")
	require.NoError(t, err)
	assert.Equal(t, "113415", got)

	// Dest S2 now exists and carries 145064.
	var destS2 int64
	require.NoError(t, db.QueryRow(`SELECT id FROM seasons WHERE title_id = ? AND season_number = 2`, destID).Scan(&destS2))
	got2, err := testutil.GetSeasonExternalID(t, db, destS2, "anilist")
	require.NoError(t, err)
	assert.Equal(t, "145064", got2)
}

func TestTitleRepository_Merge_KeepsExistingSeasonAniList(t *testing.T) {
	db := setupTestDB(t)

	destID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Jujutsu Kaisen", Language: "en", IsPrimary: true}})

	// Dest already has S2 with a user-confirmed mapping we must not overwrite.
	destS2 := testutil.InsertSeason(t, db, destID, 2)
	testutil.InsertSeasonExternalID(t, db, destS2, "anilist", "111")

	// Source S1 would collide with dest S2 after offset 1.
	sourceID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Source", Language: "en", IsPrimary: true}})
	_ = testutil.InsertSeason(t, db, sourceID, 1)

	testutil.MergeTitlesWithAniList(t, db, destID, sourceID, 1, 999)

	got, err := testutil.GetSeasonExternalID(t, db, destS2, "anilist")
	require.NoError(t, err)
	assert.Equal(t, "111", got, "first writer wins — dest mapping preserved")
}

func TestTitleRepository_Merge_AppendsAniListPartOnCollision(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	// Dest has S1 already mapped to AniList part "100".
	destID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Dest", Language: "en", IsPrimary: true}})
	destS1 := testutil.InsertSeason(t, db, destID, 1)
	testutil.InsertSeasonExternalID(t, db, destS1, "anilist", "100")

	// Source carries a single S1 with AniList "200"; offset 0 → collides onto dest S1.
	sourceID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Source", Language: "en", IsPrimary: true}})
	_ = testutil.InsertSeason(t, db, sourceID, 1)

	testutil.MergeTitlesWithAniList(t, db, destID, sourceID, 0, 200)

	parts, err := repository.NewSeasonExternalIDRepository(db).ListParts(ctx, destS1, repository.ProviderAniList)
	require.NoError(t, err)
	require.Len(t, parts, 2, "both AniList parts must be present after merge")
	ids := []string{parts[0].ExternalID, parts[1].ExternalID}
	assert.ElementsMatch(t, []string{"100", "200"}, ids)
}

func TestTitleRepository_Merge_AnimeEpisodeOffsetOnCollision(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	// Dest is an anime series with S1 having 13 episodes (1..13).
	destID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Dest Anime", Language: "en", IsPrimary: true}})
	destS1 := testutil.InsertSeason(t, db, destID, 1)
	for ep := 1; ep <= 13; ep++ {
		_, err := db.ExecContext(ctx, `INSERT INTO episodes (season_id, episode) VALUES (?, ?)`, destS1, ep)
		require.NoError(t, err)
	}

	// Source is an anime series with S1 having 13 episodes (1..13).
	sourceID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Source Anime", Language: "en", IsPrimary: true}})
	sourceS1 := testutil.InsertSeason(t, db, sourceID, 1)
	for ep := 1; ep <= 13; ep++ {
		_, err := db.ExecContext(ctx, `INSERT INTO episodes (season_id, episode) VALUES (?, ?)`, sourceS1, ep)
		require.NoError(t, err)
	}

	// Merge source into dest at offset 0 (colliding on S1).
	testutil.MergeTitlesWithAniList(t, db, destID, sourceID, 0, 159322)

	// Dest S1 should now have 26 episodes (1..26).
	var count int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM episodes WHERE season_id = ?`, destS1).Scan(&count)
	require.NoError(t, err)
	assert.Equal(t, 26, count, "episodes from source should be offset and appended to dest season")

	var maxEp int
	err = db.QueryRowContext(ctx, `SELECT MAX(episode) FROM episodes WHERE season_id = ?`, destS1).Scan(&maxEp)
	require.NoError(t, err)
	assert.Equal(t, 26, maxEp)
}

func TestTitleRepository_Merge_DeduplicatesAniListPartOnCollision(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	// Dest has S1 already mapped to AniList part "100".
	destID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Dest", Language: "en", IsPrimary: true}})
	destS1 := testutil.InsertSeason(t, db, destID, 1)
	testutil.InsertSeasonExternalID(t, db, destS1, "anilist", "100")

	// Source also carries "100" → merging must deduplicate.
	sourceID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Source", Language: "en", IsPrimary: true}})
	_ = testutil.InsertSeason(t, db, sourceID, 1)

	testutil.MergeTitlesWithAniList(t, db, destID, sourceID, 0, 100)

	parts, err := repository.NewSeasonExternalIDRepository(db).ListParts(ctx, destS1, repository.ProviderAniList)
	require.NoError(t, err)
	assert.Len(t, parts, 1, "duplicate AniList id must not create a second part")
}

func TestTitleRepository_Merge_NoAniListSkipsStamp(t *testing.T) {
	db := setupTestDB(t)

	destID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Dest", Language: "en", IsPrimary: true}})

	sourceID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Source", Language: "en", IsPrimary: true}})
	_ = testutil.InsertSeason(t, db, sourceID, 1)

	// aniListID = 0 → nothing to stamp.
	testutil.MergeTitlesWithAniList(t, db, destID, sourceID, 0, 0)

	var destS1 int64
	require.NoError(t, db.QueryRow(`SELECT id FROM seasons WHERE title_id = ? AND season_number = 1`, destID).Scan(&destS1))
	got, err := testutil.GetSeasonExternalID(t, db, destS1, "anilist")
	require.NoError(t, err)
	assert.Equal(t, "", got)
}

func TestTitleRepository_Merge_DeletesSource(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	destID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Dest", Language: "en", IsPrimary: true}})

	sourceID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Source", Language: "en", IsPrimary: true}})

	testutil.MergeTitles(t, db, destID, sourceID, 0)

	_, err := repo.GetByID(sourceID)
	assert.Error(t, err)
}

func TestTitleRepository_Merge_SourceHasNoSeasons_CreatesTargetSeason(t *testing.T) {
	db := setupTestDB(t)

	destID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Dest", Language: "en", IsPrimary: true}})
	_ = testutil.InsertSeason(t, db, destID, 1)

	// sourceID has 0 season rows (e.g. an AniList-only title created without TMDB/TVDB episodes).
	sourceID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Source (AniList Only)", Language: "en", IsPrimary: true}})

	// Merge with seasonOffset = 3 (target season 4) and sourceAniListID = 171110.
	testutil.MergeTitlesWithAniList(t, db, destID, sourceID, 3, 171110)

	// Season 4 should be synthesized on destID and stamped with 171110.
	var destS4 int64
	require.NoError(t, db.QueryRow(`SELECT id FROM seasons WHERE title_id = ? AND season_number = 4`, destID).Scan(&destS4))
	got, err := testutil.GetSeasonExternalID(t, db, destS4, "anilist")
	require.NoError(t, err)
	assert.Equal(t, "171110", got)
}

// Reported bug: merging a dropped S2 (source, becomes the newest season) into a
// completed S1 (dest) must make the series dropped, not stay completed.
func TestTitleRepository_Merge_NewestDroppedWins(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	destID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Granblue Fantasy", Language: "en", IsPrimary: true}})
	_ = testutil.InsertSeason(t, db, destID, 1)

	sourceID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Status:      model.TitleStatusDropped,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Granblue Fantasy S2", Language: "en", IsPrimary: true}})
	_ = testutil.InsertSeason(t, db, sourceID, 1) // shifts to dest S2 under offset 1

	testutil.MergeTitles(t, db, destID, sourceID, 1)

	got, err := repo.GetByID(destID)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusDropped, got.Status)
}

// Prequel merge: the source becomes the OLDER season (negative offset), so the
// dest is the newest block. Its watching status must win over the source's
// completed — proving "newest" is resolved by season number, not by source/dest.
func TestTitleRepository_Merge_NewestResolvedBySeasonNumber(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	destID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Dest S2", Language: "en", IsPrimary: true}})
	_ = testutil.InsertSeason(t, db, destID, 2)

	sourceID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Source S2", Language: "en", IsPrimary: true}})
	_ = testutil.InsertSeason(t, db, sourceID, 2) // offset -1 → becomes S1 (older)

	testutil.MergeTitles(t, db, destID, sourceID, -1)

	got, err := repo.GetByID(destID)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusWatching, got.Status)
}

func TestTitleRepository_Merge_MoviePreservesWatchMinutesAndNoSeasons(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	t.Run("preserves source watch_events and runtime watch minutes without creating seasons", func(t *testing.T) {
		runtime := 120
		destID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2010,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
			Runtime:     &runtime,
		}, []model.TitleName{{Name: "Inception", Language: "en", IsPrimary: true}})

		sourceID := testutil.CreateTitle(t, db, &model.Title{
			Type:              model.TitleTypeMovie,
			Year:              2010,
			Status:            model.TitleStatusCompleted,
			MatchStatus:       model.MatchStatusUnconfirmed,
			Runtime:           &runtime,
			TotalWatchMinutes: 120,
		}, []model.TitleName{{Name: "Inception", Language: "en", IsPrimary: true}})
		_, err := db.Exec(`INSERT INTO watch_events (title_id, source, created_at) VALUES (?, 'jellyfin', '2026-01-10 20:00:00')`, sourceID)
		require.NoError(t, err)

		testutil.MergeTitles(t, db, destID, sourceID, 0)

		got, err := repo.GetByID(destID)
		require.NoError(t, err)
		assert.Equal(t, model.TitleStatusCompleted, got.Status)
		assert.Equal(t, 120, got.TotalWatchMinutes)
		assert.Equal(t, 1, got.WatchCount)

		var seasonCount int
		require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM seasons WHERE title_id = ?`, destID).Scan(&seasonCount))
		assert.Equal(t, 0, seasonCount, "movie merge must never create season rows")
	})

	t.Run("preserves legacy total_watch_minutes when watch_events or runtime are absent", func(t *testing.T) {
		destID := testutil.CreateTitle(t, db, &model.Title{
			Type:              model.TitleTypeMovie,
			Year:              2014,
			Status:            model.TitleStatusCompleted,
			MatchStatus:       model.MatchStatusConfirmed,
			TotalWatchMinutes: 169,
		}, []model.TitleName{{Name: "Interstellar", Language: "en", IsPrimary: true}})

		sourceID := testutil.CreateTitle(t, db, &model.Title{
			Type:              model.TitleTypeMovie,
			Year:              2014,
			Status:            model.TitleStatusPlanToWatch,
			MatchStatus:       model.MatchStatusUnconfirmed,
			TotalWatchMinutes: 0,
		}, []model.TitleName{{Name: "Interstellar", Language: "en", IsPrimary: true}})

		testutil.MergeTitles(t, db, destID, sourceID, 0)

		got, err := repo.GetByID(destID)
		require.NoError(t, err)
		assert.Equal(t, 169, got.TotalWatchMinutes)
	})

	t.Run("uses max of combined watch_event minutes and stored totals", func(t *testing.T) {
		runtime := 95
		destID := testutil.CreateTitle(t, db, &model.Title{
			Type:              model.TitleTypeMovie,
			Year:              2015,
			Status:            model.TitleStatusCompleted,
			MatchStatus:       model.MatchStatusConfirmed,
			Runtime:           &runtime,
			TotalWatchMinutes: 95,
		}, []model.TitleName{{Name: "Movie Rewatched", Language: "en", IsPrimary: true}})
		_, err := db.Exec(`INSERT INTO watch_events (title_id, source, created_at) VALUES (?, 'manual', '2025-01-01 20:00:00')`, destID)
		require.NoError(t, err)

		sourceID := testutil.CreateTitle(t, db, &model.Title{
			Type:              model.TitleTypeMovie,
			Year:              2015,
			Status:            model.TitleStatusCompleted,
			MatchStatus:       model.MatchStatusUnconfirmed,
			Runtime:           &runtime,
			TotalWatchMinutes: 95,
		}, []model.TitleName{{Name: "Movie Rewatched", Language: "en", IsPrimary: true}})
		_, err = db.Exec(`INSERT INTO watch_events (title_id, source, created_at) VALUES (?, 'jellyfin', '2026-01-01 20:00:00')`, sourceID)
		require.NoError(t, err)

		testutil.MergeTitles(t, db, destID, sourceID, 0)

		got, err := repo.GetByID(destID)
		require.NoError(t, err)
		assert.Equal(t, 2, got.WatchCount)
		assert.Equal(t, 190, got.TotalWatchMinutes)
	})
}

func TestTitleRepository_Merge_MovieStatusReconciliation(t *testing.T) {
	cases := []struct {
		name string
		dest model.TitleStatus
		src  model.TitleStatus
		want model.TitleStatus
	}{
		{"completed beats dropped", model.TitleStatusDropped, model.TitleStatusCompleted, model.TitleStatusCompleted},
		{"completed beats plan_to_watch", model.TitleStatusCompleted, model.TitleStatusPlanToWatch, model.TitleStatusCompleted},
		{"dropped beats watching", model.TitleStatusWatching, model.TitleStatusDropped, model.TitleStatusDropped},
		{"watching beats plan_to_watch", model.TitleStatusPlanToWatch, model.TitleStatusWatching, model.TitleStatusWatching},
		{"both plan_to_watch stays plan_to_watch", model.TitleStatusPlanToWatch, model.TitleStatusPlanToWatch, model.TitleStatusPlanToWatch},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := setupTestDB(t)
			repo := repository.NewTitleRepository(db)

			destID := testutil.CreateTitle(t, db, &model.Title{
				Type:        model.TitleTypeMovie,
				Year:        2020,
				Status:      tc.dest,
				MatchStatus: model.MatchStatusConfirmed,
			}, []model.TitleName{{Name: "Movie", Language: "en", IsPrimary: true}})
			srcID := testutil.CreateTitle(t, db, &model.Title{
				Type:        model.TitleTypeMovie,
				Year:        2020,
				Status:      tc.src,
				MatchStatus: model.MatchStatusUnconfirmed,
			}, []model.TitleName{{Name: "Movie", Language: "en", IsPrimary: true}})

			testutil.MergeTitles(t, db, destID, srcID, 0)

			got, err := repo.GetByID(destID)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got.Status)
		})
	}
}

func TestTitleRepository_Merge_TransfersExtendedMetadataViaCoalesce(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	destID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2022,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Target Movie", Language: "en", IsPrimary: true}})

	releaseDate := "2022-05-15"
	credits := `[{"name":"Jane Doe","role":"Director"}]`
	tmdbRating := 8.3
	anilistRating := 85
	simklID := int64(777001)
	simklSlug := "target-movie-2022"
	sourceID := testutil.CreateTitle(t, db, &model.Title{
		Type:          model.TitleTypeMovie,
		Year:          2022,
		Status:        model.TitleStatusPlanToWatch,
		MatchStatus:   model.MatchStatusUnconfirmed,
		ReleaseDate:   &releaseDate,
		Credits:       &credits,
		TMDBRating:    &tmdbRating,
		AniListRating: &anilistRating,
		SimklID:       &simklID,
		SimklSlug:     &simklSlug,
	}, []model.TitleName{{Name: "Source Movie", Language: "en", IsPrimary: true}})
	testutil.UpdateTitle(t, db, sourceID, repository.TitleUpdate{SetDownloadedAt: true})

	testutil.MergeTitles(t, db, destID, sourceID, 0)

	got, err := repo.GetByID(destID)
	require.NoError(t, err)
	require.NotNil(t, got.DownloadedAt)
	require.NotNil(t, got.ReleaseDate)
	assert.Equal(t, releaseDate, *got.ReleaseDate)
	require.NotNil(t, got.Credits)
	assert.Equal(t, credits, *got.Credits)
	require.NotNil(t, got.TMDBRating)
	assert.InDelta(t, tmdbRating, *got.TMDBRating, 0.001)
	require.NotNil(t, got.AniListRating)
	assert.Equal(t, anilistRating, *got.AniListRating)
	require.NotNil(t, got.SimklID)
	assert.Equal(t, simklID, *got.SimklID)
	require.NotNil(t, got.SimklSlug)
	assert.Equal(t, simklSlug, *got.SimklSlug)

	// Preserves existing non-NULL dest values over source values.
	destRelease := "2020-01-01"
	destCredits := `[{"name":"Dest Director","role":"Director"}]`
	destTMDB := 9.1
	destAniList := 92
	var destSimkl int64 = 111
	destSlug := "dest-slug"
	d2 := testutil.CreateTitle(t, db, &model.Title{
		Type:          model.TitleTypeMovie,
		Year:          2020,
		Status:        model.TitleStatusCompleted,
		MatchStatus:   model.MatchStatusConfirmed,
		ReleaseDate:   &destRelease,
		Credits:       &destCredits,
		TMDBRating:    &destTMDB,
		AniListRating: &destAniList,
		SimklID:       &destSimkl,
		SimklSlug:     &destSlug,
	}, []model.TitleName{{Name: "Keep Dest", Language: "en", IsPrimary: true}})
	srcRelease := "2020-12-31"
	srcCredits := `[{"name":"Src Director","role":"Director"}]`
	srcTMDB := 5.0
	srcAniList := 50
	var srcSimkl int64 = 222
	srcSlug := "src-slug"
	s2 := testutil.CreateTitle(t, db, &model.Title{
		Type:          model.TitleTypeMovie,
		Year:          2020,
		Status:        model.TitleStatusPlanToWatch,
		MatchStatus:   model.MatchStatusUnconfirmed,
		ReleaseDate:   &srcRelease,
		Credits:       &srcCredits,
		TMDBRating:    &srcTMDB,
		AniListRating: &srcAniList,
		SimklID:       &srcSimkl,
		SimklSlug:     &srcSlug,
	}, []model.TitleName{{Name: "Keep Dest", Language: "en", IsPrimary: true}})
	testutil.MergeTitles(t, db, d2, s2, 0)

	got2, err := repo.GetByID(d2)
	require.NoError(t, err)
	assert.Equal(t, destRelease, *got2.ReleaseDate)
	assert.Equal(t, destCredits, *got2.Credits)
	assert.InDelta(t, destTMDB, *got2.TMDBRating, 0.001)
	assert.Equal(t, destAniList, *got2.AniListRating)
	assert.Equal(t, destSimkl, *got2.SimklID)
	assert.Equal(t, destSlug, *got2.SimklSlug)
}

func TestTitleRepository_Merge_SeriesZeroSeasonsZeroOffsetDoesNotSynthesizeSeason(t *testing.T) {
	db := setupTestDB(t)

	destID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2024,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Dest Series", Language: "en", IsPrimary: true}})

	sourceID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2024,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusUnconfirmed,
	}, []model.TitleName{{Name: "Source Series", Language: "en", IsPrimary: true}})

	testutil.MergeTitles(t, db, destID, sourceID, 0)

	var seasonCount int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM seasons WHERE title_id = ?`, destID).Scan(&seasonCount))
	assert.Equal(t, 0, seasonCount, "must not synthesize season row when source has 0 seasons, offset=0, and no AniList IDs")
}

func TestTitleRepository_SimklIDRoundTrip(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	simklID := int64(123456)
	simklSlug := "breaking-bad-2008"

	id := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2008,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		SimklID:     &simklID,
		SimklSlug:   &simklSlug,
	}, []model.TitleName{{Name: "Breaking Bad", Language: "en", IsPrimary: true}})

	got, err := repo.GetByID(id)
	require.NoError(t, err)
	require.NotNil(t, got.SimklID, "SimklID should round-trip through Create/GetByID")
	assert.Equal(t, simklID, *got.SimklID)
	require.NotNil(t, got.SimklSlug, "SimklSlug should round-trip through Create/GetByID")
	assert.Equal(t, simklSlug, *got.SimklSlug)

	// Update via TitleUpdate — both fields writable
	newID := int64(999)
	newSlug := "breaking-bad-updated"
	testutil.UpdateTitle(t, db, id, repository.TitleUpdate{
		SimklID:   &newID,
		SimklSlug: &newSlug,
	})

	got2, err := repo.GetByID(id)
	require.NoError(t, err)
	require.NotNil(t, got2.SimklID)
	assert.Equal(t, newID, *got2.SimklID)
	require.NotNil(t, got2.SimklSlug)
	assert.Equal(t, newSlug, *got2.SimklSlug)
}

func TestTitleRepository_SimklID_NilWhenAbsent(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	id := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2011,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		// SimklID and SimklSlug deliberately omitted
	}, []model.TitleName{{Name: "Game of Thrones", Language: "en", IsPrimary: true}})

	got, err := repo.GetByID(id)
	require.NoError(t, err)
	assert.Nil(t, got.SimklID, "SimklID should be nil when not set")
	assert.Nil(t, got.SimklSlug, "SimklSlug should be nil when not set")
}

func ptr[T any](v T) *T { return &v }

func TestTitleRepo_WatchProvidersRoundTrip(t *testing.T) {
	db := setupTestDB(t)
	id := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2016,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Test Series", Language: "en", IsPrimary: true}})

	providers := `[{"id":119,"name":"Amazon Prime Video"},{"id":8,"name":"Netflix"}]`
	err := database.WithTxContext(context.Background(), db, func(tx *sql.Tx) error {
		return repository.NewTitleWriter(tx).Update(context.Background(), id, repository.TitleUpdate{WatchProviders: &providers})
	})
	require.NoError(t, err)

	got, err := repository.NewTitleRepository(db).GetByID(id)
	require.NoError(t, err)
	require.Len(t, got.WatchProviders, 2)
	assert.Equal(t, int64(119), got.WatchProviders[0].ID)
	assert.Equal(t, "Amazon Prime Video", got.WatchProviders[0].Name)
}

func TestTitleRepo_ContinueWatching_IncludesProviders(t *testing.T) {
	db := setupTestDB(t)
	sonarrID := int64(42)
	id := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Year:        2016,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		SonarrID:    &sonarrID,
	}, []model.TitleName{{Name: "Test Series", Language: "en", IsPrimary: true}})

	// One season, one unwatched episode so the title qualifies for continue-watching.
	s := testutil.GetOrCreateSeason(t, db, id, 1)
	testutil.SeedEpisode(t, db, s.ID, 1, "2020-01-01", false)

	providers := `[{"id":119,"name":"Amazon Prime Video"}]`
	err := database.WithTxContext(context.Background(), db, func(tx *sql.Tx) error {
		return repository.NewTitleWriter(tx).Update(context.Background(), id, repository.TitleUpdate{WatchProviders: &providers})
	})
	require.NoError(t, err)

	items, err := repository.NewTitleRepository(db).ListContinueWatching()
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Len(t, items[0].WatchProviders, 1)
	assert.Equal(t, int64(119), items[0].WatchProviders[0].ID)
	assert.True(t, items[0].IsAnime)
	require.NotNil(t, items[0].SonarrID)
	assert.Equal(t, int64(42), *items[0].SonarrID)
	require.NotNil(t, items[0].NextEpisode)
	assert.Equal(t, 1, items[0].NextEpisode.SeasonNumber)
	assert.Equal(t, 1, items[0].NextEpisode.Episode)
}

func TestTitleRepo_ContinueWatching_NextEpisodeMultipleSeasons(t *testing.T) {
	db := setupTestDB(t)
	id := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2022,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Multi Season Show", Language: "en", IsPrimary: true}})

	s1 := testutil.GetOrCreateSeason(t, db, id, 1)
	testutil.SeedEpisode(t, db, s1.ID, 1, "2022-01-01", true)
	testutil.SeedEpisode(t, db, s1.ID, 2, "2022-01-08", true)

	s2 := testutil.GetOrCreateSeason(t, db, id, 2)
	testutil.SeedEpisode(t, db, s2.ID, 1, "2023-01-01", false)
	testutil.SeedEpisode(t, db, s2.ID, 2, "2023-01-08", false)

	items, err := repository.NewTitleRepository(db).ListContinueWatching()
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, 2, items[0].WatchedEpisodes)
	assert.Equal(t, 4, items[0].TotalEpisodes)
	require.NotNil(t, items[0].NextEpisode)
	assert.Equal(t, 2, items[0].NextEpisode.SeasonNumber)
	assert.Equal(t, 1, items[0].NextEpisode.Episode)
}

func TestTitleRepo_NextEpisode_IsTBA(t *testing.T) {
	db := setupTestDB(t)
	id := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2024,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Dan Da Dan Test", Language: "en", IsPrimary: true}})

	s1 := testutil.GetOrCreateSeason(t, db, id, 1)
	testutil.SeedEpisode(t, db, s1.ID, 1, "2024-10-04", true)

	s2 := testutil.GetOrCreateSeason(t, db, id, 2)
	testutil.UpsertEpisodesBatch(t, db, s2.ID, []repository.EpisodeUpsert{
		{EpisodeNumber: 1, Name: "TBA", AirDate: "2024-01-01"},
	})

	// 1. In List (via populateRelationsBulkLight)
	res, err := repository.NewTitleRepository(db).List(repository.TitleFilter{})
	require.NoError(t, err)
	require.Len(t, res.Titles, 1)
	require.NotNil(t, res.Titles[0].NextEpisode)
	assert.True(t, res.Titles[0].NextEpisode.IsTBA, "NextEpisode should have IsTBA=true for TBA episode")
	require.NotNil(t, res.Titles[0].NextEpisode.Name)
	assert.Equal(t, "TBA", *res.Titles[0].NextEpisode.Name)

	// 2. In ListContinueWatching
	cwItems, err := repository.NewTitleRepository(db).ListContinueWatching()
	require.NoError(t, err)
	require.Len(t, cwItems, 1)
	require.NotNil(t, cwItems[0].NextEpisode)
	assert.True(t, cwItems[0].NextEpisode.IsTBA, "ContinueWatching NextEpisode should have IsTBA=true")
}

func TestTitleRepo_NextEpisode_UnairedFutureAirDate(t *testing.T) {
	db := setupTestDB(t)
	// Simulate "The Pitt": Season 1 & 2 watched, Season 3 Episode 1 has future air date with a non-TBA name.
	id := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2025,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "The Pitt Test", Language: "en", IsPrimary: true}})

	s1 := testutil.GetOrCreateSeason(t, db, id, 1)
	testutil.SeedEpisode(t, db, s1.ID, 1, "2025-01-01", true)

	s2 := testutil.GetOrCreateSeason(t, db, id, 2)
	testutil.SeedEpisode(t, db, s2.ID, 1, "2025-06-01", true)

	s3 := testutil.GetOrCreateSeason(t, db, id, 3)
	testutil.UpsertEpisodesBatch(t, db, s3.ID, []repository.EpisodeUpsert{
		{EpisodeNumber: 1, Name: "7:00 A.M.", AirDate: "2099-01-01"},
	})

	res, err := repository.NewTitleRepository(db).List(repository.TitleFilter{})
	require.NoError(t, err)
	require.Len(t, res.Titles, 1)
	assert.True(t, res.Titles[0].CaughtUp, "Series should be caught up as all aired episodes are watched")
	require.NotNil(t, res.Titles[0].NextEpisode)
	assert.Equal(t, 3, res.Titles[0].NextEpisode.SeasonNumber)
	assert.Equal(t, 1, res.Titles[0].NextEpisode.Episode)
	assert.Equal(t, "7:00 A.M.", *res.Titles[0].NextEpisode.Name)
	assert.True(t, res.Titles[0].NextEpisode.IsTBA, "Future unaired episode should have IsTBA=true")
}

func TestTitleRepo_Upcoming_IncludesProviders(t *testing.T) {
	db := setupTestDB(t)
	nextAirDate := "2099-01-01"
	sonarrID := int64(99)
	id := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Year:        2024,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		NextAirDate: &nextAirDate,
		SonarrID:    &sonarrID,
	}, []model.TitleName{{Name: "Upcoming Series", Language: "en", IsPrimary: true}})

	providers := `[{"id":8,"name":"Netflix"}]`
	err := database.WithTxContext(context.Background(), db, func(tx *sql.Tx) error {
		return repository.NewTitleWriter(tx).Update(context.Background(), id, repository.TitleUpdate{WatchProviders: &providers})
	})
	require.NoError(t, err)

	items, err := repository.NewTitleRepository(db).ListUpcoming("2025-01-01")
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Len(t, items[0].WatchProviders, 1)
	assert.Equal(t, int64(8), items[0].WatchProviders[0].ID)
	assert.Equal(t, "Netflix", items[0].WatchProviders[0].Name)
	assert.True(t, items[0].IsAnime)
	require.NotNil(t, items[0].SonarrID)
	assert.Equal(t, int64(99), *items[0].SonarrID)
}

func TestTitleRepository_List_FilterByOriginCountry(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	kr, jp, us := "KR", "JP", "US"

	idKR := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "K Drama", Language: "en", IsPrimary: true}})
	idJP := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "JP Film", Language: "en", IsPrimary: true}})
	idUS := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "US Show", Language: "en", IsPrimary: true}})

	testutil.UpdateTitle(t, db, idKR, repository.TitleUpdate{OriginCountry: &kr})
	testutil.UpdateTitle(t, db, idJP, repository.TitleUpdate{OriginCountry: &jp})
	testutil.UpdateTitle(t, db, idUS, repository.TitleUpdate{OriginCountry: &us})

	result, err := repo.List(repository.TitleFilter{OriginCountries: []string{"KR", "JP"}})
	require.NoError(t, err)
	assert.Equal(t, 2, result.Total)
	names := []string{result.Titles[0].PrimaryName(), result.Titles[1].PrimaryName()}
	assert.ElementsMatch(t, []string{"K Drama", "JP Film"}, names)
}

func TestTitleRepository_List_FilterByRatingMinimums(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	great, mid := 9, 6
	tmdbRating := 8.5
	unratedTMDB := 9.0
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, MyRating: &great, TMDBRating: &tmdbRating}, []model.TitleName{{Name: "Great", Language: "en", IsPrimary: true}})
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, MyRating: &mid, TMDBRating: &tmdbRating}, []model.TitleName{{Name: "Mid", Language: "en", IsPrimary: true}})
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, TMDBRating: &unratedTMDB}, []model.TitleName{{Name: "Unrated", Language: "en", IsPrimary: true}})

	min := 8
	result, err := repo.List(repository.TitleFilter{MyRatingMin: &min})
	require.NoError(t, err)
	require.Len(t, result.Titles, 1) // only "Great"; NULL my_rating excluded
	assert.Equal(t, "Great", result.Titles[0].PrimaryName())
}

func TestTitleWriter_Update_ConvertToMovie_PurgesSeasons(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	seriesStatus := model.SeriesStatusEnded
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:         model.TitleTypeSeries,
		Status:       model.TitleStatusCompleted,
		MatchStatus:  model.MatchStatusConfirmed,
		SeriesStatus: &seriesStatus,
	}, []model.TitleName{{Name: "Anime Series", Language: "en", IsPrimary: true}})

	seasonID := testutil.InsertSeason(t, db, titleID, 1)
	_ = testutil.GetOrCreateEpisode(t, db, seasonID, 1)

	// Convert to movie
	movieType := model.TitleTypeMovie
	testutil.UpdateTitle(t, db, titleID, repository.TitleUpdate{
		Type: &movieType,
	})

	// Verify in DB that seasons and episodes were purged
	var seasonCount int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM seasons WHERE title_id = ?`, titleID).Scan(&seasonCount))
	assert.Equal(t, 0, seasonCount)

	var epCount int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM episodes WHERE season_id = ?`, seasonID).Scan(&epCount))
	assert.Equal(t, 0, epCount)

	// Verify GetByID returns movie without seasons and with series_status cleared
	got, err := repo.GetByID(titleID)
	require.NoError(t, err)
	assert.Equal(t, model.TitleTypeMovie, got.Type)
	assert.Nil(t, got.SeriesStatus)
	assert.Empty(t, got.Seasons)
}

func TestTitleRepository_PersonalNotes(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2025,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Notes Test", Language: "en", IsPrimary: true}})

	// Initially nil
	got, err := repo.GetByID(titleID)
	require.NoError(t, err)
	assert.Nil(t, got.PersonalNotes)

	// Set notes
	notes := "Must watch director's cut. Recommended by Alice."
	testutil.UpdateTitle(t, db, titleID, repository.TitleUpdate{
		PersonalNotes: &notes,
	})

	got, err = repo.GetByID(titleID)
	require.NoError(t, err)
	require.NotNil(t, got.PersonalNotes)
	assert.Equal(t, notes, *got.PersonalNotes)

	// Clear notes
	testutil.UpdateTitle(t, db, titleID, repository.TitleUpdate{
		ClearPersonalNotes: true,
	})

	got, err = repo.GetByID(titleID)
	require.NoError(t, err)
	assert.Nil(t, got.PersonalNotes)
}

func TestTitleRepository_ListAllForRefresh_Order(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	ctx := context.Background()

	// Title 1: refreshed 1 hour ago
	t1 := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2020,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Title 1", Language: "en", IsPrimary: true}})
	_ = database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		return repository.NewTitleWriter(tx).MarkRefreshed(ctx, t1, time.Now().UTC().Add(-1*time.Hour))
	})

	// Title 2: never refreshed (last_refreshed_at is NULL)
	t2 := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2021,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Title 2", Language: "en", IsPrimary: true}})

	// Title 3: refreshed 5 hours ago (older than Title 1)
	t3 := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2022,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Title 3", Language: "en", IsPrimary: true}})
	_ = database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		return repository.NewTitleWriter(tx).MarkRefreshed(ctx, t3, time.Now().UTC().Add(-5*time.Hour))
	})

	titles, err := repo.ListAllForRefresh(ctx)
	require.NoError(t, err)
	require.Len(t, titles, 3)

	// Expect order: NULL first (Title 2), then oldest (Title 3), then newest (Title 1)
	assert.Equal(t, t2, titles[0].ID)
	assert.Equal(t, t3, titles[1].ID)
	assert.Equal(t, t1, titles[2].ID)
}

func TestTitleRepository_SonarrDeletedAt(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)
	ctx := context.Background()

	sonarrID := int64(101)
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2024,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		SonarrID:    &sonarrID,
	}, []model.TitleName{{Name: "Sonarr Delete Test", Language: "en", IsPrimary: true}})

	// Initially nil
	got, err := repo.GetByID(titleID)
	require.NoError(t, err)
	assert.Nil(t, got.SonarrDeletedAt)

	// Set SonarrDeletedAt and clear SonarrID
	err = database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		return repository.NewTitleWriter(tx).Update(ctx, titleID, repository.TitleUpdate{
			ClearSonarrID:      true,
			SetSonarrDeletedAt: true,
		})
	})
	require.NoError(t, err)

	got, err = repo.GetByID(titleID)
	require.NoError(t, err)
	assert.Nil(t, got.SonarrID)
	require.NotNil(t, got.SonarrDeletedAt)

	// Verify List query also retrieves SonarrDeletedAt
	listRes, err := repo.List(repository.TitleFilter{Limit: 10})
	require.NoError(t, err)
	require.NotEmpty(t, listRes.Titles)
	assert.NotNil(t, listRes.Titles[0].SonarrDeletedAt)

	// Clear SonarrDeletedAt
	err = database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		return repository.NewTitleWriter(tx).Update(ctx, titleID, repository.TitleUpdate{
			ClearSonarrDeletedAt: true,
		})
	})
	require.NoError(t, err)

	got, err = repo.GetByID(titleID)
	require.NoError(t, err)
	assert.Nil(t, got.SonarrDeletedAt)
}

func TestTitleWriter_EnsureAnimeAndAniListIDBySeason(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	repo := repository.NewTitleRepository(db)

	t.Run("nominal sets anime flag and anilist id when empty", func(t *testing.T) {
		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			IsAnime:     false,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Series A", Language: "en", IsPrimary: true}})

		var seasonID int64
		require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
			s, err := repository.NewSeasonWriter(tx).GetOrCreate(ctx, titleID, 1)
			if err != nil {
				return err
			}
			seasonID = s.ID
			return nil
		}))

		require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
			return repository.NewTitleWriter(tx).EnsureAnimeAndAniListIDBySeason(ctx, seasonID, "12345")
		}))

		got, err := repo.GetByID(titleID)
		require.NoError(t, err)
		assert.True(t, got.IsAnime)
		require.NotNil(t, got.AniListID)
		assert.Equal(t, int64(12345), *got.AniListID)
	})

	t.Run("coalesce preserves existing anilist id", func(t *testing.T) {
		existingID := int64(99999)
		titleID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			IsAnime:     false,
			AniListID:   &existingID,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Series B", Language: "en", IsPrimary: true}})

		var seasonID int64
		require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
			s, err := repository.NewSeasonWriter(tx).GetOrCreate(ctx, titleID, 1)
			if err != nil {
				return err
			}
			seasonID = s.ID
			return nil
		}))

		require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
			return repository.NewTitleWriter(tx).EnsureAnimeAndAniListIDBySeason(ctx, seasonID, "54321")
		}))

		got, err := repo.GetByID(titleID)
		require.NoError(t, err)
		assert.True(t, got.IsAnime)
		require.NotNil(t, got.AniListID)
		assert.Equal(t, existingID, *got.AniListID, "COALESCE should retain existing anilist_id")
	})

	t.Run("non-existent season does not error", func(t *testing.T) {
		require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
			return repository.NewTitleWriter(tx).EnsureAnimeAndAniListIDBySeason(ctx, 999999, "12345")
		}))
	})
}

func TestListContinueWatching_SagaSmartNextUp(t *testing.T) {
	ctx := context.Background()

	t.Run("nominal movie sequel in plan_to_watch is surfaced", func(t *testing.T) {
		db := setupTestDB(t)

		srcID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2008,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Iron Man", Language: "en", IsPrimary: true}})

		sequelID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2010,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      ptr(int64(200)),
		}, []model.TitleName{{Name: "Iron Man 2", Language: "en", IsPrimary: true}})

		require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
			return repository.NewTitleRelationWriter(tx).UpsertBatch(ctx, srcID, []model.TitleRelation{
				{
					TitleID:      srcID,
					ExternalID:   200,
					Provider:     "tmdb",
					RelationType: model.RelationSequel,
					Format:       "MOVIE",
					Title:        "Iron Man 2",
					SortOrder:    1,
				},
			})
		}))

		items, err := repository.NewTitleRepository(db).ListContinueWatching()
		require.NoError(t, err)
		require.Len(t, items, 1)
		assert.Equal(t, sequelID, items[0].ID)
		assert.True(t, items[0].IsSagaNextUp)
		assert.Equal(t, "Iron Man", items[0].SagaSourceTitle)
		assert.Equal(t, srcID, items[0].SagaSourceID)
	})

	t.Run("nominal series sequel in plan_to_watch with aired episode is surfaced", func(t *testing.T) {
		db := setupTestDB(t)

		srcID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2009,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Bakemonogatari", Language: "en", IsPrimary: true}})

		sequelID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2012,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
			AniListID:   ptr(int64(11597)),
		}, []model.TitleName{{Name: "Nisemonogatari", Language: "en", IsPrimary: true}})

		s1 := testutil.GetOrCreateSeason(t, db, sequelID, 1)
		testutil.SeedEpisode(t, db, s1.ID, 1, "2012-01-08", false)

		require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
			return repository.NewTitleRelationWriter(tx).UpsertBatch(ctx, srcID, []model.TitleRelation{
				{
					TitleID:      srcID,
					ExternalID:   11597,
					Provider:     "anilist",
					RelationType: model.RelationSequel,
					Format:       "TV",
					Title:        "Nisemonogatari",
					SortOrder:    1,
				},
			})
		}))

		items, err := repository.NewTitleRepository(db).ListContinueWatching()
		require.NoError(t, err)
		require.Len(t, items, 1)
		assert.Equal(t, sequelID, items[0].ID)
		assert.True(t, items[0].IsSagaNextUp)
		assert.Equal(t, "Bakemonogatari", items[0].SagaSourceTitle)
		assert.Equal(t, srcID, items[0].SagaSourceID)
		require.NotNil(t, items[0].NextEpisode)
		assert.Equal(t, 1, items[0].NextEpisode.Episode)
		assert.Equal(t, 1, items[0].TotalEpisodes)
		assert.Equal(t, 0, items[0].WatchedEpisodes)
	})

	t.Run("disabled setting suppresses saga next up", func(t *testing.T) {
		db := setupTestDB(t)
		testutil.SetSetting(t, db, repository.SettingKeySagaChronologicalNextUp, "false")

		srcID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2008,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Iron Man", Language: "en", IsPrimary: true}})

		_ = testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2010,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      ptr(int64(200)),
		}, []model.TitleName{{Name: "Iron Man 2", Language: "en", IsPrimary: true}})

		require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
			return repository.NewTitleRelationWriter(tx).UpsertBatch(ctx, srcID, []model.TitleRelation{
				{
					TitleID:      srcID,
					ExternalID:   200,
					Provider:     "tmdb",
					RelationType: model.RelationSequel,
					Format:       "MOVIE",
					Title:        "Iron Man 2",
					SortOrder:    1,
				},
			})
		}))

		items, err := repository.NewTitleRepository(db).ListContinueWatching()
		require.NoError(t, err)
		assert.Empty(t, items)
	})

	t.Run("deduplication when sequel is already in watching", func(t *testing.T) {
		db := setupTestDB(t)

		srcID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2008,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Breaking Bad", Language: "en", IsPrimary: true}})

		sequelID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2015,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      ptr(int64(600)),
		}, []model.TitleName{{Name: "Better Call Saul", Language: "en", IsPrimary: true}})

		s1 := testutil.GetOrCreateSeason(t, db, sequelID, 1)
		testutil.SeedEpisode(t, db, s1.ID, 1, "2015-02-08", false)

		require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
			return repository.NewTitleRelationWriter(tx).UpsertBatch(ctx, srcID, []model.TitleRelation{
				{
					TitleID:      srcID,
					ExternalID:   600,
					Provider:     "tmdb",
					RelationType: model.RelationSpinOff,
					Format:       "TV",
					Title:        "Better Call Saul",
					SortOrder:    1,
				},
			})
		}))

		items, err := repository.NewTitleRepository(db).ListContinueWatching()
		require.NoError(t, err)
		require.Len(t, items, 1, "sequel should appear only once (as standard watching)")
		assert.Equal(t, sequelID, items[0].ID)
		assert.False(t, items[0].IsSagaNextUp)
	})

	t.Run("already completed relation is excluded", func(t *testing.T) {
		db := setupTestDB(t)

		srcID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2008,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Iron Man", Language: "en", IsPrimary: true}})

		_ = testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2010,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      ptr(int64(200)),
		}, []model.TitleName{{Name: "Iron Man 2", Language: "en", IsPrimary: true}})

		require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
			return repository.NewTitleRelationWriter(tx).UpsertBatch(ctx, srcID, []model.TitleRelation{
				{
					TitleID:      srcID,
					ExternalID:   200,
					Provider:     "tmdb",
					RelationType: model.RelationSequel,
					Format:       "MOVIE",
					Title:        "Iron Man 2",
					SortOrder:    1,
				},
			})
		}))

		items, err := repository.NewTitleRepository(db).ListContinueWatching()
		require.NoError(t, err)
		assert.Empty(t, items)
	})
}

func TestTitleRepository_ListRatedTitles(t *testing.T) {
	ctx := context.Background()
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	t.Run("empty repository returns empty slice", func(t *testing.T) {
		titles, err := repo.ListRatedTitles(ctx)
		require.NoError(t, err)
		assert.Empty(t, titles)
	})

	t.Run("returns only titles with positive rating", func(t *testing.T) {
		rating8 := 8
		rating4 := 4

		id1 := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2021,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			MyRating:    &rating8,
			TMDBID:      ptr(int64(101)),
			IMDBID:      ptr("tt101"),
		}, []model.TitleName{{Name: "Rated Movie", Language: "en", IsPrimary: true}})

		id2 := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2022,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			MyRating:    &rating4,
			TVDBID:      ptr(int64(202)),
		}, []model.TitleName{{Name: "Rated Series", Language: "en", IsPrimary: true}})

		// Unrated title (nil rating)
		_ = testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2020,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Unrated Movie", Language: "en", IsPrimary: true}})

		titles, err := repo.ListRatedTitles(ctx)
		require.NoError(t, err)
		require.Len(t, titles, 2)

		assert.Equal(t, id1, titles[0].ID)
		assert.Equal(t, "Rated Movie", titles[0].PrimaryName())
		assert.Equal(t, &rating8, titles[0].MyRating)
		assert.Equal(t, ptr(int64(101)), titles[0].TMDBID)
		assert.Equal(t, ptr("tt101"), titles[0].IMDBID)

		assert.Equal(t, id2, titles[1].ID)
		assert.Equal(t, "Rated Series", titles[1].PrimaryName())
		assert.Equal(t, &rating4, titles[1].MyRating)
		assert.Equal(t, ptr(int64(202)), titles[1].TVDBID)
	})
}

type creditsTestInvalidator struct {
	mu   sync.Mutex
	tags [][]string
}

func (i *creditsTestInvalidator) Invalidate(tags ...string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.tags = append(i.tags, tags)
}

func TestTitleRepository_CreditsRefreshedAt(t *testing.T) {
	ctx := context.Background()

	t.Run("migration 053 up and down roundtrip", func(t *testing.T) {
		db, _, err := database.Open(":memory:")
		require.NoError(t, err)
		defer db.Close()

		require.NoError(t, database.Migrate(db))
		var colName string
		err = db.QueryRow(`SELECT name FROM pragma_table_info('titles') WHERE name = 'credits_refreshed_at'`).Scan(&colName)
		require.NoError(t, err)
		assert.Equal(t, "credits_refreshed_at", colName)

		require.NoError(t, database.MigrateTo(db, 52))
		err = db.QueryRow(`SELECT name FROM pragma_table_info('titles') WHERE name = 'credits_refreshed_at'`).Scan(&colName)
		assert.ErrorIs(t, err, sql.ErrNoRows)

		require.NoError(t, database.Migrate(db))
		err = db.QueryRow(`SELECT name FROM pragma_table_info('titles') WHERE name = 'credits_refreshed_at'`).Scan(&colName)
		require.NoError(t, err)
	})

	t.Run("update and clear via TitleWriter.Update read via GetByID and ListAll", func(t *testing.T) {
		db := setupTestDB(t)
		repo := repository.NewTitleRepository(db)

		id := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2024,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}})

		got, err := repo.GetByID(id)
		require.NoError(t, err)
		assert.Nil(t, got.CreditsRefreshedAt)

		ts := time.Date(2026, 6, 15, 10, 30, 0, 0, time.UTC)
		testutil.UpdateTitle(t, db, id, repository.TitleUpdate{
			CreditsRefreshedAt: &ts,
		})

		got, err = repo.GetByID(id)
		require.NoError(t, err)
		require.NotNil(t, got.CreditsRefreshedAt)
		assert.True(t, ts.Equal(*got.CreditsRefreshedAt))

		all, err := repo.ListAll()
		require.NoError(t, err)
		require.Len(t, all, 1)
		require.NotNil(t, all[0].CreditsRefreshedAt)
		assert.True(t, ts.Equal(*all[0].CreditsRefreshedAt))

		testutil.UpdateTitle(t, db, id, repository.TitleUpdate{
			ClearCreditsRefreshedAt: true,
		})

		got, err = repo.GetByID(id)
		require.NoError(t, err)
		assert.Nil(t, got.CreditsRefreshedAt)

		all, err = repo.ListAll()
		require.NoError(t, err)
		require.Len(t, all, 1)
		assert.Nil(t, all[0].CreditsRefreshedAt)
	})

	t.Run("UpdateCreditsCatchUp and MarkCreditsRefreshed preserve updated_at and invalidate cache", func(t *testing.T) {
		db := setupTestDB(t)
		repo := repository.NewTitleRepository(db)

		inv := &creditsTestInvalidator{}
		database.SetInvalidator(inv)
		defer database.SetInvalidator(nil)

		rating := 9
		id := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2021,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			MyRating:    &rating,
		}, []model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}})

		// Pin an older updated_at so we can prove catch-up does not bump it.
		_, err := db.Exec(`UPDATE titles SET updated_at = '2020-01-01 00:00:00' WHERE id = ?`, id)
		require.NoError(t, err)

		inv.tags = nil
		ts := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
		credits := `[{"name":"Denis Villeneuve","role":"Director"},{"name":"Jon Spaihts","role":"Writer"},{"name":"Hans Zimmer","role":"Composer"}]`
		require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
			return repository.NewTitleWriter(tx).UpdateCreditsCatchUp(ctx, id, credits, ts)
		}))

		got, err := repo.GetByID(id)
		require.NoError(t, err)
		require.NotNil(t, got.Credits)
		assert.Equal(t, credits, *got.Credits)
		require.NotNil(t, got.CreditsRefreshedAt)
		assert.True(t, ts.Equal(*got.CreditsRefreshedAt))
		assert.Equal(t, "2020-01-01 00:00:00", got.UpdatedAt.UTC().Format("2006-01-02 15:04:05"))
		assert.Equal(t, model.TitleStatusCompleted, got.Status)
		require.NotNil(t, got.MyRating)
		assert.Equal(t, 9, *got.MyRating)

		require.Len(t, inv.tags, 1)
		assert.ElementsMatch(t, []string{database.TagTitles, database.TagStats, database.TagCalendar}, inv.tags[0])

		// MarkCreditsRefreshed updates timestamp only, leaves credits untouched, and invalidates cache.
		inv.tags = nil
		ts2 := time.Date(2026, 7, 2, 8, 15, 0, 0, time.UTC)
		require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
			return repository.NewTitleWriter(tx).MarkCreditsRefreshed(ctx, id, ts2)
		}))

		got, err = repo.GetByID(id)
		require.NoError(t, err)
		require.NotNil(t, got.Credits)
		assert.Equal(t, credits, *got.Credits)
		require.NotNil(t, got.CreditsRefreshedAt)
		assert.True(t, ts2.Equal(*got.CreditsRefreshedAt))
		assert.Equal(t, "2020-01-01 00:00:00", got.UpdatedAt.UTC().Format("2006-01-02 15:04:05"))
		require.Len(t, inv.tags, 1)
		assert.ElementsMatch(t, []string{database.TagTitles, database.TagStats, database.TagCalendar}, inv.tags[0])

		// Boundary: rollback must NOT invalidate cache.
		inv.tags = nil
		err = database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
			if err := repository.NewTitleWriter(tx).MarkCreditsRefreshed(ctx, id, ts); err != nil {
				return err
			}
			return errors.New("force rollback")
		})
		require.Error(t, err)
		assert.Empty(t, inv.tags)
	})
}

func TestTitleRepository_List_PersonRoleFilter(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	cBoth := `[{"name":"Denis Villeneuve","role":"Director"},{"name":"Denis Villeneuve","role":"Writer"},{"name":"Hans Zimmer","role":"Composer"}]`
	idBoth := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2021,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		Credits:     &cBoth,
	}, []model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}})

	cDirector := `[{"name":"Denis Villeneuve","role":"Director"}]`
	idDirector := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2016,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		Credits:     &cDirector,
	}, []model.TitleName{{Name: "Arrival", Language: "en", IsPrimary: true}})

	// Denis is an Actor while someone else is Writer — tests same-EXISTS correlation
	cActorAndOtherWriter := `[{"name":"Denis Villeneuve","role":"Cameo"},{"name":"Other Writer","role":"Writer"}]`
	idActor := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2024,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		Credits:     &cActorAndOtherWriter,
	}, []model.TitleName{{Name: "Cameo Film", Language: "en", IsPrimary: true}})

	// Empty role should match role=all but NOT role=actor
	cEmptyRole := `[{"name":"Denis Villeneuve","role":""}]`
	idEmptyRole := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2020,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed,
		Credits:     &cEmptyRole,
	}, []model.TitleName{{Name: "Empty Role Film", Language: "en", IsPrimary: true}})

	// Malformed JSON and non-object array entries must not fail the SQLite query
	cBad := `{malformed`
	testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2019,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		Credits:     &cBad,
	}, []model.TitleName{{Name: "Malformed JSON Film", Language: "en", IsPrimary: true}})

	cNonObj := `["Denis Villeneuve"]`
	testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2018,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		Credits:     &cNonObj,
	}, []model.TitleName{{Name: "Non Object Array Film", Language: "en", IsPrimary: true}})

	idsOf := func(res *repository.PaginatedResult) []int64 {
		ids := make([]int64, len(res.Titles))
		for i, tt := range res.Titles {
			ids[i] = tt.ID
		}
		return ids
	}

	personLower := "denis villeneuve"

	// all / empty -> all matching titles regardless of role
	for _, role := range []string{"", "all"} {
		res, err := repo.List(repository.TitleFilter{Person: &personLower, PersonRole: role})
		require.NoError(t, err)
		assert.ElementsMatch(t, []int64{idBoth, idDirector, idActor, idEmptyRole}, idsOf(res), "role=%q", role)
	}

	// director
	resDir, err := repo.List(repository.TitleFilter{Person: &personLower, PersonRole: "director"})
	require.NoError(t, err)
	assert.ElementsMatch(t, []int64{idBoth, idDirector}, idsOf(resDir))

	// writer (must exclude idActor where Other Writer holds Writer)
	resWriter, err := repo.List(repository.TitleFilter{Person: &personLower, PersonRole: "writer"})
	require.NoError(t, err)
	assert.ElementsMatch(t, []int64{idBoth}, idsOf(resWriter))

	// actor (must exclude empty role and Director/Writer-only titles)
	resActor, err := repo.List(repository.TitleFilter{Person: &personLower, PersonRole: "actor"})
	require.NoError(t, err)
	assert.ElementsMatch(t, []int64{idActor}, idsOf(resActor))

	// composer
	resComposer, err := repo.List(repository.TitleFilter{Person: &personLower, PersonRole: "composer"})
	require.NoError(t, err)
	assert.Empty(t, resComposer.Titles)

	hans := "Hans Zimmer"
	resHans, err := repo.List(repository.TitleFilter{Person: &hans, PersonRole: "composer"})
	require.NoError(t, err)
	assert.ElementsMatch(t, []int64{idBoth}, idsOf(resHans))

	// Boundary: PersonRole without Person does not filter out titles
	resNoPerson, err := repo.List(repository.TitleFilter{PersonRole: "director"})
	require.NoError(t, err)
	assert.Len(t, resNoPerson.Titles, 6)

	// Combined with Search (FTS)
	searchDune := "Dune"
	resSearch, err := repo.List(repository.TitleFilter{Search: &searchDune, Person: &personLower, PersonRole: "writer"})
	require.NoError(t, err)
	assert.ElementsMatch(t, []int64{idBoth}, idsOf(resSearch))

	// Combined with trigram Search fallback ("Duune" typo -> < 3 FTS matches)
	searchTypo := "Duune"
	resTrigram, err := repo.List(repository.TitleFilter{Search: &searchTypo, Person: &personLower, PersonRole: "writer"})
	require.NoError(t, err)
	assert.ElementsMatch(t, []int64{idBoth}, idsOf(resTrigram))

	// Accent-tolerant & whitespace-tolerant Person filter via title_credits.name_norm
	cAccented := `[{"name":"Céline Sciamma","role":"Director"}]`
	idAccented := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 2019, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, Credits: &cAccented,
	}, []model.TitleName{{Name: "Portrait of a Lady on Fire", Language: "en", IsPrimary: true}})
	// Clear raw JSON column to prove filtering executes against title_credits.
	_, err = db.Exec(`UPDATE titles SET credits = NULL WHERE id = ?`, idAccented)
	require.NoError(t, err)

	personAccentQuery := "  celine   sciamma "
	resAccented, err := repo.List(repository.TitleFilter{Person: &personAccentQuery, PersonRole: "director"})
	require.NoError(t, err)
	assert.ElementsMatch(t, []int64{idAccented}, idsOf(resAccented))

	// Boundary: combining-mark-only Person filter is treated as empty and does not filter
	combiningOnly := "\u0301"
	resCombining, err := repo.List(repository.TitleFilter{Person: &combiningOnly, PersonRole: "director"})
	require.NoError(t, err)
	assert.Len(t, resCombining.Titles, 7)
}

func TestTitleRepository_ListTitlesNeedingCreditsCatchUp(t *testing.T) {
	ctx := context.Background()

	t.Run("filters eligibility across statuses, tmdb_id, credits_refreshed_at, and credits shapes", func(t *testing.T) {
		db := setupTestDB(t)
		repo := repository.NewTitleRepository(db)

		// Eligible titles
		idNull := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2010,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      ptr(int64(101)),
		}, []model.TitleName{{Name: "Null Credits", Language: "en", IsPrimary: true}})

		cDirActor := `[{"name":"Christopher Nolan","role":"Director"},{"name":"Leonardo DiCaprio","role":"Cobb"}]`
		idDirActor := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2015,
			Status:      model.TitleStatusDropped,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      ptr(int64(102)),
			Credits:     &cDirActor,
		}, []model.TitleName{{Name: "Dropped Dir Only", Language: "en", IsPrimary: true}})

		cEmpty := "   "
		idEmpty := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2011,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      ptr(int64(103)),
			Credits:     &cEmpty,
		}, []model.TitleName{{Name: "Blank Credits", Language: "en", IsPrimary: true}})

		cEmptyArr := "[]"
		idEmptyArr := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2012,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      ptr(int64(104)),
			Credits:     &cEmptyArr,
		}, []model.TitleName{{Name: "Empty Array Credits", Language: "en", IsPrimary: true}})

		cMalformed := "{malformed"
		idMalformed := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2013,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      ptr(int64(105)),
			Credits:     &cMalformed,
		}, []model.TitleName{{Name: "Malformed Credits", Language: "en", IsPrimary: true}})

		cNonArray := `{"not":"array"}`
		idNonArray := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2014,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      ptr(int64(106)),
			Credits:     &cNonArray,
		}, []model.TitleName{{Name: "Non Array Credits", Language: "en", IsPrimary: true}})

		cStringArray := `["Hans Zimmer"]`
		idStringArray := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2014,
			Status:      model.TitleStatusDropped,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      ptr(int64(107)),
			Credits:     &cStringArray,
		}, []model.TitleName{{Name: "String Array Credits", Language: "en", IsPrimary: true}})

		// Excluded: watching / plan_to_watch
		_ = testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2020,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      ptr(int64(201)),
		}, []model.TitleName{{Name: "Watching Movie", Language: "en", IsPrimary: true}})
		_ = testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2020,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      ptr(int64(202)),
		}, []model.TitleName{{Name: "PTW Series", Language: "en", IsPrimary: true}})

		// Excluded: missing or non-positive tmdb_id
		_ = testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2020,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "No TMDB", Language: "en", IsPrimary: true}})
		_ = testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2020,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      ptr(int64(0)),
		}, []model.TitleName{{Name: "Zero TMDB", Language: "en", IsPrimary: true}})
		_ = testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2020,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      ptr(int64(-1)),
		}, []model.TitleName{{Name: "Negative TMDB", Language: "en", IsPrimary: true}})

		// Excluded: already refreshed credits
		idAlreadyRefreshed := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2020,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      ptr(int64(203)),
			Credits:     &cEmptyArr,
		}, []model.TitleName{{Name: "Refreshed Empty", Language: "en", IsPrimary: true}})
		ts := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		testutil.UpdateTitle(t, db, idAlreadyRefreshed, repository.TitleUpdate{CreditsRefreshedAt: &ts})

		// Excluded: already has Writer or Composer
		cHasWriter := `[{"name":"Vince Gilligan","role":"Writer"}]`
		_ = testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2008,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      ptr(int64(204)),
			Credits:     &cHasWriter,
		}, []model.TitleName{{Name: "Has Writer", Language: "en", IsPrimary: true}})

		cHasComposer := `[{"name":"Hans Zimmer","role":"Composer"}]`
		_ = testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2021,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      ptr(int64(205)),
			Credits:     &cHasComposer,
		}, []model.TitleName{{Name: "Has Composer", Language: "en", IsPrimary: true}})

		got, err := repo.ListTitlesNeedingCreditsCatchUp(ctx, 50)
		require.NoError(t, err)
		gotIDs := make([]int64, len(got))
		for i, item := range got {
			gotIDs[i] = item.ID
		}
		assert.ElementsMatch(t, []int64{
			idNull, idDirActor, idEmpty, idEmptyArr, idMalformed, idNonArray, idStringArray,
		}, gotIDs)
	})

	t.Run("orders by last_refreshed_at ASC NULLS FIRST then id ASC and respects limit", func(t *testing.T) {
		db := setupTestDB(t)
		repo := repository.NewTitleRepository(db)

		mk := func(name string, tmdb int64) int64 {
			return testutil.CreateTitle(t, db, &model.Title{
				Type:        model.TitleTypeMovie,
				Year:        2020,
				Status:      model.TitleStatusCompleted,
				MatchStatus: model.MatchStatusConfirmed,
				TMDBID:      &tmdb,
			}, []model.TitleName{{Name: name, Language: "en", IsPrimary: true}})
		}

		idNewer := mk("Newer", 301)
		idNull1 := mk("Null 1", 302)
		idOlder := mk("Older", 303)
		idNull2 := mk("Null 2", 304)

		require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
			w := repository.NewTitleWriter(tx)
			if err := w.MarkRefreshed(ctx, idNewer, time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)); err != nil {
				return err
			}
			return w.MarkRefreshed(ctx, idOlder, time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC))
		}))

		all, err := repo.ListTitlesNeedingCreditsCatchUp(ctx, 10)
		require.NoError(t, err)
		require.Len(t, all, 4)
		assert.Equal(t, []int64{idNull1, idNull2, idOlder, idNewer}, []int64{all[0].ID, all[1].ID, all[2].ID, all[3].ID})

		capped, err := repo.ListTitlesNeedingCreditsCatchUp(ctx, 2)
		require.NoError(t, err)
		require.Len(t, capped, 2)
		assert.Equal(t, []int64{idNull1, idNull2}, []int64{capped[0].ID, capped[1].ID})
	})

	t.Run("boundary non-positive limit returns empty slice", func(t *testing.T) {
		db := setupTestDB(t)
		repo := repository.NewTitleRepository(db)

		_ = testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2020,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      ptr(int64(401)),
		}, []model.TitleName{{Name: "Eligible", Language: "en", IsPrimary: true}})

		for _, lim := range []int{0, -1} {
			got, err := repo.ListTitlesNeedingCreditsCatchUp(ctx, lim)
			require.NoError(t, err)
			assert.NotNil(t, got)
			assert.Empty(t, got)
		}
	})

	t.Run("error on cancelled context", func(t *testing.T) {
		db := setupTestDB(t)
		repo := repository.NewTitleRepository(db)

		cancelledCtx, cancel := context.WithCancel(ctx)
		cancel()

		_, err := repo.ListTitlesNeedingCreditsCatchUp(cancelledCtx, 10)
		require.Error(t, err)
	})
}

func TestTitleRepository_GetByID_WatchCount(t *testing.T) {
	t.Run("movie watch_count equals total watch_events", func(t *testing.T) {
		db := setupTestDB(t)
		repo := repository.NewTitleRepository(db)

		movieID := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Movie", Language: "en", IsPrimary: true}})

		got, err := repo.GetByID(movieID)
		require.NoError(t, err)
		assert.Equal(t, 0, got.WatchCount)

		testutil.CreateWatchEvent(t, db, &model.WatchEvent{TitleID: movieID, Source: model.WatchEventSourcePlex})
		testutil.CreateWatchEvent(t, db, &model.WatchEvent{TitleID: movieID, Source: model.WatchEventSourceManual})
		testutil.CreateWatchEvent(t, db, &model.WatchEvent{TitleID: movieID, Source: model.WatchEventSourceManual})

		got, err = repo.GetByID(movieID)
		require.NoError(t, err)
		assert.Equal(t, 3, got.WatchCount)
	})

	t.Run("series watch_count rounds total/distinct and falls back when episode_id is null", func(t *testing.T) {
		db := setupTestDB(t)
		repo := repository.NewTitleRepository(db)

		seriesID := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeSeries, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Series", Language: "en", IsPrimary: true}})
		s1 := testutil.GetOrCreateSeason(t, db, seriesID, 1)
		eps := make([]int64, 4)
		for i := range eps {
			eps[i] = testutil.GetOrCreateEpisode(t, db, s1.ID, i+1).ID
		}

		// Zero events -> 0
		got, err := repo.GetByID(seriesID)
		require.NoError(t, err)
		assert.Equal(t, 0, got.WatchCount)

		// Title-level events only (episode_id NULL) -> fallback to total (2)
		evNull1 := testutil.CreateWatchEvent(t, db, &model.WatchEvent{TitleID: seriesID, Source: model.WatchEventSourceManual})
		evNull2 := testutil.CreateWatchEvent(t, db, &model.WatchEvent{TitleID: seriesID, Source: model.WatchEventSourceManual})
		got, err = repo.GetByID(seriesID)
		require.NoError(t, err)
		assert.Equal(t, 2, got.WatchCount)

		// Remove null events, watch all 4 episodes once -> 4/4 = 1
		require.NoError(t, database.WithTx(db, func(tx *sql.Tx) error {
			w := repository.NewWatchEventWriter(tx)
			_, _ = w.Delete(context.Background(), evNull1, seriesID)
			_, _ = w.Delete(context.Background(), evNull2, seriesID)
			return nil
		}))
		for _, epID := range eps {
			testutil.CreateWatchEvent(t, db, &model.WatchEvent{TitleID: seriesID, EpisodeID: &epID, Source: model.WatchEventSourcePlex})
		}
		got, err = repo.GetByID(seriesID)
		require.NoError(t, err)
		assert.Equal(t, 1, got.WatchCount)

		// Rewatch 1 episode -> Round(5/4) = 1
		testutil.CreateWatchEvent(t, db, &model.WatchEvent{TitleID: seriesID, EpisodeID: &eps[0], Source: model.WatchEventSourceManual})
		got, err = repo.GetByID(seriesID)
		require.NoError(t, err)
		assert.Equal(t, 1, got.WatchCount)

		// Rewatch 2 more episodes (total 7/4 = 1.75) -> Round(1.75) = 2
		testutil.CreateWatchEvent(t, db, &model.WatchEvent{TitleID: seriesID, EpisodeID: &eps[1], Source: model.WatchEventSourceManual})
		testutil.CreateWatchEvent(t, db, &model.WatchEvent{TitleID: seriesID, EpisodeID: &eps[2], Source: model.WatchEventSourceManual})
		got, err = repo.GetByID(seriesID)
		require.NoError(t, err)
		assert.Equal(t, 2, got.WatchCount)
	})
}

func TestTitleWriter_WatchTimestampsAndStatsRecalc(t *testing.T) {
	ctx := context.Background()

	t.Run("TitleUpdate first/last watched timestamps set and clear", func(t *testing.T) {
		db := setupTestDB(t)
		repo := repository.NewTitleRepository(db)
		id := createTestTitle(t, db, "movie", 100).ID

		t1 := time.Date(2025, 1, 10, 14, 0, 0, 0, time.FixedZone("UTC+2", 2*3600)) // 12:00Z
		t2 := time.Date(2026, 3, 20, 18, 0, 0, 0, time.UTC)

		testutil.UpdateTitle(t, db, id, repository.TitleUpdate{
			FirstWatchedAt: &t1,
			LastWatchedAt:  &t2,
		})
		got, err := repo.GetByID(id)
		require.NoError(t, err)
		require.NotNil(t, got.FirstWatchedAt)
		require.NotNil(t, got.LastWatchedAt)
		assert.Equal(t, t1.UTC(), *got.FirstWatchedAt)
		assert.Equal(t, t2.UTC(), *got.LastWatchedAt)

		testutil.UpdateTitle(t, db, id, repository.TitleUpdate{
			ClearFirstWatchedAt: true,
			ClearLastWatchedAt:  true,
		})
		got, err = repo.GetByID(id)
		require.NoError(t, err)
		assert.Nil(t, got.FirstWatchedAt)
		assert.Nil(t, got.LastWatchedAt)
	})

	t.Run("WatchStatsRecalc on movie recalculates and clears to NULL when empty", func(t *testing.T) {
		db := setupTestDB(t)
		repo := repository.NewTitleRepository(db)
		movieID := createTestTitle(t, db, "movie", 120).ID

		t1 := time.Date(2025, 5, 1, 12, 0, 0, 0, time.UTC)
		t2 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
		ev1 := testutil.CreateWatchEvent(t, db, &model.WatchEvent{TitleID: movieID, Source: model.WatchEventSourcePlex, CreatedAt: t1})
		ev2 := testutil.CreateWatchEvent(t, db, &model.WatchEvent{TitleID: movieID, Source: model.WatchEventSourceManual, CreatedAt: t2})

		require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
			return repository.NewTitleWriter(tx).WatchStatsRecalc(ctx, movieID)
		}))
		got, err := repo.GetByID(movieID)
		require.NoError(t, err)
		assert.Equal(t, 240, got.TotalWatchMinutes)
		require.NotNil(t, got.FirstWatchedAt)
		require.NotNil(t, got.LastWatchedAt)
		assert.Equal(t, t1, *got.FirstWatchedAt)
		assert.Equal(t, t2, *got.LastWatchedAt)

		// Delete both events and recalculate -> 0 minutes, NULL timestamps
		require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
			weW := repository.NewWatchEventWriter(tx)
			_, _ = weW.Delete(ctx, ev1, movieID)
			_, _ = weW.Delete(ctx, ev2, movieID)
			return repository.NewTitleWriter(tx).WatchStatsRecalc(ctx, movieID)
		}))
		got, err = repo.GetByID(movieID)
		require.NoError(t, err)
		assert.Equal(t, 0, got.TotalWatchMinutes)
		assert.Nil(t, got.FirstWatchedAt)
		assert.Nil(t, got.LastWatchedAt)
	})

	t.Run("WatchStatsRecalc on series combines watch_events and watched episodes lacking events", func(t *testing.T) {
		db := setupTestDB(t)
		repo := repository.NewTitleRepository(db)
		seriesID := createTestTitle(t, db, "series", 25).ID
		s1 := testutil.GetOrCreateSeason(t, db, seriesID, 1)
		ep1 := testutil.GetOrCreateEpisode(t, db, s1.ID, 1) // watched without watch_event (e.g. backfill/import)
		ep2 := testutil.GetOrCreateEpisode(t, db, s1.ID, 2) // watched with 2 watch_events

		tEp1 := time.Date(2024, 1, 1, 10, 0, 0, 0, time.UTC)
		tEv1 := time.Date(2025, 2, 1, 12, 0, 0, 0, time.UTC)
		tEv2 := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)

		testutil.MarkEpisodeWatched(t, db, ep1.ID, tEp1)
		testutil.MarkEpisodeWatched(t, db, ep2.ID, tEv1)
		ev1 := testutil.CreateWatchEvent(t, db, &model.WatchEvent{TitleID: seriesID, EpisodeID: &ep2.ID, Source: model.WatchEventSourcePlex, CreatedAt: tEv1})
		_ = testutil.CreateWatchEvent(t, db, &model.WatchEvent{TitleID: seriesID, EpisodeID: &ep2.ID, Source: model.WatchEventSourceManual, CreatedAt: tEv2})

		require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
			return repository.NewTitleWriter(tx).WatchStatsRecalc(ctx, seriesID)
		}))
		got, err := repo.GetByID(seriesID)
		require.NoError(t, err)
		// effective_watches = 2 (watch_events) + 1 (ep1 without watch_events) = 3 -> 3 * 25 = 75
		assert.Equal(t, 75, got.TotalWatchMinutes)
		require.NotNil(t, got.FirstWatchedAt)
		require.NotNil(t, got.LastWatchedAt)
		assert.Equal(t, tEp1, *got.FirstWatchedAt)
		assert.Equal(t, tEv2, *got.LastWatchedAt)

		// WatchTimestampsRecalc updates timestamps after editing ev1 without changing total_watch_minutes
		tEdited := time.Date(2023, 5, 5, 12, 0, 0, 0, time.UTC)
		require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
			_, err := repository.NewWatchEventWriter(tx).UpdateCreatedAt(ctx, ev1, seriesID, tEdited)
			if err != nil {
				return err
			}
			// Inflate total_watch_minutes to verify WatchTimestampsRecalc leaves it untouched
			customTotal := 999
			if err := repository.NewTitleWriter(tx).Update(ctx, seriesID, repository.TitleUpdate{TotalWatchMinutes: &customTotal}); err != nil {
				return err
			}
			return repository.NewTitleWriter(tx).WatchTimestampsRecalc(ctx, seriesID)
		}))
		got, err = repo.GetByID(seriesID)
		require.NoError(t, err)
		assert.Equal(t, 999, got.TotalWatchMinutes)
		assert.Equal(t, tEdited, *got.FirstWatchedAt)
		assert.Equal(t, tEv2, *got.LastWatchedAt)
	})

	t.Run("boundary nil runtime and error missing title", func(t *testing.T) {
		db := setupTestDB(t)
		repo := repository.NewTitleRepository(db)

		nilRtID := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Nil Runtime", Language: "en", IsPrimary: true}})
		testutil.CreateWatchEvent(t, db, &model.WatchEvent{TitleID: nilRtID, Source: model.WatchEventSourceManual})

		require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
			return repository.NewTitleWriter(tx).WatchStatsRecalc(ctx, nilRtID)
		}))
		got, err := repo.GetByID(nilRtID)
		require.NoError(t, err)
		assert.Equal(t, 0, got.TotalWatchMinutes)
		assert.NotNil(t, got.FirstWatchedAt)

		err = database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
			return repository.NewTitleWriter(tx).WatchStatsRecalc(ctx, 999999)
		})
		require.Error(t, err)
		assert.ErrorIs(t, err, sql.ErrNoRows)
	})
}

func TestTitleRepository_ListByTMDBIDs(t *testing.T) {
	ctx := context.Background()

	t.Run("nominal chunked lookup with movie vs tv distinction and relation hydration", func(t *testing.T) {
		db := setupTestDB(t)
		repo := repository.NewTitleRepository(db)

		sharedID := int64(550)
		movieID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        1999,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &sharedID,
		}, []model.TitleName{{Name: "Shared ID Movie", Language: "en", IsPrimary: true}})

		seriesID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2022,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &sharedID,
		}, []model.TitleName{{Name: "Shared ID Series", Language: "en", IsPrimary: true}})
		season := testutil.GetOrCreateSeason(t, db, seriesID, 1)
		testutil.SeedEpisode(t, db, season.ID, 1, "2022-01-01", false)

		// Unmatched title and >500 query IDs spanning multiple chunks
		otherID := int64(9999)
		_ = testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2020,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &otherID,
		}, []model.TitleName{{Name: "Unrequested Movie", Language: "en", IsPrimary: true}})

		tailID := int64(20001)
		tailTitleID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2024,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &tailID,
		}, []model.TitleName{{Name: "Second Chunk Movie", Language: "en", IsPrimary: true}})

		queryIDs := make([]int64, 0, 552)
		queryIDs = append(queryIDs, sharedID, sharedID) // duplicate should not duplicate rows
		for i := 1; i <= 550; i++ {
			queryIDs = append(queryIDs, int64(10000+i))
		}
		queryIDs = append(queryIDs, tailID)

		got, err := repo.ListByTMDBIDs(ctx, queryIDs)
		require.NoError(t, err)
		require.Len(t, got, 3)

		byID := make(map[int64]*model.Title, len(got))
		for i := range got {
			byID[got[i].ID] = &got[i]
		}
		require.Contains(t, byID, movieID)
		assert.Equal(t, model.TitleTypeMovie, byID[movieID].Type)
		assert.Equal(t, "Shared ID Movie", byID[movieID].PrimaryName())

		require.Contains(t, byID, seriesID)
		assert.Equal(t, model.TitleTypeSeries, byID[seriesID].Type)
		assert.Equal(t, "Shared ID Series", byID[seriesID].PrimaryName())
		require.NotNil(t, byID[seriesID].NextEpisode)
		assert.Equal(t, 1, byID[seriesID].NextEpisode.Episode)

		require.Contains(t, byID, tailTitleID)
		assert.Equal(t, "Second Chunk Movie", byID[tailTitleID].PrimaryName())
	})

	t.Run("boundary empty and non-positive slices return empty non-nil slice", func(t *testing.T) {
		db := setupTestDB(t)
		repo := repository.NewTitleRepository(db)

		for _, ids := range [][]int64{nil, {}, {0, -1, -42}} {
			got, err := repo.ListByTMDBIDs(ctx, ids)
			require.NoError(t, err)
			require.NotNil(t, got)
			assert.Empty(t, got)
		}
	})

	t.Run("error cancelled context fails cleanly", func(t *testing.T) {
		db := setupTestDB(t)
		repo := repository.NewTitleRepository(db)

		cancelledCtx, cancel := context.WithCancel(ctx)
		cancel()
		_, err := repo.ListByTMDBIDs(cancelledCtx, []int64{550})
		assert.Error(t, err)
	})
}

func TestTitleRepository_ListByPersonNames(t *testing.T) {
	ctx := context.Background()

	t.Run("nominal accent-tolerant alias matching without low pagination cap", func(t *testing.T) {
		db := setupTestDB(t)
		repo := repository.NewTitleRepository(db)

		// 60 titles (> DefaultPageSize 50) credited to Céline Sciamma (accented & unaccented)
		for i := 1; i <= 60; i++ {
			c := `[{"name":"Céline Sciamma","role":"Director"}]`
			if i%2 == 0 {
				c = `[{"name":"Celine Sciamma","role":"Writer"}]`
			}
			testutil.CreateTitle(t, db, &model.Title{
				Type:        model.TitleTypeMovie,
				Year:        2000 + i%25,
				Status:      model.TitleStatusCompleted,
				MatchStatus: model.MatchStatusConfirmed,
				Credits:     &c,
			}, []model.TitleName{{Name: fmt.Sprintf("Film %02d", i), Language: "en", IsPrimary: true}})
		}

		// Unrelated and malformed credits should be ignored cleanly
		otherCredits := `[{"name":"Denis Villeneuve","role":"Director"}]`
		testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2021,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			Credits:     &otherCredits,
		}, []model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}})
		badCredits := `{malformed`
		testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2021,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			Credits:     &badCredits,
		}, []model.TitleName{{Name: "Bad Credits", Language: "en", IsPrimary: true}})

		got, err := repo.ListByPersonNames(ctx, []string{"celine sciamma", "Céline Sciamma"})
		require.NoError(t, err)
		assert.Len(t, got, 60)
	})

	t.Run("boundary empty or whitespace names return empty non-nil slice", func(t *testing.T) {
		db := setupTestDB(t)
		repo := repository.NewTitleRepository(db)

		got, err := repo.ListByPersonNames(ctx, []string{"", "   ", "\u0301"})
		require.NoError(t, err)
		require.NotNil(t, got)
		assert.Empty(t, got)
	})

	t.Run("boundary > 500 names chunked and blank-role title_credits matched", func(t *testing.T) {
		db := setupTestDB(t)
		repo := repository.NewTitleRepository(db)

		cBlankRole := `[{"name":"Céline Sciamma","role":""}]`
		id1 := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeMovie, Year: 2019, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, Credits: &cBlankRole,
		}, []model.TitleName{{Name: "Portrait", Language: "en", IsPrimary: true}})
		// Clear raw JSON column to prove ListByPersonNames reads from title_credits.
		_, err := db.Exec(`UPDATE titles SET credits = NULL WHERE id = ?`, id1)
		require.NoError(t, err)

		cSecond := `[{"name":"Chunk Two Person","role":"Director"}]`
		id2 := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeMovie, Year: 2022, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, Credits: &cSecond,
		}, []model.TitleName{{Name: "Chunk Two Film", Language: "en", IsPrimary: true}})

		names := make([]string, 0, 560)
		names = append(names, "celine sciamma")
		for i := 0; i < 550; i++ {
			names = append(names, fmt.Sprintf("Filler Alias %04d", i))
		}
		// Place second match and duplicate of first match in chunk 2 (> 500).
		names = append(names, "chunk two person", "Céline Sciamma")

		got, err := repo.ListByPersonNames(ctx, names)
		require.NoError(t, err)
		require.Len(t, got, 2)
		gotIDs := []int64{got[0].ID, got[1].ID}
		assert.ElementsMatch(t, []int64{id1, id2}, gotIDs)
	})

	t.Run("error cancelled context fails cleanly", func(t *testing.T) {
		db := setupTestDB(t)
		repo := repository.NewTitleRepository(db)

		cancelledCtx, cancel := context.WithCancel(ctx)
		cancel()
		_, err := repo.ListByPersonNames(cancelledCtx, []string{"Denis Villeneuve"})
		assert.Error(t, err)
	})
}

type titleCreditRow struct {
	name     string
	nameNorm string
	role     string
}

func fetchTitleCreditsRows(t *testing.T, db *sql.DB, titleID int64) []titleCreditRow {
	t.Helper()
	rows, err := db.Query(`SELECT name, name_norm, role FROM title_credits WHERE title_id = ? ORDER BY name_norm ASC, role ASC`, titleID)
	require.NoError(t, err)
	defer rows.Close()

	var out []titleCreditRow
	for rows.Next() {
		var r titleCreditRow
		require.NoError(t, rows.Scan(&r.name, &r.nameNorm, &r.role))
		out = append(out, r)
	}
	require.NoError(t, rows.Err())
	return out
}

func TestTitleWriter_TitleCreditsSync(t *testing.T) {
	ctx := context.Background()

	t.Run("nominal Create, Update, UpdateCreditsCatchUp, MarkCreditsRefreshed, Merge, Delete, BatchDelete", func(t *testing.T) {
		db := setupTestDB(t)

		// Create with accents, whitespace, multi-role, duplicate (name_norm, role), blank role, and actor role.
		initialCredits := `[
			{"name":"  Denis   Villeneuve ","role":"Director"},
			{"name":"Denis Villeneuve","role":"Writer"},
			{"name":"Hans Zimmer","role":"Composer"},
			{"name":"Timothée Chalamet","role":"Paul Atreides"},
			{"name":"Timothee Chalamet","role":"Narrator"},
			{"name":"Ghost Person","role":""}
		]`
		id1 := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2021,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			Credits:     &initialCredits,
		}, []model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}})

		assert.Equal(t, []titleCreditRow{
			{name: "Denis   Villeneuve", nameNorm: "denis villeneuve", role: "director"},
			{name: "Denis Villeneuve", nameNorm: "denis villeneuve", role: "writer"},
			{name: "Ghost Person", nameNorm: "ghost person", role: ""},
			{name: "Hans Zimmer", nameNorm: "hans zimmer", role: "composer"},
			{name: "Timothée Chalamet", nameNorm: "timothee chalamet", role: "actor"},
		}, fetchTitleCreditsRows(t, db, id1))

		// Update with Credits == nil leaves title_credits intact.
		newStatus := model.TitleStatusWatching
		testutil.UpdateTitle(t, db, id1, repository.TitleUpdate{Status: &newStatus})
		assert.Len(t, fetchTitleCreditsRows(t, db, id1), 5)

		// Update with Credits replaces previous rows.
		updatedCredits := `[{"name":"Greta Gerwig","role":"Director"},{"name":"Ludwig Göransson","role":"Composer"}]`
		testutil.UpdateTitle(t, db, id1, repository.TitleUpdate{Credits: &updatedCredits})
		assert.Equal(t, []titleCreditRow{
			{name: "Greta Gerwig", nameNorm: "greta gerwig", role: "director"},
			{name: "Ludwig Göransson", nameNorm: "ludwig goransson", role: "composer"},
		}, fetchTitleCreditsRows(t, db, id1))

		// Update with empty array clears rows.
		emptyCredits := "[]"
		testutil.UpdateTitle(t, db, id1, repository.TitleUpdate{Credits: &emptyCredits})
		assert.Empty(t, fetchTitleCreditsRows(t, db, id1))

		// UpdateCreditsCatchUp populates title_credits while preserving updated_at.
		_, err := db.Exec(`UPDATE titles SET updated_at = '2020-01-01 00:00:00' WHERE id = ?`, id1)
		require.NoError(t, err)
		catchUpCredits := `[{"name":"Céline Sciamma","role":"Director"},{"name":"Noémie Merlant","role":"Marianne"}]`
		ts := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
		require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
			return repository.NewTitleWriter(tx).UpdateCreditsCatchUp(ctx, id1, catchUpCredits, ts)
		}))
		assert.Equal(t, []titleCreditRow{
			{name: "Céline Sciamma", nameNorm: "celine sciamma", role: "director"},
			{name: "Noémie Merlant", nameNorm: "noemie merlant", role: "actor"},
		}, fetchTitleCreditsRows(t, db, id1))

		// MarkCreditsRefreshed leaves title_credits intact.
		require.NoError(t, database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
			return repository.NewTitleWriter(tx).MarkCreditsRefreshed(ctx, id1, ts.Add(time.Hour))
		}))
		assert.Len(t, fetchTitleCreditsRows(t, db, id1), 2)

		// Merge Case A: dest has nil credits, source has credits -> coalesces and cascades source.
		destNoCredits := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2020,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Dest No Credits", Language: "en", IsPrimary: true}})
		srcCredits := `[{"name":"Source Director","role":"Director"}]`
		srcWithCredits := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2020,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusUnconfirmed,
			Credits:     &srcCredits,
		}, []model.TitleName{{Name: "Src With Credits", Language: "en", IsPrimary: true}})
		require.Len(t, fetchTitleCreditsRows(t, db, srcWithCredits), 1)
		testutil.MergeTitles(t, db, destNoCredits, srcWithCredits, 0)
		assert.Equal(t, []titleCreditRow{{name: "Source Director", nameNorm: "source director", role: "director"}}, fetchTitleCreditsRows(t, db, destNoCredits))
		assert.Empty(t, fetchTitleCreditsRows(t, db, srcWithCredits))

		// Merge Case B: dest already has credits -> keeps dest credits and cascades source.
		destCredits := `[{"name":"Dest Director","role":"Director"}]`
		destKeep := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2020,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			Credits:     &destCredits,
		}, []model.TitleName{{Name: "Dest Keep", Language: "en", IsPrimary: true}})
		srcDiscard := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2020,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusUnconfirmed,
			Credits:     &srcCredits,
		}, []model.TitleName{{Name: "Src Discard", Language: "en", IsPrimary: true}})
		testutil.MergeTitles(t, db, destKeep, srcDiscard, 0)
		assert.Equal(t, []titleCreditRow{{name: "Dest Director", nameNorm: "dest director", role: "director"}}, fetchTitleCreditsRows(t, db, destKeep))
		assert.Empty(t, fetchTitleCreditsRows(t, db, srcDiscard))

		// Delete and BatchDelete cascade title_credits.
		testutil.DeleteTitle(t, db, destKeep)
		assert.Empty(t, fetchTitleCreditsRows(t, db, destKeep))
		assert.Len(t, fetchTitleCreditsRows(t, db, id1), 2)

		testutil.BatchDeleteTitles(t, db, []int64{id1, destNoCredits})
		var remaining int
		require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM title_credits`).Scan(&remaining))
		assert.Equal(t, 0, remaining)
	})

	t.Run("boundary: chunked insert > 200 rows, nil/blank/non-object filtering", func(t *testing.T) {
		db := setupTestDB(t)

		// > 200 entries (250 actors) verifies chunking stays below SQLite bind limits.
		parts := make([]string, 0, 255)
		for i := 1; i <= 250; i++ {
			parts = append(parts, fmt.Sprintf(`{"name":"Actor %03d","role":"Role %03d"}`, i, i))
		}
		// Include invalid/skippable elements in the same array.
		parts = append(parts, `123`, `null`, `"str"`, `{"name":"   ","role":"Director"}`, `{"name":"\u0301","role":"Director"}`)
		largeCredits := "[" + strings.Join(parts, ",") + "]"

		idLarge := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2024,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			Credits:     &largeCredits,
		}, []model.TitleName{{Name: "Ensemble", Language: "en", IsPrimary: true}})
		assert.Len(t, fetchTitleCreditsRows(t, db, idLarge), 250)

		// Nil, empty, whitespace, and null JSON payloads produce 0 rows.
		nilID := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusPlanToWatch, MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Nil Credits", Language: "en", IsPrimary: true}})
		assert.Empty(t, fetchTitleCreditsRows(t, db, nilID))

		for _, raw := range []string{"", "   ", "[]", "null"} {
			r := raw
			testutil.UpdateTitle(t, db, nilID, repository.TitleUpdate{Credits: &r})
			assert.Empty(t, fetchTitleCreditsRows(t, db, nilID))
		}
	})

	t.Run("error and malformed payloads: skip malformed JSON gracefully and fail on cancelled ctx", func(t *testing.T) {
		db := setupTestDB(t)

		good := `[{"name":"Christopher Nolan","role":"Director"}]`
		id := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2010,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			Credits:     &good,
		}, []model.TitleName{{Name: "Inception", Language: "en", IsPrimary: true}})
		require.Len(t, fetchTitleCreditsRows(t, db, id), 1)

		// Malformed or non-array payloads clear old rows and return no error.
		for _, bad := range []string{`{malformed`, `{"name":"ObjectNotArray","role":"Director"}`, `"[1,2]"`, `123`} {
			b := bad
			testutil.UpdateTitle(t, db, id, repository.TitleUpdate{Credits: &b})
			assert.Empty(t, fetchTitleCreditsRows(t, db, id))
		}

		cancelledCtx, cancel := context.WithCancel(ctx)
		cancel()
		err := database.WithTxContext(cancelledCtx, db, func(tx *sql.Tx) error {
			return repository.NewTitleWriter(tx).UpdateCreditsCatchUp(cancelledCtx, id, good, time.Now().UTC())
		})
		assert.Error(t, err)
	})
}

func TestBackfillTitleCredits(t *testing.T) {
	ctx := context.Background()

	t.Run("nominal: backfills existing titles.credits once and stays idempotent", func(t *testing.T) {
		db := setupTestDB(t)

		id1 := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeMovie, Year: 2021, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}})
		id2 := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeMovie, Year: 2016, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Arrival", Language: "en", IsPrimary: true}})
		idBad := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeMovie, Year: 2015, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Malformed", Language: "en", IsPrimary: true}})

		// Simulate pre-059 rows where titles.credits is populated without title_credits rows.
		_, err := db.Exec(`UPDATE titles SET credits = ? WHERE id = ?`,
			`[{"name":"Denis Villeneuve","role":"Director"},{"name":"Timothée Chalamet","role":"Paul"}]`, id1)
		require.NoError(t, err)
		_, err = db.Exec(`UPDATE titles SET credits = ? WHERE id = ?`,
			`[{"name":"Jóhann Jóhannsson","role":"Composer"},{"name":"Ghost","role":""}]`, id2)
		require.NoError(t, err)
		_, err = db.Exec(`UPDATE titles SET credits = ? WHERE id = ?`, `{malformed`, idBad)
		require.NoError(t, err)

		var countBefore int
		require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM title_credits`).Scan(&countBefore))
		require.Equal(t, 0, countBefore)

		n, err := repository.BackfillTitleCredits(ctx, db)
		require.NoError(t, err)
		assert.Equal(t, 2, n)

		assert.Equal(t, []titleCreditRow{
			{name: "Denis Villeneuve", nameNorm: "denis villeneuve", role: "director"},
			{name: "Timothée Chalamet", nameNorm: "timothee chalamet", role: "actor"},
		}, fetchTitleCreditsRows(t, db, id1))
		assert.Equal(t, []titleCreditRow{
			{name: "Ghost", nameNorm: "ghost", role: ""},
			{name: "Jóhann Jóhannsson", nameNorm: "johann johannsson", role: "composer"},
		}, fetchTitleCreditsRows(t, db, id2))
		assert.Empty(t, fetchTitleCreditsRows(t, db, idBad))

		// Add another raw-SQL title after backfill; second run must be a no-op because title_credits is non-empty.
		id3 := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeMovie, Year: 2020, Status: model.TitleStatusPlanToWatch, MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Late Raw", Language: "en", IsPrimary: true}})
		_, err = db.Exec(`UPDATE titles SET credits = ? WHERE id = ?`, `[{"name":"Late Director","role":"Director"}]`, id3)
		require.NoError(t, err)

		n2, err := repository.BackfillTitleCredits(ctx, db)
		require.NoError(t, err)
		assert.Equal(t, 0, n2)
		assert.Empty(t, fetchTitleCreditsRows(t, db, id3))
	})

	t.Run("boundary: empty DB or only empty/malformed credits returns 0", func(t *testing.T) {
		db := setupTestDB(t)

		n, err := repository.BackfillTitleCredits(ctx, db)
		require.NoError(t, err)
		assert.Equal(t, 0, n)

		idEmpty := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeMovie, Year: 2020, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Empty", Language: "en", IsPrimary: true}})
		_, err = db.Exec(`UPDATE titles SET credits = '[]' WHERE id = ?`, idEmpty)
		require.NoError(t, err)

		idBad := testutil.CreateTitle(t, db, &model.Title{
			Type: model.TitleTypeMovie, Year: 2020, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Bad", Language: "en", IsPrimary: true}})
		_, err = db.Exec(`UPDATE titles SET credits = '{bad' WHERE id = ?`, idBad)
		require.NoError(t, err)

		n, err = repository.BackfillTitleCredits(ctx, db)
		require.NoError(t, err)
		assert.Equal(t, 0, n)
	})

	t.Run("error: cancelled context returns error", func(t *testing.T) {
		db := setupTestDB(t)
		cancelledCtx, cancel := context.WithCancel(ctx)
		cancel()

		_, err := repository.BackfillTitleCredits(cancelledCtx, db)
		assert.Error(t, err)
	})
}
