package handler_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/handler"
	"github.com/Soviann/trackarr/internal/handler/httputil"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/service/matching"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/go-chi/chi/v5"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupHandler(t *testing.T) (*handler.TitleHandler, *sql.DB, *repository.TitleRepository) {
	t.Helper()
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	t.Cleanup(func() { db.Close() })

	titleRepo := repository.NewTitleRepository(db)
	seasonRepo := repository.NewSeasonRepository(db)
	episodeRepo := repository.NewEpisodeRepository(db)
	eventRepo := repository.NewWatchEventRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	titleSvc := service.NewTitleService(db, titleRepo, taskRepo, nil)
	h := handler.NewTitleHandler(context.Background(), db, titleRepo, titleRepo, seasonRepo, episodeRepo, eventRepo, taskRepo, nil, titleSvc, nil)
	return h, db, titleRepo
}

func TestTitleHandler_List(t *testing.T) {
	h, db, _ := setupHandler(t)

	imdb := "tt1234567"
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed, IMDBID: &imdb}, []model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}})
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeSeries, Year: 2023, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "Shogun", Language: "en", IsPrimary: true}})

	t.Run("filter by status", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/api/titles?status=watching", nil)
		rr := httptest.NewRecorder()
		require.NoError(t, h.List(rr, req))
		assert.Equal(t, http.StatusOK, rr.Code)
		var result repository.PaginatedResult
		_ = json.NewDecoder(rr.Body).Decode(&result)
		assert.Len(t, result.Titles, 1)
		assert.Equal(t, "Dune", result.Titles[0].PrimaryName())
	})

	t.Run("search by IMDb URL", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/api/titles?search=https://www.imdb.com/title/tt1234567/", nil)
		rr := httptest.NewRecorder()
		require.NoError(t, h.List(rr, req))
		assert.Equal(t, http.StatusOK, rr.Code)
		var result repository.PaginatedResult
		_ = json.NewDecoder(rr.Body).Decode(&result)
		assert.Len(t, result.Titles, 1)
		assert.Equal(t, "Dune", result.Titles[0].PrimaryName())
	})
}

func TestTitleHandler_Resolve(t *testing.T) {
	h, _, _ := setupHandler(t)

	// Since we can't easily mock the pipeline here without refactoring setupHandler
	// and ResolveURL depends on real API calls, we expect a failure or we need to mock it.
	// For now, let's at least test the 400 when URL is invalid.
	req := httptest.NewRequest("GET", "/api/titles/resolve?q=invalid", nil)
	rr := httptest.NewRecorder()
	err := h.Resolve(rr, req)
	assert.Error(t, err)
}

func TestTitleHandler_Create(t *testing.T) {
	h, _, _ := setupHandler(t)

	body, _ := json.Marshal(map[string]any{
		"type":         "movie",
		"year":         2024,
		"status":       "watching",
		"match_status": "confirmed",
		"names":        []map[string]any{{"name": "Dune: Part Two", "language": "en", "is_primary": true}},
	})

	req := httptest.NewRequest("POST", "/api/titles", bytes.NewReader(body))
	rr := httptest.NewRecorder()
	require.NoError(t, h.Create(rr, req))

	assert.Equal(t, http.StatusCreated, rr.Code)
	var title model.Title
	_ = json.NewDecoder(rr.Body).Decode(&title)
	assert.Equal(t, "Dune: Part Two", title.PrimaryName())
}

func TestTitleHandler_GetByID(t *testing.T) {
	h, db, _ := setupHandler(t)

	id := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "Test", Language: "en", IsPrimary: true}})
	accent := "#d4ad7a"
	testutil.UpdateTitle(t, db, id, repository.TitleUpdate{AccentHex: &accent})

	r := chi.NewRouter()
	r.Get("/api/titles/{id}", httputil.WrapHandler(h.GetByID))

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/titles/%d", id), nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusOK, rr.Code)

	body := rr.Body.Bytes()
	var title model.Title
	require.NoError(t, json.Unmarshal(body, &title))
	assert.Equal(t, "Test", title.PrimaryName())
	require.NotNil(t, title.AccentHex)
	assert.Equal(t, accent, *title.AccentHex)

	// JSON contract: the field is exposed under the snake_case key the frontend
	// reads, not just via the Go struct.
	var raw map[string]any
	require.NoError(t, json.Unmarshal(body, &raw))
	assert.Equal(t, accent, raw["accent_hex"])
}

func TestTitleHandler_GetByID_InvalidID(t *testing.T) {
	h, _, _ := setupHandler(t)

	r := chi.NewRouter()
	r.Get("/api/titles/{id}", httputil.WrapHandler(h.GetByID))

	req := httptest.NewRequest("GET", "/api/titles/notanumber", nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusBadRequest, rr.Code)
}

func TestTitleHandler_GetByID_NotFound(t *testing.T) {
	h, _, _ := setupHandler(t)

	r := chi.NewRouter()
	r.Get("/api/titles/{id}", httputil.WrapHandler(h.GetByID))

	req := httptest.NewRequest("GET", "/api/titles/99999", nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusNotFound, rr.Code)
}

func TestTitleHandler_Create_InvalidJSON(t *testing.T) {
	h, _, _ := setupHandler(t)

	req := httptest.NewRequest("POST", "/api/titles", bytes.NewReader([]byte("not json")))
	rr := httptest.NewRecorder()

	r := chi.NewRouter()
	r.Post("/api/titles", httputil.WrapHandler(h.Create))
	r.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusBadRequest, rr.Code)
}

