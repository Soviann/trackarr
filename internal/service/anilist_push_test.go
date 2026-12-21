package service_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/service/matching"
	"github.com/Soviann/trackarr/internal/service/notifications"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ptrInt(v int) *int { return &v }

// seq returns []int{a, a+1, ..., b}.
func seq(a, b int) []int {
	out := make([]int, 0, b-a+1)
	for i := a; i <= b; i++ {
		out = append(out, i)
	}
	return out
}

type fakeAniListClient struct {
	calls       []matching.SaveMediaListEntryInput
	errToReturn error
	// detailsByID is an optional map of AniList ID → details for GetAnimeDetails.
	// When nil or id is missing, a default fixture is returned.
	detailsByID    map[int64]*matching.AniListDetails
	detailsErrByID map[int64]error
	detailsCalls   []int64
}

func (f *fakeAniListClient) SaveMediaListEntry(_ context.Context, in matching.SaveMediaListEntryInput, _ string) error {
	f.calls = append(f.calls, in)
	return f.errToReturn
}

func (f *fakeAniListClient) GetAnimeDetails(_ context.Context, anilistID int64) (*matching.AniListDetails, error) {
	f.detailsCalls = append(f.detailsCalls, anilistID)
	if f.detailsErrByID != nil {
		if err, ok := f.detailsErrByID[anilistID]; ok {
			return nil, err
		}
	}
	if f.detailsByID != nil {
		if d, ok := f.detailsByID[anilistID]; ok {
			return d, nil
		}
	}
	eps := 12
	score := 80
	start := "2023-01-01"
	return &matching.AniListDetails{ID: anilistID, Episodes: &eps, AverageScore: &score, StartDate: &start}, nil
}

func TestDeriveSeasonState(t *testing.T) {
	tests := []struct {
		name                           string
		titleStatus                    string
		totalEpisodes, watchedEpisodes int
		wantStatus                     string
		wantProgress                   int
	}{
		{"plan_to_watch, none watched", "plan_to_watch", 10, 0, "PLANNING", 0},
		{"watching, 5/10", "watching", 10, 5, "CURRENT", 5},
		{"watching, all watched", "watching", 10, 10, "COMPLETED", 10},
		{"completed, all watched", "completed", 10, 10, "COMPLETED", 10},
		{"dropped, none watched", "dropped", 10, 0, "DROPPED", 0},
		{"dropped, 3/10 watched", "dropped", 10, 3, "DROPPED", 3},
		{"dropped, all watched — COMPLETED wins", "dropped", 10, 10, "COMPLETED", 10},
		{"watching, 0/10 (fallback CURRENT)", "watching", 10, 0, "CURRENT", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotStatus, gotProgress := service.DeriveSeasonState(tt.titleStatus, tt.totalEpisodes, tt.watchedEpisodes)
			assert.Equal(t, tt.wantStatus, gotStatus)
			assert.Equal(t, tt.wantProgress, gotProgress)
		})
	}
}

// TestDerivePartStates_SingleNilCountCompletes guards the freshly-linked-season
// regression: a single AniList part whose anilist_episode_count is still NULL
// (the daily refresh hasn't reached it yet) must still reach COMPLETED when the
// whole season is watched, by falling back to the season's own total.
func TestDerivePartStates_SingleNilCountCompletes(t *testing.T) {
	parts := []model.AniListPart{
		{ExternalID: "123", EpisodeCount: nil},
	}

	// Fully watched (12/12) with seasonTotal=12 → COMPLETED + rating.
	got := service.DerivePartStates("watching", parts, seq(1, 12), 12)
	require.Len(t, got, 1)
	assert.Equal(t, int64(123), got[0].MediaID)
	assert.Equal(t, "COMPLETED", got[0].Status)
	assert.Equal(t, 12, got[0].Progress)
	assert.True(t, got[0].Rating)

	// Partial (6/12) → CURRENT(6), no rating.
	got = service.DerivePartStates("watching", parts, seq(1, 6), 12)
	require.Len(t, got, 1)
	assert.Equal(t, "CURRENT", got[0].Status)
	assert.Equal(t, 6, got[0].Progress)
	assert.False(t, got[0].Rating)
}

func TestDerivePartStates_TwoParts(t *testing.T) {
	parts := []model.AniListPart{
		{ExternalID: "100", EpisodeCount: ptrInt(12)},
		{ExternalID: "200", EpisodeCount: ptrInt(16)},
	}

	// All 28 watched → both parts COMPLETED at their full counts.
	got := service.DerivePartStates("watching", parts, seq(1, 28), 28)
	require.Len(t, got, 2)
	assert.Equal(t, int64(100), got[0].MediaID)
	assert.Equal(t, "COMPLETED", got[0].Status)
	assert.Equal(t, 12, got[0].Progress)
	assert.True(t, got[0].Rating)
	assert.Equal(t, int64(200), got[1].MediaID)
	assert.Equal(t, "COMPLETED", got[1].Status)
	assert.Equal(t, 16, got[1].Progress)
	assert.True(t, got[1].Rating)

	// Exactly part 1 watched → part1 COMPLETED(12), part2 CURRENT(0).
	got = service.DerivePartStates("watching", parts, seq(1, 12), 28)
	require.Len(t, got, 2)
	assert.Equal(t, "COMPLETED", got[0].Status)
	assert.Equal(t, 12, got[0].Progress)
	assert.Equal(t, "CURRENT", got[1].Status)
	assert.Equal(t, 0, got[1].Progress)
	assert.False(t, got[1].Rating)

	// 18 watched → part1 COMPLETED(12), part2 CURRENT(6).
	got = service.DerivePartStates("watching", parts, seq(1, 18), 28)
	require.Len(t, got, 2)
	assert.Equal(t, "COMPLETED", got[0].Status)
	assert.Equal(t, 12, got[0].Progress)
	assert.Equal(t, "CURRENT", got[1].Status)
	assert.Equal(t, 6, got[1].Progress)
}

func TestDerivePartStates_DroppedPartial(t *testing.T) {
	parts := []model.AniListPart{
		{ExternalID: "100", EpisodeCount: ptrInt(12)},
		{ExternalID: "200", EpisodeCount: ptrInt(16)},
	}

	// Dropped title, part1 fully watched, part2 partial: COMPLETED still wins
	// for the finished part; the unfinished part is DROPPED with its progress.
	got := service.DerivePartStates("dropped", parts, seq(1, 18), 28)
	require.Len(t, got, 2)
	assert.Equal(t, "COMPLETED", got[0].Status)
	assert.Equal(t, 12, got[0].Progress)
	assert.Equal(t, "DROPPED", got[1].Status)
	assert.Equal(t, 6, got[1].Progress)
	assert.True(t, got[1].Rating)
}

