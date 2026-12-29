# Trackarr API Reference

Single authoritative map of Trackarr's HTTP routes registered in `internal/router/router.go` (plus legacy `/covers/{filename}`).
Upstream Radarr/Sonarr `/api/v3/*` calls are documented separately in [arr-integration.md](arr-integration.md).

- **Authentication**: Browser sessions use HTTP-only signed JWT cookies (`JWTAuth`). Programmatic access uses labeled API keys with granular scopes (`library:read`, `library:write`, `library:delete`, `arr:read`, `arr:write`, etc.).
- **Error contract**: JSON errors with standard HTTP status codes; external upstream errors are sanitized (no raw secrets/tokens).

---

## Health, Config & Auth

| Method | Path | Handler | Notes |
|---|---|---|---|
| GET | `/api/health` | `handler.Health` | Health check |
| GET | `/api/config` | `auth.PublicConfig` | Pre-auth public config (Google Client ID, VAPID, auth mode, setup status, proxy flags, metadata language, watch providers, `saga_chronological_next_up`) |
| POST | `/api/auth/setup` | `auth.Setup` | Initial admin account setup & recovery key generation (`403` in proxy mode) |
| POST | `/api/auth/login` | `auth.Login` | Bcrypt constant-time login, rate-limited (`403` in proxy mode) |
| POST | `/api/auth/google` | `auth.GoogleCallback` | Google OAuth callback (`403` in proxy mode) |
| POST | `/api/auth/recover` | `auth.Recover` | Emergency recovery key (`TRCK-...`) & auto-regeneration (`403` in proxy mode) |
| POST | `/api/auth/change-password` | `auth.ChangePassword` | Authenticated password change (`403` in proxy mode) |
| POST | `/api/auth/recovery-key/regenerate` | `auth.RegenerateRecoveryKey` | Rotate recovery key (`403` in proxy mode) |
| POST | `/api/auth/logout` | `auth.Logout` | Clear JWT cookie |
| POST | `/api/auth/sessions/revoke-all` | `auth.RevokeAllSessions` | Increment `token_version` to invalidate all JWT sessions (`403` in proxy mode) |
| POST | `/api/auth/passkey/login/begin` | `passkeys.*` | Begin WebAuthn passkey login (singular `passkey`; blocked in proxy mode) |
| POST | `/api/auth/passkey/login/finish` | `passkeys.*` | Finish WebAuthn passkey login (singular `passkey`; blocked in proxy mode) |
| POST | `/api/auth/passkey/register/begin` | `passkeys.*` | Begin WebAuthn passkey registration (singular `passkey`; blocked in proxy mode) |
| POST | `/api/auth/passkey/register/finish` | `passkeys.*` | Finish WebAuthn passkey registration (singular `passkey`; blocked in proxy mode) |
| GET / DELETE | `/api/auth/passkeys` / `/api/auth/passkeys/{id}` | `passkeys.*` | List or delete registered WebAuthn passkeys (plural `passkeys`; blocked in proxy mode) |

## Library, Titles, Episodes & Watch History

