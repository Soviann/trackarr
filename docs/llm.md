# LLM Context Reference (High-Density Specification)

[← Back to Index](INDEX.md)

---

## 1. Core Architecture
- **Stack**: Go 1.24, SQLite 3 (WAL mode, FTS5), `chi/v5`, Preact 11, TypeScript (strict), Vite.
- **Entrypoint**: `main.go` ➔ CLI dispatcher (`serve` [runs DB migrations automatically], `import`, `reset-password`, `backfill-accents`, `sync-jellyfin-ratings`, `version`); `cmd/trackarr-mcp/` ➔ Standalone native Go MCP server (`make build-mcp`).
- **HTTP Server**: `internal/router/router.go` wires middleware (CORS, Auth, Compression, Recovery, Rate Limiting) and routes.
- **Dependency Injection**:
  - `internal/database`: `DBTX` interface (`*sql.DB` or `*sql.Tx`), helper `WithTx` / `WithTxContext`.
  - `internal/repository`: Owns 100% of SQL. Read queries via structs, write queries via dedicated `*_writer.go` (requiring `*sql.Tx`).
  - `internal/service`: Business logic, AniList GraphQL client, *arr API clients, Matching pipeline, Task queue, Backup & export.
  - `internal/handler`: HTTP request decoding, DTO parsing, `httputil.WriteJSON`.

---

## 2. Invariants & Critical Gotchas
1. **SQLite Concurrency & WAL Performance**: `MaxOpenConns = 1` for write safety (`readDB` has `MaxOpenConns = 4`, `mode=ro`). DSN configured with `_synchronous=NORMAL` (eliminates blocking `fsync` per transaction on NAS spinning disks while preserving 100% WAL crash safety), `_cache_size=-32000` (32MB cache), and `_temp_store=MEMORY`. Automated daily maintenance cron at 04:30 purges dead tasks (`TaskWriter.PurgeCompletedTasks`, 14-day retention) and runs `PRAGMA wal_checkpoint(PASSIVE)`. Always close `rows.Close()` before issuing nested queries. Never run transactions across unbuffered row iterators.
2. **Matching Status State Machine**:
   `titles.match_status` ∈ `{'confirmed', 'pending_review', 'unconfirmed'}`.
   - `confirmed`: Fully identified, safe for auto-sync and Arr queueing.
   - `unconfirmed`: Low/medium confidence match or AI failure; shown in `/match-review`.
   - `pending_review`: Unconfirmed match queued when Gemini AI verifier was unavailable.
3. **Quick Mark & Arr Availability Rules**:
   - Quick +1 episode mark and Arr availability badge (`SxxExx DISPO`) are strictly hidden on titles with `status = 'dropped'`.
   - Quick +1 episode mark, Arr availability badge (`SxxExx DISPO`), and Next Episode hero banner are strictly hidden for unaired episodes (future air date or missing air date) and placeholder episodes marked as "TBA" or "TBD" (`IsTBA = true`).
   - "Caught up" status is derived and propagated dynamically when all currently aired episodes have been watched while future episodes remain scheduled.
   - Bulk completion (`MarkAllWatchedForTitle`) and unwatched episode checks (`HasUnwatchedEpisodes`) strictly ignore unaired future episodes and TBA/TBD placeholders. Furthermore, `completeEpisodes` only runs during the initial backfill of newly imported completed titles without synced seasons (`!HasSyncedSeasons`), ensuring existing completed series never auto-mark newly added seasons/episodes as watched on refresh. If an existing completed series gets new aired episodes, its status automatically transitions to `watching`.
   - Japanese animated series (`origin_country` contains "JP" and genre contains "Animation") are automatically detected and promoted to `is_anime = true` upon TMDB search discovery and metadata refresh, unlocking AniList backfills.
4. **AniList Synchronization Constraints**:
   - Scores (1–10) are only pushed when anime status is `Completed` or `Dropped` (AniList API restriction).
   - Multi-part seasons map to separate AniList IDs in `season_external_ids` (`provider = 'anilist'`); episode counts are distributed sequentially across parts.
5. **Generalized Duplicate Detection, Union-Find & Merge Safety**:
   - `SeasonAuditRepository.DuplicateGroups` (`DuplicateSeriesGroups` kept for compatibility) scans both `movie` and `series` across all match statuses (`confirmed`, `pending_review`, `unconfirmed`), strictly partitioned by `type`.
   - Groups titles via union-find using shared non-empty external IDs (`imdb_id` case-insensitive, `tvdb_id > 0`, `tmdb_id > 0`, `anilist_id > 0`) and normalized `title_names` (`normalizePersonText` NFD accent-folding + lowercase + whitespace collapse) + non-zero `year > 0` fallback (`SharedID` formatted `imdb:...` / `tvdb:...` / `tmdb:...` / `anilist:...` / `name:<display> (<year>)`).
   - Guards (`componentsConflict`, `year <= 0`): never unions components with conflicting non-empty external IDs (only split-season `series` sharing TMDB/TVDB/IMDb may differ on `anilist_id`; movies and name+year buckets reject any conflicting external IDs), never matches `year == 0` via name fallback, and closes all SQLite row cursors prior to `GetByID`.
   - `SeasonAuditService`: `pickTarget` ranks `AniList chain root -> match_status (confirmed > pending_review > unconfirmed) -> season count -> richness (tmdb/imdb, my_rating, watch activity, Arr ID) -> WatchCount -> TotalWatchMinutes -> lowest id`. Sets `merge_mode` (`"direct"` with `season_number = 0` for movies, non-confirmed titles, or non-split series; `"season"` for split-season series), rejects cross-type merges (`ErrMergeTypeMismatch` -> HTTP `400`), forces `offset = 0` on movies or `seasonNumber <= 0`, and logs `"merged into"` vs `"attached as Season N"` match events.
   - `TitleWriter.Merge`: skips season creation/migration on `movie` targets (and on 0-season `series` when `seasonOffset == 0 && sourceAniListID == 0 && destAniListID == 0`), transfers `downloaded_at`, `release_date`, `credits`, `tmdb_rating`, `anilist_rating`, `simkl_id`, `simkl_slug` via `COALESCE`, reconciles movie statuses (`completed` > `dropped` > `watching` > `plan_to_watch`), preserves movie `total_watch_minutes` (`max(watch_events*runtime, dest, source)`), and records any discarded source `external_source_id` into `jellyfin_exclusions` (`INSERT OR IGNORE`) when `dest` already holds a distinct `external_source_id`.
6. **Universal Undo Snackbar & Haptic Feedback**:
   - State-changing actions (`+1` quick-mark, episode watch toggles, movie watch status, and title deletion) trigger a floating `UndoSnackbar` with a 5-second circular perimeter radial countdown.
   - Quick-mark `+1` buttons trigger an overshoot spring animation (`springPop`) and haptic vibration (`haptic([15, 30, 15])`).
   - Destructive title deletion employs delayed execution (`onExpire`) allowing full undo prior to permanent SQLite purge.
   - Destructive and bulk operations (mass match confirmation, season merges, AniList disconnection) are guarded by `ConfirmationDrawer`.
7. **Session Filter Persistence & Single-Line Handle**:
   - `FilterDrawer` closed handle is a 42px row docked above the navbar with `[ FILTERS (count) ⌃ ]` trigger and horizontally scrolling dismissible chips (`✕`) to remove criteria without opening the drawer.
   - Active filter state is held in Zustand `useTitleStore` and persists across title navigation and tab switches until explicit reset or reload.
8. **Unified Hub Bar & BottomSheet Drawers**:
   - On `TitleDetail`, the previous stacked ~720px franchise card and history buttons are unified into a compact ~100px Hub Bar with summary glance rows, opening slide-up `BottomSheet` drawers and elevating season/episode lists by ~600px for immediate mobile visibility.
9. **Title Rematch, External IDs & Arr Unlink Semantics**:
   - `TitleService.Rematch` accepts an optional `titleType *model.TitleType` alongside external IDs, allowing users to align mismatched media kinds during rematch without database surgery.
   - On TMDB rematch without explicit `tvdb_id`, Trackarr clears existing `tvdb_id` and `imdb_id`, passing `0` into `EnrichmentPayload` to re-derive fresh external IDs from TMDB and prevent stale IDs from persisting.
   - Changing external IDs or rematching unlinks existing Arr connections (`ClearSonarrID`, `ClearRadarrID`, `ClearSonarrDeletedAt`, `arr_ignored = 0`). The user is prompted via `ArrUnlinkDrawer` whether to delete the entry in Sonarr/Radarr (`delete_from_arr: true`) or keep it unlinked (`delete_from_arr: false`).
   - `ArrPushSheet` performs live detection (`GET /arr/title/:id`); if a previously linked entry was removed from Arr, it warns the user, switches to "Send to {App}", and notifies the parent to clear local state.
   - `CreateAndEnrich` constructs a fully populated `EnrichmentPayload` (including primary title name, year, media type, anime flag, external IDs, and match status preservation) with deduplication key `enrichment:%d`, preventing type regression or fallback during async worker execution.