func TestDerivePartStates_OverflowAbsorbsRemainder(t *testing.T) {
	// Part 2 has an unknown count → it absorbs every watched episode past
	// part 1's range so nothing is dropped.
	parts := []model.AniListPart{
		{ExternalID: "100", EpisodeCount: ptrInt(12)},
		{ExternalID: "200", EpisodeCount: nil},
	}

	// seasonTotal=25 > maxWatched=20: the unknown-count part is NOT fully
	// watched (remaining = 25-12 = 13, only 8 of them seen), so it stays
	// CURRENT. (Passing seasonTotal=20 would legitimately complete it now.)
	got := service.DerivePartStates("watching", parts, seq(1, 20), 25)
	require.Len(t, got, 2)
	assert.Equal(t, "COMPLETED", got[0].Status)
	assert.Equal(t, 12, got[0].Progress)
	// Unknown count falls back to the season's remaining (13) > watched (8),
	// so the part is incomplete → CURRENT; remainder lands here, none dropped.
	assert.Equal(t, "CURRENT", got[1].Status)
	assert.Equal(t, 8, got[1].Progress)
}

func TestDerivePartStates_SkipsNonNumericID(t *testing.T) {
	parts := []model.AniListPart{
		{ExternalID: "100", EpisodeCount: ptrInt(12)},
		{ExternalID: "not-a-number", EpisodeCount: ptrInt(16)},
	}

	got := service.DerivePartStates("watching", parts, seq(1, 28), 28)
	// The non-numeric part is dropped entirely; only the parsed part emits.
	require.Len(t, got, 1)
	assert.Equal(t, int64(100), got[0].MediaID)
}

func TestShouldPushRating(t *testing.T) {
	assert.True(t, service.ShouldPushRating("COMPLETED"))
	assert.True(t, service.ShouldPushRating("DROPPED"))
	assert.False(t, service.ShouldPushRating("CURRENT"))
	assert.False(t, service.ShouldPushRating("PLANNING"))
}

func TestPushSeasonState_CurrentSkipsRating(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleID := testutil.InsertTitle(t, db, "Solo Leveling", true)
	seasonID := testutil.InsertSeason(t, db, titleID, 2)
	testutil.SetSeasonEpisodeCount(t, db, seasonID, 13)
	testutil.MarkEpisodesWatched(t, db, seasonID, 5)
	testutil.InsertSeasonExternalID(t, db, seasonID, "anilist", "166240")
	testutil.SetTitleStatus(t, db, titleID, "watching")
	testutil.SetTitleRating(t, db, titleID, 9)
	testutil.SetSetting(t, db, "anilist_token", "test-token")

	fake := &fakeAniListClient{}
	svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
	require.NoError(t, svc.PushSeasonState(context.Background(), seasonID))

	require.Len(t, fake.calls, 1)
	assert.Equal(t, int64(166240), fake.calls[0].MediaID)
	assert.Equal(t, "CURRENT", fake.calls[0].Status)
	assert.Equal(t, 5, fake.calls[0].Progress)
	assert.Nil(t, fake.calls[0].Score, "rating must not leak to a CURRENT season")
}

func TestPushSeasonState_CompletedPushesRating(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleID := testutil.InsertTitle(t, db, "Solo Leveling", true)
	seasonID := testutil.InsertSeason(t, db, titleID, 1)
	testutil.SetSeasonEpisodeCount(t, db, seasonID, 12)
	testutil.MarkEpisodesWatched(t, db, seasonID, 12)
	testutil.InsertSeasonExternalID(t, db, seasonID, "anilist", "113415")
	// Deliberately NO SetPartEpisodeCount: anilist_episode_count stays NULL, as
	// for a freshly linked season the daily refresh hasn't reached. The fully
	// watched season must still push COMPLETED + rating via the season-total
	// fallback (the regression this fix restores).
	testutil.SetTitleStatus(t, db, titleID, "watching")
	testutil.SetTitleRating(t, db, titleID, 8)
	testutil.SetSetting(t, db, "anilist_token", "test-token")

	fake := &fakeAniListClient{}
	svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
	require.NoError(t, svc.PushSeasonState(context.Background(), seasonID))

	require.Len(t, fake.calls, 1)
	assert.Equal(t, "COMPLETED", fake.calls[0].Status)
	require.NotNil(t, fake.calls[0].Score)
	assert.Equal(t, 8, *fake.calls[0].Score)
}

func TestPushSeasonState_MultiPartSplitsProgress(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleID := testutil.InsertTitle(t, db, "Attack on Titan", true)
	seasonID := testutil.InsertSeason(t, db, titleID, 4)
	// Final Season as one Trackarr season of 28 episodes, mapped to two
	// AniList parts (12 + 16). 18 watched → part1 COMPLETED(12), part2 CURRENT(6).
	testutil.SetSeasonEpisodeCount(t, db, seasonID, 28)
	testutil.MarkEpisodesWatched(t, db, seasonID, 18)
	testutil.InsertSeasonExternalID(t, db, seasonID, "anilist", "100")
	testutil.InsertSeasonExternalID(t, db, seasonID, "anilist", "200")
	testutil.SetPartEpisodeCount(t, db, seasonID, "anilist", "100", 12)
	testutil.SetPartEpisodeCount(t, db, seasonID, "anilist", "200", 16)
	testutil.SetTitleStatus(t, db, titleID, "watching")
	testutil.SetSetting(t, db, "anilist_token", "test-token")

	fake := &fakeAniListClient{}
	svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
	require.NoError(t, svc.PushSeasonState(context.Background(), seasonID))

	require.Len(t, fake.calls, 2)
	byMedia := make(map[int64]matching.SaveMediaListEntryInput, len(fake.calls))
	for _, c := range fake.calls {
		byMedia[c.MediaID] = c
	}
	require.Contains(t, byMedia, int64(100))
	require.Contains(t, byMedia, int64(200))
	assert.Equal(t, "COMPLETED", byMedia[100].Status)
	assert.Equal(t, 12, byMedia[100].Progress)
	assert.Equal(t, "CURRENT", byMedia[200].Status)
	assert.Equal(t, 6, byMedia[200].Progress)
}

func TestPushSeasonState_SkipsWhenNoMapping(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleID := testutil.InsertTitle(t, db, "Show", true)
	seasonID := testutil.InsertSeason(t, db, titleID, 1)
	testutil.SetSetting(t, db, "anilist_token", "test-token")

	fake := &fakeAniListClient{}
	svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
	require.NoError(t, svc.PushSeasonState(context.Background(), seasonID))
	assert.Empty(t, fake.calls)
}

