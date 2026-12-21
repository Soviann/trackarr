package repository_test

import (
	"context"
	"testing"

	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWatchedEpisodeNumbers(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleID := testutil.InsertTitle(t, db, "Test Title", true)
	seasonID := testutil.InsertSeason(t, db, titleID, 1)

	// Seed episodes 1..5; mark 1, 2 and 4 watched (out of order to prove sort).
	testutil.SeedEpisode(t, db, seasonID, 3, "", false)
	testutil.SeedEpisode(t, db, seasonID, 1, "", true)
	testutil.SeedEpisode(t, db, seasonID, 5, "", false)
	testutil.SeedEpisode(t, db, seasonID, 4, "", true)
	testutil.SeedEpisode(t, db, seasonID, 2, "", true)

	repo := repository.NewSeasonRepository(db)
	nums, err := repo.WatchedEpisodeNumbers(context.Background(), seasonID)
	require.NoError(t, err)
	assert.Equal(t, []int{1, 2, 4}, nums)
}

func TestWatchedEpisodeNumbers_NoneWatched(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleID := testutil.InsertTitle(t, db, "Test Title", true)
	seasonID := testutil.InsertSeason(t, db, titleID, 1)
	testutil.SeedEpisode(t, db, seasonID, 1, "", false)

	repo := repository.NewSeasonRepository(db)
	nums, err := repo.WatchedEpisodeNumbers(context.Background(), seasonID)
	require.NoError(t, err)
	assert.Empty(t, nums)
}

func TestListWithProgressByTitleID(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleID := testutil.InsertTitle(t, db, "Main Anime", true)
	otherTitleID := testutil.InsertTitle(t, db, "Other Anime", true)

	// Insert out of season_number order to verify ORDER BY season_number ASC.
	s2 := testutil.UpsertSeason(t, db, titleID, 2, 12).ID
	testutil.SeedEpisode(t, db, s2, 1, "", true)
	testutil.SeedEpisode(t, db, s2, 2, "", true)
	testutil.SeedEpisode(t, db, s2, 3, "", false)

	s0 := testutil.InsertSeason(t, db, titleID, 0) // total_episodes = NULL, falls back to row count (2)
	testutil.SeedEpisode(t, db, s0, 1, "", true)
	testutil.SeedEpisode(t, db, s0, 2, "", false)

	s3 := testutil.UpsertSeason(t, db, titleID, 3, 5).ID // explicit total_episodes with no episode rows yet

	s1 := testutil.InsertSeason(t, db, titleID, 1) // total_episodes = NULL and no episodes -> 0

	// Unrelated title's season must be excluded.
	otherSeason := testutil.UpsertSeason(t, db, otherTitleID, 1, 10).ID
	testutil.SeedEpisode(t, db, otherSeason, 1, "", true)

	repo := repository.NewSeasonRepository(db)
	got, err := repo.ListWithProgressByTitleID(context.Background(), titleID)
	require.NoError(t, err)

	assert.Equal(t, []repository.SeasonWithProgress{
		{ID: s0, TitleID: titleID, SeasonNumber: 0, TotalEpisodes: 2, WatchedEpisodes: 1},
		{ID: s1, TitleID: titleID, SeasonNumber: 1, TotalEpisodes: 0, WatchedEpisodes: 0},
		{ID: s2, TitleID: titleID, SeasonNumber: 2, TotalEpisodes: 12, WatchedEpisodes: 2},
		{ID: s3, TitleID: titleID, SeasonNumber: 3, TotalEpisodes: 5, WatchedEpisodes: 0},
	}, got)
}

func TestListWithProgressByTitleID_Empty(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleID := testutil.InsertTitle(t, db, "No Seasons", true)

	repo := repository.NewSeasonRepository(db)
	got, err := repo.ListWithProgressByTitleID(context.Background(), titleID)
	require.NoError(t, err)
	assert.NotNil(t, got)
	assert.Empty(t, got)

	missing, err := repo.ListWithProgressByTitleID(context.Background(), 999999)
	require.NoError(t, err)
	assert.NotNil(t, missing)
	assert.Empty(t, missing)
}

func TestListWithProgressByTitleID_CanceledContext(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleID := testutil.InsertTitle(t, db, "Canceled", true)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	repo := repository.NewSeasonRepository(db)
	got, err := repo.ListWithProgressByTitleID(ctx, titleID)
	require.Error(t, err)
	assert.Nil(t, got)
}
