# AniList Sync & Multi-Part Seasons Specification

[← Back to Index](../INDEX.md)

---

## Architecture & Source Files
- Relations & Prequel Traversal: `internal/service/matching/anilist_relations.go`
- Client & GraphQL: `internal/service/matching/anilist*.go` (`GetViewerMediaList` via `queryAuthenticatedJSON`)
- State Push Service: `internal/service/anilist_push.go` (`AniListPushService`, shared `flagAniListTokenInvalid`)
- Sync & Coverage Service: `internal/service/anilist_sync.go` (`AniListSyncService`)
- Admin HTTP Handler: `internal/handler/admin_anilist.go` (`AdminAniListHandler`, `mw.JWTAuth` routes under `/api/admin/anilist/*`)
- Season Mapping HTTP Handler: `internal/handler/season_external.go` (`SeasonExternalHandler`: `SpanPreview`, `AddAniListID`, `RemoveAniListID`, `ReorderAniList`)
- Notifications: `internal/service/notifications/types.go` (`EventAniListTokenExpired`), `internal/service/notif_i18n.go` (`FormatAniListTokenExpired`)
- Repository: `internal/repository/season.go` (`ListWithProgressByTitleID`), `internal/repository/season_external_ids.go`, `internal/repository/title_relation*.go`, `internal/repository/anilist_coverage.go`, `internal/repository/task_writer.go` (`EnqueueResult`)
- Refresh Workers: `internal/service/background_tmdb.go` (slicing guard), `internal/service/background_anilist.go` (per-`external_id` deduplication)
- Task Handlers: `internal/service/task_handlers.go` (`TaskTypeAniListPushSeason`, `TaskTypeAniListPushMovie`)
- Frontend Components & Pages: `frontend/src/pages/Admin.tsx`, `frontend/src/pages/AdminAniList.tsx`, `frontend/src/components/SeasonAniListStrip.tsx`, `frontend/src/components/SeasonSideStories.tsx`, `frontend/src/components/FranchiseRelationsSection.tsx`, `frontend/src/components/RematchSheet.tsx`

## Franchise Relations & Side Stories (`title_relations`)
Database table: `title_relations` (Migration 042, PK: `id`, Unique: `title_id, provider, external_id`):
- Connects anime series to their chronological side stories, movies, OVAs, and spin-offs discovered via AniList `relations.edges`.
- Relations attached to a specific season part are stored with `season_id` (rendering in-line at the end of the parent season).
- Non-series relations (e.g. standalone movies or franchise spin-offs) are surfaced in the dedicated "Univers & Franchise" section.
- Resolves local library matches dynamically (`matched_title_id`) via `titles.anilist_id` / `tmdb_id` / `tvdb_id`, with a duplicate-free fallback to `season_external_ids` (`provider = 'anilist'`, preferring the current title on shared IDs) so merged seasons are recognized; self-referential relations (`matched_title_id == title_id`) are hidden in `TitleDetailBento` and `FranchiseRelationsSection`.
- **Safe Sequel Attach Flow (`GET /api/titles/resolve`, `POST /api/titles/{titleID}/seasons/attach-anilist`)**: `EvaluateSuggestedParent` (`internal/service/title_parent.go`) inspects AniList `PREQUEL` chains only for `series` entries not yet linked in `season_external_ids`. It rejects any conflicting TMDB/TVDB/IMDb ID or any unshared own external ID, returning `suggested_parent` (`shared_ids` or `anilist_sequel` when no external IDs exist yet). `Validate.tsx` presents an explicit two-choice confirmation card (attach to Season N vs add as a separate title), and the attach endpoint re-validates target series type and cross-title ID conflicts inside a transaction.

## AniList Season Chain Traversal
`AniListClient.ResolveSeasonChain(ctx, id)` resolves the root franchise series by traversing `PREQUEL` edges:
- **Formats**: `TV` and `ONA` entries increment the season ordinal counter unless they are detected as consecutive parts/cours of the same season (`isSameSeasonContinuation`, e.g. *Part 2*, *Cour 2*, *Part II*). `MOVIE`, `OVA`, and `SPECIAL` are traversed without incrementing ordinal.
- **Edge Selection**: `pickPrequel` prefers `TV` > `ONA` > other `ANIME` edges.
- **Guards**: Cycle detector fails on revisited node; maximum traversal depth is capped at 25 (`maxChainDepth`).
- **Return Type**: `SeasonChain{RootID, RootTitle, SeasonNumber, PartNumber, IsRoot, RootIsSeries}`.

