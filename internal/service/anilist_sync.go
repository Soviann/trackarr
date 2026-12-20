package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service/matching"
)

const (
	aniListCoverageLimit      = 200
	maxAniListInboundPreviews = 50
)

var (
	// ErrAniListNotConfigured is returned when no AniList access token is stored.
	ErrAniListNotConfigured = errors.New("anilist: access token not configured")
	// ErrAniListTokenInvalid is returned when the stored AniList access token is
	// flagged invalid or rejected with HTTP 401.
	ErrAniListTokenInvalid = errors.New("anilist: access token invalid")
)

// aniListSyncClient is the subset of matching.AniListClient required for inbound
// list synchronization.
type aniListSyncClient interface {
	GetViewerMediaList(ctx context.Context, accessToken string) ([]matching.AniListMediaListEntry, error)
}

// AniListPushAllSummary reports how many AniList push tasks were queued or
// deduplicated during a full outbound resync.
type AniListPushAllSummary struct {
	SeasonsQueued  int `json:"seasons_queued"`
	SeasonsSkipped int `json:"seasons_skipped"`
	MoviesQueued   int `json:"movies_queued"`
	MoviesSkipped  int `json:"movies_skipped"`
	TotalQueued    int `json:"total_queued"`
	TotalSkipped   int `json:"total_skipped"`
}

// AniListInboundPreviewItem describes one movie or series affected by an inbound
// AniList sync run.
type AniListInboundPreviewItem struct {
	AniListID     int64           `json:"anilist_id"`
	TitleID       *int64          `json:"title_id,omitempty"`
	Name          string          `json:"name"`
	Type          model.TitleType `json:"type"`
	Year          int             `json:"year,omitempty"`
	Action        string          `json:"action"`
	EpisodesCount int             `json:"episodes_count,omitempty"`
	RatingToAdd   *int            `json:"rating_to_add,omitempty"`
	StatusChange  string          `json:"status_change,omitempty"`
}

// AniListInboundSummary reports the outcome of a manual inbound AniList sync.
type AniListInboundSummary struct {
	DryRun          bool                        `json:"dry_run"`
	Fetched         int                         `json:"fetched"`
	MoviesCreated   int                         `json:"movies_created"`
	MoviesUpdated   int                         `json:"movies_updated"`
	MoviesSkipped   int                         `json:"movies_skipped"`
	SeriesCreated   int                         `json:"series_created"`
	EpisodesMarked  int                         `json:"episodes_marked"`
	EpisodesSkipped int                         `json:"episodes_skipped"`
	RatingsAdded    int                         `json:"ratings_added"`
	Errors          int                         `json:"errors"`
	PreviewItems    []AniListInboundPreviewItem `json:"preview_items"`
}

// AniListSyncService coordinates AniList mapping coverage inspection, bulk
// outbound push queueing, and manual idempotent inbound synchronization.
type AniListSyncService struct {
	writeDB  *sql.DB
	readDB   *sql.DB
	client   aniListSyncClient
	notifier PushNotifier
	log      *slog.Logger
}

// NewAniListSyncService builds an AniListSyncService. When readDB is nil,
// reads fall back to writeDB.
func NewAniListSyncService(writeDB, readDB *sql.DB, client aniListSyncClient, notifier PushNotifier, log *slog.Logger) *AniListSyncService {
	if readDB == nil {
		readDB = writeDB
	}
	if log == nil {
		log = slog.Default()
	}
	return &AniListSyncService{
		writeDB:  writeDB,
		readDB:   readDB,
		client:   client,
		notifier: notifier,
		log:      log,
	}
}

// GetAniListCoverage returns exact mapping counts and up to 200 unmapped anime
// seasons and movies.
func (s *AniListSyncService) GetAniListCoverage(ctx context.Context) (repository.AniListCoverage, error) {
	if s == nil || s.readDB == nil {
		return repository.AniListCoverage{}, fmt.Errorf("anilist coverage: database is not initialized")
	}
	return repository.NewAniListCoverageRepository(s.readDB).GetAniListCoverage(ctx, aniListCoverageLimit)
}

