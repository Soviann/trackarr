package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service/matching"
	"github.com/Soviann/trackarr/internal/service/notifications"
)

var (
	ErrInvalidInput       = errors.New("invalid input")
	ErrTitleNotFound      = errors.New("title not found")
	ErrSeasonNotFound     = errors.New("season not found")
	ErrEpisodeNotFound    = errors.New("episode not found")
	ErrWatchEventNotFound = errors.New("watch event not found")
)

// RewatchRequest specifies the scope and timestamp for recording a manual rewatch.
type RewatchRequest struct {
	Scope     string `json:"scope"`
	SeasonID  int64  `json:"season_id"`
	EpisodeID int64  `json:"episode_id"`
	WatchedAt string `json:"watched_at"`
}

// DeleteWatchEventResult returns the recalculated title alongside an undo snapshot.
type DeleteWatchEventResult struct {
	Title          *model.Title      `json:"title"`
	DeletedEvent   *model.WatchEvent `json:"deleted_event"`
	PreviousStatus model.TitleStatus `json:"previous_status"`
}

// RestoreWatchEventRequest restores a previously deleted watch event.
type RestoreWatchEventRequest struct {
	EpisodeID      *int64  `json:"episode_id"`
	Source         string  `json:"source"`
	CreatedAt      string  `json:"created_at"`
	RawPayload     *string `json:"raw_payload"`
	PreviousStatus *string `json:"previous_status"`
}

type LibraryService struct {
	db          *sql.DB
	titles      *repository.TitleRepository
	seasons     *repository.SeasonRepository
	episodes    *repository.EpisodeRepository
	events      *repository.WatchEventRepository
	settings    *repository.SettingRepository
	push        PushNotifier
	backfill    *BackfillService
	pipeline    *matching.Pipeline // For TMDB access during auto-complete
	eventBroker *EventBroker
}

// SetEventBroker attaches an optional SSE broker to broadcast post-commit library mutations.
func (s *LibraryService) SetEventBroker(b *EventBroker) {
	if s == nil {
		return
	}
	s.eventBroker = b
}

func (s *LibraryService) publishTitleMutated(titleID int64) {
	s.eventBroker.Publish("title.mutated", map[string]any{
		"title_id": titleID,
		"source":   "library",
	})
}

func NewLibraryService(
	db *sql.DB,
	titles *repository.TitleRepository,
	seasons *repository.SeasonRepository,
	episodes *repository.EpisodeRepository,
	events *repository.WatchEventRepository,
	settings *repository.SettingRepository,
	push PushNotifier,
	backfill *BackfillService,
	pipeline *matching.Pipeline,
) *LibraryService {
	return &LibraryService{
		db:       db,
		titles:   titles,
		seasons:  seasons,
		episodes: episodes,
		events:   events,
		settings: settings,
		push:     push,
		backfill: backfill,
		pipeline: pipeline,
	}
}

// safeRuntime safely dereferences a runtime pointer, returning 0 if nil.
func safeRuntime(r *int) int {
	if r == nil {
		return 0
	}
	return *r
}

// RatingPrompt captures the data needed to fire a rating-prompt notification
// AFTER the write transaction commits. Holding push I/O inside the tx would
// tie up the sole SQLite write connection on any push-endpoint slowness.
type RatingPrompt struct {
	TitleID int64
	Message string
}

// ToggleEpisodeWatched toggles the watched status of an episode and logs a watch event.
//
// Returns the toggled *model.Episode and a *RatingPrompt (or nils) so the
// caller can fire two post-commit actions:
//   - rating-prompt push (already-existing pattern).
//   - backfill trigger via TriggerBackfillForEpisode — backfill opens its own
//     writeDB tx, so running it inside this one deadlocks on MaxOpenConns=1.
func (s *LibraryService) ToggleEpisodeWatched(ctx context.Context, tx *sql.Tx, titleID, episodeID int64) (*model.Title, *model.Episode, *RatingPrompt, error) {
	titles := repository.NewTitleRepository(tx)
	titlesW := repository.NewTitleWriter(tx)
	episodes := repository.NewEpisodeWriter(tx)
	events := repository.NewWatchEventWriter(tx)

	ep, err := episodes.ToggleWatched(ctx, episodeID)
	if err != nil {
		return nil, nil, nil, err
	}

	if ep.Watched {
		_, _ = events.Create(ctx, &model.WatchEvent{
			TitleID:   titleID,
			EpisodeID: &episodeID,
			Source:    model.WatchEventSourceManual,
		})
	}

	title, err := titles.GetByID(titleID)
	if err != nil {
		return nil, nil, nil, err
	}

	// Update total_watch_minutes: increment if watched, decrement if unwatched.
	if title != nil {
		delta := safeRuntime(title.Runtime)
		if !ep.Watched {
			delta = -delta
		}
		newTotal := title.TotalWatchMinutes + delta
		if newTotal < 0 {
			newTotal = 0
		}
		update := repository.TitleUpdate{TotalWatchMinutes: &newTotal}
		if !ep.Watched && title.Status == model.TitleStatusCompleted {
			watching := model.TitleStatusWatching
			update.Status = &watching
		} else if ep.Watched && title.Type != model.TitleTypeMovie {
			isEndedOrCancelled := title.SeriesStatus != nil &&
				(*title.SeriesStatus == model.SeriesStatusEnded || *title.SeriesStatus == model.SeriesStatusCancelled)
			if isEndedOrCancelled {
				hasUnwatched, err := titles.HasUnwatchedEpisodes(titleID)
				if err == nil && !hasUnwatched {
					completed := model.TitleStatusCompleted
					update.Status = &completed
				} else if title.Status == model.TitleStatusPlanToWatch {
					watching := model.TitleStatusWatching
					update.Status = &watching
				}
			} else if title.Status == model.TitleStatusPlanToWatch {
				watching := model.TitleStatusWatching
				update.Status = &watching
			}
		}
		_ = titlesW.Update(ctx, titleID, update)
		title.TotalWatchMinutes = newTotal
		if update.Status != nil {
			title.Status = *update.Status
		}
	}

	var prompt *RatingPrompt
	if ep.Watched && title != nil {
		prompt = s.buildRatingPrompt(tx, title)
	}

	// Progress changed (watch or unwatch): push the new season state to AniList
	// so the derived CURRENT/COMPLETED/PLANNING transition reaches the remote.
	EnqueueAniListSeasonPush(ctx, tx, ep.SeasonID)

	return title, ep, prompt, nil
}

