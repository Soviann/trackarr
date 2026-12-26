package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
)

// EpisodeWriter performs write operations on episodes within a caller-owned
// transaction. Accepting only *sql.Tx makes "write to the pool without a
// transaction" a compile-time error — the same class of bug that used to
// surface as SQLite BUSY deadlocks or partially-applied multi-statement writes.
type EpisodeWriter struct {
	tx *sql.Tx
}

func NewEpisodeWriter(tx *sql.Tx) *EpisodeWriter {
	database.MarkTxDirty(tx, database.TagTitles, database.TagStats, database.TagCalendar)
	return &EpisodeWriter{tx: tx}
}

// GetOrCreate returns the episode for the given season and number, creating
// it if needed. The row is read inside the caller's transaction so the insert
// never races a concurrent writer.
func (w *EpisodeWriter) GetOrCreate(ctx context.Context, seasonID int64, episodeNumber int) (*model.Episode, error) {
	var e model.Episode
	err := w.tx.QueryRowContext(ctx,
		`SELECT id, season_id, episode, name, air_date, watched, first_watched_at, last_watched_at, downloaded_at, external_source_id FROM episodes WHERE season_id = ? AND episode = ?`,
		seasonID, episodeNumber,
	).Scan(&e.ID, &e.SeasonID, &e.Episode, &e.Name, &e.AirDate, &e.Watched, &e.FirstWatchedAt, &e.LastWatchedAt, &e.DownloadedAt, &e.ExternalSourceID)
	if err == nil {
		return &e, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("get episode: %w", err)
	}

	res, err := w.tx.ExecContext(ctx, `INSERT INTO episodes (season_id, episode) VALUES (?, ?)`, seasonID, episodeNumber)
	if err != nil {
		return nil, fmt.Errorf("create episode: %w", err)
	}

	id, _ := res.LastInsertId()
	return &model.Episode{ID: id, SeasonID: seasonID, Episode: episodeNumber}, nil
}

func (w *EpisodeWriter) ToggleWatched(ctx context.Context, id int64) (*model.Episode, error) {
	var e model.Episode
	err := w.tx.QueryRowContext(ctx,
		`UPDATE episodes
		 SET watched = CASE WHEN watched = 1 THEN 0 ELSE 1 END,
		     first_watched_at = CASE WHEN watched = 1 THEN NULL ELSE COALESCE(first_watched_at, ?) END,
		     last_watched_at  = CASE WHEN watched = 1 THEN NULL ELSE ? END
		 WHERE id = ?
		 RETURNING id, season_id, episode, name, air_date, watched, first_watched_at, last_watched_at, downloaded_at, external_source_id`,
		time.Now().UTC(), time.Now().UTC(), id,
	).Scan(&e.ID, &e.SeasonID, &e.Episode, &e.Name, &e.AirDate, &e.Watched, &e.FirstWatchedAt, &e.LastWatchedAt, &e.DownloadedAt, &e.ExternalSourceID)
	if err != nil {
		return nil, fmt.Errorf("toggle episode: %w", err)
	}
	return &e, nil
}

// MarkDownloaded updates the downloaded_at timestamp of an episode.
func (w *EpisodeWriter) MarkDownloaded(ctx context.Context, id int64, downloadedAt time.Time) error {
	_, err := w.tx.ExecContext(ctx, `UPDATE episodes SET downloaded_at = ? WHERE id = ?`, downloadedAt.Format("2006-01-02 15:04:05"), id)
	if err != nil {
		return fmt.Errorf("mark episode downloaded: %w", err)
	}
	return nil
}

// MarkDownloadedBySeasonAndEpisode marks an episode downloaded given a title ID, season number, and episode number.
func (w *EpisodeWriter) MarkDownloadedBySeasonAndEpisode(ctx context.Context, titleID int64, seasonNumber int, episodeNumber int, downloadedAt time.Time) (*model.Episode, error) {
	var seasonID int64
	err := w.tx.QueryRowContext(ctx, `SELECT id FROM seasons WHERE title_id = ? AND season_number = ?`, titleID, seasonNumber).Scan(&seasonID)
	if err != nil {
		return nil, fmt.Errorf("find season for title %d s%d: %w", titleID, seasonNumber, err)
	}
	ep, err := w.GetOrCreate(ctx, seasonID, episodeNumber)
	if err != nil {
		return nil, fmt.Errorf("get or create episode s%de%d: %w", seasonNumber, episodeNumber, err)
	}
	if err := w.MarkDownloaded(ctx, ep.ID, downloadedAt); err != nil {
		return nil, err
	}
	ep.DownloadedAt = &downloadedAt
	return ep, nil
}

