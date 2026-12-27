# Arr (Radarr & Sonarr) Technical Specification

[← Back to Index](../INDEX.md)

---

## Architecture & Source Files
- Service & Proxy: `internal/service/arr_client.go`, `internal/service/arr_title.go`, `internal/service/arr_reconcile.go`, `internal/service/arr_activity.go` (`ArrService`)
- Webhook Processor: `internal/service/arr_webhook.go` (`ArrWebhookService`)
- Background Worker: `internal/service/background_arr.go` (`handleArrPush`, `handleSonarrDelete`, `handleArrReconcile`)
- HTTP Handler: `internal/handler/arr.go` (`ArrHandler`)
- Router Endpoints: `internal/router/router.go` (`/api/arr/*`, `/api/admin/arr`)
- Frontend Components: `frontend/src/components/ArrBadge.tsx`, `frontend/src/components/ArrPushSheet.tsx`, `frontend/src/components/TypeBadge.tsx`
- Frontend Pages: `frontend/src/pages/AdminArr.tsx`, `frontend/src/pages/AdminDiagnostics.tsx`

## Configuration Sources
Settings are loaded with fallback priority:
1. Environment variables: `RADARR_URL`, `RADARR_EXTERNAL_URL`, `RADARR_API_KEY`, `SONARR_URL`, `SONARR_EXTERNAL_URL`, `SONARR_API_KEY`.
2. Database settings: `radarr_url`, `radarr_external_url`, `radarr_api_key`, `sonarr_url`, `sonarr_external_url`, `sonarr_api_key`, `radarr_root_folder`, `radarr_quality_profile`, `sonarr_root_folder`, `sonarr_quality_profile`.
3. `web_url` resolution (`ArrService.getAppWebBaseURL`): uses `radarr_external_url` / `sonarr_external_url` (env then DB) when set, falling back to `radarr_url` / `sonarr_url` so browser links in `ArrPushSheet` work even when API calls use an internal Docker/LAN URL.

## Push Workflow & ID Lookup
When a title is pushed directly from the title detail drawer (`ArrPushSheet` via `POST /api/arr/push/:id`):
1. **Radarr**: Lookup term `term=tmdb:<tmdb_id>` against `/api/v3/movie/lookup`.
2. **Sonarr**: Lookup term `term=tvdb:<tvdb_id>` against `/api/v3/series/lookup`.
3. If entry already exists in Arr:
   - Does not overwrite values in Arr (Arr values prevail); saves the Arr ID directly.
4. If entry is new:
   - Posts add payload via `POST /api/v3/movie` or `POST /api/v3/series` with `addOptions{searchForMovie: true, searchForMissingEpisodes: true}`.
5. Persists the returned ID:
   - Sets `titles.radarr_id = ?` or `titles.sonarr_id = ?`.
6. Cleans up import exclusions (`cleanupImportExclusion`, best-effort non-blocking on both already-exists and post-add branches):
   - **Radarr**: Queries `GET /api/v3/exclusions` and issues `DELETE /api/v3/exclusions/{id}` for entries matching `tmdbId`.
   - **Sonarr**: Queries `GET /api/v3/importlistexclusion` and issues `DELETE /api/v3/importlistexclusion/{id}` for entries matching `tvdbId`.

## Frontend Status Representation
- **Cards (PosterCard / TitleCard)**: `TypeBadge.tsx` displays colored top accent borders (`#ffc230` yellow for Radarr, `#00c0ff` cyan for Sonarr).
- **Badges**: `ArrBadge.tsx` renders current state:
  - `In Queue`: Title actively downloading.
  - `Downloaded`: Available on disk.
  - `Monitored`: Tracked for future releases.
  - `Ignored`: User marked title to bypass Arr prompts (`arr_ignored = 1`).