func TestPushSeasonState_SkipsWhenTokenMissing(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleID := testutil.InsertTitle(t, db, "Show", true)
	seasonID := testutil.InsertSeason(t, db, titleID, 1)
	testutil.InsertSeasonExternalID(t, db, seasonID, "anilist", "100")

	fake := &fakeAniListClient{}
	svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
	require.NoError(t, svc.PushSeasonState(context.Background(), seasonID))
	assert.Empty(t, fake.calls)
}

func TestPushSeasonState_SkipsWhenTokenFlaggedInvalid(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleID := testutil.InsertTitle(t, db, "Show", true)
	seasonID := testutil.InsertSeason(t, db, titleID, 1)
	testutil.InsertSeasonExternalID(t, db, seasonID, "anilist", "100")
	testutil.SetSetting(t, db, "anilist_token", "test-token")
	testutil.SetSetting(t, db, "anilist_token_invalid", "true")

	fake := &fakeAniListClient{}
	svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
	require.NoError(t, svc.PushSeasonState(context.Background(), seasonID))
	assert.Empty(t, fake.calls)
}

type recordedNotif struct {
	event string
	title string
	body  string
	url   string
}

type recordingPushNotifier struct {
	calls  []recordedNotif
	err    error
	onSend func(ctx context.Context)
}

func (f *recordingPushNotifier) Subscribe(context.Context, string) error { return nil }
func (f *recordingPushNotifier) Unsubscribe(context.Context) error       { return nil }
func (f *recordingPushNotifier) HasSubscription() bool                   { return true }
func (f *recordingPushNotifier) SendNotification(ctx context.Context, title, body, url string) error {
	if f.onSend != nil {
		f.onSend(ctx)
	}
	f.calls = append(f.calls, recordedNotif{
		event: notifications.EventFromContext(ctx),
		title: title,
		body:  body,
		url:   url,
	})
	return f.err
}

func TestFormatAniListTokenExpired(t *testing.T) {
	frTitleNil, frBodyNil := service.FormatAniListTokenExpired(nil)
	assert.Contains(t, frTitleNil, "AniList")
	assert.Contains(t, frTitleNil, "expiré")
	assert.NotEmpty(t, frBodyNil)

	db := testutil.NewTestDB(t)
	settings := repository.NewSettingRepository(db)

	frTitle, frBody := service.FormatAniListTokenExpired(settings)
	assert.Equal(t, frTitleNil, frTitle)
	assert.Equal(t, frBodyNil, frBody)

	for _, lang := range []string{"en", "en-US"} {
		testutil.SetSetting(t, db, repository.SettingKeyMetadataLanguage, lang)
		enTitle, enBody := service.FormatAniListTokenExpired(settings)
		assert.Equal(t, "AniList token expired", enTitle)
		assert.Contains(t, enBody, "Reconnect")
	}
}

func TestPushSeasonState_On401FlagsTokenInvalid(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleID := testutil.InsertTitle(t, db, "Show", true)
	seasonID := testutil.InsertSeason(t, db, titleID, 1)
	testutil.SetSeasonEpisodeCount(t, db, seasonID, 12)
	testutil.MarkEpisodesWatched(t, db, seasonID, 12)
	testutil.InsertSeasonExternalID(t, db, seasonID, "anilist", "100")
	testutil.SetTitleStatus(t, db, titleID, "watching")
	testutil.SetSetting(t, db, "anilist_token", "test-token")

	fake := &fakeAniListClient{errToReturn: matching.TokenInvalidError{}}
	svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
	require.NoError(t, svc.PushSeasonState(context.Background(), seasonID))

	got, _ := testutil.GetSetting(t, db, "anilist_token_invalid")
	assert.Equal(t, "true", got)
}

func TestPushSeasonState_On401AlertsOnceUntilReset(t *testing.T) {
	const secretToken = "super-secret-anilist-token"

	db := testutil.NewTestDB(t)
	titleID := testutil.InsertTitle(t, db, "Attack on Titan", true)
	seasonID := testutil.InsertSeason(t, db, titleID, 4)
	testutil.SetSeasonEpisodeCount(t, db, seasonID, 24)
	testutil.MarkEpisodesWatched(t, db, seasonID, 24)
	// Two parts with known counts so both hit 401 inside the same call; only
	// the first false -> true transition may dispatch a notification.
	testutil.InsertSeasonExternalID(t, db, seasonID, "anilist", "100")
	testutil.InsertSeasonExternalID(t, db, seasonID, "anilist", "200")
	testutil.SetPartEpisodeCount(t, db, seasonID, "anilist", "100", 12)
	testutil.SetPartEpisodeCount(t, db, seasonID, "anilist", "200", 12)
	testutil.SetTitleStatus(t, db, titleID, "watching")
	testutil.SetSetting(t, db, repository.SettingKeyAniListToken, secretToken)

	movieID := testutil.InsertMovieTitle(t, db, "Your Name", 21519)
	testutil.SetTitleStatus(t, db, movieID, "completed")

	var committedBeforeNotify string
	notifier := &recordingPushNotifier{
		onSend: func(_ context.Context) {
			// A bounded query on writeDB succeeds only if the flag write tx has
			// already committed (MaxOpenConns = 1 would otherwise block).
			qctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			err := db.QueryRowContext(qctx, `SELECT value FROM settings WHERE key = ?`, repository.SettingKeyAniListTokenInvalid).Scan(&committedBeforeNotify)
			require.NoError(t, err)
		},
	}

	fake := &fakeAniListClient{errToReturn: matching.TokenInvalidError{}}
	svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
	svc.SetNotifier(notifier)

	// 1. First 401 on part 1 alerts once (FR default); part 2 sees "true" and stays silent.
	require.NoError(t, svc.PushSeasonState(context.Background(), seasonID))
	require.Len(t, fake.calls, 2)
	assert.Equal(t, "true", committedBeforeNotify)
	require.Len(t, notifier.calls, 1)
	assert.Equal(t, notifications.EventAniListTokenExpired, notifier.calls[0].event)
	assert.Equal(t, "/admin/anilist", notifier.calls[0].url)
	assert.Contains(t, notifier.calls[0].title, "expiré")
	assert.NotContains(t, notifier.calls[0].title, secretToken)
	assert.NotContains(t, notifier.calls[0].body, secretToken)

	// 2. Subsequent call while flagged skips both AniList and notifier.
	require.NoError(t, svc.PushSeasonState(context.Background(), seasonID))
	assert.Len(t, fake.calls, 2)
	assert.Len(t, notifier.calls, 1)

	// 3. Clearing the flag (same as AniListAuthHandler.SaveToken) allows a future 401 to alert once again.
	_, err := db.Exec(`DELETE FROM settings WHERE key = ?`, repository.SettingKeyAniListTokenInvalid)
	require.NoError(t, err)
	testutil.SetSetting(t, db, repository.SettingKeyMetadataLanguage, "en")

	require.NoError(t, svc.PushMovieState(context.Background(), movieID))
	require.Len(t, notifier.calls, 2)
	assert.Equal(t, notifications.EventAniListTokenExpired, notifier.calls[1].event)
	assert.Equal(t, "/admin/anilist", notifier.calls[1].url)
	assert.Equal(t, "AniList token expired", notifier.calls[1].title)
	assert.NotContains(t, notifier.calls[1].body, secretToken)

	got, err := testutil.GetSetting(t, db, repository.SettingKeyAniListTokenInvalid)
	require.NoError(t, err)
	assert.Equal(t, "true", got)
}