// ClearDownloadedBySeasonAndEpisode clears downloaded_at for a specific episode if it exists.
func (w *EpisodeWriter) ClearDownloadedBySeasonAndEpisode(ctx context.Context, titleID int64, seasonNumber int, episodeNumber int) error {
	_, err := w.tx.ExecContext(ctx, `
		UPDATE episodes
		SET downloaded_at = NULL
		WHERE episode = ?
		  AND season_id IN (SELECT id FROM seasons WHERE title_id = ? AND season_number = ?)`,
		episodeNumber, titleID, seasonNumber,
	)
	if err != nil {
		return fmt.Errorf("clear episode downloaded_at for title %d s%de%d: %w", titleID, seasonNumber, episodeNumber, err)
	}
	return nil
}

// ClearDownloadedForTitle clears downloaded_at for all episodes belonging to a title.
func (w *EpisodeWriter) ClearDownloadedForTitle(ctx context.Context, titleID int64) error {
	_, err := w.tx.ExecContext(ctx, `
		UPDATE episodes
		SET downloaded_at = NULL
		WHERE season_id IN (SELECT id FROM seasons WHERE title_id = ?)`,
		titleID,
	)
	if err != nil {
		return fmt.Errorf("clear episodes downloaded_at for title %d: %w", titleID, err)
	}
	return nil
}

func (w *EpisodeWriter) BatchMarkWatched(ctx context.Context, ids []int64, watchedAt time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	ts := watchedAt.UTC()
	const chunkSize = 500
	for start := 0; start < len(ids); start += chunkSize {
		end := start + chunkSize
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]

		placeholders := make([]string, len(chunk))
		args := make([]any, 0, len(chunk)+2)
		args = append(args, ts, ts)
		for i, id := range chunk {
			placeholders[i] = "?"
			args = append(args, id)
		}
		query := fmt.Sprintf(
			`UPDATE episodes
			 SET watched = 1,
			     first_watched_at = CASE WHEN first_watched_at IS NULL THEN ? ELSE first_watched_at END,
			     last_watched_at  = ?
			 WHERE id IN (%s)`,
			strings.Join(placeholders, ","),
		)
		if _, err := w.tx.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("batch mark watched: %w", err)
		}
	}
	return nil
}

// MarkRewatchedBatch marks the given episodes as watched at watchedAt, expanding
// first_watched_at earlier if NULL or watchedAt < first_watched_at and expanding
// last_watched_at later if NULL or watchedAt > last_watched_at.
func (w *EpisodeWriter) MarkRewatchedBatch(ctx context.Context, ids []int64, watchedAt time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	if watchedAt.IsZero() {
		watchedAt = time.Now().UTC()
	}
	ts := watchedAt.UTC().Format(sqliteDateTimeFormat)

	const chunkSize = 500
	for start := 0; start < len(ids); start += chunkSize {
		end := start + chunkSize
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]

		placeholders := make([]string, len(chunk))
		args := make([]any, 0, len(chunk)+4)
		args = append(args, ts, ts, ts, ts)
		for i, id := range chunk {
			placeholders[i] = "?"
			args = append(args, id)
		}

		query := fmt.Sprintf(`
			UPDATE episodes
			SET watched = 1,
			    first_watched_at = CASE
			        WHEN first_watched_at IS NULL OR ? < COALESCE(datetime(first_watched_at), first_watched_at) THEN ?
			        ELSE first_watched_at
			    END,
			    last_watched_at = CASE
			        WHEN last_watched_at IS NULL OR ? > COALESCE(datetime(last_watched_at), last_watched_at) THEN ?
			        ELSE last_watched_at
			    END
			WHERE id IN (%s)`,
			strings.Join(placeholders, ","),
		)
		if _, err := w.tx.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("mark rewatched batch: %w", err)
		}
	}
	return nil
}