// ToggleEpisodeWatchedTx wraps ToggleEpisodeWatched in a managed database transaction.
func (s *LibraryService) ToggleEpisodeWatchedTx(ctx context.Context, titleID, episodeID int64) (*model.Title, *model.Episode, *RatingPrompt, error) {
	var (
		title  *model.Title
		ep     *model.Episode
		prompt *RatingPrompt
	)
	err := database.WithTxContext(ctx, s.db, func(tx *sql.Tx) error {
		var err error
		title, ep, prompt, err = s.ToggleEpisodeWatched(ctx, tx, titleID, episodeID)
		return err
	})
	if err == nil {
		s.publishTitleMutated(titleID)
	}
	return title, ep, prompt, err
}

// TriggerBackfillForEpisode is the post-commit half of ToggleEpisodeWatched:
// fires previous-episode backfill only when watching forward (never on
// unwatch). Safe to call with nil ep.
//
// Callers MUST invoke this after the write transaction has committed —
// BackfillForEpisode opens its own writeDB tx and will deadlock if called
// inside another one.
func (s *LibraryService) TriggerBackfillForEpisode(ctx context.Context, titleID int64, ep *model.Episode) {
	if s.backfill == nil || ep == nil || !ep.Watched {
		return
	}
	s.backfill.BackfillForEpisode(ctx, titleID, ep)
}

// MarkEpisodesWatched marks multiple episodes as watched and logs watch events.
// Returns a *RatingPrompt (or nil) so the caller can fire the push AFTER commit.
//
// seasonIDs is an optional hint: when non-nil, it bypasses the
// distinctSeasonIDs lookup inside the write transaction. The Plex scrobble
// hot path always operates on one episode whose season is already loaded —
// passing the hint avoids a SELECT inside the only writeDB connection.
// Pass nil when the caller does not already know the season IDs (manual
// batch-watch flow).
func (s *LibraryService) MarkEpisodesWatched(ctx context.Context, tx *sql.Tx, titleID int64, episodeIDs []int64, seasonIDs []int64, source model.WatchEventSource, rawPayload *string) (*model.Title, *RatingPrompt, error) {
	titles := repository.NewTitleRepository(tx)
	titlesW := repository.NewTitleWriter(tx)
	episodes := repository.NewEpisodeWriter(tx)
	events := repository.NewWatchEventWriter(tx)

	now := time.Now().UTC()
	if err := episodes.BatchMarkWatched(ctx, episodeIDs, now); err != nil {
		return nil, nil, err
	}

	watchEvents := make([]model.WatchEvent, len(episodeIDs))
	for i, epID := range episodeIDs {
		watchEvents[i] = model.WatchEvent{
			TitleID:    titleID,
			EpisodeID:  &epID,
			Source:     source,
			RawPayload: rawPayload,
		}
	}
	if err := events.BatchCreate(ctx, watchEvents); err != nil {
		log.Printf("library: batch create watch events for title %d: %v", titleID, err)
	}

	title, err := titles.GetByID(titleID)
	if err != nil {
		return nil, nil, err
	}
	var prompt *RatingPrompt
	if title != nil {
		// Increment total_watch_minutes by runtime × number of newly watched episodes.
		newTotal := title.TotalWatchMinutes + safeRuntime(title.Runtime)*len(episodeIDs)
		update := repository.TitleUpdate{TotalWatchMinutes: &newTotal}
		if title.Type != model.TitleTypeMovie {
			isEndedOrCancelled := title.SeriesStatus != nil &&
				(*title.SeriesStatus == model.SeriesStatusEnded || *title.SeriesStatus == model.SeriesStatusCancelled)
			if isEndedOrCancelled {
				hasUnwatched, err := titles.HasUnwatchedEpisodes(titleID)
				if err == nil && !hasUnwatched {
					completed := model.TitleStatusCompleted
					update.Status = &completed
				} else if title.Status == model.TitleStatusPlanToWatch {
					watching := model.TitleStatusWatching
					update.Status = &watching
				}
			} else if title.Status == model.TitleStatusPlanToWatch {
				watching := model.TitleStatusWatching
				update.Status = &watching
			}
		}
		if err := titlesW.Update(ctx, titleID, update); err != nil {
			log.Printf("library: update title for %d: %v", titleID, err)
		}
		title.TotalWatchMinutes = newTotal
		if update.Status != nil {
			title.Status = *update.Status
		}
		prompt = s.buildRatingPrompt(tx, title)
	}

	// Push one task per distinct season in the batch. Plex scrobbles pass a
	// single episode at a time, but manual batch-watch can span multiple
	// seasons when the user catches up on backlogs.
	pushSeasonIDs := seasonIDs
	if pushSeasonIDs == nil {
		pushSeasonIDs = distinctSeasonIDs(ctx, tx, episodeIDs)
	}
	for _, seasonID := range pushSeasonIDs {
		EnqueueAniListSeasonPush(ctx, tx, seasonID)
	}

	return title, prompt, nil
}

