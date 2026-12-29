package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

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

type fakeAniListDetailsClient struct {
	detailsByID map[int64]*matching.AniListDetails
	errByID     map[int64]error
	calls       []int64
}

func (f *fakeAniListDetailsClient) GetAnimeDetails(_ context.Context, anilistID int64) (*matching.AniListDetails, error) {
	f.calls = append(f.calls, anilistID)
	if f.errByID != nil {
		if err, ok := f.errByID[anilistID]; ok {
			return nil, err
		}
	}
	if f.detailsByID != nil {
		if d, ok := f.detailsByID[anilistID]; ok {
			return d, nil
		}
	}
	return nil, nil
}

// withTitleAndSeasonParam attaches titleID and seasonID as chi URL params.
func withTitleAndSeasonParam(r *http.Request, titleID, seasonID int64) *http.Request {
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("titleID", strconv.FormatInt(titleID, 10))
	rctx.URLParams.Add("seasonID", strconv.FormatInt(seasonID, 10))
	return r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
}

// withRawTitleAndSeasonParam attaches raw string titleID and seasonID chi URL params.
func withRawTitleAndSeasonParam(r *http.Request, titleID, seasonID string) *http.Request {
	rctx := chi.NewRouteContext()
	if titleID != "" {
		rctx.URLParams.Add("titleID", titleID)
	}
	if seasonID != "" {
		rctx.URLParams.Add("seasonID", seasonID)
	}
	return r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
}

// withSeasonParam attaches seasonID as a chi URL param to the request.
func withSeasonParam(r *http.Request, seasonID int64) *http.Request {
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("seasonID", strconv.FormatInt(seasonID, 10))
	return r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
}

// withSeasonAndExternalParam attaches both seasonID and externalID chi URL params.
func withSeasonAndExternalParam(r *http.Request, seasonID int64, externalID string) *http.Request {
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("seasonID", strconv.FormatInt(seasonID, 10))
	rctx.URLParams.Add("externalID", externalID)
	return r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
}

// --- AddAniListID ---

func TestAddAniListID_PersistsAndEnqueues(t *testing.T) {
	db := testutil.NewTestDB(t)
	h := handler.NewSeasonExternalHandler(db)

	titleID := testutil.InsertTitle(t, db, "Jujutsu Kaisen", true)
	seasonID := testutil.InsertSeason(t, db, titleID, 1)

	body, _ := json.Marshal(map[string]string{"anilist_id": "145064"})
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
	req = withTitleAndSeasonParam(req, titleID, seasonID)
	rr := httptest.NewRecorder()

	err := h.AddAniListID(rr, req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusNoContent, rr.Code)

	parts, err := repository.NewSeasonExternalIDRepository(db).ListParts(context.Background(), seasonID, repository.ProviderAniList)
	require.NoError(t, err)
	require.Len(t, parts, 1)
	assert.Equal(t, "145064", parts[0].ExternalID)

	tasks, err := repository.NewTaskRepository(db).ListPending()
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	assert.Equal(t, model.TaskTypeAniListPushSeason, tasks[0].TaskType)

	var p service.AniListPushSeasonPayload
	require.NoError(t, json.Unmarshal([]byte(tasks[0].Payload), &p))
	assert.Equal(t, seasonID, p.SeasonID)
}

func TestAddAniListID_URLFormat_ExtractsIDAndSetsIsAnime(t *testing.T) {
	db := testutil.NewTestDB(t)
	h := handler.NewSeasonExternalHandler(db)

	titleID := testutil.InsertTitle(t, db, "Texhnolyze", false)
	seasonID := testutil.InsertSeason(t, db, titleID, 1)

	body, _ := json.Marshal(map[string]string{"anilist_id": "https://anilist.co/anime/26/Texhnolyze/"})
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
	req = withTitleAndSeasonParam(req, titleID, seasonID)
	rr := httptest.NewRecorder()

	err := h.AddAniListID(rr, req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusNoContent, rr.Code)

	parts, err := repository.NewSeasonExternalIDRepository(db).ListParts(context.Background(), seasonID, repository.ProviderAniList)
	require.NoError(t, err)
	require.Len(t, parts, 1)
	assert.Equal(t, "26", parts[0].ExternalID)

	title, err := repository.NewTitleRepository(db).GetByID(titleID)
	require.NoError(t, err)
	assert.True(t, title.IsAnime)
}

func TestAddAniListID_Idempotent(t *testing.T) {
	db := testutil.NewTestDB(t)
	h := handler.NewSeasonExternalHandler(db)

	titleID := testutil.InsertTitle(t, db, "Jujutsu Kaisen", true)
	seasonID := testutil.InsertSeason(t, db, titleID, 1)

	for range 2 {
		body, _ := json.Marshal(map[string]string{"anilist_id": "145064"})
		req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
		req = withTitleAndSeasonParam(req, titleID, seasonID)
		rr := httptest.NewRecorder()
		require.NoError(t, h.AddAniListID(rr, req))
		assert.Equal(t, http.StatusNoContent, rr.Code)
	}

	parts, err := repository.NewSeasonExternalIDRepository(db).ListParts(context.Background(), seasonID, repository.ProviderAniList)
	require.NoError(t, err)
	assert.Len(t, parts, 1)
}

func TestAddAniListID_RejectsEmpty(t *testing.T) {
	db := testutil.NewTestDB(t)
	h := handler.NewSeasonExternalHandler(db)

	titleID := testutil.InsertTitle(t, db, "Jujutsu Kaisen", true)
	seasonID := testutil.InsertSeason(t, db, titleID, 1)

	body, _ := json.Marshal(map[string]string{"anilist_id": ""})
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
	req = withTitleAndSeasonParam(req, titleID, seasonID)
	rr := httptest.NewRecorder()

	err := h.AddAniListID(rr, req)
	require.Error(t, err)

	var apiErr *httputil.APIError
	assert.True(t, errors.As(err, &apiErr))
	assert.Equal(t, http.StatusBadRequest, apiErr.Status)
}

