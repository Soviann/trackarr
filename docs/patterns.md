# Patterns & Codebase Map

[← Back to Index](INDEX.md)

---

## LLM Deep Dive Specifications
- Matching Pipeline & AI Auto-Confirm: `docs/dev/matching-pipeline.md`
- AniList GraphQL, Prequel Chaining & Multi-Parts: `docs/dev/anilist-sync.md`
- SQLite WAL, Writer/Reader Contracts & Deadlocks: `docs/dev/database-model.md`
- Radarr / Sonarr (*arr) Queue & Push Workflow: `docs/dev/arr-integration.md`
- Background Jobs & Task Queue Architecture: `docs/background-jobs.md`
- Native Go MCP Server (stdio): `docs/dev/mcp-server.md`

## Human / User Documentation
- Master Index: `docs/INDEX.md`
- Overview & Project Scope: `docs/overview.md`
- User Guide & Troubleshooting: `docs/user-guide.md`
- API Setup & Credentials: `docs/api-setup.md`
- Integrations & Webhooks: `docs/integrations.md`
- Deployment & Updates (3 Options): `docs/deployment.md`
- Maintenance & Operations: `docs/maintenance.md`
- Design Revamp Roadmap: `docs/roadmap-design-revamp.md`
- Evolution & Performance Roadmap (Q4 2026): `docs/roadmap-2026-q4.md`
- LLM Context Reference: `docs/llm.md`

---

## Backend (Go)

### CLI Commands (`cmd/` & `Makefile`)

| Command | File | Purpose |
|---|---|---|
| `serve` | `cmd/serve.go` | HTTP server (`DISABLE_BACKGROUND_TASKS` flag available). |
| `version` | `cmd/version.go` | Show application version, commit SHA, and build date. |
| `import` | `cmd/import.go` | Simkl backup import (`--dry-run` available). |
| `backfill-accents` | `cmd/backfill_accents.go` | Extract and persist dominant cover accent colors (`--force` flag). |
| `reset-password` | `cmd/reset_password.go` | Reset admin password and output a fresh emergency recovery key (`--password`, `--username`). |
| `sync-jellyfin-ratings` | `cmd/sync_jellyfin_ratings.go` | Outbound batch rating synchronization from Trackarr to Jellyfin library (`--dry-run`). |
| `trackarr-mcp` | `cmd/trackarr-mcp/` | Standalone native Go Model Context Protocol (MCP) server (27 tools, 2 resources, 3 prompts, `stdio` & Bearer-authenticated Streamable HTTP). |
| `make version` | `Makefile` | Print Trackarr version (`Trackarr vX.Y.Z`). |
| `make build` | `Makefile` | Build standalone production binary with dynamic `-ldflags` (`./tmp/trackarr`). |
| `make build-mcp` | `Makefile` | Build standalone MCP server binary with dynamic `-ldflags` (`./tmp/trackarr-mcp`). |
| `make reset-password` | `Makefile` | CLI wrapper to reset admin password locally (`PASSWORD=...`, `USERNAME=...`). |
| `make jellyfin-sync-ratings` | `Makefile` | CLI wrapper to sync ratings to Jellyfin (`DRY_RUN=1`, `JELLYFIN_URL=...`). |
| `make reset-import` | `Makefile` | Resets local DB and imports a Simkl backup (`BACKUP_FILE=`). |

### Schema & Models (`internal/model/`)

| Model | File | Description & Key Fields |
|---|---|---|
| `Title` | `internal/model/title.go` | `ID`, `Type`, `Status`, `SeriesStatus`, `MatchStatus`, `TMDBID`, `TVDBID`, `AniListID`, `SimklID`, `RadarrID`, `SonarrID`, `SonarrDeletedAt`, `ArrIgnored`, `OriginCountry`, `TotalWatchMinutes`, `WatchCount`, `AccentHex`, `WatchProviders`, `PersonalNotes`, `DownloadedAt`, `CreditsRefreshedAt`. |
| `TitleName` | `internal/model/title.go` | Multi-language and alternative alias names (`TitleID`, `Language`, `Name`). |
| `Season` | `internal/model/season.go` | `ID`, `TitleID`, `SeasonNumber`, `EpisodeCount`, `WatchedCount`, `AirDate`. |
| `Episode` | `internal/model/episode.go` | `ID`, `SeasonID`, `EpisodeNumber`, `Name`, `Watched`, `LastWatchedAt`, `DownloadedAt`. |
| `WatchEvent`| `internal/model/watch_event.go` | Scrobble log (`ID`, `TitleID`, `EpisodeID`, `Source`, `RawPayload`, `CreatedAt`). |
| `Task` | `internal/model/task.go` | Background queue item (`ID`, `Type`, `Payload`, `Status`, `Attempts`, `RunAt`, `DedupKey`). |
| `MatchEvent`| `internal/model/match_event.go` | Match audit trail (`ID`, `TitleID`, `Kind`, `Detail`, `CreatedAt`). |
| `Setting` | `internal/model/setting.go` | Key-value string pair (`Key`, `Value`). |
| `TitleRelation` | `internal/model/title_relation.go` | Side stories, movies, sagas, and franchise relations (`TitleID`, `SeasonID`, `Provider`, `ExternalID`, `RelationType`, `Format`, `MatchedTitleID`). |
| `NextEpisode` | `internal/model/title.go` | First unwatched episode projection (`ID`, `SeasonID`, `Episode`, `SeasonNumber`, `Name`, `AirDate`, `IsTBA`). |
| `ActivePlaybackSession` | `internal/model/playback.go` | In-memory active playback session (`Source`, `Player`, `TitleID`, `TitleName`, `TitleType`, `SeasonNumber`, `EpisodeNumber`, `DurationSec`, `ViewOffsetSec`). |
| `WrappedResponse` / `Stats` | `internal/model/stats.go` | Comprehensive statistics, cast/crew rankings (`top_actors`, `top_directors`, `top_writers`, `top_composers`), people search DTO (`PersonSearchResult`), and annual Wrapped payload (`WrappedResponse`, `WrappedAIPersona`, `WrappedArchiveItem`). |
| `APIKey` | `internal/model/api_key.go` | Machine-to-machine authentication credential (`ID`, `Name`, `KeyHash`, `KeyPrefix`, `Scopes`, `CreatedAt`, `LastUsedAt`, `RevokedAt`). |
| `JellyfinExclusion` | `internal/model/jellyfin_exclusion.go` | Ignored Jellyfin item exclusion (`ID`, `ExternalSourceID`, `TitleName`, `TitleType`, `TMDBID`, `IMDbID`, `CreatedAt`). |
| `TitleShare` / `PublicSharedTitle` | `internal/model/share.go` | Revocable public share link (`ID`, `TitleID`, `TokenHash`, `TokenPrefix`, `CreatedAt`, `RevokedAt`) and strict whitelist public DTO. |
| `NotificationLog` | `internal/model/notification_log.go` | In-app notification center entry (`ID`, `Event`, `Title`, `Body`, `URL`, `Status`, `Deferred`, `ReadAt`, `CreatedAt`) and `NotificationStatus*` constants. |

### Repositories (`internal/repository/`)

