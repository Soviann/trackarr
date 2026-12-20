package repository_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAniListCoverageRepository_GetAniListCoverage(t *testing.T) {
	ctx := context.Background()

	t.Run("boundary_empty_database_returns_non_nil_slices", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		repo := repository.NewAniListCoverageRepository(db)

		cov, err := repo.GetAniListCoverage(ctx, 0)
		require.NoError(t, err)
		assert.Equal(t, 0, cov.MappedAnimeCount)
		assert.Equal(t, 0, cov.MissingSeasonsCount)
		assert.Equal(t, 0, cov.MissingMoviesCount)
		assert.NotNil(t, cov.MissingSeasons)
		assert.NotNil(t, cov.MissingMovies)
		assert.Empty(t, cov.MissingSeasons)
		assert.Empty(t, cov.MissingMovies)

		raw, err := json.Marshal(cov)
		require.NoError(t, err)
		assert.Contains(t, string(raw), `"missing_seasons":[]`)
		assert.Contains(t, string(raw), `"missing_movies":[]`)
	})

	t.Run("nominal_counts_ordering_and_ignores_non_anime", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		repo := repository.NewAniListCoverageRepository(db)

		// Mapped anime series with 2 seasons (S1 mapped with 2 split-cour parts, S2 missing).
		seriesPartialID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			IsAnime:     true,
			Year:        2021,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Beta Anime", Language: "en", IsPrimary: true}})
		partialS1 := testutil.InsertSeason(t, db, seriesPartialID, 1)
		partialS2 := testutil.InsertSeason(t, db, seriesPartialID, 2)
		testutil.InsertSeasonExternalID(t, db, partialS1, repository.ProviderAniList, "1001")
		testutil.InsertSeasonExternalID(t, db, partialS1, repository.ProviderAniList, "1002")

		// Unmapped anime series with 2 seasons (display name prefers fr over en).
		seriesUnmappedID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			IsAnime:     true,
			Year:        2020,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{
			{Name: "Zeta English", Language: "en", IsPrimary: true},
			{Name: "Alpha Francais", Language: "fr", IsPrimary: false},
		})
		unmappedS2 := testutil.InsertSeason(t, db, seriesUnmappedID, 2)
		unmappedS1 := testutil.InsertSeason(t, db, seriesUnmappedID, 1)

		// Mapped anime movie (counted once in MappedAnimeCount).
		_ = testutil.InsertMovieTitle(t, db, "Mapped Movie", 5001)

		// Unmapped anime movies: NULL anilist_id and zero anilist_id.
		movieNullID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			IsAnime:     true,
			Year:        2019,
			AniListID:   nil,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Charlie Movie", Language: "en", IsPrimary: true}})
		zero := int64(0)
		movieZeroID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			IsAnime:     true,
			Year:        2022,
			AniListID:   &zero,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Alpha Movie", Language: "en", IsPrimary: true}})

		// Non-anime series & movie must be ignored completely.
		nonAnimeSeriesID := testutil.InsertTitle(t, db, "Regular Show", false)
		_ = testutil.InsertSeason(t, db, nonAnimeSeriesID, 1)
		_ = testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			IsAnime:     false,
			Year:        2023,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Regular Movie", Language: "en", IsPrimary: true}})

		cov, err := repo.GetAniListCoverage(ctx, 0)
		require.NoError(t, err)
		assert.Equal(t, 2, cov.MappedAnimeCount, "counts Beta Anime (series) and Mapped Movie once each")
		assert.Equal(t, 3, cov.MissingSeasonsCount)
		assert.Equal(t, 2, cov.MissingMoviesCount)

		require.Equal(t, []repository.AniListMissingSeasonItem{
			{TitleID: seriesUnmappedID, TitleName: "Alpha Francais", Year: 2020, SeasonID: unmappedS1, SeasonNumber: 1},
			{TitleID: seriesUnmappedID, TitleName: "Alpha Francais", Year: 2020, SeasonID: unmappedS2, SeasonNumber: 2},
			{TitleID: seriesPartialID, TitleName: "Beta Anime", Year: 2021, SeasonID: partialS2, SeasonNumber: 2},
		}, cov.MissingSeasons)

		require.Equal(t, []repository.AniListMissingMovieItem{
			{TitleID: movieZeroID, TitleName: "Alpha Movie", Year: 2022},
			{TitleID: movieNullID, TitleName: "Charlie Movie", Year: 2019},
		}, cov.MissingMovies)

		// Boundary: limit caps lists while counts stay exact.
		limited, err := repo.GetAniListCoverage(ctx, 1)
		require.NoError(t, err)
		assert.Equal(t, 2, limited.MappedAnimeCount)
		assert.Equal(t, 3, limited.MissingSeasonsCount)
		assert.Equal(t, 2, limited.MissingMoviesCount)
		assert.Len(t, limited.MissingSeasons, 1)
		assert.Equal(t, unmappedS1, limited.MissingSeasons[0].SeasonID)
		assert.Len(t, limited.MissingMovies, 1)
		assert.Equal(t, movieZeroID, limited.MissingMovies[0].TitleID)
	})

	t.Run("error_canceled_context", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		repo := repository.NewAniListCoverageRepository(db)

		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()

		_, err := repo.GetAniListCoverage(canceledCtx, 10)
		assert.Error(t, err)
	})
}