func TestAddAniListID_SeasonZero_CreatesSeason1AndMaps(t *testing.T) {
	db := testutil.NewTestDB(t)
	h := handler.NewSeasonExternalHandler(db)

	titleID := testutil.InsertTitle(t, db, "SSS-Class Revival Hunter", false)
	// Note: No season exists yet!

	body, _ := json.Marshal(map[string]string{"anilist_id": "216624"})
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
	req = withTitleAndSeasonParam(req, titleID, 0)
	rr := httptest.NewRecorder()

	err := h.AddAniListID(rr, req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusNoContent, rr.Code)

	title, err := repository.NewTitleRepository(db).GetByID(titleID)
	require.NoError(t, err)
	require.Len(t, title.Seasons, 1, "Season 1 should be created automatically")
	assert.Equal(t, 1, title.Seasons[0].SeasonNumber)
	assert.True(t, title.IsAnime)
	require.NotNil(t, title.AniListID)
	assert.Equal(t, int64(216624), *title.AniListID)

	parts, err := repository.NewSeasonExternalIDRepository(db).ListParts(context.Background(), title.Seasons[0].ID, repository.ProviderAniList)
	require.NoError(t, err)
	require.Len(t, parts, 1)
	assert.Equal(t, "216624", parts[0].ExternalID)
}

func TestAddAniListID_SeasonZero_AllowsEmptySeasonIDsSlice(t *testing.T) {
	db := testutil.NewTestDB(t)
	h := handler.NewSeasonExternalHandler(db)

	titleID := testutil.InsertTitle(t, db, "Solo Leveling", false)

	body, _ := json.Marshal(map[string]any{"anilist_id": "151807", "season_ids": []int64{}})
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
	req = withTitleAndSeasonParam(req, titleID, 0)
	rr := httptest.NewRecorder()

	require.NoError(t, h.AddAniListID(rr, req))
	assert.Equal(t, http.StatusNoContent, rr.Code)

	title, err := repository.NewTitleRepository(db).GetByID(titleID)
	require.NoError(t, err)
	require.Len(t, title.Seasons, 1)
	parts, err := repository.NewSeasonExternalIDRepository(db).ListParts(context.Background(), title.Seasons[0].ID, repository.ProviderAniList)
	require.NoError(t, err)
	require.Len(t, parts, 1)
	assert.Equal(t, "151807", parts[0].ExternalID)
}

func TestAddAniListID_BatchSeasonIDs_DeduplicatesAndEnqueuesOnce(t *testing.T) {
	db := testutil.NewTestDB(t)
	h := handler.NewSeasonExternalHandler(db)

	titleID := testutil.InsertTitle(t, db, "Bleach", false)
	s1 := testutil.UpsertSeason(t, db, titleID, 1, 20).ID
	s2 := testutil.UpsertSeason(t, db, titleID, 2, 21).ID
	s3 := testutil.UpsertSeason(t, db, titleID, 3, 22).ID

	body, _ := json.Marshal(map[string]any{
		"anilist_id": "00269",
		"season_ids": []int64{s1, s2, s2, s3, s1},
	})
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
	req = withTitleAndSeasonParam(req, titleID, s1)
	rr := httptest.NewRecorder()

	require.NoError(t, h.AddAniListID(rr, req))
	assert.Equal(t, http.StatusNoContent, rr.Code)

	partsBySeason, err := repository.NewSeasonExternalIDRepository(db).ListPartsForTitle(context.Background(), titleID, repository.ProviderAniList)
	require.NoError(t, err)
	for _, sid := range []int64{s1, s2, s3} {
		require.Len(t, partsBySeason[sid], 1, "season %d should be linked", sid)
		assert.Equal(t, "269", partsBySeason[sid][0].ExternalID)
	}

	title, err := repository.NewTitleRepository(db).GetByID(titleID)
	require.NoError(t, err)
	assert.True(t, title.IsAnime)
	require.NotNil(t, title.AniListID)
	assert.Equal(t, int64(269), *title.AniListID)

	tasks, err := repository.NewTaskRepository(db).ListPending()
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	assert.Equal(t, model.TaskTypeAniListPushSeason, tasks[0].TaskType)
	var p service.AniListPushSeasonPayload
	require.NoError(t, json.Unmarshal([]byte(tasks[0].Payload), &p))
	assert.Equal(t, s1, p.SeasonID)
}

func TestAddAniListID_BatchSeasonIDs_AllowsMax100Entries(t *testing.T) {
	db := testutil.NewTestDB(t)
	h := handler.NewSeasonExternalHandler(db)

	titleID := testutil.InsertTitle(t, db, "Long Anime", true)
	s1 := testutil.UpsertSeason(t, db, titleID, 1, 12).ID
	ids := make([]int64, 100)
	for i := range ids {
		ids[i] = s1
	}

	body, _ := json.Marshal(map[string]any{"anilist_id": "269", "season_ids": ids})
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
	req = withTitleAndSeasonParam(req, titleID, s1)
	rr := httptest.NewRecorder()

	require.NoError(t, h.AddAniListID(rr, req))
	assert.Equal(t, http.StatusNoContent, rr.Code)
}

