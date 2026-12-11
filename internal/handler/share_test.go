package handler_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"testing/fstest"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/handler"
	"github.com/Soviann/trackarr/internal/handler/httputil"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupShareTest(t *testing.T) (*sql.DB, *handler.ShareHandler, *service.ShareService, chi.Router) {
	t.Helper()
	writeDB, _, err := database.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { writeDB.Close() })
	require.NoError(t, database.Migrate(writeDB))

	shareReadRepo := repository.NewShareRepository(writeDB)
	titleReadRepo := repository.NewTitleRepository(writeDB)
	shareSvc := service.NewShareService(writeDB, shareReadRepo, titleReadRepo)
	h := handler.NewShareHandler(shareSvc)

	r := chi.NewRouter()
	r.Get("/api/share/{token}", httputil.WrapHandler(h.GetPublicShare))
	r.Get("/api/titles/{id}/share", httputil.WrapHandler(h.GetTitleShare))
	r.Post("/api/titles/{id}/share", httputil.WrapHandler(h.CreateTitleShare))
	r.Delete("/api/titles/{id}/share", httputil.WrapHandler(h.RevokeTitleShare))
	r.Get("/api/admin/shares", httputil.WrapHandler(h.ListAdminShares))
	r.Delete("/api/admin/shares/{id}", httputil.WrapHandler(h.RevokeAdminShare))

	return writeDB, h, shareSvc, r
}

func insertShareTestTitle(t *testing.T, db *sql.DB) int64 {
	t.Helper()
	var titleID int64
	err := database.WithTxContext(context.Background(), db, func(tx *sql.Tx) error {
		res, err := tx.Exec(`
			INSERT INTO titles (
				type, is_anime, year, cover_url, imdb_id, tmdb_id,
				my_rating, status, match_status, original_title, overview, runtime,
				tmdb_rating, accent_hex, radarr_id, sonarr_id, personal_notes
			) VALUES (
				'movie', 0, 2024, '/covers/dune2.jpg', 'tt15239678', 693134,
				9, 'completed', 'confirmed', 'Dune: Part Two', 'Paul Atreides unites with Chani and the Fremen.', 166,
				8.3, '#c88a3b', 42, 99, 'SUPER_SECRET_PERSONAL_NOTE'
			)
		`)
		if err != nil {
			return err
		}
		titleID, err = res.LastInsertId()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO title_names (title_id, name, language, is_primary) VALUES (?, 'Dune : Deuxième Partie', 'fr', 1)`, titleID); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO title_genres (title_id, genre) VALUES (?, 'Science-Fiction'), (?, 'Adventure')`, titleID, titleID); err != nil {
			return err
		}
		return nil
	})
	require.NoError(t, err)
	return titleID
}