## Deletion & Import List Exclusion (Dropped Series)
When a TV/anime series is marked as `dropped` in Trackarr and the user opts to delete from Sonarr:
1. `EditSheet` sends `PATCH /api/titles/:id` with `status: "dropped"` and `delete_from_sonarr: true`.
2. Backend clears `titles.sonarr_id = NULL`, records `titles.sonarr_deleted_at = CURRENT_TIMESTAMP`, sets `titles.arr_ignored = 1`, and enqueues task `sonarr_delete`.
3. Background worker (`handleSonarrDelete` -> `ArrService.DeleteSeriesFromSonarr`) executes `DELETE /api/v3/series/{id}?deleteFiles=true&addImportListExclusion=true`, and clears `titles.sonarr_id`, `titles.downloaded_at`, and `episodes.downloaded_at` (`EpisodeWriter.ClearDownloadedForTitle`):
   - `deleteFiles=true`: Purges series media files from disk.
   - `addImportListExclusion=true`: Registers the series with Sonarr's Import List Exclusions, preventing any collection or automated import list from re-adding it.

## Re-adding Previously Deleted Series to Sonarr
When a series has `sonarr_deleted_at != null` and `sonarr_id == null`:
1. **TitleDetail**: Instead of the standard "Send to Sonarr" ("Envoyer à Sonarr") button, the row displays a "Deleted" ("Supprimée") badge alongside a styled button "Re-add to Sonarr" ("Réajouter à Sonarr").
2. **Intent Validation**: Clicking "Re-add to Sonarr" ("Réajouter à Sonarr") displays a `ConfirmationDrawer` modal prompting the user to confirm their intent to re-add the previously deleted and excluded series.
3. **Configuration & Push**: Upon confirmation, `ArrPushSheet` opens with root folder, quality profile, and monitoring options, displaying a notice that the series was previously deleted.
4. **Execution & Cleanup**: When submitted, `ArrService.PushTitle` pushes the series to Sonarr, clears `titles.sonarr_deleted_at = NULL`, resets `titles.arr_ignored = 0`, updates `titles.sonarr_id`, and purges any matching exclusion in Sonarr via `DELETE /api/v3/importlistexclusion/{id}`.

## Rematch & External ID Modification (Unlink & Arr Deletion)
When rematching or editing external IDs on a title previously linked to Sonarr or Radarr:
1. **Re-derivation of Dependent External IDs**:
   - On TMDB rematch without explicit `tvdb_id`, Trackarr clears existing `tvdb_id` and `imdb_id` so that fresh values can be discovered from TMDB external IDs, avoiding retention of stale third-party IDs.
2. **Unlinking Arr Association**:
   - Any rematch or external ID modification unlinks the title (`ClearSonarrID = true`, `ClearRadarrID = true`, `ClearSonarrDeletedAt = true`, `arr_ignored = 0`).
3. **User Choice & Arr Deletion (`ArrUnlinkDrawer`)**:
   - If the title had `sonarr_id` or `radarr_id` set, the UI displays `ArrUnlinkDrawer` offering:
     - **Delete from {App} & Rematch**: Removes the entry from Sonarr (`DELETE /api/v3/series/{id}`) or Radarr (`DELETE /api/v3/movie/{id}`) via `DeleteTitleFromArr`, clears Trackarr's links, and performs the rematch.
     - **Unlink only & Rematch**: Retains the existing entry in Sonarr/Radarr, clears Trackarr's links, and rematches.
     - **Cancel**: Aborts without modifying the title.

## Live Status, Episode Availability & Stale Link Detection (`ArrPushSheet`)
When opening `ArrPushSheet`:
1. Trackarr fetches live state from Sonarr/Radarr via `GET /api/arr/title/:id` (`ArrService.GetTitleArrDetails`, populated via shared `buildArrTitleDetails`):
   - Populates `status` (`arrData["status"]`, e.g. `released`/`inCinemas`/`announced` for Radarr; `continuing`/`ended`/`upcoming` for Sonarr).
   - For Sonarr series, extracts top-level `episode_file_count`, `total_episode_count` (falling back to `statistics.episodeCount` when `totalEpisodeCount` is absent or zero), `size_on_disk`, and `seasons[]` (`ArrSeasonDetails` sorted by `season_number` ascending with `season_number`, `monitored`, `episode_file_count`, `total_episode_count`, and `size_on_disk`).