// MarkEpisodesWatchedTx wraps MarkEpisodesWatched in a managed database transaction.
func (s *LibraryService) MarkEpisodesWatchedTx(ctx context.Context, titleID int64, episodeIDs []int64, seasonIDs []int64, source model.WatchEventSource, rawPayload *string) (*model.Title, *RatingPrompt, error) {
	var (
		title  *model.Title
		prompt *RatingPrompt
	)
	err := database.WithTxContext(ctx, s.db, func(tx *sql.Tx) error {
		var err error
		title, prompt, err = s.MarkEpisodesWatched(ctx, tx, titleID, episodeIDs, seasonIDs, source, rawPayload)
		return err
	})
	if err == nil {
		s.publishTitleMutated(titleID)
	}
	return title, prompt, err
}

// MarkEpisodesUnwatched marks multiple episodes as unwatched and resets their watched status.
func (s *LibraryService) MarkEpisodesUnwatched(ctx context.Context, tx *sql.Tx, titleID int64, episodeIDs []int64, seasonIDs []int64) (*model.Title, error) {
	titles := repository.NewTitleRepository(tx)
	titlesW := repository.NewTitleWriter(tx)
	episodes := repository.NewEpisodeWriter(tx)

	if err := episodes.BatchMarkUnwatched(ctx, episodeIDs); err != nil {
		return nil, err
	}

	title, err := titles.GetByID(titleID)
	if err != nil {
		return nil, err
	}
	if title != nil {
		decrement := safeRuntime(title.Runtime) * len(episodeIDs)
		newTotal := title.TotalWatchMinutes - decrement
		if newTotal < 0 {
			newTotal = 0
		}
		update := repository.TitleUpdate{TotalWatchMinutes: &newTotal}
		if title.Status == model.TitleStatusCompleted {
			watching := model.TitleStatusWatching
			update.Status = &watching
		}
		if err := titlesW.Update(ctx, titleID, update); err != nil {
			log.Printf("library: update title for %d: %v", titleID, err)
		}
		title.TotalWatchMinutes = newTotal
		if update.Status != nil {
			title.Status = *update.Status
		}
	}

	pushSeasonIDs := seasonIDs
	if pushSeasonIDs == nil {
		pushSeasonIDs = distinctSeasonIDs(ctx, tx, episodeIDs)
	}
	for _, seasonID := range pushSeasonIDs {
		EnqueueAniListSeasonPush(ctx, tx, seasonID)
	}

	return title, nil
}

// MarkEpisodesUnwatchedTx wraps MarkEpisodesUnwatched in a managed database transaction.
func (s *LibraryService) MarkEpisodesUnwatchedTx(ctx context.Context, titleID int64, episodeIDs []int64, seasonIDs []int64) (*model.Title, error) {
	var title *model.Title
	err := database.WithTxContext(ctx, s.db, func(tx *sql.Tx) error {
		var err error
		title, err = s.MarkEpisodesUnwatched(ctx, tx, titleID, episodeIDs, seasonIDs)
		return err
	})
	if err == nil {
		s.publishTitleMutated(titleID)
	}
	return title, err
}

