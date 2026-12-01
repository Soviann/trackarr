package handler_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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

func setupHistoryHandler(t *testing.T) (*handler.HistoryHandler, *sql.DB, chi.Router) {
	t.Helper()
	db := testutil.NewTestDB(t)

	titles := repository.NewTitleRepository(db)
	seasons := repository.NewSeasonRepository(db)
	episodes := repository.NewEpisodeRepository(db)
	events := repository.NewWatchEventRepository(db)
	settings := repository.NewSettingRepository(db)
	libSvc := service.NewLibraryService(db, titles, seasons, episodes, events, settings, service.NewNoopNotifier(), nil, nil)
	h := handler.NewHistoryHandler(repository.NewHistoryRepository(db), libSvc)

	r := chi.NewRouter()
	r.Get("/api/titles/{id}/history", httputil.WrapHandler(h.Get))
	r.Post("/api/titles/{id}/rewatch", httputil.WrapHandler(h.Rewatch))
	r.Post("/api/titles/{id}/history/restore", httputil.WrapHandler(h.RestoreEvent))
	r.Patch("/api/titles/{id}/history/{eventID}", httputil.WrapHandler(h.UpdateEvent))
	r.Delete("/api/titles/{id}/history/{eventID}", httputil.WrapHandler(h.DeleteEvent))
	return h, db, r
}

func TestHistoryHandler_Get(t *testing.T) {
	h, db, _ := setupHistoryHandler(t)

	_, err := db.Exec(`INSERT INTO titles (id, type, year, status, match_status) VALUES (1, 'series', 2026, 'watching', 'confirmed')`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO seasons (id, title_id, season_number, total_episodes) VALUES (1, 1, 1, 12)`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO episodes (id, season_id, episode, name, watched) VALUES (10, 1, 1, 'Pilot', 1), (11, 1, 2, 'Second', 1)`)
	require.NoError(t, err)

	// Two watch events for episode 10 (rewatch), one for episode 11
	_, err = db.Exec(`INSERT INTO watch_events (title_id, episode_id, source, created_at) VALUES (1, 10, 'manual', '2026-04-01 21:00:00')`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO watch_events (title_id, episode_id, source, created_at) VALUES (1, 10, 'plex', '2026-04-10 22:00:00')`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO watch_events (title_id, episode_id, source, created_at) VALUES (1, 11, 'manual', '2026-04-11 20:00:00')`)
	require.NoError(t, err)

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/titles/1/history", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", "1")
	r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))

	err = h.Get(w, r)
	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, w.Code)

	var result []repository.EpisodeHistory
	require.NoError(t, json.NewDecoder(w.Body).Decode(&result))
	// Episode 10 watched twice, episode 11 once → 2 distinct episode groups
	require.Len(t, result, 2)
	// Most recent first: episode 11 (2026-04-11) before episode 10 (2026-04-10)
	require.NotNil(t, result[0].EpisodeID)
	assert.Equal(t, int64(11), *result[0].EpisodeID)
	require.Len(t, result[1].Events, 2)
	assert.Equal(t, "plex", result[1].Events[0].Source)
	assert.Equal(t, "2026-04-10T22:00:00Z", result[1].Events[0].CreatedAt)
}

func TestHistoryHandler_Get_InvalidID(t *testing.T) {
	h, _, _ := setupHistoryHandler(t)

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/titles/abc/history", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", "abc")
	r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))

	err := h.Get(w, r)
	assert.Error(t, err)
}