10. **Sonarr Deletion & Re-add Lifecycle**:
    - Marking a series as `dropped` can trigger a background `sonarr_delete` job purging files (`deleteFiles=true`) and creating an import list exclusion (`addImportListExclusion=true`) to stop automated re-importing; direct synchronous deletion via `DELETE /api/arr/title/{id}` likewise cleans up `sonarr_id`, `titles.downloaded_at`, and `episodes.downloaded_at`, setting `sonarr_deleted_at` when `add_import_exclusion` is `true` and clearing it when `false`.
    - Series deleted with import exclusion persist `sonarr_deleted_at` and reset `sonarr_id = NULL`.
    - Re-adding to Sonarr prompts an intent verification via `ConfirmationDrawer`, clears existing import list exclusions (`DELETE /api/v3/importlistexclusion/{id}`), resets `sonarr_deleted_at = NULL` and `arr_ignored = 0`, and pushes with fresh quality/root folder settings.
11. **Collapsible Desktop Sidebar & Fluid Adaptive Shelf**:
    - Viewports ≥ 1024px automatically hide the bottom navbar and engage `Sidebar.tsx` (68px collapsed icon rail vs 240px expanded navigation panel).
    - Collapsed state persists in `localStorage` (`trackarr_sidebar_collapsed`).
    - Library grid uses responsive CSS Grid `auto-fill, minmax(105px..160px, 1fr)` ensuring seamless expansion from 2–3 columns on phone up to 6–8+ columns on desktop monitors.
12. **Power User Accelerators & Range Selection**:
    - `useKeyboardShortcuts` binds universal search activation (`Cmd+K`, `Ctrl+K`, `/`) focusing `SearchBar`, and modal/drawer dismissal via `Escape`.
    - `Library` grid supports contiguous range selection via `Shift+Click` across poster cards.
13. **Unified 5-Tab Navigation & Contextual Highlighting**:
    - Primary tabs: `Collection` (`/`), `Explore` (`/search`), `Calendar` (`/calendar`), `Stats` (`/stats`), `Admin` (`/admin`).
    - Sub-route context preservation: `/continue-watching` and `/coming-up` highlight `Collection`; `/releases` highlights `Calendar`; `/add` and `/admin/validate` highlight `Explore`.
14. **Zero-Reflow Compositor Animations & Touch Containment**:
    - Drawer/card collapse avoids `offsetHeight` reflows, using GPU CSS Grid track transitions (`grid-template-rows: 1fr -> 0fr`) and composite `transform: translateY(...)`.
    - Touch containers enforce `overscroll-behavior-y: contain` and verify `scrollTop > 0` in `useSwipeDownToClose` to prevent mobile scroll hijacking.
    - Poster quick buttons enforce 44×44px hit targets with `pointerdown` event isolation (`stopPropagation`).
15. **Preact 11 & Synchronous Scroll Lock**:
    - Frontend runs on Preact 11 (`preact@^11.0.0`) with aligned TypeScript typings (`RefObject`, ARIA image attributes).
    - `BottomSheet` uses `useLayoutEffect` for synchronous body scroll lock management, guaranteeing immediate restoration of body `overflow` on dismiss and unmount.
16. **Batch Ingestion & Task Queue Prioritization**:
    - `POST /api/titles/batch` handles bulk title ingestion (up to 100 items per request, 2MB body limit) inside a single atomic SQLite transaction.
    - URLs are parsed locally via regex in `matching.ParseURLFull` (0 outbound HTTP calls; private IP addresses discarded for SSRF protection).
    - Duplicate detection checks both external IDs and title name/type/year within the active transaction.
    - Task queue `FetchDue` strictly prioritizes interactive operations (`anilist_push_season`, `anilist_push_movie`, `radarr_push`, `sonarr_push`, `sonarr_delete`) ahead of background enrichment and refresh jobs.
17. **Native Go MCP Server & Stdio Hygiene**:
    - `cmd/trackarr-mcp` implements the Model Context Protocol (`mark3labs/mcp-go`) in `stdio` mode with zero Node.js footprint.
    - `log.SetOutput(os.Stderr)` enforced at startup; stdout is reserved strictly for JSON-RPC messages.
    - Errors report `CallToolResult{IsError: true}` inside the protocol payload for LLM self-correction.
    - 13 tools (`search`, `get_title`, `get_continue_watching`, `resolve_url`, `get_stats`, `add_title`, `batch_add`, `update_title`, `set_episode_watched`, `delete_title`, `push_to_arr`, `get_upcoming`, `get_active_playback`) and 2 resources (`trackarr://library/summary`, `trackarr://continue-watching`).
    - Authenticates via scoped API key (`TRACKARR_API_KEY`) and respects granular scopes (`library:read`, `library:write`, `library:delete`, `arr:write`).
18. **Adaptive Desktop Search & Multi-View Exploration**:
    - Viewports ≥ 1024px anchor `SearchBar` in a sticky top header alongside filter drawer triggers and view switcher (`grid` vs `list`, persisted in `localStorage: trackarr_search_view_mode`), hiding the bottom navbar. Mobile (< 1024px) retains bottom-docked search bar above navbar tabs.
    - `FilterDrawer` disables vertical touch gestures (`useSwipeDownToClose`) on desktop (≥ 1024px) and constrains maximum width to 1040px.
    - Search cards render as semantic `<a>` links for native middle-click, `Cmd/Ctrl+click` new tab navigation, and `:hover` elevation.
    - 150ms debounce on local query dispatches prevents SQLite FTS5 spam.
    - Multi-source external discovery (TMDB & AniList) persists in `useSearchStore` (`discoveryResults`, `loadingDiscovery`) across route transitions.
19. **AI Candidate Disambiguation & Episode-Aware Matching**:
    - `searchTMDB` multi-candidate AI disambiguation: when a search returns multiple results and Gemini is configured, `DisambiguateCandidates` evaluates up to 5 candidates against source name, year, and episode clues. If confidence is high or medium, the disambiguated candidate's TMDB ID is selected.
    - Webhook episode clues: Jellyfin and Plex scrobbles for episodes forward `EpisodeHints` (episode name, season number, episode number, IMDb ID) through `CreateFromScrobble` to `VerifyMatch` and `DisambiguateCandidates`, confirming the exact series adaptation.
    - Title ambiguity guard: `FindByNameAndType(name, type, year)` enforces exact year matching when `year > 0`. When `year <= 0`, it queries with `LIMIT 2` and returns `sql.ErrNoRows` if `count > 1` to prevent arbitrary series hijacking across distinct adaptations.
20. **Code Splitting & SPA HTTP Cache Strategy**:
    - `app.tsx` lazy-loads secondary routes (`Admin*`, `Stats`, `Wrapped`, `MatchReview`, `Help`, `Validate`) via `lazy()` with `<Suspense fallback={null}>`, keeping initial bundle lean (~191 kB) for mobile devices. Direct usage views (`Library`, `Search`, `TitleDetail`, `ComingUp`, `Calendar`, `ContinueWatching`, `Add`) remain synchronous for instant first render.
    - `SPAHandler` in `internal/handler/spa.go` serves immutable cache headers (`public, max-age=31536000, immutable`) for hashed assets under `/assets/*`, and `no-cache, no-store, must-revalidate` for `index.html` and SPA fallback routes, avoiding stale service worker/browser caches.
21. **Studio Bento & Desktop/Mobile Micro-Interactions (Lot 3)**:
    - `PosterHoverCard`: desktop hover card on poster cards with 280ms debounced reveal (`@media (hover: hover)`), portal positioning clamped to viewport, ambient glow (`accent_hex`), ratings, short synopsis, watch providers, and direct `+1` next episode button.
    - `TitleDetail` Studio Bento: 2-column synchronized layout on viewports ≥ 1024px with dedicated seasons rail on the left (completion gauges, total counts, batch toggle) and internally scrollable episode list on the right (`max-height: 520px`). Keyboard shortcuts: `W` marks next episode, `1..9` switches active season.
    - `EpisodeRow` Swipe-to-Complete: mobile horizontal touch swipe with direction locking, haptic feedback (`HAPTIC_SHORT`), and 64px threshold for thumb-friendly episode validation.
22. **Saga & Franchise Hub & Arr Webhooks (Lot 4)**:
    - `FranchiseRelationsSection`: replaces redirect to `/admin/validate` with 1-tap `+ À voir` button (creates title as `plan_to_watch` with universal `UndoSnackbar` cancellation) and `Arr` push action (opens `ArrPushSheet` directly).
    - Arr Webhooks (`POST /api/webhook/arr/{secret}`): ingests Radarr & Sonarr `On Download` / `On Upgrade` events (persisting `downloaded_at`) and deletion events (`MovieFileDelete`, `MovieDelete`, `EpisodeFileDelete`, `SeriesDelete`, clearing `downloaded_at` and Arr IDs).
    - Media Availability Badges: emerald `Disponible` / `Available` badge displayed on `NextEpisodeHero` and `EpisodeRow` checkmark when `downloaded_at` is set.
    - Configurable Push Notification: optional `notif_media_downloaded` toggle in **Admin ➔ Notifications** dispatches localized alerts across Web Push and enabled external channels upon Arr download completion.
