package handler_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/handler"
	"github.com/Soviann/trackarr/internal/handler/httputil"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupEpisodeHandler(t *testing.T) (*handler.EpisodeHandler, *sql.DB) {
	t.Helper()
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	t.Cleanup(func() { db.Close() })

	titleRepo := repository.NewTitleRepository(db)
	seasonRepo := repository.NewSeasonRepository(db)
	episodeRepo := repository.NewEpisodeRepository(db)
	eventRepo := repository.NewWatchEventRepository(db)
	settingRepo := repository.NewSettingRepository(db)
	// Real BackfillService (nil TMDB) so the post-commit current-season cascade
	// runs and the handler's reload-after-backfill path is exercised end-to-end.
	backfill := service.NewBackfillService(db, nil)
	libSvc := service.NewLibraryService(db, titleRepo, seasonRepo, episodeRepo, eventRepo, settingRepo, service.NewNoopNotifier(), backfill, nil)
	return handler.NewEpisodeHandler(db, libSvc, titleRepo), db
}

func TestEpisodeHandler_ToggleWatched_InvalidTitleID(t *testing.T) {
	h, _ := setupEpisodeHandler(t)

	r := chi.NewRouter()
	r.Patch("/titles/{titleID}/episodes/{episodeID}", httputil.WrapHandler(h.ToggleWatched))

	req := httptest.NewRequest(http.MethodPatch, "/titles/abc/episodes/1", nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusBadRequest, rr.Code)
}

func TestEpisodeHandler_ToggleWatched_InvalidEpisodeID(t *testing.T) {
	h, _ := setupEpisodeHandler(t)

	r := chi.NewRouter()
	r.Patch("/titles/{titleID}/episodes/{episodeID}", httputil.WrapHandler(h.ToggleWatched))

	req := httptest.NewRequest(http.MethodPatch, "/titles/1/episodes/abc", nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusBadRequest, rr.Code)
}

func TestEpisodeHandler_BatchMarkWatched_InvalidTitleID(t *testing.T) {
	h, _ := setupEpisodeHandler(t)

	r := chi.NewRouter()
	r.Post("/titles/{titleID}/episodes/batch-watch", httputil.WrapHandler(h.BatchMarkWatched))

	body := strings.NewReader(`{"episode_ids":[]}`)
	req := httptest.NewRequest(http.MethodPost, "/titles/abc/episodes/batch-watch", body)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusBadRequest, rr.Code)
}

func TestEpisodeHandler_BatchMarkWatched_InvalidJSON(t *testing.T) {
	h, _ := setupEpisodeHandler(t)

	r := chi.NewRouter()
	r.Post("/titles/{titleID}/episodes/batch-watch", httputil.WrapHandler(h.BatchMarkWatched))

	body := strings.NewReader("not json")
	req := httptest.NewRequest(http.MethodPost, "/titles/1/episodes/batch-watch", body)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusBadRequest, rr.Code)
}

// TestEpisodeHandler_ToggleWatched_ResponseReflectsBackfillCascade guards the
// bug where marking an episode watched cascaded the previous episodes to
// watched server-side, but the PATCH response carried the pre-cascade title
// snapshot — so the UI showed stale season state until the next interaction.
// The handler now reloads the title after the post-commit backfill.
func TestEpisodeHandler_ToggleWatched_ResponseReflectsBackfillCascade(t *testing.T) {
	h, db := setupEpisodeHandler(t)

	titleID := testutil.InsertTitle(t, db, "Cascade Show", false)
	seasonID := testutil.InsertSeason(t, db, titleID, 1)
	ep1 := testutil.GetOrCreateEpisode(t, db, seasonID, 1)
	ep2 := testutil.GetOrCreateEpisode(t, db, seasonID, 2)
	ep3 := testutil.GetOrCreateEpisode(t, db, seasonID, 3)

	r := chi.NewRouter()
	r.Patch("/titles/{titleID}/episodes/{episodeID}", httputil.WrapHandler(h.ToggleWatched))

	// Mark E03 watched — the backfill should cascade E01 and E02 to watched.
	req := httptest.NewRequest(http.MethodPatch,
		"/titles/"+strconv.FormatInt(titleID, 10)+"/episodes/"+strconv.FormatInt(ep3.ID, 10), nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)

	var got model.Title
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &got))
	require.Len(t, got.Seasons, 1)

	watched := map[int64]bool{}
	for _, e := range got.Seasons[0].Episodes {
		watched[e.ID] = e.Watched
	}
	// All three must be watched in the SAME response — not just E03.
	assert.True(t, watched[ep1.ID], "E01 should be cascaded watched in the response")
	assert.True(t, watched[ep2.ID], "E02 should be cascaded watched in the response")
	assert.True(t, watched[ep3.ID], "E03 should be watched in the response")
}

