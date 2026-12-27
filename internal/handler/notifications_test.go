package handler_test

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Soviann/trackarr/internal/config"
	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/handler"
	"github.com/Soviann/trackarr/internal/handler/httputil"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/router"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testNotifJWTSecret = "test-notif-jwt-secret-0123456789abcdef"

func signNotifTestJWT(t *testing.T, secret string, exp time.Time) string {
	t.Helper()
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub": "admin",
		"exp": jwt.NewNumericDate(exp),
	})
	signed, err := token.SignedString([]byte(secret))
	require.NoError(t, err)
	return signed
}

func seedNotificationLog(t *testing.T, db *sql.DB, entry *model.NotificationLog) int64 {
	t.Helper()
	var id int64
	err := database.WithTxContext(context.Background(), db, func(tx *sql.Tx) error {
		var createErr error
		id, createErr = repository.NewNotificationLogWriter(tx).Create(context.Background(), entry)
		return createErr
	})
	require.NoError(t, err)
	return id
}

func setupNotificationRouter(t *testing.T) (*sql.DB, *service.EventBroker, http.Handler, *http.Cookie) {
	t.Helper()
	db := testutil.NewTestDB(t)
	t.Cleanup(func() { database.SetInvalidator(nil) })

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	broker := service.NewEventBroker()
	t.Cleanup(broker.Close)

	cfg := &config.Config{JWTSecret: testNotifJWTSecret}
	mux := router.NewWithDeps(ctx, cfg, db, db, embed.FS{}, nil, nil, nil, nil, nil, nil, broker)
	cookie := &http.Cookie{Name: "token", Value: signNotifTestJWT(t, testNotifJWTSecret, time.Now().Add(time.Hour))}
	return db, broker, mux, cookie
}

func TestNotificationsRouter_AuthRequired(t *testing.T) {
	db, _, mux, _ := setupNotificationRouter(t)

	apiKeySvc := service.NewAPIKeyService(db, repository.NewAPIKeyRepository(db))
	_, rawToken, err := apiKeySvc.CreateKey(context.Background(), "All Scopes Key", []string{
		model.ScopeLibraryRead,
		model.ScopeLibraryWrite,
		model.ScopeLibraryDelete,
		model.ScopeArrRead,
		model.ScopeArrWrite,
	})
	require.NoError(t, err)

	endpoints := []struct {
		method string
		path   string
	}{
		{method: http.MethodGet, path: "/api/notifications"},
		{method: http.MethodPost, path: "/api/notifications/1/read"},
		{method: http.MethodPost, path: "/api/notifications/read-all"},
	}

	authCases := []struct {
		name  string
		setup func(*http.Request)
	}{
		{name: "unauthenticated", setup: func(*http.Request) {}},
		{name: "api key bearer", setup: func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+rawToken) }},
		{name: "api key header", setup: func(r *http.Request) { r.Header.Set("X-Api-Key", rawToken) }},
		{name: "expired jwt", setup: func(r *http.Request) {
			r.AddCookie(&http.Cookie{Name: "token", Value: signNotifTestJWT(t, testNotifJWTSecret, time.Now().Add(-time.Hour))})
		}},
		{name: "wrong secret jwt", setup: func(r *http.Request) {
			r.AddCookie(&http.Cookie{Name: "token", Value: signNotifTestJWT(t, "wrong-secret-0123456789abcdef0123456789", time.Now().Add(time.Hour))})
		}},
	}

	for _, ep := range endpoints {
		for _, tc := range authCases {
			t.Run(ep.method+" "+ep.path+"/"+tc.name, func(t *testing.T) {
				req := httptest.NewRequest(ep.method, ep.path, nil)
				tc.setup(req)
				rr := httptest.NewRecorder()
				mux.ServeHTTP(rr, req)
				assert.Equal(t, http.StatusUnauthorized, rr.Code)
			})
		}
	}
}