func TestTitleHandler_Create_DeduplicatesByExternalID(t *testing.T) {
	h, db, _ := setupHandler(t)

	tmdbID := int64(171802)
	existingID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        0,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &tmdbID,
	}, []model.TitleName{{Name: "Blade Runner 2099", Language: "en", IsPrimary: true}})

	// Same TMDB ID + same type + zero AniList ID should return existing title (200 OK), not create a duplicate.
	body, _ := json.Marshal(map[string]any{
		"type":         "series",
		"year":         2026,
		"status":       "plan_to_watch",
		"match_status": "confirmed",
		"names":        []map[string]any{{"name": "Blade Runner 2099", "language": "en", "is_primary": true}},
		"tmdb_id":      171802,
		"anilist_id":   0,
	})

	req := httptest.NewRequest("POST", "/api/titles", bytes.NewReader(body))
	rr := httptest.NewRecorder()
	require.NoError(t, h.Create(rr, req))

	assert.Equal(t, http.StatusOK, rr.Code)
	var got model.Title
	require.NoError(t, json.NewDecoder(rr.Body).Decode(&got))
	assert.Equal(t, existingID, got.ID)

	var count int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM titles`).Scan(&count))
	assert.Equal(t, 1, count)
}

func TestTitleHandler_Create_SameTMDBDifferentTypeAllowed(t *testing.T) {
	h, db, _ := setupHandler(t)

	tmdbID := int64(171802)
	testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2026,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &tmdbID,
	}, []model.TitleName{{Name: "Blade Runner 2099", Language: "en", IsPrimary: true}})

	// Same TMDB ID but different type (movie vs series) should create a new record and normalize zero/empty IDs to nil.
	body, _ := json.Marshal(map[string]any{
		"type":         "movie",
		"year":         2026,
		"status":       "plan_to_watch",
		"match_status": "confirmed",
		"names":        []map[string]any{{"name": "Some Movie", "language": "en", "is_primary": true}},
		"tmdb_id":      171802,
		"anilist_id":   0,
		"imdb_id":      "",
	})

	req := httptest.NewRequest("POST", "/api/titles", bytes.NewReader(body))
	rr := httptest.NewRecorder()
	require.NoError(t, h.Create(rr, req))

	assert.Equal(t, http.StatusCreated, rr.Code)
	var got model.Title
	require.NoError(t, json.NewDecoder(rr.Body).Decode(&got))
	assert.Nil(t, got.AniListID)
	assert.Nil(t, got.IMDBID)

	var count int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM titles`).Scan(&count))
	assert.Equal(t, 2, count)
}

func TestTitleHandler_Update(t *testing.T) {
	h, db, _ := setupHandler(t)

	id := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "Test", Language: "en", IsPrimary: true}})

	body, _ := json.Marshal(map[string]any{"status": "completed"})
	req := httptest.NewRequest("PUT", fmt.Sprintf("/api/titles/%d", id), bytes.NewReader(body))
	rr := httptest.NewRecorder()

	r := chi.NewRouter()
	r.Put("/api/titles/{id}", httputil.WrapHandler(h.Update))
	r.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusOK, rr.Code)
	var title model.Title
	_ = json.NewDecoder(rr.Body).Decode(&title)
	assert.Equal(t, model.TitleStatusCompleted, title.Status)
}

// TestTitleHandler_Update_StatusChange_EnqueuesSeasonPushes verifies that
// changing a series status enqueues one push task per season regardless of
// their watched-progress — status is the one signal AniList needs for every
// season, whether COMPLETED, CURRENT, or PLANNING.
func TestTitleHandler_Update_StatusChange_EnqueuesSeasonPushes(t *testing.T) {
	h, db, _ := setupHandler(t)

	titleID := testutil.InsertTitle(t, db, "JJK", true)
	s1 := testutil.InsertSeason(t, db, titleID, 1)
	s2 := testutil.InsertSeason(t, db, titleID, 2)

	body, _ := json.Marshal(map[string]any{"status": "dropped"})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/titles/%d", titleID), bytes.NewReader(body))
	rr := httptest.NewRecorder()

	r := chi.NewRouter()
	r.Patch("/api/titles/{id}", httputil.WrapHandler(h.Update))
	r.ServeHTTP(rr, req)

	require.Equal(t, http.StatusOK, rr.Code)

	tasks, err := repository.NewTaskRepository(db).ListPending()
	require.NoError(t, err)
	require.Len(t, tasks, 2)

	seen := map[int64]bool{}
	for _, task := range tasks {
		assert.Equal(t, model.TaskTypeAniListPushSeason, task.TaskType)
		var p service.AniListPushSeasonPayload
		require.NoError(t, json.Unmarshal([]byte(task.Payload), &p))
		seen[p.SeasonID] = true
	}
	assert.True(t, seen[s1], "s1 push missing")
	assert.True(t, seen[s2], "s2 push missing")
}

func TestTitleHandler_Update_DeleteFromSonarr_EnqueuesTaskAndClearsID(t *testing.T) {
	h, db, _ := setupHandler(t)

	sonarrID := int64(42)
	tvdbID := int64(12345)
	titleID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2024,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		SonarrID:    &sonarrID,
		TVDBID:      &tvdbID,
	}, []model.TitleName{{Name: "Series To Drop", Language: "en", IsPrimary: true}})

	body, _ := json.Marshal(map[string]any{
		"status":             "dropped",
		"delete_from_sonarr": true,
	})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/titles/%d", titleID), bytes.NewReader(body))
	rr := httptest.NewRecorder()

	r := chi.NewRouter()
	r.Patch("/api/titles/{id}", httputil.WrapHandler(h.Update))
	r.ServeHTTP(rr, req)

	require.Equal(t, http.StatusOK, rr.Code)

	// Check updated title in DB
	title, err := repository.NewTitleRepository(db).GetByID(titleID)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusDropped, title.Status)
	assert.Nil(t, title.SonarrID, "sonarr_id must be cleared")
	assert.True(t, title.ArrIgnored, "arr_ignored must be true")
	assert.NotNil(t, title.SonarrDeletedAt, "sonarr_deleted_at must be populated")

	// Check enqueued sonarr_delete task
	tasks, err := repository.NewTaskRepository(db).ListPending()
	require.NoError(t, err)

	var foundDeleteTask bool
	for _, task := range tasks {
		if task.TaskType == model.TaskTypeSonarrDelete {
			foundDeleteTask = true
			var p service.SonarrDeletePayload
			require.NoError(t, json.Unmarshal([]byte(task.Payload), &p))
			assert.Equal(t, titleID, p.TitleID)
			require.NotNil(t, p.SonarrID)
			assert.Equal(t, int64(42), *p.SonarrID)
			require.NotNil(t, p.TVDBID)
			assert.Equal(t, int64(12345), *p.TVDBID)
			assert.True(t, p.DeleteFiles)
			assert.True(t, p.AddImportListExclusion)
		}
	}
	assert.True(t, foundDeleteTask, "sonarr_delete task must be enqueued")
}

