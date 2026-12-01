package service

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service/matching"
)

const (
	MergeModeDirect = "direct"
	MergeModeSeason = "season"
)

// ErrMergeTypeMismatch is returned when attempting to merge titles of different media types.
var ErrMergeTypeMismatch = errors.New("season audit: cannot merge titles of different types")

var seasonSplitCueRegexes = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(?:season|saison)\s*(?:[2-9]|\d{2,}|ii|iii|iv|v|vi|vii|viii|ix|x)\b`),
	regexp.MustCompile(`(?i)\b(?:[2-9]|\d{2,})(?:st|nd|rd|th)\s*season\b`),
	regexp.MustCompile(`(?i)\b(?:part|cour)\s*(?:[2-9]|\d{2,}|ii|iii|iv|v)\b`),
	regexp.MustCompile(`(?i)\b(?:[2-9]|\d{2,})(?:nd|rd|th)\s*cour\b`),
	regexp.MustCompile(`(?i)\bS0?[2-9]\b`),
}

// SeasonAuditProposal is a suggested duplicate merge or season attachment:
// merge the source title into the target either directly or as a given season ordinal.
type SeasonAuditProposal struct {
	SourceTitleID      int64             `json:"source_title_id"`
	SourceName         string            `json:"source_name"`
	SourceYear         int               `json:"source_year"`
	SourceCoverURL     *string           `json:"source_cover_url"`
	SourceSeasonsCount int               `json:"source_seasons_count"`
	SourceMatchStatus  model.MatchStatus `json:"source_match_status"`
	TargetTitleID      int64             `json:"target_title_id"`
	TargetName         string            `json:"target_name"`
	TargetYear         int               `json:"target_year"`
	TargetCoverURL     *string           `json:"target_cover_url"`
	TargetSeasonsCount int               `json:"target_seasons_count"`
	TargetMatchStatus  model.MatchStatus `json:"target_match_status"`
	TitleType          model.TitleType   `json:"title_type"`
	MergeMode          string            `json:"merge_mode"`
	SeasonNumber       int               `json:"season_number"`
	SharedID           string            `json:"shared_id"`
}

// SeasonAuditService scans duplicate title groups (movies and series across all
// match statuses) and proposes direct merges or split-season attachments.
type SeasonAuditService struct {
	db       *sql.DB
	titles   *repository.TitleRepository
	audit    *repository.SeasonAuditRepository
	pipeline *matching.Pipeline
	titleSvc *TitleService
}

// NewSeasonAuditService creates a new SeasonAuditService.
func NewSeasonAuditService(db *sql.DB, titles *repository.TitleRepository, audit *repository.SeasonAuditRepository, pipeline *matching.Pipeline, titleSvc *TitleService) *SeasonAuditService {
	return &SeasonAuditService{db: db, titles: titles, audit: audit, pipeline: pipeline, titleSvc: titleSvc}
}

// Scan walks duplicate movie and series groups and returns one proposal per
// non-target member. Within a group the target is selected by AniList chain
// root → higher match_status → most seasons → metadata/watch richness → lowest id.
// AniList resolution is best-effort and skipped for movies.
func (s *SeasonAuditService) Scan(ctx context.Context) ([]SeasonAuditProposal, error) {
	groups, err := s.audit.DuplicateGroups()
	if err != nil {
		return nil, fmt.Errorf("season audit: scan groups: %w", err)
	}

	proposals := []SeasonAuditProposal{}
	for _, group := range groups {
		chains := make(map[int64]*matching.SeasonChain, len(group.Titles))
		for i := range group.Titles {
			m := &group.Titles[i]
			chains[m.ID] = s.resolveChain(ctx, m)
		}

		target := s.pickTarget(group.Titles, chains)
		if target == nil {
			continue
		}

		for i := range group.Titles {
			member := &group.Titles[i]
			if member.ID == target.ID {
				continue
			}

			dismissed, err := s.audit.IsDismissed(member.ID, target.ID)
			if err != nil {
				return nil, fmt.Errorf("season audit: is dismissed: %w", err)
			}
			if dismissed {
				continue
			}

			mergeMode, seasonNumber := determineMergeMode(target, member, chains)

			proposals = append(proposals, SeasonAuditProposal{
				SourceTitleID:      member.ID,
				SourceName:         member.PrimaryName(),
				SourceYear:         member.Year,
				SourceCoverURL:     member.CoverURL,
				SourceSeasonsCount: len(member.Seasons),
				SourceMatchStatus:  member.MatchStatus,
				TargetTitleID:      target.ID,
				TargetName:         target.PrimaryName(),
				TargetYear:         target.Year,
				TargetCoverURL:     target.CoverURL,
				TargetSeasonsCount: len(target.Seasons),
				TargetMatchStatus:  target.MatchStatus,
				TitleType:          target.Type,
				MergeMode:          mergeMode,
				SeasonNumber:       seasonNumber,
				SharedID:           group.SharedID,
			})
		}
	}

	slices.SortFunc(proposals, func(a, b SeasonAuditProposal) int {
		if c := strings.Compare(strings.ToLower(a.TargetName), strings.ToLower(b.TargetName)); c != 0 {
			return c
		}
		if c := cmp.Compare(a.TargetTitleID, b.TargetTitleID); c != 0 {
			return c
		}
		if c := cmp.Compare(a.SeasonNumber, b.SeasonNumber); c != 0 {
			return c
		}
		if c := strings.Compare(strings.ToLower(a.SourceName), strings.ToLower(b.SourceName)); c != 0 {
			return c
		}
		return cmp.Compare(a.SourceTitleID, b.SourceTitleID)
	})

	return proposals, nil
}

// resolveChain returns the member's AniList season chain, or nil when it is a
// movie, has no AniList id, the pipeline is unavailable, or resolution fails.
func (s *SeasonAuditService) resolveChain(ctx context.Context, t *model.Title) *matching.SeasonChain {
	if t.Type == model.TitleTypeMovie || s.pipeline == nil || t.AniListID == nil {
		return nil
	}
	chain, err := s.pipeline.ResolveAniListSeason(ctx, *t.AniListID)
	if err != nil {
		log.Printf("season audit: resolve anilist chain for title %d (anilist %d): %v", t.ID, *t.AniListID, err)
		return nil
	}
	return chain
}

// pickTarget chooses the canonical target of the group using priority:
// AniList chain root → higher match_status → most seasons → metadata/watch richness → lowest id.
func (s *SeasonAuditService) pickTarget(titles []model.Title, chains map[int64]*matching.SeasonChain) *model.Title {
	var best *model.Title
	for i := range titles {
		t := &titles[i]
		if best == nil || isBetterTarget(t, best, chains) {
			best = t
		}
	}
	return best
}

func isBetterTarget(cand, best *model.Title, chains map[int64]*matching.SeasonChain) bool {
	candRoot := chains[cand.ID] != nil && chains[cand.ID].IsRoot
	bestRoot := chains[best.ID] != nil && chains[best.ID].IsRoot
	if candRoot != bestRoot {
		return candRoot
	}

	if cr, br := matchStatusRank(cand.MatchStatus), matchStatusRank(best.MatchStatus); cr != br {
		return cr > br
	}

	if len(cand.Seasons) != len(best.Seasons) {
		return len(cand.Seasons) > len(best.Seasons)
	}

	if cr, br := targetRichnessScore(cand), targetRichnessScore(best); cr != br {
		return cr > br
	}

	if cand.WatchCount != best.WatchCount {
		return cand.WatchCount > best.WatchCount
	}

	if cand.TotalWatchMinutes != best.TotalWatchMinutes {
		return cand.TotalWatchMinutes > best.TotalWatchMinutes
	}

	return cand.ID < best.ID
}

func matchStatusRank(status model.MatchStatus) int {
	switch status {
	case model.MatchStatusConfirmed:
		return 3
	case model.MatchStatusPendingReview:
		return 2
	case model.MatchStatusUnconfirmed:
		return 1
	default:
		return 0
	}
}

func targetRichnessScore(t *model.Title) int {
	score := 0
	if t.TMDBID != nil && *t.TMDBID > 0 {
		score++
	}
	if t.IMDBID != nil && strings.TrimSpace(*t.IMDBID) != "" {
		score++
	}
	if t.MyRating != nil && *t.MyRating > 0 {
		score++
	}
	if t.WatchCount > 0 || t.TotalWatchMinutes > 0 {
		score++
	}
	if (t.RadarrID != nil && *t.RadarrID > 0) || (t.SonarrID != nil && *t.SonarrID > 0) {
		score++
	}
	return score
}

func determineMergeMode(target, member *model.Title, chains map[int64]*matching.SeasonChain) (string, int) {
	if target.Type == model.TitleTypeMovie || member.Type == model.TitleTypeMovie {
		return MergeModeDirect, 0
	}
	if target.MatchStatus != model.MatchStatusConfirmed || member.MatchStatus != model.MatchStatusConfirmed {
		return MergeModeDirect, 0
	}
	if chain := chains[member.ID]; chain != nil && !chain.IsRoot && chain.SeasonNumber > 0 {
		return MergeModeSeason, chain.SeasonNumber
	}
	if member.AniListID != nil && *member.AniListID > 0 && target.AniListID != nil && *target.AniListID > 0 && *member.AniListID != *target.AniListID {
		return MergeModeSeason, 0
	}
	if cue := extractSeasonSplitCue(member.PrimaryName()); cue != "" && cue != extractSeasonSplitCue(target.PrimaryName()) {
		return MergeModeSeason, 0
	}
	return MergeModeDirect, 0
}

func extractSeasonSplitCue(name string) string {
	for _, re := range seasonSplitCueRegexes {
		if m := re.FindString(name); m != "" {
			return strings.ToLower(strings.Join(strings.Fields(m), " "))
		}
	}
	return ""
}

// Accept merges the source title into the target directly (for movies or
// seasonNumber <= 0) or as the given season ordinal (for split-season series).
// Cross-type merges are rejected. Records a match event on the surviving target.
func (s *SeasonAuditService) Accept(ctx context.Context, sourceID, targetID int64, seasonNumber int) error {
	if sourceID == targetID {
		return fmt.Errorf("season audit: cannot merge title %d into itself", sourceID)
	}
	source, err := s.titles.GetByID(sourceID)
	if err != nil {
		return fmt.Errorf("season audit: load source %d: %w", sourceID, err)
	}
	target, err := s.titles.GetByID(targetID)
	if err != nil {
		return fmt.Errorf("season audit: load target %d: %w", targetID, err)
	}
	if source.Type != target.Type {
		return fmt.Errorf("%w: %s (%s) into %s (%s)", ErrMergeTypeMismatch, source.PrimaryName(), source.Type, target.PrimaryName(), target.Type)
	}

	sourceName := source.PrimaryName()
	targetName := target.PrimaryName()

	offset := 0
	if source.Type == model.TitleTypeSeries && seasonNumber > 0 {
		offset = seasonNumber - 1
	}

	if err := s.titleSvc.Merge(ctx, s.db, targetID, sourceID, &offset); err != nil {
		return fmt.Errorf("season audit: merge %d into %d: %w", sourceID, targetID, err)
	}

	detail := fmt.Sprintf("%q merged into %q", sourceName, targetName)
	if source.Type == model.TitleTypeSeries && seasonNumber > 0 {
		detail = fmt.Sprintf("%q attached as Season %d of %q", sourceName, seasonNumber, targetName)
	}
	if err := database.WithTxContext(ctx, s.db, func(tx *sql.Tx) error {
		return repository.NewMatchEventWriter(tx).Create(ctx, targetID, model.MatchEventSeasonAttached, detail)
	}); err != nil {
		return fmt.Errorf("season audit: record event: %w", err)
	}
	return nil
}

// Dismiss records that the (source, target) proposal should not be surfaced again.
func (s *SeasonAuditService) Dismiss(ctx context.Context, sourceID, targetID int64) error {
	if err := database.WithTxContext(ctx, s.db, func(tx *sql.Tx) error {
		return repository.NewSeasonAuditWriter(tx).Dismiss(ctx, sourceID, targetID)
	}); err != nil {
		return fmt.Errorf("season audit: dismiss %d->%d: %w", sourceID, targetID, err)
	}
	return nil
}