// MarkMovieWatched marks a movie title as completed and logs a watch event.
// Returns a *RatingPrompt (or nil) so the caller can fire the push AFTER commit.
func (s *LibraryService) MarkMovieWatched(ctx context.Context, tx *sql.Tx, titleID int64, source model.WatchEventSource, rawPayload *string) (*RatingPrompt, error) {
	titles := repository.NewTitleRepository(tx)
	titlesW := repository.NewTitleWriter(tx)
	events := repository.NewWatchEventWriter(tx)

	// Fetch title first to get runtime for watchtime calculation.
	title, err := titles.GetByID(titleID)
	if err != nil {
		return nil, err
	}

	completedStatus := model.TitleStatusCompleted
	newTotal := title.TotalWatchMinutes + safeRuntime(title.Runtime)
	if err := titlesW.Update(ctx, titleID, repository.TitleUpdate{Status: &completedStatus, TotalWatchMinutes: &newTotal}); err != nil {
		return nil, err
	}

	_, _ = events.Create(ctx, &model.WatchEvent{
		TitleID:    titleID,
		Source:     source,
		RawPayload: rawPayload,
	})

	title.TotalWatchMinutes = newTotal
	// Webhook-driven movie scrobbles never hit the PATCH handler, so we enqueue
	// the AniList push here. PushMovieState short-circuits on non-AniList or
	// non-anime titles, but pre-filtering avoids creating throwaway tasks.
	if title.IsAnime && title.AniListID != nil && *title.AniListID != 0 {
		EnqueueAniListMoviePush(ctx, tx, titleID)
	}
	return s.buildRatingPrompt(tx, title), nil
}

// SendRatingPrompt fires a rating-prompt push notification. Must be called
// AFTER any enclosing write transaction has committed so a slow push endpoint
// cannot hold the sole SQLite write connection. Safe to call with nil. The
// ctx is only used to scope the Unsubscribe that runs when the push endpoint
// reports the subscription as gone (410); push delivery itself is always
// bounded by pushHTTPClient's 5s timeout.
func (s *LibraryService) SendRatingPrompt(ctx context.Context, p *RatingPrompt) {
	if p == nil || s.push == nil {
		return
	}
	notifCtx := notifications.WithEvent(ctx, notifications.EventRatingPrompt)
	if err := s.push.SendNotification(notifCtx, "Trackarr", p.Message, fmt.Sprintf("/title/%d", p.TitleID)); err != nil {
		log.Printf("rating prompt push failed: %v", err)
	}
}

// buildRatingPrompt inspects a title and returns a RatingPrompt if a rating
// notification should fire. Read-only DB access; performs no I/O.
func (s *LibraryService) buildRatingPrompt(db database.DBTX, title *model.Title) *RatingPrompt {
	if title.MyRating != nil {
		return nil
	}

	settings := repository.NewSettingRepository(db)
	if !IsNotificationEnabled(settings, NotifRatingPrompt) {
		return nil
	}

	if title.Type == model.TitleTypeMovie {
		if title.Status != model.TitleStatusCompleted {
			return nil
		}
		return &RatingPrompt{
			TitleID: title.ID,
			Message: FormatRatingPromptMovie(settings, title.PrimaryName()),
		}
	}

	for _, season := range title.Seasons {
		if len(season.Episodes) == 0 {
			continue
		}
		allWatched := true
		for _, ep := range season.Episodes {
			if !ep.Watched {
				allWatched = false
				break
			}
		}
		if allWatched {
			return &RatingPrompt{
				TitleID: title.ID,
				Message: FormatRatingPromptSeason(settings, title.PrimaryName(), season.SeasonNumber),
			}
		}
	}

	return nil
}

// EnqueueAniListSeasonPush schedules a per-season AniList push within the
// caller's transaction. Errors are logged and swallowed — the task queue is
// a best-effort propagation layer, never the source of truth.
func EnqueueAniListSeasonPush(ctx context.Context, tx *sql.Tx, seasonID int64) {
	payload, err := json.Marshal(AniListPushSeasonPayload{SeasonID: seasonID})
	if err != nil {
		log.Printf("library: marshal anilist push payload for season %d: %v", seasonID, err)
		return
	}
	if _, err := repository.NewTaskWriter(tx).Enqueue(ctx, model.TaskTypeAniListPushSeason, string(payload), nil); err != nil {
		log.Printf("library: enqueue anilist push for season %d: %v", seasonID, err)
	}
}

// EnqueueAniListMoviePush schedules a per-movie AniList push (anime movies
// only — guard at the call site).
func EnqueueAniListMoviePush(ctx context.Context, tx *sql.Tx, titleID int64) {
	payload, err := json.Marshal(AniListPushMoviePayload{TitleID: titleID})
	if err != nil {
		log.Printf("library: marshal anilist push payload for movie %d: %v", titleID, err)
		return
	}
	if _, err := repository.NewTaskWriter(tx).Enqueue(ctx, model.TaskTypeAniListPushMovie, string(payload), nil); err != nil {
		log.Printf("library: enqueue anilist push for movie %d: %v", titleID, err)
	}
}