23. **Search Deduplication & Semantic Card Links (Lot 5 / Roadmap Q4 2026)**:
    - Client-side deduplication of external discovery results (TMDB & AniList) that already exist in `useTitleStore` or local database to prevent visual clutter between local and external search sections.
    - Header notice badge (`X already in library`) or friendly info message when all external discovery hits are present in collection.
    - State stability: titles added during active search session (`+ Plan to Watch`, `+ Watching`) remain visible to preserve access to `UndoSnackbar` cancellation.
    - Semantic clickable cards: owned discovery and library cards render as full `<a>` links to `/title/:id` (pointer cursor, elevation, new tab shortcuts) while isolating click propagation on action buttons and external inspection links (`TMDB ↗`, `AniList ↗`, `IMDb ↗`).
24. **Tag-Based In-Memory Read Cache & Deterministic Post-Commit Invalidation (Lot 6)**:
    - Thread-safe `internal/cache/cache.go` (`sync.RWMutex`) caches high-frequency read endpoints: `/api/titles/continue-watching`, `/api/titles/upcoming`, `/api/stats`, `/api/calendar/events`, `/api/genres`, `/api/people`, `/api/countries`, `/api/titles/review-count`, plus `PersonHandler.GetRadar` upstream TMDB person lookups (`tmdb:person:<lang>:<normalized_name>`, `30m` TTL via `SetWithTTL` without `TagTitles` so local writes never force TMDB re-fetches).
    - Domain tags (`TagTitles = "titles"`, `TagStats = "stats"`, `TagCalendar = "calendar"`) mapped to cache keys for $O(1)$ group invalidation.
    - Transactional write isolation: writers (`TitleWriter`, `EpisodeWriter`, `SeasonWriter`, `WatchEventWriter`, `TitleRelationWriter`, `GenreWriter`, `SettingWriter`, `SeasonExternalIDWriter`) mark transactions dirty with `database.MarkTxDirty(tx, ...)`. Cache keys are evicted strictly **post-commit** via `database.WithTxContext` / `CommitTx`. Failed or rolled-back transactions never evict cache keys, preventing stale reads and dropping passive read disk I/O to near zero.
25. **Saga Smart Next-Up & Chronological Continuity (Lot 7)**:
    - User preference: `saga_chronological_next_up` (boolean string in `settings` table, default `"true"`). Exposed in `/api/config`, `/api/settings`, and `/api/admin/system-settings`.
    - Backend resolution (`TitleRepository.ListContinueWatching`): When enabled, queries completed titles with local relations (`title_relations` matched to local titles) in chronological order (`season_number`, `sort_order`, `year`, `title`). Resolves the first uncompleted sequel (in `plan_to_watch` or `watching`) with `is_saga_next_up = true`, `saga_source_title`, `saga_source_id`.
    - SQLite cursor closure invariant: rows from saga query are scanned into in-memory slice and closed before nested episode queries to prevent SQLite lock under WAL mode.
    - Frontend continuity:
      - `NextEpisodeHero.tsx`: Renders a "Continue Saga" hero card when the active title is completed or caught-up and has an uncompleted saga relation.
      - `ContinueWatching.tsx` & `PosterTile.tsx`: Displays violet saga next-up badge (`t('continueWatching.sagaNextUp')`) and allows 1-click quick-mark on movies with universal undo.
26. **SQLite FTS5 Trigram Fuzzy Search (Lot 1 / Q4 2026)**:
    - FTS5 virtual table `title_names_trigram_fts` (`tokenize='trigram'`, migration 051) replaces legacy in-memory Go Levenshtein scans when standard FTS5 returns < 3 results.
    - Generates quoted trigram substrings joined with `OR` and ranks results natively via SQLite `bm25(title_names_trigram_fts)` without memory churn or full-table scans.
27. **Live Playback Companion Mode (Lot 2 / Q4 2026)**:
    - `PlaybackHubService` is an in-memory thread-safe singleton (`sync.RWMutex`, 4h TTL) tracking active playback without disk writes or lock contention on SQLite.
    - Plex `media.play` / `media.resume` and Jellyfin `PlaybackStart` resolve existing library titles or auto-create untracked titles in `watching` status, registering active sessions in RAM.
    - `media.stop` and `PlaybackStop` clear active sessions. `GET /api/playback/active` returns 204 No Content when idle or 200 OK with session payload.
    - Mobile frontend surfaces a pulsing `LivePlaybackIndicator` above navbar, opening `LivePlaybackDrawer` with quick `+1 Marquer vu` action.
28. **Jellyfin Rating Ingestion & Optimized Outbound Sync**:
    - Jellyfin `UserDataSaved` webhooks deliver rating events (float/int coerced to 1–10 integer score via `math.Round`). Matched against local library by external IDs (TMDB, TVDB, IMDb), persisted via `TitleService.Update` / `TitleWriter.Update`, and asynchronously enqueues AniList rating push for anime.
    - Automatic outbound push: `TitleService.Update` enqueues `TaskTypeJellyfinRatingPush` (`{"title_id"}`) when a title's rating changes and Jellyfin API credentials are configured. `TaskQueueWorker.handleJellyfinRatingPush` shares a worker-owned short-TTL `*cache.Cache` (`5m` TTL, `256` max entries) and `APILimiter` into `JellyfinSyncService.SyncSingleTitle`, which short-circuits missing/unrated/identifier-less titles (0 HTTP requests) and resolves directly via: (1) item cache -> (2) `GET /Users/{userId}/Items/{external_source_id}` (verifying type & non-conflicting provider IDs, ignoring 400/404) -> (3) `GET /Users/{userId}/Items?includeItemTypes=<Movie|Series>&recursive=true&fields=ProviderIds&AnyProviderIdEquals=<tmdb.<id>,tvdb.<id>,imdb.<id>>` -> (4) cached `FetchUserItems` fallback only on non-2xx/unsupported provider-query errors (never on 401/403 or clean 200 empty results). Updates cached rating on push (`likes = rating >= 6`) and evicts on `404`.
    - Outbound bulk sync: exposed via `/admin/jellyfin` UI controls (*Test Connection*, *Sync All Ratings to Jellyfin*, *Dry-run*) and CLI tool `sync-jellyfin-ratings` (`make jellyfin-sync-ratings`), pushing Trackarr ratings to Jellyfin REST API (`GET /Users/{userId}/Items` and `POST /Users/{userId}/Items/{itemId}/Rating?rating={rating}&likes={likes}`) with rate throttling and dry-run support.
29. **Radarr & Sonarr Deletion, Season Monitoring & Search (`ArrPushSheet`)**:
    - `TitleRepository.GetByID` selects `CAST(e.downloaded_at AS TEXT)` + `parseSQLiteTime` so `GET /api/titles/{id}` hydrates per-episode `downloaded_at` availability (`null` after Sonarr deletion).
    - `ArrService.GetTitleArrDetails` (`ArrTitleDetails` + `ArrSeasonDetails` via shared `buildArrTitleDetails`) returns `status`, `episode_file_count`, `total_episode_count` (`totalEpisodeCount` with `episodeCount` fallback), `size_on_disk`, and sorted `seasons[]` (`season_number`, `monitored`, `episode_file_count`, `total_episode_count`, `size_on_disk`).
    - `DELETE /api/arr/title/{id}` (`arr:write` scope) dispatches `movie` -> `DeleteMovieFromRadarr` and `series` -> `DeleteSeriesFromSonarr` (`400` on invalid types/JSON/ID, defaulting `delete_files` & `add_import_exclusion` to `true` on empty/omitted body, sanitized `500` via `httputil.InternalError`). Shared `lookupArrID` queries `/api/v3/movie?tmdbId=` + `/api/v3/movie/lookup?term=tmdb:` or `/api/v3/series?tvdbId=` + `/api/v3/series/lookup?term=tvdb:`, propagating config/network/HTTP/decode errors before touching SQLite. Series cleanup runs in a single `WithTxContext` (`TitleWriter.Update`: `ClearSonarrID`, `ClearDownloadedAt`, `SetSonarrDeletedAt` if `AddImportListExclusion` else `ClearSonarrDeletedAt`; plus `EpisodeWriter.ClearDownloadedForTitle`), preserving `status`, `my_rating`, `personal_notes`, `watch_events`, and `arr_ignored`.
    - `PUT /api/arr/title/{id}/seasons/{seasonNumber}` (`arr:write` scope, `series`-only `400`, `seasonNumber >= 0`, required `{"monitored": bool}`) calls `UpdateSonarrSeasonMonitoring`: resolves Sonarr ID, fetches `GET /api/v3/series/{arrID}` (clearing stale `sonarr_id` on `404` -> `ErrArrEntryNotFound`), updates target season `monitored` (`ErrArrSeasonNotFound` -> `404` if missing), submits `PUT /api/v3/series` (`200`/`202`), and returns updated `*ArrTitleDetails`.
    - `POST /api/arr/title/{id}/search` (`arr:write` scope, `movie`/`series`, `404` on `ErrArrEntryNotFound`) triggers `POST /api/v3/command` (`MoviesSearch` / `SeriesSearch`) without mutating saved Arr options or local state.
    - `ArrService.PushTitle` invokes `removeRadarrImportExclusion` (`/api/v3/exclusions`) or `removeSonarrImportListExclusion` (`/api/v3/importlistexclusion`) on both already-exists and post-add branches.
    - `ArrPushSheet` renders sorted clickable season monitoring chips (`Specials`/`S{n}`), **Search now** button (`!isRadarr && exists`, inline `searchTriggered`), and **Delete from Radarr / Sonarr** inline confirmation inside `BottomSheet` (for series: localized Sonarr `status`, `downloaded / total`, `formatBytes` in `B/KB/MB/GB/TB` or `o/Ko/Mo/Go/To`, `add_import_exclusion` default `true`, `onDeleted({ addImportExclusion })`), driving `TitleDetail.applyArrDeletedToTitle` (clears `radarr_id`/`sonarr_id`, title/episodes/`next_episode` `downloaded_at`, toggles `sonarr_deleted_at`) and `FranchiseRelationsSection.clearRelationArrIds` (clears `matched_radarr_id` & `matched_sonarr_id`) + `useTitleStore.invalidate()`.
