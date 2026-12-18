package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
)

// TitleWriter performs write operations on titles within a caller-owned
// transaction. Accepting only *sql.Tx makes "write to the pool without a
// transaction" a compile-time error: that class of bug used to surface as
// SQLite BUSY deadlocks or partially-applied multi-statement writes.
type TitleWriter struct {
	tx *sql.Tx
}

func NewTitleWriter(tx *sql.Tx) *TitleWriter {
	database.MarkTxDirty(tx, database.TagTitles, database.TagStats, database.TagCalendar)
	return &TitleWriter{tx: tx}
}

// Create inserts a title plus its names. Caller must open the transaction.
func (w *TitleWriter) Create(ctx context.Context, title *model.Title, names []model.TitleName) (int64, error) {
	res, err := w.tx.ExecContext(ctx, `
		INSERT INTO titles (type, is_anime, year, cover_url, imdb_id, anilist_id, tmdb_id, tvdb_id, external_source_id, my_rating, status, series_status, match_status, original_title, match_source, overview, runtime, total_watch_minutes, tmdb_rating, credits, anilist_rating, release_date, next_air_date, next_air_episode, simkl_id, simkl_slug, radarr_id, sonarr_id, arr_ignored)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		title.Type, title.IsAnime, title.Year, title.CoverURL, title.IMDBID, title.AniListID, title.TMDBID, title.TVDBID,
		title.ExternalSourceID, title.MyRating, title.Status, title.SeriesStatus, title.MatchStatus,
		title.OriginalTitle, title.MatchSource,
		title.Overview, title.Runtime, title.TotalWatchMinutes, title.TMDBRating, title.Credits, title.AniListRating,
		title.ReleaseDate, title.NextAirDate, title.NextAirEpisode, title.SimklID, title.SimklSlug, title.RadarrID, title.SonarrID, title.ArrIgnored,
	)
	if err != nil {
		return 0, fmt.Errorf("insert title: %w", err)
	}

	id, _ := res.LastInsertId()

	if err := w.insertNames(ctx, id, names); err != nil {
		return 0, err
	}

	if title.Credits != nil {
		if err := w.syncCreditsTx(ctx, id, *title.Credits); err != nil {
			return 0, err
		}
	}

	return id, nil
}

// insertNames batch-inserts names into title_names. No-op on empty slice.
// Caller owns the transaction.
func (w *TitleWriter) insertNames(ctx context.Context, titleID int64, names []model.TitleName) error {
	if len(names) == 0 {
		return nil
	}
	placeholders := make([]string, len(names))
	args := make([]any, 0, len(names)*4)
	for i, n := range names {
		placeholders[i] = "(?, ?, ?, ?)"
		args = append(args, titleID, n.Name, n.Language, n.IsPrimary)
	}
	query := fmt.Sprintf(`INSERT INTO title_names (title_id, name, language, is_primary) VALUES %s`, strings.Join(placeholders, ","))
	if _, err := w.tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("insert title names: %w", err)
	}
	return nil
}

// Update applies a partial update. Nil fields on TitleUpdate are left untouched.
func (w *TitleWriter) Update(ctx context.Context, id int64, update TitleUpdate) error {
	var sets []string
	var args []any

	if update.Status != nil {
		sets = append(sets, `status = ?`)
		args = append(args, *update.Status)
	}
	if update.MatchStatus != nil {
		sets = append(sets, `match_status = ?`)
		args = append(args, *update.MatchStatus)
	}
	if update.MyRating != nil {
		sets = append(sets, `my_rating = ?`)
		args = append(args, *update.MyRating)
	}
	if update.SeriesStatus != nil {
		sets = append(sets, `series_status = ?`)
		args = append(args, *update.SeriesStatus)
	}
	if update.ClearCoverURL {
		sets = append(sets, `cover_url = NULL`)
	} else if update.CoverURL != nil {
		sets = append(sets, `cover_url = ?`)
		args = append(args, *update.CoverURL)
	}
	if update.ClearIMDBID {
		sets = append(sets, `imdb_id = NULL`)
	} else if update.IMDBID != nil {
		sets = append(sets, `imdb_id = ?`)
		args = append(args, *update.IMDBID)
	}
	if update.ClearAniListID {
		sets = append(sets, `anilist_id = NULL`)
	} else if update.AniListID != nil {
		sets = append(sets, `anilist_id = ?`)
		args = append(args, *update.AniListID)
	}
	if update.ClearTMDBID {
		sets = append(sets, `tmdb_id = NULL`)
	} else if update.TMDBID != nil {
		sets = append(sets, `tmdb_id = ?`)
		args = append(args, *update.TMDBID)
	}
	if update.ClearTVDBID {
		sets = append(sets, `tvdb_id = NULL`)
	} else if update.TVDBID != nil {
		sets = append(sets, `tvdb_id = ?`)
		args = append(args, *update.TVDBID)
	}
	if update.ExternalSourceID != nil {
		sets = append(sets, `external_source_id = ?`)
		args = append(args, *update.ExternalSourceID)
	}
	if update.MatchSource != nil {
		sets = append(sets, `match_source = ?`)
		args = append(args, *update.MatchSource)
	}
	if update.OriginalTitle != nil {
		sets = append(sets, `original_title = ?`)
		args = append(args, *update.OriginalTitle)
	}
	if update.Type != nil {
		sets = append(sets, `type = ?`)
		args = append(args, *update.Type)
		if *update.Type == model.TitleTypeMovie {
			if _, err := w.tx.ExecContext(ctx, `DELETE FROM seasons WHERE title_id = ?`, id); err != nil {
				return fmt.Errorf("cleanup seasons on movie convert: %w", err)
			}
			sets = append(sets, `series_status = NULL`)
		}
	}
	if update.IsAnime != nil {
		sets = append(sets, `is_anime = ?`)
		args = append(args, *update.IsAnime)
	}
	if update.Overview != nil {
		sets = append(sets, `overview = ?`)
		args = append(args, *update.Overview)
	}
	if update.Runtime != nil {
		sets = append(sets, `runtime = ?`)
		args = append(args, *update.Runtime)
	}
	if update.TotalWatchMinutes != nil {
		sets = append(sets, `total_watch_minutes = ?`)
		args = append(args, *update.TotalWatchMinutes)
	}
	if update.TMDBRating != nil {
		sets = append(sets, `tmdb_rating = ?`)
		args = append(args, *update.TMDBRating)
	}
	if update.Credits != nil {
		sets = append(sets, `credits = ?`)
		args = append(args, *update.Credits)
	}
	if update.WatchProviders != nil {
		sets = append(sets, `watch_providers = ?`)
		args = append(args, *update.WatchProviders)
	}
	if update.AniListRating != nil {
		sets = append(sets, `anilist_rating = ?`)
		args = append(args, *update.AniListRating)
	}
	if update.Year != nil {
		sets = append(sets, `year = ?`)
		args = append(args, *update.Year)
	}
	if update.ReleaseDate != nil {
		sets = append(sets, `release_date = ?`)
		args = append(args, *update.ReleaseDate)
	}
	if update.NextAirDate != nil {
		sets = append(sets, `next_air_date = ?`)
		args = append(args, *update.NextAirDate)
	}
	if update.NextAirEpisode != nil {
		sets = append(sets, `next_air_episode = ?`)
		args = append(args, *update.NextAirEpisode)
	}
	if update.AccentHex != nil {
		sets = append(sets, `accent_hex = ?`)
		args = append(args, *update.AccentHex)
	}
	if update.SimklID != nil {
		sets = append(sets, `simkl_id = ?`)
		args = append(args, *update.SimklID)
	}
	if update.SimklSlug != nil {
		sets = append(sets, `simkl_slug = ?`)
		args = append(args, *update.SimklSlug)
	}
	if update.ClearRadarrID {
		sets = append(sets, `radarr_id = NULL`)
	} else if update.RadarrID != nil {
		sets = append(sets, `radarr_id = ?`)
		args = append(args, *update.RadarrID)
	}
	if update.ClearSonarrID {
		sets = append(sets, `sonarr_id = NULL`)
	} else if update.SonarrID != nil {
		sets = append(sets, `sonarr_id = ?`)
		args = append(args, *update.SonarrID)
	}
	switch {
	case update.SetSonarrDeletedAt:
		sets = append(sets, `sonarr_deleted_at = CURRENT_TIMESTAMP`)
	case update.ClearSonarrDeletedAt:
		sets = append(sets, `sonarr_deleted_at = NULL`)
	case update.SonarrDeletedAt != nil:
		sets = append(sets, `sonarr_deleted_at = ?`)
		args = append(args, *update.SonarrDeletedAt)
	}
	switch {
	case update.SetDownloadedAt:
		sets = append(sets, `downloaded_at = CURRENT_TIMESTAMP`)
	case update.ClearDownloadedAt:
		sets = append(sets, `downloaded_at = NULL`)
	case update.DownloadedAt != nil:
		sets = append(sets, `downloaded_at = ?`)
		args = append(args, *update.DownloadedAt)
	}
	if update.ArrIgnored != nil {
		sets = append(sets, `arr_ignored = ?`)
		args = append(args, *update.ArrIgnored)
	}
	if update.OriginCountry != nil {
		sets = append(sets, `origin_country = ?`)
		args = append(args, *update.OriginCountry)
	}
	if update.ClearPersonalNotes {
		sets = append(sets, `personal_notes = NULL`)
	} else if update.PersonalNotes != nil {
		sets = append(sets, `personal_notes = ?`)
		args = append(args, *update.PersonalNotes)
	}
	if update.TrailerKey != nil {
		sets = append(sets, `trailer_key = ?`)
		args = append(args, *update.TrailerKey)
	}
	if update.ClearCreditsRefreshedAt {
		sets = append(sets, `credits_refreshed_at = NULL`)
	} else if update.CreditsRefreshedAt != nil {
		sets = append(sets, `credits_refreshed_at = ?`)
		at := *update.CreditsRefreshedAt
		if at.IsZero() {
			at = time.Now().UTC()
		}
		args = append(args, at.UTC().Format("2006-01-02 15:04:05"))
	}
	if update.ClearFirstWatchedAt {
		sets = append(sets, `first_watched_at = NULL`)
	} else if update.FirstWatchedAt != nil {
		sets = append(sets, `first_watched_at = ?`)
		at := *update.FirstWatchedAt
		if at.IsZero() {
			at = time.Now().UTC()
		}
		args = append(args, at.UTC().Format("2006-01-02 15:04:05"))
	}
	if update.ClearLastWatchedAt {
		sets = append(sets, `last_watched_at = NULL`)
	} else if update.LastWatchedAt != nil {
		sets = append(sets, `last_watched_at = ?`)
		at := *update.LastWatchedAt
		if at.IsZero() {
			at = time.Now().UTC()
		}
		args = append(args, at.UTC().Format("2006-01-02 15:04:05"))
	}

	if len(sets) == 0 {
		return nil
	}

	sets = append(sets, `updated_at = CURRENT_TIMESTAMP`)
	args = append(args, id)

	_, err := w.tx.ExecContext(ctx, `UPDATE titles SET `+strings.Join(sets, `, `)+` WHERE id = ?`, args...)
	if err != nil {
		return fmt.Errorf("update title: %w", err)
	}

	if update.Credits != nil {
		if err := w.syncCreditsTx(ctx, id, *update.Credits); err != nil {
			return err
		}
	}

	return nil
}

// UpdateLastWatchedAt advances last_watched_at only forward — never overwrites
// with an older value, so out-of-order webhooks cannot rewind the timestamp.
func (w *TitleWriter) UpdateLastWatchedAt(ctx context.Context, id int64, at time.Time) error {
	_, err := w.tx.ExecContext(ctx, `UPDATE titles SET last_watched_at = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND (last_watched_at IS NULL OR ? > last_watched_at)`, at, id, at)
	if err != nil {
		return fmt.Errorf("update last watched at: %w", err)
	}
	return nil
}

// MarkRefreshed stamps last_refreshed_at without bumping updated_at, so the
// "fresh meta sync" signal stays orthogonal to user-driven changes (a viewer
// watching an episode must not move this timestamp, and a successful refresh
// must not poison "updated_at DESC" lists with daily noise).
func (w *TitleWriter) MarkRefreshed(ctx context.Context, id int64, at time.Time) error {
	_, err := w.tx.ExecContext(ctx, `UPDATE titles SET last_refreshed_at = ? WHERE id = ?`, at, id)
	if err != nil {
		return fmt.Errorf("mark refreshed: %w", err)
	}
	return nil
}

// UpdateCreditsCatchUp writes backfilled credits and credits_refreshed_at
// without bumping updated_at or touching user watch state.
func (w *TitleWriter) UpdateCreditsCatchUp(ctx context.Context, id int64, credits string, refreshedAt time.Time) error {
	if refreshedAt.IsZero() {
		refreshedAt = time.Now().UTC()
	}
	_, err := w.tx.ExecContext(ctx,
		`UPDATE titles SET credits = ?, credits_refreshed_at = ? WHERE id = ?`,
		credits, refreshedAt.UTC().Format("2006-01-02 15:04:05"), id,
	)
	if err != nil {
		return fmt.Errorf("update credits catch-up: %w", err)
	}
	return w.syncCreditsTx(ctx, id, credits)
}

// MarkCreditsRefreshed stamps credits_refreshed_at without mutating credits or
// bumping updated_at (used e.g. when TMDB returns 404).
func (w *TitleWriter) MarkCreditsRefreshed(ctx context.Context, id int64, refreshedAt time.Time) error {
	if refreshedAt.IsZero() {
		refreshedAt = time.Now().UTC()
	}
	_, err := w.tx.ExecContext(ctx,
		`UPDATE titles SET credits_refreshed_at = ? WHERE id = ?`,
		refreshedAt.UTC().Format("2006-01-02 15:04:05"), id,
	)
	if err != nil {
		return fmt.Errorf("mark credits refreshed: %w", err)
	}
	return nil
}

// AddWatchMinutesForEpisodes grows total_watch_minutes by episodeCount × the
// title's runtime. Used when a backfill marks historical episodes watched so
// their watchtime is reflected in stats. No-op for a non-positive count or a
// title with an unknown runtime. Does not bump updated_at (a metadata heal must
// not poison "updated_at DESC" lists).
func (w *TitleWriter) AddWatchMinutesForEpisodes(ctx context.Context, id int64, episodeCount int64) error {
	if episodeCount <= 0 {
		return nil
	}
	_, err := w.tx.ExecContext(ctx,
		`UPDATE titles SET total_watch_minutes = total_watch_minutes + ? * COALESCE(runtime, 0) WHERE id = ?`,
		episodeCount, id)
	if err != nil {
		return fmt.Errorf("add watch minutes for episodes: %w", err)
	}
	return nil
}

func (w *TitleWriter) queryWatchStats(ctx context.Context, titleID int64) (effectiveWatches int, runtime int, minAt, maxAt *time.Time, err error) {
	var rt sql.NullInt64
	var minStr, maxStr *string
	err = w.tx.QueryRowContext(ctx, `
		SELECT
			COALESCE(t.runtime, 0),
			(SELECT COUNT(*) FROM watch_events WHERE title_id = t.id) +
			(SELECT COUNT(*) FROM episodes e
			 JOIN seasons s ON e.season_id = s.id
			 WHERE s.title_id = t.id AND e.watched = 1
			   AND NOT EXISTS (SELECT 1 FROM watch_events we WHERE we.episode_id = e.id)),
			(SELECT MIN(ts) FROM (
				SELECT COALESCE(datetime(created_at), created_at) AS ts FROM watch_events WHERE title_id = t.id
				UNION ALL
				SELECT COALESCE(datetime(e.first_watched_at), e.first_watched_at) AS ts
				FROM episodes e
				JOIN seasons s ON e.season_id = s.id
				WHERE s.title_id = t.id AND e.watched = 1 AND e.first_watched_at IS NOT NULL
				  AND NOT EXISTS (SELECT 1 FROM watch_events we WHERE we.episode_id = e.id)
				UNION ALL
				SELECT COALESCE(datetime(e.last_watched_at), e.last_watched_at) AS ts
				FROM episodes e
				JOIN seasons s ON e.season_id = s.id
				WHERE s.title_id = t.id AND e.watched = 1 AND e.last_watched_at IS NOT NULL
				  AND NOT EXISTS (SELECT 1 FROM watch_events we WHERE we.episode_id = e.id)
			) WHERE ts IS NOT NULL),
			(SELECT MAX(ts) FROM (
				SELECT COALESCE(datetime(created_at), created_at) AS ts FROM watch_events WHERE title_id = t.id
				UNION ALL
				SELECT COALESCE(datetime(e.first_watched_at), e.first_watched_at) AS ts
				FROM episodes e
				JOIN seasons s ON e.season_id = s.id
				WHERE s.title_id = t.id AND e.watched = 1 AND e.first_watched_at IS NOT NULL
				  AND NOT EXISTS (SELECT 1 FROM watch_events we WHERE we.episode_id = e.id)
				UNION ALL
				SELECT COALESCE(datetime(e.last_watched_at), e.last_watched_at) AS ts
				FROM episodes e
				JOIN seasons s ON e.season_id = s.id
				WHERE s.title_id = t.id AND e.watched = 1 AND e.last_watched_at IS NOT NULL
				  AND NOT EXISTS (SELECT 1 FROM watch_events we WHERE we.episode_id = e.id)
			) WHERE ts IS NOT NULL)
		FROM titles t
		WHERE t.id = ?
	`, titleID).Scan(&rt, &effectiveWatches, &minStr, &maxStr)
	if err != nil {
		return 0, 0, nil, nil, fmt.Errorf("query watch stats for title %d: %w", titleID, err)
	}
	if rt.Valid && rt.Int64 > 0 {
		runtime = int(rt.Int64)
	}
	return effectiveWatches, runtime, parseSQLiteTime(minStr), parseSQLiteTime(maxStr), nil
}

// WatchStatsRecalc atomically recomputes total_watch_minutes, first_watched_at,
// and last_watched_at for titleID from remaining watch_events and watched episodes
// lacking watch_events. Must be called after closing any active row cursors in tx.
func (w *TitleWriter) WatchStatsRecalc(ctx context.Context, titleID int64) error {
	effectiveWatches, runtime, minAt, maxAt, err := w.queryWatchStats(ctx, titleID)
	if err != nil {
		return err
	}
	totalMinutes := effectiveWatches * runtime
	update := TitleUpdate{
		TotalWatchMinutes: &totalMinutes,
	}
	if minAt != nil {
		update.FirstWatchedAt = minAt
	} else {
		update.ClearFirstWatchedAt = true
	}
	if maxAt != nil {
		update.LastWatchedAt = maxAt
	} else {
		update.ClearLastWatchedAt = true
	}
	return w.Update(ctx, titleID, update)
}

// WatchTimestampsRecalc atomically recomputes first_watched_at and last_watched_at
// for titleID without modifying total_watch_minutes.
func (w *TitleWriter) WatchTimestampsRecalc(ctx context.Context, titleID int64) error {
	_, _, minAt, maxAt, err := w.queryWatchStats(ctx, titleID)
	if err != nil {
		return err
	}
	update := TitleUpdate{}
	if minAt != nil {
		update.FirstWatchedAt = minAt
	} else {
		update.ClearFirstWatchedAt = true
	}
	if maxAt != nil {
		update.LastWatchedAt = maxAt
	} else {
		update.ClearLastWatchedAt = true
	}
	return w.Update(ctx, titleID, update)
}

// AddMissingNames inserts names not already stored for the title, matched
// case-insensitively on (name, language). Existing names — anime romaji and
// merged-season aliases included — are never deleted, so a refresh can backfill
// translations without clobbering them. Incoming names are forced non-primary:
// a refreshed title already owns its primary; this only adds alternates. Runs
// in the caller's transaction; the FTS mirror updates via the title_names
// AFTER INSERT trigger.
func (w *TitleWriter) AddMissingNames(ctx context.Context, titleID int64, names []model.TitleName) error {
	if len(names) == 0 {
		return nil
	}
	rows, err := w.tx.QueryContext(ctx, `SELECT name, language FROM title_names WHERE title_id = ?`, titleID)
	if err != nil {
		return fmt.Errorf("list existing names: %w", err)
	}
	seen := make(map[string]struct{})
	for rows.Next() {
		var name, lang string
		if err := rows.Scan(&name, &lang); err != nil {
			rows.Close()
			return fmt.Errorf("scan existing name: %w", err)
		}
		seen[nameKey(name, lang)] = struct{}{}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate existing names: %w", err)
	}

	var toInsert []model.TitleName
	for _, n := range names {
		if n.Name == "" {
			continue
		}
		key := nameKey(n.Name, n.Language)
		if _, ok := seen[key]; ok {
			continue // already present, or a duplicate within this batch
		}
		seen[key] = struct{}{}
		toInsert = append(toInsert, model.TitleName{Name: n.Name, Language: n.Language})
	}
	return w.insertNames(ctx, titleID, toInsert)
}

// nameKey builds the case-insensitive dedup key for a (name, language) pair.
// The NUL separator keeps "ab"+"c" distinct from "a"+"bc".
func nameKey(name, language string) string {
	return strings.ToLower(strings.TrimSpace(name)) + "\x00" + language
}

// ReplaceNames wipes and re-inserts the names for a title. Must run in the
// same transaction as the caller so readers never observe an empty set.
func (w *TitleWriter) ReplaceNames(ctx context.Context, titleID int64, names []model.TitleName) error {
	if _, err := w.tx.ExecContext(ctx, `DELETE FROM title_names WHERE title_id = ?`, titleID); err != nil {
		return fmt.Errorf("delete title names: %w", err)
	}
	return w.insertNames(ctx, titleID, names)
}

func reconcileMergedMovieStatus(destStatus, sourceStatus model.TitleStatus) model.TitleStatus {
	switch {
	case destStatus == model.TitleStatusCompleted || sourceStatus == model.TitleStatusCompleted:
		return model.TitleStatusCompleted
	case destStatus == model.TitleStatusDropped || sourceStatus == model.TitleStatusDropped:
		return model.TitleStatusDropped
	case destStatus == model.TitleStatusWatching || sourceStatus == model.TitleStatusWatching:
		return model.TitleStatusWatching
	default:
		return model.TitleStatusPlanToWatch
	}
}

// Merge consolidates sourceID into destID. Moves seasons (shifting their
// number by seasonOffset), watch events, and external IDs before deleting the
// source title. Source names are deliberately dropped, not copied as aliases. All steps share the caller's transaction so
// a partial merge cannot leak to readers. When aniListID is non-zero, the
// moved/merged dest season is stamped with that AniList mapping in
// season_external_ids (first writer wins — existing dest mappings are kept).
func (w *TitleWriter) Merge(ctx context.Context, destID, sourceID int64, seasonOffset int, destAniListID, sourceAniListID int64) error {
	var destType, sourceType model.TitleType
	var destIsAnime, sourceIsAnime bool
	var destStatus, sourceStatus model.TitleStatus
	var destTotalWatchMinutes, sourceTotalWatchMinutes int
	if err := w.tx.QueryRowContext(ctx,
		`SELECT type, is_anime, status, total_watch_minutes FROM titles WHERE id = ?`,
		destID,
	).Scan(&destType, &destIsAnime, &destStatus, &destTotalWatchMinutes); err != nil {
		return fmt.Errorf("get dest title %d: %w", destID, err)
	}
	if err := w.tx.QueryRowContext(ctx,
		`SELECT type, is_anime, status, total_watch_minutes FROM titles WHERE id = ?`,
		sourceID,
	).Scan(&sourceType, &sourceIsAnime, &sourceStatus, &sourceTotalWatchMinutes); err != nil {
		return fmt.Errorf("get source title %d: %w", sourceID, err)
	}
	_ = sourceType
	isAnime := destIsAnime || sourceIsAnime

	maxDest := 0
	maxSourceNew := 0 // highest dest-space season number the source contributes

	if destType != model.TitleTypeMovie {
		if destAniListID != 0 {
			var destS1ID int64
			if err := w.tx.QueryRowContext(ctx, `SELECT id FROM seasons WHERE title_id = ? AND season_number = 1`, destID).Scan(&destS1ID); err == nil {
				_ = NewSeasonExternalIDWriter(w.tx).Stamp(ctx, destS1ID, ProviderAniList, strconv.FormatInt(destAniListID, 10))
			}
		}

		// 1. Move seasons. Guards against UNIQUE(title_id, season_number) by
		// merging colliding seasons instead of re-parenting blindly.
		rows, err := w.tx.QueryContext(ctx, `SELECT id, season_number FROM seasons WHERE title_id = ?`, sourceID)
		if err != nil {
			return fmt.Errorf("get source seasons: %w", err)
		}

		type seasonMove struct {
			id     int64
			newNum int
		}
		var moves []seasonMove
		for rows.Next() {
			var sm seasonMove
			var oldNum int
			if err := rows.Scan(&sm.id, &oldNum); err != nil {
				rows.Close()
				return err
			}
			sm.newNum = oldNum + seasonOffset
			if len(moves) == 0 || sm.newNum > maxSourceNew {
				maxSourceNew = sm.newNum
			}
			moves = append(moves, sm)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate source seasons: %w", err)
		}
		rows.Close()

		// Capture the dest's highest season before re-parenting moves it. Combined
		// with maxSourceNew this tells us which block owns the newest season, which
		// drives status reconciliation below.
		if err := w.tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(season_number), 0) FROM seasons WHERE title_id = ?`, destID).Scan(&maxDest); err != nil {
			return fmt.Errorf("get dest max season: %w", err)
		}

		if len(moves) == 0 {
			// Source title has no season rows (e.g. an AniList-only title without TMDB/TVDB episodes).
			// Synthesize a target season for destID only if shifting by seasonOffset > 0
			// or stamping an AniList season mapping.
			if seasonOffset > 0 || sourceAniListID != 0 || destAniListID != 0 {
				targetNum := 1 + seasonOffset
				if seasonOffset == 0 && maxDest > 0 {
					targetNum = maxDest
				}
				season, err := NewSeasonWriter(w.tx).GetOrCreate(ctx, destID, targetNum)
				if err != nil {
					return fmt.Errorf("create season %d for season-less source merge: %w", targetNum, err)
				}
				seasonAniListID := sourceAniListID
				if seasonAniListID == 0 {
					seasonAniListID = destAniListID
				}
				if seasonAniListID != 0 {
					if err := NewSeasonExternalIDWriter(w.tx).Stamp(ctx, season.ID, ProviderAniList, strconv.FormatInt(seasonAniListID, 10)); err != nil {
						return err
					}
				}
			}
		} else {
			for _, m := range moves {
				var targetSeasonID int64
				err := w.tx.QueryRowContext(ctx, `SELECT id FROM seasons WHERE title_id = ? AND season_number = ?`, destID, m.newNum).Scan(&targetSeasonID)
				var finalSeasonID int64
				switch {
				case errors.Is(err, sql.ErrNoRows):
					if _, err := w.tx.ExecContext(ctx, `UPDATE seasons SET title_id = ?, season_number = ? WHERE id = ?`, destID, m.newNum, m.id); err != nil {
						return fmt.Errorf("move season %d: %w", m.id, err)
					}
					finalSeasonID = m.id
				case err != nil:
					return fmt.Errorf("check season collision %d: %w", m.id, err)
				default:
					// Collision: merge episodes into the existing target season.
					if isAnime {
						var maxTargetEp int
						if err := w.tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(episode), 0) FROM episodes WHERE season_id = ?`, targetSeasonID).Scan(&maxTargetEp); err != nil {
							return fmt.Errorf("get target max episode: %w", err)
						}
						if maxTargetEp > 0 {
							if _, err := w.tx.ExecContext(ctx, `UPDATE episodes SET episode = episode + ?, season_id = ? WHERE season_id = ?`, maxTargetEp, targetSeasonID, m.id); err != nil {
								return fmt.Errorf("offset and move episodes into season %d: %w", targetSeasonID, err)
							}
						} else {
							if _, err := w.tx.ExecContext(ctx, `UPDATE OR IGNORE episodes SET season_id = ? WHERE season_id = ?`, targetSeasonID, m.id); err != nil {
								return fmt.Errorf("merge episodes into season %d: %w", targetSeasonID, err)
							}
						}
					} else {
						// 1. Sync watched state and external_source_id from source episodes to dest episodes
						if _, err := w.tx.ExecContext(ctx, `
							UPDATE episodes
							SET watched = 1,
								external_source_id = COALESCE(episodes.external_source_id, (SELECT src.external_source_id FROM episodes src WHERE src.season_id = ? AND src.episode = episodes.episode))
							WHERE season_id = ?
							  AND episode IN (SELECT src.episode FROM episodes src WHERE src.season_id = ? AND src.watched = 1)
						`, m.id, targetSeasonID, m.id); err != nil {
							return fmt.Errorf("sync watched status for colliding episodes: %w", err)
						}

						// 2. Sync missing episode names/air dates if dest episode is blank
						if _, err := w.tx.ExecContext(ctx, `
							UPDATE episodes
							SET name = COALESCE(name, (SELECT src.name FROM episodes src WHERE src.season_id = ? AND src.episode = episodes.episode)),
								air_date = COALESCE(air_date, (SELECT src.air_date FROM episodes src WHERE src.season_id = ? AND src.episode = episodes.episode))
							WHERE season_id = ?
						`, m.id, m.id, targetSeasonID); err != nil {
							return fmt.Errorf("sync metadata for colliding episodes: %w", err)
						}

						// 3. Re-parent watch_events from source colliding episodes to target episodes
						if _, err := w.tx.ExecContext(ctx, `
							UPDATE watch_events
							SET episode_id = (
								SELECT dest_ep.id
								FROM episodes dest_ep
								JOIN episodes src_ep ON src_ep.episode = dest_ep.episode AND dest_ep.season_id = ?
								WHERE src_ep.id = watch_events.episode_id AND src_ep.season_id = ?
							)
							WHERE episode_id IN (SELECT id FROM episodes WHERE season_id = ?)
						`, targetSeasonID, m.id, m.id); err != nil {
							return fmt.Errorf("re-parent watch events for colliding episodes: %w", err)
						}

						// 4. Move non-colliding episodes from source season to target season
						if _, err := w.tx.ExecContext(ctx, `UPDATE OR IGNORE episodes SET season_id = ? WHERE season_id = ?`, targetSeasonID, m.id); err != nil {
							return fmt.Errorf("merge non-colliding episodes into season %d: %w", targetSeasonID, err)
						}
					}
					// Remaining source episodes are duplicates; their watch_events have been re-parented above.
					if _, err := w.tx.ExecContext(ctx, `DELETE FROM episodes WHERE season_id = ?`, m.id); err != nil {
						return fmt.Errorf("delete duplicate episodes from season %d: %w", m.id, err)
					}
					if _, err := w.tx.ExecContext(ctx, `DELETE FROM seasons WHERE id = ?`, m.id); err != nil {
						return fmt.Errorf("delete merged season %d: %w", m.id, err)
					}
					finalSeasonID = targetSeasonID
				}

				// Stamp the moved season with sourceAniListID (or destAniListID fallback).
				seasonAniListID := sourceAniListID
				if seasonAniListID == 0 {
					seasonAniListID = destAniListID
				}
				if seasonAniListID != 0 {
					if err := NewSeasonExternalIDWriter(w.tx).Stamp(ctx, finalSeasonID, ProviderAniList, strconv.FormatInt(seasonAniListID, 10)); err != nil {
						return err
					}
				}
			}
		}
	}

	// 2. Source names are intentionally NOT copied. Merges consolidate seasons
	// of one series, so the source's names are just season labels ("Show
	// Season 2") — copying them as aliases polluted the dest and surfaced as
	// noise in search. Plex re-matching is by external ID (FindByExternalID),
	// not by name, so dropping the aliases costs no dedup safety.

	// 3. Move watch events.
	if _, err := w.tx.ExecContext(ctx, `UPDATE watch_events SET title_id = ? WHERE title_id = ?`, destID, sourceID); err != nil {
		return fmt.Errorf("move watch events: %w", err)
	}

	// 3b. Preserve any discarded Jellyfin external_source_id in jellyfin_exclusions
	// when dest already holds a different external_source_id, so future Jellyfin
	// syncs do not re-create the merged-away source item.
	if _, err := w.tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO jellyfin_exclusions (external_source_id, title_name, title_type, tmdb_id, imdb_id)
		SELECT src.external_source_id, COALESCE(src.original_title, ''), src.type, src.tmdb_id, src.imdb_id
		FROM titles src
		JOIN titles dst ON dst.id = ?
		WHERE src.id = ?
		  AND src.external_source_id IS NOT NULL
		  AND TRIM(src.external_source_id) != ''
		  AND dst.external_source_id IS NOT NULL
		  AND TRIM(dst.external_source_id) != ''
		  AND src.external_source_id != dst.external_source_id`, destID, sourceID); err != nil {
		return fmt.Errorf("record discarded external_source_id exclusion: %w", err)
	}

	// 4. Transfer metadata and external IDs NULL-only.
	if _, err := w.tx.ExecContext(ctx, `UPDATE titles SET
		imdb_id            = COALESCE(titles.imdb_id,            src.imdb_id),
		tmdb_id            = COALESCE(titles.tmdb_id,            src.tmdb_id),
		tvdb_id            = COALESCE(titles.tvdb_id,            src.tvdb_id),
		anilist_id         = COALESCE(titles.anilist_id,         src.anilist_id),
		external_source_id = COALESCE(titles.external_source_id, src.external_source_id),
		sonarr_id          = COALESCE(titles.sonarr_id,          src.sonarr_id),
		radarr_id          = COALESCE(titles.radarr_id,          src.radarr_id),
		cover_url          = COALESCE(titles.cover_url,          src.cover_url),
		accent_hex         = COALESCE(titles.accent_hex,         src.accent_hex),
		overview           = COALESCE(titles.overview,           src.overview),
		runtime            = COALESCE(titles.runtime,            src.runtime),
		origin_country     = COALESCE(titles.origin_country,     src.origin_country),
		watch_providers    = COALESCE(titles.watch_providers,    src.watch_providers),
		personal_notes     = COALESCE(titles.personal_notes,     src.personal_notes),
		my_rating          = COALESCE(titles.my_rating,          src.my_rating),
		original_title     = COALESCE(titles.original_title,     src.original_title),
		match_source       = COALESCE(titles.match_source,       src.match_source),
		downloaded_at      = COALESCE(titles.downloaded_at,      src.downloaded_at),
		release_date       = COALESCE(titles.release_date,       src.release_date),
		credits            = COALESCE(titles.credits,            src.credits),
		tmdb_rating        = COALESCE(titles.tmdb_rating,        src.tmdb_rating),
		anilist_rating     = COALESCE(titles.anilist_rating,     src.anilist_rating),
		simkl_id           = COALESCE(titles.simkl_id,           src.simkl_id),
		simkl_slug         = COALESCE(titles.simkl_slug,         src.simkl_slug),
		match_status       = CASE WHEN titles.match_status = 'confirmed' OR src.match_status = 'confirmed' THEN 'confirmed' ELSE titles.match_status END,
		series_status      = CASE WHEN titles.type = 'movie' THEN NULL WHEN titles.series_status = 'returning' OR src.series_status = 'returning' THEN 'returning' ELSE COALESCE(titles.series_status, src.series_status) END,
		arr_ignored        = MIN(titles.arr_ignored, src.arr_ignored),
		sonarr_deleted_at  = CASE WHEN (titles.sonarr_id IS NOT NULL OR src.sonarr_id IS NOT NULL) THEN NULL ELSE COALESCE(titles.sonarr_deleted_at, src.sonarr_deleted_at) END
		FROM (SELECT * FROM titles WHERE id = ?) AS src
		WHERE titles.id = ?`, sourceID, destID); err != nil {
		return fmt.Errorf("transfer external ids and metadata: %w", err)
	}

	primaryAniListID := destAniListID
	if primaryAniListID == 0 {
		primaryAniListID = sourceAniListID
	}
	if primaryAniListID != 0 || isAnime {
		var updateAniList *int64
		if primaryAniListID != 0 {
			updateAniList = &primaryAniListID
		}
		if _, err := w.tx.ExecContext(ctx, `UPDATE titles SET
			anilist_id = COALESCE(anilist_id, ?),
			is_anime   = CASE WHEN ? = 1 THEN 1 ELSE is_anime END
			WHERE id = ?`, updateAniList, isAnime, destID); err != nil {
			return fmt.Errorf("update dest anilist_id: %w", err)
		}
	}

	// 4b. Reconcile the watch status.
	var combinedStatus model.TitleStatus
	if destType == model.TitleTypeMovie {
		combinedStatus = reconcileMergedMovieStatus(destStatus, sourceStatus)
	} else {
		older, newest := sourceStatus, destStatus
		if maxSourceNew > maxDest {
			older, newest = destStatus, sourceStatus
		}
		combinedStatus = model.CombineMergedStatus(older, newest)
	}
	if combinedStatus != destStatus {
		if _, err := w.tx.ExecContext(ctx, `UPDATE titles SET status = ? WHERE id = ?`, combinedStatus, destID); err != nil {
			return fmt.Errorf("reconcile merged status: %w", err)
		}
	}

	// 4c. Reconcile watch timestamps (last_watched_at, first_watched_at).
	// Ensures the dest title adopts the newest watch timestamp from both titles and moved watch events.
	if _, err := w.tx.ExecContext(ctx, `UPDATE titles SET
		last_watched_at = (
			SELECT MAX(lw) FROM (
				SELECT last_watched_at AS lw FROM titles WHERE id IN (?, ?) AND last_watched_at IS NOT NULL
				UNION ALL
				SELECT created_at AS lw FROM watch_events WHERE title_id IN (?, ?)
			)
		),
		first_watched_at = (
			SELECT MIN(fw) FROM (
				SELECT first_watched_at AS fw FROM titles WHERE id IN (?, ?) AND first_watched_at IS NOT NULL
				UNION ALL
				SELECT created_at AS fw FROM watch_events WHERE title_id IN (?, ?)
			)
		)
		WHERE id = ?`, destID, sourceID, destID, sourceID, destID, sourceID, destID, sourceID, destID); err != nil {
		return fmt.Errorf("reconcile watch timestamps: %w", err)
	}

	// 4d. Transfer genres (INSERT OR IGNORE into title_genres)
	if _, err := w.tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO title_genres (title_id, genre)
		SELECT ?, genre FROM title_genres WHERE title_id = ?
	`, destID, sourceID); err != nil {
		return fmt.Errorf("transfer genres: %w", err)
	}

	// 4e. Clean up pending tasks in task_queue for sourceID
	if _, err := w.tx.ExecContext(ctx, `DELETE FROM task_queue WHERE dedup_key = 'arr_push_' || ?`, sourceID); err != nil {
		return fmt.Errorf("clean up source arr_push tasks: %w", err)
	}

	// 4f. Recalculate total_watch_minutes: movies preserve max(watch_events*runtime,
	// dest, source) and never run the episode-sum query (which returns 0).
	if destType == model.TitleTypeMovie {
		var watchEventCount, destRuntime int
		if err := w.tx.QueryRowContext(ctx, `
			SELECT
				(SELECT COUNT(*) FROM watch_events WHERE title_id = ?),
				COALESCE(runtime, 0)
			FROM titles WHERE id = ?
		`, destID, destID).Scan(&watchEventCount, &destRuntime); err != nil {
			return fmt.Errorf("recalculate movie watch minutes: %w", err)
		}
		preservedMinutes := max(watchEventCount*destRuntime, destTotalWatchMinutes, sourceTotalWatchMinutes)
		if _, err := w.tx.ExecContext(ctx, `UPDATE titles SET total_watch_minutes = ? WHERE id = ?`, preservedMinutes, destID); err != nil {
			return fmt.Errorf("update movie total watch minutes: %w", err)
		}
	} else {
		if _, err := w.tx.ExecContext(ctx, `
			UPDATE titles SET
				total_watch_minutes = (
					SELECT COALESCE(SUM(COALESCE(t.runtime, 0)), 0)
					FROM episodes e
					JOIN seasons s ON e.season_id = s.id
					JOIN titles t ON s.title_id = t.id
					WHERE s.title_id = ? AND e.watched = 1
				)
			WHERE id = ?
		`, destID, destID); err != nil {
			return fmt.Errorf("recalculate total watch minutes: %w", err)
		}
	}

	// 5. Delete source title; FK cascades handle whatever we haven't moved.
	if _, err := w.tx.ExecContext(ctx, `DELETE FROM titles WHERE id = ?`, sourceID); err != nil {
		return fmt.Errorf("delete source title: %w", err)
	}

	// 6. Re-sync relational credits for destID from the coalesced titles.credits column.
	var destCredits string
	if err := w.tx.QueryRowContext(ctx, `SELECT COALESCE(credits, '') FROM titles WHERE id = ?`, destID).Scan(&destCredits); err != nil {
		return fmt.Errorf("read dest credits after merge: %w", err)
	}
	if err := w.syncCreditsTx(ctx, destID, destCredits); err != nil {
		return err
	}

	return nil
}

// Delete removes a title. FK cascades drop seasons, episodes, and watch events.
func (w *TitleWriter) Delete(ctx context.Context, id int64) error {
	_, err := w.tx.ExecContext(ctx, `DELETE FROM titles WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete title: %w", err)
	}
	return nil
}

// BatchDelete removes multiple titles in one statement.
func (w *TitleWriter) BatchDelete(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	query := `DELETE FROM titles WHERE id IN (` + strings.Join(placeholders, ",") + `)`
	if _, err := w.tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("batch delete titles: %w", err)
	}
	return nil
}

