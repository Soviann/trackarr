package handler_test

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Soviann/trackarr/internal/handler"
	"github.com/Soviann/trackarr/internal/handler/httputil"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupSeasonAuditHandler(t *testing.T) (*handler.SeasonAuditHandler, *sql.DB, *repository.TitleRepository) {
	t.Helper()
	db := testutil.NewTestDB(t)
	titlesRepo := repository.NewTitleRepository(db)
	tasksRepo := repository.NewTaskRepository(db)
	titleSvc := service.NewTitleService(db, titlesRepo, tasksRepo, nil)
	auditRepo := repository.NewSeasonAuditRepository(db)
	auditSvc := service.NewSeasonAuditService(db, titlesRepo, auditRepo, nil, titleSvc)
	return handler.NewSeasonAuditHandler(auditSvc), db, titlesRepo
}

func TestSeasonAuditHandler_Endpoints(t *testing.T) {
	h, db, titlesRepo := setupSeasonAuditHandler(t)

	t.Run("List returns empty proposals when no duplicates exist", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/admin/season-audit", nil)
		rr := httptest.NewRecorder()

		require.NoError(t, h.List(rr, req))
		assert.Equal(t, http.StatusOK, rr.Code)

		var res struct {
			Proposals []any `json:"proposals"`
		}
		require.NoError(t, json.NewDecoder(rr.Body).Decode(&res))
		assert.Empty(t, res.Proposals)
	})

	t.Run("Accept validates payload", func(t *testing.T) {
		// Invalid JSON
		req1 := httptest.NewRequest(http.MethodPost, "/api/admin/season-audit/accept", bytes.NewReader([]byte("invalid")))
		rr1 := httptest.NewRecorder()
		assert.Error(t, h.Accept(rr1, req1))

		// Missing IDs
		req2 := httptest.NewRequest(http.MethodPost, "/api/admin/season-audit/accept", bytes.NewReader([]byte(`{"source_title_id":0,"target_title_id":0}`)))
		rr2 := httptest.NewRecorder()
		assert.Error(t, h.Accept(rr2, req2))

		// Same ID
		req3 := httptest.NewRequest(http.MethodPost, "/api/admin/season-audit/accept", bytes.NewReader([]byte(`{"source_title_id":5,"target_title_id":5}`)))
		rr3 := httptest.NewRecorder()
		assert.Error(t, h.Accept(rr3, req3))
	})

	t.Run("Dismiss records dismissal and returns ok", func(t *testing.T) {
		t1 := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2020,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Series S1", Language: "en", IsPrimary: true}})

		t2 := testutil.CreateTitle(t, db, &model.Title{
			Type:        model.TitleTypeSeries,
			Year:        2021,
			Status:      model.TitleStatusWatching,
			MatchStatus: model.MatchStatusConfirmed,
		}, []model.TitleName{{Name: "Series S2", Language: "en", IsPrimary: true}})

		body, _ := json.Marshal(map[string]int64{
			"source_title_id": t1,
			"target_title_id": t2,
		})
		req := httptest.NewRequest(http.MethodPost, "/api/admin/season-audit/dismiss", bytes.NewReader(body))
		rr := httptest.NewRecorder()

		require.NoError(t, h.Dismiss(rr, req))
		assert.Equal(t, http.StatusOK, rr.Code)

		var res map[string]string
		require.NoError(t, json.NewDecoder(rr.Body).Decode(&res))
		assert.Equal(t, "ok", res["status"])
	})

	_ = titlesRepo
}

func TestSeasonAuditHandler_MovieDuplicatesAndCrossTypeReject(t *testing.T) {
	h, db, titlesRepo := setupSeasonAuditHandler(t)

	var sharedTMDB int64 = 155
	movieTarget := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2008,
		Status:      model.TitleStatusPlanToWatch,
		MatchStatus: model.MatchStatusConfirmed,
		TMDBID:      &sharedTMDB,
	}, []model.TitleName{{Name: "The Dark Knight", Language: "en", IsPrimary: true}})
	movieSource := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeMovie,
		Year:        2008,
		Status:      model.TitleStatusCompleted,
		MatchStatus: model.MatchStatusUnconfirmed,
		TMDBID:      &sharedTMDB,
	}, []model.TitleName{{Name: "The Dark Knight", Language: "en", IsPrimary: true}})
	seriesID := testutil.CreateTitle(t, db, &model.Title{
		Type:        model.TitleTypeSeries,
		Year:        2008,
		Status:      model.TitleStatusWatching,
		MatchStatus: model.MatchStatusConfirmed,
	}, []model.TitleName{{Name: "Other Series", Language: "en", IsPrimary: true}})

	// List returns generalized movie proposal with title_type, match statuses, and merge_mode="direct".
	listReq := httptest.NewRequest(http.MethodGet, "/api/admin/season-audit", nil)
	listRR := httptest.NewRecorder()
	httputil.WrapHandler(h.List)(listRR, listReq)
	require.Equal(t, http.StatusOK, listRR.Code)

	var listRes struct {
		Proposals []service.SeasonAuditProposal `json:"proposals"`
	}
	require.NoError(t, json.NewDecoder(listRR.Body).Decode(&listRes))
	require.Len(t, listRes.Proposals, 1)
	p := listRes.Proposals[0]
	assert.Equal(t, movieSource, p.SourceTitleID)
	assert.Equal(t, movieTarget, p.TargetTitleID)
	assert.Equal(t, model.TitleTypeMovie, p.TitleType)
	assert.Equal(t, service.MergeModeDirect, p.MergeMode)
	assert.Equal(t, model.MatchStatusUnconfirmed, p.SourceMatchStatus)
	assert.Equal(t, model.MatchStatusConfirmed, p.TargetMatchStatus)
	assert.Equal(t, 0, p.SeasonNumber)
	assert.Equal(t, "tmdb:155", p.SharedID)

	// Cross-type merge returns HTTP 400 BadRequest.
	badBody, _ := json.Marshal(map[string]any{
		"source_title_id": movieSource,
		"target_title_id": seriesID,
		"season_number":   0,
	})
	badReq := httptest.NewRequest(http.MethodPost, "/api/admin/season-audit/accept", bytes.NewReader(badBody))
	badRR := httptest.NewRecorder()
	httputil.WrapHandler(h.Accept)(badRR, badReq)
	assert.Equal(t, http.StatusBadRequest, badRR.Code)

	// Valid direct movie accept succeeds (HTTP 200) and merges cleanly.
	okBody, _ := json.Marshal(map[string]any{
		"source_title_id": movieSource,
		"target_title_id": movieTarget,
		"season_number":   0,
	})
	okReq := httptest.NewRequest(http.MethodPost, "/api/admin/season-audit/accept", bytes.NewReader(okBody))
	okRR := httptest.NewRecorder()
	httputil.WrapHandler(h.Accept)(okRR, okReq)
	require.Equal(t, http.StatusOK, okRR.Code)

	_, err := titlesRepo.GetByID(movieSource)
	assert.Error(t, err)
	merged, err := titlesRepo.GetByID(movieTarget)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusCompleted, merged.Status)
}