2. `TitleRepository.GetByID` selects `CAST(e.downloaded_at AS TEXT)` (parsed via `parseSQLiteTime`) so `GET /api/titles/{id}` exposes per-episode `downloaded_at` availability to `TitleDetail`, `EpisodeRow`, and `NextEpisodeHero` and reflects `null` immediately after Sonarr deletion.
3. If Trackarr has `sonarr_id` or `radarr_id` recorded on the title but the live check returns `exists: false` (the entry was deleted directly in Sonarr/Radarr):
   - `ArrPushSheet` warns the user with an alert banner (`staleEntryNotice`).
   - The action button automatically reflects addition ("Send to {App}") rather than update ("Update in {App}").
   - `ArrPushSheet` invokes `onUnlinked()` so parent components (e.g. `TitleDetail`, `FranchiseRelationsSection`) immediately reset local `sonarr_id` / `radarr_id` state without requiring a full manual refresh.

## Per-Season Monitoring & On-Demand Search (`ArrPushSheet`)
1. **Season Monitoring Toggle (`PUT /api/arr/title/{id}/seasons/{seasonNumber}`)**:
   - Registered under `r.Route("/arr", ...)` with `model.ScopeArrWrite`.
   - `ArrHandler.UpdateSeasonMonitoring` validates `id` (`400`), `seasonNumber >= 0` (supporting Season `0` Specials, `400` otherwise), JSON `{"monitored": bool}` with required non-nil boolean (`400`), loads the title (`404` on `sql.ErrNoRows`), and enforces `title.Type == model.TitleTypeSeries` (`400`).
   - `ArrService.UpdateSonarrSeasonMonitoring` resolves the Sonarr series ID (`title.SonarrID` or `lookupArrID`, returning `ErrArrEntryNotFound` -> `404`), fetches `GET /api/v3/series/{arrID}` (clearing stale `sonarr_id` and returning `ErrArrEntryNotFound` on `404`), updates only the target season's `monitored` flag (`ErrArrSeasonNotFound` -> `404` if absent), submits the full series payload via `PUT /api/v3/series` (`200`/`202`), and returns updated `*ArrTitleDetails` (from the `PUT` payload or re-fetched `GetTitleArrDetails`). Upstream errors are sanitized via `httputil.InternalError`.
   - `ArrPushSheet` renders sorted clickable season chips (`Specials` / `S{n}`, `aria-pressed={season.monitored}`, `{episode_file_count}/{total_episode_count}`) for linked Sonarr series (`!isRadarr && arrDetails?.exists === true`), disabling season/form/search actions while an update is in flight and surfacing `errorBanner` on failure.
2. **Direct Search Trigger (`POST /api/arr/title/{id}/search`)**:
   - Registered under `r.Route("/arr", ...)` with `model.ScopeArrWrite`.
   - `ArrHandler.SearchTitleArr` supports `movie` and `series` (`400` otherwise), maps `ErrArrEntryNotFound` to `404`, and wraps upstream failures via sanitized `httputil.InternalError`.
   - `ArrService.SearchTitleInArr` resolves the live Arr ID and posts `{"name": "MoviesSearch", "movieIds": [arrID]}` or `{"name": "SeriesSearch", "seriesId": arrID}` to `POST /api/v3/command` (`200`/`201`/`202`) without mutating saved Arr options or local state.
   - `ArrPushSheet` displays the **Search now** button for linked Sonarr series (`!isRadarr && arrDetails?.exists === true`), showing an inline success banner (`searchTriggered`) while keeping the sheet open.

## Movie & Series Deletion from Radarr / Sonarr (`ArrPushSheet` & `DELETE /api/arr/title/{id}`)
1. **HTTP Contract (`ArrHandler.DeleteTitleArr`)**:
   - Route `DELETE /api/arr/title/{id}` is registered under `r.Route("/arr", ...)` and requires `model.ScopeArrWrite`.
   - Validates `id` (`400 Bad Request` on invalid ID), loads the title (`404 Not Found` on `sql.ErrNoRows`), and dispatches `model.TitleTypeMovie` to `DeleteMovieFromRadarr` and `model.TitleTypeSeries` to `DeleteSeriesFromSonarr` (`400 Bad Request` for unsupported title types).
   - Accepts an optional JSON body (`{"delete_files": bool, "add_import_exclusion": bool}`), defaulting both `delete_files` and `add_import_exclusion` to `true` when omitted or empty (`io.EOF`), and returning `400 Bad Request` on malformed JSON.
   - Executes deletion synchronously and returns `200 OK` (`{"status":"ok"}`) or sanitized `500` (`Failed to delete from Radarr` / `Failed to delete from Sonarr`) without exposing internal URLs, API keys, or upstream bodies.