func TestShareHandler_LifecycleAndSanitization(t *testing.T) {
	db, _, shareSvc, r := setupShareTest(t)
	titleID := insertShareTestTitle(t, db)
	idStr := strconv.FormatInt(titleID, 10)

	// Boundary: GET /api/titles/{id}/share returns 204 when none exists
	{
		req := httptest.NewRequest(http.MethodGet, "/api/titles/"+idStr+"/share", nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusNoContent, rr.Code)
	}

	// Nominal: Create share
	var shareResp model.CreateTitleShareResponse
	{
		req := httptest.NewRequest(http.MethodPost, "/api/titles/"+idStr+"/share", nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		require.Equal(t, http.StatusOK, rr.Code)
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &shareResp))
		require.NotNil(t, shareResp.Share)
		assert.Equal(t, titleID, shareResp.Share.TitleID)
		assert.NotEmpty(t, shareResp.Share.TokenPrefix)
		assert.Contains(t, shareResp.ShareURL, "/s/")
	}

	// Idempotency: Second POST returns the exact same active share URL
	{
		req := httptest.NewRequest(http.MethodPost, "/api/titles/"+idStr+"/share", nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		require.Equal(t, http.StatusOK, rr.Code)
		var second model.CreateTitleShareResponse
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &second))
		assert.Equal(t, shareResp.ShareURL, second.ShareURL)
		assert.Equal(t, shareResp.Share.ID, second.Share.ID)
	}

	token := shareResp.ShareURL[len("/s/"):]

	// Nominal + Security Sanitization: GET /api/share/{token}
	{
		req := httptest.NewRequest(http.MethodGet, "/api/share/"+token, nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		require.Equal(t, http.StatusOK, rr.Code)
		assert.Equal(t, "public, max-age=60", rr.Header().Get("Cache-Control"))

		rawBody := rr.Body.String()
		assert.NotContains(t, rawBody, "personal_notes")
		assert.NotContains(t, rawBody, "SUPER_SECRET_PERSONAL_NOTE")
		assert.NotContains(t, rawBody, "radarr_id")
		assert.NotContains(t, rawBody, "sonarr_id")
		assert.NotContains(t, rawBody, "downloaded_at")
		assert.NotContains(t, rawBody, "watch_events")
		assert.NotContains(t, rawBody, "external_source_id")
		assert.NotContains(t, rawBody, `"status"`)

		var dto model.PublicSharedTitle
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &dto))
		assert.Equal(t, "Dune : Deuxième Partie", dto.Title)
		assert.Equal(t, 2024, dto.Year)
		require.NotNil(t, dto.MyRating)
		assert.Equal(t, 9, *dto.MyRating)
		assert.Equal(t, []string{"Adventure", "Science-Fiction"}, dto.Genres)
	}

	// Nominal: Admin list includes active share
	{
		req := httptest.NewRequest(http.MethodGet, "/api/admin/shares", nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		require.Equal(t, http.StatusOK, rr.Code)
		var list []*model.TitleShareWithTitle
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &list))
		require.Len(t, list, 1)
		assert.Equal(t, "Dune : Deuxième Partie", list[0].TitleName)
		assert.Equal(t, shareResp.ShareURL, list[0].ShareURL)
	}

	// Nominal: SPA OpenGraph injection on /s/{token}
	{
		mockFS := fstest.MapFS{
			"frontend/dist/index.html": &fstest.MapFile{
				Data: []byte(`<!DOCTYPE html><html><head><title>Trackarr</title></head><body><div id="app"></div></body></html>`),
			},
		}
		spa := handler.SPAHandlerWithShare(mockFS, shareSvc)
		req := httptest.NewRequest(http.MethodGet, "https://example.com/s/"+token, nil)
		req.Host = "example.com"
		req.Header.Set("X-Forwarded-Proto", "https")
		rr := httptest.NewRecorder()
		spa.ServeHTTP(rr, req)
		require.Equal(t, http.StatusOK, rr.Code)
		htmlBody := rr.Body.String()
		assert.Contains(t, htmlBody, `<title>Dune : Deuxième Partie (2024) — ★ 9/10 — Trackarr</title>`)
		assert.Contains(t, htmlBody, `<meta property="og:title" content="Dune : Deuxième Partie (2024) — ★ 9/10" />`)
		assert.Contains(t, htmlBody, `<meta property="og:image" content="https://example.com/covers/dune2.jpg" />`)
		assert.Contains(t, htmlBody, `<meta property="og:type" content="video.movie" />`)
	}

	// Error / Revocation: DELETE /api/admin/shares/{id} revokes and subsequent GET returns 404
	{
		shareIDStr := strconv.FormatInt(shareResp.Share.ID, 10)
		req := httptest.NewRequest(http.MethodDelete, "/api/admin/shares/"+shareIDStr, nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusNoContent, rr.Code)

		// Public GET now returns 404
		pubReq := httptest.NewRequest(http.MethodGet, "/api/share/"+token, nil)
		pubRR := httptest.NewRecorder()
		r.ServeHTTP(pubRR, pubReq)
		assert.Equal(t, http.StatusNotFound, pubRR.Code)

		// Admin list is now empty
		listReq := httptest.NewRequest(http.MethodGet, "/api/admin/shares", nil)
		listRR := httptest.NewRecorder()
		r.ServeHTTP(listRR, listReq)
		require.Equal(t, http.StatusOK, listRR.Code)
		var list []*model.TitleShareWithTitle
		require.NoError(t, json.Unmarshal(listRR.Body.Bytes(), &list))
		assert.Empty(t, list)
	}

	// Error: Revoking non-existent share returns 404
	{
		req := httptest.NewRequest(http.MethodDelete, "/api/admin/shares/99999", nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusNotFound, rr.Code)
	}

	// Error: Creating share for non-existent title returns 404
	{
		req := httptest.NewRequest(http.MethodPost, "/api/titles/99999/share", nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusNotFound, rr.Code)
	}
}
