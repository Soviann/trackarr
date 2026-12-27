# Background Jobs & Task Queue Architecture

[← Back to Index](../INDEX.md)

This document describes Trackarr's background execution engine, scheduled services, and asynchronous task queue.

---

## 🏗️ Architecture Overview

Trackarr employs an entirely self-contained, in-process background execution architecture (no Redis, Celery, or system crons required). It consists of two primary subsystems coordinated under a shared lifecycle:

```mermaid
graph TD
    subgraph "Application Runtime (cmd/serve.go)"
        A[HTTP Router & Webhooks]
        B[Daily Ticker — BackgroundService]
        C[Task Queue Worker — TaskQueueWorker]
        D[Shared APILimiter: 2 rps]
        WG[Shutdown sync.WaitGroup]
    end

    subgraph "Storage & Queue (SQLite WAL)"
        DB[(trackarr.db)]
        TQ[(task_queue table)]
    end

    subgraph "External Providers"
        TMDB[TMDB API]
        TVDB[TheTVDB API]
        AL[AniList GraphQL]
        ARR[Radarr / Sonarr]
    end

    B -->|24h Ticker & Startup Pass| DB
    B -->|Reads / Writes| D
    D --> TMDB & TVDB & AL

    A -->|Enqueues on scrobble / import / failure| TQ
    B -->|Enqueues on retryable network error| TQ
    C -->|Polls every 30s| TQ
    C -->|Executes Tasks| D
    C --> ARR

    WG -.->|Coordinates Graceful Exit| B
    WG -.->|Coordinates Graceful Exit| C
```

### Key Architectural Invariants
1. **Shared Rate Limiting (`APILimiter`)**: Background refresh, cover downloads, and task queue workers share a single 2 requests/second token bucket (burst 1) to avoid triggering provider 429 rate limits across parallel goroutines.
2. **Crash-Safe Queue Persistence**: All tasks are stored in SQLite (`task_queue`). Stuck tasks in `running` state are automatically rescued at startup (`ResetRunning`).
3. **Graceful Shutdown (`shutdownWG`)**: On `SIGINT`/`SIGTERM`, the HTTP server shuts down while `cmd/serve.go` awaits in-flight worker iterations (up to 10s timeout) before closing the SQLite database, preventing database-locked panics and half-written transactions.
4. **Shared SSE `EventBroker` (Post-Commit Only)**: `cmd/serve.go` creates one `service.EventBroker` (closed with `defer eventBroker.Close()`) and wires it through `router.NewWithDeps` and `SetEventBroker`/`WithEventPublisher` into `PlaybackHubService`, `EventStreamHandler`, `LibraryService`, `ArrWebhookService`, `BackgroundService`, `TaskQueueWorker`, `notifications.Dispatcher`, and `NotificationHandler`. Events are published only after SQLite write transactions commit and outside service mutexes. Failed transactions and no-ops emit nothing.

---

## ⏰ 1. Scheduled Background Service (`Scheduler` & `MetadataSyncService`)

The `Scheduler` (`internal/service/scheduler.go`) orchestrates recurring background cron jobs, while `MetadataSyncService` (`internal/service/background.go`) handles title metadata enrichment and provider synchronization.

### Execution Schedule & Lifecycle
- **Initial Delay**: Waits 30 seconds after server launch before triggering an initial refresh pass (to avoid startup CPU/I/O congestion).
- **Recurrence**: Runs once every 24 hours (`time.NewTicker(24 * time.Hour)`).
- **Panic Recovery**: The outer ticker loop wraps iterations in `recover()`, logging crashes and restarting after 30 seconds to prevent silent goroutine death.

### Automated Operations in Daily Pass