func TestNotificationsHandler_ListAndLimitClamping(t *testing.T) {
	t.Run("empty database returns non-null items array and zero unread_count", func(t *testing.T) {
		_, _, mux, cookie := setupNotificationRouter(t)

		req := httptest.NewRequest(http.MethodGet, "/api/notifications", nil)
		req.AddCookie(cookie)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)

		require.Equal(t, http.StatusOK, rr.Code)
		assert.JSONEq(t, `{"items":[],"unread_count":0}`, rr.Body.String())
	})

	t.Run("returns newest first, unread count, and clamps limit", func(t *testing.T) {
		db, _, mux, cookie := setupNotificationRouter(t)
		base := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
		readAt := base.Add(2 * time.Hour)

		// Seed 105 entries; table auto-prunes to the 100 newest rows.
		for i := 1; i <= 105; i++ {
			entry := &model.NotificationLog{
				Event:     "media_downloaded",
				Title:     fmt.Sprintf("Alert %d", i),
				Body:      fmt.Sprintf("Body %d", i),
				URL:       fmt.Sprintf("/title/%d", i),
				Status:    model.NotificationStatusSent,
				CreatedAt: base.Add(time.Duration(i) * time.Second),
			}
			if i%2 == 0 {
				entry.ReadAt = &readAt
			}
			seedNotificationLog(t, db, entry)
		}

		// Retained IDs are 6..105 (100 rows total: 50 even read, 50 odd unread).
		cases := []struct {
			name      string
			query     string
			wantCount int
			wantFirst string
		}{
			{name: "default limit 50", query: "", wantCount: 50, wantFirst: "Alert 105"},
			{name: "explicit limit 1", query: "?limit=1", wantCount: 1, wantFirst: "Alert 105"},
			{name: "explicit limit 5", query: "?limit=5", wantCount: 5, wantFirst: "Alert 105"},
			{name: "zero falls back to 50", query: "?limit=0", wantCount: 50, wantFirst: "Alert 105"},
			{name: "negative falls back to 50", query: "?limit=-10", wantCount: 50, wantFirst: "Alert 105"},
			{name: "invalid falls back to 50", query: "?limit=abc", wantCount: 50, wantFirst: "Alert 105"},
			{name: "over max clamps to 100", query: "?limit=250", wantCount: 100, wantFirst: "Alert 105"},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodGet, "/api/notifications"+tc.query, nil)
				req.AddCookie(cookie)
				rr := httptest.NewRecorder()
				mux.ServeHTTP(rr, req)

				require.Equal(t, http.StatusOK, rr.Code)
				var resp struct {
					Items       []model.NotificationLog `json:"items"`
					UnreadCount int                     `json:"unread_count"`
				}
				require.NoError(t, json.NewDecoder(rr.Body).Decode(&resp))
				assert.Len(t, resp.Items, tc.wantCount)
				assert.Equal(t, 50, resp.UnreadCount)
				assert.Equal(t, tc.wantFirst, resp.Items[0].Title)
			})
		}
	})
}