func TestAddAniListID_RejectsForeignAndInvalidInputs(t *testing.T) {
	make101 := func(id int64) []int64 {
		out := make([]int64, 101)
		for i := range out {
			out[i] = id
		}
		return out
	}

	t.Run("validation and ownership matrix", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		h := handler.NewSeasonExternalHandler(db)

		titleA := testutil.InsertTitle(t, db, "Title A", false)
		sA1 := testutil.UpsertSeason(t, db, titleA, 1, 12).ID
		sA2 := testutil.UpsertSeason(t, db, titleA, 2, 12).ID

		titleB := testutil.InsertTitle(t, db, "Title B", false)
		sB1 := testutil.UpsertSeason(t, db, titleB, 1, 12).ID

		oversizedJSON := `{"anilist_id":"269","pad":"` + strings.Repeat("x", 4100) + `"}`

		cases := []struct {
			name     string
			titleID  string
			seasonID string
			body     string
		}{
			{
				name:     "missing titleID",
				titleID:  "",
				seasonID: strconv.FormatInt(sA1, 10),
				body:     `{"anilist_id":"269"}`,
			},
			{
				name:     "zero titleID",
				titleID:  "0",
				seasonID: strconv.FormatInt(sA1, 10),
				body:     `{"anilist_id":"269"}`,
			},
			{
				name:     "negative titleID",
				titleID:  "-1",
				seasonID: strconv.FormatInt(sA1, 10),
				body:     `{"anilist_id":"269"}`,
			},
			{
				name:     "non-numeric titleID",
				titleID:  "abc",
				seasonID: strconv.FormatInt(sA1, 10),
				body:     `{"anilist_id":"269"}`,
			},
			{
				name:     "foreign primary seasonID",
				titleID:  strconv.FormatInt(titleA, 10),
				seasonID: strconv.FormatInt(sB1, 10),
				body:     `{"anilist_id":"269"}`,
			},
			{
				name:     "unknown primary seasonID",
				titleID:  strconv.FormatInt(titleA, 10),
				seasonID: "999999",
				body:     `{"anilist_id":"269"}`,
			},
			{
				name:     "foreign extra season_ids entry rolls back atomically",
				titleID:  strconv.FormatInt(titleA, 10),
				seasonID: strconv.FormatInt(sA1, 10),
				body:     `{"anilist_id":"269","season_ids":[` + strconv.FormatInt(sA2, 10) + `,` + strconv.FormatInt(sB1, 10) + `]}`,
			},
			{
				name:     "anilist_id zero",
				titleID:  strconv.FormatInt(titleA, 10),
				seasonID: strconv.FormatInt(sA1, 10),
				body:     `{"anilist_id":"0"}`,
			},
			{
				name:     "anilist_id negative",
				titleID:  strconv.FormatInt(titleA, 10),
				seasonID: strconv.FormatInt(sA1, 10),
				body:     `{"anilist_id":"-5"}`,
			},
			{
				name:     "anilist_id non-numeric",
				titleID:  strconv.FormatInt(titleA, 10),
				seasonID: strconv.FormatInt(sA1, 10),
				body:     `{"anilist_id":"notanid"}`,
			},
			{
				name:     "season_ids exceeding 100 entries",
				titleID:  strconv.FormatInt(titleA, 10),
				seasonID: strconv.FormatInt(sA1, 10),
				body: func() string {
					b, _ := json.Marshal(map[string]any{"anilist_id": "269", "season_ids": make101(sA1)})
					return string(b)
				}(),
			},
			{
				name:     "season_ids element zero",
				titleID:  strconv.FormatInt(titleA, 10),
				seasonID: strconv.FormatInt(sA1, 10),
				body:     `{"anilist_id":"269","season_ids":[0]}`,
			},
			{
				name:     "season_ids element negative",
				titleID:  strconv.FormatInt(titleA, 10),
				seasonID: strconv.FormatInt(sA1, 10),
				body:     `{"anilist_id":"269","season_ids":[-2]}`,
			},
			{
				name:     "non-empty season_ids when seasonID is 0",
				titleID:  strconv.FormatInt(titleA, 10),
				seasonID: "0",
				body:     `{"anilist_id":"269","season_ids":[` + strconv.FormatInt(sA1, 10) + `]}`,
			},
			{
				name:     "JSON body exceeding 4096 bytes",
				titleID:  strconv.FormatInt(titleA, 10),
				seasonID: strconv.FormatInt(sA1, 10),
				body:     oversizedJSON,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body))
				req = withRawTitleAndSeasonParam(req, tc.titleID, tc.seasonID)
				rr := httptest.NewRecorder()

				err := h.AddAniListID(rr, req)
				require.Error(t, err)
				var apiErr *httputil.APIError
				require.True(t, errors.As(err, &apiErr), "expected *httputil.APIError, got %T: %v", err, err)
				assert.Equal(t, http.StatusBadRequest, apiErr.Status)
			})
		}

		// Confirm zero rows were persisted and neither title was mutated.
		partsA, err := repository.NewSeasonExternalIDRepository(db).ListPartsForTitle(context.Background(), titleA, repository.ProviderAniList)
		require.NoError(t, err)
		assert.Empty(t, partsA)
		partsB, err := repository.NewSeasonExternalIDRepository(db).ListPartsForTitle(context.Background(), titleB, repository.ProviderAniList)
		require.NoError(t, err)
		assert.Empty(t, partsB)

		gotA, err := repository.NewTitleRepository(db).GetByID(titleA)
		require.NoError(t, err)
		assert.False(t, gotA.IsAnime)
		assert.Nil(t, gotA.AniListID)

		tasks, err := repository.NewTaskRepository(db).ListPending()
		require.NoError(t, err)
		assert.Empty(t, tasks)
	})
}

// --- SpanPreview ---

type decodedSpanPreview struct {
	ShouldSpan         bool   `json:"should_span"`
	AniListID          int64  `json:"anilist_id"`
	AniListEpisodes    int    `json:"anilist_episodes"`
	CumulativeEpisodes int    `json:"cumulative_episodes"`
	ExactMatch         bool   `json:"exact_match"`
	StoppedReason      string `json:"stopped_reason"`
	ProposedSeasons    []struct {
		ID            int64 `json:"id"`
		SeasonNumber  int   `json:"season_number"`
		TotalEpisodes int   `json:"total_episodes"`
		AlreadyLinked bool  `json:"already_linked"`
	} `json:"proposed_seasons"`
}