// distinctSeasonIDs returns the distinct season_id values of the given
// episodes. Batch watches can span multiple seasons (catch-up scenarios), so
// we must emit one push task per season — enqueueing duplicates would be
// wasted work.
func distinctSeasonIDs(ctx context.Context, tx *sql.Tx, episodeIDs []int64) []int64 {
	if len(episodeIDs) == 0 {
		return nil
	}
	const chunkSize = 500
	seen := make(map[int64]struct{})
	var ids []int64
	for start := 0; start < len(episodeIDs); start += chunkSize {
		end := start + chunkSize
		if end > len(episodeIDs) {
			end = len(episodeIDs)
		}
		chunk := episodeIDs[start:end]

		placeholders := make([]string, len(chunk))
		args := make([]any, len(chunk))
		for i, id := range chunk {
			placeholders[i] = "?"
			args[i] = id
		}
		query := fmt.Sprintf(`SELECT DISTINCT season_id FROM episodes WHERE id IN (%s)`, strings.Join(placeholders, ","))
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			log.Printf("library: query distinct season ids: %v", err)
			continue
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				log.Printf("library: scan distinct season id: %v", err)
				continue
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			log.Printf("library: iterate distinct season ids: %v", err)
		}
		if err := rows.Close(); err != nil {
			log.Printf("library: close distinct season ids rows: %v", err)
		}
	}
	return ids
}

// CheckAutoComplete checks if a series should be marked completed based on the
// last watched episode. Runs AFTER the scrobble transaction commits (TMDB HTTP
// out of the write path), so it takes the pool handle and opens its own tx.
func (s *LibraryService) CheckAutoComplete(ctx context.Context, db *sql.DB, titleID int64, tmdbID int64, seasonNum, episodeNum int) error {
	if s.pipeline == nil {
		return nil
	}
	tmdbClient := s.pipeline.TMDB()
	if tmdbClient == nil {
		return nil
	}

	if completed, seriesStatus := checkSeriesCompleted(ctx, tmdbClient, tmdbID, seasonNum, episodeNum); completed {
		completedStatus := model.TitleStatusCompleted
		update := repository.TitleUpdate{Status: &completedStatus}
		if seriesStatus != nil {
			update.SeriesStatus = seriesStatus
		}
		err := database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
			return repository.NewTitleWriter(tx).Update(ctx, titleID, update)
		})
		if err == nil {
			s.publishTitleMutated(titleID)
		}
		return err
	}

	return nil
}

// checkSeriesCompleted checks if the given season/episode is the last episode
// of the last season of an ended or cancelled series (via TMDB).
func checkSeriesCompleted(ctx context.Context, tmdb *matching.TMDBClient, tmdbID int64, seasonNum, episodeNum int) (bool, *model.SeriesStatus) {
	details, err := tmdb.GetTVDetails(ctx, tmdbID)
	if err != nil {
		return false, nil
	}

	// Check series status — only auto-complete for ended/cancelled
	seriesStatus := mapTMDBSeriesStatus(details)
	if seriesStatus == nil {
		return false, nil
	}
	if *seriesStatus != model.SeriesStatusEnded && *seriesStatus != model.SeriesStatusCancelled {
		return false, nil
	}

	// Find the last season (highest number, excluding specials S00)
	lastSeasonNum := 0
	lastSeasonEpisodeCount := 0
	for _, s := range details.Seasons {
		if s.SeasonNumber == 0 {
			continue
		}
		if s.SeasonNumber > lastSeasonNum {
			lastSeasonNum = s.SeasonNumber
			lastSeasonEpisodeCount = s.EpisodeCount
		}
	}

	if lastSeasonNum == 0 || lastSeasonEpisodeCount == 0 {
		return false, nil
	}

	return seasonNum == lastSeasonNum && episodeNum == lastSeasonEpisodeCount, seriesStatus
}

// ParseWatchTimestamp parses a date-only ("2006-01-02", normalized to noon UTC)
// or RFC3339/RFC3339Nano timestamp (converted to UTC).
func ParseWatchTimestamp(raw string) (time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, fmt.Errorf("%w: timestamp is required", ErrInvalidInput)
	}
	if len(trimmed) == len("2006-01-02") {
		t, err := time.Parse("2006-01-02", trimmed)
		if err != nil {
			return time.Time{}, fmt.Errorf("%w: invalid date format", ErrInvalidInput)
		}
		if t.IsZero() {
			return time.Time{}, fmt.Errorf("%w: zero date not allowed", ErrInvalidInput)
		}
		return time.Date(t.Year(), t.Month(), t.Day(), 12, 0, 0, 0, time.UTC), nil
	}
	t, err := time.Parse(time.RFC3339Nano, trimmed)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: invalid timestamp format", ErrInvalidInput)
	}
	utc := t.UTC()
	if utc.IsZero() {
		return time.Time{}, fmt.Errorf("%w: zero timestamp not allowed", ErrInvalidInput)
	}
	return utc, nil
}