// PushAllToAniList enqueues deduplicated outbound push tasks for every mapped
// anime season and anime movie. Active pending or running tasks are skipped.
func (s *AniListSyncService) PushAllToAniList(ctx context.Context) (AniListPushAllSummary, error) {
	var summary AniListPushAllSummary
	if s == nil || s.writeDB == nil {
		return summary, fmt.Errorf("anilist push all: database is not initialized")
	}
	if _, err := s.requireValidToken(); err != nil {
		return summary, err
	}

	covRepo := repository.NewAniListCoverageRepository(s.readDB)
	seasonIDs, err := covRepo.ListAniListPushableSeasons(ctx)
	if err != nil {
		return summary, fmt.Errorf("anilist push all: %w", err)
	}
	movieIDs, err := covRepo.ListAniListPushableMovies(ctx)
	if err != nil {
		return summary, fmt.Errorf("anilist push all: %w", err)
	}

	var next AniListPushAllSummary
	err = database.WithTxContext(ctx, s.writeDB, func(tx *sql.Tx) error {
		tw := repository.NewTaskWriter(tx)
		for _, sid := range seasonIDs {
			payload, merr := json.Marshal(AniListPushSeasonPayload{SeasonID: sid})
			if merr != nil {
				return fmt.Errorf("marshal anilist season push payload for %d: %w", sid, merr)
			}
			dedupKey := fmt.Sprintf("anilist_push_season:%d", sid)
			_, enqueued, eerr := tw.EnqueueResult(ctx, model.TaskTypeAniListPushSeason, string(payload), &dedupKey)
			if eerr != nil {
				return fmt.Errorf("enqueue anilist season push %d: %w", sid, eerr)
			}
			if enqueued {
				next.SeasonsQueued++
			} else {
				next.SeasonsSkipped++
			}
		}

		for _, tid := range movieIDs {
			payload, merr := json.Marshal(AniListPushMoviePayload{TitleID: tid})
			if merr != nil {
				return fmt.Errorf("marshal anilist movie push payload for %d: %w", tid, merr)
			}
			dedupKey := fmt.Sprintf("anilist_push_movie:%d", tid)
			_, enqueued, eerr := tw.EnqueueResult(ctx, model.TaskTypeAniListPushMovie, string(payload), &dedupKey)
			if eerr != nil {
				return fmt.Errorf("enqueue anilist movie push %d: %w", tid, eerr)
			}
			if enqueued {
				next.MoviesQueued++
			} else {
				next.MoviesSkipped++
			}
		}
		return nil
	})
	if err != nil {
		return summary, err
	}

	next.TotalQueued = next.SeasonsQueued + next.MoviesQueued
	next.TotalSkipped = next.SeasonsSkipped + next.MoviesSkipped
	return next, nil
}

// SyncInboundFromAniList fetches the authenticated viewer's AniList anime list
// strictly outside any SQLite transaction and reconciles it into Trackarr.
// When dryRun is true, zero database writes are executed.
func (s *AniListSyncService) SyncInboundFromAniList(ctx context.Context, dryRun bool) (AniListInboundSummary, error) {
	summary := AniListInboundSummary{
		DryRun:       dryRun,
		PreviewItems: []AniListInboundPreviewItem{},
	}
	if s == nil || s.writeDB == nil {
		return summary, fmt.Errorf("anilist inbound sync: database is not initialized")
	}
	if s.client == nil {
		return summary, fmt.Errorf("anilist inbound sync: client is not initialized")
	}

	token, err := s.requireValidToken()
	if err != nil {
		return summary, err
	}

	entries, err := s.client.GetViewerMediaList(ctx, token)
	if err != nil {
		var tokenInvalid matching.TokenInvalidError
		if errors.As(err, &tokenInvalid) {
			if flagErr := flagAniListTokenInvalid(ctx, s.writeDB, repository.NewSettingRepository(s.readDB), s.notifier, s.log); flagErr != nil {
				s.log.Error("failed to flag anilist token invalid", "err", flagErr)
			}
			return summary, ErrAniListTokenInvalid
		}
		return summary, fmt.Errorf("fetch anilist media list: %w", err)
	}

	summary.Fetched = len(entries)
	now := time.Now().UTC()
	today := now.Format("2006-01-02")
	readTitles := repository.NewTitleRepository(s.readDB)
	readCoverage := repository.NewAniListCoverageRepository(s.readDB)

	for _, entry := range entries {
		if ctx.Err() != nil {
			return summary, ctx.Err()
		}
		if entry.MediaID <= 0 {
			continue
		}
		status, ok := mapAniListStatus(entry.Status)
		if !ok {
			continue
		}
		titleType, ok := mapAniListFormat(entry.Media.Format)
		if !ok {
			continue
		}

		incomingScore := mapAniListScore(entry.ScoreRaw)
		if titleType == model.TitleTypeMovie {
			s.syncInboundMovie(ctx, readTitles, entry, status, incomingScore, dryRun, now, &summary)
		} else {
			s.syncInboundSeries(ctx, readTitles, readCoverage, entry, status, incomingScore, dryRun, now, today, &summary)
		}
	}

	return summary, nil
}

func (s *AniListSyncService) requireValidToken() (string, error) {
	settings := repository.NewSettingRepository(s.readDB)
	token, err := settings.Get(repository.SettingKeyAniListToken)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("read anilist token: %w", err)
	}
	if strings.TrimSpace(token) == "" {
		return "", ErrAniListNotConfigured
	}
	invalid, err := settings.Get(repository.SettingKeyAniListTokenInvalid)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("read anilist token status: %w", err)
	}
	if invalid == "true" {
		return "", ErrAniListTokenInvalid
	}
	return strings.TrimSpace(token), nil
}