// TestTitleHandler_Update_RatingOnly_SkipsNonEligibleSeasons verifies the
// rating-only path: AniList rejects scores on CURRENT/PLANNING entries, so
// the handler must filter seasons via ShouldPushRating. Only the COMPLETED
// season receives a push.
func TestTitleHandler_Update_RatingOnly_SkipsNonEligibleSeasons(t *testing.T) {
	h, db, _ := setupHandler(t)

	titleID := testutil.InsertTitle(t, db, "JJK", true)
	sCompleted := testutil.InsertSeason(t, db, titleID, 1)
	testutil.SetSeasonEpisodeCount(t, db, sCompleted, 12)
	testutil.MarkEpisodesWatched(t, db, sCompleted, 12)

	sCurrent := testutil.InsertSeason(t, db, titleID, 2)
	testutil.SetSeasonEpisodeCount(t, db, sCurrent, 12)
	testutil.MarkEpisodesWatched(t, db, sCurrent, 5)

	body, _ := json.Marshal(map[string]any{"my_rating": 9})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/titles/%d", titleID), bytes.NewReader(body))
	rr := httptest.NewRecorder()

	r := chi.NewRouter()
	r.Patch("/api/titles/{id}", httputil.WrapHandler(h.Update))
	r.ServeHTTP(rr, req)

	require.Equal(t, http.StatusOK, rr.Code)

	tasks, err := repository.NewTaskRepository(db).ListPending()
	require.NoError(t, err)
	require.Len(t, tasks, 1, "only the COMPLETED season should be pushed")

	var p service.AniListPushSeasonPayload
	require.NoError(t, json.Unmarshal([]byte(tasks[0].Payload), &p))
	assert.Equal(t, sCompleted, p.SeasonID)
}

// TestTitleHandler_Update_MovieStatusChange_EnqueuesMoviePush exercises the
// movie branch: no seasons, one movie push, gated by IsAnime + AniListID.
func TestTitleHandler_Update_MovieStatusChange_EnqueuesMoviePush(t *testing.T) {
	h, db, _ := setupHandler(t)

	titleID := testutil.InsertMovieTitle(t, db, "Your Name", 21519)

	body, _ := json.Marshal(map[string]any{"status": "completed"})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/titles/%d", titleID), bytes.NewReader(body))
	rr := httptest.NewRecorder()

	r := chi.NewRouter()
	r.Patch("/api/titles/{id}", httputil.WrapHandler(h.Update))
	r.ServeHTTP(rr, req)

	require.Equal(t, http.StatusOK, rr.Code)

	tasks, err := repository.NewTaskRepository(db).ListPending()
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	assert.Equal(t, model.TaskTypeAniListPushMovie, tasks[0].TaskType)
}

// TestTitleHandler_Update_NoEffectiveChange_NoPush verifies the short-circuit
// that prevents a re-PATCH of current values from spamming AniList.
func TestTitleHandler_Update_NoEffectiveChange_NoPush(t *testing.T) {
	h, db, _ := setupHandler(t)

	rating := 8
	titleID := testutil.CreateTitle(t, db,
		&model.Title{
			Type:        model.TitleTypeSeries,
			IsAnime:     true,
			Year:        2024,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			MyRating:    &rating,
		},
		[]model.TitleName{{Name: "JJK", Language: "en", IsPrimary: true}},
	)
	testutil.InsertSeason(t, db, titleID, 1)

	body, _ := json.Marshal(map[string]any{"status": "watching", "my_rating": 8})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/titles/%d", titleID), bytes.NewReader(body))
	rr := httptest.NewRecorder()

	r := chi.NewRouter()
	r.Patch("/api/titles/{id}", httputil.WrapHandler(h.Update))
	r.ServeHTTP(rr, req)

	require.Equal(t, http.StatusOK, rr.Code)

	tasks, err := repository.NewTaskRepository(db).ListPending()
	require.NoError(t, err)
	assert.Empty(t, tasks)
}

// TestTitleHandler_Update_StatusAndRating_DedupesSeasonPushes guards against
// the combined-PATCH case (status + rating together): status alone would
// enqueue every season, and rating alone would enqueue eligible seasons
// again — de-duping avoids two tasks for the same season.
func TestTitleHandler_Update_StatusAndRating_DedupesSeasonPushes(t *testing.T) {
	h, db, _ := setupHandler(t)

	titleID := testutil.InsertTitle(t, db, "JJK", true)
	s1 := testutil.InsertSeason(t, db, titleID, 1)
	testutil.SetSeasonEpisodeCount(t, db, s1, 12)
	testutil.MarkEpisodesWatched(t, db, s1, 12)

	body, _ := json.Marshal(map[string]any{"status": "completed", "my_rating": 10})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/titles/%d", titleID), bytes.NewReader(body))
	rr := httptest.NewRecorder()

	r := chi.NewRouter()
	r.Patch("/api/titles/{id}", httputil.WrapHandler(h.Update))
	r.ServeHTTP(rr, req)

	require.Equal(t, http.StatusOK, rr.Code)

	tasks, err := repository.NewTaskRepository(db).ListPending()
	require.NoError(t, err)
	require.Len(t, tasks, 1, "combined PATCH must not double-push the same season")
}

func TestTitleHandler_Update_InvalidID(t *testing.T) {
	h, _, _ := setupHandler(t)

	body, _ := json.Marshal(map[string]any{"status": "completed"})
	req := httptest.NewRequest("PUT", "/api/titles/abc", bytes.NewReader(body))
	rr := httptest.NewRecorder()

	r := chi.NewRouter()
	r.Put("/api/titles/{id}", httputil.WrapHandler(h.Update))
	r.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusBadRequest, rr.Code)
}