func TestEpisodeHandler_ToggleWatched_PlanToWatchToWatching_WithReturningAndCaughtUp(t *testing.T) {
	h, db := setupEpisodeHandler(t)
	titleRepo := repository.NewTitleRepository(db)

	returning := model.SeriesStatusReturning
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:         model.TitleTypeSeries,
		IsAnime:      true,
		Year:         2024,
		Status:       model.TitleStatusPlanToWatch,
		SeriesStatus: &returning,
		MatchStatus:  model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Sword Anime", Language: "en", IsPrimary: true}})

	s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)
	ep1 := testutil.SeedEpisode(t, db, s1.ID, 1, "2024-01-01", false)
	s2 := testutil.GetOrCreateSeason(t, db, titleID, 2)
	_ = testutil.SeedEpisode(t, db, s2.ID, 1, "2099-01-01", false) // future TBA episode

	r := chi.NewRouter()
	r.Patch("/titles/{titleID}/episodes/{episodeID}", httputil.WrapHandler(h.ToggleWatched))

	req := httptest.NewRequest(http.MethodPatch,
		"/titles/"+strconv.FormatInt(titleID, 10)+"/episodes/"+strconv.FormatInt(ep1.ID, 10), nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)

	var got model.Title
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &got))
	assert.Equal(t, model.TitleStatusWatching, got.Status, "response title should transition to watching")

	// Verify in TitleRepository.List (which computes CaughtUp dynamically)
	res, err := titleRepo.List(repository.TitleFilter{Search: ptr("Sword Anime")})
	require.NoError(t, err)
	require.Len(t, res.Titles, 1)
	assert.Equal(t, model.TitleStatusWatching, res.Titles[0].Status)
	assert.True(t, res.Titles[0].CaughtUp, "should be caught up because future TBA episode is not counted as behind")
}

func TestEpisodeHandler_ToggleWatched_PlanToWatchToCompleted_WhenSeriesEnded(t *testing.T) {
	h, db := setupEpisodeHandler(t)

	ended := model.SeriesStatusEnded
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:         model.TitleTypeSeries,
		Year:         2024,
		Status:       model.TitleStatusPlanToWatch,
		SeriesStatus: &ended,
		MatchStatus:  model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Ended Show", Language: "en", IsPrimary: true}})

	s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)
	ep1 := testutil.SeedEpisode(t, db, s1.ID, 1, "2024-01-01", false)

	r := chi.NewRouter()
	r.Patch("/titles/{titleID}/episodes/{episodeID}", httputil.WrapHandler(h.ToggleWatched))

	req := httptest.NewRequest(http.MethodPatch,
		"/titles/"+strconv.FormatInt(titleID, 10)+"/episodes/"+strconv.FormatInt(ep1.ID, 10), nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)

	var got model.Title
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &got))
	assert.Equal(t, model.TitleStatusCompleted, got.Status, "response title should transition to completed when all episodes of ended series are watched")
}

func TestEpisodeHandler_BatchMarkWatched_PlanToWatchToCompleted(t *testing.T) {
	h, db := setupEpisodeHandler(t)

	ended := model.SeriesStatusEnded
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:         model.TitleTypeSeries,
		Year:         2024,
		Status:       model.TitleStatusPlanToWatch,
		SeriesStatus: &ended,
		MatchStatus:  model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Ended Batch", Language: "en", IsPrimary: true}})

	s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)
	ep1 := testutil.SeedEpisode(t, db, s1.ID, 1, "2024-01-01", false)
	ep2 := testutil.SeedEpisode(t, db, s1.ID, 2, "2024-01-08", false)

	r := chi.NewRouter()
	r.Post("/titles/{titleID}/episodes/batch-watch", httputil.WrapHandler(h.BatchMarkWatched))

	body := strings.NewReader(fmt.Sprintf(`{"episode_ids": [%d, %d]}`, ep1.ID, ep2.ID))
	req := httptest.NewRequest(http.MethodPost, "/titles/"+strconv.FormatInt(titleID, 10)+"/episodes/batch-watch", body)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)

	var got model.Title
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &got))
	assert.Equal(t, model.TitleStatusCompleted, got.Status)
}