func (s *AniListSyncService) syncInboundMovie(
	ctx context.Context,
	readTitles *repository.TitleRepository,
	entry matching.AniListMediaListEntry,
	incomingStatus model.TitleStatus,
	incomingScore *int,
	dryRun bool,
	now time.Time,
	summary *AniListInboundSummary,
) {
	mediaID := entry.MediaID
	primaryName, names, origTitle := entryTitleNames(mediaID, entry.Media)
	year := entryYear(entry.Media)
	watchedAt := aniListEntryTimestamp(entry.UpdatedAt, now)

	existing, err := readTitles.FindByExternalID(nil, nil, nil, &mediaID, nil, nil)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		summary.Errors++
		s.log.Error("anilist inbound: lookup movie failed", "anilist_id", mediaID, "err", err)
		return
	}
	if existing != nil && existing.Type != model.TitleTypeMovie {
		summary.MoviesSkipped++
		s.log.Warn("anilist inbound: skipping movie due to local type mismatch", "anilist_id", mediaID, "title_id", existing.ID, "local_type", existing.Type)
		return
	}

	if dryRun {
		if existing == nil {
			summary.MoviesCreated++
			if incomingScore != nil {
				summary.RatingsAdded++
			}
			appendAniListPreview(summary, AniListInboundPreviewItem{
				AniListID:   mediaID,
				Name:        primaryName,
				Type:        model.TitleTypeMovie,
				Year:        year,
				Action:      "create",
				RatingToAdd: incomingScore,
			})
			return
		}

		newStatus, newRating := computeMovieUpdate(existing, incomingStatus, incomingScore)
		if newStatus == nil && newRating == nil {
			summary.MoviesSkipped++
			return
		}
		summary.MoviesUpdated++
		if newRating != nil {
			summary.RatingsAdded++
		}
		var statusChange string
		if newStatus != nil {
			statusChange = fmt.Sprintf("%s -> %s", existing.Status, *newStatus)
		}
		tid := existing.ID
		appendAniListPreview(summary, AniListInboundPreviewItem{
			AniListID:    mediaID,
			TitleID:      &tid,
			Name:         titleDisplayName(existing, primaryName),
			Type:         model.TitleTypeMovie,
			Year:         existing.Year,
			Action:       "update",
			RatingToAdd:  newRating,
			StatusChange: statusChange,
		})
		return
	}

	var (
		outcome      string
		resultID     int64
		displayName  = primaryName
		displayYear  = year
		ratingAdded  *int
		statusChange string
	)

	err = database.WithTxContext(ctx, s.writeDB, func(tx *sql.Tx) error {
		txTitles := repository.NewTitleRepository(tx)
		txWriter := repository.NewTitleWriter(tx)
		eventRepo := repository.NewWatchEventRepository(tx)
		eventWriter := repository.NewWatchEventWriter(tx)

		existingInTx, lerr := txTitles.FindByExternalID(nil, nil, nil, &mediaID, nil, nil)
		if lerr != nil && !errors.Is(lerr, sql.ErrNoRows) {
			return lerr
		}
		if existingInTx != nil && existingInTx.Type != model.TitleTypeMovie {
			outcome = "skip"
			return nil
		}

		if existingInTx == nil {
			matchSource := "anilist_sync"
			titleID, cerr := txWriter.Create(ctx, &model.Title{
				Type:          model.TitleTypeMovie,
				IsAnime:       true,
				Year:          year,
				AniListID:     &mediaID,
				MyRating:      incomingScore,
				Status:        incomingStatus,
				MatchStatus:   model.MatchStatusConfirmed,
				MatchSource:   &matchSource,
				OriginalTitle: origTitle,
			}, names)
			if cerr != nil {
				return cerr
			}
			if incomingStatus == model.TitleStatusCompleted {
				if _, eerr := eventWriter.Create(ctx, &model.WatchEvent{
					TitleID:   titleID,
					Source:    model.WatchEventSourceBackfill,
					CreatedAt: watchedAt,
				}); eerr != nil {
					return eerr
				}
				if serr := txWriter.WatchStatsRecalc(ctx, titleID); serr != nil {
					return serr
				}
			}
			if eerr := enqueueAniListEnrichment(ctx, tx, titleID, primaryName, year, model.TitleTypeMovie, mediaID); eerr != nil {
				return eerr
			}
			outcome = "create"
			resultID = titleID
			ratingAdded = incomingScore
			return nil
		}

		newStatus, newRating := computeMovieUpdate(existingInTx, incomingStatus, incomingScore)
		if newStatus == nil && newRating == nil {
			outcome = "skip"
			return nil
		}

		if uerr := txWriter.Update(ctx, existingInTx.ID, repository.TitleUpdate{
			Status:   newStatus,
			MyRating: newRating,
		}); uerr != nil {
			return uerr
		}
		if newStatus != nil && *newStatus == model.TitleStatusCompleted {
			evCount, cerr := eventRepo.CountByTitleID(existingInTx.ID)
			if cerr != nil {
				return cerr
			}
			if evCount == 0 {
				if _, eerr := eventWriter.Create(ctx, &model.WatchEvent{
					TitleID:   existingInTx.ID,
					Source:    model.WatchEventSourceBackfill,
					CreatedAt: watchedAt,
				}); eerr != nil {
					return eerr
				}
			}
			if serr := txWriter.WatchStatsRecalc(ctx, existingInTx.ID); serr != nil {
				return serr
			}
		}

		outcome = "update"
		resultID = existingInTx.ID
		displayName = titleDisplayName(existingInTx, primaryName)
		displayYear = existingInTx.Year
		ratingAdded = newRating
		if newStatus != nil {
			statusChange = fmt.Sprintf("%s -> %s", existingInTx.Status, *newStatus)
		}
		return nil
	})
	if err != nil {
		summary.Errors++
		s.log.Error("anilist inbound: apply movie failed", "anilist_id", mediaID, "err", err)
		return
	}

	switch outcome {
	case "create":
		summary.MoviesCreated++
		if ratingAdded != nil {
			summary.RatingsAdded++
		}
		tid := resultID
		appendAniListPreview(summary, AniListInboundPreviewItem{
			AniListID:   mediaID,
			TitleID:     &tid,
			Name:        displayName,
			Type:        model.TitleTypeMovie,
			Year:        displayYear,
			Action:      "create",
			RatingToAdd: ratingAdded,
		})
	case "update":
		summary.MoviesUpdated++
		if ratingAdded != nil {
			summary.RatingsAdded++
		}
		tid := resultID
		appendAniListPreview(summary, AniListInboundPreviewItem{
			AniListID:    mediaID,
			TitleID:      &tid,
			Name:         displayName,
			Type:         model.TitleTypeMovie,
			Year:         displayYear,
			Action:       "update",
			RatingToAdd:  ratingAdded,
			StatusChange: statusChange,
		})
	default:
		summary.MoviesSkipped++
	}
}

