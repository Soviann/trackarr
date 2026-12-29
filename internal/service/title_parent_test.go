package service_test

import (
	"testing"

	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/service/matching"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func int64Ptr(v int64) *int64    { return &v }
func stringPtr(v string) *string { return &v }

func TestEvaluateSuggestedParent(t *testing.T) {
	parentBase := &model.Title{
		ID:        10,
		Type:      model.TitleTypeSeries,
		AniListID: int64Ptr(1001),
		TMDBID:    int64Ptr(500),
		TVDBID:    int64Ptr(600),
		IMDBID:    stringPtr("tt1234567"),
		Names:     []model.TitleName{{Name: "Parent Series", IsPrimary: true}},
	}
	parentNoExtIDs := &model.Title{
		ID:        11,
		Type:      model.TitleTypeSeries,
		AniListID: int64Ptr(1001),
		Names:     []model.TitleName{{Name: "Parent Unmatched", IsPrimary: true}},
	}
	s1 := model.Season{ID: 101, TitleID: 10, SeasonNumber: 1}
	s2 := model.Season{ID: 102, TitleID: 10, SeasonNumber: 2}

	sequelChain := &matching.SeasonChain{
		RootID:       1001,
		RootTitle:    "Parent Series",
		SeasonNumber: 2,
		IsRoot:       false,
		RootIsSeries: true,
	}

	t.Run("shared TMDB ID with existing season 2", func(t *testing.T) {
		res := &matching.MatchResult{AniListID: 2002, TitleType: model.TitleTypeSeries, TMDBID: 500}
		got := service.EvaluateSuggestedParent(res, sequelChain, parentBase, nil, []model.Season{s1, s2})
		require.NotNil(t, got)
		assert.Equal(t, int64(10), got.TitleID)
		assert.Equal(t, "Parent Series", got.TitleName)
		assert.Equal(t, 2, got.SeasonNumber)
		assert.True(t, got.SeasonExists)
		require.NotNil(t, got.SeasonID)
		assert.Equal(t, int64(102), *got.SeasonID)
		assert.Equal(t, service.SuggestedParentReasonSharedIDs, got.MatchReason)
	})

	t.Run("shared IMDb ID case-insensitive with missing season 2", func(t *testing.T) {
		res := &matching.MatchResult{AniListID: 2002, TitleType: model.TitleTypeSeries, IMDBID: "TT1234567"}
		got := service.EvaluateSuggestedParent(res, sequelChain, parentBase, nil, []model.Season{s1})
		require.NotNil(t, got)
		assert.False(t, got.SeasonExists)
		assert.Nil(t, got.SeasonID)
		assert.Equal(t, service.SuggestedParentReasonSharedIDs, got.MatchReason)
	})

	t.Run("shared TVDB ID", func(t *testing.T) {
		res := &matching.MatchResult{AniListID: 2002, TitleType: model.TitleTypeSeries, TVDBID: 600}
		got := service.EvaluateSuggestedParent(res, sequelChain, parentBase, nil, []model.Season{s1})
		require.NotNil(t, got)
		assert.Equal(t, service.SuggestedParentReasonSharedIDs, got.MatchReason)
	})

	t.Run("no external IDs offers anilist_sequel confirmation", func(t *testing.T) {
		res := &matching.MatchResult{AniListID: 2002, TitleType: model.TitleTypeSeries}
		got := service.EvaluateSuggestedParent(res, sequelChain, parentBase, nil, []model.Season{s1})
		require.NotNil(t, got)
		assert.Equal(t, service.SuggestedParentReasonAniListSequel, got.MatchReason)
	})

	t.Run("rejects conflicting TMDB ID (distinct series)", func(t *testing.T) {
		res := &matching.MatchResult{AniListID: 2002, TitleType: model.TitleTypeSeries, TMDBID: 999}
		assert.Nil(t, service.EvaluateSuggestedParent(res, sequelChain, parentBase, nil, []model.Season{s1}))
	})

	t.Run("rejects conflicting TVDB ID even when TMDB matches", func(t *testing.T) {
		res := &matching.MatchResult{AniListID: 2002, TitleType: model.TitleTypeSeries, TMDBID: 500, TVDBID: 999}
		assert.Nil(t, service.EvaluateSuggestedParent(res, sequelChain, parentBase, nil, []model.Season{s1}))
	})

	t.Run("rejects conflicting IMDb ID (distinct series)", func(t *testing.T) {
		res := &matching.MatchResult{AniListID: 2002, TitleType: model.TitleTypeSeries, IMDBID: "tt9999999"}
		assert.Nil(t, service.EvaluateSuggestedParent(res, sequelChain, parentBase, nil, []model.Season{s1}))
	})

	t.Run("rejects own external ID when parent has none", func(t *testing.T) {
		res := &matching.MatchResult{AniListID: 2002, TitleType: model.TitleTypeSeries, TMDBID: 777}
		assert.Nil(t, service.EvaluateSuggestedParent(res, sequelChain, parentNoExtIDs, nil, []model.Season{s1}))
	})

	t.Run("rejects movie result", func(t *testing.T) {
		res := &matching.MatchResult{AniListID: 2002, TitleType: model.TitleTypeMovie}
		assert.Nil(t, service.EvaluateSuggestedParent(res, sequelChain, parentBase, nil, []model.Season{s1}))
	})

	t.Run("rejects movie root chain", func(t *testing.T) {
		res := &matching.MatchResult{AniListID: 2002, TitleType: model.TitleTypeSeries}
		movieRoot := &matching.SeasonChain{RootID: 1001, SeasonNumber: 2, IsRoot: false, RootIsSeries: false}
		assert.Nil(t, service.EvaluateSuggestedParent(res, movieRoot, parentBase, nil, []model.Season{s1}))
	})

	t.Run("rejects root entry and season 1", func(t *testing.T) {
		res := &matching.MatchResult{AniListID: 2002, TitleType: model.TitleTypeSeries}
		assert.Nil(t, service.EvaluateSuggestedParent(res, &matching.SeasonChain{RootID: 1001, SeasonNumber: 1, IsRoot: true, RootIsSeries: true}, parentBase, nil, []model.Season{s1}))
		assert.Nil(t, service.EvaluateSuggestedParent(res, &matching.SeasonChain{RootID: 1001, SeasonNumber: 1, IsRoot: false, RootIsSeries: true}, parentBase, nil, []model.Season{s1}))
	})

	t.Run("rejects already linked AniList ID", func(t *testing.T) {
		res := &matching.MatchResult{AniListID: 2002, TitleType: model.TitleTypeSeries}
		linked := &repository.AniListSeasonLookup{SeasonID: 102, TitleID: 10, SeasonNumber: 2}
		assert.Nil(t, service.EvaluateSuggestedParent(res, sequelChain, parentBase, linked, []model.Season{s1, s2}))
	})

	t.Run("rejects parent main AniList ID self-match", func(t *testing.T) {
		res := &matching.MatchResult{AniListID: 1001, TitleType: model.TitleTypeSeries}
		assert.Nil(t, service.EvaluateSuggestedParent(res, sequelChain, parentBase, nil, []model.Season{s1}))
	})
}