| Repository | Reader Methods (`DBTX`) | Writer Methods (`*sql.Tx`) |
|---|---|---|
| `JellyfinExclusion` | `Get`, `IsExcluded`, `List` | `Create`, `Delete` |
| `Share` | `GetActiveByTokenHash`, `GetActiveByTitleID`, `ListActiveWithTitle` | `Create`, `RevokeByID`, `RevokeByTitleID` |
| `NotificationLog` | `ListRecent` (clamped `1..100`), `CountUnread`, `ListDeferred`, `Exists` | `Create` (auto-prunes to 100 newest rows, no `MarkTxDirty`), `MarkRead`, `MarkAllRead`, `ResolveDeferred` (500-ID chunking) |
| `Title` | `GetByID` (computes `watch_count`, hydrates `episodes.downloaded_at`), `List` (supports `Person` & `PersonRole` filtering via `title_credits`), `ListAll`, `ListRatedTitles`, `ListTitlesNeedingCreditsCatchUp`, `ListByTMDBIDs` (500-ID chunked lookup with light relation hydration), `ListByPersonNames` (500-name chunked `title_credits.name_norm` lookup without pagination cap), `ListContinueWatching` (with saga smart next-up continuity resolution), `FindByExternalID`, `FindByNameAndType` (exact year, guarded on year=0), `ListOriginCountries`, `HasWatchedEpisodes`, `HasUnwatchedEpisodes`, search in `title_search.go` (SQLite FTS5 trigram fallback `title_names_trigram_fts`) | `Create`, `Update` (supports `FirstWatchedAt` / `LastWatchedAt` set & clear), `UpdateLastWatchedAt`, `MarkRefreshed`, `UpdateCreditsCatchUp`, `MarkCreditsRefreshed`, `WatchStatsRecalc`, `WatchTimestampsRecalc`, `ReplaceNames`, `AddMissingNames`, `Merge`, `Delete`, `BatchDelete`, `BatchStatus` (each mutating credit path maintains `title_credits` via `syncCreditsTx`; startup `BackfillTitleCredits`) |
| `APIKey` | `List`, `GetByHash`, `GetByID` | `Create`, `Revoke`, `Delete`, `UpdateLastUsedAt` |
| `TitleRelation` | `GetByTitleID`, `GetBySeasonID` | `UpsertBatch`, `DeleteForTitle` |
| `Season` | `GetByID`, `GetWithProgress`, `ListWithProgressByTitleID`, `WatchedEpisodeNumbers` | `GetOrCreate`, `UpdateRating`, `UpdateTotalEpisodes`, `Upsert` |
| `Episode` | `GetBySeasonID`, `GetByID`, `GetByIDAndTitleID`, `ListRewatchableByTitleID`, `ListRewatchableBySeasonID` | `GetOrCreate`, `ToggleWatched`, `BatchMarkWatched` (500-ID chunked), `BatchMarkUnwatched` (500-ID chunked), `UpdateMetadata`, `UpsertBatch`, `MarkWatched`, `MarkAllWatchedForTitle`, `MarkRewatchedBatch`, `SyncWatchState`, `ClearDownloadedForTitle` |
| `WatchEvent` | `CountByTitleID`, `ListByTitle`, `GetByIDAndTitleID`, `SummarizeByEpisodeID`, `SummarizeByTitleID` | `Create`, `BatchCreate`, `UpdateCreatedAt`, `Delete` |
| `Task` | `GetByID`, `ListPending`, `ListDead`, `ListPaginated`, `CountByStatus` | `Enqueue`, `EnqueueResult` (reports inserted/woken vs active dedup skip), `EnqueueWithDelay`, `FetchDue`, `Complete`, `Fail`, `RetryDead`, `RetryDeadBatch` (500-ID chunked dead-only reset), `ResetRunning`, `Delete`, `DeleteBatch`, `PurgeCompletedTasks` |
| `SeasonExternalID` | `Get`, `ListParts`, `ListPartsForTitle` | `Add`, `Stamp`, `StampIfEmpty`, `Delete`, `DeletePart`, `Reorder`, `UpdatePartMeta` (Multi-part season support) |
| `AniListCoverage` | `GetAniListCoverage` (exact counts + capped lists), `ListAniListPushableSeasons`, `ListAniListPushableMovies`, `FindSeasonByAniListID` | N/A (read-only) |
| `Genre` | `ListWithCounts` | `ReplaceForTitle` |
| `Setting` | `Get` | `Set`, `Delete` |
| `MatchEvent` | `ListRecent` (includes cover URL join) | `Create` |
| `SeasonAudit` | `DuplicateGroups`, `DuplicateSeriesGroups`, `IsDismissed` | `Dismiss` |
| `Stats` (`stats_overview.go`, `stats_credits.go`, `stats_wrapped.go`) | `TotalWatchMinutes`, `TopGenres`, `TopActors`, `TopDirectors`, `TopWriters`, `TopComposers` (via indexed `title_credits`), `CurrentStreak`, `BestStreak`, `GetWrappedData` | N/A (read-only) |
| `People` | `Search` (Unicode NFD accent-tolerant, case-insensitive, partial & multi-token credit search over indexed `title_credits` via `instr(name_norm, ?)`) | N/A (read-only) |
| `Wrapped` | `GetSnapshot`, `HasSnapshot`, `ListArchives` | `SaveSnapshot`, `DeleteSnapshot` |
| `Activity` | `List` (paginated scrobble events) | N/A (read-only) |
| `History` | `GetByTitleID` (title watch log with per-event `events` & normalized RFC3339 timestamps) | N/A (read-only) |

### Services (`internal/service/`)

| Service | File | Purpose | Deep Spec |
|---|---|---|---|
| `TitleService` | `internal/service/title.go` | Title CRUD, matching orchestration, rematching, merges | `docs/dev/matching-pipeline.md` |
| `Pipeline` | `internal/service/matching/pipeline.go` | Multi-source media matching pipeline with AI candidate disambiguation/verification, TMDB person/TV external IDs (`tmdb_person.go`), and rate-limited TMDB recommendations/trending discovery (`tmdb_discovery.go`, `RateLimiter` preserved across `SetTMDB`) | `docs/dev/matching-pipeline.md` |
| `LibraryService` | `internal/service/library.go` | User scrobbles, auto-completion, rating prompts, notifications, manual rewatches, watch-event editing, deletion & undo restore; post-commit `title.mutated` SSE (`SetEventBroker`) | `docs/dev/database-model.md` |
| `notifications.Dispatcher` | `internal/service/notifications/` | Concurrent multi-channel router (Web Push, ntfy, Generic JSON Webhook with HMAC-SHA256, Discord, Gotify, Telegram) with 5s timeout, URL/redirect SSRF validation, `SanitizeNotificationURL`, `WithTag`/`TagFromContext`/`WithDownloadMeta`, `WithLogDB`/`WithEventPublisher`/`WithClock`/`SetCoalescer`, `SendImmediate`, Quiet Hours deferral (`quiet_hours.go`), `TryLock`-guarded `ProcessQuietHoursDigest`, post-commit `notification.created`/`notification.read` SSE, and FR/EN templates (`internal/service/notif_i18n.go`) | `docs/integrations.md` |
| `notifications.Coalescer` | `internal/service/notifications/coalescer.go` | 15s sliding-window per-title coalescer for `EventMediaDownloaded` (generation-guarded timers, movie deduplication, series episode summing, localized FR/EN burst formatting, `Start`, race-safe `Flush`) | `docs/background-jobs.md` |
| `PushService` | `internal/service/push.go` | Web Push VAPID delivery (`buildPushPayload` emits optional `tag` from `TagFromContext` or non-default `EventFromContext`; omitted when empty; consumed as `data.tag \|\| 'trackarr'` in `frontend/public/sw.js`) | `docs/integrations.md` |
| `EventBroker` | `internal/service/event_broker.go` | Shared SSE pub/sub broker (`cmd/serve.go` -> `router.NewWithDeps` -> `PlaybackHubService`, `EventStreamHandler`, `LibraryService`, `ArrWebhookService`, `BackgroundService`, `TaskQueueWorker`, `notifications.Dispatcher`, `NotificationHandler`; closed via `defer eventBroker.Close()`) | `docs/background-jobs.md` |
| `PlaybackHubService` | `internal/service/playback_hub.go` | In-memory singleton managing active media playback sessions with thread-safe RWMutex and 4h TTL | `docs/patterns.md` |
| `JellyfinService` | `internal/service/jellyfin.go` | Jellyfin webhook ingestion (`PlaybackStop` scrobbles, `PlaybackStart` live sessions with auto-create, `UserDataSaved` rating sync & `ItemAdded` movie/series auto-add) | `docs/integrations.md` |
| `JellyfinSyncService` | `internal/service/jellyfin_client.go`, `jellyfin_ratings.go`, `jellyfin_unwatched.go`, `jellyfin_catchup.go` | Outbound rating synchronization (with direct `external_source_id`/`AnyProviderIdEquals` resolution and short-TTL cache), scheduled/manual inbound unwatched movie & series sync, and manual idempotent watched-media catchup via Jellyfin REST API | `docs/integrations.md` |
| `PlexService` | `internal/service/plex.go` | Plex webhook ingestion (`media.scrobble`, `media.rate`, `media.play`, `media.resume`, `media.stop`) | `docs/integrations.md` |
| `ArrService` | `internal/service/arr_client.go`, `arr_title.go`, `arr_reconcile.go`, `arr_activity.go` | Radarr/Sonarr proxy, push, live Arr status/seasons, season monitoring toggle, search trigger, deletion/exclusion cleanup, deduplicated NAS `disk_space[]`, and queue item removal | `docs/dev/arr-integration.md` |
| `ArrWebhookService` | `internal/service/arr_webhook.go` | Process Radarr/Sonarr download, upgrade, and delete events, update `downloaded_at`, attach `media_downloaded:<titleID>` tag + `DownloadMeta` for coalescing, push alerts, and emit post-commit `title.mutated` SSE (`SetEventBroker`, skipping no-ops) | `docs/integrations.md` |
| `AniListPushService` | `internal/service/anilist_push.go` | AniList GraphQL state push (per season part / movie) and shared post-commit `flagAniListTokenInvalid` expiry alert (`EventAniListTokenExpired`) | `docs/dev/anilist-sync.md` |
| `AniListSyncService` | `internal/service/anilist_sync.go` | AniList mapping coverage, deduplicated bulk outbound push (`PushAllToAniList`), and manual idempotent inbound list sync (`SyncInboundFromAniList`, dry-run by default) | `docs/dev/anilist-sync.md` |
| `BackfillService` | `internal/service/backfill.go` | Episode metadata backfilling (opens isolated writeDB tx) | `docs/dev/database-model.md` |
| `BackupService` | `internal/service/backup.go`, `backup_importers.go` | 1-Click JSON/CSV/Trakt exports, transactional archive import with dry-run (`BackupSummaryResult.Format`), IMDb CSV & Letterboxd CSV/ZIP importers, and bounded in-memory ZIP extraction | `docs/maintenance.md` |
| `CoverService` | `internal/service/cover.go` | Cover downloading and accent color extraction (`colorextract/`) | `docs/patterns.md` |
| `ProwlarrService` | `internal/service/prowlarr.go` | Prowlarr indexer search (releases), 64-entry `golang-lru/v2` release cache (`10m` default / `2m` query TTL, expired entries removed on lookup), and poster resolution | `docs/integrations.md` |
| `APILimiter` | `internal/service/ratelimiter.go` | Global 2 rps token bucket for external APIs | `docs/patterns.md` |
| `CalendarService` | `internal/service/calendar.go` | RFC 5545 iCalendar generation (with configurable same-day episode grouping via `ical_group_same_day`), token rotation & range queries | `docs/user-guide.md` |
| `BackgroundService` / `MetadataSyncService` | `internal/service/background.go` | Title metadata enrichment, synchronization (TMDB, AniList, TVDB), incremental extended credits catch-up (`CatchUpExtendedCredits`), and post-commit SSE (`refresh.progress`, bulk/single `title.mutated` via `SetEventBroker`) | `docs/background-jobs.md` |
| `Scheduler` | `internal/service/scheduler.go` | Periodic cron orchestrator (Jellyfin unwatched movie & series sync, daily refresh, extended credits catch-up, cover maintenance, automated backups, wrapped checks, 1-minute quiet-hours digest ticker via `SetNotificationDigest`) + allowlisted manual `RunJobNow` | `docs/background-jobs.md` |
| `SeasonAuditService` | `internal/service/seasonaudit.go` | Generalized duplicate movie/series and split anime season detection with direct or season-offset merge engine | `docs/dev/database-model.md` |
| `SimklImporter` | `internal/service/simkl.go` | Simkl backup archive parser and database populator | `docs/deployment.md` |
| `TaskQueueWorker` | `internal/service/taskqueue.go` | Asynchronous task execution engine with priority ordering (interactive pushes ahead of bulk enrichment), shared short-TTL Jellyfin item cache, and batch-coalesced post-commit SSE (`title.mutated`, `counts.changed` via `SetEventBroker`) | `docs/background-jobs.md` |
| `APIKeyService` | `internal/service/api_key.go` | Labeled API Key authentication, format validation, memory-throttled usage tracking | `docs/patterns.md` |
| `ShareService` | `internal/service/share.go` | Revocable single-title public share links, SHA-256 token lookup, strict whitelist DTO & OpenGraph resolver | `docs/patterns.md` |