type seriesPartTarget struct {
	SeasonID     int64
	SeasonNumber int
	Offset       int
	CapCount     int
	UnknownPrev  bool
	NeedsStamp   bool
}

func (s *AniListSyncService) syncInboundSeries(
	ctx context.Context,
	readTitles *repository.TitleRepository,
	readCoverage *repository.AniListCoverageRepository,
	entry matching.AniListMediaListEntry,
	incomingStatus model.TitleStatus,
	incomingScore *int,
	dryRun bool,
	now time.Time,
	today string,
	summary *AniListInboundSummary,
) {
	mediaID := entry.MediaID
	primaryName, names, origTitle := entryTitleNames(mediaID, entry.Media)
	year := entryYear(entry.Media)
	mediaEpisodes := positiveIntPtrVal(entry.Media.Episodes)
	watchedAt := aniListEntryTimestamp(entry.UpdatedAt, now)

	existing, target, skip, err := resolveExistingSeriesTarget(ctx, readTitles, readCoverage, mediaID, mediaEpisodes)
	if err != nil {
		summary.Errors++
		s.log.Error("anilist inbound: lookup series failed", "anilist_id", mediaID, "err", err)
		return
	}
	if skip {
		if target.UnknownPrev {
			s.log.Warn("anilist inbound: skipping multi-part season because preceding part lacks episode_count", "anilist_id", mediaID, "season_id", target.SeasonID)
		} else if existing != nil && existing.Type != model.TitleTypeSeries {
			s.log.Warn("anilist inbound: skipping series due to local type mismatch", "anilist_id", mediaID, "title_id", existing.ID, "local_type", existing.Type)
		}
		return
	}

	if dryRun {
		if existing == nil {
			targetProgress := computeAniListProgress(incomingStatus, entry.Progress, mediaEpisodes)
			summary.SeriesCreated++
			summary.EpisodesMarked += targetProgress
			if incomingScore != nil {
				summary.RatingsAdded++
			}
			appendAniListPreview(summary, AniListInboundPreviewItem{
				AniListID:     mediaID,
				Name:          primaryName,
				Type:          model.TitleTypeSeries,
				Year:          year,
				Action:        "create",
				EpisodesCount: targetProgress,
				RatingToAdd:   incomingScore,
			})
			return
		}

		targetProgress := computeAniListProgress(incomingStatus, entry.Progress, target.CapCount)
		rangeStart := target.Offset + 1
		rangeEnd := target.Offset + targetProgress
		toMark, alreadyWatched := countEpisodesToMark(existing, target.SeasonID, rangeStart, rangeEnd)
		hasUnwatched := simulateHasUnwatchedEpisodes(existing, target.SeasonID, rangeStart, rangeEnd, today)
		newStatus := computeSeriesStatusUpdate(existing.Status, incomingStatus, hasUnwatched)
		newRating := computeMissingRating(existing.MyRating, incomingScore)

		summary.EpisodesMarked += toMark
		summary.EpisodesSkipped += alreadyWatched
		if newRating != nil {
			summary.RatingsAdded++
		}
		if toMark > 0 || newStatus != nil || newRating != nil {
			var statusChange string
			if newStatus != nil {
				statusChange = fmt.Sprintf("%s -> %s", existing.Status, *newStatus)
			}
			tid := existing.ID
			appendAniListPreview(summary, AniListInboundPreviewItem{
				AniListID:     mediaID,
				TitleID:       &tid,
				Name:          titleDisplayName(existing, primaryName),
				Type:          model.TitleTypeSeries,
				Year:          existing.Year,
				Action:        "update",
				EpisodesCount: toMark,
				RatingToAdd:   newRating,
				StatusChange:  statusChange,
			})
		}
		return
	}

	// Fast no-op guard on already-synced titles before opening a write tx.
	if existing != nil && !target.NeedsStamp {
		targetProgress := computeAniListProgress(incomingStatus, entry.Progress, target.CapCount)
		rangeStart := target.Offset + 1
		rangeEnd := target.Offset + targetProgress
		toMark, alreadyWatched := countEpisodesToMark(existing, target.SeasonID, rangeStart, rangeEnd)
		hasUnwatched := simulateHasUnwatchedEpisodes(existing, target.SeasonID, rangeStart, rangeEnd, today)
		newStatus := computeSeriesStatusUpdate(existing.Status, incomingStatus, hasUnwatched)
		newRating := computeMissingRating(existing.MyRating, incomingScore)
		if toMark == 0 && newStatus == nil && newRating == nil {
			summary.EpisodesSkipped += alreadyWatched
			return
		}
	}

	var (
		outcome      string
		resultID     int64
		displayName  = primaryName
		displayYear  = year
		markedInTx   int
		skippedInTx  int
		ratingAdded  *int
		statusChange string
	)

	err = database.WithTxContext(ctx, s.writeDB, func(tx *sql.Tx) error {
		txTitles := repository.NewTitleRepository(tx)
		txCoverage := repository.NewAniListCoverageRepository(tx)
		txWriter := repository.NewTitleWriter(tx)
		seasonWriter := repository.NewSeasonWriter(tx)
		seasonExtWriter := repository.NewSeasonExternalIDWriter(tx)
		epWriter := repository.NewEpisodeWriter(tx)
		eventRepo := repository.NewWatchEventRepository(tx)
		eventWriter := repository.NewWatchEventWriter(tx)

		existingInTx, tgtInTx, skipInTx, lerr := resolveExistingSeriesTarget(ctx, txTitles, txCoverage, mediaID, mediaEpisodes)
		if lerr != nil {
			return lerr
		}
		if skipInTx {
			outcome = "skip"
			return nil
		}

		mediaIDStr := strconv.FormatInt(mediaID, 10)
		if existingInTx == nil {
			targetProgress := computeAniListProgress(incomingStatus, entry.Progress, mediaEpisodes)
			matchSource := "anilist_sync"
			titleID, cerr := txWriter.Create(ctx, &model.Title{
				Type:          model.TitleTypeSeries,
				IsAnime:       true,
				Year:          year,
				AniListID:     &mediaID,
				MyRating:      incomingScore,
				Status:        incomingStatus,
				MatchStatus:   model.MatchStatusConfirmed,
				MatchSource:   &matchSource,
				OriginalTitle: origTitle,
			}, names)
			if cerr != nil {
				return cerr
			}

			season, serr := seasonWriter.GetOrCreate(ctx, titleID, 1)
			if serr != nil {
				return serr
			}
			if mediaEpisodes > 0 {
				if uerr := seasonWriter.UpdateTotalEpisodes(ctx, season.ID, mediaEpisodes); uerr != nil {
					return uerr
				}
			}
			if serr := seasonExtWriter.StampIfEmpty(ctx, season.ID, repository.ProviderAniList, mediaIDStr); serr != nil {
				return serr
			}
			if entry.Media.Episodes != nil || entry.Media.StartDate != nil {
				if merr := seasonExtWriter.UpdatePartMeta(ctx, season.ID, repository.ProviderAniList, mediaIDStr, nil, entry.Media.Episodes, entry.Media.StartDate); merr != nil {
					return merr
				}
			}

			for epNum := 1; epNum <= targetProgress; epNum++ {
				ep, eerr := epWriter.GetOrCreate(ctx, season.ID, epNum)
				if eerr != nil {
					return eerr
				}
				if merr := epWriter.MarkWatched(ctx, ep.ID, watchedAt); merr != nil {
					return merr
				}
				if _, eerr := eventWriter.Create(ctx, &model.WatchEvent{
					TitleID:   titleID,
					EpisodeID: &ep.ID,
					Source:    model.WatchEventSourceBackfill,
					CreatedAt: watchedAt,
				}); eerr != nil {
					return eerr
				}
				markedInTx++
			}

			if markedInTx > 0 {
				if serr := txWriter.WatchStatsRecalc(ctx, titleID); serr != nil {
					return serr
				}
			}
			if eerr := enqueueAniListEnrichment(ctx, tx, titleID, primaryName, year, model.TitleTypeSeries, mediaID); eerr != nil {
				return eerr
			}

			outcome = "create"
			resultID = titleID
			ratingAdded = incomingScore
			return nil
		}

		seasonID := tgtInTx.SeasonID
		if seasonID == 0 {
			season, serr := seasonWriter.GetOrCreate(ctx, existingInTx.ID, 1)
			if serr != nil {
				return serr
			}
			seasonID = season.ID
		}
		if tgtInTx.NeedsStamp {
			if serr := seasonExtWriter.StampIfEmpty(ctx, seasonID, repository.ProviderAniList, mediaIDStr); serr != nil {
				return serr
			}
		}

		targetProgress := computeAniListProgress(incomingStatus, entry.Progress, tgtInTx.CapCount)
		rangeStart := tgtInTx.Offset + 1
		rangeEnd := tgtInTx.Offset + targetProgress

		for epNum := rangeStart; epNum <= rangeEnd; epNum++ {
			ep, eerr := epWriter.GetOrCreate(ctx, seasonID, epNum)
			if eerr != nil {
				return eerr
			}
			if ep.Watched {
				skippedInTx++
				continue
			}
			if merr := epWriter.MarkWatched(ctx, ep.ID, watchedAt); merr != nil {
				return merr
			}
			evCount, _, _, serr := eventRepo.SummarizeByEpisodeID(ctx, ep.ID)
			if serr != nil {
				return serr
			}
			if evCount == 0 {
				if _, eerr := eventWriter.Create(ctx, &model.WatchEvent{
					TitleID:   existingInTx.ID,
					EpisodeID: &ep.ID,
					Source:    model.WatchEventSourceBackfill,
					CreatedAt: watchedAt,
				}); eerr != nil {
					return eerr
				}
			}
			markedInTx++
		}

		if markedInTx > 0 {
			if serr := txWriter.WatchStatsRecalc(ctx, existingInTx.ID); serr != nil {
				return serr
			}
		}

		var hasUnwatched bool
		if incomingStatus == model.TitleStatusCompleted &&
			(existingInTx.Status == model.TitleStatusPlanToWatch || existingInTx.Status == model.TitleStatusWatching) {
			var herr error
			hasUnwatched, herr = txTitles.HasUnwatchedEpisodes(existingInTx.ID)
			if herr != nil {
				return herr
			}
		}
		newStatus := computeSeriesStatusUpdate(existingInTx.Status, incomingStatus, hasUnwatched)

		newRating := computeMissingRating(existingInTx.MyRating, incomingScore)
		if newStatus != nil || newRating != nil {
			if uerr := txWriter.Update(ctx, existingInTx.ID, repository.TitleUpdate{
				Status:   newStatus,
				MyRating: newRating,
			}); uerr != nil {
				return uerr
			}
		}

		if markedInTx > 0 || newStatus != nil || newRating != nil {
			outcome = "update"
			resultID = existingInTx.ID
			displayName = titleDisplayName(existingInTx, primaryName)
			displayYear = existingInTx.Year
			ratingAdded = newRating
			if newStatus != nil {
				statusChange = fmt.Sprintf("%s -> %s", existingInTx.Status, *newStatus)
			}
		} else {
			outcome = "skip"
		}
		return nil
	})
	if err != nil {
		summary.Errors++
		s.log.Error("anilist inbound: apply series failed", "anilist_id", mediaID, "err", err)
		return
	}

	summary.EpisodesMarked += markedInTx
	summary.EpisodesSkipped += skippedInTx
	if ratingAdded != nil {
		summary.RatingsAdded++
	}

	switch outcome {
	case "create":
		summary.SeriesCreated++
		tid := resultID
		appendAniListPreview(summary, AniListInboundPreviewItem{
			AniListID:     mediaID,
			TitleID:       &tid,
			Name:          displayName,
			Type:          model.TitleTypeSeries,
			Year:          displayYear,
			Action:        "create",
			EpisodesCount: markedInTx,
			RatingToAdd:   ratingAdded,
		})
	case "update":
		tid := resultID
		appendAniListPreview(summary, AniListInboundPreviewItem{
			AniListID:     mediaID,
			TitleID:       &tid,
			Name:          displayName,
			Type:          model.TitleTypeSeries,
			Year:          displayYear,
			Action:        "update",
			EpisodesCount: markedInTx,
			RatingToAdd:   ratingAdded,
			StatusChange:  statusChange,
		})
	}
}