func TestHistoryHandler_Rewatch(t *testing.T) {
	_, db, r := setupHistoryHandler(t)
	rt := 100
	rtEp := 24

	movieID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, Runtime: &rt, TotalWatchMinutes: 100,
	}, []model.TitleName{{Name: "Handler Movie", Language: "en", IsPrimary: true}})
	seriesID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeSeries, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, Runtime: &rtEp, TotalWatchMinutes: 48,
	}, []model.TitleName{{Name: "Handler Series", Language: "en", IsPrimary: true}})
	s1 := testutil.GetOrCreateSeason(t, db, seriesID, 1)
	ep1 := testutil.SeedEpisode(t, db, s1.ID, 1, "2024-01-01", true)
	ep2 := testutil.SeedEpisode(t, db, s1.ID, 2, "2024-01-08", true)

	watchingID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Not Completed", Language: "en", IsPrimary: true}})

	// 1. Movie rewatch with empty body defaults watched_at to now
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/titles/%d/rewatch", movieID), nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
	var movieOut model.Title
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &movieOut))
	assert.Equal(t, 200, movieOut.TotalWatchMinutes)
	assert.Equal(t, 1, movieOut.WatchCount)
	assert.Equal(t, model.TitleStatusCompleted, movieOut.Status)

	// 2. Series episode rewatch with date-only string
	req = httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/titles/%d/rewatch", seriesID),
		strings.NewReader(fmt.Sprintf(`{"scope":"episode","episode_id":%d,"watched_at":"2026-04-05"}`, ep2.ID)))
	rr = httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
	var seriesOut model.Title
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &seriesOut))
	assert.Equal(t, 72, seriesOut.TotalWatchMinutes)
	assert.Equal(t, model.TitleStatusCompleted, seriesOut.Status)

	// 3. Series season rewatch
	req = httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/titles/%d/rewatch", seriesID),
		strings.NewReader(fmt.Sprintf(`{"scope":"season","season_id":%d,"watched_at":"2026-04-06T18:00:00Z"}`, s1.ID)))
	rr = httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &seriesOut))
	assert.Equal(t, 72+2*24, seriesOut.TotalWatchMinutes)
	assert.Equal(t, ep1.SeasonID, s1.ID)

	// 4. Error cases
	errCases := []struct {
		name     string
		url      string
		body     string
		wantCode int
	}{
		{name: "invalid title id", url: "/api/titles/abc/rewatch", body: `{}`, wantCode: http.StatusBadRequest},
		{name: "invalid json", url: fmt.Sprintf("/api/titles/%d/rewatch", movieID), body: `{bad`, wantCode: http.StatusBadRequest},
		{name: "non-completed title", url: fmt.Sprintf("/api/titles/%d/rewatch", watchingID), body: `{}`, wantCode: http.StatusBadRequest},
		{name: "invalid watched_at", url: fmt.Sprintf("/api/titles/%d/rewatch", movieID), body: `{"watched_at":"2026/01/01"}`, wantCode: http.StatusBadRequest},
		{name: "invalid movie scope", url: fmt.Sprintf("/api/titles/%d/rewatch", movieID), body: `{"scope":"season","season_id":1}`, wantCode: http.StatusBadRequest},
		{name: "missing title", url: "/api/titles/999999/rewatch", body: `{}`, wantCode: http.StatusNotFound},
		{name: "missing season", url: fmt.Sprintf("/api/titles/%d/rewatch", seriesID), body: `{"scope":"season","season_id":999999}`, wantCode: http.StatusNotFound},
		{name: "missing episode", url: fmt.Sprintf("/api/titles/%d/rewatch", seriesID), body: `{"scope":"episode","episode_id":999999}`, wantCode: http.StatusNotFound},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.url, strings.NewReader(tc.body))
			rr := httptest.NewRecorder()
			r.ServeHTTP(rr, req)
			assert.Equal(t, tc.wantCode, rr.Code)
		})
	}
}