// BatchUpdateStatus updates the status of multiple titles in one statement.
func (w *TitleWriter) BatchUpdateStatus(ctx context.Context, ids []int64, status string) error {
	if len(ids) == 0 {
		return nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids)+1)
	args[0] = status
	for i, id := range ids {
		placeholders[i] = "?"
		args[i+1] = id
	}
	query := `UPDATE titles SET status = ?, updated_at = CURRENT_TIMESTAMP WHERE id IN (` + strings.Join(placeholders, ",") + `)`
	if _, err := w.tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("batch update status: %w", err)
	}
	return nil
}

// EnsureAnimeAndAniListIDBySeason marks the parent title of seasonID as anime and sets anilist_id if empty.
func (w *TitleWriter) EnsureAnimeAndAniListIDBySeason(ctx context.Context, seasonID int64, aniListID string) error {
	query := `UPDATE titles SET is_anime = 1, anilist_id = COALESCE(anilist_id, ?) WHERE id = (SELECT title_id FROM seasons WHERE id = ?)`
	if _, err := w.tx.ExecContext(ctx, query, aniListID, seasonID); err != nil {
		return fmt.Errorf("ensure anime and anilist id by season: %w", err)
	}
	return nil
}

// MarkDownloaded updates the downloaded_at timestamp of a title.
func (w *TitleWriter) MarkDownloaded(ctx context.Context, id int64, downloadedAt time.Time) error {
	query := `UPDATE titles SET downloaded_at = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`
	if _, err := w.tx.ExecContext(ctx, query, downloadedAt.Format("2006-01-02 15:04:05"), id); err != nil {
		return fmt.Errorf("mark title downloaded: %w", err)
	}
	return nil
}