func TestSpanPreview_GuardsAndValidation(t *testing.T) {
	t.Run("nil AniList client returns 400", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		h := handler.NewSeasonExternalHandler(db)
		req := httptest.NewRequest(http.MethodGet, "/?anilist_id=269", nil)
		req = withTitleAndSeasonParam(req, 1, 1)
		rr := httptest.NewRecorder()

		err := h.SpanPreview(rr, req)
		require.Error(t, err)
		var apiErr *httputil.APIError
		require.True(t, errors.As(err, &apiErr))
		assert.Equal(t, http.StatusBadRequest, apiErr.Status)
		assert.Contains(t, apiErr.Message, "AniList client not configured")
	})

	t.Run("invalid params and foreign season return 400 without calling AniList", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		fake := &fakeAniListDetailsClient{}
		h := handler.NewSeasonExternalHandler(db)
		h.SetReadDB(db)
		h.SetAniListClient(fake)

		titleA := testutil.InsertTitle(t, db, "Title A", true)
		sA1 := testutil.UpsertSeason(t, db, titleA, 1, 20).ID
		titleB := testutil.InsertTitle(t, db, "Title B", true)
		sB1 := testutil.UpsertSeason(t, db, titleB, 1, 20).ID

		cases := []struct {
			name     string
			titleID  string
			seasonID string
			query    string
		}{
			{"missing titleID", "", strconv.FormatInt(sA1, 10), "anilist_id=269"},
			{"zero titleID", "0", strconv.FormatInt(sA1, 10), "anilist_id=269"},
			{"non-numeric seasonID", strconv.FormatInt(titleA, 10), "abc", "anilist_id=269"},
			{"missing anilist_id", strconv.FormatInt(titleA, 10), strconv.FormatInt(sA1, 10), ""},
			{"non-numeric anilist_id", strconv.FormatInt(titleA, 10), strconv.FormatInt(sA1, 10), "anilist_id=abc"},
			{"zero anilist_id", strconv.FormatInt(titleA, 10), strconv.FormatInt(sA1, 10), "anilist_id=0"},
			{"negative anilist_id", strconv.FormatInt(titleA, 10), strconv.FormatInt(sA1, 10), "anilist_id=-5"},
			{"URL format anilist_id", strconv.FormatInt(titleA, 10), strconv.FormatInt(sA1, 10), "anilist_id=https://anilist.co/anime/269"},
			{"foreign seasonID", strconv.FormatInt(titleA, 10), strconv.FormatInt(sB1, 10), "anilist_id=269"},
			{"unknown seasonID", strconv.FormatInt(titleA, 10), "999999", "anilist_id=269"},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				target := "/"
				if tc.query != "" {
					target += "?" + tc.query
				}
				req := httptest.NewRequest(http.MethodGet, target, nil)
				req = withRawTitleAndSeasonParam(req, tc.titleID, tc.seasonID)
				rr := httptest.NewRecorder()

				err := h.SpanPreview(rr, req)
				require.Error(t, err)
				var apiErr *httputil.APIError
				require.True(t, errors.As(err, &apiErr))
				assert.Equal(t, http.StatusBadRequest, apiErr.Status)
			})
		}
		assert.Empty(t, fake.calls)
	})

	t.Run("seasonID <= 0 returns empty preview without touching DB or AniList", func(t *testing.T) {
		closedWrite := testutil.NewTestDB(t)
		require.NoError(t, closedWrite.Close())
		closedRead := testutil.NewTestDB(t)
		require.NoError(t, closedRead.Close())

		fake := &fakeAniListDetailsClient{}
		h := handler.NewSeasonExternalHandler(closedWrite)
		h.SetReadDB(closedRead)
		h.SetAniListClient(fake)

		for _, sid := range []int64{0, -1} {
			req := httptest.NewRequest(http.MethodGet, "/?anilist_id=269", nil)
			req = withTitleAndSeasonParam(req, 1, sid)
			rr := httptest.NewRecorder()

			require.NoError(t, h.SpanPreview(rr, req))
			assert.Equal(t, http.StatusOK, rr.Code)

			var res decodedSpanPreview
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &res))
			assert.False(t, res.ShouldSpan)
			assert.False(t, res.ExactMatch)
			assert.NotNil(t, res.ProposedSeasons)
			assert.Empty(t, res.ProposedSeasons)
		}
		assert.Empty(t, fake.calls)
	})

	t.Run("uses configured readDB instead of writeDB", func(t *testing.T) {
		closedWrite := testutil.NewTestDB(t)
		require.NoError(t, closedWrite.Close())
		readDB := testutil.NewTestDB(t)

		titleID := testutil.InsertTitle(t, readDB, "Bleach", true)
		s1 := testutil.UpsertSeason(t, readDB, titleID, 1, 20).ID
		s2 := testutil.UpsertSeason(t, readDB, titleID, 2, 21).ID

		eps := 41
		fake := &fakeAniListDetailsClient{
			detailsByID: map[int64]*matching.AniListDetails{269: {ID: 269, Episodes: &eps}},
		}
		h := handler.NewSeasonExternalHandler(closedWrite)
		h.SetReadDB(readDB)
		h.SetAniListClient(fake)

		req := httptest.NewRequest(http.MethodGet, "/?anilist_id=269", nil)
		req = withTitleAndSeasonParam(req, titleID, s1)
		rr := httptest.NewRecorder()

		require.NoError(t, h.SpanPreview(rr, req))
		assert.Equal(t, http.StatusOK, rr.Code)
		var res decodedSpanPreview
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &res))
		assert.True(t, res.ShouldSpan)
		assert.True(t, res.ExactMatch)
		require.Len(t, res.ProposedSeasons, 2)
		assert.Equal(t, s1, res.ProposedSeasons[0].ID)
		assert.Equal(t, s2, res.ProposedSeasons[1].ID)
	})
}

