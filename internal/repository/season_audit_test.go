package repository_test

import (
	"database/sql"
	"sort"
	"testing"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// confirmedSeries inserts a confirmed series title with the given external IDs
// (any may be nil) and returns its ID.
func confirmedSeries(t *testing.T, db *sql.DB, name string, imdb *string, tmdb, tvdb *int64) int64 {
	t.Helper()
	return testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2024,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		IMDBID:      imdb,
		TMDBID:      tmdb,
		TVDBID:      tvdb,
	}, []model.TitleName{{Name: name, Language: "en", IsPrimary: true}})
}

func TestSeasonAudit_DuplicateSeriesGroups_SingleSharedIMDB(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewSeasonAuditRepository(db)

	shared := "tt1586814"
	other := "tt9999999"
	idA := confirmedSeries(t, db, "Series A", &shared, nil, nil)
	idB := confirmedSeries(t, db, "Series B", &shared, nil, nil)
	idLone := confirmedSeries(t, db, "Lone Series", &other, nil, nil)

	groups, err := repo.DuplicateSeriesGroups()
	require.NoError(t, err)
	require.Len(t, groups, 1)

	got := titleIDs(groups[0].Titles)
	assert.ElementsMatch(t, []int64{idA, idB}, got)
	assert.NotContains(t, got, idLone)
	assert.Equal(t, "imdb:"+shared, groups[0].SharedID)
}

func TestSeasonAudit_DuplicateSeriesGroups_ConnectedComponent(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewSeasonAuditRepository(db)

	// A shares imdb with B; B shares tmdb with C → all three in one component.
	sharedIMDB := "tt0000001"
	var sharedTMDB int64 = 555
	idA := confirmedSeries(t, db, "A", &sharedIMDB, nil, nil)
	idB := confirmedSeries(t, db, "B", &sharedIMDB, &sharedTMDB, nil)
	idC := confirmedSeries(t, db, "C", nil, &sharedTMDB, nil)

	groups, err := repo.DuplicateSeriesGroups()
	require.NoError(t, err)
	require.Len(t, groups, 1)
	assert.ElementsMatch(t, []int64{idA, idB, idC}, titleIDs(groups[0].Titles))
}

func TestSeasonAudit_DuplicateSeriesGroups_IgnoresMoviesAndUnconfirmed(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewSeasonAuditRepository(db)

	shared := "tt1234567"
	// One confirmed series with the shared id, plus a movie and an unconfirmed
	// series carrying the same id — neither should pull the series into a group.
	_ = confirmedSeries(t, db, "Real Series", &shared, nil, nil)

	pending := model.MatchStatusPendingReview
	testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2024,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		IMDBID:      &shared,
	}, []model.TitleName{{Name: "Movie", Language: "en", IsPrimary: true}})
	testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2024,
		Status:      model.TitleStatusWatching,
		MatchStatus: pending,
		IMDBID:      &shared,
	}, []model.TitleName{{Name: "Unconfirmed Series", Language: "en", IsPrimary: true}})

	groups, err := repo.DuplicateSeriesGroups()
	require.NoError(t, err)
	assert.Empty(t, groups, "only one confirmed series carries the id → no duplicate group")
}

func TestSeasonAudit_DuplicateSeriesGroups_IgnoresEmptyAndZeroIDs(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewSeasonAuditRepository(db)

	empty := ""
	_ = confirmedSeries(t, db, "Series With Empty IMDB 1", &empty, nil, nil)
	_ = confirmedSeries(t, db, "Series With Empty IMDB 2", &empty, nil, nil)

	var zeroTMDB int64 = 0
	_ = confirmedSeries(t, db, "Series With Zero TMDB 1", nil, &zeroTMDB, nil)
	_ = confirmedSeries(t, db, "Series With Zero TMDB 2", nil, &zeroTMDB, nil)

	var zeroTVDB int64 = 0
	_ = confirmedSeries(t, db, "Series With Zero TVDB 1", nil, nil, &zeroTVDB)
	_ = confirmedSeries(t, db, "Series With Zero TVDB 2", nil, nil, &zeroTVDB)

	groups, err := repo.DuplicateSeriesGroups()
	require.NoError(t, err)
	assert.Empty(t, groups, "empty strings and zero IDs must not create duplicate groups")
}