func resolveExistingSeriesTarget(
	ctx context.Context,
	titles *repository.TitleRepository,
	coverage *repository.AniListCoverageRepository,
	mediaID int64,
	mediaEpisodes int,
) (*model.Title, seriesPartTarget, bool, error) {
	lookup, err := coverage.FindSeasonByAniListID(ctx, mediaID)
	if err != nil {
		return nil, seriesPartTarget{}, false, err
	}
	if lookup != nil {
		title, gerr := titles.GetByID(lookup.TitleID)
		if gerr != nil {
			if errors.Is(gerr, sql.ErrNoRows) {
				return nil, seriesPartTarget{}, true, nil
			}
			return nil, seriesPartTarget{}, false, gerr
		}
		if title.Type != model.TitleTypeSeries {
			return title, seriesPartTarget{}, true, nil
		}
		target, skip := resolveSeriesPartTarget(title, lookup.SeasonID, lookup.SeasonNumber, mediaID, mediaEpisodes)
		return title, target, skip, nil
	}

	existing, err := titles.FindByExternalID(nil, nil, nil, &mediaID, nil, nil)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, seriesPartTarget{}, false, nil
		}
		return nil, seriesPartTarget{}, false, err
	}
	if existing.Type != model.TitleTypeSeries {
		return existing, seriesPartTarget{}, true, nil
	}

	target := seriesPartTarget{
		SeasonNumber: 1,
		Offset:       0,
		CapCount:     mediaEpisodes,
		NeedsStamp:   true,
	}
	for _, s := range existing.Seasons {
		if s.SeasonNumber == 1 {
			target.SeasonID = s.ID
			target.NeedsStamp = len(s.AniListParts) == 0
			break
		}
	}
	return existing, target, false, nil
}