## Season Auto-Attach Matrix (`decideSeasonAction`)
Pure function in `internal/service/taskqueue.go`:

| Input Condition | Action Taken | Rationale |
|---|---|---|
| `chain == nil` | `legacy` | Fallback to IMDb ID collision |
| `chain.IsRoot` | `legacyRoot` | Root franchise entry (offset 0, season 1) |
| `!chain.RootIsSeries` | `none` | Never attach a TV series to a movie/special root |
| `parentByIDs != nil` | `mergeInto parentByIDs` at `SeasonNumber-1` | Matches parent via shared IMDb/TMDB ID |
| `parentByRoot != nil` AND has own external IDs | `none` | Distinct franchise spin-off (e.g. Dragon Ball Z) |
| `parentByRoot != nil` AND has NO own external IDs | `mergeInto parentByRoot` at offset | Anonymous sequel merged into parent series |
| No parent found AND has own external IDs | `none` | Standalone entry |
| No parent found AND has NO own external IDs | `createRoot` | Creates parent container then merges |

## Multi-Part Seasons Model (`season_external_ids`)
Database table: `season_external_ids` (Migration 027, PK: `season_id, provider, external_id`):
- Supports split-cour anime seasons (N→1, e.g. *Attack on Titan Final Season Part 1 + Part 2*) and shared multi-season entries (1→N, e.g. one 366-episode AniList ID linked across S1–S16) with no schema migration required.
- **Columns**: `season_id`, `provider` (always `'anilist'`), `external_id`, `anilist_episode_count`, `anilist_start_date`, `anilist_average_score`, `sort_order`.
- **Deterministic Ordering**: `ORDER BY (sort_order IS NULL), sort_order, (anilist_start_date IS NULL), anilist_start_date, external_id`.

## State Derivation & Push Protocol
`AniListPushService.PushSeasonState(ctx, seasonID)`:
1. Calls `tokenOrSkip`, then loads `season` (`GetWithProgress`), title-wide AniList mappings (`ListPartsForTitle`), and title-wide season progress (`SeasonRepository.ListWithProgressByTitleID`, ordered `season_number ASC`). Returns `nil` when `seasonID` has no AniList parts.
2. Groups deduplicated **non-S0** (`season_number > 0`) seasons per `external_id` (`groupNonSpecialSeasonsByExternalID`), excluding Season 0 specials from aggregation.
3. **Mixed-part guard**: if a season has `len(parts) > 1` and any part is shared across `>= 2` non-S0 seasons, logs a warning (`season_id`, `title_id`) and returns `nil` without pushing.
4. **Shared 1→N path (`pushSharedSeasonState`)** — when `len(parts) == 1` and `len(seasonsByExternalID[parts[0].ExternalID]) >= 2`:
   - Parses `mediaID` as `int64` (warns and returns `nil` on parse error).
   - If `part.EpisodeCount == nil`, calls `GetAnimeDetails` **once** and persists `UpdatePartMeta` across every shared non-S0 season (plus the triggering `seasonID` itself if absent, e.g. S0), logging and continuing on per-row persistence errors.
   - Sums `WatchedEpisodes` and `TotalEpisodes` across non-S0 shared seasons only, tracking `anyUnsynced := ss.TotalEpisodes == 0`.
   - Computes `effectiveTotal`: `*part.EpisodeCount` if `> 0`, else `summedTotal` if `!anyUnsynced`, else `0` (unknown — prevents premature `COMPLETED` when any shared season is unsynced).
   - Calls `DeriveSeasonState(title.Status, effectiveTotal, totalWatched)`, clamps `progress` to `effectiveTotal` when `status == "COMPLETED" && effectiveTotal > 0 && progress > effectiveTotal`, pushes `title.MyRating` only when `ShouldPushRating(status) && title.MyRating != nil`, and sends one `SaveMediaListEntry` (preserving HTTP `401` `flagAniListTokenInvalid` behavior).