func TestSeasonAudit_DismissRoundTrip(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewSeasonAuditRepository(db)

	shared := "tt7777777"
	source := confirmedSeries(t, db, "Source", &shared, nil, nil)
	target := confirmedSeries(t, db, "Target", &shared, nil, nil)

	dismissed, err := repo.IsDismissed(source, target)
	require.NoError(t, err)
	assert.False(t, dismissed)

	require.NoError(t, database.WithTx(db, func(tx *sql.Tx) error {
		return repository.NewSeasonAuditWriter(tx).Dismiss(t.Context(), source, target)
	}))

	dismissed, err = repo.IsDismissed(source, target)
	require.NoError(t, err)
	assert.True(t, dismissed)

	// Reversed pair is a distinct key — still not dismissed.
	dismissed, err = repo.IsDismissed(target, source)
	require.NoError(t, err)
	assert.False(t, dismissed)

	// Idempotent: a second Dismiss must not error.
	require.NoError(t, database.WithTx(db, func(tx *sql.Tx) error {
		return repository.NewSeasonAuditWriter(tx).Dismiss(t.Context(), source, target)
	}))
}

func TestSeasonAudit_DuplicateGroups_MoviesAndAllMatchStatuses(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewSeasonAuditRepository(db)

	// Duplicate movies sharing TMDB across confirmed + unconfirmed.
	var tmdbMovie int64 = 550
	m1 := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        1999,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &tmdbMovie,
	}, []model.TitleName{{Name: "Fight Club", Language: "en", IsPrimary: true}})
	m2 := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        1999,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusUnconfirmed,
		TMDBID:      &tmdbMovie,
	}, []model.TitleName{{Name: "Fight Club", Language: "en", IsPrimary: true}})

	// Duplicate movies sharing case-insensitive IMDb across confirmed + pending_review.
	imdbUpper := "TT0133093"
	imdbLower := "tt0133093"
	m3 := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        1999,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		IMDBID:      &imdbUpper,
	}, []model.TitleName{{Name: "The Matrix", Language: "en", IsPrimary: true}})
	m4 := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        1999,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusPendingReview,
		IMDBID:      &imdbLower,
	}, []model.TitleName{{Name: "Matrix", Language: "en", IsPrimary: true}})

	// Duplicate series sharing AniList ID with unconfirmed status.
	var alSeries int64 = 154587
	s1 := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Year:        2023,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		AniListID:   &alSeries,
	}, []model.TitleName{{Name: "Frieren", Language: "en", IsPrimary: true}})
	s2 := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Year:        2023,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusUnconfirmed,
		AniListID:   &alSeries,
	}, []model.TitleName{{Name: "Sousou no Frieren", Language: "ja", IsPrimary: true}})

	groups, err := repo.DuplicateGroups()
	require.NoError(t, err)
	require.Len(t, groups, 3)

	assert.Equal(t, []int64{m1, m2}, titleIDs(groups[0].Titles))
	assert.Equal(t, "tmdb:550", groups[0].SharedID)

	assert.Equal(t, []int64{m3, m4}, titleIDs(groups[1].Titles))
	assert.Equal(t, "imdb:tt0133093", groups[1].SharedID)

	assert.Equal(t, []int64{s1, s2}, titleIDs(groups[2].Titles))
	assert.Equal(t, "anilist:154587", groups[2].SharedID)
}

func TestSeasonAudit_DuplicateGroups_StrictTypeIsolation(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewSeasonAuditRepository(db)

	sharedIMDB := "tt9998887"
	var sharedTMDB int64 = 888777
	var sharedAniList int64 = 777666

	_ = testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2024,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		IMDBID:      &sharedIMDB,
		TMDBID:      &sharedTMDB,
		AniListID:   &sharedAniList,
	}, []model.TitleName{{Name: "Same Name", Language: "en", IsPrimary: true}})

	_ = testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2024,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusUnconfirmed,
		IMDBID:      &sharedIMDB,
		TMDBID:      &sharedTMDB,
		AniListID:   &sharedAniList,
	}, []model.TitleName{{Name: "Same Name", Language: "en", IsPrimary: true}})

	groups, err := repo.DuplicateGroups()
	require.NoError(t, err)
	assert.Empty(t, groups, "movies and series must never be grouped together")
}