func TestSpanPreview_EarlyExitsAndAniListErrors(t *testing.T) {
	t.Run("skips AniList call for S0 target, unsynced target, and fewer than 2 candidate seasons", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		fake := &fakeAniListDetailsClient{}
		h := handler.NewSeasonExternalHandler(db)
		h.SetReadDB(db)
		h.SetAniListClient(fake)

		titleID := testutil.InsertTitle(t, db, "Multi Test", true)
		s0 := testutil.UpsertSeason(t, db, titleID, 0, 5).ID
		s1 := testutil.UpsertSeason(t, db, titleID, 1, 0).ID
		s2 := testutil.UpsertSeason(t, db, titleID, 2, 12).ID

		for _, sid := range []int64{s0, s1, s2} {
			req := httptest.NewRequest(http.MethodGet, "/?anilist_id=269", nil)
			req = withTitleAndSeasonParam(req, titleID, sid)
			rr := httptest.NewRecorder()

			require.NoError(t, h.SpanPreview(rr, req))
			assert.Equal(t, http.StatusOK, rr.Code)
			var res decodedSpanPreview
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &res))
			assert.False(t, res.ShouldSpan)
			assert.NotNil(t, res.ProposedSeasons)
			assert.Empty(t, res.ProposedSeasons)
		}
		assert.Empty(t, fake.calls)
	})

	t.Run("returns empty preview when AniList episode count is nil, zero, or <= target season", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		titleID := testutil.InsertTitle(t, db, "Short Anime", true)
		s1 := testutil.UpsertSeason(t, db, titleID, 1, 20).ID
		testutil.UpsertSeason(t, db, titleID, 2, 20)

		zero := 0
		twenty := 20
		twelve := 12
		cases := []struct {
			name    string
			details *matching.AniListDetails
		}{
			{"nil details", nil},
			{"nil episodes", &matching.AniListDetails{ID: 100, Episodes: nil}},
			{"zero episodes", &matching.AniListDetails{ID: 100, Episodes: &zero}},
			{"equal to target", &matching.AniListDetails{ID: 100, Episodes: &twenty}},
			{"less than target", &matching.AniListDetails{ID: 100, Episodes: &twelve}},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				fake := &fakeAniListDetailsClient{
					detailsByID: map[int64]*matching.AniListDetails{100: tc.details},
				}
				h := handler.NewSeasonExternalHandler(db)
				h.SetReadDB(db)
				h.SetAniListClient(fake)

				req := httptest.NewRequest(http.MethodGet, "/?anilist_id=100", nil)
				req = withTitleAndSeasonParam(req, titleID, s1)
				rr := httptest.NewRecorder()

				require.NoError(t, h.SpanPreview(rr, req))
				assert.Equal(t, http.StatusOK, rr.Code)
				assert.Contains(t, rr.Body.String(), `"proposed_seasons":[]`)
				var res decodedSpanPreview
				require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &res))
				assert.False(t, res.ShouldSpan)
				assert.False(t, res.ExactMatch)
				assert.Equal(t, []int64{100}, fake.calls)
			})
		}
	})

	t.Run("returns 500 when AniList lookup fails", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		titleID := testutil.InsertTitle(t, db, "Err Anime", true)
		s1 := testutil.UpsertSeason(t, db, titleID, 1, 20).ID
		testutil.UpsertSeason(t, db, titleID, 2, 20)

		fake := &fakeAniListDetailsClient{
			errByID: map[int64]error{269: errors.New("upstream boom")},
		}
		h := handler.NewSeasonExternalHandler(db)
		h.SetReadDB(db)
		h.SetAniListClient(fake)

		req := httptest.NewRequest(http.MethodGet, "/?anilist_id=269", nil)
		req = withTitleAndSeasonParam(req, titleID, s1)
		rr := httptest.NewRecorder()

		err := h.SpanPreview(rr, req)
		require.Error(t, err)
		var apiErr *httputil.APIError
		require.True(t, errors.As(err, &apiErr))
		assert.Equal(t, http.StatusInternalServerError, apiErr.Status)
		assert.Equal(t, "AniList lookup failed", apiErr.Message)
	})
}