5. **Single-season / N→1 split-cour path** — when no part is shared across `>= 2` non-S0 seasons (including S0 + S1 sharing an ID):
   - Backfills missing part counts for `seasonID` (reloading `ListParts` after backfill to preserve start-date ordering), loads `WatchedEpisodeNumbers`, and calls `DerivePartStates(titleStatus, parts, watched, seasonTotal)`.
   - Walks parts in sort order. Part *i* covers episodes `(cum, cum + anilist_episode_count]`. The final part absorbs any remaining episodes beyond known counts.
   - Derives per-part status: all episodes in range watched → `COMPLETED`; dropped + unfinished in range → `DROPPED`; partial in range → `CURRENT`; 0 episodes watched + title is planning → `PLANNING`.
   - Pushes score **only** if status is `COMPLETED` or `DROPPED` (`ShouldPushRating`).
6. On HTTP `401`, `flagAniListTokenInvalid` atomically sets `settings.anilist_token_invalid = 'true'` inside a short `WithTxContext` transaction and suppresses subsequent pushes until re-authenticated.

## 1→N Multi-Season Span Support
- **TMDB Episode Slicing Guard (`internal/service/background_tmdb.go`)**: Inside `refreshSeriesFromTMDB`'s Season 1 anime slicing block (`tmdbSeason.SeasonNumber == 1 && len(tmdbEpisodes) > 0 && maxPTSeasonNum > 1`), counts distinct `seasonID`s per `external_id` across `partsBySeason` and skips overriding `epCount` with `*parts[0].EpisodeCount` whenever `count > 1`, preserving TMDB's per-season slicing.
- **Refresh Deduplication (`internal/service/background_anilist.go`)**:
  - `refreshAniListSeasonScores` sorts `seasonIDs`, groups them by `external_id`, skips non-numeric mappings without waiting on `s.limiter`, calls `GetAnimeDetails` and `s.limiter.Wait` **once** per unique `external_id`, negative-caches fetch errors within the title run, and persists `UpdatePartMeta` on every season in the group (logging per-row errors without aborting remaining rows).
  - `refreshAniListRelations` sorts `seasonIDs` and tracks `queriedExternalIDs` separately from `seenExternal` (relation nodes), checking `!queriedExternalIDs` in both the per-season loop and the root `title.AniListID` fallback (alongside `!seenExternal`), marking IDs queried before error handling so failures are negative-cached within the run, and waiting on `s.limiter` once per actual HTTP call.
- **Span Preview (`GET /api/titles/{titleID}/seasons/{seasonID}/anilist/span-preview?anilist_id={id}`)**: Registered under `ScopeLibraryRead` with `mw.RateLimit(ctx, 30, time.Minute)` in `internal/router/router.go`, wired with `SetReadDB(readDB)` and `SetAniListClient(anilistClient)` (falling back to `writeDB` only when `readDB == nil` in standalone tests).
  - Guards `nil` client (`400`), parses `titleID > 0`, numeric `seasonID`, and `anilist_id > 0` (`400`).
  - Returns `200 { "should_span": false, "exact_match": false, "proposed_seasons": [] }` immediately for `seasonID <= 0` without touching DB or AniList.
  - Verifies `seasonID` belongs to `titleID` via `ListWithProgressByTitleID` before calling AniList (`400` on foreign/unknown season), then early-exits without calling AniList when `targetSeason.SeasonNumber <= 0`, `targetSeason.TotalEpisodes <= 0`, or fewer than 2 non-S0 seasons have `season_number >= targetSeason.SeasonNumber`.
  - Returns `500` on upstream `GetAnimeDetails` error and an empty non-spanning response when `details.Episodes` is nil, `<= 0`, or `<= targetSeason.TotalEpisodes`.
  - Walks consecutive non-S0 seasons `>= targetSeason.SeasonNumber`: stops before `TotalEpisodes <= 0` (`stopped_reason: "incomplete_seasons"`), stops before a non-target season mapped to any different AniList ID (`"already_mapped"`), flags same-ID seasons with `already_linked: true` (still accumulating episodes), and stops when `cumulative >= targetEps` (`"matched"`) or at the last season (`"end_of_seasons"`). Sets `should_span: true` only when at least one additional unlinked season is proposed, and `exact_match: cumulative == targetEps`.
