# Integrations & Webhooks

[← Back to Index](../INDEX.md)

This guide covers real-time webhooks, media server scrobbling (Jellyfin / Plex), AniList bidirectional sync, the Radarr / Sonarr (*arr) stack, and streaming watch providers.

---

## 📑 Table of Contents
1. [Jellyfin & Plex Webhook Scrobbling](#1-jellyfin--plex-webhook-scrobbling)
2. [AniList Synchronization](#2-anilist-synchronization)
3. [Radarr & Sonarr (*arr Stack)](#3-radarr--sonarr-arr-stack)
4. [Streaming Watch Providers](#4-streaming-watch-providers)
5. [Multi-Channel Notification Router](#5-multi-channel-notification-router)

### Scrobble & Sync Flow

```mermaid
flowchart LR
    Media["Jellyfin / Plex / *arr"] -->|Webhook| Hook["Trackarr Webhook Handler"]
    Hook --> Match["Match & Deduplicate"]
    Match --> Tx["SQLite Write Tx"]
    Tx --> Post["Post-Commit Side Effects"]
    Post --> Ani["AniList Push"]
    Post --> SSE["Live UI (SSE)"]
    Post --> Notif["Notifications / Quiet Hours"]
```

## 1. Jellyfin & Plex Webhook Scrobbling

Trackarr logs media consumption automatically as you watch. When a movie or episode reaches the end, your media server sends a webhook event.

### Jellyfin Webhook Configuration:
1. In Jellyfin, install the **Webhook** plugin (*Dashboard ➔ Plugins ➔ Catalog ➔ Webhook*), then restart Jellyfin.
2. Navigate to *Dashboard ➔ Plugins ➔ Webhook ➔ Add Generic Destination*.
3. Configure the destination:
   - **Webhook URL**: `https://<your-trackarr-url>/api/webhook/jellyfin/<secret>` (where `<secret>` matches `JELLYFIN_WEBHOOK_SECRET` or your configured token, also visible and copyable with 1-click in **Admin Dashboard ➔ Media Servers (`/admin/jellyfin`)**).
   - **Notification Type**: Check **Playback Start**, **Playback Stop**, **User Data Saved**, and **Item Added** (required for the live playback companion, completion scrobbling, rating sync, and automatic addition of newly added movies and series).
   - **Item Type**: Check **Movies**, **Episodes**, and **Series**.
   - **Send All Properties**: Leave unchecked.
   - **Request Header**: `Content-Type: application/json`.
   - **JSON Template**:
     ```handlebars
     {
       "notification_type": "{{NotificationType}}",
       "item_type": "{{ItemType}}",
       "name": "{{{Name}}}",
       "year": "{{Year}}",
       "rating": "{{Rating}}",
       "played_to_completion": "{{PlayedToCompletion}}",
       "provider_imdb": "{{Provider_imdb}}",
       "provider_tmdb": "{{Provider_tmdb}}",
       "provider_tvdb": "{{Provider_tvdb}}",
       "item_id": "{{ItemId}}",
       "device_name": "{{{DeviceName}}}",
       "client_name": "{{{Client}}}",
       "series_name": "{{{SeriesName}}}",
       "series_id": "{{SeriesId}}",
       "season": "{{SeasonNumber}}",
       "episode": "{{EpisodeNumber}}",
       "overview": "{{{Overview}}}",
       "runtime_ticks": "{{RunTimeTicks}}",
       "playback_position_ticks": "{{PlaybackPositionTicks}}"
     }
     ```

### Inbound Rating Ingestion (`UserDataSaved`):
When you rate a movie or series in Jellyfin:
1. Jellyfin sends a `UserDataSaved` webhook notification to Trackarr containing the item metadata and `"rating": "{{Rating}}"`.
2. **Scale Coercion**: Trackarr parses decimal or integer strings (e.g. `"8.0"`, `"7"`) and normalizes/clamps them to an integer score on the 1–10 scale (`math.Round`). If the rating is 0 or empty, it is safely ignored.
3. **Library Matching**: The item is matched against your Trackarr library by external provider IDs (`provider_tmdb`, `provider_tvdb`, `provider_imdb`). Items without any external ID are ignored.
4. **Transactional Update**: The rating is recorded in SQLite via `TitleService.Update` / `TitleWriter.Update`.
5. **AniList Sync**: If the rated media is an Anime with a linked AniList ID and is completed or dropped, Trackarr asynchronously enqueues a rating push to AniList.

### Inbound Title Addition (`ItemAdded`):
When Jellyfin imports a new movie or series into your media library (with **Item Added** enabled in the Webhook plugin):
1. **Supported Item Types**: Trackarr processes `ItemAdded` notifications (case-insensitive) for `Movie` and `Series`. `Episode` (and all other item types) are safely ignored with zero database writes to prevent per-episode webhook churn when adding a multi-episode show.
2. **Deduplication & Existing Library Safety**: Trackarr extracts provider IDs (`provider_imdb`, `provider_tmdb`, `provider_tvdb`, and `item_id` mapped to `external_source_id`) and falls back to `FindByNameAndType` (exact year when provided; ambiguity-guarded when year is unknown). If the title already exists in Trackarr, it returns immediately without modifying its `status`, `my_rating`, seasons, episodes, or watch history.
3. **Creation & Async Enrichment**: Missing titles are created in a short transaction with `status = 'plan_to_watch'`, `match_source = 'jellyfin_webhook'`, `arr_ignored = true` (avoiding redundant Radarr/Sonarr pushes), `0` `watch_events`, and `downloaded_at` set **only on movies** (not on series). Trackarr immediately enqueues an asynchronous `enrichment` task (`TaskTypeEnrichment`, `dedup_key = "enrichment:<id>"`) so `TaskQueueWorker` resolves full metadata, posters, and (for series) triggers season/episode backfill (`TaskTypeRefresh`) outside SQLite write locks.

### Scheduled & Manual Unwatched Media Sync (Jellyfin API):
In addition to webhook ingestion, configuring your Jellyfin API credentials (**Jellyfin Server URL**, **Jellyfin API Key**, and **Jellyfin User ID**) in **Admin Dashboard ➔ Media Servers (`/admin/jellyfin`)** enables automatic and manual synchronization of unwatched Jellyfin movies and TV series into Trackarr:
- **Fetch & Unwatched Filter**: Calls `GET {jellyfin_url}/Users/{userId}/Items?includeItemTypes=Movie,Series&recursive=true&fields=ProviderIds` with `X-Emby-Token: <apiKey>` (via the shared 2 rps `APILimiter` before opening any SQLite write transaction) and keeps only movies and series where `UserData` is absent or `UserData.Played == false`. Unidentifiable items (movies lacking name/TMDB/IMDb; series lacking name/TMDB/IMDb/TVDB) are skipped.
- **Idempotent Creation & Exclusions**: Deduplicates against existing Trackarr titles by `imdb_id`, `tmdb_id`, `tvdb_id` (series), `external_source_id`, or `FindByNameAndType` (clamped `ProductionYear`), and skips any item recorded in `jellyfin_exclusions` (titles ignored from Match Review via `POST /api/titles/{id}/ignore`, manageable in **Admin Dashboard ➔ Media Servers**). Already-tracked titles are skipped without touching their status, ratings, or watch events. Missing unwatched titles are created in short per-item transactions (`database.WithTxContext`) with `status = 'plan_to_watch'`, `downloaded_at` set **only on movies** (never on series), `arr_ignored = true`, `match_source = 'jellyfin_sync'`, `match_status = 'confirmed'` when `tmdb_id > 0` else `'pending_review'`, `0` `watch_events`, and an enqueued `enrichment` task.
- **Automatic Schedule**: Wired onto `Scheduler` via `SetJellyfinMediaSyncer` (`cmd/serve.go`) to run on startup (after the 30-second initial delay, before metadata refresh) and on every 24-hour scheduled pass. Cleanly no-ops if any Jellyfin API credential is empty, and is suppressed when `DISABLE_BACKGROUND_TASKS=true`.
- **Manual Trigger (UI & API)**: Click **Sync Unwatched Media** on **Admin Dashboard ➔ Media Servers (`/admin/jellyfin`)** or call `POST /api/admin/jellyfin/sync-unwatched` (browser JWT cookie session required; accepts optional `{"dry_run": bool}`). `POST /api/admin/jellyfin/sync-movies` remains available for movie-only backwards compatibility. Returns a summary payload with `dry_run`, `fetched`, `unwatched`, `created`, `skipped`, and `errors`.

### Jellyfin Exclusions Lifecycle:
- **Creation**: Items can be excluded via **Ignore** in Match Review (`POST /api/titles/{id}/ignore`), which deletes the title and stores its `external_source_id` in `jellyfin_exclusions`. Merging two Jellyfin-backed titles (`TitleWriter.Merge`) also records the discarded source `external_source_id` when the destination already holds a distinct Jellyfin ID.
- **Filtering**: Both scheduled/manual unwatched syncs and inbound Jellyfin webhooks (`PlaybackStart`, `PlaybackStop`, `ItemAdded`) skip items whose `external_source_id` is in `jellyfin_exclusions`.
- **Management & Restoration**: View and remove exclusions under **Ignored Jellyfin Titles** on **Admin Dashboard ➔ Media Servers (`/admin/jellyfin`)** (`GET /api/admin/jellyfin/exclusions`, `DELETE /api/admin/jellyfin/exclusions/{id}`). Removing an exclusion allows future syncs or webhooks to re-import the title.

### Manual Watched-Media Catchup (Jellyfin API):
To backfill movies and series episodes that were already watched in Jellyfin before setting up Trackarr webhooks, use **Catch up Watched Media** on **Admin Dashboard ➔ Media Servers (`/admin/jellyfin`)** or `POST /api/admin/jellyfin/catchup-watched` (strictly manual, never scheduled):
- **Mandatory Dry-Run Preview**: Clicking **Catch up Watched Media** in the UI first executes `POST /api/admin/jellyfin/catchup-watched` with `{"dry_run": true}` and opens a preview `BottomSheet` showing `movies_created`, `movies_updated`, `movies_skipped`, `series_created`, `episodes_marked`, `episodes_skipped`, any errors, and up to 50 affected `preview_items` before explicit user confirmation (`{"dry_run": false}`). API calls with an empty body or omitted `dry_run` also default to `dry_run: true` for safety.
- **Rate-Limited Fetch Outside Locks**: Queries played items (`includeItemTypes=Movie,Episode&isPlayed=true&fields=ProviderIds,PremiereDate`) and parent `Series` metadata (`includeItemTypes=Series&recursive=true&fields=ProviderIds`) via `APILimiter` strictly before opening any SQLite write transaction, verifying `UserData != nil && UserData.Played` in Go.
- **Idempotency & Rating Preservation**:
  - **Movies**: Missing watched movies are created as `completed` (`downloaded_at` set, `arr_ignored = true`, `match_source = 'jellyfin_sync'`) with 1 `jellyfin` watch event (`LastPlayedDate` or current time) and `TaskTypeEnrichment`. Existing non-completed movies are promoted to `completed` (receiving 1 watch event only if none exist), while already-`completed` movies are skipped with zero duplicate `watch_events` or `total_watch_minutes` inflation.
  - **Series & Episodes**: Missing parent series start as `watching` (`downloaded_at = nil`) and enqueue `enrichment`. Missing seasons/episodes are created via `GetOrCreate`, only unwatched episodes (`!ep.Watched`) are marked watched with 1 `jellyfin` watch event (guarded per episode), `WatchStatsRecalc` updates watch time, status advances (`plan_to_watch -> watching`, or `completed` if `ended`/`cancelled` with no remaining unwatched episodes, never overriding `dropped`), and touched anime seasons enqueue `anilist_push_season`.
  - **Ratings Protected**: Existing `my_rating` values on Trackarr movies or series are never overwritten.

### Outbound Jellyfin Rating Sync (Auto-Push, UI & CLI):
Trackarr can push your Trackarr ratings back to Jellyfin both automatically on rating changes and in bulk:
- **Automatic Outbound Push (`SyncSingleTitle`)**: Whenever a title's rating is updated in Trackarr (`TitleService.Update`), Trackarr asynchronously enqueues a `jellyfin_rating_push` background task (`TaskTypeJellyfinRatingPush`) if Jellyfin API credentials are configured. `TaskQueueWorker` owns a shared short-TTL `*cache.Cache` (`5m`, `256` entries) and `APILimiter`, resolving the target Jellyfin item directly via `GET /Users/{userId}/Items/{external_source_id}` (validating type and non-conflicting provider IDs) or `AnyProviderIdEquals` (`tmdb.<id>,tvdb.<id>,imdb.<id>`) before any cached `FetchUserItems` fallback. It updates the cached rating on push and evicts on `404` without re-downloading the full library on every rating change.
- **Web UI Controls (`/admin/jellyfin`)**: Configure your Jellyfin credentials and use **Test Connection**, **Sync All Ratings to Jellyfin**, and the **Dry-run** toggle directly from the dashboard.
- **CLI Tool (`sync-jellyfin-ratings`)**: For initial setup or scripted runs, use the CLI tool or Makefile target:

```bash
# Dry-run mode (preview matched items without making changes)
make jellyfin-sync-ratings DRY_RUN=1

# Or with custom parameters
make jellyfin-sync-ratings JELLYFIN_URL="http://localhost:8096" JELLYFIN_API_KEY="your-api-key" JELLYFIN_USER_ID="user-id" DRY_RUN=0

# Standalone binary / Docker invocation
docker exec -t trackarr trackarr sync-jellyfin-ratings \
  --jellyfin-url="http://jellyfin:8096" \
  --api-key="your-api-key" \
  --user-id="your-user-id" \
  --dry-run
```

#### Configuration & Environment Variables:
The command accepts CLI flags or reads defaults from environment variables:
| Flag | Env Var | Default | Description |
|---|---|---|---|
| `--jellyfin-url` | `JELLYFIN_URL` | *(none — required)* | Base URL of the Jellyfin server |
| `--api-key` | `JELLYFIN_API_KEY` | *(none)* | Jellyfin Admin/User API token |
| `--user-id` | `JELLYFIN_USER_ID` | *(none)* | Target Jellyfin User ID (hex string) |
| `--dry-run` | — *(Makefile: `DRY_RUN=1`)* | `false` | Test run without sending rating updates to Jellyfin |

#### Matching & Push Mechanism:
1. **Fetch User Items**: Queries `GET /Users/{userId}/Items?includeItemTypes=Movie,Series&recursive=true&fields=ProviderIds` using header `X-Emby-Token: <apiKey>`.
2. **Library Cross-Reference**: Queries all rated titles (`my_rating > 0`) from Trackarr via `TitleRepository.ListRatedTitles` and matches against Jellyfin items using normalized external provider IDs (`tmdb`, `tvdb`, `imdb`).
3. **Rating Push**: For matched items, calls `POST /Users/{userId}/Items/{itemId}/Rating?rating={rating}&likes={likes}` (where `likes = (rating >= 6)`). Includes polite rate throttling (~50ms) between requests to avoid server strain.
4. **Summary Report**: Prints a formatted summary table displaying 5 counts: `Matched`, `Updated`, `Skipped` (already at the same rating or simulated via `--dry-run`), `Missing` (not found in Jellyfin), and `Errors`.

### Plex Webhook Configuration:
1. In Plex Web, go to **Settings ➔ Webhooks ➔ Add Webhook**.
2. Set URL to `https://<your-trackarr-url>/api/webhook/plex/<secret>` (where `<secret>` matches `PLEX_WEBHOOK_SECRET` or your configured token, also visible and copyable in **Admin Dashboard ➔ Media Servers (`/admin/jellyfin`)**).
3. Scrobble events (`media.scrobble`), rating events (`media.rate`, 1–10 scale for `movie`, `show`, and `episode`), and live companion events (`media.play`, `media.resume`, `media.stop`) will be parsed automatically. Live playback events update in-memory active playback companion state without creating premature watch records, and `media.scrobble` clears the active session upon completion.

### Automatic Series Disambiguation via Episode Clues:
When an incoming episode scrobble belongs to a series that does not yet exist in your library, Trackarr extracts episode metadata (`Name`, `SeasonNumber`, `EpisodeNumber`, and IMDb ID). If TMDB search returns multiple candidate series (e.g. multiple adaptations sharing the same name from different decades), Trackarr invokes Gemini AI with these episode clues to select and verify the exact series before adding it to your library.

---

## 2. AniList Synchronization

Trackarr syncs watch progress and ratings with AniList from **Admin ➔ AniList (`/admin/anilist`)**:
- **Per-Season Mapping**: Since AniList treats anime seasons as separate media entries, Trackarr links each season to its own AniList ID while presenting the series as a single entry in your library.
- **Progress Sync**: Marking an episode watched in Trackarr advances episode progress and status on AniList (*CURRENT*, *COMPLETED*).
- **Ratings Synchronization**: Scores (1 to 10) push automatically to AniList when an anime season is marked **Completed** or **Dropped** (as required by AniList's API rules).
- **Multi-Part Seasons**: For anime seasons split into multiple AniList entries (such as *Part 1* and *Part 2*), tap the edit icon on the Season AniList strip to attach multiple AniList entries. Trackarr distributes watched episode counts across parts.
- **Token Expiry Alert**: When AniList rejects the stored OAuth token with HTTP `401`, Trackarr flags `anilist_token_invalid`, pauses outbound pushes, displays an amber **Token expired** warning badge on `/admin`, and sends one localized alert (FR or EN, linking to `/admin/anilist`) across your active notification channels. Repeat rejections stay quiet until you reconnect the account.
- **Mapping Coverage**: `/admin/anilist` reports how many anime are linked to AniList and lists unmapped anime seasons and movies (up to 200 entries per section) with direct links to each `/title/:id` page.
- **Manual Bulk Resync**: **Resync all to AniList** (`POST /api/admin/anilist/push-all`, browser session required) queues one deduplicated push job per mapped season and anime movie, skips jobs already pending or running, and reports queued and skipped counts.
- **Manual Inbound Import / Catch-Up**: **Import / Catch up from AniList** (`POST /api/admin/anilist/sync-inbound`, browser session required, strictly manual) fetches your AniList list in dry-run mode first and opens a preview sheet showing up to 50 affected titles before making any changes. Empty requests or omitted `dry_run` fields default to `true`. On confirmation (`{"dry_run": false}`), Trackarr adds missing anime (queuing background enrichment), marks unwatched episodes with `backfill` watch events, fills missing ratings without overwriting existing Trackarr scores, and leaves already-watched episodes, `completed` statuses, and `dropped` titles alone. No outbound AniList pushes are triggered by an inbound import.

---

## 3. Radarr & Sonarr (*arr Stack)

Manage your media library and track availability:

### Configuration (`/admin/arr`):
- **Radarr**: Configure URL (`http://radarr:7878`), API Key, live test connection, default Root Folder, and Quality Profile.
- **Sonarr**: Configure URL (`http://sonarr:8989`), API Key, live test connection, Standard Profile, Anime Profile, and Root Folder.
- **Prowlarr**: Configure URL (`http://prowlarr:9696`), API Key, and live test connection.

### UI Indicators & Push:
- **Yellow Top Border**: Movie is managed and monitored in **Radarr**.
- **Cyan Top Border**: Series is managed and monitored in **Sonarr**.
- **Arr Icon Badges**: 18px indicator pills on search and list cards.
- **Direct Arr Push**: Send titles directly to Radarr or Sonarr from the title detail sheet (**Actions ➔ More ➔ Send to Radarr/Sonarr**), or directly from unowned cards in the **Saga & Franchise Hub**.
- **Prowlarr Releases**: View indexer releases on `/releases` with multi-indexer filtering, year filtering, library presence filtering, 1-click **+ Add** to Trackarr, and 1-tap **Add & Send to Radarr/Sonarr**. `ProwlarrService` bounds its in-memory release cache to 64 entries (`golang-lru/v2`), keeping a 10-minute TTL for default listings and a 2-minute TTL for search queries while removing expired entries on lookup.

### Webhook Notifications, Download Availability & Reconciliation (`/api/webhook/arr/{secret}`):
- **Real-Time Availability**: Configure Trackarr's Arr webhook URL in Radarr & Sonarr (**Settings ➔ Connect ➔ Webhook**, trigger on *On Download*, *On Upgrade*, *On Movie Delete*, *On Movie File Delete*, *On Series Delete*, and *On Episode File Delete*).
- **Available Badge**: When a media file finishes downloading/importing, Trackarr updates `downloaded_at` on movies and individual episodes. The **Next Episode Hero** and **Episode Rows** display an emerald **Disponible** / **Available** badge.
- **Deletion Events**: `MovieFileDelete`, `MovieDelete`, `EpisodeFileDelete`, and `SeriesDelete` webhooks clear `downloaded_at` (and `radarr_id` / `sonarr_id` on full item deletion) to keep availability indicators accurate.
- **Manual Reconciliation**: Trigger `POST /api/admin/arr/reconcile` (`TaskTypeArrReconcile`) from `/admin/arr` to synchronize Radarr/Sonarr availability state on demand.
- **Push Alerts**: When enabled in **Admin ➔ Notifications**, Trackarr sends localized alerts across Web Push and enabled external channels. Download events carry a `media_downloaded:<titleID>` tag and title metadata so burst imports are grouped by the 15-second coalescer described below.

### Deletion & Import List Exclusions (Dropped Series):
- **Sonarr Deletion on Drop**: When marking a series as *Dropped* in the edit sheet, an optional checkbox allows deleting the series from Sonarr.
- **Disk File Purge & Import Exclusion**: Trackarr dispatches a background job executing `DELETE /api/v3/series/{id}?deleteFiles=true&addImportListExclusion=true`, purging downloaded files from disk and registering the series with Sonarr's Import List Exclusions (preventing automated Trakt or IMDb lists from re-importing it).
- **Safe Re-add Workflow**: For deleted series (`sonarr_deleted_at != null`), the title detail view displays a distinct *Deleted* (*Supprimée*) badge and *Re-add to Sonarr* (*Réajouter à Sonarr*) button. Clicking it opens a protective `ConfirmationDrawer` before configuring push parameters, and successful re-adding automatically deletes the import list exclusion (`DELETE /api/v3/importlistexclusion/{id}`).

### Live Series Controls in Sonarr (`ArrPushSheet`):
- **Per-Season Monitoring Chips**: When opening **Manage in Sonarr** on a linked series (`exists: true`), `ArrPushSheet` displays clickable season chips (*Specials* / `S1`, `S2`, …) with downloaded vs. total episode counts (`downloaded/total`). Clicking any chip toggles monitoring in Sonarr in real time via `PUT /api/arr/title/{id}/seasons/{seasonNumber}`.
- **On-Demand Search (`Search now`)**: Linked Sonarr series expose a **Search now** button (`POST /api/arr/title/{id}/search`) to trigger an immediate Sonarr `SeriesSearch` with inline confirmation feedback while keeping the sheet open.

### Deleting Movies & Series from Radarr / Sonarr (`ArrPushSheet`):
- **In-Drawer Deletion**: When viewing a movie tracked in Radarr (**Manage in Radarr**) or a series tracked in Sonarr (**Manage in Sonarr**) verified live as `exists: true`, `ArrPushSheet` provides a destructive **Delete from Radarr** / **Delete from Sonarr** action.
- **Explicit Confirmation, Metrics & Disk Warning**: Selecting **Delete from Radarr** or **Delete from Sonarr** switches the sheet into an inline confirmation view warning that the title will be removed from Radarr/Sonarr and its folder and media files permanently deleted from disk / NAS, while preserving your Trackarr watch status, personal rating, notes, and watch history. For Sonarr series, the confirmation also summarizes live Sonarr series status (*Continuing*, *Ended*, *Upcoming*, *Deleted*), downloaded episode count (`downloaded / total`), and size on disk.
- **Import Exclusion Toggle**: An **Add import exclusion** checkbox (checked by default) sets `addImportExclusion=true` on Radarr (`DELETE /api/v3/movie/{id}?deleteFiles=true&addImportExclusion=...`) or `addImportListExclusion=true` on Sonarr (`DELETE /api/v3/series/{id}?deleteFiles=true&addImportListExclusion=...`) to prevent automated import lists from re-adding the title.
- **Immediate Cleanup & Re-Push Exclusion Removal**: Once deleted, Trackarr atomically clears the local Arr association (`radarr_id` or `sonarr_id`) and download availability timestamps (`titles.downloaded_at` and all `episodes.downloaded_at` on series), and on Sonarr deletion sets `sonarr_deleted_at` when `add_import_exclusion` is enabled (**Re-add to Sonarr**) or clears it when unchecked (**Send to Sonarr**). If you later push the title again, Trackarr automatically removes any matching Radarr (`DELETE /api/v3/exclusions/{id}`) or Sonarr (`DELETE /api/v3/importlistexclusion/{id}`) exclusion.

---

## 4. Streaming Watch Providers

Trackarr displays streaming badges directly on movie and series detail sheets, indicating whether titles in your watchlist are available on your active subscriptions:
- **Supported Providers**: Netflix, Amazon Prime Video, Disney+, Apple TV+, Max, Canal+, Crunchyroll, Paramount+, and Animation Digital Network (ADN).
- **Configuration**: Navigate to **Admin Dashboard ➔ System Settings (`/admin/settings`) ➔ Streaming Platforms** to select your active subscriptions using the stylized multi-select dropdown (with bulk select/deselect actions and platform badge counter).
- **Automated Updates**: Availability is automatically queried and refreshed via TMDB Watch Providers during routine metadata synchronization passes.

---

## 5. Multi-Channel Notification Router

Trackarr sends localized alerts (French or English, following `metadata_language`) in parallel across Web Push and optional external channels configured under **Admin ➔ Notifications (`/admin/notifications`)**:

- **Web Push (VAPID)**: Browser and PWA push notifications with automatic key generation. Payloads accept an optional `tag` via `notifications.WithTag` / `TagFromContext`, falling back to the semantic event name when it differs from the default `notification` event and omitting `tag` when empty. The service worker (`frontend/public/sw.js`) passes `data.tag || 'trackarr'` to group related notifications instead of collapsing every alert under one tag.
- **ntfy** (primary): Sends `POST <server>/<topic>` with `Title`, `Click` (when `notif_public_url` is set), `Tags`, and optional Bearer token or Basic (`user:password`) authentication. Self-hosted LAN and localhost servers are supported.
- **Generic JSON Webhook**: Sends `{event, title, body, url, timestamp}` JSON payloads (compatible with WhatsApp bridges, n8n, or custom receivers) with optional `X-Trackarr-Signature` (`sha256=...` HMAC-SHA256).

  | `event` value | Trigger |
  |---|---|
  | `media_downloaded` | Radarr/Sonarr download or upgrade imported (coalesced over 15s per title) |
  | `series_ended` | Tracked series status transitions to ended |
  | `series_cancelled` | Tracked series status transitions to cancelled |
  | `rating_prompt` | Prompt to rate a completed movie or series |
  | `dead_task` | Background task moved to `dead` after max retries |
  | `wrapped_ready` | Annual Trackarr Wrapped snapshot generated |
  | `anilist_token_expired` | AniList OAuth token rejected with HTTP `401` |
  | `morning_digest` | Post-Quiet-Hours summary of deferred notifications |
  | `test` | Manual test triggered from `/admin/notifications` (bypasses Quiet Hours) |
- **Discord**: Posts formatted embeds with deep links when `notif_public_url` is configured.
- **Gotify**: Posts messages (`priority: 5`) to `<url>/message?token=...`.
- **Telegram**: Posts alerts via `https://api.telegram.org/bot<token>/sendMessage` to the configured `chat_id`.

Each channel has a 5-second timeout, isolates delivery failures from other channels, and rejects non-HTTP(S) schemes and cloud metadata hosts (`169.254.169.254`). Use **Send Test** on any channel card to verify delivery before or after saving. Channel tests run immediately (even during Quiet Hours) and are excluded from the in-app notification log.

### Download Coalescing (15-Second Sliding Window)
Radarr and Sonarr often fire several webhooks in a row for a season pack or a movie upgrade. `notifications.Coalescer` buffers `EventMediaDownloaded` alerts per title (`media_downloaded:<titleID>`) for 15 seconds, resetting that title's timer on each new event while keeping separate titles independent:
- A single event sends its original message unchanged.
- Multiple series events sum the episode count into one alert (for example, `« Name » (6 épisodes) sont disponibles` or `"Name" (6 episodes) are now available`).
- Multiple movie events for the same title collapse into one movie-available message.
- On shutdown, `cmd/serve.go` flushes pending alerts (with a 5-second timeout) after HTTP and background workers stop, before closing the SSE broker and SQLite databases.

### Quiet Hours & Morning Digest
Configure Quiet Hours in **Admin ➔ Notifications (`/admin/notifications`)**. Settings live in SQLite and are read/validated via `GET`/`PUT /api/admin/system-settings` (`notif_quiet_enabled`, default `false`; `notif_quiet_start`, default `"23:00"`; `notif_quiet_end`, default `"08:00"`; `notif_morning_digest`, default `true`):
- Times use strict 24-hour `HH:MM` format evaluated in the container's local timezone (`time.Local`).
- Windows wrapping midnight (such as `23:00` to `08:00`) are supported, with start inclusive and end exclusive. Setting start equal to end disables suppression so alerts are never muted permanently.
- During Quiet Hours, external channels and Web Push are paused for normal events (test notifications with `EventTest` bypass suppression). Each suppressed alert is saved in `notification_log` with `status: "deferred"` and `deferred: true`, and still appears immediately in the in-app bell via SSE (`notification.created`).
- Every minute, the scheduler checks whether Quiet Hours have ended. When deferred rows exist: if **Morning digest** is enabled, Trackarr dispatches one localized summary (`morning_digest`) containing up to 3 preview lines (and `+ N more` / `+ N autres` when needed) and marks those rows resolved (`sent`, `failed`, or `skipped`); if disabled, it clears the deferred flag as `skipped` without sending external alerts.

### In-App Notification Log & Bell
Trackarr logs delivered, skipped, failed, and deferred alerts in SQLite (`notification_log`), automatically capped to the 100 newest rows. Relative in-app links are sanitized (`/` prefix only, rejecting `//`, `/\`, control characters, and schemes) before storage and again before client navigation. The bell button (`NotificationBell`) stays synced in real time over SSE (`notification.created`, `notification.read`) through the authenticated endpoints `GET /api/notifications`, `POST /api/notifications/{id}/read`, and `POST /api/notifications/read-all` (cookie `JWTAuth` required).