30. **Jellyfin Unwatched Media Sync, Manual Watched Catchup & `ItemAdded` Webhook**:
    - **Scheduled & Manual Unwatched Sync (`JellyfinSyncService.SyncUnwatchedMedia` & `SyncUnwatchedMovies` wrapper)**: Resolves `jellyfin_url`, `jellyfin_api_key`, `jellyfin_user_id` (`SettingKeyJellyfin*`) dynamically from `SettingRepository` when config fields are empty (no-ops cleanly if any credential is missing). Queries `GET /Users/{userID}/Items?includeItemTypes=Movie,Series&recursive=true&fields=ProviderIds` via shared `APILimiter` strictly **before** opening any SQLite write transaction.
    - **Filtering, Deduplication & Creation**: Keeps `Movie` and `Series` items where `UserData == nil || !UserData.Played`, skipping unidentifiable entries (movies lacking name/TMDB/IMDb; series lacking name/TMDB/IMDb/TVDB) and any `external_source_id` present in `jellyfin_exclusions` (populated via `POST /api/titles/{id}/ignore` or `TitleWriter.Merge`, and also filtered on inbound Jellyfin `PlaybackStart`/`PlaybackStop`/`ItemAdded` webhooks). Deduplicates via `findExistingJellyfinTitle` (`imdb_id`/`tmdb_id`/`tvdb_id` [series]/`external_source_id` + `FindByNameAndType` with clamped year `[0..2100]`). Existing titles remain untouched. Missing titles are created inside short per-item transactions (`createJellyfinTitleIfMissing`) with `status = 'plan_to_watch'`, `downloaded_at` set **only on movies** (never on series), `arr_ignored = true`, `match_source = 'jellyfin_sync'`, `match_status = 'confirmed'` when `tmdb_id > 0` else `'pending_review'`, `0` `watch_events`, and `TaskTypeEnrichment` (`dedup_key = 'enrichment:<id>'`, `PreserveMatch: false`).
    - **Scheduler & Routes**: Wired onto `Scheduler` via `SetJellyfinMediaSyncer` in `cmd/serve.go` (`SetJellyfinMovieSyncer` retained for compatibility; invoked in `runInitialPass` before `RefreshTitles` and `runScheduledPass`, suppressed when `DISABLE_BACKGROUND_TASKS=true`). Exposed manually via `POST /api/admin/jellyfin/sync-unwatched` (movies + series) and `POST /api/admin/jellyfin/sync-movies` (movie-only compatibility), both enforcing `mw.JWTAuth(jwtSecret)` cookie auth (rejecting API-key-only requests with `401`, returning `400` on missing settings/bad JSON, `200` `JellyfinMovieSyncSummary`, sanitized `500` without leaking secrets).
    - **Manual-Only Watched-Media Catchup (`CatchupWatchedMedia` & `POST /api/admin/jellyfin/catchup-watched`)**: Never scheduled automatically; `JWTAuth`-only endpoint defaults `dry_run` to `true` when request body or `dry_run` is omitted. Fetches played `Movie,Episode` (`isPlayed=true&fields=ProviderIds,PremiereDate`) and parent `Series` (`fields=ProviderIds`) via `APILimiter` strictly **before** any SQLite write transaction, verifying `UserData != nil && UserData.Played` in Go. Supports `DryRun` summary + up to 50 `preview_items` (`AdminJellyfin.tsx` enforces dry-run `BottomSheet` confirmation before sending `{"dry_run": false}`). Live writes run in short per-title `WithTxContext` transactions: missing movies -> `completed` + `downloaded_at` + 1 `jellyfin` watch event (`LastPlayedDate` or `now`) + `WatchStatsRecalc` + `TaskTypeEnrichment`; non-completed existing movies -> `completed` + 1 event only if `CountByTitleID == 0`; completed movies -> skipped. Missing series -> `watching` (`downloaded_at = nil`) + `TaskTypeEnrichment`; missing seasons/episodes via `GetOrCreate` (filling blank name/air date); marks only `!ep.Watched` episodes with 1 `jellyfin` watch event guarded by `SummarizeByEpisodeID`, recalculates `WatchStatsRecalc`, updates status (`plan_to_watch -> watching`, or `completed` if `ended`/`cancelled` & `!HasUnwatchedEpisodes`, never overriding `dropped`), enqueues `anilist_push_season` for anime, and **never** overwrites `my_rating`.
    - **`ItemAdded` Webhook (`JellyfinService.processItemAdded`)**: Case-insensitive/trimmed dispatch for `Movie` (`TitleTypeMovie`) and `Series` (`TitleTypeSeries`), safely ignoring `Episode` and other item types (0 DB writes). Deduplicates via `findExistingJellyfinTitle` (including `tvdb_id`); existing titles remain untouched. Missing titles are created (`plan_to_watch`, `arr_ignored = true`, `match_source = 'jellyfin_webhook'`, `downloaded_at` set **only on movies**, never on series) and enqueue `TaskTypeEnrichment` (resolving metadata, cover, and triggering `TaskTypeRefresh` season backfill for series). Zero `watch_events`, zero `RatingPrompt`, zero `PlaybackHubService` changes.
31. **iCal Same-Day Episode Grouping (`CalendarService.GenerateICS`)**:
    - Admin preference `ical_group_same_day` (`SettingKeyICalGroupSameDay` in `settings` table) defaults to **enabled (`true`)** whenever absent, `sql.ErrNoRows`, nil `settingRepo`, or `!= "false"` (trimmed, case-insensitive). Exposed in `GET`/`PUT /api/admin/system-settings` (`ICalGroupSameDay`) and toggled in `AdminSettings.tsx` (`data-testid="ical-group-same-day-toggle"`); intentionally excluded from `/api/config`, `/api/settings`, and `/api/calendar/events`.
    - When enabled, `GenerateICS` groups episode events (`Type != "movie"`, `SeasonNumber != nil && EpisodeNumber != nil`, valid `"2006-01-02"` `AirDate`) sharing composite key `(TitleID, AirDate)` while preserving order of first appearance from `ListCalendarEvents` and sorting members by `SeasonNumber ASC, EpisodeNumber ASC, ID ASC`.
    - Groups of `>= 2` episodes emit a single RFC 5545 `VEVENT` with deterministic `UID:trackarr-group-<TitleID>-<YYYYMMDD>@trackarr`, concise `SUMMARY` (`Title - SxxEyy-Ezz` when strictly consecutive within one season, else comma-joined `SxxEyy` tags capped at 3 with ` (+remaining)`), `DESCRIPTION` enumerating `Episodes (N):` (`- SxxEyy` or `- SxxEyy (EpisodeName)`), streaming providers, overview, and Trackarr URL, escaped via `escapeICS` and folded at ≤ 75 octets on UTF-8 rune boundaries (`writeICSLine`). Single episodes (`trackarr-<event.ID>@trackarr`), movies, `next_air_date` fallback items, and ungrouped mode (`"false"`) emit one `VEVENT` per item.
