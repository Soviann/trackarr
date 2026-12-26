package service

import (
	"context"
	"net/http"

	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service/matching"
)

// SetPushHTTPClientForTest swaps the package-level pushHTTPClient so push
// tests can inject a stub RoundTripper. Returns a restore func.
func SetPushHTTPClientForTest(c *http.Client) func() {
	prev := pushHTTPClient
	pushHTTPClient = c
	return func() { pushHTTPClient = prev }
}

// BuildPushPayloadForTest exposes buildPushPayload to the external test package
// so optional tag resolution and JSON serialization can be asserted directly.
func BuildPushPayloadForTest(ctx context.Context, title, body, url string) ([]byte, error) {
	return buildPushPayload(ctx, title, body, url)
}

// BuildEnrichmentUpdateForTest exposes buildEnrichmentUpdate to the external
// test package so its ID-lock and PreserveMatch behavior can be asserted.
func BuildEnrichmentUpdateForTest(result *matching.MatchResult, payload EnrichmentPayload) repository.TitleUpdate {
	return buildEnrichmentUpdate(result, payload)
}

// IsSearchSourceForTest exposes isSearchSource for unit tests.
func IsSearchSourceForTest(source string) bool {
	return isSearchSource(source)
}

// ResolvedNameForTest exposes resolvedName for unit tests.
func ResolvedNameForTest(result *matching.MatchResult, payload EnrichmentPayload) string {
	return resolvedName(result, payload)
}

// Season-action kinds re-exported (as plain int) for the external test package.
var (
	SeasonActionNoneForTest       = int(seasonActionNone)
	SeasonActionLegacyForTest     = int(seasonActionLegacy)
	SeasonActionLegacyRootForTest = int(seasonActionLegacyRoot)
	SeasonActionMergeIntoForTest  = int(seasonActionMergeInto)
	SeasonActionCreateRootForTest = int(seasonActionCreateRoot)
)

// SeasonActionForTest mirrors seasonAction for assertions in the external test
// package, exposing the otherwise-unexported decision fields.
type SeasonActionForTest struct {
	Kind     int
	ParentID int64
	Offset   int
}

// DecideSeasonActionForTest exposes decideSeasonAction to the external test
// package so the franchise-protection rule table is unit-testable.
func DecideSeasonActionForTest(chain *matching.SeasonChain, result *matching.MatchResult, parentByIDs, parentByRoot *model.Title) SeasonActionForTest {
	a := decideSeasonAction(chain, result, parentByIDs, parentByRoot)
	return SeasonActionForTest{Kind: int(a.Kind), ParentID: a.ParentID, Offset: a.Offset}
}

// RefreshAniListSeasonScoresForTest exposes refreshAniListSeasonScores to the
// external test package so per-title deduplication can be unit-tested directly.
func RefreshAniListSeasonScoresForTest(s *BackgroundService, ctx context.Context, title *repository.TitleLite, result *RefreshResult) {
	s.refreshAniListSeasonScores(ctx, title, result)
}

// RefreshAniListRelationsForTest exposes refreshAniListRelations to the
// external test package so per-title deduplication can be unit-tested directly.
func RefreshAniListRelationsForTest(s *BackgroundService, ctx context.Context, title *repository.TitleLite, result *RefreshResult) {
	s.refreshAniListRelations(ctx, title, result)
}

// ProcessDueTasksForTest exposes processDueTasks to the external test package
// so batch SSE event coalescing can be asserted deterministically.
func ProcessDueTasksForTest(w *TaskQueueWorker, ctx context.Context) {
	w.processDueTasks(ctx)
}

// CatchUpExtendedCreditsBatchForTest exposes catchUpExtendedCreditsBatch to
// the external test package so bulk SSE emission can be asserted directly.
func CatchUpExtendedCreditsBatchForTest(s *BackgroundService, ctx context.Context, batchSize int) int {
	return s.catchUpExtendedCreditsBatch(ctx, batchSize)
}
