package repository_test

import (
	"context"
	"testing"

	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTitleSearch_GenreFilterOR(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	t1 := createTestTitle(t, db, "movie", 120)
	t2 := createTestTitle(t, db, "series", 45)
	t3 := createTestTitle(t, db, "movie", 90)
	_, err := db.Exec(`INSERT INTO title_genres VALUES (?, 'Drama')`, t1.ID)
	assert.NoError(t, err)
	_, err = db.Exec(`INSERT INTO title_genres VALUES (?, 'Action')`, t2.ID)
	assert.NoError(t, err)
	_, err = db.Exec(`INSERT INTO title_genres VALUES (?, 'Thriller')`, t3.ID)
	assert.NoError(t, err)

	result, err := repo.List(repository.TitleFilter{
		Genres:  []string{"Drama", "Action"},
		GenreOp: "OR",
	})
	assert.NoError(t, err)
	assert.Len(t, result.Titles, 2) // t1 and t2
}

func TestTitleSearch_GenreFilterAND(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	t1 := createTestTitle(t, db, "movie", 120)
	t2 := createTestTitle(t, db, "series", 45)
	_, err := db.Exec(`INSERT INTO title_genres VALUES (?, 'Drama'), (?, 'Action')`, t1.ID, t1.ID)
	assert.NoError(t, err)
	_, err = db.Exec(`INSERT INTO title_genres VALUES (?, 'Drama')`, t2.ID)
	assert.NoError(t, err)

	result, err := repo.List(repository.TitleFilter{
		Genres:  []string{"Drama", "Action"},
		GenreOp: "AND",
	})
	assert.NoError(t, err)
	assert.Len(t, result.Titles, 1) // only t1 has both Drama AND Action
	assert.Equal(t, t1.ID, result.Titles[0].ID)
}

func TestGenreRepository_ListWithCounts_Context(t *testing.T) {
	db := setupTestDB(t)
	genreRepo := repository.NewGenreRepository(db)

	t1 := createTestTitle(t, db, "movie", 120)
	_, err := db.Exec(`INSERT INTO title_genres VALUES (?, 'Drama')`, t1.ID)
	assert.NoError(t, err)

	genres, err := genreRepo.ListWithCounts(context.Background())
	assert.NoError(t, err)
	assert.Len(t, genres, 1)
	assert.Equal(t, "Drama", genres[0].Genre)
}

// TestTitleSearch_FTSExactHitRanksFirst proves the FTS-driven primary path:
// a title whose name matches exactly must come back, with the exact-match
// relevance bucket pushing it ahead of any fuzzy-only contenders.
func TestTitleSearch_FTSExactHitRanksFirst(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	bbID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2008,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Breaking Bad", Language: "en", IsPrimary: true}})
	testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2014,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Better Call Saul", Language: "en", IsPrimary: true}})

	q := "breaking bad"
	res, err := repo.List(repository.TitleFilter{Search: &q})
	require.NoError(t, err)
	require.NotEmpty(t, res.Titles)
	assert.Equal(t, bbID, res.Titles[0].ID, "exact-name FTS hit must rank first")
}

// TestTitleSearch_FuzzyFallbackOnTypo proves the Levenshtein fallback fires
// when FTS returns nothing — a typo of one character must still surface the
// title rather than vanishing into a no-results screen.
func TestTitleSearch_FuzzyFallbackOnTypo(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	bbID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2008,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Breaking Bad", Language: "en", IsPrimary: true}})

	// "brakin" is a typo of "breakin(g)" — Levenshtein distance ≤ 2 from
	// the word "Breaking" so the fuzzy branch must catch it.
	q := "brakin"
	res, err := repo.List(repository.TitleFilter{Search: &q})
	require.NoError(t, err)
	require.NotEmpty(t, res.Titles, "fuzzy fallback must surface a 1-char typo")
	assert.Equal(t, bbID, res.Titles[0].ID)
}

// TestTitleSearch_TrigramFallback_Nominal verifies that a typo or substring search
// leverages trigram FTS5 to find the target title with relevance ranking.
func TestTitleSearch_TrigramFallback_Nominal(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	bbID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2008,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Breaking Bad", Language: "en", IsPrimary: true}})

	testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2016,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Stranger Things", Language: "en", IsPrimary: true}})

	// 1-char typo "brakin" for "breaking"
	q := "brakin"
	res, err := repo.List(repository.TitleFilter{Search: &q})
	require.NoError(t, err)
	require.NotEmpty(t, res.Titles)
	assert.Equal(t, bbID, res.Titles[0].ID)
	require.NotNil(t, res.Titles[0].MatchedName)
	assert.Equal(t, "Breaking Bad", *res.Titles[0].MatchedName)

	// Substring "ranger" for "Stranger Things"
	q2 := "ranger"
	res2, err := repo.List(repository.TitleFilter{Search: &q2})
	require.NoError(t, err)
	require.NotEmpty(t, res2.Titles)
	assert.Equal(t, "Stranger Things", *res2.Titles[0].MatchedName)
}

// TestTitleSearch_TrigramFallback_Boundary covers boundary queries: short strings,
// punctuation, and special characters.
func TestTitleSearch_TrigramFallback_Boundary(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	bbID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2008,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Breaking Bad", Language: "en", IsPrimary: true}})

	// Boundary 1: query with punctuation and quotes
	qPunct := `brakin: "bad"*`
	resPunct, err := repo.List(repository.TitleFilter{Search: &qPunct})
	require.NoError(t, err)
	require.NotEmpty(t, resPunct.Titles)
	assert.Equal(t, bbID, resPunct.Titles[0].ID)

	// Boundary 2: 2-character query (short query fallback)
	qShort := "br"
	resShort, err := repo.List(repository.TitleFilter{Search: &qShort})
	require.NoError(t, err)
	require.NotEmpty(t, resShort.Titles)
	assert.Equal(t, bbID, resShort.Titles[0].ID)
}

// TestTitleSearch_TrigramFallback_Negative verifies that unmatchable queries or filter
// mismatches correctly return empty results without error.
func TestTitleSearch_TrigramFallback_Negative(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2008,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Breaking Bad", Language: "en", IsPrimary: true}})

	// Negative 1: Typo matches title name, but filter restricts to movie
	movieType := model.TitleTypeMovie
	q := "brakin"
	resFiltered, err := repo.List(repository.TitleFilter{
		Search: &q,
		Type:   &movieType,
	})
	require.NoError(t, err)
	assert.Empty(t, resFiltered.Titles, "series title must not match when filter specifies movie")

	// Negative 2: Completely unmatchable query
	qNone := "xyz123nonsense"
	resNone, err := repo.List(repository.TitleFilter{Search: &qNone})
	require.NoError(t, err)
	assert.Empty(t, resNone.Titles)
}

// TestTitleSearch_NoResult is the negative guard — a search term unlike any
// title's name must come back empty, not throw and not surface unrelated rows.
func TestTitleSearch_NoResult(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2008,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Breaking Bad", Language: "en", IsPrimary: true}})

	q := "zzzunmatchableqxv"
	res, err := repo.List(repository.TitleFilter{Search: &q})
	require.NoError(t, err)
	assert.Empty(t, res.Titles)
	assert.Equal(t, 0, res.Total)
}

func TestTitleSearch_SortModes(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTitleRepository(db)

	r5, r9 := 5, 9
	dOld, dNew := "2010-01-01", "2024-05-01"
	tExact := "Dune"
	tSub := "Dune Part Two"
	tUnrated := "Dune Messiah"

	idExact := testutil.CreateTitle(t, db, &model.Title{
		Type:          model.TitleTypeMovie,
		Year:          2021,
		Status:        model.TitleStatusCompleted,
		MatchStatus:   model.MatchStatusConfirmed,
		OriginalTitle: &tExact,
		ReleaseDate:   &dOld,
		MyRating:      &r5,
	}, []model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}})

	idSub := testutil.CreateTitle(t, db, &model.Title{
		Type:          model.TitleTypeMovie,
		Year:          2024,
		Status:        model.TitleStatusCompleted,
		MatchStatus:   model.MatchStatusConfirmed,
		OriginalTitle: &tSub,
		ReleaseDate:   &dNew,
		MyRating:      &r9,
	}, []model.TitleName{{Name: "Dune Part Two", Language: "en", IsPrimary: true}})

	idUnrated := testutil.CreateTitle(t, db, &model.Title{
		Type:          model.TitleTypeMovie,
		Year:          0,
		Status:        model.TitleStatusPlanToWatch,
		MatchStatus:   model.MatchStatusConfirmed,
		OriginalTitle: &tUnrated,
	}, []model.TitleName{{Name: "Dune Messiah", Language: "en", IsPrimary: true}})

	q := "Dune"

	// 1. Default / relevance: exact match ranks first regardless of order.
	resRel, err := repo.List(repository.TitleFilter{Search: &q, Sort: "relevance", Order: "asc"})
	require.NoError(t, err)
	require.Len(t, resRel.Titles, 3)
	assert.Equal(t, idExact, resRel.Titles[0].ID)

	// 2. Rating descending: highest first, nil last.
	resRatingDesc, err := repo.List(repository.TitleFilter{Search: &q, Sort: "my_rating", Order: "desc"})
	require.NoError(t, err)
	require.Len(t, resRatingDesc.Titles, 3)
	assert.Equal(t, []int64{idSub, idExact, idUnrated}, []int64{resRatingDesc.Titles[0].ID, resRatingDesc.Titles[1].ID, resRatingDesc.Titles[2].ID})

	// 3. Rating ascending: lowest first, nil still last.
	resRatingAsc, err := repo.List(repository.TitleFilter{Search: &q, Sort: "my_rating", Order: "asc"})
	require.NoError(t, err)
	require.Len(t, resRatingAsc.Titles, 3)
	assert.Equal(t, []int64{idExact, idSub, idUnrated}, []int64{resRatingAsc.Titles[0].ID, resRatingAsc.Titles[1].ID, resRatingAsc.Titles[2].ID})

	// 4. Release date descending: newest first, nil last.
	resDateDesc, err := repo.List(repository.TitleFilter{Search: &q, Sort: "release_date", Order: "desc"})
	require.NoError(t, err)
	require.Len(t, resDateDesc.Titles, 3)
	assert.Equal(t, []int64{idSub, idExact, idUnrated}, []int64{resDateDesc.Titles[0].ID, resDateDesc.Titles[1].ID, resDateDesc.Titles[2].ID})

	// 5. Release date ascending: oldest first, nil still last.
	resDateAsc, err := repo.List(repository.TitleFilter{Search: &q, Sort: "release_date", Order: "asc"})
	require.NoError(t, err)
	require.Len(t, resDateAsc.Titles, 3)
	assert.Equal(t, []int64{idExact, idSub, idUnrated}, []int64{resDateAsc.Titles[0].ID, resDateAsc.Titles[1].ID, resDateAsc.Titles[2].ID})

	// 6. Original title descending.
	resTitleDesc, err := repo.List(repository.TitleFilter{Search: &q, Sort: "original_title", Order: "desc"})
	require.NoError(t, err)
	require.Len(t, resTitleDesc.Titles, 3)
	assert.Equal(t, []int64{idSub, idUnrated, idExact}, []int64{resTitleDesc.Titles[0].ID, resTitleDesc.Titles[1].ID, resTitleDesc.Titles[2].ID})

	// 7. Unknown sort field falls back to relevance.
	resFallback, err := repo.List(repository.TitleFilter{Search: &q, Sort: "bogus", Order: "asc"})
	require.NoError(t, err)
	require.Len(t, resFallback.Titles, 3)
	assert.Equal(t, idExact, resFallback.Titles[0].ID)
}
