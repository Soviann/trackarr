# Database & Persistence Specification

[← Back to Index](../INDEX.md)

---

## Storage Architecture
- Engine: SQLite 3 with Write-Ahead Logging (`WAL`).
- Driver: `github.com/mattn/go-sqlite3` with build tag `sqlite_fts5`.
- Path: `data/trackarr.db` (or `data/plextracker.db` on existing installs) (+ `-wal` and `-shm` sidecars).
- Connection Limits: `MaxOpenConns = 1` for `writeDB` (strict single-writer serialization); `MaxOpenConns = 4` for `readDB` (`mode=ro`).
- Performance Pragmas:
  - `_synchronous=NORMAL`: Eliminates blocking `fsync` calls on every transaction commit, drastically cutting I/O latency on NAS spinning disks while preserving 100% crash and OS corruption safety in WAL mode.
  - `_cache_size=-32000`: 32 MB page cache for accelerated FTS5 searches and multi-table joins.
  - `_temp_store=MEMORY` (`PRAGMA temp_store = 2`): Keeps temporary tables and sorting operations entirely in RAM.
- Maintenance & Checkpointing:
  - Daily maintenance cron at 04:30 (and on scheduled passes) runs `TaskWriter.PurgeCompletedTasks` (14-day retention for `dead` tasks) followed by `PRAGMA wal_checkpoint(PASSIVE)` to fold committed WAL pages back into the main database file without blocking concurrent operations.

## Core Architecture Rule: Reader vs Writer Pattern
To enforce compile-time write safety:
1. **Readers** (`internal/repository/*.go`):
   - Implemented as methods on repository structs accepting `database.DBTX` (`*sql.DB` or `*sql.Tx`), including read-only queries such as `StatsRepository` and `PeopleRepository`.
   - Read methods can query either the `writeDB` pool or a separate read pool (`readDB`).
2. **Writers** (`internal/repository/*_writer.go`):
   - Implemented on dedicated writer structs (e.g. `TitleWriter`, `SeasonWriter`, `EpisodeWriter`, `WatchEventWriter`, `TaskWriter`, `MatchEventWriter`).
   - **Constructor accepts only `*sql.Tx`**: `NewTitleWriter(tx *sql.Tx)`.
   - The Go compiler strictly rejects executing mutating SQL statements outside an explicit transaction block.
   - `TitleWriter` also exposes metadata-only catch-up helpers (`UpdateCreditsCatchUp`, `MarkCreditsRefreshed`) that invalidate `TagTitles`, `TagStats`, and `TagCalendar` post-commit without bumping `updated_at` or mutating user watch state, and maintains the relational `title_credits` index transactionally via `syncCreditsTx` across `Create`, `Update`, `UpdateCreditsCatchUp`, and `Merge` (while `Delete` / `BatchDelete` rely on `ON DELETE CASCADE`). Startup invokes `repository.BackfillTitleCredits(ctx, writeDB)` in `cmd/serve.go` immediately after `database.Migrate(writeDB)` — reading populated `titles.credits` rows and closing the cursor before opening `database.WithTxContext`, then re-checking emptiness inside the write transaction for idempotency.
   - **Cache-Tag Isolation (`NotificationLogWriter`)**: `internal/repository/notification_log_writer.go` requires `*sql.Tx`, stores UTC timestamps formatted as `"2006-01-02 15:04:05"`, auto-prunes `notification_log` to `MaxNotificationLogRows = 100` newest rows inside `Create`, chunks `ResolveDeferred` in 500-ID batches, and intentionally omits `database.MarkTxDirty(...)` so notification center writes never evict `TagTitles`, `TagStats`, or `TagCalendar` read caches.

## Critical Invariant: Nested Transaction Deadlock
Because `MaxOpenConns = 1`, acquiring a new write transaction while already holding a transaction will **permanently deadlock the server**:
- **Rule**: Never call another service or method that invokes `BeginTx` / `WithTxContext` from within an active transaction.
- **Rule**: Post-commit side effects (e.g. backfilling, push notifications, webhooks, queue dispatching) must be returned to the caller and executed **after** `WithTxContext` finishes and commits.