- **Validated Batch Link (`POST /api/titles/{titleID}/seasons/{seasonID}/anilist`)**: Requires `titleID > 0`, uses a `4096`-byte JSON limit, rejects non-numeric or `<= 0` `anilist_id` (normalizing via `strconv.FormatInt`), accepts optional `season_ids[]` (forbidden when `seasonID <= 0`, max `100` raw entries, elements `> 0`, deduplicated preserving order and excluding primary `seasonID`), validates ownership of both primary and extra seasons inside one `WithTxContext` transaction (unwrapping `*httputil.APIError` outside `WithTxContext` so rejections return `400` with zero rows written), stamps all rows via `SeasonExternalIDWriter.Add`, and calls `EnsureAnimeAndAniListIDBySeason` and `EnqueueAniListSeasonPush` once for the primary `seasonID` (no `dedup_key` change on `task_queue`).
- **Inline 3-Action Confirmation (`frontend/src/components/RematchSheet.tsx`)**: Skips `span-preview` when `seasonID <= 0`, target season is S0 or unsynced (`total_episodes <= 0`), `res.episodes` is null/`<= season.total_episodes`, or no later non-S0 season exists. When `should_span === true && proposed_seasons.length >= 2`, displays an inline confirmation view inside `RematchSheet`'s single `BottomSheet` (no nested modal) showing the proposed range (`S{first}–S{last}`), cumulative vs. AniList episode count, already-linked labels, localized `stopped_reason`/`exact_match` note, and 3 buttons: **Link S{first}–S{last}** (`POST` with `season_ids`), **Link S{season} only** (`POST` without `season_ids`), and **Cancel**. Falls back to single-season `POST` on preview error or `should_span: false`, intercepts `BottomSheet` `onClose` (backdrop, `Escape`, `popstate`) via `useLayoutEffect`-synced refs to cancel confirmation without closing `RematchSheet`, keeps `pendingSpan` open with `ErrorBanner` on `POST` error, and resets `pendingSpan`/`spanError` when `open` becomes `false` or `seasonID` changes.

## Token Expiry Alert & Admin Status Badge
`flagAniListTokenInvalid(ctx, writeDB, settings, notifier, log)` in `internal/service/anilist_push.go` is shared by `AniListPushService` and `AniListSyncService` (on HTTP `401` during `GetViewerMediaList`):
1. Reads `settings.anilist_token_invalid` inside a short `database.WithTxContext` transaction (`sql.ErrNoRows` treated as not invalid; other read errors propagated) and sets it to `"true"`.
2. Records `shouldNotify := prev != "true"`.
3. Strictly **after** commit, if `shouldNotify && notifier != nil`, dispatches `notifications.WithEvent(ctx, notifications.EventAniListTokenExpired)` (`"anilist_token_expired"`) with localized FR/EN copy from `FormatAniListTokenExpired` (no token/secret values) and deep link `/admin/anilist`. Delivery errors are logged as warnings and swallowed so callers preserve their invalid-token return behavior.
4. Repeated `401` responses while `anilist_token_invalid` is already `"true"` emit zero duplicate notifications. Reconnecting via `AniListAuthHandler.SaveToken` deletes `anilist_token_invalid`, enabling a future `false -> true` transition to notify once again.
5. `cmd/serve.go` wires `anilistPushSvc.SetNotifier(notifDispatcher)`. `GET /api/admin/counts` exposes `anilist_token_invalid` (`bool`, nil-safe on `h.settings == nil`), and `Admin.tsx` renders an amber warning badge (`.badgeStatus.warning`) with `--status-warn` card accent on the AniList card when `true`.

## Authenticated Viewer List Client (`GetViewerMediaList`)
`matching.AniListClient.GetViewerMediaList(ctx, accessToken)` (`internal/service/matching/anilist_sync.go`) uses internal `queryAuthenticatedJSON` (`internal/service/matching/anilist.go`):
- Rejects blank/whitespace tokens before issuing any HTTP request.
- Sends `Authorization: Bearer <accessToken>`, returns `TokenInvalidError{}` on HTTP `401` without logging or wrapping the token, and returns `fmt.Errorf("AniList GraphQL error: ...")` whenever `len(gqlResp.Errors) > 0`.
- Queries `Viewer { id }`, then paginates `MediaListCollection(userId, type: ANIME, chunk, perChunk: 500)` up to `20` chunks (`mediaListMaxChunks`) while `hasNextChunk` is `true`.
- Requests `score(format: POINT_100)` (float) and rounds to `ScoreRaw` (`0..100`).
- Deduplicates across lists by `mediaId`, preferring non-custom lists (`isCustomList: false`) and newer `updatedAt` on ties.