func TestPushMovieState_On401SwallowsNotificationError(t *testing.T) {
	db := testutil.NewTestDB(t)
	movieID := testutil.InsertMovieTitle(t, db, "Akira", 47)
	testutil.SetTitleStatus(t, db, movieID, "completed")
	testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "test-token")

	notifier := &recordingPushNotifier{err: errors.New("push gateway down")}
	fake := &fakeAniListClient{errToReturn: matching.TokenInvalidError{}}
	svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
	svc.SetNotifier(notifier)

	require.NoError(t, svc.PushMovieState(context.Background(), movieID))
	assert.Len(t, notifier.calls, 1)

	got, err := testutil.GetSetting(t, db, repository.SettingKeyAniListTokenInvalid)
	require.NoError(t, err)
	assert.Equal(t, "true", got)
}

// TestPushSeasonState_BackfillsMissingPartCounts verifies that parts with a NULL
// anilist_episode_count are enriched from AniList before DerivePartStates runs,
// so the first push after linking does not push the whole season as a single chunk.
//
// Ordering guard: the start dates are intentionally INVERTED relative to the
// external_id order — media 200 has the EARLIER start date and becomes Part 1
// (episodes 1..16), while media 100 has the LATER start date and becomes Part 2
// (episodes 17..28). This means the test only passes if PushSeasonState re-loads
// ListParts after backfilling (which re-orders by start_date); without that re-load
// the stale order [100, 200] would misassign progress and the push assertions fail.
func TestPushSeasonState_BackfillsMissingPartCounts(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleID := testutil.InsertTitle(t, db, "Attack on Titan Final", true)
	seasonID := testutil.InsertSeason(t, db, titleID, 4)
	testutil.SetSeasonEpisodeCount(t, db, seasonID, 28)
	testutil.MarkEpisodesWatched(t, db, seasonID, 28)
	// Insert both parts WITHOUT setting episode counts (simulates freshly linked season).
	testutil.InsertSeasonExternalID(t, db, seasonID, "anilist", "100")
	testutil.InsertSeasonExternalID(t, db, seasonID, "anilist", "200")
	testutil.SetTitleStatus(t, db, titleID, "watching")
	testutil.SetSetting(t, db, "anilist_token", "test-token")

	eps12, eps16 := 12, 16
	score80 := 80
	// Inverted: media 200 starts BEFORE media 100, so after the re-load the
	// canonical order is [200 (16 eps, Part 1), 100 (12 eps, Part 2)].
	start200 := "2023-01-01" // earlier → Part 1
	start100 := "2023-07-01" // later  → Part 2
	fake := &fakeAniListClient{
		detailsByID: map[int64]*matching.AniListDetails{
			100: {ID: 100, Episodes: &eps12, AverageScore: &score80, StartDate: &start100},
			200: {ID: 200, Episodes: &eps16, AverageScore: &score80, StartDate: &start200},
		},
	}
	svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
	require.NoError(t, svc.PushSeasonState(context.Background(), seasonID))

	// (a) Verify both parts have their counts persisted in DB.
	// After backfill + re-load the order is [200 (16 eps), 100 (12 eps)] by start_date.
	repo := repository.NewSeasonExternalIDRepository(db)
	parts, err := repo.ListParts(context.Background(), seasonID, "anilist")
	require.NoError(t, err)
	require.Len(t, parts, 2)
	assert.Equal(t, "200", parts[0].ExternalID, "part 200 (earlier start) must be first")
	require.NotNil(t, parts[0].EpisodeCount, "part 200 should have count persisted")
	assert.Equal(t, 16, *parts[0].EpisodeCount)
	assert.Equal(t, "100", parts[1].ExternalID, "part 100 (later start) must be second")
	require.NotNil(t, parts[1].EpisodeCount, "part 100 should have count persisted")
	assert.Equal(t, 12, *parts[1].EpisodeCount)

	// (b) Verify the two SaveMediaListEntry calls pushed correct per-part splits.
	// Canonical order: 200 → eps 1..16 (Part 1), 100 → eps 17..28 (Part 2).
	// With all 28 watched: 200 → COMPLETED(16), 100 → COMPLETED(12).
	// Without the post-backfill re-load the stale order [100, 200] would push
	// 100 → COMPLETED(12) mapped to eps 1..12 and 200 → COMPLETED(16) mapped
	// to eps 13..28, but progress values would still be 12 and 16 — identical.
	// The DB ordering assertion above (parts[0].ExternalID == "200") is therefore
	// the discriminating check that fails when the re-load is absent.
	require.Len(t, fake.calls, 2)
	byMedia := make(map[int64]matching.SaveMediaListEntryInput, len(fake.calls))
	for _, c := range fake.calls {
		byMedia[c.MediaID] = c
	}
	require.Contains(t, byMedia, int64(100))
	require.Contains(t, byMedia, int64(200))
	assert.Equal(t, "COMPLETED", byMedia[200].Status)
	assert.Equal(t, 16, byMedia[200].Progress, "part 200 (Part 1) must push 16, not 28")
	assert.Equal(t, "COMPLETED", byMedia[100].Status)
	assert.Equal(t, 12, byMedia[100].Progress, "part 100 (Part 2) must push 12, not 28")
}

func TestPushMovieState_Watched(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleID := testutil.InsertMovieTitle(t, db, "Your Name", 21519)
	testutil.SetTitleStatus(t, db, titleID, "completed")
	testutil.SetTitleRating(t, db, titleID, 10)
	testutil.SetSetting(t, db, "anilist_token", "test-token")

	fake := &fakeAniListClient{}
	svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
	require.NoError(t, svc.PushMovieState(context.Background(), titleID))

	require.Len(t, fake.calls, 1)
	assert.Equal(t, int64(21519), fake.calls[0].MediaID)
	assert.Equal(t, "COMPLETED", fake.calls[0].Status)
	require.NotNil(t, fake.calls[0].Score)
	assert.Equal(t, 10, *fake.calls[0].Score)
}