## Tables & Primary Schema Entities
- `titles`: Core media table. Columns: `id`, `type` (`movie`/`series`), `is_anime`, `year`, `status` (`watching`/`completed`/`dropped`/`plan_to_watch`), `match_status` (`confirmed`/`pending_review`/`unconfirmed`), `series_status` (`returning`/`ended`/`cancelled`/`in_production`), `tmdb_id`, `imdb_id`, `tvdb_id`, `anilist_id`, `simkl_id`, `external_source_id`, `radarr_id`, `sonarr_id`, `sonarr_deleted_at` (migration 048; non-null only when series is purged from Sonarr with `sonarr_id = NULL`), `arr_ignored`, `cover_url`, `trailer_key` (migration 058), `overview`, `credits` (JSON array retained as serialization source), `runtime`, `my_rating`, `tmdb_rating`, `tvdb_rating`, `anilist_rating`, `first_watched_at`, `last_watched_at`, `last_refreshed_at`, `credits_refreshed_at` (migration 053; nullable DATETIME stamping last TMDB extended-credits fetch/catch-up, cleared when TMDB ID changes or is removed), `next_air_date`, `next_air_episode`, `origin_country`, `total_watch_minutes`, `accent_hex`, `watch_providers`, `personal_notes`, `downloaded_at` (migration 050).
- `title_credits`: Relational cast & crew index (migration 059). Columns: `title_id` (FK `REFERENCES titles(id) ON DELETE CASCADE`), `name` (trimmed display name), `name_norm` (NFD accent-folded and lowercased via `normalizePersonText`), `role` (`director`, `writer`, `composer`, `actor`, or `""` when raw role is blank). Indexed by `idx_title_credits_norm_role(name_norm, role)` and `idx_title_credits_title(title_id)` for `PeopleRepository.Search`, `TitleRepository.ListByPersonNames`, `appendPersonFilterCondition`, and `StatsRepository.topPeopleFiltered` (chunked inserts ≤ 200 rows per statement, deduplicated per `(name_norm, role)` within a title).
- `title_names`: Multilingual and alternative aliases. Columns: `id`, `title_id`, `name`, `language`, `is_primary`.
- `title_names_fts` & `title_names_trigram_fts`: FTS5 virtual tables on `title_names.name` (`unicode61 remove_diacritics 2` for prefix search, and `tokenize='trigram'` for fuzzy typo/substring matching, migration 051).
- `title_genres`: Associated genres per title. Columns: `title_id`, `genre`.
- `title_relations`: Side stories, sagas, and franchise relations. Columns: `id`, `title_id`, `season_id`, `provider` (`anilist`/`tmdb`/`tvdb`), `external_id`, `relation_type` (`PREQUEL`/`SEQUEL`/`SPIN_OFF`/`SIDE_STORY`/`ALTERNATIVE`/`COLLECTION`), `format`, `title`, `cover_url`, `year`, `score`, `overview`, `sort_order`, `created_at`.
- `seasons`: Seasons of a series. Columns: `id`, `title_id`, `season_number`, `total_episodes`.
- `season_external_ids`: Per-part external IDs (split-cour anime). Primary Key: `(season_id, provider, external_id)`. Columns: `season_id`, `provider` (`anilist`), `external_id`, `anilist_episode_count`, `anilist_start_date`, `anilist_average_score`, `sort_order`, `created_at`, `updated_at`.
- `episodes`: Episodes per season. Columns: `id`, `season_id`, `episode`, `name`, `overview` (migration 058), `runtime` (migration 058), `air_date`, `watched`, `watched_at`, `external_source_id`, `downloaded_at` (migration 050).
- `watch_events`: Granular scrobble history log. Columns: `id`, `title_id`, `episode_id`, `source` (`plex`/`jellyfin`/`emby`/`manual`/`simkl`/`backfill`), `raw_payload`, `created_at`.
- `task_queue`: Asynchronous background jobs. Columns: `id`, `task_type` (flexible `TEXT`, relaxed from fixed CHECK constraint in migration 056; includes `enrichment`, `refresh`, `cover_fetch`, `anilist_push_season`, `anilist_push_movie`, `radarr_push`, `sonarr_push`, `generate_wrapped` [045], `sonarr_delete` [047], `arr_reconcile`, `jellyfin_rating_push` [052]), `payload`, `status` (`pending`/`running`/`sleeping`/`dead`), `attempts`, `max_attempts`, `run_at`, `day`, `created_at`, `updated_at`, `last_error`, `dedup_key`.
- `match_events`: Audit log for automated actions. Columns: `id`, `title_id`, `kind` (`auto_confirmed`, `season_attached`), `detail`, `created_at`.
- `season_audit_dismissals`: Discarded duplicate merge proposals. Primary Key: `(source_title_id, target_title_id)`. Columns: `source_title_id`, `target_title_id`, `created_at`.
- `wrapped_snapshots`: Immutable annual retrospective snapshots. Primary Key: `year`. Columns: `year`, `data_json`, `created_at` (migrations 044–046; empty snapshots are purged).
- `api_keys`: Machine-to-machine authentication tokens (migration 049). Columns: `id`, `name`, `key_hash`, `key_prefix`, `scopes`, `created_at`, `last_used_at`, `revoked_at`.
- `webauthn_credentials`: Registered WebAuthn/Passkey credentials for passwordless admin sign-in (migration 057). Columns: `id`, `label`, `credential_id` (BLOB UNIQUE), `public_key` (BLOB), `sign_count`, `transports`, `aaguid` (BLOB), `backup_eligible`, `backup_state`, `created_at`, `last_used_at`.
- `jellyfin_exclusions`: Ignored Jellyfin items excluded from future syncs and webhooks (migration 054). Columns: `id`, `external_source_id`, `title_name`, `title_type`, `tmdb_id`, `imdb_id`, `created_at`.
- `title_shares`: Revocable public single-title share tokens (migration 055). Columns: `id`, `title_id` (FK `ON DELETE CASCADE`), `token`, `token_hash` (UNIQUE), `token_prefix`, `created_at`, `revoked_at`.
- `notification_log`: In-app notification center log auto-pruned to the latest 100 rows (migration 060). Columns: `id`, `event`, `title`, `body`, `url`, `status` (`sent`/`failed`/`skipped`/`deferred`), `deferred` (`0`/`1` with `CHECK (deferred IN (0, 1))`), `read_at`, `created_at`. Indexes: `idx_notification_log_created_at(created_at DESC, id DESC)`, partial `idx_notification_log_unread(read_at) WHERE read_at IS NULL`, and partial `idx_notification_log_deferred(deferred) WHERE deferred = 1`.
- `settings`: Key-value configuration store (`admin_username`, `admin_password_hash`, `admin_recovery_key_hash`, `auth_mode`, `jwt_secret`, `tmdb_api_key`, `tvdb_api_key`, `gemini_api_keys`, `ai_provider`, `ai_base_url`, `ai_api_key`, `ai_model`, `anilist_client_id`, `anilist_client_secret`, `anilist_token`, `anilist_token_invalid`, `radarr_url`, `radarr_external_url`, `radarr_api_key`, `sonarr_url`, `sonarr_external_url`, `sonarr_api_key`, `prowlarr_url`, `prowlarr_api_key`, `jellyfin_url`, `jellyfin_api_key`, `jellyfin_user_id`, `jellyfin_webhook_secret`, `plex_webhook_secret`, `arr_webhook_secret`, `webhook_secret`, `vapid_public_key`, `vapid_private_key`, `push_subscription`, `notif_public_url`, `notif_ntfy_*`, `notif_webhook_*`, `notif_discord_*`, `notif_gotify_*`, `notif_telegram_*`, `notif_media_downloaded`, `notif_quiet_enabled`, `notif_quiet_start`, `notif_quiet_end`, `notif_morning_digest`, `metadata_language`, `enabled_watch_providers`, `saga_chronological_next_up`, `auto_open_imdb_on_rate`, `ical_group_same_day`, `calendar_token`, `refresh_job_progress`, etc.). Columns: `key`, `value`.