func isValidWatchEventSource(s model.WatchEventSource) bool {
	switch s {
	case model.WatchEventSourcePlex,
		model.WatchEventSourceJellyfin,
		model.WatchEventSourceEmby,
		model.WatchEventSourceSimkl,
		model.WatchEventSourceManual,
		model.WatchEventSourceBackfill:
		return true
	default:
		return false
	}
}

func titleWatchBoundsUpdate(title *model.Title, newTotal int, watchedAt time.Time) repository.TitleUpdate {
	update := repository.TitleUpdate{
		TotalWatchMinutes: &newTotal,
	}
	if title.FirstWatchedAt == nil || watchedAt.Before(*title.FirstWatchedAt) {
		t := watchedAt
		update.FirstWatchedAt = &t
	}
	if title.LastWatchedAt == nil || watchedAt.After(*title.LastWatchedAt) {
		t := watchedAt
		update.LastWatchedAt = &t
	}
	return update
}

// RecordRewatch records a manual rewatch for a completed movie or series/anime
// within the caller's transaction and returns the refreshed title.
func (s *LibraryService) RecordRewatch(ctx context.Context, tx *sql.Tx, titleID int64, req RewatchRequest) (*model.Title, error) {
	watchedAt := time.Now().UTC()
	if req.WatchedAt != "" {
		var err error
		watchedAt, err = ParseWatchTimestamp(req.WatchedAt)
		if err != nil {
			return nil, err
		}
	}

	titleRepo := repository.NewTitleRepository(tx)
	title, err := titleRepo.GetByID(titleID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrTitleNotFound
		}
		return nil, err
	}
	if title.Status != model.TitleStatusCompleted {
		return nil, fmt.Errorf("%w: only completed titles can be rewatched", ErrInvalidInput)
	}

	scope := strings.TrimSpace(req.Scope)
	eventsW := repository.NewWatchEventWriter(tx)
	titlesW := repository.NewTitleWriter(tx)

	if title.Type == model.TitleTypeMovie {
		if scope != "" && scope != "movie" {
			return nil, fmt.Errorf("%w: invalid rewatch scope %q for movie", ErrInvalidInput, req.Scope)
		}
		if _, err := eventsW.Create(ctx, &model.WatchEvent{
			TitleID:   titleID,
			EpisodeID: nil,
			Source:    model.WatchEventSourceManual,
			CreatedAt: watchedAt,
		}); err != nil {
			return nil, err
		}
		newTotal := title.TotalWatchMinutes + safeRuntime(title.Runtime)
		if err := titlesW.Update(ctx, titleID, titleWatchBoundsUpdate(title, newTotal, watchedAt)); err != nil {
			return nil, err
		}
		return titleRepo.GetByID(titleID)
	}

	if scope == "" {
		scope = "series"
	}

	epRepo := repository.NewEpisodeRepository(tx)
	seasonRepo := repository.NewSeasonRepository(tx)
	var targeted []model.Episode

	switch scope {
	case "series":
		targeted, err = epRepo.ListRewatchableByTitleID(ctx, titleID)
		if err != nil {
			return nil, err
		}
	case "season":
		if req.SeasonID <= 0 {
			return nil, fmt.Errorf("%w: season_id is required for season rewatch", ErrInvalidInput)
		}
		season, err := seasonRepo.GetByID(req.SeasonID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, ErrSeasonNotFound
			}
			return nil, err
		}
		if season.TitleID != titleID {
			return nil, ErrSeasonNotFound
		}
		targeted, err = epRepo.ListRewatchableBySeasonID(ctx, titleID, req.SeasonID)
		if err != nil {
			return nil, err
		}
	case "episode":
		if req.EpisodeID <= 0 {
			return nil, fmt.Errorf("%w: episode_id is required for episode rewatch", ErrInvalidInput)
		}
		ep, err := epRepo.GetByIDAndTitleID(ctx, req.EpisodeID, titleID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, ErrEpisodeNotFound
			}
			return nil, err
		}
		targeted = []model.Episode{*ep}
	default:
		return nil, fmt.Errorf("%w: invalid rewatch scope %q", ErrInvalidInput, req.Scope)
	}

	if len(targeted) == 0 {
		return nil, fmt.Errorf("%w: no eligible episodes to rewatch", ErrInvalidInput)
	}

	epIDs := make([]int64, len(targeted))
	watchEvents := make([]model.WatchEvent, len(targeted))
	for i, ep := range targeted {
		epID := ep.ID
		epIDs[i] = epID
		watchEvents[i] = model.WatchEvent{
			TitleID:   titleID,
			EpisodeID: &epID,
			Source:    model.WatchEventSourceManual,
			CreatedAt: watchedAt,
		}
	}

	if err := eventsW.BatchCreate(ctx, watchEvents); err != nil {
		return nil, err
	}
	if err := repository.NewEpisodeWriter(tx).MarkRewatchedBatch(ctx, epIDs, watchedAt); err != nil {
		return nil, err
	}

	newTotal := title.TotalWatchMinutes + len(targeted)*safeRuntime(title.Runtime)
	if err := titlesW.Update(ctx, titleID, titleWatchBoundsUpdate(title, newTotal, watchedAt)); err != nil {
		return nil, err
	}

	return titleRepo.GetByID(titleID)
}