func resolveSeriesPartTarget(title *model.Title, seasonID int64, seasonNumber int, mediaID int64, mediaEpisodes int) (seriesPartTarget, bool) {
	target := seriesPartTarget{
		SeasonID:     seasonID,
		SeasonNumber: seasonNumber,
		CapCount:     mediaEpisodes,
	}
	mediaIDStr := strconv.FormatInt(mediaID, 10)
	for _, s := range title.Seasons {
		if s.ID != seasonID {
			continue
		}
		offset := 0
		for _, p := range s.AniListParts {
			if p.ExternalID == mediaIDStr {
				target.Offset = offset
				if p.EpisodeCount != nil && *p.EpisodeCount > 0 {
					target.CapCount = *p.EpisodeCount
				}
				return target, false
			}
			if p.EpisodeCount == nil || *p.EpisodeCount <= 0 {
				target.UnknownPrev = true
				return target, true
			}
			offset += *p.EpisodeCount
		}
		// Part disappeared concurrently from the season list.
		return target, true
	}
	return target, true
}

func enqueueAniListEnrichment(ctx context.Context, tx *sql.Tx, titleID int64, titleName string, year int, titleType model.TitleType, anilistID int64) error {
	payloadJSON, err := json.Marshal(EnrichmentPayload{
		TitleID:       titleID,
		TitleName:     titleName,
		Year:          year,
		TitleType:     titleType,
		IsAnime:       true,
		AniListID:     anilistID,
		LockedIDs:     []string{LockAniList},
		PreserveMatch: true,
	})
	if err != nil {
		return fmt.Errorf("marshal anilist enrichment payload: %w", err)
	}
	dedupKey := fmt.Sprintf("enrich_anilist_%d", titleID)
	if _, err := repository.NewTaskWriter(tx).Enqueue(ctx, model.TaskTypeEnrichment, string(payloadJSON), &dedupKey); err != nil {
		return fmt.Errorf("enqueue anilist enrichment: %w", err)
	}
	return nil
}