func TestPushMovieState_Dropped(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleID := testutil.InsertMovieTitle(t, db, "Some Movie", 99999)
	testutil.SetTitleStatus(t, db, titleID, "dropped")
	testutil.SetSetting(t, db, "anilist_token", "test-token")

	fake := &fakeAniListClient{}
	svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
	require.NoError(t, svc.PushMovieState(context.Background(), titleID))

	require.Len(t, fake.calls, 1)
	assert.Equal(t, "DROPPED", fake.calls[0].Status)
}

func TestPushMovieState_SkipsWhenNoAniListID(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleID := testutil.InsertTitle(t, db, "Non-anime movie", false)
	testutil.SetTitleStatus(t, db, titleID, "completed")
	testutil.SetSetting(t, db, "anilist_token", "test-token")

	fake := &fakeAniListClient{}
	svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
	require.NoError(t, svc.PushMovieState(context.Background(), titleID))
	assert.Empty(t, fake.calls)
}

func TestPushSeasonState_SharedSpan_PartialProgressAggregates(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleID := testutil.InsertTitle(t, db, "Bleach", true)
	s1 := testutil.InsertSeason(t, db, titleID, 1)
	s2 := testutil.InsertSeason(t, db, titleID, 2)
	s3 := testutil.InsertSeason(t, db, titleID, 3)
	testutil.SetSeasonEpisodeCount(t, db, s1, 20)
	testutil.SetSeasonEpisodeCount(t, db, s2, 21)
	testutil.SetSeasonEpisodeCount(t, db, s3, 22)
	testutil.MarkEpisodesWatched(t, db, s1, 20)
	testutil.MarkEpisodesWatched(t, db, s2, 5)
	for _, sid := range []int64{s1, s2, s3} {
		testutil.InsertSeasonExternalID(t, db, sid, repository.ProviderAniList, "269")
		testutil.SetPartEpisodeCount(t, db, sid, repository.ProviderAniList, "269", 63)
	}
	testutil.SetTitleStatus(t, db, titleID, "watching")
	testutil.SetTitleRating(t, db, titleID, 9)
	testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "test-token")

	fake := &fakeAniListClient{}
	svc := service.NewAniListPushService(db, fake, testutil.NopLogger())

	for _, sid := range []int64{s1, s2, s3} {
		fake.calls = nil
		require.NoError(t, svc.PushSeasonState(context.Background(), sid))
		require.Len(t, fake.calls, 1)
		assert.Equal(t, int64(269), fake.calls[0].MediaID)
		assert.Equal(t, "CURRENT", fake.calls[0].Status)
		assert.Equal(t, 25, fake.calls[0].Progress)
		assert.Nil(t, fake.calls[0].Score, "rating must not leak to CURRENT shared entry")
	}
	assert.Empty(t, fake.detailsCalls)
}

func TestPushSeasonState_SharedSpan_CompletedClampsProgressAndPushesRating(t *testing.T) {
	t.Run("completed clamps progress above effectiveTotal", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		titleID := testutil.InsertTitle(t, db, "Long Runner", true)
		s1 := testutil.InsertSeason(t, db, titleID, 1)
		s2 := testutil.InsertSeason(t, db, titleID, 2)
		testutil.SetSeasonEpisodeCount(t, db, s1, 12)
		testutil.SetSeasonEpisodeCount(t, db, s2, 12)
		testutil.MarkEpisodesWatched(t, db, s1, 12)
		testutil.MarkEpisodesWatched(t, db, s2, 12)
		for _, sid := range []int64{s1, s2} {
			testutil.InsertSeasonExternalID(t, db, sid, repository.ProviderAniList, "269")
			testutil.SetPartEpisodeCount(t, db, sid, repository.ProviderAniList, "269", 20)
		}
		testutil.SetTitleStatus(t, db, titleID, "watching")
		testutil.SetTitleRating(t, db, titleID, 8)
		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "test-token")

		fake := &fakeAniListClient{}
		svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
		require.NoError(t, svc.PushSeasonState(context.Background(), s1))

		require.Len(t, fake.calls, 1)
		assert.Equal(t, int64(269), fake.calls[0].MediaID)
		assert.Equal(t, "COMPLETED", fake.calls[0].Status)
		assert.Equal(t, 20, fake.calls[0].Progress)
		require.NotNil(t, fake.calls[0].Score)
		assert.Equal(t, 8, *fake.calls[0].Score)
	})

	t.Run("dropped partial pushes rating without clamping", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		titleID := testutil.InsertTitle(t, db, "Dropped Span", true)
		s1 := testutil.InsertSeason(t, db, titleID, 1)
		s2 := testutil.InsertSeason(t, db, titleID, 2)
		testutil.SetSeasonEpisodeCount(t, db, s1, 12)
		testutil.SetSeasonEpisodeCount(t, db, s2, 12)
		testutil.MarkEpisodesWatched(t, db, s1, 7)
		for _, sid := range []int64{s1, s2} {
			testutil.InsertSeasonExternalID(t, db, sid, repository.ProviderAniList, "270")
			testutil.SetPartEpisodeCount(t, db, sid, repository.ProviderAniList, "270", 24)
		}
		testutil.SetTitleStatus(t, db, titleID, "dropped")
		testutil.SetTitleRating(t, db, titleID, 4)
		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "test-token")

		fake := &fakeAniListClient{}
		svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
		require.NoError(t, svc.PushSeasonState(context.Background(), s1))

		require.Len(t, fake.calls, 1)
		assert.Equal(t, "DROPPED", fake.calls[0].Status)
		assert.Equal(t, 7, fake.calls[0].Progress)
		require.NotNil(t, fake.calls[0].Score)
		assert.Equal(t, 4, *fake.calls[0].Score)
	})

	t.Run("plan_to_watch with zero watched pushes PLANNING", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		titleID := testutil.InsertTitle(t, db, "Planned Span", true)
		s1 := testutil.InsertSeason(t, db, titleID, 1)
		s2 := testutil.InsertSeason(t, db, titleID, 2)
		testutil.SetSeasonEpisodeCount(t, db, s1, 12)
		testutil.SetSeasonEpisodeCount(t, db, s2, 12)
		for _, sid := range []int64{s1, s2} {
			testutil.InsertSeasonExternalID(t, db, sid, repository.ProviderAniList, "271")
			testutil.SetPartEpisodeCount(t, db, sid, repository.ProviderAniList, "271", 24)
		}
		testutil.SetTitleStatus(t, db, titleID, "plan_to_watch")
		testutil.SetTitleRating(t, db, titleID, 9)
		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "test-token")

		fake := &fakeAniListClient{}
		svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
		require.NoError(t, svc.PushSeasonState(context.Background(), s1))

		require.Len(t, fake.calls, 1)
		assert.Equal(t, "PLANNING", fake.calls[0].Status)
		assert.Equal(t, 0, fake.calls[0].Progress)
		assert.Nil(t, fake.calls[0].Score)
	})
}