// RecordRewatchTx wraps RecordRewatch in a managed database transaction.
func (s *LibraryService) RecordRewatchTx(ctx context.Context, titleID int64, req RewatchRequest) (*model.Title, error) {
	var title *model.Title
	err := database.WithTxContext(ctx, s.db, func(tx *sql.Tx) error {
		var err error
		title, err = s.RecordRewatch(ctx, tx, titleID, req)
		return err
	})
	if err == nil {
		s.publishTitleMutated(titleID)
	}
	return title, err
}

// UpdateWatchEventDate updates a watch event's created_at timestamp within tx and
// recalculates affected episode and title first/last watch timestamps.
func (s *LibraryService) UpdateWatchEventDate(ctx context.Context, tx *sql.Tx, titleID, eventID int64, rawCreatedAt string) (*model.Title, error) {
	createdAt, err := ParseWatchTimestamp(rawCreatedAt)
	if err != nil {
		return nil, err
	}

	eventRepo := repository.NewWatchEventRepository(tx)
	ev, err := eventRepo.GetByIDAndTitleID(ctx, eventID, titleID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrWatchEventNotFound
		}
		return nil, err
	}

	updated, err := repository.NewWatchEventWriter(tx).UpdateCreatedAt(ctx, eventID, titleID, createdAt)
	if err != nil {
		return nil, err
	}
	if !updated {
		return nil, ErrWatchEventNotFound
	}

	if ev.EpisodeID != nil {
		_, minAt, maxAt, err := eventRepo.SummarizeByEpisodeID(ctx, *ev.EpisodeID)
		if err != nil {
			return nil, err
		}
		if err := repository.NewEpisodeWriter(tx).SyncWatchState(ctx, *ev.EpisodeID, true, minAt, maxAt); err != nil {
			return nil, err
		}
	}

	if err := repository.NewTitleWriter(tx).WatchTimestampsRecalc(ctx, titleID); err != nil {
		return nil, err
	}

	return repository.NewTitleRepository(tx).GetByID(titleID)
}

// UpdateWatchEventDateTx wraps UpdateWatchEventDate in a managed database transaction.
func (s *LibraryService) UpdateWatchEventDateTx(ctx context.Context, titleID, eventID int64, rawCreatedAt string) (*model.Title, error) {
	var title *model.Title
	err := database.WithTxContext(ctx, s.db, func(tx *sql.Tx) error {
		var err error
		title, err = s.UpdateWatchEventDate(ctx, tx, titleID, eventID, rawCreatedAt)
		return err
	})
	if err == nil {
		s.publishTitleMutated(titleID)
	}
	return title, err
}

// DeleteWatchEvent deletes a watch event within tx, updates episode watched state
// and series completion status when an episode's sole event is removed (while
// preserving completed status on movies), and recalculates title watch stats.
func (s *LibraryService) DeleteWatchEvent(ctx context.Context, tx *sql.Tx, titleID, eventID int64) (*DeleteWatchEventResult, error) {
	titleRepo := repository.NewTitleRepository(tx)
	title, err := titleRepo.GetByID(titleID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrTitleNotFound
		}
		return nil, err
	}

	eventRepo := repository.NewWatchEventRepository(tx)
	ev, err := eventRepo.GetByIDAndTitleID(ctx, eventID, titleID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrWatchEventNotFound
		}
		return nil, err
	}
	previousStatus := title.Status

	deleted, err := repository.NewWatchEventWriter(tx).Delete(ctx, eventID, titleID)
	if err != nil {
		return nil, err
	}
	if !deleted {
		return nil, ErrWatchEventNotFound
	}

	titlesW := repository.NewTitleWriter(tx)

	if ev.EpisodeID != nil {
		count, minAt, maxAt, err := eventRepo.SummarizeByEpisodeID(ctx, *ev.EpisodeID)
		if err != nil {
			return nil, err
		}
		epWriter := repository.NewEpisodeWriter(tx)
		if count > 0 {
			if err := epWriter.SyncWatchState(ctx, *ev.EpisodeID, true, minAt, maxAt); err != nil {
				return nil, err
			}
		} else {
			if err := epWriter.SyncWatchState(ctx, *ev.EpisodeID, false, nil, nil); err != nil {
				return nil, err
			}
			if title.Type != model.TitleTypeMovie && title.Status == model.TitleStatusCompleted {
				watching := model.TitleStatusWatching
				if err := titlesW.Update(ctx, titleID, repository.TitleUpdate{Status: &watching}); err != nil {
					return nil, err
				}
			}
			ep, epErr := repository.NewEpisodeRepository(tx).GetByIDAndTitleID(ctx, *ev.EpisodeID, titleID)
			if epErr == nil && ep != nil {
				EnqueueAniListSeasonPush(ctx, tx, ep.SeasonID)
			} else if epErr != nil && !errors.Is(epErr, sql.ErrNoRows) {
				return nil, epErr
			}
		}
	}

	if err := titlesW.WatchStatsRecalc(ctx, titleID); err != nil {
		return nil, err
	}

	updatedTitle, err := titleRepo.GetByID(titleID)
	if err != nil {
		return nil, err
	}

	return &DeleteWatchEventResult{
		Title:          updatedTitle,
		DeletedEvent:   ev,
		PreviousStatus: previousStatus,
	}, nil
}