32. **Extended Credits Extraction, People Search, Role Filtering & Incremental Catch-Up**:
    - **TMDB Extraction (`internal/service/matching/tmdb_details.go`)**: `ExtractMovieMetadata` and `ExtractTVMetadata` extract canonical `"Director"`, `"Writer"` (crew writing jobs + `TMDBTVDetails.CreatedBy` deduplicated), `"Composer"`, and top-20 cast (character fallback `"Actor"`), deduplicated on `(name, role)`. `StatsRepository` actor rankings (`TopActors`, `topActorsFiltered`, `GetWrappedData`) exclude `'Director'`, `'Writer'`, and `'Composer'`.
    - **People Search (`PeopleRepository.Search` & `GET /api/people`)**: `ScopeLibraryRead`, `readDB`-backed, cached under `people:search:<rawQuery>` (`cache.TagTitles`). Normalizes queries and `titles.credits` names in Go using `golang.org/x/text/unicode/norm` (NFD decomposition, stripping `unicode.Mn` combining marks, lowercasing, whitespace collapse). Supports partial, full-name, and multi-token queries across all watch statuses; skips malformed JSON rows; classifies roles deterministically (`["director", "writer", "composer", "actor"]`); ranks exact -> prefix -> word prefix -> substring -> multi-token, then `title_count DESC`, `name ASC`; clamps `limit` (default `20`, max `50`); returns initialized `[]` when blank or unmatched.
    - **Role Filtering & Extended Stats**:
      - `GET /api/titles?person=<name>&role=<role>` accepts `all`, `actor`, `director`, `writer`, `composer` (trimmed case-insensitive; invalid non-empty values return `400 Bad Request`). `TitleRepository.List` / `searchTitlesPaginated` guard `t.credits` with `json_valid(t.credits) = 1 AND json_type(t.credits) = 'array'` and apply `COLLATE NOCASE` name match + role condition inside the same `EXISTS (SELECT 1 FROM json_each(t.credits) je ...)` subquery.
      - `StatsRepository.GetFiltered` populates `TopActors`, `TopDirectors`, `TopWriters`, and `TopComposers` (top 10 each, non-nil empty slices) via shared parameterized `topCrewRoleFiltered` / `topPeopleFiltered` filtered by `timeframe` (`all`, `year`, `30d`), `year`, and `media_type` (`all`, `movie`, `series`, `anime`).
      - Frontend: `useSearchStore` fetches `/people?search=...` concurrently with `/titles` under `_searchGen` (disabled via `includePeople: false` in merge mode); `Stats.tsx` presents a unified 4-role `TopCastCrewSection` launching `PersonFilmographyDrawer` with `role`; `PersonTitles.tsx` initializes from `?role=`, renders 5 role filter pills, and updates URL via `window.history.replaceState`; `TitleDetail.tsx` localizes `Director`/`Writer`/`Composer`/`Actor` labels and links to `routeTo.person(c.name, role)` with `e.stopPropagation()`.
    - **Incremental Catch-Up (`BackgroundService.CatchUpExtendedCredits`)**: Migration `053` adds `titles.credits_refreshed_at` (stamped by `refreshMovieFromTMDB`, `refreshSeriesFromTMDB`, `buildEnrichmentUpdate`, `UpdateCreditsCatchUp`, and `MarkCreditsRefreshed`; cleared by `TitleService.Rematch` and `SetExternalIDs` when TMDB ID changes or clears). `ListTitlesNeedingCreditsCatchUp(ctx, 25)` selects `completed`/`dropped` titles with `tmdb_id > 0`, `credits_refreshed_at IS NULL`, and missing/malformed/`Writer`/`Composer`-absent credits ordered by `last_refreshed_at ASC NULLS FIRST, id ASC`. `Scheduler` invokes `catchUpExtendedCredits` (`ExtendedCreditsCatchUpper`) after `RefreshTitles` in `runInitialPass` and `runScheduledPass` without breaking `MetadataSyncer` or `RefreshTitles` skip semantics. TMDB HTTP calls run via `APILimiter` strictly outside SQLite write transactions; `UpdateCreditsCatchUp` / `MarkCreditsRefreshed` (used on TMDB 404) mark `TagTitles`/`TagStats`/`TagCalendar` dirty without bumping `updated_at`, `status`, `seasons`, `episodes`, or `watch_events`. Retryable errors stay unstamped; HTTP 429 rate limits stop the batch immediately.
33. **Editable Watch History, Manual Rewatches & Wrapped Exclusion**:
    - **Granular History & Title Watch Count**: `HistoryRepository.GetByTitleID` returns `[]EpisodeHistory{}` (non-nil) with chronological `events` (`WatchEventEntry{id, source, created_at}` normalized to RFC3339 UTC via `parseSQLiteTimeVal`, ordered newest-first per group) alongside `watches`. `TitleRepository.GetByID` computes `Title.WatchCount` (`watch_count`): total `watch_events` count for movies; `math.Round(totalEvents / distinctEpisodes)` for series/anime when `distinctEpisodes > 0` (fallback to total `watch_events`).
    - **Date Parsing & Storage**: `LibraryService.ParseWatchTimestamp` accepts `"2006-01-02"` (normalized to `12:00:00 UTC` noon to prevent timezone calendar shifts) and `RFC3339`/`RFC3339Nano` (`.UTC()`), rejecting malformed/zero values (`ErrInvalidInput` -> `400`). `WatchEventWriter`, `EpisodeWriter`, and `TitleWriter` store UTC `"2006-01-02 15:04:05"` timestamps and dirty `TagTitles`, `TagStats`, `TagCalendar` for post-commit cache eviction.
    - **Manual Rewatch (`POST /api/titles/{id}/rewatch`, `ScopeLibraryWrite`)**: `LibraryService.RecordRewatchTx` guards `status == 'completed'`. Movies reject `"season"`/`"episode"` scopes (`400`), insert 1 `source = "manual"` event (`episode_id = NULL`), increment `total_watch_minutes` by `safeRuntime(runtime)`, update `first_watched_at`/`last_watched_at`, and keep `status = 'completed'`. Series/anime support `"series"` (`ListRewatchableByTitleID`: watched episodes + aired non-TBA episodes in `season_number > 0`, excluding unwatched Season 0 specials), `"season"` (`ListRewatchableBySeasonID`), and `"episode"` (`GetByIDAndTitleID`), insert `source = "manual"` events, update episode bounds via `EpisodeWriter.MarkRewatchedBatch`, increment `total_watch_minutes`, and keep `status = 'completed'`.
    - **Event Date Edit, Delete & Undo Restore (`ScopeLibraryWrite`)**: `UpdateWatchEventDateTx` (`PATCH /api/titles/{id}/history/{eventID}`) updates `created_at` and recalculates episode + title `first_watched_at`/`last_watched_at`. `DeleteWatchEventTx` (`DELETE /api/titles/{id}/history/{eventID}`) returns `{title, deleted_event, previous_status}`; if an episode's sole event is removed, it sets `watched = 0`, clears episode timestamps, reverts `completed` series to `watching`, and enqueues `anilist_push_season`, while movies retain `status = 'completed'` even when their sole event is deleted; `TitleWriter.WatchStatsRecalc` recomputes `total_watch_minutes`, `first_watched_at`, and `last_watched_at`. `RestoreWatchEventTx` (`POST /api/titles/{id}/history/restore`) re-inserts the event preserving `source`, `created_at`, and `raw_payload`, restores episode watch state + `anilist_push_season`, restores `completed` status when `!HasUnwatchedEpisodes` and (`previous_status == 'completed'` or `series_status` is `ended`/`cancelled`), and runs `WatchStatsRecalc`.
    - **Trackarr Wrapped Exclusion**: `StatsRepository.GetWrappedData` is unchanged so manual rewatches (`source = 'manual'`) remain capped at 1 per movie / 1 per episode in Wrapped `watch_count` and `RewatchChampion`.
    - **Frontend (`RewatchSheet`, `TitleHistory`, `TitleDetail`)**: `TitleDetail.tsx` shows `×N` next to `StatusBadge` (`watch_count > 1`) and `+ Rewatch` (`status === 'completed'`, ≥ 44px on mobile) opening `RewatchSheet.tsx`; `TitleHistory.tsx` localizes `Movie`/`Film`, `Season {season}`/`Saison {season}`, and dates (`formatDate`/`formatDateTime`), expands groups to reveal localized source badges, supports inline date edits and deletions with `UndoSnackbar` restoration, and syncs parent state via `onMutate`.