func TestHistoryHandler_UpdateDeleteAndRestoreEvent(t *testing.T) {
	_, db, r := setupHistoryHandler(t)
	rt := 45
	returning := model.SeriesStatusReturning

	seriesID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeSeries, Year: 2024, Status: model.TitleStatusCompleted, SeriesStatus: &returning, MatchStatus: model.MatchStatusConfirmed, Runtime: &rt, TotalWatchMinutes: 45,
	}, []model.TitleName{{Name: "HTTP History Series", Language: "en", IsPrimary: true}})
	otherID := testutil.CreateTitle(t, db, &model.Title{
		Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Other Movie", Language: "en", IsPrimary: true}})
	s1 := testutil.GetOrCreateSeason(t, db, seriesID, 1)
	ep1 := testutil.SeedEpisode(t, db, s1.ID, 1, "2024-01-01", true)

	payload := `{"source":"test"}`
	evID := testutil.CreateWatchEvent(t, db, &model.WatchEvent{
		TitleID:    seriesID,
		EpisodeID:  &ep1.ID,
		Source:     model.WatchEventSourcePlex,
		RawPayload: &payload,
		CreatedAt:  time.Date(2026, 2, 1, 20, 0, 0, 0, time.UTC),
	})
	otherEvID := testutil.CreateWatchEvent(t, db, &model.WatchEvent{
		TitleID:   otherID,
		Source:    model.WatchEventSourceManual,
		CreatedAt: time.Date(2026, 2, 1, 20, 0, 0, 0, time.UTC),
	})

	// 1. PATCH event date
	req := httptest.NewRequest(http.MethodPatch, fmt.Sprintf("/api/titles/%d/history/%d", seriesID, evID),
		strings.NewReader(`{"created_at":"2026-03-15"}`))
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
	var updated model.Title
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &updated))
	require.NotNil(t, updated.LastWatchedAt)
	assert.Equal(t, time.Date(2026, 3, 15, 12, 0, 0, 0, time.UTC), *updated.LastWatchedAt)

	// 2. DELETE sole event -> reverts completed series to watching and returns undo snapshot
	req = httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/titles/%d/history/%d", seriesID, evID), nil)
	rr = httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
	var delResp service.DeleteWatchEventResult
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &delResp))
	assert.Equal(t, model.TitleStatusWatching, delResp.Title.Status)
	assert.Equal(t, model.TitleStatusCompleted, delResp.PreviousStatus)
	assert.Equal(t, 0, delResp.Title.TotalWatchMinutes)
	require.NotNil(t, delResp.DeletedEvent)
	assert.Equal(t, model.WatchEventSourcePlex, delResp.DeletedEvent.Source)
	require.NotNil(t, delResp.DeletedEvent.RawPayload)
	assert.Equal(t, payload, *delResp.DeletedEvent.RawPayload)

	// 3. POST restore using returned snapshot
	restoreBody, err := json.Marshal(map[string]any{
		"episode_id":      delResp.DeletedEvent.EpisodeID,
		"source":          delResp.DeletedEvent.Source,
		"created_at":      delResp.DeletedEvent.CreatedAt,
		"raw_payload":     delResp.DeletedEvent.RawPayload,
		"previous_status": delResp.PreviousStatus,
	})
	require.NoError(t, err)
	req = httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/titles/%d/history/restore", seriesID), strings.NewReader(string(restoreBody)))
	rr = httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
	var restored model.Title
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &restored))
	assert.Equal(t, model.TitleStatusCompleted, restored.Status)
	assert.Equal(t, 45, restored.TotalWatchMinutes)
	assert.Equal(t, 1, restored.WatchCount)

	// 4. Error responses across UpdateEvent, DeleteEvent, RestoreEvent
	assertCode := func(method, url, body string, want int) {
		t.Helper()
		var bodyReader *strings.Reader
		if body != "" {
			bodyReader = strings.NewReader(body)
		}
		var req *http.Request
		if bodyReader != nil {
			req = httptest.NewRequest(method, url, bodyReader)
		} else {
			req = httptest.NewRequest(method, url, nil)
		}
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		assert.Equal(t, want, rr.Code, "%s %s", method, url)
	}

	assertCode(http.MethodPatch, "/api/titles/abc/history/1", `{"created_at":"2026-03-15"}`, http.StatusBadRequest)
	assertCode(http.MethodPatch, fmt.Sprintf("/api/titles/%d/history/abc", seriesID), `{"created_at":"2026-03-15"}`, http.StatusBadRequest)
	assertCode(http.MethodPatch, fmt.Sprintf("/api/titles/%d/history/%d", seriesID, evID), `{bad`, http.StatusBadRequest)
	assertCode(http.MethodPatch, fmt.Sprintf("/api/titles/%d/history/%d", seriesID, evID), `{"created_at":"bad"}`, http.StatusBadRequest)
	assertCode(http.MethodPatch, fmt.Sprintf("/api/titles/%d/history/%d", seriesID, otherEvID), `{"created_at":"2026-03-15"}`, http.StatusNotFound)

	assertCode(http.MethodDelete, "/api/titles/abc/history/1", "", http.StatusBadRequest)
	assertCode(http.MethodDelete, fmt.Sprintf("/api/titles/%d/history/abc", seriesID), "", http.StatusBadRequest)
	assertCode(http.MethodDelete, fmt.Sprintf("/api/titles/%d/history/%d", seriesID, otherEvID), "", http.StatusNotFound)

	assertCode(http.MethodPost, "/api/titles/abc/history/restore", `{"source":"manual","created_at":"2026-03-15"}`, http.StatusBadRequest)
	assertCode(http.MethodPost, fmt.Sprintf("/api/titles/%d/history/restore", seriesID), `{bad`, http.StatusBadRequest)
	assertCode(http.MethodPost, fmt.Sprintf("/api/titles/%d/history/restore", seriesID), `{"source":"bogus","created_at":"2026-03-15"}`, http.StatusBadRequest)
	assertCode(http.MethodPost, fmt.Sprintf("/api/titles/%d/history/restore", seriesID), `{"source":"manual","created_at":"bad"}`, http.StatusBadRequest)
	assertCode(http.MethodPost, "/api/titles/999999/history/restore", `{"source":"manual","created_at":"2026-03-15"}`, http.StatusNotFound)
}