// DeleteWatchEventTx wraps DeleteWatchEvent in a managed database transaction.
func (s *LibraryService) DeleteWatchEventTx(ctx context.Context, titleID, eventID int64) (*DeleteWatchEventResult, error) {
	var res *DeleteWatchEventResult
	err := database.WithTxContext(ctx, s.db, func(tx *sql.Tx) error {
		var err error
		res, err = s.DeleteWatchEvent(ctx, tx, titleID, eventID)
		return err
	})
	if err == nil {
		s.publishTitleMutated(titleID)
	}
	return res, err
}

// RestoreWatchEvent re-inserts a deleted watch event within tx, restores episode
// watch state and series completion status when applicable, and recalculates
// title watch stats.
func (s *LibraryService) RestoreWatchEvent(ctx context.Context, tx *sql.Tx, titleID int64, req RestoreWatchEventRequest) (*model.Title, error) {
	source := model.WatchEventSource(strings.TrimSpace(req.Source))
	if !isValidWatchEventSource(source) {
		return nil, fmt.Errorf("%w: invalid watch event source %q", ErrInvalidInput, req.Source)
	}
	createdAt, err := ParseWatchTimestamp(req.CreatedAt)
	if err != nil {
		return nil, err
	}

	titleRepo := repository.NewTitleRepository(tx)
	title, err := titleRepo.GetByID(titleID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrTitleNotFound
		}
		return nil, err
	}

	var ep *model.Episode
	if req.EpisodeID != nil {
		if *req.EpisodeID <= 0 {
			return nil, fmt.Errorf("%w: invalid episode_id", ErrInvalidInput)
		}
		if title.Type == model.TitleTypeMovie {
			return nil, fmt.Errorf("%w: movie cannot restore episode watch event", ErrInvalidInput)
		}
		ep, err = repository.NewEpisodeRepository(tx).GetByIDAndTitleID(ctx, *req.EpisodeID, titleID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, ErrEpisodeNotFound
			}
			return nil, err
		}
	}

	if _, err := repository.NewWatchEventWriter(tx).Create(ctx, &model.WatchEvent{
		TitleID:    titleID,
		EpisodeID:  req.EpisodeID,
		Source:     source,
		RawPayload: req.RawPayload,
		CreatedAt:  createdAt,
	}); err != nil {
		return nil, err
	}

	titlesW := repository.NewTitleWriter(tx)

	if ep != nil {
		_, minAt, maxAt, err := repository.NewWatchEventRepository(tx).SummarizeByEpisodeID(ctx, ep.ID)
		if err != nil {
			return nil, err
		}
		if err := repository.NewEpisodeWriter(tx).SyncWatchState(ctx, ep.ID, true, minAt, maxAt); err != nil {
			return nil, err
		}
		EnqueueAniListSeasonPush(ctx, tx, ep.SeasonID)

		if title.Type != model.TitleTypeMovie && title.Status == model.TitleStatusWatching {
			hasUnwatched, err := titleRepo.HasUnwatchedEpisodes(titleID)
			if err != nil {
				return nil, err
			}
			if !hasUnwatched {
				prevCompleted := req.PreviousStatus != nil && *req.PreviousStatus == string(model.TitleStatusCompleted)
				isEndedOrCancelled := title.SeriesStatus != nil &&
					(*title.SeriesStatus == model.SeriesStatusEnded || *title.SeriesStatus == model.SeriesStatusCancelled)
				if prevCompleted || isEndedOrCancelled {
					completed := model.TitleStatusCompleted
					if err := titlesW.Update(ctx, titleID, repository.TitleUpdate{Status: &completed}); err != nil {
						return nil, err
					}
				}
			}
		}
	}

	if err := titlesW.WatchStatsRecalc(ctx, titleID); err != nil {
		return nil, err
	}

	return titleRepo.GetByID(titleID)
}

// RestoreWatchEventTx wraps RestoreWatchEvent in a managed database transaction.
func (s *LibraryService) RestoreWatchEventTx(ctx context.Context, titleID int64, req RestoreWatchEventRequest) (*model.Title, error) {
	var title *model.Title
	err := database.WithTxContext(ctx, s.db, func(tx *sql.Tx) error {
		var err error
		title, err = s.RestoreWatchEvent(ctx, tx, titleID, req)
		return err
	})
	if err == nil {
		s.publishTitleMutated(titleID)
	}
	return title, err
}