34. **Person Filmography Radar (`GET /api/person/{name}`, `TMDBClient`, Sync `tvdb_id` Creation, `PersonTitles`)**:
    - **TMDB Person & External IDs Client (`internal/service/matching/tmdb_person.go`)**: `SearchPerson` (`/search/person`), `SelectBestPersonMatch` (`NormalizePersonName` NFD accent-tolerant exact match -> original name -> top TMDB result fallback), `GetPersonWithCredits` (`/person/{id}?append_to_response=combined_credits`), `ResolvePersonWithCredits`, and `GetTVExternalIDs` (`/tv/{id}/external_ids`). `MapTMDBLanguage` converts `fr->fr-FR`, `en->en-US`, `de->de-DE`, `es->es-ES`, `it->it-IT`, `pt->pt-PT`, `ja->ja-JP`. `deduplicateCombinedCredits` deduplicates strictly on `(media_type, tmdb_id)`, merges multiple roles (`actor`, `director`, `writer`, `composer`, `crew` retaining `characters`/`jobs`), detects Japanese anime (`is_anime`), and builds `w500` `cover_url`/`profile_url`.
    - **Repository Bulk Lookups (`internal/repository/title.go`)**: `ListByTMDBIDs` (500-ID chunked `t.tmdb_id IN (...)` with `loadTitleRelationsLightChunked`) and `ListByPersonNames` (NFD accent-tolerant `titles.credits` match without pagination caps).
    - **Radar Endpoint (`PersonHandler.GetRadar`, `GET /api/person/{name}`, `ScopeLibraryRead`)**: Validates non-empty trimmed `{name}` (`400`), resolves `pipeline.TMDB()` dynamically and `metadata_language` via `SettingRepository`, caches upstream TMDB responses for `30m` (`tmdb:person:<lang>:<normalized_name>`, no `TagTitles`, never caching errors/unconfigured states), and reconciles live against `readDB` on every request (`(title.Type, *title.TMDBID)` first, merging remaining `ListByPersonNames` matches so AniList-only/manual titles are preserved). Deduplicates `collection` by `title.ID` and `missing` by `(type, tmdb_id)`, computes `PersonRadarStats` (`total_works`, `owned_count`, `completed_count`, `completion_pct`, `rated_count`, `average_rating *float64` or `null`), and returns `200 OK` (`missing: []`) on TMDB unconfigured/unavailable/not-found.
    - **Synchronous `tvdb_id` Resolution (`TitleHandler.Create`, `POST /api/titles`)**: Accepts optional `resolve_external_ids` (`bool`). For `series` with `tmdb_id > 0` and `tvdb_id == nil` when `pipeline.TMDB() != nil`, fetches `/tv/{id}/external_ids` synchronously (5s bounded timeout **outside** any SQLite write transaction, graceful fallback on error) before `FindByExternalID` deduplication and `CreateAndEnrich`. When deduplicating against an existing series still missing `tvdb_id` with `resolve_external_ids: true`, backfills `tvdb_id` (and missing `imdb_id`) via `TitleWriter.Update` inside `WithTxContext` before returning `200 OK`.
    - **Frontend (`PersonTitles.tsx`, `types.ts`, `routes.ts`)**: `PersonRoleFilter` includes `'crew'`; typed DTOs (`PersonProfile`, `PersonRadarStats`, `PersonCollectionItem`, `PersonMissingWork`, `PersonRadarResponse`, `PersonRadarSort`); artist hero (portrait + fallback, localized department, birth/death, bio toggle, TMDB/IMDb profile links), `role="progressbar"` completion gauge, average personal rating, degraded TMDB notices, `?role=` pills (`All`, `Actor`, `Director`, `Writer`, `Composer`, plus dynamic `Crew`) synced via `history.replaceState`, 5 sort modes (`year_desc`, `year_asc`, `rating_desc`, `popularity_desc`, `title_asc`, undated last), split "In My Collection" (`TitleCard`) and "Missing to Discover" (`CoverImage`, `TypeBadge`, `ExternalLinks`), 1-click `+ Plan to Watch` (`UndoSnackbar`), and 1-click `Radarr`/`Sonarr` (`resolve_external_ids: true` -> `ArrPushSheet`).
35. **Opt-In Trusted Reverse-Proxy Authentication (`TRUSTED_PROXY_*`)**:
    - **Fail-Closed Startup Config (`internal/config/config.go`)**: Off by default (`TRUSTED_PROXY_HEADER=""`). When `TRUSTED_PROXY_HEADER` is set, `config.Load()` requires non-empty valid `TRUSTED_PROXY_CIDRS` (rejecting wildcard `/0`) and non-empty `TRUSTED_PROXY_ALLOWED_EMAILS` (decoupled from `GOOGLE_ALLOWED_EMAIL` so `GOOGLE_CLIENT_ID` can remain empty). Optional `TRUSTED_PROXY_LOGOUT_URL` validates relative `/` or `http(s)://` URLs.
    - **Anti-Spoofing & Middleware (`internal/router/router.go`, `internal/middleware/proxy_auth.go`, `auth.go`, `unified_auth.go`)**: `CaptureRawRemoteIP` runs **before** `middleware.RealIP` and stores the raw TCP peer IP in context. `resolveTrustedProxyUser` verifies raw peer IP ∈ `TRUSTED_PROXY_CIDRS`, non-empty `TRUSTED_PROXY_HEADER`, and case-insensitive membership in `TRUSTED_PROXY_ALLOWED_EMAILS` (`403` on unauthorized email from trusted peer; falls through to cookie/`401` on missing header or untrusted peer). `UnifiedAuth` evaluates API keys (`Authorization: Bearer trck_live_...` / `X-Api-Key`) **before** proxy headers and sets both `EmailKey` and `AuthTypeContextKey = "session"` for proxy sessions so `RequireScope` passes.
    - **Handler Locks & Frontend Behavior (`internal/handler/auth.go`, `frontend/src/utils/proxyAuth.ts`, `api.ts`, `app.tsx`, `Login.tsx`, `Setup.tsx`, `Library.tsx`, `AdminAuth.tsx`)**: `GET /api/config` and `GET /api/admin/auth-settings` expose `proxy_auth_enabled` and `proxy_logout_url`; `PublicConfig` forces `setup_required = false` and disables login/Google flags; `Setup`, `Login`, `GoogleCallback`, `Recover`, `ChangePassword`, `RegenerateRecoveryKey`, and `UpdateAuthSettings` return `403` without mutating SQLite `auth_mode`. Frontend `apiFetch` reloads with a `sessionStorage` loop guard on `401` and dispatches `PROXY_FORBIDDEN_EVENT` on `403`; `Setup` routes home instead of `/login`; `Library` uses `proxy_logout_url` or hides the logout button if empty; `AdminAuth` hides Sections 1–3 while keeping API Keys active.

---

## 3. Database Schema Overview
- `titles`: Core media table (`id`, `type: 'movie'|'series'`, `is_anime`, `status: 'watching'|'plan_to_watch'|'completed'|'dropped'`, `series_status: 'returning'|'ended'|'cancelled'|'in_production'`, `match_status: 'confirmed'|'pending_review'|'unconfirmed'`, `year`, `cover_url`, `imdb_id`, `tmdb_id`, `tvdb_id`, `anilist_id`, `simkl_id`, `radarr_id`, `sonarr_id`, `sonarr_deleted_at`, `arr_ignored`, `origin_country`, `total_watch_minutes`, `accent_hex`, `watch_providers`, `personal_notes`, `downloaded_at`, `credits_refreshed_at` [migration 053]).
- `title_names`: Multilingual title aliases (`title_id`, `name`, `language`, `is_primary`).
- `title_genres`: Associated genres per title (`title_id`, `genre`).
- `seasons`: Season entries (`title_id`, `season_number`, `total_episodes`).
- `episodes`: Episode entries (`season_id`, `episode`, `name`, `air_date`, `watched`, `watched_at`, `external_source_id`, `downloaded_at`).
- `watch_events`: Watch history logs (`title_id`, `episode_id`, `source: 'manual'|'jellyfin'|'plex'|'emby'|'simkl'|'backfill'`, `raw_payload`, `created_at`).
- `task_queue`: Asynchronous background jobs (`task_type`: `enrichment`, `refresh`, `cover_fetch`, `anilist_push_season`, `anilist_push_movie`, `radarr_push`, `sonarr_push`, `generate_wrapped`, `sonarr_delete`, `arr_reconcile`, `jellyfin_rating_push`; `payload`, `status: 'pending'|'running'|'sleeping'|'dead'`, `attempts`, `run_at`, `day`, `dedup_key`).
- `match_events`: Match audit trail (`title_id`, `kind`, `detail`, `created_at`).
- `season_external_ids`: Per-part AniList season mappings (`season_id`, `provider: 'anilist'`, `external_id`, `anilist_episode_count`, `anilist_start_date`, `anilist_average_score`, `sort_order`).
- `title_relations`: Side stories, sagas, and franchise relations (`title_id`, `season_id`, `provider: 'anilist'|'tmdb'|'tvdb'`, `external_id`, `relation_type: 'PREQUEL'|'SEQUEL'|'SPIN_OFF'|'SIDE_STORY'|'ALTERNATIVE'|'COLLECTION'`, `format`, `title`, `cover_url`, `year`, `score`, `overview`, `sort_order`).
- `season_audit_dismissals`: Dismissed merge proposals (`source_title_id`, `target_title_id`).
- `wrapped_snapshots`: Immutable annual retrospective snapshots (`year`, `data_json`, `created_at`, migrations 044–046; empty snapshots are purged).
- `api_keys`: Machine-to-machine authentication tokens (`id`, `name`, `key_hash`, `key_prefix`, `scopes`, `created_at`, `last_used_at`, `revoked_at`, migration 049).
- `title_names_fts` & `title_names_trigram_fts`: FTS5 full-text search index tables on `title_names.name` (`unicode61 remove_diacritics 2` for prefix search, and `tokenize='trigram'` for fuzzy typo and substring matching, migration 051).
- `jellyfin_exclusions`: Ignored Jellyfin `external_source_id` entries (`id`, `external_source_id`, `title_name`, `title_type`, `tmdb_id`, `imdb_id`, `created_at`, migration 054) skipped during Jellyfin unwatched sync and inbound webhooks.
- `title_shares`: Revocable public single-title share tokens (`id`, `title_id` FK ON DELETE CASCADE, `token`, `token_hash` UNIQUE, `token_prefix`, `created_at`, `revoked_at`, migration 055).
- `settings`: Key-value config store (`admin_username`, `admin_password_hash`, `admin_recovery_key_hash`, `auth_mode`, `jwt_secret`, `tmdb_api_key`, `tvdb_api_key`, `gemini_api_keys`, `anilist_client_id`, `anilist_client_secret`, `anilist_token`, `anilist_token_invalid`, `radarr_url`, `radarr_external_url`, `radarr_api_key`, `sonarr_url`, `sonarr_external_url`, `sonarr_api_key`, `prowlarr_url`, `prowlarr_api_key`, `jellyfin_url`, `jellyfin_api_key`, `jellyfin_user_id`, `jellyfin_webhook_secret`, `plex_webhook_secret`, `arr_webhook_secret`, `webhook_secret`, `vapid_public_key`, `vapid_private_key`, `vapid_subject`, `push_subscription`, `notif_public_url`, `notif_ntfy_*`, `notif_webhook_*`, `notif_discord_*`, `notif_gotify_*`, `notif_telegram_*`, `notif_media_downloaded`, `metadata_language`, `enabled_watch_providers`, `saga_chronological_next_up`, `auto_open_imdb_on_rate`, `ical_group_same_day`, `calendar_token`, `refresh_job_progress`, notification preferences). Sessions use signed JWT in HTTP cookies.