func TestTitleHandler_Update_InvalidJSON(t *testing.T) {
	h, db, _ := setupHandler(t)

	id := testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "Test", Language: "en", IsPrimary: true}})

	req := httptest.NewRequest("PUT", fmt.Sprintf("/api/titles/%d", id), bytes.NewReader([]byte("{invalid")))
	rr := httptest.NewRecorder()

	r := chi.NewRouter()
	r.Put("/api/titles/{id}", httputil.WrapHandler(h.Update))
	r.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusBadRequest, rr.Code)
}

func TestTitleHandler_List_WithSort(t *testing.T) {
	h, db, _ := setupHandler(t)

	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2020, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "Old Movie", Language: "en", IsPrimary: true}})
	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "New Movie", Language: "en", IsPrimary: true}})

	req := httptest.NewRequest("GET", "/api/titles?status=completed&sort=year&order=asc", nil)
	rr := httptest.NewRecorder()
	require.NoError(t, h.List(rr, req))

	assert.Equal(t, http.StatusOK, rr.Code)
	var result repository.PaginatedResult
	_ = json.NewDecoder(rr.Body).Decode(&result)
	require.Len(t, result.Titles, 2)
	assert.Equal(t, "Old Movie", result.Titles[0].PrimaryName())
	assert.Equal(t, "New Movie", result.Titles[1].PrimaryName())
}

func TestTitleHandler_List_WithReleaseDateSort(t *testing.T) {
	h, _, _ := setupHandler(t)

	req := httptest.NewRequest("GET", "/api/titles?status=completed&sort=release_date&order=desc", nil)
	rr := httptest.NewRecorder()
	require.NoError(t, h.List(rr, req))
	assert.Equal(t, http.StatusOK, rr.Code)
}

func TestTitleHandler_List_InvalidSortFallsBack(t *testing.T) {
	h, db, _ := setupHandler(t)

	testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: "Test", Language: "en", IsPrimary: true}})

	req := httptest.NewRequest("GET", "/api/titles?status=watching&sort=bobby_tables&order=sideways", nil)
	rr := httptest.NewRecorder()
	require.NoError(t, h.List(rr, req))

	assert.Equal(t, http.StatusOK, rr.Code)
	var result repository.PaginatedResult
	_ = json.NewDecoder(rr.Body).Decode(&result)
	assert.Len(t, result.Titles, 1)
}

func TestTitleHandler_List_WithPagination(t *testing.T) {
	h, db, _ := setupHandler(t)

	for i := 0; i < 5; i++ {
		testutil.CreateTitle(t, db, &model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed}, []model.TitleName{{Name: fmt.Sprintf("Movie %d", i), Language: "en", IsPrimary: true}})
	}

	req := httptest.NewRequest("GET", "/api/titles?limit=2&offset=0", nil)
	rr := httptest.NewRecorder()
	require.NoError(t, h.List(rr, req))

	assert.Equal(t, http.StatusOK, rr.Code)
	var result repository.PaginatedResult
	_ = json.NewDecoder(rr.Body).Decode(&result)
	assert.Len(t, result.Titles, 2)
	assert.Equal(t, 5, result.Total)
	assert.True(t, result.HasMore)
}

func TestTitleHandler_Delete(t *testing.T) {
	h, db, titleRepo := setupHandler(t)

	id := testutil.CreateTitle(t, db,
		&model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed},
		[]model.TitleName{{Name: "To Delete", Language: "en", IsPrimary: true}},
	)

	router := chi.NewRouter()
	router.Delete("/api/titles/{id}", httputil.WrapHandler(h.Delete))

	req := httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/titles/%d", id), nil)
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusNoContent, rr.Code)

	// Verify deleted
	_, err := titleRepo.GetByID(id)
	assert.Error(t, err)
}

func TestTitleHandler_BatchDelete(t *testing.T) {
	h, db, titleRepo := setupHandler(t)

	id1 := testutil.CreateTitle(t, db,
		&model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed},
		[]model.TitleName{{Name: "Title 1", Language: "en", IsPrimary: true}},
	)
	id2 := testutil.CreateTitle(t, db,
		&model.Title{Type: model.TitleTypeSeries, Year: 2023, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed},
		[]model.TitleName{{Name: "Title 2", Language: "en", IsPrimary: true}},
	)

	body := fmt.Sprintf(`{"ids":[%d,%d]}`, id1, id2)
	req := httptest.NewRequest(http.MethodPost, "/api/titles/batch-delete", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()

	require.NoError(t, h.BatchDelete(rr, req))
	assert.Equal(t, http.StatusNoContent, rr.Code)

	_, err := titleRepo.GetByID(id1)
	assert.Error(t, err)
	_, err = titleRepo.GetByID(id2)
	assert.Error(t, err)
}

func TestTitleHandler_ReviewCount(t *testing.T) {
	h, db, _ := setupHandler(t)

	// Insert titles with varying match_status
	testutil.CreateTitle(t, db,
		&model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusPendingReview},
		[]model.TitleName{{Name: "Pending Title", Language: "en", IsPrimary: true}},
	)
	testutil.CreateTitle(t, db,
		&model.Title{Type: model.TitleTypeMovie, Year: 2023, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusUnconfirmed},
		[]model.TitleName{{Name: "Unconfirmed Title", Language: "en", IsPrimary: true}},
	)
	testutil.CreateTitle(t, db,
		&model.Title{Type: model.TitleTypeSeries, Year: 2022, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed},
		[]model.TitleName{{Name: "Confirmed Title", Language: "en", IsPrimary: true}},
	)

	req := httptest.NewRequest(http.MethodGet, "/api/titles/review-count", nil)
	rr := httptest.NewRecorder()

	require.NoError(t, h.ReviewCount(rr, req))
	assert.Equal(t, http.StatusOK, rr.Code)

	var result map[string]int
	require.NoError(t, json.NewDecoder(rr.Body).Decode(&result))
	assert.Equal(t, 2, result["count"])
}