### API Routes & Handlers (`internal/router/router.go`)

| Method | Path | Handler | Description |
|---|---|---|---|
| GET | `/api/health` | `handler.Health` | Health check endpoint |
| GET | `/api/config` | `auth.PublicConfig` | Pre-auth public configuration (Google Client ID, VAPID, Auth Mode, Setup status, Trusted Proxy flags, Metadata Language, Enabled Watch Providers) |
| POST | `/api/auth/setup` | `auth.Setup` | Initial admin account setup & emergency recovery key generation |
| POST | `/api/auth/login` | `auth.Login` | Local password login (Bcrypt, constant-time, rate-limited) |
| POST | `/api/auth/google` | `auth.GoogleCallback` | OAuth Google authentication |
| POST | `/api/auth/recover` | `auth.Recover` | Emergency recovery with key (`TRCK-...`) & auto-regeneration |
| POST | `/api/auth/change-password` | `auth.ChangePassword` | Authenticated password change & auto-regeneration |
| POST | `/api/auth/recovery-key/regenerate` | `auth.RegenerateRecoveryKey` | Regenerate emergency recovery key |
| POST | `/api/auth/logout` | `auth.Logout` | Clear JWT auth cookie |
| GET | `/api/admin/api-keys` | `adminAPIKeys.List` | List all labeled API keys |
| POST | `/api/admin/api-keys` | `adminAPIKeys.Create` | Create a new labeled API key with granular scopes |
| POST | `/api/admin/api-keys/{id}/revoke` | `adminAPIKeys.Revoke` | Revoke active API key |
| DELETE | `/api/admin/api-keys/{id}` | `adminAPIKeys.Delete` | Permanently remove API key |
| POST | `/api/webhook/jellyfin/{secret}` | `handler.HandleJellyfin` | Ingest scrobbles, UserDataSaved ratings, and ItemAdded titles from Jellyfin |
| POST | `/api/webhook/plex/{secret}` | `handler.HandlePlex` | Ingest scrobbles, `media.rate` ratings, and live playback events from Plex |
| POST | `/api/webhook/arr/{secret}` | `handler.HandleArr` | Ingest download/upgrade/delete events from Radarr & Sonarr, update `downloaded_at`, and push alerts |
| GET | `/api/calendar.ics` | `calendarHandler.ServeICS` | Public token-secured RFC 5545 iCalendar subscription feed (`?token=...`, groups same-day series episodes by default) |
| GET | `/api/calendar/events` | `calendarHandler.GetEvents` | In-app calendar events for interactive multi-view calendar |
| GET | `/api/calendar/token` | `calendarHandler.GetToken` | Retrieve active iCal subscription token & webcal URLs |
| POST | `/api/calendar/token/regenerate` | `calendarHandler.RegenerateToken` | Rotate iCal secret token |
| GET | `/api/covers/{filename}` | `covers.Serve` | Serve cached cover image |
| GET | `/api/share/{token}` | `share.GetPublicShare` | Public unauthenticated title share DTO (strict whitelist, 60s cache, rate-limited) |
| GET | `/covers/{filename}` | `covers.Serve` | Legacy top-level cover route without `/api` prefix |
| GET | `/api/titles` | `titles.List` | Paginated library list with filters (including `person` and `role`) and search |
| GET | `/api/playback/active` | `playbackHandler.GetActivePlayback` | Active playback session (204 No Content if idle, 200 OK with session payload) |
| GET | `/api/events` | `eventStreamHandler.ServeSSE` | Real-time Server-Sent Events stream (`playback.changed`, `title.mutated`, `refresh.progress`, `counts.changed`, `notification.created`, `notification.read`) |
| POST | `/api/auth/sessions/revoke-all` | `auth.RevokeAllSessions` | Increment `token_version` to revoke all active JWT cookies (blocked if proxy auth active) |
| GET/POST/DELETE | `/api/auth/passkeys*` | `passkeys.*` | WebAuthn Passkey registration, login, listing & removal (blocked if proxy auth active) |
| GET/POST/DELETE | `/api/admin/backups*` | `admin.*AutomatedBackup*` | List, run, download, delete & dry-run restore automated daily backups |
| POST | `/api/admin/system-settings/test/ai` | `adminSettings.TestAI` | Test configured AI provider (Gemini, Ollama local, OpenAI-compatible) |
| POST | `/api/titles` | `titles.Create` | Manually create a new title (supports optional `resolve_external_ids` for synchronous TMDB TV `tvdb_id`/`imdb_id` resolution and dedup backfill) |
| POST | `/api/titles/batch` | `titles.BatchCreate` | Bulk ingest titles (up to 100) with local regex URL parsing, deduplication, and task prioritization (exposed via `BatchImportSheet` on `/add`) |
| GET | `/api/titles/review-count` | `titles.ReviewCount` | Badge count for review/unconfirmed titles |
| GET | `/api/titles/resolve` | `titles.Resolve` | Preview external metadata before creating a title |
| GET | `/api/titles/continue-watching` | `library.ContinueWatching` | Continue watching grid list with progress, providers & next episode |
| GET | `/api/titles/upcoming` | `library.Upcoming` | Upcoming titles grid list |
| POST | `/api/titles/batch-delete` | `titles.BatchDelete` | Delete multiple titles |
| POST | `/api/titles/batch-status` | `titles.BatchStatus` | Bulk update title statuses |
| GET | `/api/titles/{id}` | `titles.GetByID` | Detailed title payload |
| GET | `/api/titles/{id}/recommendations` | `discover.GetRecommendations` | Similar TMDB recommendations for title (`6h` upstream cache without `TagTitles`, `/similar` fallback, live `readDB` reconciliation, `ScopeLibraryRead`) |
| PATCH | `/api/titles/{id}` | `titles.Update` | Update status, rating, or metadata |
| DELETE | `/api/titles/{id}` | `titles.Delete` | Delete title and cascade associations |
| POST | `/api/titles/{id}/ignore` | `titles.Ignore` | Delete title and record Jellyfin exclusion (`jellyfin_exclusions`) |
| POST | `/api/titles/{id}/rematch` | `titles.Rematch` | Update external IDs and title type, trigger re-enrichment |
| PUT | `/api/titles/{id}/external-ids` | `titles.SetExternalIDs` | Explicitly overwrite external IDs |
| POST | `/api/titles/{id}/merge` | `titles.Merge` | Merge source title into target |
| POST | `/api/titles/{id}/refresh` | `titles.RefreshOne` | Force immediate metadata refresh (supports `?sync=true` for synchronous execution) |
| GET | `/api/titles/{id}/share` | `share.GetTitleShare` | Get active share link for title (`204` if none) |
| POST | `/api/titles/{id}/share` | `share.CreateTitleShare` | Create or return active share link for title |
| DELETE | `/api/titles/{id}/share` | `share.RevokeTitleShare` | Revoke active share link for title |
| GET | `/api/titles/{id}/history` | `history.Get` | Detailed watch event history for title (grouped sessions + individual `events`) |
| POST | `/api/titles/{id}/rewatch` | `history.Rewatch` | Record manual rewatch (`movie`, `series`, `season`, or `episode` scope) on a completed title |
| PATCH | `/api/titles/{id}/history/{eventID}` | `history.UpdateEvent` | Update a watch event timestamp and recalculate episode/title watch dates |
| DELETE | `/api/titles/{id}/history/{eventID}` | `history.DeleteEvent` | Delete a watch event, revert episode/series status if sole event, and return undo snapshot |
| POST | `/api/titles/{id}/history/restore` | `history.RestoreEvent` | Restore a deleted watch event from undo snapshot and recalculate state |
| GET | `/api/tmdb/search` | `tmdbSearch.Search` | Search TMDB for movie or TV titles (supports `type=all` / `type=multi`) |
| GET | `/api/discover/trending` | `discover.GetTrending` | Weekly TMDB trending discovery (`type=all|movie|series|anime`, `1h` upstream cache without `TagTitles`, live `readDB` reconciliation, `ScopeLibraryRead`) |
| GET | `/api/anilist/search` | `anilistSearch.Search` | Search AniList for anime titles |
| GET | `/api/releases` | `releasesHandler.List` | Latest Prowlarr releases with posters & local match |
| POST | `/api/releases/add` | `releasesHandler.Add` | Direct 1-click title creation from release |
| PATCH | `/api/titles/{titleID}/episodes/{episodeID}` | `episodes.ToggleWatched` | Mark episode watched / unwatched |
| POST | `/api/titles/{titleID}/episodes/batch-watch` | `episodes.BatchMarkWatched` | Bulk mark episodes watched or unwatched (`watched: false`); `32768`-byte body limit, `2000`-ID cap (`400`), `500`-ID SQL chunking (including `distinctSeasonIDs` cursor-closed dedup) |
| GET | `/api/titles/{titleID}/seasons/{seasonID}/anilist/span-preview` | `seasonExternal.SpanPreview` | Preview 1→N multi-season AniList span candidates (`ScopeLibraryRead`, `30/min` rate limit, `readDB`) |
| POST | `/api/titles/{titleID}/seasons/{seasonID}/anilist` | `seasonExternal.AddAniListID` | Attach AniList ID to season (or batch `season_ids[]`, max 100, deduplicated, 4096B body, ownership check, single push; provisions S1 if `seasonID <= 0`) |
| DELETE | `/api/titles/{titleID}/seasons/{seasonID}/anilist/{externalID}` | `seasonExternal.RemoveAniListID` | Detach AniList part |
| PUT | `/api/titles/{titleID}/seasons/{seasonID}/anilist/order` | `seasonExternal.ReorderAniList` | Reorder AniList parts |
| POST | `/api/push/subscribe` | `push.Subscribe` | Register Web Push subscription |
| DELETE | `/api/push/subscribe` | `push.Unsubscribe` | Remove Web Push subscription |
| GET | `/api/notifications` | `notificationsHandler.List` | List recent in-app notification log entries (`limit` clamped `1..100`) and `unread_count` (`JWTAuth`) |
| POST | `/api/notifications/read-all` | `notificationsHandler.MarkAllRead` | Mark all unread notifications read and broadcast `notification.read` SSE (`JWTAuth`, registered before `/{id}/read`) |
| POST | `/api/notifications/{id}/read` | `notificationsHandler.MarkRead` | Idempotently mark one notification read (`400`/`404`) and broadcast `notification.read` SSE when changed (`JWTAuth`) |
| GET | `/api/stats` | `stats.Get` | Library metrics, genre/cast & crew distributions (`top_actors`, `top_directors`, `top_writers`, `top_composers`) & insight cards with timeframe, year and media type filters |
| GET | `/api/stats/wrapped` | `stats.GetWrapped` | Annual retrospective metrics, top favorites/releases & Gemini AI persona |
| GET | `/api/stats/wrapped/archives` | `stats.GetWrappedArchives` | List all archived Wrapped snapshots for gallery display |
| POST | `/api/stats/wrapped/generate` | `stats.RegenerateWrapped` | Force generation & SQLite persistence of Wrapped snapshot |
| GET | `/api/stats/activity` | `activity.List` | Paginated watch history feed |
| GET | `/api/match-events` | `matchEvents.List` | Audit trail of auto-matches |
| GET | `/api/genres` | `genres.List` | List genres with counts |
| GET | `/api/people` | `people.Search` | Search cast & crew across indexed `title_credits` with aggregated roles (`director`, `writer`, `composer`, `actor`) and distinct title counts |
| GET | `/api/person/{name}` | `personRadar.GetRadar` | Person filmography radar: cached TMDB profile & `combined_credits` reconciled live against `readDB` library (`ScopeLibraryRead`, graceful fallback when TMDB unconfigured/unavailable/unmatched) |
| GET | `/api/countries` | `titles.Countries` | List origin countries with counts |
| GET | `/api/settings` | `settings.Get` | User and app settings |
| GET | `/api/anilist/auth` | `anilistAuth.Authorize` | Generate AniList OAuth authorize URL |
| POST | `/api/anilist/token` | `anilistAuth.SaveToken` | Save AniList OAuth access token |
| DELETE | `/api/anilist/token` | `anilistAuth.Disconnect` | Disconnect AniList integration |
| `GET` | `/api/admin/counts` | `admin.Counts` | Dead tasks, pending validations (`pending_review + unconfirmed`, aligned with `TitleRepository.ReviewCount`), and `anilist_token_invalid` flag for admin hub badges |
| GET | `/api/admin/anilist/coverage` | `adminAniList.Coverage` | AniList mapping counts and unmapped anime seasons/movies (`JWTAuth`, capped at 200 items) |
| POST | `/api/admin/anilist/push-all` | `adminAniList.PushAll` | Enqueue deduplicated `anilist_push_season`/`anilist_push_movie` tasks for mapped anime (`JWTAuth`, `400` unconfigured, `409` invalid token) |
| POST | `/api/admin/anilist/sync-inbound` | `adminAniList.SyncInbound` | Manual inbound AniList list sync (`JWTAuth`, defaults `dry_run: true`, `400` bad JSON/unconfigured, `409` invalid token, sanitized `502` upstream error) |
| `GET` | `/api/admin/diagnostics` | `admin.Diagnostics` | SQLite/WAL, covers, backups, cache stats, scheduler job history & recent client errors |
| `POST` | `/api/admin/scheduler/{job}/run` | `admin.RunSchedulerJob` | Manually trigger an allowlisted scheduler job (`JWTAuth` only, `202` started, `400` unknown, `409` running) |
| `GET` | `/api/admin/shares` | `share.ListAdminShares` | List all active public share links with title metadata |
| `DELETE` | `/api/admin/shares/{id}` | `share.RevokeAdminShare` | Revoke an active public share link by ID |
| GET | `/api/admin/tasks` | `admin.ListTasks` | Task queue inspection |
| POST | `/api/admin/tasks/{id}/retry` | `admin.RetryTask` | Retry failed task |
| DELETE | `/api/admin/tasks/{id}` | `admin.DeleteTask` | Delete individual task |
| POST | `/api/admin/tasks/batch-delete` | `admin.DeleteTasksBatch` | Bulk delete tasks |
| POST | `/api/admin/tasks/batch-retry` | `admin.RetryTasksBatch` | Bulk retry selected dead tasks (max 1000 IDs, `JWTAuth`, `204 No Content`) |
| GET | `/api/admin/notifications` | `admin.GetNotificationPrefs` | Notification trigger preferences |
| PUT | `/api/admin/notifications` | `admin.UpdateNotificationPrefs` | Update notification trigger preferences |
| POST | `/api/admin/notifications/test` | `admin.TestNotificationChannel` | Send a localized test alert to a single notification channel (`webpush`, `ntfy`, `webhook`, `discord`, `gotify`, `telegram`) |
| GET | `/api/admin/arr` | `admin.GetArrSettings` | Radarr & Sonarr configuration |
| PUT | `/api/admin/arr` | `admin.UpdateArrSettings` | Update Radarr & Sonarr configuration |
| POST | `/api/admin/arr/reconcile` | `arr.ReconcileLibrary` | Enqueue Radarr/Sonarr library & episode availability reconciliation |
| GET | `/api/admin/auth-settings` | `auth.GetAuthSettings` | Get auth mode, trusted proxy status, and configuration state |
| PUT | `/api/admin/auth-settings` | `auth.UpdateAuthSettings` | Update auth mode (`google`, `password`, `hybrid`) |
| GET | `/api/admin/system-settings` | `adminSettings.GetSystemSettings` | Read current system configuration (including `app_version`, Quiet Hours defaults), masked secrets and webhook URLs |
| PUT | `/api/admin/system-settings` | `adminSettings.UpdateSystemSettings` | Update configuration in SQLite (validates `notif_quiet_start`/`notif_quiet_end` `HH:MM` and `notif_quiet_enabled`/`notif_morning_digest` booleans) & trigger client hot-reload |
| POST | `/api/admin/system-settings/test/tmdb` | `adminSettings.TestTMDB` | Test TMDB connection |
| POST | `/api/admin/system-settings/test/tvdb` | `adminSettings.TestTVDB` | Test TVDB connection |
| POST | `/api/admin/system-settings/test/gemini` | `adminSettings.TestGemini` | Test Gemini AI connection |
| POST | `/api/admin/system-settings/test/jellyfin` | `adminSettings.TestJellyfin` | Test Jellyfin API connection |
| POST | `/api/admin/system-settings/test/{app}` | `adminSettings.TestArr` | Test Radarr, Sonarr, Prowlarr connection |
| POST | `/api/admin/jellyfin/sync-ratings` | `adminSettings.SyncJellyfinRatings` | Sync Trackarr ratings to Jellyfin (supports `dry_run`) |
| POST | `/api/admin/jellyfin/sync-movies` | `adminSettings.SyncJellyfinMovies` | Backwards-compatible unwatched movie-only sync from Jellyfin (`plan_to_watch`, supports `dry_run`) |
| POST | `/api/admin/jellyfin/sync-unwatched` | `adminSettings.SyncJellyfinUnwatched` | Sync unwatched movies and series from Jellyfin into Trackarr as `plan_to_watch` (supports `dry_run`) |
| POST | `/api/admin/jellyfin/catchup-watched` | `adminSettings.CatchupJellyfinWatched` | Manual idempotent catchup of already-watched Jellyfin movies and episodes (`dry_run` defaults to `true` when omitted) |
| GET | `/api/admin/jellyfin/exclusions` | `adminSettings.ListJellyfinExclusions` | List ignored Jellyfin items |
| DELETE | `/api/admin/jellyfin/exclusions/{id}` | `adminSettings.DeleteJellyfinExclusion` | Remove a Jellyfin exclusion |
| POST | `/api/admin/system-settings/vapid/generate` | `adminSettings.GenerateVAPIDKeys` | Generate NIST P-256 VAPID keypair |
| POST | `/api/admin/refresh-all` | `admin.RefreshAll` | Trigger full library refresh (supports `?restart=true`) |
| GET | `/api/admin/refresh-all/status` | `admin.GetRefreshAllStatus` | Query current library refresh progress and state |
| POST | `/api/admin/refresh-all/cancel` | `admin.CancelRefreshAll` | Cancel or pause running library refresh job |
| GET | `/api/admin/export/json` | `admin.ExportJSON` | 1-Click lossless JSON v2 library backup download |
| GET | `/api/admin/export/sqlite` | `admin.ExportSQLite` | 1-Click compacted SQLite snapshot (`VACUUM INTO`) download |
| GET | `/api/admin/export/csv` | `admin.ExportCSV` | 1-Click spreadsheet CSV library export download |
| GET | `/api/admin/export/trakt` | `admin.ExportTrakt` | 1-Click Trakt.tv sync JSON export download |
| POST | `/api/admin/import` | `admin.ImportBackup` | Upload and import backup (.zip, .gz, .json, .csv; Trackarr, Simkl, Trakt, IMDb CSV, Letterboxd CSV/ZIP) with dry-run support and `BackupSummaryResult.Format` |
| GET | `/api/admin/season-audit` | `seasonAudit.List` | Suggested duplicate movie/series and multi-season merge proposals (`merge_mode`: `direct` \| `season`) |
| POST | `/api/admin/season-audit/accept` | `seasonAudit.Accept` | Execute direct duplicate merge (`season_number <= 0` or movie) or split-season attachment (`400` on cross-type mismatch) |
| POST | `/api/admin/season-audit/dismiss` | `seasonAudit.Dismiss` | Dismiss suggested duplicate or season proposal |
| GET | `/api/arr/{app}/rootfolder` | `arr.ProxyRootFolder` | Proxy root folder options from Radarr/Sonarr |
| GET | `/api/arr/{app}/qualityprofile` | `arr.ProxyQualityProfile` | Proxy quality profile options from Radarr/Sonarr |
| GET | `/api/arr/title/{id}` | `arr.GetTitleArr` | Get title Arr configuration, live status, episode counts, and Sonarr season details |
| GET | `/api/arr/activity` | `arr.GetActivity` | Live Radarr/Sonarr queue items (reconciled to `title_id`), health issues, and deduplicated `disk_space[]` (`arr:read`, 15s cache) |
| PUT | `/api/arr/title/{id}` | `arr.UpdateTitleArr` | Update title Arr configuration and status |
| DELETE | `/api/arr/title/{id}` | `arr.DeleteTitleArr` | Delete movie from Radarr or series from Sonarr (`delete_files`, `add_import_exclusion`), clearing Arr ID, title/episode `downloaded_at`, and updating `sonarr_deleted_at` |
| PUT | `/api/arr/title/{id}/seasons/{seasonNumber}` | `arr.UpdateSeasonMonitoring` | Toggle `monitored` for a single Sonarr season and return updated `ArrTitleDetails` |
| POST | `/api/arr/title/{id}/search` | `arr.SearchTitleArr` | Trigger immediate `MoviesSearch` (Radarr) or `SeriesSearch` (Sonarr) command |
| POST | `/api/arr/push/{id}` | `arr.PushToArr` | Send title directly to Radarr / Sonarr |
| POST | `/api/arr/queue/{id}/push` | `arr.PushToArr` | Push title from queue directly to Radarr / Sonarr |
| DELETE | `/api/arr/queue/{app}/{queueID}` | `arr.RemoveQueueItem` | Remove item from Radarr/Sonarr queue (`arr:write`, `remove_from_client=true`, `blocklist=false`, invalidates activity cache) |
| POST | `/api/client-errors` | `clientErrors.Handle` | Client-side error reporting |