---

## 4. API Endpoints Map
- `GET /api/health` : Health check endpoint.
- `GET /api/config` : Pre-auth public configuration (Google Client ID, VAPID, Auth Mode, Setup status, `proxy_auth_enabled`, `proxy_logout_url`, Metadata Language, Enabled Watch Providers, Saga Chronological Next Up).
- `POST /api/auth/setup` : Initial admin account setup & emergency recovery key generation (`403` when `proxy_auth_enabled`).
- `POST /api/auth/login` : Local password login (Bcrypt, constant-time, rate-limited; `403` when `proxy_auth_enabled`).
- `POST /api/auth/google` : OAuth Google authentication callback (`403` when `proxy_auth_enabled`).
- `POST /api/auth/recover` : Emergency recovery with key (`TRCK-...`) & auto-regeneration (`403` when `proxy_auth_enabled`).
- `POST /api/auth/change-password` : Authenticated password change & auto-regeneration (`403` when `proxy_auth_enabled`).
- `POST /api/auth/recovery-key/regenerate` : Regenerate emergency recovery key (`403` when `proxy_auth_enabled`).
- `POST /api/auth/logout` : Clear JWT auth cookie.
- `GET /api/admin/api-keys` : List all configured labeled API keys.
- `POST /api/admin/api-keys` : Generate labeled API key with granular scopes.
- `POST /api/admin/api-keys/{id}/revoke` : Revoke active API key.
- `DELETE /api/admin/api-keys/{id}` : Permanently delete API key.
- `GET /api/covers/{filename}` : Cached cover image loader (also `/covers/{filename}`).
- `GET /api/titles` : List titles with status/type/genre/person/role (`all|actor|director|writer|composer`, `400` on invalid `role`)/country filtering, sorting, pagination.
- `GET /api/titles/{id}` : Full title entity with names, seasons, episodes, cast, external IDs.
- `POST /api/titles` : Create title (supports manual input, direct URL matching, and optional `resolve_external_ids` for synchronous TMDB TV `tvdb_id`/`imdb_id` resolution & dedup backfill).
- `POST /api/titles/batch` : High-throughput bulk title ingestion (up to 100 items, 2MB cap, local regex URL parsing, deduplication, 201 Created vs 200 OK partial success).
- `PATCH /api/titles/{id}` : Update status, rating, match status, type, anime flag, arr ignored, or personal notes.
- `DELETE /api/titles/{id}` : Delete title and cascaded relations.
- `POST /api/titles/{id}/rematch` : Rematch title with external IDs or title type.
- `PUT /api/titles/{id}/external-ids` : Explicitly overwrite external IDs.
- `POST /api/titles/{id}/merge` : Merge source title into target title with optional season offset.
- `POST /api/titles/{id}/ignore` : Delete title and record its `external_source_id` in `jellyfin_exclusions` (`library:delete` scope).
- `POST /api/titles/{id}/refresh` : Trigger metadata re-fetch for a single title (supports `?sync=true` for synchronous execution).
- `GET /api/titles/{id}/history` : Detailed watch event history for title (grouped sessions with per-event `id`, `source`, `created_at`).
- `POST /api/titles/{id}/rewatch` : Record a manual rewatch on a `completed` title (`movie`, `series`, `season`, or `episode` scope + optional `watched_at`, `ScopeLibraryWrite`).
- `PATCH /api/titles/{id}/history/{eventID}` : Update a watch event timestamp (`created_at`) and recalculate episode/title watch bounds (`ScopeLibraryWrite`).
- `DELETE /api/titles/{id}/history/{eventID}` : Delete a watch event, revert episode/series status if sole event (movies keep `completed`), recalculate stats, and return undo snapshot (`ScopeLibraryWrite`).
- `POST /api/titles/{id}/history/restore` : Restore a deleted watch event from snapshot, recompute episode/title watch stats & completion status (`ScopeLibraryWrite`).
- `GET /api/tmdb/search` : Search TMDB for movie or TV titles (supports `type=all` / `type=multi`).
- `GET /api/anilist/search` : Search AniList for anime titles with posters and metadata.
- `GET /api/titles/resolve` : Resolve external metadata from direct URL (IMDb, TMDB, TVDB, AniList).
- `GET /api/titles/continue-watching` : List in-progress titles with progress ratios, streaming providers, next unwatched episode, and saga smart next-up sequel suggestions (`is_saga_next_up`, `saga_source_title`, `saga_source_id`).
- `GET /api/titles/upcoming` : List series with upcoming air dates.
- `GET /api/calendar.ics` : Public token-secured RFC 5545 iCalendar feed (`?token=...`, groups same-day episodes of the same series by default via `ical_group_same_day`).
- `GET /api/calendar/events` : List calendar events for in-app month/week/list views.
- `GET /api/calendar/token` : Get active calendar token and subscription URLs.
- `POST /api/calendar/token/regenerate` : Rotate calendar secret token.
- `GET /api/titles/review-count` : Badge count for unconfirmed/pending review titles.
- `POST /api/titles/batch-delete` : Delete multiple titles in a single transaction.
- `POST /api/titles/batch-status` : Update status for multiple titles.
- `PATCH /api/titles/{titleID}/episodes/{episodeID}` : Toggle watched state (triggers AniList push & auto-completion check).
- `POST /api/titles/{titleID}/episodes/batch-watch` : Batch mark episodes watched or unwatched (`watched: false`) with watch time recalculation and AniList sync.
- `POST /api/titles/{titleID}/seasons/{seasonID}/anilist` : Add per-season AniList ID mapping (supports `seasonID <= 0` to auto-provision Season 1).
- `DELETE /api/titles/{titleID}/seasons/{seasonID}/anilist/{externalID}` : Remove AniList ID mapping.
- `PUT /api/titles/{titleID}/seasons/{seasonID}/anilist/order` : Reorder multi-part AniList season mappings.
- `GET /api/genres` : List genres with counts.
- `GET /api/people` : Search cast & crew across `titles.credits` (`?search=...&limit=...`, `ScopeLibraryRead`, accent-tolerant NFD matching, cached under tag `titles`).
- `GET /api/person/{name}` : Person filmography radar (`ScopeLibraryRead`, `400` on blank name; resolves TMDB profile & deduplicated `combined_credits` cached `30m` without `TagTitles`, reconciles live against `readDB`, computes `completion_pct`/`average_rating`, degrades cleanly with `200 OK` when TMDB is unconfigured/unavailable/unmatched).
- `GET /api/countries` : List origin countries with counts.
- `GET /api/settings` : User and app settings (including `saga_chronological_next_up`, `auto_open_imdb_on_rate`, `enabled_watch_providers`, AniList and push status).
- `GET /api/anilist/auth` : Generate AniList OAuth authorize URL.
- `POST /api/anilist/token` : Save AniList OAuth access token.
- `DELETE /api/anilist/token` : Disconnect AniList integration.
- `GET /api/admin/auth-settings` & `PUT /api/admin/auth-settings` : Get/update auth mode (`google`, `password`, `hybrid`) and read `proxy_auth_enabled` / `proxy_logout_url` (`PUT` returns `403` when `proxy_auth_enabled`).
- `GET /api/admin/system-settings` & `PUT /api/admin/system-settings` : Read/update system settings in SQLite (returns `app_version`, masked secrets, integration flags, `saga_chronological_next_up`, `auto_open_imdb_on_rate`, `ical_group_same_day`) and trigger client hot-reload.
- `POST /api/admin/system-settings/test/{service}` : Test connection for TMDB, TVDB, Gemini, Radarr, Sonarr, Prowlarr.
- `POST /api/admin/system-settings/vapid/generate` : Auto-generate fresh NIST P-256 VAPID keypair.
- `GET /api/admin/counts` : Total library titles and queued items for admin navbar badge.
- `GET /api/admin/diagnostics` : SQLite/WAL sizes & `PRAGMA` page stats, cover/backup inventories, `cache.Stats()`, `Scheduler.JobStatuses()`, and recent `/api/client-errors` ring buffer (`JWTAuth`).
- `GET /api/admin/tasks` : List background queue tasks and dead tasks.
- `POST /api/admin/tasks/{id}/retry` : Retry a dead task.
- `DELETE /api/admin/tasks/{id}` : Delete individual task.
- `POST /api/admin/tasks/batch-delete` : Bulk delete tasks.
- `GET /api/admin/notifications` & `PUT /api/admin/notifications` : Notification trigger preferences.
- `POST /api/admin/notifications/test` : Dispatch a localized test notification to a single channel (`webpush`, `ntfy`, `webhook`, `discord`, `gotify`, `telegram`) with optional unsaved form overrides.
- `GET /api/admin/arr` & `PUT /api/admin/arr` : Radarr & Sonarr configuration.
- `POST /api/admin/arr/reconcile` : Enqueue Radarr/Sonarr library & episode availability reconciliation.
- `POST /api/admin/system-settings/test/jellyfin` : Test Jellyfin API connection.
- `POST /api/admin/jellyfin/sync-ratings` : Sync Trackarr ratings to Jellyfin (supports `dry_run`).
- `POST /api/admin/jellyfin/sync-movies` : Backwards-compatible unwatched movie-only sync from Jellyfin (JWTAuth only; supports `{"dry_run": bool}`).
- `POST /api/admin/jellyfin/sync-unwatched` : Trigger inbound unwatched movie & series sync from Jellyfin (`JWTAuth` only; supports `{"dry_run": bool}`).
- `POST /api/admin/jellyfin/catchup-watched` : Manual-only idempotent catchup of already-watched Jellyfin movies and episodes (`JWTAuth` only; defaults `dry_run` to `true` when omitted; returns `JellyfinWatchedCatchupSummary` + bounded `preview_items`).
- `GET /api/admin/jellyfin/exclusions` : List all ignored Jellyfin exclusions (`JWTAuth`).
- `DELETE /api/admin/jellyfin/exclusions/{id}` : Remove a Jellyfin exclusion so future syncs/webhooks can re-import the item (`JWTAuth`).
- `POST /api/admin/refresh-all` : Start or resume full library metadata refresh in background (accepts `?restart=true`).
- `GET /api/admin/refresh-all/status` : Get real-time library refresh progress (`status`, `processed_titles`, `total_titles`, `current_title`).
- `POST /api/admin/refresh-all/cancel` : Cancel or pause running library refresh job.
- `GET /api/admin/export/json` : 1-Click lossless JSON v2 library backup download.
- `GET /api/admin/export/sqlite` : 1-Click compacted SQLite snapshot (`VACUUM INTO`) download.
- `GET /api/admin/export/csv` : 1-Click spreadsheet CSV library export download.
- `GET /api/admin/export/trakt` : 1-Click Trakt.tv sync JSON export download.
- `GET /api/admin/backups`, `POST /api/admin/backups/run`, `GET/DELETE /api/admin/backups/{filename}`, `POST /api/admin/backups/{filename}/restore` : Automated daily backup vault management & dry-run JSON restore.
- `GET /api/events` : Real-time Server-Sent Events stream (`playback.changed`, `title.mutated`, `refresh.progress`, `counts.changed`).
- `POST /api/auth/sessions/revoke-all` & `GET/POST/DELETE /api/auth/passkey*` : JWT `token_version` revocation and WebAuthn Passkeys (blocked when trusted proxy auth is active).
- `POST /api/admin/system-settings/test/ai` : Unified AI provider connectivity test (Gemini, Ollama, OpenAI-compatible).
- `POST /api/admin/import` : Upload and import backup archive (.zip, .gz, .json, .csv) with dry-run support (`?dry_run=true|false`).
- `GET /api/admin/season-audit` : Scan duplicate movie/series and split-season groups across all match statuses and return consolidation proposals (`title_type`, `source_match_status`, `target_match_status`, `merge_mode`).
- `POST /api/admin/season-audit/accept` : Execute direct duplicate merge (`season_number <= 0` or movie) or split-season attachment (`400` on cross-type mismatch) and delete source title.
- `POST /api/admin/season-audit/dismiss` : Dismiss duplicate/season proposal.
- `POST /api/push/subscribe` & `DELETE /api/push/subscribe` : Web Push subscription registration.
- `POST /api/webhook/jellyfin/{secret}` : Ingest Jellyfin `PlaybackStop` (scrobble), `PlaybackStart` (live companion), `UserDataSaved` (inbound rating ingestion with 1–10 scale coercion and AniList sync trigger), and `ItemAdded` (auto-add missing movies/series as `plan_to_watch`).
- `POST /api/webhook/plex/{secret}` : Ingest Plex `media.scrobble` (clears active session), `media.rate` (1–10 rating), & `media.play` / `media.resume` / `media.stop`.
- `GET /api/playback/active` : Active media playback session (204 No Content if idle, 200 OK with session payload).
- `POST /api/webhook/arr/{secret}` : Ingest Radarr & Sonarr download/upgrade/delete webhooks (`MovieFileDelete`, `MovieDelete`, `EpisodeFileDelete`, `SeriesDelete`).
- `GET /api/arr/{app}/rootfolder` & `GET /api/arr/{app}/qualityprofile` : Proxy Radarr/Sonarr root folders and quality profiles.
- `GET /api/arr/title/{id}` & `PUT /api/arr/title/{id}` : Check Arr library status (including Sonarr `status`, `episode_file_count`, `total_episode_count`, `size_on_disk`, and `seasons[]`) and edit quality profile / root folder / monitored flag.
- `GET /api/arr/activity` : Live Radarr/Sonarr queue items (reconciled to `title_id`) and `/api/v3/health` warnings (`arr:read` scope, 4s timeout, 15s memory cache, graceful per-app degradation).
- `DELETE /api/arr/title/{id}` : Delete movie from Radarr or series from Sonarr (`delete_files`, `add_import_exclusion`, defaulting to `true`), clearing `radarr_id`/`sonarr_id`, `titles.downloaded_at`, and `episodes.downloaded_at` (plus setting/clearing `sonarr_deleted_at` per `add_import_exclusion`) while preserving watch status/notes/history (`arr:write` scope).
- `PUT /api/arr/title/{id}/seasons/{seasonNumber}` : Toggle `monitored` on a single Sonarr season (`{"monitored": bool}`, `seasonNumber >= 0`) and return updated `ArrTitleDetails` (`arr:write` scope).
- `POST /api/arr/title/{id}/search` : Trigger immediate `MoviesSearch` (Radarr) or `SeriesSearch` (Sonarr) command via `/api/v3/command` (`arr:write` scope).
- `POST /api/arr/push/{id}` : Push title to Radarr/Sonarr download queue (clears matching import exclusions).
- `POST /api/arr/queue/{id}/push` : Push title from queue directly to Radarr / Sonarr.
- `GET /api/releases` & `POST /api/releases/add` : Browse/search (`?q=`) Prowlarr releases feed with deterministic `ReleaseQuality` metadata and 1-click import.
- `GET /api/share/{token}` : Public unauthenticated endpoint (rate-limited, 60s `Cache-Control`) returning `PublicSharedTitle` whitelist DTO (excludes `personal_notes`, watch history/dates/status, and `*arr` fields).
- `GET /api/titles/{id}/share`, `POST /api/titles/{id}/share`, `DELETE /api/titles/{id}/share` : Query, create (idempotent), or revoke a title's public share link.
- `GET /api/admin/shares` & `DELETE /api/admin/shares/{id}` : List active share links with title metadata and revoke by ID (`JWTAuth`).
- `GET /api/stats` : Return library metrics, genre distribution, top actors, directors, writers & composers (top 10 each), streaks, and fun stats with filters (`timeframe=all|year|30d`, `year=YYYY`, `media_type=all|movie|series|anime`).
- `GET /api/stats/wrapped` : Annual retrospective stats (overview, category tops, release tops, rewatch champion, top cast/genres, and Gemini AI persona).
- `GET /api/stats/wrapped/archives` : List all archived Wrapped snapshots.
- `POST /api/stats/wrapped/generate` : Force generation and persistence of Wrapped snapshot for a given year.
- `GET /api/stats/activity` : Paginated feed of watch activity events.
- `GET /api/match-events` : Audit trail of auto-matches.

---

## 5. Development Workflow
- Execute commands via `Makefile`: `make up`, `make down`, `make test`, `make test-front`, `make lint`, `make lint-front`, `make build`, `make build-mcp`, `make jellyfin-sync-ratings`.
- Live rebuild on frontend changes: Run `make test-front` then `touch main.go`.