| Method | Path | Handler | Notes |
|---|---|---|---|
| GET | `/api/titles` | `titles.List` | Paginated list with status/type/genre/person/role (`all\|actor\|director\|writer\|composer`)/country filters |
| POST | `/api/titles` | `titles.Create` | Create title (optional `resolve_external_ids` for sync TMDB TV ID backfill) |
| POST | `/api/titles/batch` | `titles.BatchCreate` | Bulk create up to 100 items (2 MB cap, URL regex parsing, dedup) |
| GET | `/api/titles/review-count` | `titles.ReviewCount` | Pending review / unconfirmed count |
| GET | `/api/titles/resolve` | `titles.Resolve` | Preview metadata from external URL (IMDb, TMDB, TVDB, AniList) |
| GET | `/api/titles/continue-watching` | `library.ContinueWatching` | In-progress titles, progress ratios, providers, next episode & saga next-up |
| GET | `/api/titles/upcoming` | `library.Upcoming` | Upcoming air dates |
| POST | `/api/titles/batch-delete` | `titles.BatchDelete` | Bulk delete in one transaction |
| POST | `/api/titles/batch-status` | `titles.BatchStatus` | Bulk status update |
| GET | `/api/titles/{id}` | `titles.GetByID` | Full title DTO (names, seasons, episodes, cast, external IDs) |
| PATCH | `/api/titles/{id}` | `titles.Update` | Update status, rating, match status, type, anime flag, `arr_ignored`, notes |
| DELETE | `/api/titles/{id}` | `titles.Delete` | Delete title and cascaded relations |
| GET | `/api/titles/{id}/recommendations` | `discover.GetRecommendations` | Similar TMDB recommendations (`6h` cache, live `readDB` reconciliation, `library:read`) |
| POST | `/api/titles/{id}/ignore` | `titles.Ignore` | Delete title and add `external_source_id` to `jellyfin_exclusions` (`library:delete`) |
| POST | `/api/titles/{id}/rematch` | `titles.Rematch` | Rematch with external IDs / type and re-enrich |
| PUT | `/api/titles/{id}/external-ids` | `titles.SetExternalIDs` | Overwrite external IDs |
| POST | `/api/titles/{id}/merge` | `titles.Merge` | Merge source title into target (optional season offset) |
| POST | `/api/titles/{id}/refresh` | `titles.RefreshOne` | Force metadata refresh (`?sync=true` for synchronous execution) |
| GET | `/api/titles/{id}/history` | `history.Get` | Watch event history (grouped sessions + individual events) |
| POST | `/api/titles/{id}/rewatch` | `history.Rewatch` | Manual rewatch (`movie\|series\|season\|episode`, `library:write`) |
| PATCH | `/api/titles/{id}/history/{eventID}` | `history.UpdateEvent` | Update watch event timestamp & recompute bounds (`library:write`) |
| DELETE | `/api/titles/{id}/history/{eventID}` | `history.DeleteEvent` | Delete watch event, return undo snapshot (`library:write`) |
| POST | `/api/titles/{id}/history/restore` | `history.RestoreEvent` | Restore deleted watch event from snapshot (`library:write`) |
| PATCH | `/api/titles/{titleID}/episodes/{episodeID}` | `episodes.ToggleWatched` | Toggle watched state (triggers AniList push & auto-completion) |
| POST | `/api/titles/{titleID}/episodes/batch-watch` | `episodes.BatchMarkWatched` | Bulk mark watched/unwatched (`32768`-byte body limit, `2000`-ID cap, `500`-ID SQL chunking) |

## AniList Season Mapping & OAuth

| Method | Path | Handler | Notes |
|---|---|---|---|
| GET | `/api/titles/{titleID}/seasons/{seasonID}/anilist/span-preview` | `seasonExternal.SpanPreview` | Preview 1→N AniList span candidates (`library:read`, `30/min` limit, `readDB`) |
| POST | `/api/titles/{titleID}/seasons/attach-anilist` | `seasonExternal.AttachAniListToSeasonNumber` | Attach AniList sequel ID to a specific `season_number` (`1..100`, creates season if absent, rejects movies & cross-title conflicts) |
| POST | `/api/titles/{titleID}/seasons/{seasonID}/anilist` | `seasonExternal.AddAniListID` | Attach AniList ID (or batch `season_ids[]`, max 100, `4096`-byte body; provisions S1 if `seasonID <= 0`) |
| DELETE | `/api/titles/{titleID}/seasons/{seasonID}/anilist/{externalID}` | `seasonExternal.RemoveAniListID` | Detach AniList part |
| PUT | `/api/titles/{titleID}/seasons/{seasonID}/anilist/order` | `seasonExternal.ReorderAniList` | Reorder multi-part AniList mappings |
| GET | `/api/anilist/search` | `anilistSearch.Search` | Search AniList anime |
| GET | `/api/anilist/auth` | `anilistAuth.Authorize` | Generate AniList OAuth URL |
| POST | `/api/anilist/token` | `anilistAuth.SaveToken` | Store AniList OAuth token |
| DELETE | `/api/anilist/token` | `anilistAuth.Disconnect` | Disconnect AniList |