func mapAniListScore(scoreRaw int) *int {
	if scoreRaw <= 0 {
		return nil
	}
	score := int(math.Round(float64(scoreRaw) / 10.0))
	if score < 1 {
		score = 1
	}
	if score > 10 {
		score = 10
	}
	return &score
}

func mapAniListStatus(status string) (model.TitleStatus, bool) {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "COMPLETED":
		return model.TitleStatusCompleted, true
	case "CURRENT", "REPEATING", "PAUSED":
		return model.TitleStatusWatching, true
	case "DROPPED":
		return model.TitleStatusDropped, true
	case "PLANNING":
		return model.TitleStatusPlanToWatch, true
	default:
		return "", false
	}
}

func mapAniListFormat(format string) (model.TitleType, bool) {
	switch strings.ToUpper(strings.TrimSpace(format)) {
	case "MOVIE":
		return model.TitleTypeMovie, true
	case "TV", "TV_SHORT", "ONA", "OVA", "SPECIAL":
		return model.TitleTypeSeries, true
	default:
		return "", false
	}
}

func canAdvanceMovieStatus(current, incoming model.TitleStatus) bool {
	switch current {
	case model.TitleStatusPlanToWatch:
		return incoming == model.TitleStatusWatching ||
			incoming == model.TitleStatusCompleted ||
			incoming == model.TitleStatusDropped
	case model.TitleStatusWatching:
		return incoming == model.TitleStatusCompleted ||
			incoming == model.TitleStatusDropped
	default:
		return false
	}
}

func computeMovieUpdate(existing *model.Title, incomingStatus model.TitleStatus, incomingScore *int) (newStatus *model.TitleStatus, newRating *int) {
	if canAdvanceMovieStatus(existing.Status, incomingStatus) {
		st := incomingStatus
		newStatus = &st
	}
	newRating = computeMissingRating(existing.MyRating, incomingScore)
	return newStatus, newRating
}