### In-Memory Read Cache (`internal/cache/`)

- **Architecture**: Lightweight, thread-safe (`sync.RWMutex`) tag-indexed in-memory read cache (`Cache`).
- **Bounds & Expiry**: Configurable bounded capacity (default `maxEntries = 256`, FIFO eviction on overflow) and default safety `ttl = 5 * time.Minute` ensuring negligible memory footprint (< 5–10 MB RAM).
- **Domain Tags**: `TagTitles = "titles"`, `TagStats = "stats"`, `TagCalendar = "calendar"`.
- **Cached Read Endpoints**:
  - `LibraryHandler.ContinueWatching`: key `library:continue_watching`, tag `TagTitles`.
  - `LibraryHandler.Upcoming`: key `library:upcoming:<today>`, tag `TagTitles`.
  - `StatsHandler.Get`: key `stats:<timeframe>:<year>:<mediaType>`, tags `TagStats`, `TagTitles`.
  - `CalendarHandler.GetEvents`: key `calendar:events:<start>:<end>:<typeFilter>`, tags `TagCalendar`, `TagTitles`.
  - `GenreHandler.List`: key `genres:list:<rawQuery>`, tag `TagTitles`.
  - `PeopleHandler.Search`: key `people:search:<rawQuery>`, tag `TagTitles`.
  - `TitleHandler.Countries`: key `countries:list:<rawQuery>`, tag `TagTitles`.
  - `TitleHandler.ReviewCount`: key `titles:review_count`, tag `TagTitles`.
  - `PersonHandler.GetRadar` (upstream TMDB only): key `tmdb:person:<lang>:<normalized_name>`, `30m` TTL via `SetWithTTL` **without** `TagTitles` so local library writes never re-trigger TMDB fetches while live `readDB` reconciliation executes per request.
  - `DiscoverHandler.GetRecommendations` (upstream TMDB only): key `tmdb:recommendations:<mediaType>:<tmdbID>:<lang>`, `6h` TTL via `SetWithTTL` **without** `TagTitles` so local library writes never re-trigger TMDB fetches while live `readDB` reconciliation executes per request.
  - `DiscoverHandler.GetTrending` (upstream TMDB only): key `tmdb:trending:<type>:<lang>`, `1h` TTL via `SetWithTTL` **without** `TagTitles` so local library writes never re-trigger TMDB fetches while live `readDB` reconciliation executes per request.