## Discovery, People, Genres, Countries & Calendar

| Method | Path | Handler | Notes |
|---|---|---|---|
| GET | `/api/tmdb/search` | `tmdbSearch.Search` | Search TMDB (`type=movie\|tv\|all\|multi`) |
| GET | `/api/discover/trending` | `discover.GetTrending` | Weekly TMDB trending (`?type=all\|movie\|series\|anime`, `1h` cache, `library:read`) |
| GET | `/api/genres` | `genres.List` | Genres with counts |
| GET | `/api/countries` | `titles.Countries` | Origin countries with counts |
| GET | `/api/people` | `people.Search` | Accent-tolerant search across `title_credits` (`library:read`, cached `titles`) |
| GET | `/api/person/{name}` | `personRadar.GetRadar` | TMDB filmography radar reconciled live against `readDB` (`30m` cache, `library:read`) |
| GET | `/api/calendar.ics` | `calendarHandler.ServeICS` | Public token-secured RFC 5545 iCal feed (`?token=...`) |
| GET | `/api/calendar/events` | `calendarHandler.GetEvents` | In-app calendar events |
| GET | `/api/calendar/token` | `calendarHandler.GetToken` | Active iCal token & URLs |
| POST | `/api/calendar/token/regenerate` | `calendarHandler.RegenerateToken` | Rotate iCal token |

## Shares, Media Covers, Stats, Wrapped & Events