func TestTitleHandler_BatchStatus(t *testing.T) {
	h, db, titleRepo := setupHandler(t)

	id1 := testutil.CreateTitle(t, db,
		&model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed},
		[]model.TitleName{{Name: "Title A", Language: "en", IsPrimary: true}},
	)
	id2 := testutil.CreateTitle(t, db,
		&model.Title{Type: model.TitleTypeSeries, Year: 2023, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed},
		[]model.TitleName{{Name: "Title B", Language: "en", IsPrimary: true}},
	)

	body := fmt.Sprintf(`{"ids":[%d,%d],"status":"completed"}`, id1, id2)
	req := httptest.NewRequest(http.MethodPost, "/api/titles/batch-status", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()

	require.NoError(t, h.BatchStatus(rr, req))
	assert.Equal(t, http.StatusNoContent, rr.Code)

	t1, err := titleRepo.GetByID(id1)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusCompleted, t1.Status)
}

func TestTitleHandler_FindTitleByURL(t *testing.T) {
	h, db, _ := setupHandler(t)

	imdb := "tt0111161"
	tmdbMovie := int64(278)
	tmdbTV := int64(1399)
	tvdb := int64(121361)
	anilist := int64(16498)

	mID := testutil.CreateTitle(t, db,
		&model.Title{Type: model.TitleTypeMovie, Year: 1994, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, IMDBID: &imdb, TMDBID: &tmdbMovie},
		[]model.TitleName{{Name: "The Shawshank Redemption", Language: "en", IsPrimary: true}},
	)
	sID := testutil.CreateTitle(t, db,
		&model.Title{Type: model.TitleTypeSeries, Year: 2011, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, TMDBID: &tmdbTV, TVDBID: &tvdb},
		[]model.TitleName{{Name: "Game of Thrones", Language: "en", IsPrimary: true}},
	)
	aID := testutil.CreateTitle(t, db,
		&model.Title{Type: model.TitleTypeSeries, IsAnime: true, Year: 2013, Status: model.TitleStatusCompleted, MatchStatus: model.MatchStatusConfirmed, AniListID: &anilist},
		[]model.TitleName{{Name: "Attack on Titan", Language: "en", IsPrimary: true}},
	)

	testCases := []struct {
		url      string
		expected int64
	}{
		{"https://www.imdb.com/title/tt0111161/", mID},
		{"https://www.themoviedb.org/movie/278-the-shawshank-redemption", mID},
		{"https://www.themoviedb.org/tv/1399-game-of-thrones", sID},
		{"https://anilist.co/anime/16498/Shingeki-no-Kyojin/", aID},
	}

	for _, tc := range testCases {
		req := httptest.NewRequest(http.MethodGet, "/api/titles?search="+url.QueryEscape(tc.url), nil)
		rr := httptest.NewRecorder()
		require.NoError(t, h.List(rr, req))
		assert.Equal(t, http.StatusOK, rr.Code)

		var res repository.PaginatedResult
		require.NoError(t, json.NewDecoder(rr.Body).Decode(&res))
		require.Len(t, res.Titles, 1)
		assert.Equal(t, tc.expected, res.Titles[0].ID)
	}
}

func TestTitleHandler_Update_PersonalNotes(t *testing.T) {
	h, db, _ := setupHandler(t)

	id := testutil.CreateTitle(t, db,
		&model.Title{Type: model.TitleTypeMovie, Year: 2024, Status: model.TitleStatusWatching, MatchStatus: model.MatchStatusConfirmed},
		[]model.TitleName{{Name: "Personal Notes Title", Language: "en", IsPrimary: true}},
	)

	// Update with note
	notes := "Great pacing, recommend to Bob."
	body, _ := json.Marshal(map[string]any{
		"personal_notes": notes,
	})

	r := chi.NewRouter()
	r.Patch("/api/titles/{id}", func(w http.ResponseWriter, req *http.Request) {
		_ = h.Update(w, req)
	})

	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/titles/%d", id), bytes.NewReader(body))
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	assert.Equal(t, http.StatusOK, rr.Code)

	var updated model.Title
	require.NoError(t, json.NewDecoder(rr.Body).Decode(&updated))
	require.NotNil(t, updated.PersonalNotes)
	assert.Equal(t, notes, *updated.PersonalNotes)

	// Clear note by sending empty string
	emptyBody, _ := json.Marshal(map[string]any{
		"personal_notes": "",
	})
	req2 := httptest.NewRequest("PATCH", fmt.Sprintf("/api/titles/%d", id), bytes.NewReader(emptyBody))
	rr2 := httptest.NewRecorder()
	r.ServeHTTP(rr2, req2)
	assert.Equal(t, http.StatusOK, rr2.Code)

	var updated2 model.Title
	require.NoError(t, json.NewDecoder(rr2.Body).Decode(&updated2))
	assert.Nil(t, updated2.PersonalNotes)
}