- **Deterministic Post-Commit Invalidation**: Mutating transactional writers (`TitleWriter`, `EpisodeWriter`, `SeasonWriter`, `WatchEventWriter`, `TitleRelationWriter`, `GenreWriter`, `SettingWriter`, `SeasonExternalIDWriter`) mark active transactions dirty via `database.MarkTxDirty(tx, ...)`. Upon successful commit via `database.WithTxContext` (or `CommitTx`), all cached keys matching the dirty tags are atomically evicted post-commit. Transactions that fail or roll back never invalidate, eliminating cache stampedes and preventing stale reads.
- **Worker Jellyfin Item Cache (`TaskQueueWorker.jellyfinCache`)**: Separate bounded `cache.Cache` (`256` entries, `5m` TTL) shared across consecutive `jellyfin_rating_push` tasks to cache resolved Jellyfin items (and any fallback catalog fetch) without re-downloading the full Jellyfin library on every rating update.

---

## Frontend (Preact)

### Routing Conventions (`frontend/src/routes.ts`)
- **Single Source of Truth**: All route patterns live in `ROUTE_PATHS`, route builders in `routeTo` (including `routeTo.person(name, role?)` accepting `PersonRoleFilter`: `'all' | 'actor' | 'director' | 'writer' | 'composer' | 'crew'` with optional `?role=` query parameter).
- **API URL Rule**: `apiFetch` and `useApi` automatically prepend `/api`. Never write `apiFetch('/api/...')`.
- **Naming Rule**: SPA routes are singular (`/title/:id`), API routes are plural (`/api/titles/:id`).
- **Contextual Active Tab Highlighting (`getActiveTab` in `components/navItems.tsx`)**: Bottom navigation bar and lateral sidebar evaluate `getActiveTab(currentPath)` to preserve active tab context across nested workflows: `/admin/validate` and `/add` map to `/search` (`Explore`), `/continue-watching` and `/coming-up` map to `/` (`Collection`), `/releases` maps to `/calendar` (`Calendar`), while `/admin/*` subroutes remain mapped to `/admin`.
- **Code Splitting & Lazy Loading (`app.tsx`)**: Secondary sections (all Admin subpages, Stats, Wrapped, MatchReview, Help, Validate) are lazy-loaded via `lazy()` and wrapped in `<Suspense fallback={null}>`. Direct usage views (`Library`, `Search`, `TitleDetail`, `ComingUp`, `Calendar`, `ContinueWatching`, `Add`) remain synchronous for instant mobile first-load.
- **SPA HTTP Cache Headers (`internal/handler/spa.go`)**: Hashed assets under `/assets/*` serve `Cache-Control: public, max-age=31536000, immutable`. HTML documents (`index.html`) and client-side fallback routes serve `Cache-Control: no-cache, no-store, must-revalidate`.

### State Management (`frontend/src/store.ts`)
- `useTitleStore`: Zustand store for title listing, pagination, sorting (`localStorage`), and session-persistent filters (`status`, `type`, `is_anime`, `series_status`, `decade`, `release_from`, `release_to`, `genres`, `origin_country`, `my_rating_min`, `tmdb_rating_min`). Filters persist across title details and navigation, resetting only on explicit user action or reload.
- `useSearchStore`: Search query state, concurrent `/titles` + `/people?search=...` (`peopleResults`, `loadingPeople`, opt-out via `includePeople: false` in merge mode) execution under `_searchGen` race guard, `hasActiveFilters` helper, debounce, and TMDB toggle. Preserved across title/person detail drill-down navigation and restored on browser back button; automatically reset alongside filter drawer filters when exiting search to main sections, entering fresh search, or exiting merge mode.