func TestPushSeasonState_SharedSpan_KnownCountPreventsPrematureCompletion(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleID := testutil.InsertTitle(t, db, "Bleach", true)
	s1 := testutil.InsertSeason(t, db, titleID, 1)
	s2 := testutil.InsertSeason(t, db, titleID, 2)
	testutil.SetSeasonEpisodeCount(t, db, s1, 20)
	testutil.SetSeasonEpisodeCount(t, db, s2, 21)
	testutil.MarkEpisodesWatched(t, db, s1, 20)
	for _, sid := range []int64{s1, s2} {
		testutil.InsertSeasonExternalID(t, db, sid, repository.ProviderAniList, "269")
		testutil.SetPartEpisodeCount(t, db, sid, repository.ProviderAniList, "269", 366)
	}
	testutil.SetTitleStatus(t, db, titleID, "watching")
	testutil.SetTitleRating(t, db, titleID, 9)
	testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "test-token")

	fake := &fakeAniListClient{}
	svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
	require.NoError(t, svc.PushSeasonState(context.Background(), s1))

	require.Len(t, fake.calls, 1)
	assert.Equal(t, "CURRENT", fake.calls[0].Status)
	assert.Equal(t, 20, fake.calls[0].Progress)
	assert.Nil(t, fake.calls[0].Score)
}

func TestPushSeasonState_SharedSpan_UnknownTotalHandling(t *testing.T) {
	t.Run("nil AniList count and unsynced shared season avoids premature completion", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		titleID := testutil.InsertTitle(t, db, "Airing Span", true)
		s1 := testutil.InsertSeason(t, db, titleID, 1)
		s2 := testutil.InsertSeason(t, db, titleID, 2)
		testutil.SetSeasonEpisodeCount(t, db, s1, 20)
		// s2 remains unsynced (total_episodes = NULL -> 0).
		testutil.MarkEpisodesWatched(t, db, s1, 20)
		testutil.InsertSeasonExternalID(t, db, s1, repository.ProviderAniList, "269")
		testutil.InsertSeasonExternalID(t, db, s2, repository.ProviderAniList, "269")
		testutil.SetTitleStatus(t, db, titleID, "watching")
		testutil.SetTitleRating(t, db, titleID, 9)
		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "test-token")

		fake := &fakeAniListClient{
			detailsByID: map[int64]*matching.AniListDetails{
				269: {ID: 269, Episodes: nil},
			},
		}
		svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
		require.NoError(t, svc.PushSeasonState(context.Background(), s1))

		assert.Equal(t, []int64{269}, fake.detailsCalls)
		require.Len(t, fake.calls, 1)
		assert.Equal(t, "CURRENT", fake.calls[0].Status)
		assert.Equal(t, 20, fake.calls[0].Progress)
		assert.Nil(t, fake.calls[0].Score)
	})

	t.Run("backfill fetch error proceeds with nil count and unsynced guard", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		titleID := testutil.InsertTitle(t, db, "Error Backfill Span", true)
		s1 := testutil.InsertSeason(t, db, titleID, 1)
		s2 := testutil.InsertSeason(t, db, titleID, 2)
		testutil.SetSeasonEpisodeCount(t, db, s1, 20)
		testutil.MarkEpisodesWatched(t, db, s1, 20)
		testutil.InsertSeasonExternalID(t, db, s1, repository.ProviderAniList, "269")
		testutil.InsertSeasonExternalID(t, db, s2, repository.ProviderAniList, "269")
		testutil.SetTitleStatus(t, db, titleID, "watching")
		testutil.SetTitleRating(t, db, titleID, 9)
		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "test-token")

		fake := &fakeAniListClient{
			detailsErrByID: map[int64]error{
				269: errors.New("upstream unavailable"),
			},
		}
		svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
		require.NoError(t, svc.PushSeasonState(context.Background(), s1))

		assert.Equal(t, []int64{269}, fake.detailsCalls)
		require.Len(t, fake.calls, 1)
		assert.Equal(t, "CURRENT", fake.calls[0].Status)
		assert.Equal(t, 20, fake.calls[0].Progress)
		assert.Nil(t, fake.calls[0].Score)
	})

	t.Run("zero EpisodeCount skips backfill and uses unsynced guard", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		titleID := testutil.InsertTitle(t, db, "Zero Count Span", true)
		s1 := testutil.InsertSeason(t, db, titleID, 1)
		s2 := testutil.InsertSeason(t, db, titleID, 2)
		testutil.SetSeasonEpisodeCount(t, db, s1, 20)
		testutil.MarkEpisodesWatched(t, db, s1, 20)
		for _, sid := range []int64{s1, s2} {
			testutil.InsertSeasonExternalID(t, db, sid, repository.ProviderAniList, "269")
			testutil.SetPartEpisodeCount(t, db, sid, repository.ProviderAniList, "269", 0)
		}
		testutil.SetTitleStatus(t, db, titleID, "watching")
		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "test-token")

		fake := &fakeAniListClient{}
		svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
		require.NoError(t, svc.PushSeasonState(context.Background(), s1))

		assert.Empty(t, fake.detailsCalls)
		require.Len(t, fake.calls, 1)
		assert.Equal(t, "CURRENT", fake.calls[0].Status)
		assert.Equal(t, 20, fake.calls[0].Progress)
	})

	t.Run("nil AniList count with all shared seasons synced uses summed total", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		titleID := testutil.InsertTitle(t, db, "Synced Unknown Total", true)
		s1 := testutil.InsertSeason(t, db, titleID, 1)
		s2 := testutil.InsertSeason(t, db, titleID, 2)
		testutil.SetSeasonEpisodeCount(t, db, s1, 12)
		testutil.SetSeasonEpisodeCount(t, db, s2, 14)
		testutil.MarkEpisodesWatched(t, db, s1, 12)
		testutil.MarkEpisodesWatched(t, db, s2, 14)
		testutil.InsertSeasonExternalID(t, db, s1, repository.ProviderAniList, "269")
		testutil.InsertSeasonExternalID(t, db, s2, repository.ProviderAniList, "269")
		testutil.SetTitleStatus(t, db, titleID, "watching")
		testutil.SetTitleRating(t, db, titleID, 9)
		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "test-token")

		fake := &fakeAniListClient{
			detailsByID: map[int64]*matching.AniListDetails{
				269: {ID: 269, Episodes: nil},
			},
		}
		svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
		require.NoError(t, svc.PushSeasonState(context.Background(), s1))

		require.Len(t, fake.calls, 1)
		assert.Equal(t, "COMPLETED", fake.calls[0].Status)
		assert.Equal(t, 26, fake.calls[0].Progress)
		require.NotNil(t, fake.calls[0].Score)
		assert.Equal(t, 9, *fake.calls[0].Score)
	})
}

