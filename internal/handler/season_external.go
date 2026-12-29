package handler

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/handler/httputil"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/service/matching"
	"github.com/go-chi/chi/v5"
)

type aniListDetailsClient interface {
	GetAnimeDetails(ctx context.Context, anilistID int64) (*matching.AniListDetails, error)
}

// SeasonExternalHandler manages external-ID mappings for individual seasons
// (currently AniList only). Supports adding parts (including multi-season
// spans), previewing spans, removing a specific part, and reordering parts.
type SeasonExternalHandler struct {
	writeDB *sql.DB
	readDB  *sql.DB
	anilist aniListDetailsClient
}

func NewSeasonExternalHandler(writeDB *sql.DB) *SeasonExternalHandler {
	return &SeasonExternalHandler{writeDB: writeDB}
}

func (h *SeasonExternalHandler) SetReadDB(db *sql.DB) {
	h.readDB = db
}

func (h *SeasonExternalHandler) SetAniListClient(client aniListDetailsClient) {
	h.anilist = client
}

func (h *SeasonExternalHandler) getReadDB() *sql.DB {
	if h.readDB != nil {
		return h.readDB
	}
	return h.writeDB
}

type spanPreviewSeasonDTO struct {
	ID            int64 `json:"id"`
	SeasonNumber  int   `json:"season_number"`
	TotalEpisodes int   `json:"total_episodes"`
	AlreadyLinked bool  `json:"already_linked"`
}

type spanPreviewResponse struct {
	ShouldSpan         bool                   `json:"should_span"`
	AniListID          int64                  `json:"anilist_id,omitempty"`
	AniListEpisodes    int                    `json:"anilist_episodes,omitempty"`
	CumulativeEpisodes int                    `json:"cumulative_episodes,omitempty"`
	ExactMatch         bool                   `json:"exact_match"`
	StoppedReason      string                 `json:"stopped_reason,omitempty"`
	ProposedSeasons    []spanPreviewSeasonDTO `json:"proposed_seasons"`
}

func emptySpanPreview() spanPreviewResponse {
	return spanPreviewResponse{
		ShouldSpan:      false,
		ExactMatch:      false,
		ProposedSeasons: []spanPreviewSeasonDTO{},
	}
}