// SyncWatchState explicitly sets an episode's watched flag and first/last watch timestamps
// (storing NULL when the corresponding pointer is nil or zero).
func (w *EpisodeWriter) SyncWatchState(ctx context.Context, episodeID int64, watched bool, firstWatchedAt, lastWatchedAt *time.Time) error {
	var firstVal, lastVal any
	if firstWatchedAt != nil && !firstWatchedAt.IsZero() {
		firstVal = firstWatchedAt.UTC().Format(sqliteDateTimeFormat)
	}
	if lastWatchedAt != nil && !lastWatchedAt.IsZero() {
		lastVal = lastWatchedAt.UTC().Format(sqliteDateTimeFormat)
	}
	watchedInt := 0
	if watched {
		watchedInt = 1
	}
	if _, err := w.tx.ExecContext(ctx,
		`UPDATE episodes SET watched = ?, first_watched_at = ?, last_watched_at = ? WHERE id = ?`,
		watchedInt, firstVal, lastVal, episodeID,
	); err != nil {
		return fmt.Errorf("sync episode watch state: %w", err)
	}
	return nil
}

func (w *EpisodeWriter) BatchMarkUnwatched(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	const chunkSize = 500
	for start := 0; start < len(ids); start += chunkSize {
		end := start + chunkSize
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]

		placeholders := make([]string, len(chunk))
		args := make([]any, 0, len(chunk))
		for i, id := range chunk {
			placeholders[i] = "?"
			args = append(args, id)
		}
		query := fmt.Sprintf(
			`UPDATE episodes
			 SET watched = 0,
			     first_watched_at = NULL,
			     last_watched_at  = NULL
			 WHERE id IN (%s)`,
			strings.Join(placeholders, ","),
		)
		if _, err := w.tx.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("batch mark unwatched: %w", err)
		}
	}
	return nil
}

// UpdateMetadata sets name and air_date on an episode, only if the new value is non-empty.
func (w *EpisodeWriter) UpdateMetadata(ctx context.Context, id int64, name, airDate string) error {
	var sets []string
	var args []any

	if name != "" {
		sets = append(sets, "name = ?")
		args = append(args, name)
	}
	if airDate != "" {
		sets = append(sets, "air_date = ?")
		args = append(args, airDate)
	}
	if len(sets) == 0 {
		return nil
	}

	args = append(args, id)
	query := fmt.Sprintf("UPDATE episodes SET %s WHERE id = ?", strings.Join(sets, ", "))
	if _, err := w.tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("update episode metadata: %w", err)
	}
	return nil
}

// UpsertBatch creates or updates episodes for a season in a single query.
// Collapses the per-episode GetOrCreate + UpdateMetadata pattern into one round-trip.
func (w *EpisodeWriter) UpsertBatch(ctx context.Context, seasonID int64, entries []EpisodeUpsert) error {
	if len(entries) == 0 {
		return nil
	}
	placeholders := make([]string, len(entries))
	args := make([]any, 0, len(entries)*6)
	for i, e := range entries {
		placeholders[i] = "(?, ?, ?, ?, ?, ?)"
		args = append(args, seasonID, e.EpisodeNumber, e.Name, e.Overview, e.Runtime, e.AirDate)
	}
	query := fmt.Sprintf(
		`INSERT INTO episodes (season_id, episode, name, overview, runtime, air_date) VALUES %s
		 ON CONFLICT(season_id, episode) DO UPDATE SET
		   name     = CASE WHEN excluded.name     != '' THEN excluded.name     ELSE name     END,
		   overview = CASE WHEN excluded.overview != '' THEN excluded.overview ELSE overview END,
		   runtime  = COALESCE(excluded.runtime, runtime),
		   air_date = CASE WHEN excluded.air_date != '' THEN excluded.air_date ELSE air_date END`,
		strings.Join(placeholders, ", "),
	)
	if _, err := w.tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("upsert episodes: %w", err)
	}
	return nil
}

func (w *EpisodeWriter) MarkWatched(ctx context.Context, id int64, watchedAt time.Time) error {
	_, err := w.tx.ExecContext(ctx,
		`UPDATE episodes
		 SET watched = 1,
		     first_watched_at = CASE WHEN first_watched_at IS NULL THEN ? ELSE first_watched_at END,
		     last_watched_at  = ?
		 WHERE id = ?`,
		watchedAt.UTC(), watchedAt.UTC(), id,
	)
	if err != nil {
		return fmt.Errorf("mark watched: %w", err)
	}
	return nil
}