2. **Service Execution & DB Cleanup (`DeleteMovieFromRadarr` / `DeleteSeriesFromSonarr`)**:
   - Uses saved `RadarrID` / `SonarrID` when present or falls back to shared `lookupArrID`: `/api/v3/movie?tmdbId={id}` then `/api/v3/movie/lookup?term=tmdb:{id}` for Radarr, or `/api/v3/series?tvdbId={id}` then `/api/v3/series/lookup?term=tvdb:{id}` for Sonarr. Propagates configuration, network, decode, and non-OK/non-404 errors before touching SQLite.
   - Issues `DELETE /api/v3/movie/{id}?deleteFiles={bool}&addImportExclusion={bool}` (Radarr) or `DELETE /api/v3/series/{id}?deleteFiles={bool}&addImportListExclusion={bool}` (Sonarr), accepting `200`, `204`, `404` and aborting without DB changes on non-success status codes.
   - **Movies (`clearRadarrDeletionState`)**: Atomically clears `radarr_id` (`ClearRadarrID: true`) and `downloaded_at` (`ClearDownloadedAt: true`) inside `database.WithTxContext` via `repository.NewTitleWriter(tx).Update`.
   - **Series (`clearSonarrDeletionState`)**: Atomically executes `NewTitleWriter(tx).Update` (`ClearSonarrID: true`, `ClearDownloadedAt: true`, and `SetSonarrDeletedAt: true` when `AddImportListExclusion == true` else `ClearSonarrDeletedAt: true`) and `NewEpisodeWriter(tx).ClearDownloadedForTitle` inside a single `database.WithTxContext` transaction.
   - Both paths preserve `status`, `my_rating`, `personal_notes`, `watch_events`, and `arr_ignored` untouched.
3. **Frontend Confirmation Flow & State Sync**:
   - `ArrPushSheet` renders the destructive **Delete from Radarr** / **Delete from Sonarr** button (`deleteFromApp`) when live `arrDetails?.exists === true`.
   - Clicking the delete trigger transitions the sheet into an inline confirmation state inside the same `BottomSheet` (preventing nested sheet focus/`Escape`/history conflicts), showing a permanent disk/NAS deletion warning, for series a responsive metrics grid (localized Sonarr `status`, `{episode_file_count} / {total_episode_count}`, and `formatBytes(sizeOnDisk, locale)` in `B/KB/MB/GB/TB` or `o/Ko/Mo/Go/To`), an `add_import_exclusion` toggle defaulting to `true`, `Cancel` / `Confirm permanent deletion` buttons (disabled while `deleting` is in flight), and an inline `errorBanner` on failure.
   - On success, `ArrPushSheet` calls `onDeleted?.({ addImportExclusion })` (falling back to `onUnlinked?.()`) and closes:
     - `TitleDetail` (`applyArrDeletedToTitle`) clears `radarr_id: null` and `downloaded_at: null` for movies; for series clears `sonarr_id: null`, sets `sonarr_deleted_at` to an ISO timestamp if `addImportExclusion` else `null`, clears `downloaded_at: null` across the title, `seasons[].episodes[]`, and `next_episode`, preserves status/rating/notes/history, and calls `useTitleStore.invalidate()`.
     - `FranchiseRelationsSection` (`clearRelationArrIds`) clears both `matched_radarr_id: null` and `matched_sonarr_id: null` on matching relation items and calls `useTitleStore.invalidate()`.