// SpanPreview computes whether linking an AniList ID to seasonID can span
// consecutive non-S0 seasons of titleID.
// GET /api/titles/{titleID}/seasons/{seasonID}/anilist/span-preview?anilist_id={id}
func (h *SeasonExternalHandler) SpanPreview(w http.ResponseWriter, r *http.Request) error {
	if h.anilist == nil {
		return httputil.BadRequest("AniList client not configured")
	}

	titleID, err := httputil.ParseIDParam(r, "titleID")
	if err != nil || titleID <= 0 {
		return httputil.BadRequest("Invalid title ID")
	}
	seasonID, err := httputil.ParseIDParam(r, "seasonID")
	if err != nil {
		return httputil.BadRequest("Invalid season ID")
	}

	rawAniListID := r.URL.Query().Get("anilist_id")
	anilistID, err := strconv.ParseInt(rawAniListID, 10, 64)
	if err != nil || anilistID <= 0 {
		return httputil.BadRequest("invalid anilist_id")
	}

	if seasonID <= 0 {
		httputil.WriteJSON(w, http.StatusOK, emptySpanPreview())
		return nil
	}

	readDB := h.getReadDB()
	allSeasons, err := repository.NewSeasonRepository(readDB).ListWithProgressByTitleID(r.Context(), titleID)
	if err != nil {
		return httputil.InternalError("Internal error", err)
	}

	var targetSeason *repository.SeasonWithProgress
	for i := range allSeasons {
		if allSeasons[i].ID == seasonID {
			targetSeason = &allSeasons[i]
			break
		}
	}
	if targetSeason == nil {
		return httputil.BadRequest("Season does not belong to title")
	}

	if targetSeason.SeasonNumber <= 0 || targetSeason.TotalEpisodes <= 0 {
		httputil.WriteJSON(w, http.StatusOK, emptySpanPreview())
		return nil
	}

	candidates := make([]repository.SeasonWithProgress, 0, len(allSeasons))
	for _, s := range allSeasons {
		if s.SeasonNumber > 0 && s.SeasonNumber >= targetSeason.SeasonNumber {
			candidates = append(candidates, s)
		}
	}
	if len(candidates) < 2 {
		httputil.WriteJSON(w, http.StatusOK, emptySpanPreview())
		return nil
	}

	details, err := h.anilist.GetAnimeDetails(r.Context(), anilistID)
	if err != nil {
		return httputil.InternalError("AniList lookup failed", err)
	}
	if details == nil || details.Episodes == nil || *details.Episodes <= 0 || *details.Episodes <= targetSeason.TotalEpisodes {
		httputil.WriteJSON(w, http.StatusOK, emptySpanPreview())
		return nil
	}

	partsBySeason, err := repository.NewSeasonExternalIDRepository(readDB).ListPartsForTitle(r.Context(), titleID, repository.ProviderAniList)
	if err != nil {
		return httputil.InternalError("Internal error", err)
	}

	targetEps := *details.Episodes
	anilistIDStr := strconv.FormatInt(anilistID, 10)
	proposed := []spanPreviewSeasonDTO{}
	cumulative := 0
	hasUnlinkedExtra := false
	stoppedReason := "end_of_seasons"

	for _, s := range candidates {
		if s.ID != targetSeason.ID {
			if s.TotalEpisodes <= 0 {
				stoppedReason = "incomplete_seasons"
				break
			}
			hasOther := false
			for _, p := range partsBySeason[s.ID] {
				if p.ExternalID != anilistIDStr {
					hasOther = true
					break
				}
			}
			if hasOther {
				stoppedReason = "already_mapped"
				break
			}
		}

		alreadyLinked := false
		for _, p := range partsBySeason[s.ID] {
			if p.ExternalID == anilistIDStr {
				alreadyLinked = true
				break
			}
		}

		proposed = append(proposed, spanPreviewSeasonDTO{
			ID:            s.ID,
			SeasonNumber:  s.SeasonNumber,
			TotalEpisodes: s.TotalEpisodes,
			AlreadyLinked: alreadyLinked,
		})
		cumulative += s.TotalEpisodes
		if s.ID != targetSeason.ID && !alreadyLinked {
			hasUnlinkedExtra = true
		}

		if cumulative >= targetEps {
			stoppedReason = "matched"
			break
		}
	}

	httputil.WriteJSON(w, http.StatusOK, spanPreviewResponse{
		ShouldSpan:         hasUnlinkedExtra,
		AniListID:          anilistID,
		AniListEpisodes:    targetEps,
		CumulativeEpisodes: cumulative,
		ExactMatch:         cumulative == targetEps,
		StoppedReason:      stoppedReason,
		ProposedSeasons:    proposed,
	})
	return nil
}

func cleanAniListID(raw string) string {
	raw = strings.TrimSpace(raw)
	if idx := strings.Index(raw, "anilist.co/anime/"); idx != -1 {
		raw = raw[idx+len("anilist.co/anime/"):]
		if slashIdx := strings.Index(raw, "/"); slashIdx != -1 {
			raw = raw[:slashIdx]
		}
	}
	return strings.TrimSpace(raw)
}

const maxBatchSeasonIDs = 100