## Core Entity-Relationship Diagram

```mermaid
erDiagram
    titles ||--o{ title_names : has
    titles ||--o{ title_genres : tagged
    titles ||--o{ title_credits : credits
    titles ||--o{ title_relations : links
    titles ||--o{ title_shares : shares
    titles ||--o{ seasons : contains
    seasons ||--o{ season_external_ids : maps
    seasons ||--o{ episodes : contains
    titles ||--o{ watch_events : logs
    episodes o|--o{ watch_events : tracked_by
    titles ||--o{ match_events : audited
```

## Title Merge Invariants (`TitleWriter.Merge`)
When merging a `sourceID` title into `destID`:
1. **Type-Aware Season Safety**: Never synthesizes or migrates `seasons` rows when `dest` is a `movie` (nor when `dest` is a `series` with 0 source seasons, `seasonOffset == 0`, `sourceAniListID == 0`, and `destAniListID == 0`). `SeasonAuditService.Accept` enforces `source.Type == target.Type` (cross-type merges are rejected with `ErrMergeTypeMismatch`).
2. **Metadata & Integrations**: `COALESCE` transfers non-null fields from source (`sonarr_id`, `radarr_id`, `sonarr_deleted_at`, `my_rating`, `cover_url`, `overview`, `origin_country`, `watch_providers`, `downloaded_at`, `release_date`, `credits`, `tmdb_rating`, `anilist_rating`, `simkl_id`, `simkl_slug`, etc.).
3. **Arr Queue & Status Reconciliation**: `arr_ignored = MIN(dest.arr_ignored, source.arr_ignored)` preserves queue membership. Movie merges reconcile status (`completed` > `dropped` > `watching` > `plan_to_watch`), while series merges reconcile via `CombineMergedStatus` ordered by newest season block.
4. **Episode Collision Safety & Watch Time Preservation**: Colliding series seasons preserve watched status (`watched = 1`, `external_source_id`), re-parent `watch_events.episode_id` to dest episode IDs, move uncollided episodes, and delete redundant source episode rows without history loss. For movies, `total_watch_minutes` preserves `max(watch_events * runtime, dest.total_watch_minutes, source.total_watch_minutes)` without running the episode-sum query.
5. **Genres, Task Cleanup & Jellyfin Exclusions**: `title_genres` are merged (`INSERT OR IGNORE`), orphan `arr_push_<sourceID>` queue tasks are removed, and any discarded source `external_source_id` is recorded into `jellyfin_exclusions` (`INSERT OR IGNORE`) when `dest` already holds a distinct `external_source_id`.
6. **Relational Credits Re-Sync**: After deleting `sourceID` (`ON DELETE CASCADE` removes source rows in `title_credits`), `Merge` reads the coalesced `titles.credits` value on `destID` and re-syncs `title_credits` via `syncCreditsTx` within the same transaction.