func TestTitleHandler_BatchCreate(t *testing.T) {
	h, _, _ := setupHandler(t)

	t.Run("nominal object with items array returns 201 Created", func(t *testing.T) {
		body := map[string]any{
			"items": []map[string]any{
				{"title": "Oppenheimer", "type": "movie", "year": 2023},
				{"title": "Barbie", "type": "movie", "year": 2023},
			},
		}
		raw, _ := json.Marshal(body)

		req := httptest.NewRequest("POST", "/api/titles/batch", bytes.NewReader(raw))
		rr := httptest.NewRecorder()
		require.NoError(t, h.BatchCreate(rr, req))

		assert.Equal(t, http.StatusCreated, rr.Code)
		var res service.BatchCreateResult
		require.NoError(t, json.NewDecoder(rr.Body).Decode(&res))
		assert.Equal(t, 2, res.Total)
		assert.Equal(t, 2, res.Created)
		assert.Equal(t, 0, res.Existing)
		assert.Equal(t, 0, res.Failed)
	})

	t.Run("nominal raw array payload returns 201 Created", func(t *testing.T) {
		body := []map[string]any{
			{"title": "Blade Runner 2049", "type": "movie", "year": 2017},
		}
		raw, _ := json.Marshal(body)

		req := httptest.NewRequest("POST", "/api/titles/batch", bytes.NewReader(raw))
		rr := httptest.NewRecorder()
		require.NoError(t, h.BatchCreate(rr, req))

		assert.Equal(t, http.StatusCreated, rr.Code)
		var res service.BatchCreateResult
		require.NoError(t, json.NewDecoder(rr.Body).Decode(&res))
		assert.Equal(t, 1, res.Total)
		assert.Equal(t, 1, res.Created)
	})

	t.Run("partial success with existing title returns 200 OK", func(t *testing.T) {
		body := []map[string]any{
			{"title": "Oppenheimer", "type": "movie", "year": 2023}, // already created above
			{"title": "Poor Things", "type": "movie", "year": 2023}, // new
		}
		raw, _ := json.Marshal(body)

		req := httptest.NewRequest("POST", "/api/titles/batch", bytes.NewReader(raw))
		rr := httptest.NewRecorder()
		require.NoError(t, h.BatchCreate(rr, req))

		assert.Equal(t, http.StatusOK, rr.Code)
		var res service.BatchCreateResult
		require.NoError(t, json.NewDecoder(rr.Body).Decode(&res))
		assert.Equal(t, 2, res.Total)
		assert.Equal(t, 1, res.Created)
		assert.Equal(t, 1, res.Existing)
	})

	t.Run("empty items returns 400 Bad Request", func(t *testing.T) {
		body := map[string]any{"items": []any{}}
		raw, _ := json.Marshal(body)

		req := httptest.NewRequest("POST", "/api/titles/batch", bytes.NewReader(raw))
		rr := httptest.NewRecorder()
		err := h.BatchCreate(rr, req)
		require.Error(t, err)
		apiErr, ok := err.(*httputil.APIError)
		require.True(t, ok)
		assert.Equal(t, http.StatusBadRequest, apiErr.Status)
	})

	t.Run("over 100 items returns 400 Bad Request", func(t *testing.T) {
		items := make([]map[string]any, 101)
		for i := range items {
			items[i] = map[string]any{"title": fmt.Sprintf("Title %d", i)}
		}
		raw, _ := json.Marshal(items)

		req := httptest.NewRequest("POST", "/api/titles/batch", bytes.NewReader(raw))
		rr := httptest.NewRecorder()
		err := h.BatchCreate(rr, req)
		require.Error(t, err)
		apiErr, ok := err.(*httputil.APIError)
		require.True(t, ok)
		assert.Equal(t, http.StatusBadRequest, apiErr.Status)
	})

	t.Run("malformed JSON returns 400 Bad Request", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/api/titles/batch", strings.NewReader("not valid json"))
		rr := httptest.NewRecorder()
		err := h.BatchCreate(rr, req)
		require.Error(t, err)
		apiErr, ok := err.(*httputil.APIError)
		require.True(t, ok)
		assert.Equal(t, http.StatusBadRequest, apiErr.Status)
	})
}

func TestTitleHandler_List_PersonRole(t *testing.T) {
	h, db, _ := setupHandler(t)

	cDune := `[{"name":"Denis Villeneuve","role":"Director"},{"name":"Denis Villeneuve","role":"Writer"},{"name":"Hans Zimmer","role":"Composer"}]`
	idDune := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2021,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusConfirmed,
		Credits:     &cDune,
	}, []model.TitleName{{Name: "Dune", Language: "en", IsPrimary: true}})

	cActor := `[{"name":"Denis Villeneuve","role":"Cameo"}]`
	idActor := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2024,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
		Credits:     &cActor,
	}, []model.TitleName{{Name: "Cameo Movie", Language: "en", IsPrimary: true}})

	t.Run("nominal role filters (case-insensitive and trimmed)", func(t *testing.T) {
		cases := []struct {
			query       string
			expectedIDs []int64
		}{
			{"person=Denis+Villeneuve", []int64{idDune, idActor}},
			{"person=Denis+Villeneuve&role=all", []int64{idDune, idActor}},
			{"person=Denis+Villeneuve&role=DIRECTOR", []int64{idDune}},
			{"person=Denis+Villeneuve&role=%20Writer%20", []int64{idDune}},
			{"person=Denis+Villeneuve&role=actor", []int64{idActor}},
			{"person=Hans+Zimmer&role=composer", []int64{idDune}},
		}
		for _, tc := range cases {
			req := httptest.NewRequest(http.MethodGet, "/api/titles?"+tc.query, nil)
			rr := httptest.NewRecorder()
			require.NoError(t, h.List(rr, req))
			assert.Equal(t, http.StatusOK, rr.Code)

			var res repository.PaginatedResult
			require.NoError(t, json.NewDecoder(rr.Body).Decode(&res))
			gotIDs := make([]int64, len(res.Titles))
			for i, tt := range res.Titles {
				gotIDs[i] = tt.ID
			}
			assert.ElementsMatch(t, tc.expectedIDs, gotIDs, tc.query)
		}
	})

	t.Run("boundary whitespace-only role is ignored", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/titles?person=Denis+Villeneuve&role=%20%20", nil)
		rr := httptest.NewRecorder()
		require.NoError(t, h.List(rr, req))
		assert.Equal(t, http.StatusOK, rr.Code)
	})

	t.Run("error invalid role returns 400 Bad Request", func(t *testing.T) {
		r := chi.NewRouter()
		r.Get("/api/titles", httputil.WrapHandler(h.List))

		for _, q := range []string{
			"/api/titles?person=Denis+Villeneuve&role=producer",
			"/api/titles?role=unknown",
		} {
			req := httptest.NewRequest(http.MethodGet, q, nil)
			rr := httptest.NewRecorder()
			r.ServeHTTP(rr, req)
			assert.Equal(t, http.StatusBadRequest, rr.Code, q)
			assert.Contains(t, rr.Body.String(), "Invalid role")
		}
	})
}

func setupHandlerWithPipeline(t *testing.T, pipeline *matching.Pipeline) (*handler.TitleHandler, *sql.DB, *repository.TitleRepository) {
	t.Helper()
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	t.Cleanup(func() { db.Close() })

	titleRepo := repository.NewTitleRepository(db)
	seasonRepo := repository.NewSeasonRepository(db)
	episodeRepo := repository.NewEpisodeRepository(db)
	eventRepo := repository.NewWatchEventRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	titleSvc := service.NewTitleService(db, titleRepo, taskRepo, pipeline)
	h := handler.NewTitleHandler(context.Background(), db, titleRepo, titleRepo, seasonRepo, episodeRepo, eventRepo, taskRepo, pipeline, titleSvc, nil)
	return h, db, titleRepo
}