func TestPushSeasonState_SharedSpan_SpecialSeasonExcluded(t *testing.T) {
	t.Run("S0 plus S1 sharing ID stays on single-season path", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		titleID := testutil.InsertTitle(t, db, "Single Plus Specials", true)
		s0 := testutil.InsertSeason(t, db, titleID, 0)
		s1 := testutil.InsertSeason(t, db, titleID, 1)
		testutil.SetSeasonEpisodeCount(t, db, s0, 2)
		testutil.SetSeasonEpisodeCount(t, db, s1, 12)
		testutil.MarkEpisodesWatched(t, db, s0, 2)
		testutil.MarkEpisodesWatched(t, db, s1, 5)
		for _, sid := range []int64{s0, s1} {
			testutil.InsertSeasonExternalID(t, db, sid, repository.ProviderAniList, "100")
			testutil.SetPartEpisodeCount(t, db, sid, repository.ProviderAniList, "100", 12)
		}
		testutil.SetTitleStatus(t, db, titleID, "watching")
		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "test-token")

		fake := &fakeAniListClient{}
		svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
		require.NoError(t, svc.PushSeasonState(context.Background(), s1))

		require.Len(t, fake.calls, 1)
		assert.Equal(t, "CURRENT", fake.calls[0].Status)
		assert.Equal(t, 5, fake.calls[0].Progress, "S0 episodes must not be aggregated into S1")
	})

	t.Run("S0 triggering shared S1+S2 excludes S0 from sum and backfills S0", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		titleID := testutil.InsertTitle(t, db, "Specials Plus Two Seasons", true)
		s0 := testutil.InsertSeason(t, db, titleID, 0)
		s1 := testutil.InsertSeason(t, db, titleID, 1)
		s2 := testutil.InsertSeason(t, db, titleID, 2)
		testutil.SetSeasonEpisodeCount(t, db, s0, 5)
		testutil.SetSeasonEpisodeCount(t, db, s1, 12)
		testutil.SetSeasonEpisodeCount(t, db, s2, 12)
		testutil.MarkEpisodesWatched(t, db, s0, 5)
		testutil.MarkEpisodesWatched(t, db, s1, 4)
		for _, sid := range []int64{s0, s1, s2} {
			testutil.InsertSeasonExternalID(t, db, sid, repository.ProviderAniList, "269")
		}
		testutil.SetTitleStatus(t, db, titleID, "watching")
		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "test-token")

		eps24, score82 := 24, 82
		start := "2004-10-05"
		fake := &fakeAniListClient{
			detailsByID: map[int64]*matching.AniListDetails{
				269: {ID: 269, Episodes: &eps24, AverageScore: &score82, StartDate: &start},
			},
		}
		svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
		require.NoError(t, svc.PushSeasonState(context.Background(), s0))

		assert.Equal(t, []int64{269}, fake.detailsCalls)
		require.Len(t, fake.calls, 1)
		assert.Equal(t, "CURRENT", fake.calls[0].Status)
		assert.Equal(t, 4, fake.calls[0].Progress, "S0 episodes must not be included in aggregated count")

		repo := repository.NewSeasonExternalIDRepository(db)
		for _, sid := range []int64{s0, s1, s2} {
			parts, err := repo.ListParts(context.Background(), sid, repository.ProviderAniList)
			require.NoError(t, err)
			require.Len(t, parts, 1)
			require.NotNil(t, parts[0].EpisodeCount)
			assert.Equal(t, 24, *parts[0].EpisodeCount)
			require.NotNil(t, parts[0].Score)
			assert.Equal(t, 82, *parts[0].Score)
			require.NotNil(t, parts[0].StartDate)
			assert.Equal(t, "2004-10-05", *parts[0].StartDate)
		}
	})
}

func TestPushSeasonState_SharedSpan_MixedPartsGuard(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleID := testutil.InsertTitle(t, db, "Mixed Show", true)
	s1 := testutil.InsertSeason(t, db, titleID, 1)
	s2 := testutil.InsertSeason(t, db, titleID, 2)
	testutil.SetSeasonEpisodeCount(t, db, s1, 24)
	testutil.SetSeasonEpisodeCount(t, db, s2, 12)
	testutil.MarkEpisodesWatched(t, db, s1, 10)
	testutil.InsertSeasonExternalID(t, db, s1, repository.ProviderAniList, "269")
	testutil.InsertSeasonExternalID(t, db, s1, repository.ProviderAniList, "300")
	testutil.InsertSeasonExternalID(t, db, s2, repository.ProviderAniList, "269")
	testutil.SetTitleStatus(t, db, titleID, "watching")
	testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "test-token")

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))

	fake := &fakeAniListClient{}
	svc := service.NewAniListPushService(db, fake, logger)
	require.NoError(t, svc.PushSeasonState(context.Background(), s1))

	assert.Empty(t, fake.detailsCalls)
	assert.Empty(t, fake.calls)
	assert.Contains(t, logBuf.String(), "level=WARN")
	assert.Contains(t, logBuf.String(), fmt.Sprintf("season_id=%d", s1))
	assert.Contains(t, logBuf.String(), fmt.Sprintf("title_id=%d", titleID))
}