func TestSpanPreview_WalkBehavior(t *testing.T) {
	t.Run("skips S0 and reports exact match", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		titleID := testutil.InsertTitle(t, db, "Bleach", true)
		testutil.UpsertSeason(t, db, titleID, 0, 10)
		s1 := testutil.UpsertSeason(t, db, titleID, 1, 20).ID
		s2 := testutil.UpsertSeason(t, db, titleID, 2, 21).ID
		s3 := testutil.UpsertSeason(t, db, titleID, 3, 22).ID
		testutil.UpsertSeason(t, db, titleID, 4, 28)

		eps := 63
		h := handler.NewSeasonExternalHandler(db)
		h.SetReadDB(db)
		h.SetAniListClient(&fakeAniListDetailsClient{
			detailsByID: map[int64]*matching.AniListDetails{269: {ID: 269, Episodes: &eps}},
		})

		req := httptest.NewRequest(http.MethodGet, "/?anilist_id=269", nil)
		req = withTitleAndSeasonParam(req, titleID, s1)
		rr := httptest.NewRecorder()

		require.NoError(t, h.SpanPreview(rr, req))
		var res decodedSpanPreview
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &res))
		assert.True(t, res.ShouldSpan)
		assert.Equal(t, int64(269), res.AniListID)
		assert.Equal(t, 63, res.AniListEpisodes)
		assert.Equal(t, 63, res.CumulativeEpisodes)
		assert.True(t, res.ExactMatch)
		assert.Equal(t, "matched", res.StoppedReason)
		require.Len(t, res.ProposedSeasons, 3)
		assert.Equal(t, s1, res.ProposedSeasons[0].ID)
		assert.Equal(t, 1, res.ProposedSeasons[0].SeasonNumber)
		assert.Equal(t, s2, res.ProposedSeasons[1].ID)
		assert.Equal(t, s3, res.ProposedSeasons[2].ID)
	})

	t.Run("overshoot match reports exact_match false and end_of_seasons reports incomplete total", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		titleID := testutil.InsertTitle(t, db, "Long", true)
		s1 := testutil.UpsertSeason(t, db, titleID, 1, 20).ID
		s2 := testutil.UpsertSeason(t, db, titleID, 2, 25).ID

		epsOver := 40
		epsEnd := 366
		h := handler.NewSeasonExternalHandler(db)
		h.SetReadDB(db)
		h.SetAniListClient(&fakeAniListDetailsClient{
			detailsByID: map[int64]*matching.AniListDetails{
				101: {ID: 101, Episodes: &epsOver},
				102: {ID: 102, Episodes: &epsEnd},
			},
		})

		reqOver := httptest.NewRequest(http.MethodGet, "/?anilist_id=101", nil)
		reqOver = withTitleAndSeasonParam(reqOver, titleID, s1)
		rrOver := httptest.NewRecorder()
		require.NoError(t, h.SpanPreview(rrOver, reqOver))
		var resOver decodedSpanPreview
		require.NoError(t, json.Unmarshal(rrOver.Body.Bytes(), &resOver))
		assert.True(t, resOver.ShouldSpan)
		assert.Equal(t, 45, resOver.CumulativeEpisodes)
		assert.False(t, resOver.ExactMatch)
		assert.Equal(t, "matched", resOver.StoppedReason)
		require.Len(t, resOver.ProposedSeasons, 2)

		reqEnd := httptest.NewRequest(http.MethodGet, "/?anilist_id=102", nil)
		reqEnd = withTitleAndSeasonParam(reqEnd, titleID, s1)
		rrEnd := httptest.NewRecorder()
		require.NoError(t, h.SpanPreview(rrEnd, reqEnd))
		var resEnd decodedSpanPreview
		require.NoError(t, json.Unmarshal(rrEnd.Body.Bytes(), &resEnd))
		assert.True(t, resEnd.ShouldSpan)
		assert.Equal(t, 45, resEnd.CumulativeEpisodes)
		assert.False(t, resEnd.ExactMatch)
		assert.Equal(t, "end_of_seasons", resEnd.StoppedReason)
		require.Len(t, resEnd.ProposedSeasons, 2)
		assert.Equal(t, s2, resEnd.ProposedSeasons[1].ID)
	})

	t.Run("stops before different-ID mapped season (including mixed) while allowing remapping target season", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		titleID := testutil.InsertTitle(t, db, "Mapped", true)
		s1 := testutil.UpsertSeason(t, db, titleID, 1, 20).ID
		s2 := testutil.UpsertSeason(t, db, titleID, 2, 20).ID
		s3 := testutil.UpsertSeason(t, db, titleID, 3, 20).ID
		testutil.InsertSeasonExternalID(t, db, s1, repository.ProviderAniList, "999")
		testutil.InsertSeasonExternalID(t, db, s2, repository.ProviderAniList, "269")
		testutil.InsertSeasonExternalID(t, db, s2, repository.ProviderAniList, "888")
		testutil.InsertSeasonExternalID(t, db, s3, repository.ProviderAniList, "777")

		eps := 60
		h := handler.NewSeasonExternalHandler(db)
		h.SetReadDB(db)
		h.SetAniListClient(&fakeAniListDetailsClient{
			detailsByID: map[int64]*matching.AniListDetails{269: {ID: 269, Episodes: &eps}},
		})

		req := httptest.NewRequest(http.MethodGet, "/?anilist_id=269", nil)
		req = withTitleAndSeasonParam(req, titleID, s1)
		rr := httptest.NewRecorder()
		require.NoError(t, h.SpanPreview(rr, req))

		var res decodedSpanPreview
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &res))
		assert.False(t, res.ShouldSpan)
		assert.Equal(t, "already_mapped", res.StoppedReason)
		assert.Equal(t, 20, res.CumulativeEpisodes)
		assert.False(t, res.ExactMatch)
		require.Len(t, res.ProposedSeasons, 1)
		assert.Equal(t, s1, res.ProposedSeasons[0].ID)
		assert.False(t, res.ProposedSeasons[0].AlreadyLinked)

		// Remapping target s1 when s2 is unlinked still spans s1 + s2.
		titleID2 := testutil.InsertTitle(t, db, "RemapTarget", true)
		r1 := testutil.UpsertSeason(t, db, titleID2, 1, 20).ID
		r2 := testutil.UpsertSeason(t, db, titleID2, 2, 20).ID
		testutil.InsertSeasonExternalID(t, db, r1, repository.ProviderAniList, "555")
		eps40 := 40
		h.SetAniListClient(&fakeAniListDetailsClient{
			detailsByID: map[int64]*matching.AniListDetails{269: {ID: 269, Episodes: &eps40}},
		})
		req2 := httptest.NewRequest(http.MethodGet, "/?anilist_id=269", nil)
		req2 = withTitleAndSeasonParam(req2, titleID2, r1)
		rr2 := httptest.NewRecorder()
		require.NoError(t, h.SpanPreview(rr2, req2))
		var res2 decodedSpanPreview
		require.NoError(t, json.Unmarshal(rr2.Body.Bytes(), &res2))
		assert.True(t, res2.ShouldSpan)
		assert.True(t, res2.ExactMatch)
		assert.Equal(t, "matched", res2.StoppedReason)
		require.Len(t, res2.ProposedSeasons, 2)
		assert.Equal(t, r1, res2.ProposedSeasons[0].ID)
		assert.Equal(t, r2, res2.ProposedSeasons[1].ID)
	})

	t.Run("stops before empty placeholder season", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		titleID := testutil.InsertTitle(t, db, "Gap", true)
		s1 := testutil.UpsertSeason(t, db, titleID, 1, 20).ID
		testutil.UpsertSeason(t, db, titleID, 2, 0)
		testutil.UpsertSeason(t, db, titleID, 3, 20)

		eps := 60
		h := handler.NewSeasonExternalHandler(db)
		h.SetReadDB(db)
		h.SetAniListClient(&fakeAniListDetailsClient{
			detailsByID: map[int64]*matching.AniListDetails{269: {ID: 269, Episodes: &eps}},
		})

		req := httptest.NewRequest(http.MethodGet, "/?anilist_id=269", nil)
		req = withTitleAndSeasonParam(req, titleID, s1)
		rr := httptest.NewRecorder()
		require.NoError(t, h.SpanPreview(rr, req))

		var res decodedSpanPreview
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &res))
		assert.False(t, res.ShouldSpan)
		assert.Equal(t, "incomplete_seasons", res.StoppedReason)
		assert.Equal(t, 20, res.CumulativeEpisodes)
		assert.False(t, res.ExactMatch)
		require.Len(t, res.ProposedSeasons, 1)
		assert.Equal(t, s1, res.ProposedSeasons[0].ID)
	})

	t.Run("same-ID already linked seasons set already_linked and only trigger should_span when unlinked extra exists", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		titleID := testutil.InsertTitle(t, db, "AlreadyLinked", true)
		s1 := testutil.UpsertSeason(t, db, titleID, 1, 20).ID
		s2 := testutil.UpsertSeason(t, db, titleID, 2, 20).ID
		testutil.InsertSeasonExternalID(t, db, s2, repository.ProviderAniList, "269")

		eps40 := 40
		eps60 := 60
		h := handler.NewSeasonExternalHandler(db)
		h.SetReadDB(db)
		h.SetAniListClient(&fakeAniListDetailsClient{
			detailsByID: map[int64]*matching.AniListDetails{
				269: {ID: 269, Episodes: &eps40},
			},
		})

		req := httptest.NewRequest(http.MethodGet, "/?anilist_id=269", nil)
		req = withTitleAndSeasonParam(req, titleID, s1)
		rr := httptest.NewRecorder()
		require.NoError(t, h.SpanPreview(rr, req))

		var res decodedSpanPreview
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &res))
		assert.False(t, res.ShouldSpan)
		assert.Equal(t, 40, res.CumulativeEpisodes)
		assert.True(t, res.ExactMatch)
		assert.Equal(t, "matched", res.StoppedReason)
		require.Len(t, res.ProposedSeasons, 2)
		assert.False(t, res.ProposedSeasons[0].AlreadyLinked)
		assert.True(t, res.ProposedSeasons[1].AlreadyLinked)

		// Add an unlinked S3 -> should_span becomes true.
		s3 := testutil.UpsertSeason(t, db, titleID, 3, 20).ID
		h.SetAniListClient(&fakeAniListDetailsClient{
			detailsByID: map[int64]*matching.AniListDetails{
				269: {ID: 269, Episodes: &eps60},
			},
		})
		req2 := httptest.NewRequest(http.MethodGet, "/?anilist_id=269", nil)
		req2 = withTitleAndSeasonParam(req2, titleID, s1)
		rr2 := httptest.NewRecorder()
		require.NoError(t, h.SpanPreview(rr2, req2))

		var res2 decodedSpanPreview
		require.NoError(t, json.Unmarshal(rr2.Body.Bytes(), &res2))
		assert.True(t, res2.ShouldSpan)
		assert.Equal(t, 60, res2.CumulativeEpisodes)
		assert.True(t, res2.ExactMatch)
		assert.Equal(t, "matched", res2.StoppedReason)
		require.Len(t, res2.ProposedSeasons, 3)
		assert.False(t, res2.ProposedSeasons[0].AlreadyLinked)
		assert.True(t, res2.ProposedSeasons[1].AlreadyLinked)
		assert.False(t, res2.ProposedSeasons[2].AlreadyLinked)
		assert.Equal(t, s3, res2.ProposedSeasons[2].ID)
	})
}