func TestTitleHandler_Create_SyncTVDBResolution(t *testing.T) {
	t.Run("nominal resolves tvdb_id and imdb_id synchronously for new series", func(t *testing.T) {
		var externalCalls int
		tmdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/tv/1399/external_ids" {
				externalCalls++
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":1399,"tvdb_id":81189,"imdb_id":"tt0944947"}`))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer tmdbSrv.Close()

		tmdbClient := matching.NewTMDBClient("test-key")
		tmdbClient.SetBaseURL(tmdbSrv.URL)
		pipeline := matching.NewPipeline(tmdbClient, nil, nil, nil, "")
		h, _, titleRepo := setupHandlerWithPipeline(t, pipeline)

		body, _ := json.Marshal(map[string]any{
			"type":         "series",
			"year":         2011,
			"status":       "plan_to_watch",
			"match_status": "confirmed",
			"tmdb_id":      1399,
			"names":        []map[string]any{{"name": "Game of Thrones", "language": "en", "is_primary": true}},
		})

		req := httptest.NewRequest(http.MethodPost, "/api/titles", bytes.NewReader(body))
		rr := httptest.NewRecorder()
		require.NoError(t, h.Create(rr, req))

		assert.Equal(t, http.StatusCreated, rr.Code)
		assert.Equal(t, 1, externalCalls)

		var created model.Title
		require.NoError(t, json.NewDecoder(rr.Body).Decode(&created))
		require.NotNil(t, created.TVDBID)
		assert.Equal(t, int64(81189), *created.TVDBID)
		require.NotNil(t, created.IMDBID)
		assert.Equal(t, "tt0944947", *created.IMDBID)

		persisted, err := titleRepo.GetByID(created.ID)
		require.NoError(t, err)
		require.NotNil(t, persisted.TVDBID)
		assert.Equal(t, int64(81189), *persisted.TVDBID)
	})

	t.Run("preserves caller imdb_id and deduplicates against existing tvdb-only series", func(t *testing.T) {
		tmdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/tv/2000/external_ids":
				_, _ = w.Write([]byte(`{"id":2000,"tvdb_id":55500,"imdb_id":"tt_from_tmdb"}`))
			case "/tv/2001/external_ids":
				_, _ = w.Write([]byte(`{"id":2001,"tvdb_id":55501,"imdb_id":"tt_from_tmdb_2"}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer tmdbSrv.Close()

		tmdbClient := matching.NewTMDBClient("test-key")
		tmdbClient.SetBaseURL(tmdbSrv.URL)
		pipeline := matching.NewPipeline(tmdbClient, nil, nil, nil, "")
		h, db, _ := setupHandlerWithPipeline(t, pipeline)

		// Existing TVDB-only series without TMDB ID should match via resolved tvdb_id
		tvdbExisting := int64(55500)
		existingID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2020,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
			TVDBID:      &tvdbExisting,
		}, []model.TitleName{{Name: "TVDB Only Show", Language: "en", IsPrimary: true}})

		bodyDedup, _ := json.Marshal(map[string]any{
			"type":         "series",
			"year":         2020,
			"status":       "plan_to_watch",
			"match_status": "confirmed",
			"tmdb_id":      2000,
			"names":        []map[string]any{{"name": "TVDB Only Show", "language": "en", "is_primary": true}},
		})
		reqDedup := httptest.NewRequest(http.MethodPost, "/api/titles", bytes.NewReader(bodyDedup))
		rrDedup := httptest.NewRecorder()
		require.NoError(t, h.Create(rrDedup, reqDedup))
		assert.Equal(t, http.StatusOK, rrDedup.Code)
		var dedupGot model.Title
		require.NoError(t, json.NewDecoder(rrDedup.Body).Decode(&dedupGot))
		assert.Equal(t, existingID, dedupGot.ID)

		// New series with explicit imdb_id keeps caller's imdb_id
		bodyNew, _ := json.Marshal(map[string]any{
			"type":         "series",
			"year":         2023,
			"status":       "plan_to_watch",
			"match_status": "confirmed",
			"tmdb_id":      2001,
			"imdb_id":      "tt_custom",
			"names":        []map[string]any{{"name": "Custom IMDB Show", "language": "en", "is_primary": true}},
		})
		reqNew := httptest.NewRequest(http.MethodPost, "/api/titles", bytes.NewReader(bodyNew))
		rrNew := httptest.NewRecorder()
		require.NoError(t, h.Create(rrNew, reqNew))
		assert.Equal(t, http.StatusCreated, rrNew.Code)
		var newGot model.Title
		require.NoError(t, json.NewDecoder(rrNew.Body).Decode(&newGot))
		require.NotNil(t, newGot.IMDBID)
		assert.Equal(t, "tt_custom", *newGot.IMDBID)
		require.NotNil(t, newGot.TVDBID)
		assert.Equal(t, int64(55501), *newGot.TVDBID)
	})

	t.Run("dedup backfill updates tvdb_id and absent imdb_id only when resolve_external_ids is true", func(t *testing.T) {
		var externalCalls int
		tmdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/tv/3001/external_ids" || r.URL.Path == "/tv/3002/external_ids" {
				externalCalls++
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":3001,"tvdb_id":99001,"imdb_id":"tt99001"}`))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer tmdbSrv.Close()

		tmdbClient := matching.NewTMDBClient("test-key")
		tmdbClient.SetBaseURL(tmdbSrv.URL)
		pipeline := matching.NewPipeline(tmdbClient, nil, nil, nil, "")
		h, db, titleRepo := setupHandlerWithPipeline(t, pipeline)

		tmdbExisting := int64(3001)
		existingID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2021,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &tmdbExisting,
		}, []model.TitleName{{Name: "Missing TVDB Series", Language: "en", IsPrimary: true}})

		// 1. Without resolve_external_ids=true, existing record is returned untouched
		bodyFalse, _ := json.Marshal(map[string]any{
			"type":         "series",
			"year":         2021,
			"status":       "plan_to_watch",
			"match_status": "confirmed",
			"tmdb_id":      3001,
			"names":        []map[string]any{{"name": "Missing TVDB Series", "language": "en", "is_primary": true}},
		})
		reqFalse := httptest.NewRequest(http.MethodPost, "/api/titles", bytes.NewReader(bodyFalse))
		rrFalse := httptest.NewRecorder()
		require.NoError(t, h.Create(rrFalse, reqFalse))
		assert.Equal(t, http.StatusOK, rrFalse.Code)

		var gotFalse model.Title
		require.NoError(t, json.NewDecoder(rrFalse.Body).Decode(&gotFalse))
		assert.Equal(t, existingID, gotFalse.ID)
		assert.Nil(t, gotFalse.TVDBID)

		// 2. With resolve_external_ids=true, tvdb_id & imdb_id are persisted via TitleWriter.Update
		bodyTrue, _ := json.Marshal(map[string]any{
			"type":                 "series",
			"year":                 2021,
			"status":               "plan_to_watch",
			"match_status":         "confirmed",
			"tmdb_id":              3001,
			"resolve_external_ids": true,
			"names":                []map[string]any{{"name": "Missing TVDB Series", "language": "en", "is_primary": true}},
		})
		reqTrue := httptest.NewRequest(http.MethodPost, "/api/titles", bytes.NewReader(bodyTrue))
		rrTrue := httptest.NewRecorder()
		require.NoError(t, h.Create(rrTrue, reqTrue))
		assert.Equal(t, http.StatusOK, rrTrue.Code)

		var gotTrue model.Title
		require.NoError(t, json.NewDecoder(rrTrue.Body).Decode(&gotTrue))
		assert.Equal(t, existingID, gotTrue.ID)
		require.NotNil(t, gotTrue.TVDBID)
		assert.Equal(t, int64(99001), *gotTrue.TVDBID)
		require.NotNil(t, gotTrue.IMDBID)
		assert.Equal(t, "tt99001", *gotTrue.IMDBID)

		reloaded, err := titleRepo.GetByID(existingID)
		require.NoError(t, err)
		require.NotNil(t, reloaded.TVDBID)
		assert.Equal(t, int64(99001), *reloaded.TVDBID)

		// 3. Dedup hit via anilist_id when existing row owns tmdb_id resolves from existing.TMDBID
		anilistExisting := int64(445566)
		tmdbExisting2 := int64(3002)
		existingAniID := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			IsAnime:     true,
			Year:        2022,
			Status:      model.TitleStatusPlanToWatch,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &tmdbExisting2,
			AniListID:   &anilistExisting,
		}, []model.TitleName{{Name: "AniList Matched Series", Language: "en", IsPrimary: true}})

		bodyAni, _ := json.Marshal(map[string]any{
			"type":                 "series",
			"year":                 2022,
			"status":               "plan_to_watch",
			"match_status":         "confirmed",
			"anilist_id":           445566,
			"resolve_external_ids": true,
			"names":                []map[string]any{{"name": "AniList Matched Series", "language": "en", "is_primary": true}},
		})
		reqAni := httptest.NewRequest(http.MethodPost, "/api/titles", bytes.NewReader(bodyAni))
		rrAni := httptest.NewRecorder()
		require.NoError(t, h.Create(rrAni, reqAni))
		assert.Equal(t, http.StatusOK, rrAni.Code)

		var gotAni model.Title
		require.NoError(t, json.NewDecoder(rrAni.Body).Decode(&gotAni))
		assert.Equal(t, existingAniID, gotAni.ID)
		require.NotNil(t, gotAni.TVDBID)
		assert.Equal(t, int64(99001), *gotAni.TVDBID)
		assert.GreaterOrEqual(t, externalCalls, 3)
	})

	t.Run("boundary movie skips lookup and error TMDB failure falls back cleanly", func(t *testing.T) {
		var calls int
		tmdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"status_message":"boom"}`))
		}))
		defer tmdbSrv.Close()

		tmdbClient := matching.NewTMDBClient("test-key")
		tmdbClient.SetBaseURL(tmdbSrv.URL)
		pipeline := matching.NewPipeline(tmdbClient, nil, nil, nil, "")
		h, _, _ := setupHandlerWithPipeline(t, pipeline)

		// Movie never triggers /tv/{id}/external_ids
		movieBody, _ := json.Marshal(map[string]any{
			"type":                 "movie",
			"year":                 2024,
			"status":               "plan_to_watch",
			"match_status":         "confirmed",
			"tmdb_id":              550,
			"resolve_external_ids": true,
			"names":                []map[string]any{{"name": "Some Movie", "language": "en", "is_primary": true}},
		})
		reqMovie := httptest.NewRequest(http.MethodPost, "/api/titles", bytes.NewReader(movieBody))
		rrMovie := httptest.NewRecorder()
		require.NoError(t, h.Create(rrMovie, reqMovie))
		assert.Equal(t, http.StatusCreated, rrMovie.Code)
		assert.Equal(t, 0, calls)

		// Series with failing TMDB lookup still creates title cleanly (201 Created)
		seriesBody, _ := json.Marshal(map[string]any{
			"type":                 "series",
			"year":                 2024,
			"status":               "plan_to_watch",
			"match_status":         "confirmed",
			"tmdb_id":              9999,
			"resolve_external_ids": true,
			"names":                []map[string]any{{"name": "Fallback Series", "language": "en", "is_primary": true}},
		})
		reqSeries := httptest.NewRequest(http.MethodPost, "/api/titles", bytes.NewReader(seriesBody))
		rrSeries := httptest.NewRecorder()
		require.NoError(t, h.Create(rrSeries, reqSeries))
		assert.Equal(t, http.StatusCreated, rrSeries.Code)
		assert.Equal(t, 1, calls)

		var created model.Title
		require.NoError(t, json.NewDecoder(rrSeries.Body).Decode(&created))
		assert.Nil(t, created.TVDBID)
		assert.Equal(t, "Fallback Series", created.PrimaryName())
	})
}