func TestEpisodeHandler_BatchMarkWatched_Unwatch(t *testing.T) {
	h, db := setupEpisodeHandler(t)

	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2024,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Completed Show", Language: "en", IsPrimary: true}})

	s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)
	ep1 := testutil.SeedEpisode(t, db, s1.ID, 1, "2024-01-01", true)
	ep2 := testutil.SeedEpisode(t, db, s1.ID, 2, "2024-01-08", true)

	r := chi.NewRouter()
	r.Post("/titles/{titleID}/episodes/batch-watch", httputil.WrapHandler(h.BatchMarkWatched))

	// Unwatch ep1 and ep2
	body := strings.NewReader(fmt.Sprintf(`{"episode_ids": [%d, %d], "watched": false}`, ep1.ID, ep2.ID))
	req := httptest.NewRequest(http.MethodPost, "/titles/"+strconv.FormatInt(titleID, 10)+"/episodes/batch-watch", body)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)

	var got model.Title
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &got))
	assert.Equal(t, model.TitleStatusWatching, got.Status)

	// Verify episodes in db are indeed watched=0
	epRepo := repository.NewEpisodeRepository(db)
	eps, err := epRepo.GetBySeasonID(s1.ID)
	require.NoError(t, err)
	require.Len(t, eps, 2)
	assert.False(t, eps[0].Watched)
	assert.False(t, eps[1].Watched)
}

func TestEpisodeHandler_ClearsPlaybackHubOnWatch(t *testing.T) {
	h, db := setupEpisodeHandler(t)
	hub := service.NewPlaybackHubService()
	h.SetPlaybackHub(hub)

	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2024,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Live Show", Language: "en", IsPrimary: true}})

	s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)
	ep1 := testutil.SeedEpisode(t, db, s1.ID, 1, "2024-01-01", false)
	ep2 := testutil.SeedEpisode(t, db, s1.ID, 2, "2024-01-08", false)

	r := chi.NewRouter()
	r.Patch("/titles/{titleID}/episodes/{episodeID}", httputil.WrapHandler(h.ToggleWatched))
	r.Post("/titles/{titleID}/episodes/batch-watch", httputil.WrapHandler(h.BatchMarkWatched))

	// 1. ToggleWatched clears active session
	hub.SetSession(model.ActivePlaybackSession{Source: "plex", Player: "TV", TitleID: titleID, TitleName: "Live Show"})
	require.NotNil(t, hub.GetActiveSession())

	req := httptest.NewRequest(http.MethodPatch, fmt.Sprintf("/titles/%d/episodes/%d", titleID, ep1.ID), nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
	assert.Nil(t, hub.GetActiveSession())

	// 2. BatchMarkWatched clears active session
	hub.SetSession(model.ActivePlaybackSession{Source: "jellyfin", Player: "TV", TitleID: titleID, TitleName: "Live Show"})
	require.NotNil(t, hub.GetActiveSession())

	req = httptest.NewRequest(http.MethodPost, fmt.Sprintf("/titles/%d/episodes/batch-watch", titleID), strings.NewReader(fmt.Sprintf(`{"episode_ids":[%d]}`, ep2.ID)))
	rr = httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
	assert.Nil(t, hub.GetActiveSession())
}

func TestEpisodeHandler_BatchMarkWatched_BodySizeBoundary(t *testing.T) {
	h, db := setupEpisodeHandler(t)

	titleID := testutil.InsertTitle(t, db, "Body Size Show", false)
	s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)
	ep1 := testutil.SeedEpisode(t, db, s1.ID, 1, "2024-01-01", false)
	ep2 := testutil.SeedEpisode(t, db, s1.ID, 2, "2024-01-08", false)

	r := chi.NewRouter()
	r.Post("/titles/{titleID}/episodes/batch-watch", httputil.WrapHandler(h.BatchMarkWatched))

	// Exact 32768-byte valid JSON succeeds (closing '}' at byte 32767).
	prefix1 := fmt.Sprintf(`{"episode_ids":[%d],"watched":true`, ep1.ID)
	exact := prefix1 + strings.Repeat(" ", 32768-len(prefix1)-1) + "}"
	require.Len(t, exact, 32768)
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/titles/%d/episodes/batch-watch", titleID), strings.NewReader(exact))
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)

	var ep1Watched bool
	require.NoError(t, db.QueryRow(`SELECT watched FROM episodes WHERE id = ?`, ep1.ID).Scan(&ep1Watched))
	assert.True(t, ep1Watched)

	// 32769-byte JSON with closing '}' past byte 32768 returns 400 Bad Request.
	prefix2 := fmt.Sprintf(`{"episode_ids":[%d],"watched":true`, ep2.ID)
	over := prefix2 + strings.Repeat(" ", 32768-len(prefix2)) + "}"
	require.Len(t, over, 32769)
	req = httptest.NewRequest(http.MethodPost, fmt.Sprintf("/titles/%d/episodes/batch-watch", titleID), strings.NewReader(over))
	rr = httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	require.Equal(t, http.StatusBadRequest, rr.Code)
	assert.Contains(t, rr.Body.String(), "Invalid request")

	var ep2Watched bool
	require.NoError(t, db.QueryRow(`SELECT watched FROM episodes WHERE id = ?`, ep2.ID).Scan(&ep2Watched))
	assert.False(t, ep2Watched)
}