func TestAniListCoverageRepository_PushableAndLookup(t *testing.T) {
	ctx := context.Background()

	t.Run("boundary_empty_database", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		repo := repository.NewAniListCoverageRepository(db)

		seasons, err := repo.ListAniListPushableSeasons(ctx)
		require.NoError(t, err)
		assert.NotNil(t, seasons)
		assert.Empty(t, seasons)

		movies, err := repo.ListAniListPushableMovies(ctx)
		require.NoError(t, err)
		assert.NotNil(t, movies)
		assert.Empty(t, movies)

		found, err := repo.FindSeasonByAniListID(ctx, 12345)
		require.NoError(t, err)
		assert.Nil(t, found)

		foundZero, err := repo.FindSeasonByAniListID(ctx, 0)
		require.NoError(t, err)
		assert.Nil(t, foundZero)
	})

	t.Run("nominal_pushable_distinct_ordered_and_season_lookup", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		repo := repository.NewAniListCoverageRepository(db)

		seriesID := testutil.InsertTitle(t, db, "Split Cour", true)
		s1 := testutil.InsertSeason(t, db, seriesID, 1)
		s2 := testutil.InsertSeason(t, db, seriesID, 2)
		_ = testutil.InsertSeason(t, db, seriesID, 3) // unmapped

		testutil.InsertSeasonExternalID(t, db, s2, repository.ProviderAniList, "20200")
		testutil.InsertSeasonExternalID(t, db, s1, repository.ProviderAniList, "10100")
		testutil.InsertSeasonExternalID(t, db, s1, repository.ProviderAniList, "10101") // second part on same season

		movie1 := testutil.InsertMovieTitle(t, db, "Movie 1", 7001)
		movie2 := testutil.InsertMovieTitle(t, db, "Movie 2", 7002)
		zero := int64(0)
		_ = testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			IsAnime:     true,
			Year:        2024,
			AniListID:   &zero,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Zero AniList Movie", Language: "en", IsPrimary: true}})
		nonAnimeAniList := int64(9999)
		_ = testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeMovie,
			IsAnime:     false,
			Year:        2024,
			AniListID:   &nonAnimeAniList,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Non Anime Movie", Language: "en", IsPrimary: true}})

		seasons, err := repo.ListAniListPushableSeasons(ctx)
		require.NoError(t, err)
		assert.Equal(t, []int64{s1, s2}, seasons)

		movies, err := repo.ListAniListPushableMovies(ctx)
		require.NoError(t, err)
		assert.Equal(t, []int64{movie1, movie2}, movies)

		lookup, err := repo.FindSeasonByAniListID(ctx, 10101)
		require.NoError(t, err)
		require.NotNil(t, lookup)
		assert.Equal(t, &repository.AniListSeasonLookup{
			SeasonID:     s1,
			TitleID:      seriesID,
			SeasonNumber: 1,
		}, lookup)

		missing, err := repo.FindSeasonByAniListID(ctx, 88888)
		require.NoError(t, err)
		assert.Nil(t, missing)
	})

	t.Run("error_canceled_context", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		repo := repository.NewAniListCoverageRepository(db)

		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()

		_, err := repo.ListAniListPushableSeasons(canceledCtx)
		assert.Error(t, err)

		_, err = repo.ListAniListPushableMovies(canceledCtx)
		assert.Error(t, err)

		_, err = repo.FindSeasonByAniListID(canceledCtx, 10101)
		assert.Error(t, err)
	})
}