// AddAniListID appends an AniList part to a season (and optional additional
// seasons of the same title) and enqueues a single push for the primary season.
// POST /api/titles/{titleID}/seasons/{seasonID}/anilist
func (h *SeasonExternalHandler) AddAniListID(w http.ResponseWriter, r *http.Request) error {
	titleID, err := httputil.ParseIDParam(r, "titleID")
	if err != nil || titleID <= 0 {
		return httputil.BadRequest("Invalid title ID")
	}
	seasonID, err := httputil.ParseIDParam(r, "seasonID")
	if err != nil {
		return httputil.BadRequest("Invalid season ID")
	}
	var body struct {
		AniListID string  `json:"anilist_id"`
		SeasonIDs []int64 `json:"season_ids"`
	}
	if err := httputil.ReadJSON(r, &body, 4096); err != nil {
		return httputil.BadRequest("Invalid request")
	}
	aniListID := cleanAniListID(body.AniListID)
	if aniListID == "" {
		return httputil.BadRequest("anilist_id required")
	}
	parsedAniListID, err := strconv.ParseInt(aniListID, 10, 64)
	if err != nil || parsedAniListID <= 0 {
		return httputil.BadRequest("invalid anilist_id format")
	}
	aniListID = strconv.FormatInt(parsedAniListID, 10)

	if seasonID <= 0 && len(body.SeasonIDs) > 0 {
		return httputil.BadRequest("season_ids not allowed when seasonID is 0")
	}
	if len(body.SeasonIDs) > maxBatchSeasonIDs {
		return httputil.BadRequest("too many season_ids")
	}

	extraSeasonIDs := make([]int64, 0, len(body.SeasonIDs))
	seen := make(map[int64]struct{}, len(body.SeasonIDs)+1)
	if seasonID > 0 {
		seen[seasonID] = struct{}{}
	}
	for _, sid := range body.SeasonIDs {
		if sid <= 0 {
			return httputil.BadRequest("Invalid season ID in season_ids")
		}
		if _, exists := seen[sid]; exists {
			continue
		}
		seen[sid] = struct{}{}
		extraSeasonIDs = append(extraSeasonIDs, sid)
	}

	if err := database.WithTxContext(r.Context(), h.writeDB, func(tx *sql.Tx) error {
		if seasonID <= 0 {
			season, err := repository.NewSeasonWriter(tx).GetOrCreate(r.Context(), titleID, 1)
			if err != nil {
				return err
			}
			seasonID = season.ID
		} else {
			titleSeasons, err := repository.NewSeasonRepository(tx).ListWithProgressByTitleID(r.Context(), titleID)
			if err != nil {
				return err
			}
			owned := make(map[int64]struct{}, len(titleSeasons))
			for _, s := range titleSeasons {
				owned[s.ID] = struct{}{}
			}
			if _, ok := owned[seasonID]; !ok {
				return httputil.BadRequest("Season does not belong to title")
			}
			for _, sid := range extraSeasonIDs {
				if _, ok := owned[sid]; !ok {
					return httputil.BadRequest("Season in season_ids does not belong to title")
				}
			}
		}

		extWriter := repository.NewSeasonExternalIDWriter(tx)
		if err := extWriter.Add(r.Context(), seasonID, repository.ProviderAniList, aniListID); err != nil {
			return err
		}
		for _, sid := range extraSeasonIDs {
			if err := extWriter.Add(r.Context(), sid, repository.ProviderAniList, aniListID); err != nil {
				return err
			}
		}
		if err := repository.NewTitleWriter(tx).EnsureAnimeAndAniListIDBySeason(
			r.Context(), seasonID, aniListID); err != nil {
			return err
		}
		service.EnqueueAniListSeasonPush(r.Context(), tx, seasonID)
		return nil
	}); err != nil {
		var apiErr *httputil.APIError
		if errors.As(err, &apiErr) {
			return apiErr
		}
		return httputil.InternalError("Internal error", err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

const maxAttachSeasonNumber = 100

// AttachAniListToSeasonNumber safely attaches an AniList media ID to a specific
// season number on a series title (creating the season row if it does not yet
// exist). Refuses non-series targets and refuses IDs already belonging to a
// different title.
// POST /api/titles/{titleID}/seasons/attach-anilist
func (h *SeasonExternalHandler) AttachAniListToSeasonNumber(w http.ResponseWriter, r *http.Request) error {
	titleID, err := httputil.ParseIDParam(r, "titleID")
	if err != nil || titleID <= 0 {
		return httputil.BadRequest("Invalid title ID")
	}
	var body struct {
		AniListID    string `json:"anilist_id"`
		SeasonNumber int    `json:"season_number"`
	}
	if err := httputil.ReadJSON(r, &body, 4096); err != nil {
		return httputil.BadRequest("Invalid request")
	}
	aniListID := cleanAniListID(body.AniListID)
	if aniListID == "" {
		return httputil.BadRequest("anilist_id required")
	}
	parsedAniListID, err := strconv.ParseInt(aniListID, 10, 64)
	if err != nil || parsedAniListID <= 0 {
		return httputil.BadRequest("invalid anilist_id format")
	}
	aniListID = strconv.FormatInt(parsedAniListID, 10)
	if body.SeasonNumber < 1 || body.SeasonNumber > maxAttachSeasonNumber {
		return httputil.BadRequest("season_number must be between 1 and 100")
	}

	var resp struct {
		TitleID       int64 `json:"title_id"`
		SeasonID      int64 `json:"season_id"`
		SeasonNumber  int   `json:"season_number"`
		CreatedSeason bool  `json:"created_season"`
		AlreadyLinked bool  `json:"already_linked"`
	}
	resp.TitleID = titleID
	resp.SeasonNumber = body.SeasonNumber

	if err := database.WithTxContext(r.Context(), h.writeDB, func(tx *sql.Tx) error {
		titleRepo := repository.NewTitleRepository(tx)
		target, err := titleRepo.GetByID(titleID)
		if errors.Is(err, sql.ErrNoRows) {
			return httputil.NotFound("Title not found")
		}
		if err != nil {
			return err
		}
		if target.Type != model.TitleTypeSeries {
			return httputil.BadRequest("Target title must be a series")
		}

		// Refuse if this AniList ID is already the main ID of a different title
		// or the main ID of this title itself.
		existingTitle, err := titleRepo.FindByExternalID(nil, nil, nil, &parsedAniListID, nil, nil)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if existingTitle != nil {
			return httputil.NewAPIError(http.StatusConflict, "AniList ID is already linked to a title")
		}

		// Check season-level links: reject conflicts with another title, and
		// return idempotently if already linked on this same title.
		existingSeason, err := repository.NewAniListCoverageRepository(tx).FindSeasonByAniListID(r.Context(), parsedAniListID)
		if err != nil {
			return err
		}
		if existingSeason != nil {
			if existingSeason.TitleID != titleID {
				return httputil.NewAPIError(http.StatusConflict, "AniList ID is already linked to another series")
			}
			resp.SeasonID = existingSeason.SeasonID
			resp.SeasonNumber = existingSeason.SeasonNumber
			resp.AlreadyLinked = true
			return nil
		}

		seasonExists := false
		for _, s := range target.Seasons {
			if s.SeasonNumber == body.SeasonNumber {
				seasonExists = true
				break
			}
		}

		season, err := repository.NewSeasonWriter(tx).GetOrCreate(r.Context(), titleID, body.SeasonNumber)
		if err != nil {
			return err
		}
		if err := repository.NewSeasonExternalIDWriter(tx).Add(r.Context(), season.ID, repository.ProviderAniList, aniListID); err != nil {
			return err
		}
		if err := repository.NewTitleWriter(tx).EnsureAnimeAndAniListIDBySeason(r.Context(), season.ID, aniListID); err != nil {
			return err
		}
		service.EnqueueAniListSeasonPush(r.Context(), tx, season.ID)

		resp.SeasonID = season.ID
		resp.CreatedSeason = !seasonExists
		return nil
	}); err != nil {
		var apiErr *httputil.APIError
		if errors.As(err, &apiErr) {
			return apiErr
		}
		return httputil.InternalError("Internal error", err)
	}

	httputil.WriteJSON(w, http.StatusOK, resp)
	return nil
}

// RemoveAniListID removes one AniList part from a season.
// DELETE /api/titles/{titleID}/seasons/{seasonID}/anilist/{externalID}
func (h *SeasonExternalHandler) RemoveAniListID(w http.ResponseWriter, r *http.Request) error {
	seasonID, err := httputil.ParseIDParam(r, "seasonID")
	if err != nil {
		return httputil.BadRequest("Invalid season ID")
	}
	externalID := chi.URLParam(r, "externalID")
	if externalID == "" {
		return httputil.BadRequest("external id required")
	}
	if err := database.WithTxContext(r.Context(), h.writeDB, func(tx *sql.Tx) error {
		return repository.NewSeasonExternalIDWriter(tx).DeletePart(
			r.Context(), seasonID, repository.ProviderAniList, externalID)
	}); err != nil {
		return httputil.InternalError("Internal error", err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// ReorderAniList sets the explicit part order for a season.
// PUT /api/titles/{titleID}/seasons/{seasonID}/anilist/order
func (h *SeasonExternalHandler) ReorderAniList(w http.ResponseWriter, r *http.Request) error {
	seasonID, err := httputil.ParseIDParam(r, "seasonID")
	if err != nil {
		return httputil.BadRequest("Invalid season ID")
	}
	var body struct {
		OrderedIDs []string `json:"ordered_ids"`
	}
	if err := httputil.ReadJSON(r, &body, 4096); err != nil {
		return httputil.BadRequest("Invalid request")
	}
	if err := database.WithTxContext(r.Context(), h.writeDB, func(tx *sql.Tx) error {
		return repository.NewSeasonExternalIDWriter(tx).Reorder(
			r.Context(), seasonID, repository.ProviderAniList, body.OrderedIDs)
	}); err != nil {
		return httputil.InternalError("Internal error", err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
