package service

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service/matching"
)

// SuggestedParent describes an existing library series that a resolved AniList
// sequel can safely be attached to as Season N after explicit user confirmation.
type SuggestedParent struct {
	TitleID       int64  `json:"title_id"`
	TitleName     string `json:"title_name"`
	SeasonNumber  int    `json:"season_number"`
	SeasonExists  bool   `json:"season_exists"`
	SeasonID      *int64 `json:"season_id,omitempty"`
	MatchReason   string `json:"match_reason"` // "shared_ids" | "anilist_sequel"
	RootAniListID int64  `json:"root_anilist_id"`
}

const (
	// SuggestedParentReasonSharedIDs indicates the sequel shares at least one
	// external ID (TMDB, TVDB, or IMDb) with the parent series.
	SuggestedParentReasonSharedIDs = "shared_ids"
	// SuggestedParentReasonAniListSequel indicates the sequel has no separate
	// TMDB/TVDB/IMDb ID of its own and traces back to the parent on AniList.
	SuggestedParentReasonAniListSequel = "anilist_sequel"
)

// EvaluateSuggestedParent is a pure decision function enforcing strict
// franchise-protection guards before suggesting attaching an AniList entry as
// a season of an existing series. It returns nil whenever identity is ambiguous
// or conflicts with a distinct series.
func EvaluateSuggestedParent(
	result *matching.MatchResult,
	chain *matching.SeasonChain,
	parentByRoot *model.Title,
	alreadyLinked *repository.AniListSeasonLookup,
	parentSeasons []model.Season,
) *SuggestedParent {
	if result == nil || result.AniListID <= 0 || result.TitleType != model.TitleTypeSeries {
		return nil
	}
	if alreadyLinked != nil {
		return nil
	}
	if chain == nil || chain.IsRoot || !chain.RootIsSeries || chain.SeasonNumber < 2 {
		return nil
	}
	if parentByRoot == nil || parentByRoot.Type != model.TitleTypeSeries {
		return nil
	}
	if parentByRoot.AniListID != nil && *parentByRoot.AniListID == result.AniListID {
		return nil
	}

	hasTMDBConflict := result.TMDBID > 0 && parentByRoot.TMDBID != nil && *parentByRoot.TMDBID > 0 && result.TMDBID != *parentByRoot.TMDBID
	hasTVDBConflict := result.TVDBID > 0 && parentByRoot.TVDBID != nil && *parentByRoot.TVDBID > 0 && result.TVDBID != *parentByRoot.TVDBID
	hasIMDBConflict := result.IMDBID != "" && parentByRoot.IMDBID != nil && *parentByRoot.IMDBID != "" && !strings.EqualFold(result.IMDBID, *parentByRoot.IMDBID)
	if hasTMDBConflict || hasTVDBConflict || hasIMDBConflict {
		return nil
	}

	sharesTMDB := result.TMDBID > 0 && parentByRoot.TMDBID != nil && result.TMDBID == *parentByRoot.TMDBID
	sharesTVDB := result.TVDBID > 0 && parentByRoot.TVDBID != nil && result.TVDBID == *parentByRoot.TVDBID
	sharesIMDB := result.IMDBID != "" && parentByRoot.IMDBID != nil && strings.EqualFold(result.IMDBID, *parentByRoot.IMDBID)

	hasOwnExternalID := result.TMDBID > 0 || result.TVDBID > 0 || result.IMDBID != ""

	var reason string
	switch {
	case sharesTMDB || sharesTVDB || sharesIMDB:
		reason = SuggestedParentReasonSharedIDs
	case !hasOwnExternalID:
		reason = SuggestedParentReasonAniListSequel
	default:
		// The entry carries its own TMDB/TVDB/IMDb ID that is not shared with
		// the parent — refuse to suggest merging a potentially distinct series.
		return nil
	}

	sp := &SuggestedParent{
		TitleID:       parentByRoot.ID,
		TitleName:     parentByRoot.PrimaryName(),
		SeasonNumber:  chain.SeasonNumber,
		MatchReason:   reason,
		RootAniListID: chain.RootID,
	}
	for i := range parentSeasons {
		if parentSeasons[i].SeasonNumber == chain.SeasonNumber {
			sid := parentSeasons[i].ID
			sp.SeasonExists = true
			sp.SeasonID = &sid
			break
		}
	}
	return sp
}

// SuggestParentSeries checks whether a resolved AniList URL corresponds to a
// sequel season of an existing series already in the library, applying strict
// franchise-protection guards. Returns (nil, nil) when no safe match exists.
func (s *TitleService) SuggestParentSeries(ctx context.Context, result *matching.MatchResult) (*SuggestedParent, error) {
	if s == nil || s.pipeline == nil || s.titles == nil || result == nil {
		return nil, nil
	}
	if result.AniListID <= 0 || result.TitleType != model.TitleTypeSeries {
		return nil, nil
	}

	covRepo := repository.NewAniListCoverageRepository(s.db)
	alreadyLinked, err := covRepo.FindSeasonByAniListID(ctx, result.AniListID)
	if err != nil {
		return nil, err
	}
	if alreadyLinked != nil {
		return nil, nil
	}

	chain, err := s.pipeline.ResolveAniListSeason(ctx, result.AniListID)
	if err != nil || chain == nil || chain.IsRoot || !chain.RootIsSeries || chain.SeasonNumber < 2 {
		return nil, err
	}

	rootID := chain.RootID
	seriesType := model.TitleTypeSeries
	parentByRoot, err := s.titles.FindByExternalID(nil, nil, nil, &rootID, nil, &seriesType)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if parentByRoot == nil {
		// Fall back to season-level AniList mapping in case the root series ID
		// lives in season_external_ids rather than titles.anilist_id.
		rootSeason, err := covRepo.FindSeasonByAniListID(ctx, rootID)
		if err != nil {
			return nil, err
		}
		if rootSeason != nil {
			parentByRoot, err = s.titles.GetByID(rootSeason.TitleID)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
		}
	}
	if parentByRoot == nil {
		return nil, nil
	}

	return EvaluateSuggestedParent(result, chain, parentByRoot, alreadyLinked, parentByRoot.Seasons), nil
}