func TestSeasonAudit_DuplicateGroups_NameYearFallbackAndYearZeroGuard(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewSeasonAuditRepository(db)

	// Accent-folded, case-insensitive, whitespace-collapsed name + year match via alias.
	idA := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        1994,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{
		{Name: "Léon:  The Professional", Language: "en", IsPrimary: true},
		{Name: "Léon", Language: "fr", IsPrimary: false},
	})
	idB := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        1994,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusUnconfirmed,
	}, []model.TitleName{{Name: "leon", Language: "en", IsPrimary: true}})

	// Different year -> must not match.
	_ = testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2004,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusUnconfirmed,
	}, []model.TitleName{{Name: "Leon", Language: "en", IsPrimary: true}})

	// Year == 0 entries -> must never match via name fallback.
	_ = testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        0,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusUnconfirmed,
	}, []model.TitleName{{Name: "Unknown Year Film", Language: "en", IsPrimary: true}})
	_ = testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        0,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusUnconfirmed,
	}, []model.TitleName{{Name: "Unknown Year Film", Language: "en", IsPrimary: true}})
	_ = testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        0,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusUnconfirmed,
	}, []model.TitleName{{Name: "Leon", Language: "en", IsPrimary: true}})

	// Year == 0 with shared TMDB ID must STILL match by external ID.
	var zeroYearTMDB int64 = 424242
	z1 := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        0,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusUnconfirmed,
		TMDBID:      &zeroYearTMDB,
	}, []model.TitleName{{Name: "Zero Year Series", Language: "en", IsPrimary: true}})
	z2 := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2022,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &zeroYearTMDB,
	}, []model.TitleName{{Name: "Zero Year Series", Language: "en", IsPrimary: true}})

	groups, err := repo.DuplicateGroups()
	require.NoError(t, err)
	require.Len(t, groups, 2)

	assert.Equal(t, []int64{idA, idB}, titleIDs(groups[0].Titles))
	assert.Equal(t, "name:Léon (1994)", groups[0].SharedID)

	assert.Equal(t, []int64{z1, z2}, titleIDs(groups[1].Titles))
	assert.Equal(t, "tmdb:424242", groups[1].SharedID)
}

func TestSeasonAudit_DuplicateGroups_ConflictingExternalIDGuards(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewSeasonAuditRepository(db)

	// 1. Conflicting TMDB on shared IMDb -> never unioned (movies & series).
	sharedIMDB := "tt1000001"
	var tmdb1, tmdb2 int64 = 101, 102
	_ = testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2021,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		IMDBID:      &sharedIMDB,
		TMDBID:      &tmdb1,
	}, []model.TitleName{{Name: "Conflict Movie A", Language: "en", IsPrimary: true}})
	_ = testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2021,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		IMDBID:      &sharedIMDB,
		TMDBID:      &tmdb2,
	}, []model.TitleName{{Name: "Conflict Movie B", Language: "en", IsPrimary: true}})

	// 2. Ambiguous name+year bucket with conflicting TMDB IDs -> entire bucket skipped
	// (including the ID-less 3rd entry).
	var dune1, dune2 int64 = 438631, 999999
	_ = testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2021,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &dune1,
	}, []model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}})
	_ = testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2021,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &dune2,
	}, []model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}})
	_ = testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2021,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusUnconfirmed,
	}, []model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}})

	// 3. Conflicting AniList ID on movies sharing IMDb -> never unioned.
	movieIMDB := "tt2000002"
	var alM1, alM2 int64 = 301, 302
	_ = testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		IsAnime:     true,
		Year:        2020,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		IMDBID:      &movieIMDB,
		AniListID:   &alM1,
	}, []model.TitleName{{Name: "Anime Movie 1", Language: "en", IsPrimary: true}})
	_ = testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		IsAnime:     true,
		Year:        2020,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		IMDBID:      &movieIMDB,
		AniListID:   &alM2,
	}, []model.TitleName{{Name: "Anime Movie 2", Language: "en", IsPrimary: true}})

	// 4. Conflicting AniList ID on series sharing ONLY name+year -> never unioned.
	var alS1, alS2 int64 = 401, 402
	_ = testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Year:        2022,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		AniListID:   &alS1,
	}, []model.TitleName{{Name: "Same Name Show", Language: "en", IsPrimary: true}})
	_ = testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Year:        2022,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		AniListID:   &alS2,
	}, []model.TitleName{{Name: "Same Name Show", Language: "en", IsPrimary: true}})

	// 5. Split-season anime series sharing IMDb with distinct AniList IDs MUST still group.
	splitIMDB := "tt3000003"
	var alSplit1, alSplit2 int64 = 501, 502
	sRoot := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Year:        2023,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		IMDBID:      &splitIMDB,
		AniListID:   &alSplit1,
	}, []model.TitleName{{Name: "Split Anime", Language: "en", IsPrimary: true}})
	sSequel := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		IsAnime:     true,
		Year:        2024,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		IMDBID:      &splitIMDB,
		AniListID:   &alSplit2,
	}, []model.TitleName{{Name: "Split Anime S2", Language: "en", IsPrimary: true}})

	groups, err := repo.DuplicateGroups()
	require.NoError(t, err)
	require.Len(t, groups, 1)
	assert.Equal(t, []int64{sRoot, sSequel}, titleIDs(groups[0].Titles))
	assert.Equal(t, "imdb:"+splitIMDB, groups[0].SharedID)
}

func titleIDs(titles []model.Title) []int64 {
	ids := make([]int64, len(titles))
	for i, t := range titles {
		ids[i] = t.ID
	}
	sort.Slice(ids, func(a, b int) bool { return ids[a] < ids[b] })
	return ids
}