// --- RemoveAniListID ---

func TestRemoveAniListID_RemovesOnlyTargetPart(t *testing.T) {
	db := testutil.NewTestDB(t)
	h := handler.NewSeasonExternalHandler(db)

	titleID := testutil.InsertTitle(t, db, "Jujutsu Kaisen", true)
	seasonID := testutil.InsertSeason(t, db, titleID, 1)
	testutil.InsertSeasonExternalID(t, db, seasonID, repository.ProviderAniList, "145064")
	testutil.InsertSeasonExternalID(t, db, seasonID, repository.ProviderAniList, "166240")

	req := httptest.NewRequest(http.MethodDelete, "/", nil)
	req = withSeasonAndExternalParam(req, seasonID, "145064")
	rr := httptest.NewRecorder()

	err := h.RemoveAniListID(rr, req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusNoContent, rr.Code)

	parts, err := repository.NewSeasonExternalIDRepository(db).ListParts(context.Background(), seasonID, repository.ProviderAniList)
	require.NoError(t, err)
	require.Len(t, parts, 1)
	assert.Equal(t, "166240", parts[0].ExternalID)
}

// --- ReorderAniList ---

func TestReorderAniList_SetsSortOrder(t *testing.T) {
	db := testutil.NewTestDB(t)
	h := handler.NewSeasonExternalHandler(db)

	titleID := testutil.InsertTitle(t, db, "Jujutsu Kaisen", true)
	seasonID := testutil.InsertSeason(t, db, titleID, 1)
	testutil.InsertSeasonExternalID(t, db, seasonID, repository.ProviderAniList, "100")
	testutil.InsertSeasonExternalID(t, db, seasonID, repository.ProviderAniList, "200")

	// Without explicit order, 100 < 200 alphabetically so 100 comes first.
	// Reorder to put 200 first.
	body, _ := json.Marshal(map[string][]string{"ordered_ids": {"200", "100"}})
	req := httptest.NewRequest(http.MethodPut, "/", bytes.NewReader(body))
	req = withSeasonParam(req, seasonID)
	rr := httptest.NewRecorder()

	err := h.ReorderAniList(rr, req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusNoContent, rr.Code)

	parts, err := repository.NewSeasonExternalIDRepository(db).ListParts(context.Background(), seasonID, repository.ProviderAniList)
	require.NoError(t, err)
	require.Len(t, parts, 2)
	assert.Equal(t, "200", parts[0].ExternalID)
	assert.Equal(t, "100", parts[1].ExternalID)
}