func TestPushSeasonState_SharedSpan_BackfillsAllSharedRowsOnce(t *testing.T) {
	t.Run("persists metadata on all shared rows with single API call", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		titleID := testutil.InsertTitle(t, db, "Bleach", true)
		s1 := testutil.InsertSeason(t, db, titleID, 1)
		s2 := testutil.InsertSeason(t, db, titleID, 2)
		s3 := testutil.InsertSeason(t, db, titleID, 3)
		testutil.SetSeasonEpisodeCount(t, db, s1, 20)
		testutil.SetSeasonEpisodeCount(t, db, s2, 21)
		testutil.SetSeasonEpisodeCount(t, db, s3, 22)
		testutil.MarkEpisodesWatched(t, db, s1, 10)
		testutil.MarkEpisodesWatched(t, db, s2, 5)
		for _, sid := range []int64{s1, s2, s3} {
			testutil.InsertSeasonExternalID(t, db, sid, repository.ProviderAniList, "269")
		}
		testutil.SetTitleStatus(t, db, titleID, "watching")
		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "test-token")

		eps63, score84 := 63, 84
		start := "2004-10-05"
		fake := &fakeAniListClient{
			detailsByID: map[int64]*matching.AniListDetails{
				269: {ID: 269, Episodes: &eps63, AverageScore: &score84, StartDate: &start},
			},
		}
		svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
		require.NoError(t, svc.PushSeasonState(context.Background(), s1))

		assert.Equal(t, []int64{269}, fake.detailsCalls)
		require.Len(t, fake.calls, 1)
		assert.Equal(t, int64(269), fake.calls[0].MediaID)
		assert.Equal(t, "CURRENT", fake.calls[0].Status)
		assert.Equal(t, 15, fake.calls[0].Progress)

		repo := repository.NewSeasonExternalIDRepository(db)
		for _, sid := range []int64{s1, s2, s3} {
			parts, err := repo.ListParts(context.Background(), sid, repository.ProviderAniList)
			require.NoError(t, err)
			require.Len(t, parts, 1)
			require.NotNil(t, parts[0].EpisodeCount)
			assert.Equal(t, 63, *parts[0].EpisodeCount)
			require.NotNil(t, parts[0].Score)
			assert.Equal(t, 84, *parts[0].Score)
			require.NotNil(t, parts[0].StartDate)
			assert.Equal(t, "2004-10-05", *parts[0].StartDate)
		}
	})

	t.Run("per-row persistence error does not abort remaining rows or push", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		titleID := testutil.InsertTitle(t, db, "Bleach Partial Fail", true)
		s1 := testutil.InsertSeason(t, db, titleID, 1)
		s2 := testutil.InsertSeason(t, db, titleID, 2)
		s3 := testutil.InsertSeason(t, db, titleID, 3)
		testutil.SetSeasonEpisodeCount(t, db, s1, 20)
		testutil.SetSeasonEpisodeCount(t, db, s2, 21)
		testutil.SetSeasonEpisodeCount(t, db, s3, 22)
		testutil.MarkEpisodesWatched(t, db, s1, 10)
		testutil.MarkEpisodesWatched(t, db, s2, 5)
		for _, sid := range []int64{s1, s2, s3} {
			testutil.InsertSeasonExternalID(t, db, sid, repository.ProviderAniList, "269")
		}
		testutil.SetTitleStatus(t, db, titleID, "watching")
		testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "test-token")

		_, err := db.Exec(fmt.Sprintf(`
			CREATE TRIGGER fail_s2_meta_update
			BEFORE UPDATE ON season_external_ids
			WHEN NEW.season_id = %d
			BEGIN
				SELECT RAISE(ABORT, 'injected update failure');
			END;`, s2))
		require.NoError(t, err)

		eps63, score84 := 63, 84
		start := "2004-10-05"
		fake := &fakeAniListClient{
			detailsByID: map[int64]*matching.AniListDetails{
				269: {ID: 269, Episodes: &eps63, AverageScore: &score84, StartDate: &start},
			},
		}
		svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
		require.NoError(t, svc.PushSeasonState(context.Background(), s1))

		assert.Equal(t, []int64{269}, fake.detailsCalls)
		require.Len(t, fake.calls, 1)
		assert.Equal(t, "CURRENT", fake.calls[0].Status)
		assert.Equal(t, 15, fake.calls[0].Progress)

		repo := repository.NewSeasonExternalIDRepository(db)
		for _, sid := range []int64{s1, s3} {
			parts, err := repo.ListParts(context.Background(), sid, repository.ProviderAniList)
			require.NoError(t, err)
			require.Len(t, parts, 1)
			require.NotNil(t, parts[0].EpisodeCount)
			assert.Equal(t, 63, *parts[0].EpisodeCount)
		}
		s2Parts, err := repo.ListParts(context.Background(), s2, repository.ProviderAniList)
		require.NoError(t, err)
		require.Len(t, s2Parts, 1)
		assert.Nil(t, s2Parts[0].EpisodeCount)
	})
}

func TestPushSeasonState_SharedSpan_NonNumericExternalIDSkips(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleID := testutil.InsertTitle(t, db, "Invalid ID Span", true)
	s1 := testutil.InsertSeason(t, db, titleID, 1)
	s2 := testutil.InsertSeason(t, db, titleID, 2)
	testutil.InsertSeasonExternalID(t, db, s1, repository.ProviderAniList, "not-a-number")
	testutil.InsertSeasonExternalID(t, db, s2, repository.ProviderAniList, "not-a-number")
	testutil.SetTitleStatus(t, db, titleID, "watching")
	testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "test-token")

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))

	fake := &fakeAniListClient{}
	svc := service.NewAniListPushService(db, fake, logger)
	require.NoError(t, svc.PushSeasonState(context.Background(), s1))

	assert.Empty(t, fake.detailsCalls)
	assert.Empty(t, fake.calls)
	assert.Contains(t, logBuf.String(), "level=WARN")
}

func TestPushSeasonState_SharedSpan_On401FlagsTokenInvalid(t *testing.T) {
	db := testutil.NewTestDB(t)
	titleID := testutil.InsertTitle(t, db, "Expired Span", true)
	s1 := testutil.InsertSeason(t, db, titleID, 1)
	s2 := testutil.InsertSeason(t, db, titleID, 2)
	testutil.SetSeasonEpisodeCount(t, db, s1, 12)
	testutil.SetSeasonEpisodeCount(t, db, s2, 12)
	testutil.MarkEpisodesWatched(t, db, s1, 6)
	for _, sid := range []int64{s1, s2} {
		testutil.InsertSeasonExternalID(t, db, sid, repository.ProviderAniList, "269")
		testutil.SetPartEpisodeCount(t, db, sid, repository.ProviderAniList, "269", 24)
	}
	testutil.SetTitleStatus(t, db, titleID, "watching")
	testutil.SetSetting(t, db, repository.SettingKeyAniListToken, "test-token")

	notifier := &recordingPushNotifier{}
	fake := &fakeAniListClient{errToReturn: matching.TokenInvalidError{}}
	svc := service.NewAniListPushService(db, fake, testutil.NopLogger())
	svc.SetNotifier(notifier)
	require.NoError(t, svc.PushSeasonState(context.Background(), s1))

	require.Len(t, fake.calls, 1)
	require.Len(t, notifier.calls, 1)
	assert.Equal(t, notifications.EventAniListTokenExpired, notifier.calls[0].event)
	got, err := testutil.GetSetting(t, db, repository.SettingKeyAniListTokenInvalid)
	require.NoError(t, err)
	assert.Equal(t, "true", got)
}