## Mapping Coverage, Bulk Push & Inbound Catch-Up (`AniListSyncService`)
All three operations live in `internal/service/anilist_sync.go` and are exposed exclusively under `mw.JWTAuth` (never `UnifiedAuth` / API keys) via `internal/handler/admin_anilist.go`:
- **`GET /api/admin/anilist/coverage`** (`AniListCoverageRepository.GetAniListCoverage`, limit `200`): returns exact SQL counts (`mapped_anime_count`, `missing_seasons_count`, `missing_movies_count`) and non-nil capped item lists (`missing_seasons`, `missing_movies`) ordered by display name (and `season_number` for seasons). Non-anime titles are excluded.
- **`POST /api/admin/anilist/push-all`** (`PushAllToAniList`): rejects missing token (`ErrAniListNotConfigured` -> `400`) and invalid token (`ErrAniListTokenInvalid` -> `409`). Enqueues `anilist_push_season` (`dedup_key = "anilist_push_season:<seasonID>"`) per distinct mapped season and `anilist_push_movie` (`dedup_key = "anilist_push_movie:<titleID>"`) per mapped anime movie in one transaction via `TaskWriter.EnqueueResult` (using `UPDATE ... RETURNING id` for sleeping wakeups and `RowsAffected()` on `INSERT OR IGNORE` so stale `LastInsertId()` values are never reported).
- **`POST /api/admin/anilist/sync-inbound`** (`SyncInboundFromAniList`): accepts optional `{ "dry_run": bool }` (max 4096 bytes, defaults `dry_run` to `true` when omitted). Maps `scoreRaw <= 0` to `nil`, else `clamp(round(scoreRaw/10), 1, 10)`; maps `COMPLETED -> completed`, `CURRENT|REPEATING|PAUSED -> watching`, `DROPPED -> dropped`, `PLANNING -> plan_to_watch`; maps `MOVIE -> movie` and `TV|TV_SHORT|ONA|OVA|SPECIAL -> series` (ignoring `MUSIC` / unknown formats). Fetches `GetViewerMediaList` strictly **outside** any SQLite transaction; on `TokenInvalidError`, triggers `flagAniListTokenInvalid` and returns `409`. Other upstream `*matching.APIError` or `fetch anilist media list:` failures sanitize into `502` without logging or returning raw response bodies or tokens.
  - **Dry-run (`dry_run: true`)**: zero DB writes; returns exact counts and up to `50` `preview_items`.
  - **Movies (existing)**: matched by `anilist_id` (skipped if local `type != 'movie'`). Only advances status (`plan_to_watch -> watching|completed|dropped`, `watching -> completed|dropped`), never downgrades `completed` or overwrites `dropped`, never overwrites non-nil `my_rating`, inserts `watch_events` (`source = 'backfill'`) on transition to `completed` only if `CountByTitleID == 0`, and recalculates watch stats.
  - **Series / Seasons (existing)**: looks up via `FindSeasonByAniListID` first and offsets episodes by preceding parts in `ListParts(seasonID, 'anilist')` (skips safely if any preceding part has `nil` or non-positive (`<= 0`) `EpisodeCount`); falls back to `FindByExternalID` on `series` (Season 1, offset `0`, `StampIfEmpty` on apply). Marks only unwatched/missing episodes (never unmarks), inserts `backfill` watch events only when an episode has `0` events, recalculates stats, preserves non-nil `my_rating`, and never enqueues outbound `anilist_push_*` tasks.
  - **New anime (unmatched)**: creates with `is_anime = true`, `match_status = 'confirmed'`, `match_source = 'anilist_sync'`, `my_rating = incomingScore`, English/Romaji aliases, Season 1 + `StampIfEmpty` for series, `backfill` watch events, and a deduplicated `enrichment` task (`LockedIDs: [LockAniList]`, `PreserveMatch: true`, `dedup_key = "enrich_anilist_<titleID>"`). Each title applies in its own short `WithTxContext`, so repeated runs are idempotent (`0` created, `0` episodes marked, `0` ratings added).