### Components Map (`frontend/src/components/`)

| Component | File | Purpose |
|---|---|---|
| `Navbar` | `components/Navbar.tsx` | 5-tab bottom navigation bar (`Collection`, `Explore`, `Calendar`, `Stats`, `Admin`) with localized labels, safe-area hit targets, and accessible ARIA attributes |
| `AdminHeader` | `components/AdminHeader.tsx` | Reusable sticky header for admin pages with 34px circular back button, deterministic navigation, title, optional badge slot, and action children slot |
| `Sidebar` | `components/Sidebar.tsx` | Desktop collapsible lateral navigation sidebar (≥ 1024px) with Trackarr branding, vertical navigation tabs, active state indicators, `NotificationBell` utility row (when `onOpenNotifications` is provided), and collapse/expand toggle |
| `navItems` | `components/navItems.tsx` | 5-tab definitions (`navTabs`), SVG icons, and contextual active tab routing (`getActiveTab`) |
| `ActionDrawer` | `components/ActionDrawer.tsx` | Slide-up drawer exposing management actions for titles and seasons with GPU-accelerated translateY transitions, 38px docked handle elevated via `--live-playback-height` over active playback, and overscroll containment |
| `SectionCards` | `components/SectionCards.tsx` | 3-column hub cards header on Library page with poster slices backdrop and editorial titles |
| `SectionRow` | `components/SectionRow.tsx` | Section row header container with count pill and action buttons |
| `TitleCard` | `components/TitleCard.tsx` | Horizontal list card with progress bar, quick mark action, and caught-up status |
| `PosterCard` | `components/PosterCard.tsx` | 2:3 vertical grid poster card with type badge, quick mark +1 (44×44px touch target, event isolation), Arr availability badge, and Desktop Hover Card (`UX-1`) preview on fine pointers |
| `PosterHoverCard` | `components/PosterHoverCard.tsx` | Desktop contextual hover popover (280ms delay, `@media (hover: hover)`) with overview, ratings, next episode +1, watch providers, and ambient accent glow |
| `PosterTile` | `components/PosterTile.tsx` | Compact poster card for preset strips and grids with quick mark +1 (44×44px touch target, event isolation), Arr badge, and Saga Next-Up indicator badge with movie quick mark |
| `PosterStrip` | `components/PosterStrip.tsx` | Horizontal scrolling strip of poster thumbnails |
| `CoverImage` | `components/CoverImage.tsx` | Resilient image loader with fallback handling and caching |
| `CoverPlaceholder` | `components/CoverPlaceholder.tsx` | Geometric stylized placeholder when cover art is unavailable |
| `TypeBadge` | `components/TypeBadge.tsx` | Movie/Series badge with optional colored Arr top accent border |
| `ExternalLinks` | `components/ExternalLinks.tsx` | Discrete external inspection links (`TMDB ↗`, `AniList ↗`, `IMDb ↗`) with strict `target="_blank" rel="noopener noreferrer"` and click event isolation |
| `StatusBadge` | `components/StatusBadge.tsx` | Localized pill badge indicating watch and release statuses (*Watching*, *Completed*, *Plan to Watch* / *À voir*, *Dropped*, *Caught Up* / *À jour*) |
| `ArrBadge` | `components/ArrBadge.tsx` | State pill indicating Radarr/Sonarr status (*In Queue*, *Downloaded*, *Monitored*) |
| `FilterDrawer`| `components/FilterDrawer.tsx` | Compact filter panel with zero-reflow CSS Grid row collapse and GPU translateY transitions, docked handle row (`[ FILTERS (count) ⌃ ]` + scrolling chips), 3 sub-tabs, overscroll containment, and automatic close on page navigation |
| `SearchBar` | `components/SearchBar.tsx` | Docked search input bound to `useSearchStore` with media URL auto-detection (IMDb, TMDB, AniList), clear text `✕` button, and integrated filter trigger button with active count badge |
| `LivePlaybackIndicator` | `components/LivePlaybackIndicator.tsx` | Pulsing live playback pill mounted above bottom navigation displaying active playing title and player |
| `LivePlaybackDrawer` | `components/LivePlaybackDrawer.tsx` | Slide-up bottom sheet companion displaying active cover, title, season/episode (series), overview, and mark-watched action (`+1` for series, `Marquer vu` for movies) |
| `SeasonAniListStrip` | `components/SeasonAniListStrip.tsx` | Active season AniList score and multi-part management strip |
| `SeasonSideStories` | `components/SeasonSideStories.tsx` | Inline cards for side stories and movies recommended at the end of the active season |
| `SeasonTab` | `components/SeasonTab.tsx` | Interactive tab button for switching season views in TitleDetail |
| `EpisodeRow` | `components/EpisodeRow.tsx` | Episode listing row with title, air date, interactive toggle checkmark, keyboard-accessible `.info` trigger (`role="button"`, `Enter`/`Space`, `aria-expanded`), expanded `.overviewPanel` with **Mark up to here (N)** button (`min-height: 44px`, `spoilerShield`-gated, click/pointer isolated, duplicate-submit guard), and mobile horizontal Swipe-to-Complete gesture (`UX-3`) with haptic feedback |
| `FranchiseRelationsSection` | `components/FranchiseRelationsSection.tsx` | Combined Hub Bar & slide-up BottomSheet drawer for Sagas & Franchise tracking (progress bar, next chronological title, category filters, timeline/release sort toggle, 1-tap `+ À voir` creation with undo, direct `ArrPushSheet` modal, dynamic `accentHex` tinting on hub bar hover, icon background, progress fill and ambient drawer wash) and unified Watch History glance row (with `×N` `watchCount` badge when `> 1`) |
| `RecommendationsCarousel` | `components/RecommendationsCarousel.tsx` | Lazy-loaded horizontal TMDB recommendations carousel for `TitleDetail` (`IntersectionObserver` >= 640px / tap-to-expand on mobile, `Hide in library` chip, owned links, `+ Plan to Watch` with `UndoSnackbar`, `Radarr`/`Sonarr` opening `ArrPushSheet`) |
| `TitleHistory` | `components/TitleHistory.tsx` | Slide-up BottomSheet drawer displaying localized season/movie watch logs, `+ Rewatch` header trigger for `completed` titles, uniform/mixed `×N` rewatch badges, expandable per-event source pills, inline date editing, deletion with `UndoSnackbar` restoration, and parent title sync |
| `TitleDetailHero` | `components/TitleDetailHero.tsx` | Exports `TitleDetailTopBar` and `TitleDetailHero` (back/share header, tablet poster, title/meta/genres; imports `TitleDetail.module.css`) |
| `TitleDetailRatingsCard` | `components/TitleDetailRatingsCard.tsx` | External ratings summary and 1–10 inline tap rating strip card (imports `TitleDetail.module.css`) |
| `TitleDetailBento` | `components/TitleDetailBento.tsx` | Studio Bento season rail (`sortSeasonsRegularFirst` placing Specials `S0` last with localized `Specials`/`Spéciaux` labels), batch season watch toggle, spoiler-shield toggle, ascending `unwatchedUpToIds` catch-up wiring, episode listing, `SeasonAniListStrip`, and `SeasonSideStories` (imports `TitleDetail.module.css`) |
| `TitleDetailCastCrew` | `components/TitleDetailCastCrew.tsx` | Credit JSON parsing, localized key crew/actor grouping, `/person/:name?role=...` navigation, and 10-actor expand toggle (imports `TitleDetail.module.css`) |
| `RewatchSheet` | `components/RewatchSheet.tsx` | Slide-up BottomSheet modal for recording manual rewatches on `completed` titles (date picker for movies; full-series, season, or single-episode scope + date picker for series/anime) |
| `RematchSheet`| `components/RematchSheet.tsx` | TMDB search & manual ID fixer for titles or season AniList parts (with inline 3-action 1→N multi-season span confirmation inside its single `BottomSheet`) |
| `AniListSheet`| `components/AniListSheet.tsx` | Slide-up modal sheet for editing AniList multi-part season associations |
| `MatchReviewCard` | `components/MatchReviewCard.tsx` | Review card with external ID chips, confirm, and fix actions |
| `RatingPrompt`| `components/RatingPrompt.tsx` | 10-star rating popup with AniList / IMDb shortcuts |
| `EditSheet` | `components/EditSheet.tsx` | Quick edit for status, type, and display title (with optional Sonarr deletion when marking series dropped) |
| `ArrPushSheet` | `components/ArrPushSheet.tsx` | Slide-up modal sheet to configure options, push titles to Radarr/Sonarr, toggle Sonarr per-season monitoring chips, trigger Search now, and delete linked movies/series from Radarr/Sonarr with inline confirmation |
| `ReleaseDetailSheet` | `components/ReleaseDetailSheet.tsx` | Slide-up modal sheet displaying torrent metadata, scene release name, external links and 1-click addition button |
| `NextEpisodeHero` | `components/NextEpisodeHero.tsx` | Prominent call-to-action hero card with 1-click next episode mark, binge duration estimator, and Continue Saga chronological sequel card when caught up or completed |
| `PersonalNotesCard` | `components/PersonalNotesCard.tsx` | Private memo/notes card on title detail with debounced auto-save |
| `WatchProviderBadges` | `components/WatchProviderBadges.tsx` | Streaming provider badges (Netflix, Prime Video, Disney+, Apple TV+, Max, Canal+, Crunchyroll, Paramount+, ADN) |
| `CalendarMonthGrid` | `components/CalendarMonthGrid.tsx` | 7-column monthly interactive grid with today indicator & selected day release cards |
| `CalendarWeekTimeline` | `components/CalendarWeekTimeline.tsx` | 7-day weekly timeline view with rich release cards |
| `CalendarIcalModal` | `components/CalendarIcalModal.tsx` | iCal subscription modal built on `BottomSheet` (1-click URL copy, Apple/Google links, and token rotation) |
| `PersonFilmographyDrawer` | `components/PersonFilmographyDrawer.tsx` | Slide-up modal sheet listing role-filtered filmography and library titles for a given cast/crew member (`actor`, `director`, `writer`, `composer`) with role icon/label and link to `/person/:name?role=...` |
| `PrimeBadge` | `components/PrimeBadge.tsx` | Amazon Prime Video source badge |
| `ConfirmationDrawer` | `components/ConfirmationDrawer.tsx` | Slide-up confirmation modal with affirmative/cancel actions and optional `children` slot (mass confirm in MatchReview, season merges in AdminSeasonAudit, disconnect in AdminAniList, re-adding deleted series in TitleDetail, queue removal options in AdminDiagnostics) |
| `ArrUnlinkDrawer` | `components/ArrUnlinkDrawer.tsx` | Slide-up 3-way modal prompting whether to delete from Arr or unlink only upon rematch or external ID modification |
| `UndoSnackbar` | `components/UndoSnackbar.tsx` | Universal floating undo notification with perimeter radial/clock timer countdown (5s) for state-changing actions (+1, episode/movie mark, title deletion) |
| `CollapsibleSection` | `components/CollapsibleSection.tsx` | Foldable accordion container with toggle indicator |
| `useSwipeDownToClose` | `hooks/useSwipeDownToClose.ts` | Reusable touch hook managing drag offset, single-touch guard, internal scroll check (scrollTop > 0), event isolation, and threshold close |
| `useIsDesktop` | `hooks/useIsDesktop.ts` | Reactive media query listener for desktop viewports (`min-width: 1024px`) with safe SSR fallback |
| `useKeyboardShortcuts` | `hooks/useKeyboardShortcuts.ts` | Global power user keyboard shortcut listener (`Cmd+K` / `Ctrl+K` & `/` search trigger, `Escape` drawer & dialog dismissal) |
| `CommandPalette` | `components/CommandPalette.tsx` | Keyboard-driven quick actions palette (`PATCH /titles/:id/episodes/:epId` toggle & undo, `GET /titles/resolve?q=...` typed as `MatchResult` with guarded `names` & year parsing, `POST /titles` with `names: TitleName[]`) |
| `BottomSheet` | `components/BottomSheet.tsx` | Slide-up modal sheet with drag gestures and backdrop |
| `BatchImportSheet` | `components/BatchImportSheet.tsx` | Bulk add modal built on `BottomSheet` for `/add`, exposing `POST /api/titles/batch` (`parseBatchLines`, `N / 100` guard, default `TitleStatus`, clickable `/title/:id` result summary) |
| `PullToRefresh`| `components/PullToRefresh.tsx` | Touch-based pull-to-refresh wrapper with disabled state when drawers or dialog sheets are open |
| `SwipeActions`| `components/SwipeActions.tsx` | Swipeable item revealing action buttons with zero-reflow CSS Grid row collapse and GPU slide-out exit animation |
| `ErrorBanner` | `components/ErrorBanner.tsx` | Dismissible alert banner for API and network errors |
| `ErrorBoundary` | `components/ErrorBoundary.tsx` | React error boundary with error recovery fallback |
| `NotificationBell` | `components/NotificationBell.tsx` | Bell trigger with `header` (mobile `< 1024px`, 44×44px) and `sidebar` (desktop `>= 1024px`, expanded/collapsed) variants, `99+` unread badge cap, and unread count in `aria-label` |
| `NotificationSheet` | `components/NotificationSheet.tsx` | `BottomSheet` notification center showing recent alerts, unread pill, guarded *Mark all read*, loading/error/empty states, status/deferred badges, and `isSafeInternalURL` navigation guard |
| `NotificationBellProvider` | `context/NotificationContext.tsx` | Context supplying `{ unreadCount, open }` to `Library` with safe default for standalone tests |
| `useNotifications` | `hooks/useNotifications.ts` | Fetches `/notifications?limit=50`, defensively parses array/undefined responses, refreshes on `notification.created`/`notification.read` SSE, guards stale requests, and exposes `markRead`/`markAllRead` |
| `proxyAuth` | `utils/proxyAuth.ts` | Reactive trusted-proxy auth state, `sessionStorage`-guarded reload helper, and `403` event dispatcher |
| `typeIcons` | `components/typeIcons.tsx` | Reusable SVG icon helpers for media types (movie, series, anime) |