type creditEntryJSON struct {
	Name string `json:"name"`
	Role string `json:"role"`
}

// syncCreditsTx replaces relational title_credits rows for titleID from the
// serialized JSON credits array. Empty, malformed, or non-array payloads clear
// existing rows and return nil.
func (w *TitleWriter) syncCreditsTx(ctx context.Context, titleID int64, rawCredits string) error {
	_, err := w.syncCreditsCountTx(ctx, titleID, rawCredits)
	return err
}

func (w *TitleWriter) syncCreditsCountTx(ctx context.Context, titleID int64, rawCredits string) (int, error) {
	if _, err := w.tx.ExecContext(ctx, `DELETE FROM title_credits WHERE title_id = ?`, titleID); err != nil {
		return 0, fmt.Errorf("delete title credits: %w", err)
	}

	trimmed := strings.TrimSpace(rawCredits)
	if trimmed == "" || trimmed == "[]" {
		return 0, nil
	}

	var rawEntries []json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &rawEntries); err != nil {
		return 0, nil
	}
	if len(rawEntries) == 0 {
		return 0, nil
	}

	type creditRow struct {
		name     string
		nameNorm string
		role     string
	}
	type creditKey struct {
		nameNorm string
		role     string
	}

	seen := make(map[creditKey]struct{}, len(rawEntries))
	rows := make([]creditRow, 0, len(rawEntries))
	for _, raw := range rawEntries {
		var entry creditEntryJSON
		if err := json.Unmarshal(raw, &entry); err != nil {
			continue
		}
		name := strings.TrimSpace(entry.Name)
		if name == "" {
			continue
		}
		nameNorm := normalizePersonText(name)
		if nameNorm == "" {
			continue
		}
		role := classifyCreditRole(entry.Role)
		key := creditKey{nameNorm: nameNorm, role: role}
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		rows = append(rows, creditRow{
			name:     name,
			nameNorm: nameNorm,
			role:     role,
		})
	}

	if len(rows) == 0 {
		return 0, nil
	}

	const creditBatchSize = 200
	for i := 0; i < len(rows); i += creditBatchSize {
		end := min(i+creditBatchSize, len(rows))
		chunk := rows[i:end]
		placeholders := make([]string, len(chunk))
		args := make([]any, 0, len(chunk)*4)
		for j, r := range chunk {
			placeholders[j] = "(?, ?, ?, ?)"
			args = append(args, titleID, r.name, r.nameNorm, r.role)
		}
		query := `INSERT INTO title_credits (title_id, name, name_norm, role) VALUES ` + strings.Join(placeholders, ",")
		if _, err := w.tx.ExecContext(ctx, query, args...); err != nil {
			return 0, fmt.Errorf("insert title credits: %w", err)
		}
	}

	return len(rows), nil
}