| Method | Path | Handler | Notes |
|---|---|---|---|
| GET | `/api/share/{token}` | `share.GetPublicShare` | Public whitelisted single-title DTO (60s cache, rate-limited; no notes/history/*arr fields) |
| GET / POST / DELETE | `/api/titles/{id}/share` | `share.*` | Get (`204` if none), idempotently create, or revoke title share |
| GET | `/api/covers/{filename}` | `covers.Serve` | Cached cover image (legacy alias: `GET /covers/{filename}`) |
| GET | `/api/stats` | `stats.Get` | Library metrics, genre/cast/crew tops, streaks (`timeframe`, `year`, `media_type`) |
| GET | `/api/stats/wrapped` | `stats.GetWrapped` | Annual retrospective & Gemini AI persona |
| GET | `/api/stats/wrapped/archives` | `stats.GetWrappedArchives` | Archived Wrapped snapshots |
| POST | `/api/stats/wrapped/generate` | `stats.RegenerateWrapped` | Force Wrapped snapshot generation & save |
| GET | `/api/stats/activity` | `activity.List` | Paginated watch activity feed |
| GET | `/api/match-events` | `matchEvents.List` | Auto-match audit trail |
| GET | `/api/playback/active` | `playbackHandler.GetActivePlayback` | Active playback session (`204` if idle, `200` with payload) |
| GET | `/api/events` | `eventStreamHandler.ServeSSE` | SSE stream (`playback.changed`, `title.mutated`, `refresh.progress`, `counts.changed`, `notification.created`, `notification.read`) |
| GET | `/api/settings` | `settings.Get` | User/app settings |
| POST | `/api/client-errors` | `clientErrors.Handle` | Client-side error log ring buffer |

## Notifications & Web Push

| Method | Path | Handler | Notes |
|---|---|---|---|
| POST / DELETE | `/api/push/subscribe` | `push.*` | Register / remove Web Push subscription |
| GET | `/api/notifications` | `notificationsHandler.List` | Recent notification log entries (`limit` clamped `1..100`) & `unread_count` (`JWTAuth`) |
| POST | `/api/notifications/read-all` | `notificationsHandler.MarkAllRead` | Mark all read & emit `notification.read` SSE (`JWTAuth`) |
| POST | `/api/notifications/{id}/read` | `notificationsHandler.MarkRead` | Idempotently mark one read (`JWTAuth`) |

## Webhooks & *arr Integration

| Method | Path | Handler | Notes |
|---|---|---|---|
| POST | `/api/webhook/jellyfin/{secret}` | `handler.HandleJellyfin` | `PlaybackStop`, `PlaybackStart`, `UserDataSaved`, `ItemAdded` |
| POST | `/api/webhook/plex/{secret}` | `handler.HandlePlex` | `media.scrobble`, `media.rate`, `media.play` / `resume` / `stop` |
| POST | `/api/webhook/arr/{secret}` | `handler.HandleArr` | Radarr/Sonarr download, upgrade & delete webhooks |
| GET | `/api/arr/{app}/rootfolder` | `arr.ProxyRootFolder` | Proxy Radarr/Sonarr root folders |
| GET | `/api/arr/{app}/qualityprofile` | `arr.ProxyQualityProfile` | Proxy Radarr/Sonarr quality profiles |
| GET / PUT / DELETE | `/api/arr/title/{id}` | `arr.*` | Inspect, update monitoring/profile, or delete from Radarr/Sonarr (`arr:write` for `DELETE`) |
| PUT | `/api/arr/title/{id}/seasons/{seasonNumber}` | `arr.UpdateSeasonMonitoring` | Toggle `monitored` on a single Sonarr season (`arr:write`) |
| POST | `/api/arr/title/{id}/search` | `arr.SearchTitleArr` | Trigger `MoviesSearch` / `SeriesSearch` (`arr:write`) |
| POST | `/api/arr/push/{id}` | `arr.PushToArr` | Push title to Radarr/Sonarr |
| POST | `/api/arr/queue/{id}/push` | `arr.PushToArr` | Push queued item to Radarr/Sonarr |
| GET | `/api/arr/activity` | `arr.GetActivity` | Live queue, health warnings & disk space (`arr:read`, 15s cache) |
| DELETE | `/api/arr/queue/{app}/{queueID}` | `arr.RemoveQueueItem` | Remove queue item (`arr:write`, `remove_from_client=true`, `blocklist=false`) |
| GET | `/api/releases` | `releasesHandler.List` | Prowlarr releases feed (`?q=`) |
| POST | `/api/releases/add` | `releasesHandler.Add` | 1-click title create from release |

## Admin Operations (`JWTAuth`)

| Method | Path | Handler | Notes |
|---|---|---|---|
| GET / POST | `/api/admin/api-keys` | `adminAPIKeys.*` | List or create labeled scoped API keys |
| POST | `/api/admin/api-keys/{id}/revoke` | `adminAPIKeys.Revoke` | Revoke API key |
| DELETE | `/api/admin/api-keys/{id}` | `adminAPIKeys.Delete` | Delete API key |
| GET / PUT | `/api/admin/auth-settings` | `auth.*` | Read/update auth mode (`google`, `password`, `hybrid`; `PUT` `403` in proxy mode) |
| GET / PUT | `/api/admin/system-settings` | `adminSettings.*` | Read/update settings (returns `app_version`, masked secrets, Quiet Hours validation) |
| POST | `/api/admin/system-settings/test/{service}` | `adminSettings.Test*` | Test `tmdb`, `tvdb`, `gemini`, `ai`, `jellyfin`, `radarr`, `sonarr`, `prowlarr` |
| POST | `/api/admin/system-settings/vapid/generate` | `adminSettings.GenerateVAPIDKeys` | Generate NIST P-256 VAPID keypair |
| GET | `/api/admin/counts` | `admin.Counts` | `dead_tasks`, `pending_validations`, `anilist_token_invalid` |
| GET | `/api/admin/diagnostics` | `admin.Diagnostics` | SQLite/WAL stats, covers/backups, cache stats, scheduler status, recent client errors |
| POST | `/api/admin/scheduler/{job}/run` | `admin.RunSchedulerJob` | Run allowlisted job (`covers_fetch`, `extended_credits`, `jellyfin_unwatched`, `maintenance`, `metadata_refresh`; `202` started) |
| GET | `/api/admin/tasks` | `admin.ListTasks` | Inspect background task queue |
| POST | `/api/admin/tasks/{id}/retry` | `admin.RetryTask` | Retry dead task |
| DELETE | `/api/admin/tasks/{id}` | `admin.DeleteTask` | Delete task |
| POST | `/api/admin/tasks/batch-delete` | `admin.DeleteTasksBatch` | Bulk delete tasks |
| POST | `/api/admin/tasks/batch-retry` | `admin.RetryTasksBatch` | Bulk retry dead tasks (max 1000 IDs, `204`) |
| GET / PUT | `/api/admin/notifications` | `admin.*NotificationPrefs` | Notification trigger preferences |
| POST | `/api/admin/notifications/test` | `admin.TestNotificationChannel` | Send test notification (`webpush\|ntfy\|webhook\|discord\|gotify\|telegram`) |
| GET / PUT | `/api/admin/arr` | `admin.*ArrSettings` | Radarr & Sonarr settings |
| POST | `/api/admin/arr/reconcile` | `arr.ReconcileLibrary` | Enqueue *arr availability reconciliation |
| GET | `/api/admin/anilist/coverage` | `adminAniList.Coverage` | Mapping counts & unmapped anime (capped at 200) |
| POST | `/api/admin/anilist/push-all` | `adminAniList.PushAll` | Enqueue deduplicated AniList pushes (`409` if invalid token) |
| POST | `/api/admin/anilist/sync-inbound` | `adminAniList.SyncInbound` | Manual inbound AniList sync (defaults `dry_run: true`) |
| POST | `/api/admin/jellyfin/sync-ratings` | `adminSettings.SyncJellyfinRatings` | Sync ratings to Jellyfin (`dry_run`) |
| POST | `/api/admin/jellyfin/sync-movies` | `adminSettings.SyncJellyfinMovies` | Legacy unwatched movie-only sync (`dry_run`) |
| POST | `/api/admin/jellyfin/sync-unwatched` | `adminSettings.SyncJellyfinUnwatched` | Unwatched movie & series sync (`dry_run`) |
| POST | `/api/admin/jellyfin/catchup-watched` | `adminSettings.CatchupJellyfinWatched` | Manual watched catchup (defaults `dry_run: true`) |
| GET / DELETE | `/api/admin/jellyfin/exclusions` / `/{id}` | `adminSettings.*` | List or remove ignored Jellyfin exclusions |
| POST | `/api/admin/refresh-all` | `admin.RefreshAll` | Start/resume full library refresh (`?restart=true`) |
| GET | `/api/admin/refresh-all/status` | `admin.GetRefreshAllStatus` | Refresh progress & current title |
| POST | `/api/admin/refresh-all/cancel` | `admin.CancelRefreshAll` | Cancel/pause library refresh |
| GET | `/api/admin/export/{json,sqlite,csv,trakt}` | `admin.Export*` | 1-click library backups & exports |
| POST | `/api/admin/import` | `admin.ImportBackup` | Upload & import archive (`.zip`, `.gz`, `.json`, `.csv`; `?dry_run=true\|false`) |
| GET / POST / GET / DELETE | `/api/admin/backups*` | `admin.*AutomatedBackup*` | List, run, download, delete & dry-run restore automated backups |
| GET | `/api/admin/season-audit` | `seasonAudit.List` | Duplicate & split-season merge proposals |
| POST | `/api/admin/season-audit/accept` | `seasonAudit.Accept` | Execute direct merge or season attachment |
| POST | `/api/admin/season-audit/dismiss` | `seasonAudit.Dismiss` | Dismiss proposal |
| GET / DELETE | `/api/admin/shares` / `/{id}` | `share.*` | List or revoke active public shares |