### Design Tokens & Theming (`frontend/src/tokens.css`)
- **Theme Variables**: 4 distinct themes (`vault`, `cyber`, `sunset`, `emerald`).
- **Contrast Token**: `--accent-fg` dynamically guarantees WCAG compliant text contrast on top of `--accent` across all themes (dark background `var(--bg)` on Vault, Cyber, Sunset, and Emerald).
- **Secondary Text Token**: `--ink-mute` is calibrated across all themes to meet WCAG AA contrast (≥ 4.5:1 on dark background).
- **Brand Tokens**: Dedicated tokens `--brand-imdb`, `--brand-tmdb`, `--brand-tvdb`, `--brand-anilist`, `--brand-radarr` (`#ffc230`), and `--brand-sonarr` (`#00c0ff`).
- **Dynamic SVG Theming**: SVGs use `currentColor` or CSS variables (`var(--accent)`, `var(--ink)`, `var(--ink-dim)`) instead of static JS imports from `theme.ts`.
- **Skeleton Shimmer Waves**: `--skeleton-bg` token combined with `@keyframes shimmerWave` provides directional animated gradient waves across all loading skeletons.

### Pages Map (`frontend/src/pages/`)

| Route | Page Component | File | Description / Layout |
|---|---|---|---|
| `/` | `Library` | `pages/Library.tsx` | Main library fluid grid (2-8 columns), mobile header `NotificationBell` (`< 1024px`, shown even when proxy logout is hidden), custom filters, bottom navigation, and 500ms debounced `title.mutated` SSE refresh (invalidates store and force-refreshes loaded strips) |
| `/releases` | `Releases` | `pages/Releases.tsx` | Prowlarr releases feed with multi-indexer filters and 1-click addition |
| `/continue-watching` | `ContinueWatching` | `pages/ContinueWatching.tsx` | In-progress titles, quick watch buttons, unwatched episodes tracking, and 500ms debounced `title.mutated` SSE refresh |
| `/calendar` | `Calendar` | `pages/Calendar.tsx` | Multi-view calendar (month, week, list) and iCal feed subscription |
| `/coming-up` | `ComingUp` | `pages/ComingUp.tsx` | Dedicated upcoming airing page with at-a-glance next air dates and episode tags |
| `/search` | `Search` | `pages/Search.tsx` | Full-text library search and concurrent People search (`GET /api/people`, hidden in merge mode, suppresses empty-results card on people hits) with mobile docked bar, desktop sticky top header (>= 1024px), adaptive Poster Grid / List view toggle, 150ms local debouncing, external discovery deduplication (filtering out titles already in library with badge or empty notice), full-card clickability on owned titles, and discrete external inspection links (`TMDB ↗`, `AniList ↗`, `IMDb ↗`) |
| `/add` | `Add` | `pages/Add.tsx` | Live weekly trending feed (`All`, `Movies`, `Series`, `Anime` tabs fetching `/api/discover/trending` when query is empty, `hideInLibrary`, owned full-card links with status & personal rating badges, 1-tap `+ Plan to Watch`/`+ Watching` with `UndoSnackbar`, empty TMDB fallback), header **Batch add** button opening `BatchImportSheet`, plus debounced search across TMDB & AniList with discrete external inspection links (`TMDB ↗`, `AniList ↗`, `IMDb ↗`), local library cross-checking (`In Library ↗`), and URL/share-target routing |
| `/stats` | `Stats` | `pages/Stats.tsx` | Decomposed watch metrics, unified 4-role Top Cast & Crew selector (*Actors*, *Directors*, *Writers*, *Composers*), and genre charts with responsive desktop Bento grid and accessible ARIA meters |
| `/title/:id` | `TitleDetail` | `pages/TitleDetail.tsx` | Detailed title page composing `TitleDetailHero` (`TitleDetailTopBar`, `TitleDetailHero`), `TitleDetailRatingsCard`, `TitleDetailBento`, and `TitleDetailCastCrew` for responsive Studio Bento (`UX-2`), zero-reflow GPU ambient glow mesh (`.ambientMesh` with `--cover-accent-glow`, `--cover-accent-wash` dual radial gradients), full-bleed cover hero on mobile (<640px), centered single-column (<1024px), and 2-column Studio Sidebar & Bento Box on desktop (>=1024px) with `×N` watch count badge, `+ Rewatch` action (`RewatchSheet`) inside the `Watch History` drawer on `completed` titles, synchronized seasons rail (regular seasons first, Specials `S0` last via `sortSeasonsRegularFirst`), internal episodes scroll (max-height 520px), optimistic `handleMarkUpToHere` catch-up with 5s `UndoSnackbar` rollback, expandable Cast & Crew section with separated localized key crew (`Director`, `Writer`, `Composer`) and actors clamped to 10 entries with progressive toggle and `/person/:name?role=...` deep links, lazy-loaded `RecommendationsCarousel` at bottom of `.mainCol` when `tmdb_id > 0`, 500ms debounced `title.mutated` SSE refresh (`useEffect` before early return, filtered by `title_id` / `bulk` / empty payload), and keyboard shortcuts (`W` for next episode, `1..9` for regular seasons excluding `S0`) |
| `/person/:name` | `PersonTitles` | `pages/PersonTitles.tsx` | Person Filmography Radar fetching `GET /api/person/{name}`: artist hero (portrait with fallback, localized department, bio toggle, TMDB/IMDb links), completion `progressbar` gauge, personal average rating, degraded TMDB notices, `?role=` filter pills (`All`, `Actor`, `Director`, `Writer`, `Composer`, dynamic `Crew`) via `history.replaceState`, 5-mode sort selector (undated last), split "In My Collection" (`TitleCard`) and "Missing to Discover" sections, and 1-click `+ Plan to Watch` (`UndoSnackbar`) + `Radarr`/`Sonarr` (`resolve_external_ids: true` -> `ArrPushSheet`) |
| `/wrapped`, `/wrapped/:year` | `Wrapped` | `pages/Wrapped.tsx` | Annual retrospective stories player and historical archives gallery |
| `/login` | `Login` | `pages/Login.tsx` | Local password login, Google OAuth authentication, or trusted-proxy/403 notice |
| `/setup` | `Setup` | `pages/Setup.tsx` | Initial administrative setup and emergency recovery key generation (redirects home in trusted-proxy mode) |
| `/match-review` | `MatchReview` | `pages/MatchReview.tsx` | Review queue for unconfirmed and low-confidence title matches with swipe-to-reveal *Confirm*, *Fix Match*, and *Ignore* (`POST /api/titles/{id}/ignore`) actions (no full-swipe auto-trigger) |
| `/admin` | `Admin` | `pages/Admin.tsx` | Admin Hub with responsive 2-column navigation grid (1040px), live status badges (including amber AniList expired token warning and backup count), `sseConnected` prop from `app.tsx` disabling 2s refresh polling when SSE is live, and `refresh.progress` / `counts.changed` listeners |
| `/admin/backups` | `AdminBackups` | `pages/AdminBackups.tsx` | Dedicated Backup & Data Management page (840px): 1-click exports, import dropzone with dry-run preview `BottomSheet` displaying detected `format` badge, automated daily backups vault (7-day rolling rotation), and sticky AdminHeader |
| `/admin/settings` | `AdminSettings` | `pages/AdminSettings.tsx` | System settings (840px): Appearance & Localization (stylized theme, interface/metadata language dropdowns, and preference switches including `saga_chronological_next_up`, `auto_open_imdb_on_rate`, `ical_group_same_day`), Streaming Platforms (stylized multi-select dropdown), and Metadata & AI keys at bottom |
| `/admin/auth` | `AdminAuth` | `pages/AdminAuth.tsx` | Authentication & Security (840px): Access mode (hybrid/local/Google OAuth), local credentials, emergency recovery key, trusted-proxy status notice, API Keys management, and sticky AdminHeader |
| `/admin/arr` | `AdminArr` | `pages/AdminArr.tsx` | Arr Stack management: Radarr, Sonarr & Prowlarr connection settings, live connection tests, 2-column desktop grid for standard/anime defaults, and sticky AdminHeader |
| `/admin/tasks` | `AdminTasks` | `pages/AdminTasks.tsx` | Background task queue & diagnostics: widescreen scannable layout (1200px), sticky AdminHeader, and centered floating batch action bar supporting bulk delete and dead-only **Retry selected** (`POST /api/admin/tasks/batch-retry`) |
| `/admin/diagnostics` | `AdminDiagnostics` | `pages/AdminDiagnostics.tsx` | Diagnostics Center: live `*arr` queue/health with cancel/blocklist removal, NAS disk space gauges, manual *Run* buttons for allowlisted scheduler jobs, SQLite/WAL storage, cache metrics, backups & recent browser errors |
| `/admin/shares` | `AdminShares` | `pages/AdminShares.tsx` | Centralized management of active public share links with copy URL and 1-click revoke |
| `/s/:token` | `PublicShare` | `pages/PublicShare.tsx` | Standalone unauthenticated single-title share view (no app nav, OpenGraph meta tags via `SPAHandlerWithShare`) |
| `/admin/notifications` | `AdminNotifications` | `pages/AdminNotifications.tsx` | Notifications & External Channels: VAPID keys & subject, Web Push test, trigger switches, Quiet Hours controls (enable, morning digest, start/end `HH:MM`, local-timezone note via `/api/admin/system-settings` with `quietDirty` tracking), and collapsible External Channels (`ntfy` primary, Generic JSON Webhook, Discord, Gotify, Telegram) with per-channel **Send Test** |
| `/admin/jellyfin` | `AdminJellyfin` | `pages/AdminJellyfin.tsx` | Media Servers & Webhooks: Jellyfin & Plex webhook secrets/URLs/last scrobble stats, Jellyfin API settings, connection test, outbound rating sync, manual unwatched media sync (movies & series), manual watched-media catchup with mandatory dry-run preview `BottomSheet`, *Ignored Jellyfin Titles* exclusions management (`GET`/`DELETE /api/admin/jellyfin/exclusions`), and setup guides |
| `/admin/anilist` | `AdminAniList` | `pages/AdminAniList.tsx` | AniList OAuth integration (840px): connection status, expired warning banner, mapping coverage card with `/title/:id` links, manual bulk resync, inbound import/catch-up with mandatory dry-run `BottomSheet`, disconnect confirmation modal, and sticky AdminHeader |
| `/admin/season-audit` | `AdminSeasonAudit` | `pages/AdminSeasonAudit.tsx` | Generalized duplicate & season audit: movie/series & match-status badges, responsive visual diff connectors (1200px), direct duplicate merge vs split-season modal drawer, and sticky AdminHeader |
| `/admin/validate` | `Validate` | `pages/Validate.tsx` | Match validation & rematching workspace: interactive status picker, live TMDB search (`Movie`/`TV` toggle), search drawer, and merge utilities |
| `/admin/help` | `Help` | `pages/Help.tsx` | In-app user guides, FAQs, and setup instructions accordion |
| `/anilist/callback` | `AnilistCallback` | `pages/AnilistCallback.tsx` | AniList OAuth authorization code return handler |