| Step | Operation | Target | Description |
|---|---|---|---|
| **0** | **Cover Fetch** | Missing covers | Scans library for titles without posters and calls `covers.FetchMissingCovers(ctx)` (initial startup pass). |
| **0b** | **Jellyfin Unwatched Media Sync** | Unwatched Jellyfin movies & series | Before `RefreshTitles` on both initial and 24h scheduled passes, queries Jellyfin (`JellyfinSyncService.SyncUnwatchedMedia` via `Scheduler.SetJellyfinMediaSyncer` using `APILimiter`) when `jellyfin_url`, `jellyfin_api_key`, and `jellyfin_user_id` are set, adding missing unwatched movies (`downloaded_at` set) and series (`downloaded_at = nil`) as `plan_to_watch` and enqueuing `enrichment` tasks without holding SQLite write locks during HTTP I/O. *(Manual watched catchup `CatchupWatchedMedia` is strictly user-initiated and never scheduled.)* |
| **1a** | **TMDB Refresh** | Non-completed series/movies | Updates `series_status` (*Ended*, *Returning*, *Canceled*), genres, extended credits (`Director`, `Writer`, `Composer`, top-20 cast; stamping `credits_refreshed_at`), `next_air_date`, upcoming episode numbers, and syncs season/episode listings. |
| **1b** | **AniList Fallback** | Niche anime (No TMDB ID) | Sourced directly from AniList GraphQL (names, synopsis, genres, score, runtime, cover). |
| **1c** | **TheTVDB Enrichment** | Titles with TVDB link | Fetches community ratings, franchise relations, alternative covers, and cross-references `tvdb_id`. |
| **1d** | **AniList Season Scores** | Anime series | Refreshes per-season community scores and part metadata (`season_external_ids`) via public GraphQL queries. |
| **1e** | **AniList ID Auto-Backfill** | Anime lacking AniList ID | Queries `anime-offline-database` cache and AniList search to associate missing AniList IDs automatically. |
| **1f** | **Multilingual Aliases** | All refreshed titles | Reconciles and synchronizes translations across TMDB, TVDB, and AniList (English, French, Romaji, Japanese). |
| **2a** | **Auto-Completion & Reversion** | Series in *Watching* / *Plan to Watch* / *Completed* | If a series is marked *Ended* or *Canceled* and all aired episodes are watched, status flips automatically to `completed`. If a *Plan to Watch* series has watched episodes, flips to `watching`. If an existing *Completed* series receives newly aired unwatched episodes (e.g. new season), status reverts to `watching`. |
| **2b** | **Initial Episode Backfill** | Newly imported series in `completed` without synced seasons | For freshly imported completed series that lacked an episode list (`!HasSyncedSeasons`), marks backfilled aired episodes as `watched` and updates `total_watch_minutes` without creating spurious activity events. Strictly skipped for existing series with already-synced seasons. |
| **2c** | **Extended Credits Catch-Up** | `completed` / `dropped` titles with `tmdb_id` lacking extended credits | Runs after `RefreshTitles` on both initial and 24h passes via `BackgroundService.CatchUpExtendedCredits` (`Scheduler`'s `ExtendedCreditsCatchUpper`). Processes capped batches of `25` (`DefaultCreditsCatchUpBatchSize`, ordered by `last_refreshed_at ASC NULLS FIRST, id ASC`) via the shared `APILimiter`. Fetches TMDB credits outside SQLite write transactions and writes only `credits` + `credits_refreshed_at` (`TitleWriter.UpdateCreditsCatchUp`), preserving `status`, `seasons`, `episodes`, `watch_events`, and `updated_at`. Stamps `credits_refreshed_at` on TMDB 404 (`MarkCreditsRefreshed`) to stop infinite retries, leaves retryable errors unstamped, and stops the batch immediately on HTTP 429 rate limits. |
| **3** | **Weekly Cover Cleanup** | Local disk (`data/covers/`) | Purges orphaned cover image files on disk that no longer match any title in the database (`covers.CleanupUnusedCovers`). |
| **4** | **Failure Enqueueing** | Network errors | If an external API returns a retryable error (e.g. timeout, 5xx), enqueues a `refresh` task in the task queue with deduplication key `refresh:<title_id>`. |

---

## 📥 2. Asynchronous Task Queue (`TaskQueueWorker`)

The `TaskQueueWorker` (`internal/service/taskqueue.go`) processes background jobs stored in the `task_queue` table.

### Task Lifecycle & State Machine

```mermaid
stateDiagram-v2
    [*] --> Pending : Enqueued (with optional dedup_key)
    Pending --> Running : Picked by Worker (every 30s)
    Running --> Completed : Success (Deleted from Queue)
    Running --> Sleeping : Transient Error (Backoff exponential)
    Sleeping --> Pending : RunAt time reached
    Dead --> Pending : Admin Retry (single or batch /admin/tasks)
    Running --> Pending : Server restart (ResetRunning recovery)
    Running --> Dead : Max Attempts Reached (Retained for inspection)
```

- **Polling Loop**: Every 30 seconds (`time.NewTicker(30 * time.Second)`).
- **Exponential Backoff**: When a task fails with a retryable error, delay increases with jitter up to a 24-hour maximum.
- **Circuit Breaker**: On `429 Too Many Requests`, sets worker-wide pause (`pausedUntil`) preventing API hammering.
- **Coalesced SSE Events**: Each task records mutations in a context-carried outcome only after its database write commits (`handleEnrichment`, including parent creation and season attachment, `handleRefresh`, `handleCoverFetch`, `downloadAniListCover`, `handleArrPush`, `handleSonarrDelete`, and `handleArrReconcile` when `changed > 0`). `countsChanged` is set only after `TaskWriter.Fail` commits a dead transition (`day >= 7 && attempts+1 >= maxAttempts`) or after `TaskWriter.Complete` commits an `enrichment` task. At the end of a `processDueTasks` batch (up to 10 tasks), the worker emits at most one `title.mutated` event (`{title_id, source: "taskqueue"}` for a single title, or `{bulk: true, count, source: "taskqueue"}` for multiple titles or bulk reconciles, deduplicating repeated title IDs) and at most one `counts.changed` event (`{source: "taskqueue"}`). Standalone `ProcessTask` calls emit directly using the same helper.

### Registered Task Types

| Task Type (`task_type`) | Payload Structure | Description & Triggers |
|---|---|---|
| `enrichment` | `EnrichmentPayload`<br>(`title_id`, `title_name`, `year`, `title_type`, `is_anime`, `imdb_id`, `tmdb_id`, `tvdb_id`, `anilist_id`, `locked_ids`, `preserve_match`) | Runs the full 5-step matching pipeline for a new title (Plex/Jellyfin scrobble or `ItemAdded` webhook, Jellyfin unwatched media sync or manual watched catchup, inbound AniList import `anilist_sync`, manual add, URL import), stamping `credits_refreshed_at` when credits are extracted. Respects user-locked external IDs. |
| `refresh` | `RefreshPayload`<br>(`title_id`) | Retries a single-title metadata refresh after a network timeout or rate limit during the daily pass. |
| `cover_fetch` | `CoverFetchPayload`<br>(`title_id`, `tmdb_id`, `anilist_id`, `title_type`) | Downloads high-resolution poster artwork to disk and triggers dominant accent color extraction (`colorextract/`). |
| `anilist_push_season` | `AniListPushSeasonPayload`<br>(`season_id`) | Asynchronously pushes watched episode progress, completion status, and user ratings to AniList GraphQL for anime series seasons (`dedup_key = "anilist_push_season:<seasonID>"` when queued by bulk resync). |
| `anilist_push_movie` | `AniListPushMoviePayload`<br>(`title_id`) | Pushes watch status and user rating for anime movies to AniList GraphQL (`dedup_key = "anilist_push_movie:<titleID>"` when queued by bulk resync). |
| `radarr_push` | `ArrPushPayload`<br>(`title_id`) | Pushes a movie to the configured Radarr instance download queue with quality profile and root folder settings. |
| `sonarr_push` | `ArrPushPayload`<br>(`title_id`) | Pushes a television series to the configured Sonarr instance download queue. |
| `sonarr_delete` | `SonarrDeletePayload`<br>(`title_id`, `sonarr_id`, `tvdb_id`, `delete_files`, `add_import_list_exclusion`) | Asynchronously deletes a series from Sonarr (including disk files, clearing title/episode `downloaded_at`, and adding an import list exclusion) when marked as dropped in EditSheet. |
| `arr_reconcile` | `ArrReconcilePayload`<br>(`title_id` optional) | Reconciles Radarr/Sonarr library links and episode/movie `downloaded_at` availability on demand (`POST /api/admin/arr/reconcile`). |
| `jellyfin_rating_push` | `JellyfinRatingPushPayload`<br>(`title_id`) | Asynchronously pushes an updated user rating to Jellyfin REST API via `JellyfinSyncService.SyncSingleTitle` after `TitleService.Update`, resolving directly via `external_source_id` / `AnyProviderIdEquals` with a shared short-TTL `*cache.Cache` (`5m`, `256` entries) and `APILimiter` on `TaskQueueWorker` to avoid re-downloading the full library. |
| `generate_wrapped` | `GenerateWrappedPayload`<br>(`year`) | Compiles and persists an annual Wrapped snapshot into `wrapped_snapshots` and triggers a localized notification (`notif_wrapped_ready`) across Web Push and enabled external channels. Automatically enqueued starting December 15 of each year (`now.Year()`, as well as `now.Year() - 1` if missed, provided watch activity exists and no snapshot exists yet), or manually triggered from Admin / Stats. Years with 0 titles are skipped. |

> **Daily Automated Backups**: During `Scheduler.RunMaintenance` (at 04:30), `WriteAutomatedBackups` also writes compressed `.db.gz` and `.json.gz` snapshots to `<dataDir>/backups/` with a 7-day rolling retention.

> **Quiet Hours Digest Ticker (`Scheduler.startQuietHoursTicker`)**: When configured via `SetNotificationDigest(notifDispatcher)`, `Scheduler.Start` runs a 1-minute ticker (panic-recovering, tracked by `shutdownWG`, excluded from `runnableSchedulerJobs` and `jobHistory`) calling `Dispatcher.ProcessQuietHoursDigest(ctx)` (guarded by `digestMu.TryLock()`). Outside the configured Quiet Hours window, it reads deferred `notification_log` rows, optionally sends a localized `EventMorningDigest` alert via `dispatchNow`, clears `deferred = 0` with status `sent`/`failed`/`skipped` (avoiding 1-minute retry loops on broken channels), and publishes `notification.read` SSE.

> **Download Notification Coalescer (`notifications.Coalescer`)**: `cmd/serve.go` configures a 15-second sliding-window coalescer (`DefaultCoalesceWindow`) over `notifDispatcher.SendImmediate`. `ArrWebhookService` attaches `media_downloaded:<titleID>` tags and `DownloadMeta` so burst episode packs sum into one localized series alert and duplicate movie `Download`/`Upgrade` events collapse into one movie alert. Generation-guarded timers prevent stale callbacks, and dispatches run outside the coalescer mutex with a fresh `context.Background()`.

---

## 🛑 3. Graceful Shutdown Protocol

To avoid SQLite corruption, `database is locked` panics, and orphaned `running` tasks during container restarts or deployments:

1. **Signal Interception**: `cmd/serve.go` captures `os.Interrupt` and `syscall.SIGTERM`.
2. **HTTP Drain**: The HTTP listener stops accepting new connections (`srv.Shutdown` with a 5-second context).
3. **Goroutine Barrier (`shutdownWG`)**:
   - `Scheduler.Start` (including the daily maintenance loop and 1-minute quiet-hours digest ticker) decrements the wait group when its current loop concludes.
   - `TaskQueueWorker.Start` decrements the wait group when its current polling pass finishes.
   - Async webhook enrichment routines registered on the wait group finish their database transactions.
4. **Coalescer Drain (`coalescer.Flush`)**: After `srv.Shutdown` and `shutdownWG.Wait()` finish, `cmd/serve.go` calls `coalescer.Flush(flushCtx)` with a fresh 5-second timeout context to stop pending timers, dispatch remaining buffered download notifications, and wait for in-flight timer dispatches while `eventBroker` and SQLite remain open.
5. **Broker & Database Close**: Deferred `eventBroker.Close()`, `readDB.Close()`, and `writeDB.Close()` execute strictly **after** `coalescer.Flush` returns.

---

## 🎛️ 4. Administration & Control

### Web UI Management
- **Task Monitor (`/admin/tasks`)**: View real-time status of pending, sleeping, running, and dead tasks.
- **Dead Task Retry**: Single-click retry button per task (`POST /api/admin/tasks/{id}/retry`) plus multi-select **Retry selected** (`POST /api/admin/tasks/batch-retry`) in the selection bar whenever at least one selected task is `dead`, resetting only selected `dead` tasks back to `pending` (`attempts = 0`, `day = 1`) while leaving non-dead tasks untouched.
- **Manual Full Refresh (`POST /api/admin/refresh-all`)**: Runs a persistent background sweep across the entire media catalog.
  - **Prioritization**: Scans titles sorted by `last_refreshed_at ASC NULLS FIRST, id ASC` so never-refreshed titles are prioritized before recently updated titles.
  - **Cursor Persistence**: Job state and cursor (`cursor_id`, `processed_titles`, `total_titles`, `status`) are saved in the `settings` table (`refresh_job_progress`) after every batch, enabling graceful pause, cancel, and resumption across container restarts.
  - **Real-Time Status & Controls**: `GET /api/admin/refresh-all/status` exposes current progress and active title name; `POST /api/admin/refresh-all/cancel` pauses or cancels the job. The UI provides a live progress bar, pause/resume, and full restart controls (`?restart=true`).
  - **Live SSE Progress & Client Behavior**: `BackgroundService` releases `refreshMu` before publishing `refresh.progress`, and emits it only when `saveRefreshJobProgress` commits successfully (on start, pause, failure, checkpoints every 10 titles or the final title, and completion). Batch loops (`refreshTitles`, `runRefreshAllLoop` when `processed > 0`, and `catchUpExtendedCreditsBatch` when `updated > 0`) emit a single bulk `title.mutated` event (`{bulk: true, count, source: "background"}`) at batch end, while `RefreshByID` emits a single `{title_id, source: "background"}` event only when `Refreshed || AutoCompleted || StatusChanged`. In the browser, `Admin` receives `sseConnected` from the single `useEventStream` hook in `app.tsx`, pauses its 2-second status poll while SSE is connected, and handles `refresh.progress` and `counts.changed` directly. `Library`, `ContinueWatching`, and `TitleDetail` debounce `title.mutated` refreshes by 500 ms (`TitleDetail` refreshes only on matching `title_id`, `bulk: true`, or an empty payload).

### Manual Scheduler Job Triggers (`RunJobNow`)
Five scheduled jobs can be started on demand from `/admin/diagnostics` or via `POST /api/admin/scheduler/{job}/run`:
- `covers_fetch` (`SchedulerJobCoversFetch`)
- `extended_credits` (`SchedulerJobExtendedCredits`)
- `jellyfin_unwatched` (`SchedulerJobJellyfinUnwatched`)
- `maintenance` (`SchedulerJobMaintenance`)
- `metadata_refresh` (`SchedulerJobMetadataRefresh`)

Other jobs (such as `covers_cleanup`) and unknown names are rejected with `ErrUnknownSchedulerJob` (`400 Bad Request`). The route lives strictly inside `mw.JWTAuth`, so API keys receive `401 Unauthorized` regardless of scope.

**Concurrency and shutdown safety:**
- Each allowlisted job has a lazy per-job `sync.Mutex` (`Scheduler.jobLock`) shared by both scheduled passes and `RunJobNow`. Scheduled passes skip cleanly if a manual run is active, and `RunJobNow` calls `TryLock()` before spawning its goroutine, returning `ErrSchedulerJobRunning` (`409 Conflict`) without a race window. Different jobs can run in parallel.
- `RunJobNow` calls `shutdownWG.Add(1)` synchronously before launching the goroutine (the HTTP handler does not double-count it). A `defer recover()` logs panics and records `status: "error"` before releasing the mutex and `shutdownWG`.
- A cancelled context exits cleanly without running job logic, and a `nil` required dependency records `status: "skipped"` with summary `"not configured"`.
- On success, the endpoint returns `202 Accepted` with `{"job": "<name>", "status": "started"}`. `Scheduler.JobStatuses()` continues to report only jobs that have executed, while `/admin/diagnostics` always lists all five allowlisted jobs (showing *Never run* until first execution) and renders non-allowlisted jobs as read-only.

### Environment & CLI Flags
- `DISABLE_BACKGROUND_TASKS=true`: Disables the scheduler (24h ticker, 04:30 maintenance, and scheduled Jellyfin unwatched media sync) as well as the task queue worker loop. Recommended during bulk imports (`trackarr import`) and automated database migrations.