func computeSeriesStatusUpdate(current, incoming model.TitleStatus, hasUnwatched bool) *model.TitleStatus {
	switch current {
	case model.TitleStatusPlanToWatch:
		if incoming == model.TitleStatusCompleted {
			if !hasUnwatched {
				st := model.TitleStatusCompleted
				return &st
			}
			st := model.TitleStatusWatching
			return &st
		}
		if incoming == model.TitleStatusWatching {
			st := model.TitleStatusWatching
			return &st
		}
	case model.TitleStatusWatching:
		if incoming == model.TitleStatusCompleted && !hasUnwatched {
			st := model.TitleStatusCompleted
			return &st
		}
	}
	return nil
}

func computeMissingRating(current, incoming *int) *int {
	if current != nil || incoming == nil {
		return nil
	}
	val := *incoming
	return &val
}

func computeAniListProgress(status model.TitleStatus, progress, capCount int) int {
	if progress < 0 {
		progress = 0
	}
	if status == model.TitleStatusCompleted && progress == 0 && capCount > 0 {
		progress = capCount
	}
	if capCount > 0 && progress > capCount {
		progress = capCount
	}
	return progress
}

func countEpisodesToMark(existing *model.Title, targetSeasonID int64, rangeStart, rangeEnd int) (toMark, alreadyWatched int) {
	if rangeEnd < rangeStart {
		return 0, 0
	}
	watchedSet := make(map[int]bool)
	if targetSeasonID != 0 {
		for _, s := range existing.Seasons {
			if s.ID != targetSeasonID {
				continue
			}
			for _, ep := range s.Episodes {
				if ep.Watched {
					watchedSet[ep.Episode] = true
				}
			}
			break
		}
	}
	for epNum := rangeStart; epNum <= rangeEnd; epNum++ {
		if watchedSet[epNum] {
			alreadyWatched++
		} else {
			toMark++
		}
	}
	return toMark, alreadyWatched
}

func simulateHasUnwatchedEpisodes(title *model.Title, targetSeasonID int64, rangeStart, rangeEnd int, today string) bool {
	if title == nil {
		return false
	}
	for _, s := range title.Seasons {
		for _, ep := range s.Episodes {
			if ep.Watched {
				continue
			}
			if s.ID == targetSeasonID && ep.Episode >= rangeStart && ep.Episode <= rangeEnd {
				continue
			}
			if isUnairedOrTBAEpisode(ep.Name, ep.AirDate, today) {
				continue
			}
			return true
		}
	}
	return false
}

func isUnairedOrTBAEpisode(name, airDate *string, today string) bool {
	if name != nil {
		trimmed := strings.TrimSpace(*name)
		if strings.EqualFold(trimmed, "TBA") || strings.EqualFold(trimmed, "TBD") {
			return true
		}
	}
	if airDate != nil {
		trimmed := strings.TrimSpace(*airDate)
		if trimmed != "" && trimmed > today {
			return true
		}
	}
	return false
}

func entryTitleNames(mediaID int64, details matching.AniListDetails) (primary string, names []model.TitleName, origTitle *string) {
	en := strings.TrimSpace(details.EnglishTitle)
	ro := strings.TrimSpace(details.RomajiTitle)

	switch {
	case en != "":
		primary = en
	case ro != "":
		primary = ro
	default:
		primary = fmt.Sprintf("AniList %d", mediaID)
	}

	names = append(names, model.TitleName{
		Name:      primary,
		Language:  "en",
		IsPrimary: true,
	})
	if ro != "" && !strings.EqualFold(ro, primary) {
		names = append(names, model.TitleName{
			Name:     ro,
			Language: "x-romaji",
		})
	}
	switch {
	case ro != "":
		origTitle = &ro
	case en != "":
		origTitle = &en
	}
	return primary, names, origTitle
}

func entryYear(details matching.AniListDetails) int {
	if details.SeasonYear != nil && *details.SeasonYear > 0 {
		return *details.SeasonYear
	}
	return 0
}

func positiveIntPtrVal(p *int) int {
	if p == nil || *p <= 0 {
		return 0
	}
	return *p
}

func aniListEntryTimestamp(updatedAt int64, fallback time.Time) time.Time {
	if updatedAt > 0 {
		t := time.Unix(updatedAt, 0).UTC()
		if !t.IsZero() && t.Year() >= 1900 && t.Year() <= 2100 {
			return t
		}
	}
	return fallback
}

func titleDisplayName(t *model.Title, fallback string) string {
	if t != nil {
		if dn := strings.TrimSpace(t.PrimaryName()); dn != "" {
			return dn
		}
	}
	return fallback
}

func appendAniListPreview(summary *AniListInboundSummary, item AniListInboundPreviewItem) {
	if summary == nil || len(summary.PreviewItems) >= maxAniListInboundPreviews {
		return
	}
	summary.PreviewItems = append(summary.PreviewItems, item)
}