func TestNotificationsHandler_MarkReadAndMarkAllRead(t *testing.T) {
	t.Run("mark single read is idempotent and publishes SSE only when changed", func(t *testing.T) {
		db, broker, mux, cookie := setupNotificationRouter(t)
		events, unsub := broker.Subscribe()
		defer unsub()

		id1 := seedNotificationLog(t, db, &model.NotificationLog{
			Event:  "media_downloaded",
			Title:  "First",
			Body:   "Body 1",
			Status: model.NotificationStatusSent,
		})
		seedNotificationLog(t, db, &model.NotificationLog{
			Event:  "media_downloaded",
			Title:  "Second",
			Body:   "Body 2",
			Status: model.NotificationStatusSent,
		})

		// First mark read changes state and publishes notification.read.
		req1 := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/notifications/%d/read", id1), nil)
		req1.AddCookie(cookie)
		rr1 := httptest.NewRecorder()
		mux.ServeHTTP(rr1, req1)

		require.Equal(t, http.StatusOK, rr1.Code)
		assert.JSONEq(t, `{"unread_count":1}`, rr1.Body.String())

		select {
		case evt := <-events:
			assert.Equal(t, "notification.read", evt.Type)
			assert.JSONEq(t, fmt.Sprintf(`{"id":%d,"unread_count":1}`, id1), string(evt.Payload))
		case <-time.After(time.Second):
			t.Fatal("expected notification.read SSE event")
		}

		// Second call is idempotent and emits no duplicate SSE event.
		req2 := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/notifications/%d/read", id1), nil)
		req2.AddCookie(cookie)
		rr2 := httptest.NewRecorder()
		mux.ServeHTTP(rr2, req2)

		require.Equal(t, http.StatusOK, rr2.Code)
		assert.JSONEq(t, `{"unread_count":1}`, rr2.Body.String())

		select {
		case evt := <-events:
			t.Fatalf("unexpected duplicate SSE event: %+v", evt)
		case <-time.After(50 * time.Millisecond):
		}
	})

	t.Run("mark single read rejects invalid IDs with 400 and unknown ID with 404", func(t *testing.T) {
		_, _, mux, cookie := setupNotificationRouter(t)

		for _, badID := range []string{"abc", "0", "-5"} {
			req := httptest.NewRequest(http.MethodPost, "/api/notifications/"+badID+"/read", nil)
			req.AddCookie(cookie)
			rr := httptest.NewRecorder()
			mux.ServeHTTP(rr, req)
			assert.Equal(t, http.StatusBadRequest, rr.Code, "id=%s", badID)
		}

		reqNotFound := httptest.NewRequest(http.MethodPost, "/api/notifications/99999/read", nil)
		reqNotFound.AddCookie(cookie)
		rrNotFound := httptest.NewRecorder()
		mux.ServeHTTP(rrNotFound, reqNotFound)
		assert.Equal(t, http.StatusNotFound, rrNotFound.Code)
	})

	t.Run("read-all route resolves before {id}/read, clears unread, and publishes SSE", func(t *testing.T) {
		db, broker, mux, cookie := setupNotificationRouter(t)
		events, unsub := broker.Subscribe()
		defer unsub()

		seedNotificationLog(t, db, &model.NotificationLog{Event: "a", Title: "A", Body: "A", Status: model.NotificationStatusSent})
		seedNotificationLog(t, db, &model.NotificationLog{Event: "b", Title: "B", Body: "B", Status: model.NotificationStatusDeferred, Deferred: true})

		req := httptest.NewRequest(http.MethodPost, "/api/notifications/read-all", nil)
		req.AddCookie(cookie)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)

		require.Equal(t, http.StatusOK, rr.Code)
		assert.JSONEq(t, `{"unread_count":0}`, rr.Body.String())

		select {
		case evt := <-events:
			assert.Equal(t, "notification.read", evt.Type)
			assert.JSONEq(t, `{"all":true,"unread_count":0}`, string(evt.Payload))
		case <-time.After(time.Second):
			t.Fatal("expected notification.read SSE event for read-all")
		}

		unread, err := repository.NewNotificationLogRepository(db).CountUnread(context.Background())
		require.NoError(t, err)
		assert.Equal(t, 0, unread)
	})

	t.Run("nil databases return 500", func(t *testing.T) {
		h := handler.NewNotificationHandler(nil, nil, nil)
		r := chi.NewRouter()
		r.Get("/api/notifications", httputil.WrapHandler(h.List))
		r.Post("/api/notifications/read-all", httputil.WrapHandler(h.MarkAllRead))
		r.Post("/api/notifications/{id}/read", httputil.WrapHandler(h.MarkRead))

		for _, tc := range []struct {
			method string
			path   string
		}{
			{method: http.MethodGet, path: "/api/notifications"},
			{method: http.MethodPost, path: "/api/notifications/read-all"},
			{method: http.MethodPost, path: "/api/notifications/1/read"},
		} {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			rr := httptest.NewRecorder()
			r.ServeHTTP(rr, req)
			assert.Equal(t, http.StatusInternalServerError, rr.Code, tc.method+" "+tc.path)
		}
	})
}