4. **Re-Push Exclusion Cleanup**:
   - When re-pushing a title (`ArrService.PushTitle` via `POST /api/arr/push/{id}` or `/api/arr/queue/{id}/push`), `cleanupImportExclusion` calls `removeRadarrImportExclusion` (`/api/v3/exclusions` matching `tmdbId`) or `removeSonarrImportListExclusion` (`/api/v3/importlistexclusion` matching `tvdbId`) as a best-effort cleanup in both the already-exists and post-add branches.

## Arr Webhooks & Manual Reconciliation
- **Webhook Ingestion (`ArrWebhookService` / `POST /api/webhook/arr/{secret}`)**:
  - Processes Radarr & Sonarr download/upgrade events (`Download`, `Upgrade`) to set `downloaded_at` and optionally dispatch localized multi-channel alerts (Web Push and enabled external channels), attaching `media_downloaded:<titleID>` tags and `DownloadMeta` so burst downloads coalesce over a 15s sliding window.
  - Processes deletion events (`MovieFileDelete`, `MovieDelete`, `EpisodeFileDelete`, `SeriesDelete`) to clear `downloaded_at` (and `radarr_id` / `sonarr_id` on full item deletion).
- **Manual Reconciliation (`POST /api/admin/arr/reconcile`)**:
  - Enqueues `TaskTypeArrReconcile` to reconcile Radarr/Sonarr library links and episode/movie `downloaded_at` availability against live Arr state on demand from `/admin/arr`.
- **Live Queue, Health & Disk Space (`GET /api/arr/activity` / `ArrService.GetActiveQueue`)**:
  - Requires `model.ScopeArrRead`. Queries `/api/v3/queue` (`pageSize=50`, `includeUnknownMovieItems=false` / `includeUnknownSeriesItems=false`), `/api/v3/health`, and `/api/v3/diskspace` on configured Radarr and Sonarr instances in parallel (4s per-app timeout, 15s in-memory cache, graceful per-app degradation).
  - `/api/v3/diskspace` failures never mark a reachable app as unreachable or overwrite its health/queue error; decoded disk entries are kept even if queue or health fails.
  - Shared mount paths are deduplicated across apps after trimming whitespace and trailing slashes (preserving `"/"`, skipping empty paths). Duplicates merge sorted unique `sources`, prefer entries with `total_bytes > 0` (keeping the first complete entry), backfill empty `label`, and clamp `free_pct` to `[0, 100]` (`0` when `total_bytes <= 0`). `disk_space` is always serialized as a JSON array (`[]` when empty) and deep-cloned (including `sources`) on cache store and hit.
  - Reconciles active queue items to local `title_id` via `radarr_id`/`sonarr_id` with `tmdb_id`/`tvdb_id` fallback, surfacing progress, size, ETA, and errors in `/admin/diagnostics` and as an active download banner in `ArrPushSheet`.
- **Queue Item Removal (`DELETE /api/arr/queue/{app}/{queueID}` / `ArrService.RemoveQueueItem`)**:
  - Requires `model.ScopeArrWrite` (`401` unauthenticated, `403` `insufficient_scope` for `arr:read`-only keys). Accepts `{app}` (`radarr` or `sonarr`, case-insensitive) and positive `{queueID}` (`400` otherwise).
  - Defaults `remove_from_client = true` and `blocklist = false`. Optional query parameters are parsed with `strconv.ParseBool`, and optional JSON body fields (4,096-byte limit) override query parameters and defaults (`400` on invalid bools, malformed JSON, or wrong types).
  - Calls `DELETE /api/v3/queue/{queueID}?removeFromClient={bool}&blocklist={bool}` with a 10s timeout (`arrQueueDeleteTimeout`). Upstream `200`/`204` clears `activityCache` via `InvalidateActivityCache()` and returns `200 {"status":"ok"}`. Upstream `404` returns `404` without invalidating the cache; missing configuration returns `503`; other upstream or transport failures return a sanitized error without exposing the URL, API key, or raw response body.
  - `/admin/diagnostics` exposes a **Remove** button on each queue card opening `ConfirmationDrawer` (with both checkboxes rendered in its `children` slot, reset to `remove_from_client = true` and `blocklist = false` on open). Failures display an inline alert and keep the drawer open for retry; success refreshes `/api/arr/activity`.