// MarkAllWatchedForTitle marks every not-yet-watched episode of a title as
// watched at `at`, returning how many rows were newly flipped. Episodes already
// watched keep their first_watched_at/last_watched_at untouched (so an in-flight
// rewatch is preserved). Enforces the "completed series ⟹ every episode watched"
// invariant during episode-list backfill — see BackgroundService.refreshTitle.
// Unaired episodes (future air date) and placeholder episodes ("TBA", "TBD") are preserved as unwatched.
func (w *EpisodeWriter) MarkAllWatchedForTitle(ctx context.Context, titleID int64, at time.Time) (int64, error) {
	res, err := w.tx.ExecContext(ctx,
		`UPDATE episodes
		 SET watched = 1,
		     first_watched_at = CASE WHEN first_watched_at IS NULL THEN ? ELSE first_watched_at END,
		     last_watched_at  = CASE WHEN last_watched_at  IS NULL THEN ? ELSE last_watched_at  END
		 WHERE watched = 0
		   AND UPPER(TRIM(COALESCE(name, ''))) NOT IN ('TBA', 'TBD')
		   AND (air_date IS NULL OR air_date = '' OR air_date <= date('now'))
		   AND season_id IN (SELECT id FROM seasons WHERE title_id = ?)`,
		at.UTC(), at.UTC(), titleID,
	)
	if err != nil {
		return 0, fmt.Errorf("mark all watched for title: %w", err)
	}
	return res.RowsAffected()
}

// UpdateLastWatchedAt sets last_watched_at on an episode without touching first_watched_at.
// Used for rewatch events (media.play on already-watched episodes).
func (w *EpisodeWriter) UpdateLastWatchedAt(ctx context.Context, id int64, at time.Time) error {
	if _, err := w.tx.ExecContext(ctx, `UPDATE episodes SET last_watched_at = ? WHERE id = ?`, at.UTC(), id); err != nil {
		return fmt.Errorf("update episode last watched at: %w", err)
	}
	return nil
}

// DeleteBeyond removes any episodes in the season with an episode number greater than maxEpisodeNumber,
// along with any associated watch events for those phantom episodes, and decrements the title's
// total_watch_minutes for any deleted episodes that were marked watched.
func (w *EpisodeWriter) DeleteBeyond(ctx context.Context, seasonID int64, maxEpisodeNumber int) error {
	if maxEpisodeNumber < 0 {
		return nil
	}

	var titleID int64
	var watchedCount int64
	err := w.tx.QueryRowContext(ctx, `
		SELECT s.title_id, COALESCE(COUNT(e.id), 0)
		FROM episodes e
		JOIN seasons s ON e.season_id = s.id
		WHERE e.season_id = ? AND e.episode > ? AND e.watched = 1
		GROUP BY s.title_id`, seasonID, maxEpisodeNumber,
	).Scan(&titleID, &watchedCount)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("check watched episodes for delete beyond: %w", err)
	}

	if watchedCount > 0 {
		if _, err := w.tx.ExecContext(ctx, `
			UPDATE titles
			SET total_watch_minutes = CASE
				WHEN total_watch_minutes >= ? * COALESCE(runtime, 0) THEN total_watch_minutes - ? * COALESCE(runtime, 0)
				ELSE 0
			END
			WHERE id = ?`,
			watchedCount, watchedCount, titleID,
		); err != nil {
			return fmt.Errorf("adjust watch minutes on delete beyond: %w", err)
		}
	}

	if _, err := w.tx.ExecContext(ctx, `
		DELETE FROM watch_events
		WHERE episode_id IN (SELECT id FROM episodes WHERE season_id = ? AND episode > ?)`,
		seasonID, maxEpisodeNumber,
	); err != nil {
		return fmt.Errorf("delete watch events for delete beyond: %w", err)
	}

	if _, err := w.tx.ExecContext(ctx, `DELETE FROM episodes WHERE season_id = ? AND episode > ?`, seasonID, maxEpisodeNumber); err != nil {
		return fmt.Errorf("delete episodes beyond %d: %w", maxEpisodeNumber, err)
	}

	return nil
}