// --- AttachAniListToSeasonNumber ---

func withTitleParam(r *http.Request, titleID int64) *http.Request {
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("titleID", strconv.FormatInt(titleID, 10))
	return r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
}

func TestAttachAniListToSeasonNumber_CreatesAndLinksSeason(t *testing.T) {
	db := testutil.NewTestDB(t)
	h := handler.NewSeasonExternalHandler(db)

	titleID := testutil.InsertTitle(t, db, "Secret Saint", true)
	_, err := db.Exec(`UPDATE titles SET type = 'series', anilist_id = 1001 WHERE id = ?`, titleID)
	require.NoError(t, err)
	testutil.InsertSeason(t, db, titleID, 1)

	body, _ := json.Marshal(map[string]any{"anilist_id": "2002", "season_number": 2})
	req := withTitleParam(httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body)), titleID)
	rr := httptest.NewRecorder()

	err = h.AttachAniListToSeasonNumber(rr, req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, rr.Code)

	var resp struct {
		TitleID       int64 `json:"title_id"`
		SeasonID      int64 `json:"season_id"`
		SeasonNumber  int   `json:"season_number"`
		CreatedSeason bool  `json:"created_season"`
		AlreadyLinked bool  `json:"already_linked"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &resp))
	assert.Equal(t, titleID, resp.TitleID)
	assert.Equal(t, 2, resp.SeasonNumber)
	assert.True(t, resp.CreatedSeason)
	assert.False(t, resp.AlreadyLinked)

	parts, err := repository.NewSeasonExternalIDRepository(db).ListParts(context.Background(), resp.SeasonID, repository.ProviderAniList)
	require.NoError(t, err)
	require.Len(t, parts, 1)
	assert.Equal(t, "2002", parts[0].ExternalID)

	// Repeat call on the same title is idempotent.
	req2 := withTitleParam(httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body)), titleID)
	rr2 := httptest.NewRecorder()
	require.NoError(t, h.AttachAniListToSeasonNumber(rr2, req2))
	var resp2 struct {
		SeasonID      int64 `json:"season_id"`
		AlreadyLinked bool  `json:"already_linked"`
	}
	require.NoError(t, json.Unmarshal(rr2.Body.Bytes(), &resp2))
	assert.Equal(t, resp.SeasonID, resp2.SeasonID)
	assert.True(t, resp2.AlreadyLinked)
}

func TestAttachAniListToSeasonNumber_ExistingSeasonNoDuplicate(t *testing.T) {
	db := testutil.NewTestDB(t)
	h := handler.NewSeasonExternalHandler(db)

	titleID := testutil.InsertTitle(t, db, "Secret Saint", true)
	_, err := db.Exec(`UPDATE titles SET type = 'series', anilist_id = 1001 WHERE id = ?`, titleID)
	require.NoError(t, err)
	s2ID := testutil.InsertSeason(t, db, titleID, 2)

	body, _ := json.Marshal(map[string]any{"anilist_id": "2002", "season_number": 2})
	req := withTitleParam(httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body)), titleID)
	rr := httptest.NewRecorder()

	require.NoError(t, h.AttachAniListToSeasonNumber(rr, req))
	var resp struct {
		SeasonID      int64 `json:"season_id"`
		CreatedSeason bool  `json:"created_season"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &resp))
	assert.Equal(t, s2ID, resp.SeasonID)
	assert.False(t, resp.CreatedSeason)
}

func TestAttachAniListToSeasonNumber_RejectsUnsafeTargets(t *testing.T) {
	db := testutil.NewTestDB(t)
	h := handler.NewSeasonExternalHandler(db)

	movieID := testutil.InsertTitle(t, db, "Some Movie", true)
	_, err := db.Exec(`UPDATE titles SET type = 'movie' WHERE id = ?`, movieID)
	require.NoError(t, err)

	seriesID := testutil.InsertTitle(t, db, "Series A", true)
	_, err = db.Exec(`UPDATE titles SET type = 'series', anilist_id = 1001 WHERE id = ?`, seriesID)
	require.NoError(t, err)
	otherSeriesID := testutil.InsertTitle(t, db, "Series B", true)
	_, err = db.Exec(`UPDATE titles SET type = 'series', anilist_id = 3003 WHERE id = ?`, otherSeriesID)
	require.NoError(t, err)
	otherS2 := testutil.InsertSeason(t, db, otherSeriesID, 2)
	testutil.InsertSeasonExternalID(t, db, otherS2, repository.ProviderAniList, "4004")

	cases := []struct {
		name    string
		titleID int64
		body    map[string]any
		wantErr int
	}{
		{
			name:    "movie target rejected",
			titleID: movieID,
			body:    map[string]any{"anilist_id": "2002", "season_number": 2},
			wantErr: http.StatusBadRequest,
		},
		{
			name:    "invalid season_number 0",
			titleID: seriesID,
			body:    map[string]any{"anilist_id": "2002", "season_number": 0},
			wantErr: http.StatusBadRequest,
		},
		{
			name:    "conflicts with another title main anilist_id",
			titleID: seriesID,
			body:    map[string]any{"anilist_id": "3003", "season_number": 2},
			wantErr: http.StatusConflict,
		},
		{
			name:    "conflicts with another title season_external_ids",
			titleID: seriesID,
			body:    map[string]any{"anilist_id": "4004", "season_number": 2},
			wantErr: http.StatusConflict,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(tc.body)
			req := withTitleParam(httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(raw)), tc.titleID)
			rr := httptest.NewRecorder()
			err := h.AttachAniListToSeasonNumber(rr, req)
			var apiErr *httputil.APIError
			require.ErrorAs(t, err, &apiErr)
			assert.Equal(t, tc.wantErr, apiErr.Status)
		})
	}
}