---

## Core Invariants & Engineering Rules

1. **SQLite Single Writer**: SQLite connection pool is locked to `MaxOpenConns=1`. Never open nested transactions.
2. **Frontend Re-Embed**: `dist/` is embedded in the Go binary. After editing frontend and running `make test-front`, run `touch main.go` so `air` re-embeds the assets.
3. **PWA Cache Busting**: The service worker caches aggressively. When validating UI changes in the browser, append `?t=$(date +%s)` to the test URL.
4. **Title Merge Semantics (`TitleWriter.Merge`)**: Consolidating source into dest skips season synthesis/migration on `movie` targets (and on 0-season `series` when `seasonOffset == 0 && sourceAniListID == 0 && destAniListID == 0`), transfers missing external IDs and metadata (`sonarr_id`, `radarr_id`, `sonarr_deleted_at`, `my_rating`, `cover_url`, `overview`, `downloaded_at`, `release_date`, `credits`, `tmdb_rating`, `anilist_rating`, `simkl_id`, `simkl_slug`, etc.) via `COALESCE`, maintains `arr_ignored = 0` if either was queued, preserves watched state (`watched = 1`, `external_source_id`) on colliding series season episodes without dropping history, re-parents `watch_events.episode_id`, copies `title_genres`, reconciles movie statuses (`completed` > `dropped` > `watching` > `plan_to_watch`), preserves movie `total_watch_minutes` (`max(watch_events*runtime, dest, source)`), recalculates series `total_watch_minutes`, records any discarded source `external_source_id` into `jellyfin_exclusions` (`INSERT OR IGNORE`) when `dest` already holds a distinct `external_source_id`, purges orphan `arr_push_<sourceID>` tasks, and re-syncs `title_credits` on `destID` via `syncCreditsTx` after `DELETE FROM titles WHERE id = sourceID` cascades source rows.
5. **Frontend i18n & Hardcoded Text Prevention**: English is the source language for all code, components, tests, and comments. Hardcoded French strings or French comments outside `locales/fr.ts` are forbidden and systematically enforced by both `make test-front` (`src/i18n/i18n-audit.test.ts`) and `make lint-front` (`npm run lint:i18n`). Exclusions for legitimate proper names or specific test assertions require an explicit `// i18n-ignore` inline annotation.
6. **Responsive Ergonomics & Desktop Navigation**: Viewports ≥ 1024px engage `Sidebar` (collapsible rail persisted in `localStorage`) and fluid shelf grid (`auto-fill, minmax(105px..160px, 1fr)`). Navigation state follows contextual highlighting (`getActiveTab`) where `/add` and `/admin/validate` preserve the `Explore` tab context, `/continue-watching` and `/coming-up` preserve `Collection`, and `/releases` preserves `Calendar`.
7. **Opt-In Trusted Proxy Authentication (`internal/middleware/proxy_auth.go`)**: Disabled by default (`TRUSTED_PROXY_HEADER=""`). `CaptureRawRemoteIP` runs before `middleware.RealIP` in `internal/router/router.go` so `TRUSTED_PROXY_CIDRS` validates the raw TCP peer IP (never `X-Forwarded-For`). `UnifiedAuth` preserves API-key precedence before proxy-header lookup and sets `AuthTypeContextKey = "session"` for proxy-authenticated requests.