// BackfillTitleCredits populates the relational title_credits index from
// titles.credits once when title_credits is empty. It reads candidate rows and
// closes the cursor before opening a write transaction so SQLite's single write
// connection cannot deadlock, and re-checks emptiness inside the transaction
// for idempotency.
func BackfillTitleCredits(ctx context.Context, db *sql.DB) (int, error) {
	var exists int
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM title_credits LIMIT 1)`).Scan(&exists); err != nil {
		return 0, fmt.Errorf("check title_credits empty: %w", err)
	}
	if exists != 0 {
		return 0, nil
	}

	rows, err := db.QueryContext(ctx, `
		SELECT id, credits
		FROM titles
		WHERE credits IS NOT NULL
		  AND TRIM(credits) != ''
		  AND TRIM(credits) != '[]'
	`)
	if err != nil {
		return 0, fmt.Errorf("list titles for credits backfill: %w", err)
	}

	type titleCreditSeed struct {
		id      int64
		credits string
	}
	var seeds []titleCreditSeed
	for rows.Next() {
		var seed titleCreditSeed
		if err := rows.Scan(&seed.id, &seed.credits); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan title credits for backfill: %w", err)
		}
		seeds = append(seeds, seed)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, fmt.Errorf("iterate titles for credits backfill: %w", err)
	}
	rows.Close()

	if len(seeds) == 0 {
		return 0, nil
	}

	backfilled := 0
	if err := database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		var existsInTx int
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM title_credits LIMIT 1)`).Scan(&existsInTx); err != nil {
			return fmt.Errorf("re-check title_credits empty: %w", err)
		}
		if existsInTx != 0 {
			return nil
		}

		w := NewTitleWriter(tx)
		for _, seed := range seeds {
			inserted, err := w.syncCreditsCountTx(ctx, seed.id, seed.credits)
			if err != nil {
				return fmt.Errorf("backfill credits for title %d: %w", seed.id, err)
			}
			if inserted > 0 {
				backfilled++
			}
		}
		return nil
	}); err != nil {
		return 0, err
	}

	return backfilled, nil
}