func TestEpisodeHandler_BatchMarkWatched_IDCapAndEmpty(t *testing.T) {
	h, db := setupEpisodeHandler(t)
	epRepo := repository.NewEpisodeRepository(db)

	titleID := testutil.InsertTitle(t, db, "Cap Show", false)
	s1 := testutil.GetOrCreateSeason(t, db, titleID, 1)

	const totalEpisodes = 2001
	entries := make([]repository.EpisodeUpsert, totalEpisodes)
	for i := range totalEpisodes {
		entries[i] = repository.EpisodeUpsert{
			EpisodeNumber: i + 1,
			Name:          fmt.Sprintf("Ep %d", i+1),
			AirDate:       "2024-01-01",
		}
	}
	testutil.UpsertEpisodesBatch(t, db, s1.ID, entries)

	eps, err := epRepo.GetBySeasonID(s1.ID)
	require.NoError(t, err)
	require.Len(t, eps, totalEpisodes)

	allIDs := make([]int64, totalEpisodes)
	for i, ep := range eps {
		allIDs[i] = ep.ID
	}

	r := chi.NewRouter()
	r.Post("/titles/{titleID}/episodes/batch-watch", httputil.WrapHandler(h.BatchMarkWatched))

	// Empty array and omitted episode_ids remain accepted.
	for _, raw := range []string{`{"episode_ids":[]}`, `{}`} {
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/titles/%d/episodes/batch-watch", titleID), strings.NewReader(raw))
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		require.Equal(t, http.StatusOK, rr.Code)
	}

	// 2001 IDs (watch) returns 400 and leaves DB watch state untouched.
	payload2001, err := json.Marshal(map[string]any{"episode_ids": allIDs, "watched": true})
	require.NoError(t, err)
	require.LessOrEqual(t, len(payload2001), 32768)
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/titles/%d/episodes/batch-watch", titleID), strings.NewReader(string(payload2001)))
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	require.Equal(t, http.StatusBadRequest, rr.Code)
	assert.Contains(t, rr.Body.String(), "Too many episode IDs (max 2000)")

	var watchedCount int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM episodes WHERE season_id = ? AND watched = 1`, s1.ID).Scan(&watchedCount))
	assert.Equal(t, 0, watchedCount)

	// 2000 IDs succeeds and marks all 2000 watched.
	payload2000, err := json.Marshal(map[string]any{"episode_ids": allIDs[:2000], "watched": true})
	require.NoError(t, err)
	require.LessOrEqual(t, len(payload2000), 32768)
	req = httptest.NewRequest(http.MethodPost, fmt.Sprintf("/titles/%d/episodes/batch-watch", titleID), strings.NewReader(string(payload2000)))
	rr = httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)

	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM episodes WHERE season_id = ? AND watched = 1`, s1.ID).Scan(&watchedCount))
	assert.Equal(t, 2000, watchedCount)

	// 2001 IDs (unwatch) also returns 400 and leaves the 2000 watched rows untouched.
	payload2001Unwatch, err := json.Marshal(map[string]any{"episode_ids": allIDs, "watched": false})
	require.NoError(t, err)
	require.LessOrEqual(t, len(payload2001Unwatch), 32768)
	req = httptest.NewRequest(http.MethodPost, fmt.Sprintf("/titles/%d/episodes/batch-watch", titleID), strings.NewReader(string(payload2001Unwatch)))
	rr = httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	require.Equal(t, http.StatusBadRequest, rr.Code)
	assert.Contains(t, rr.Body.String(), "Too many episode IDs (max 2000)")

	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM episodes WHERE season_id = ? AND watched = 1`, s1.ID).Scan(&watchedCount))
	assert.Equal(t, 2000, watchedCount)
}

func ptr[T any](v T) *T {
	return &v
}
