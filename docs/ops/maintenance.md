# Maintenance, CI/CD & Operations

[← Back to Index](../INDEX.md)

This document outlines ongoing maintenance, automated dependency updates, CI/CD pipelines, and local database operations.

---

## 📑 Table of Contents
1. [Automated Dependency Management (Dependabot)](#1-automated-dependency-management-dependabot)
2. [CI/CD GitHub Actions Workflows](#2-cicd-github-actions-workflows)
3. [Database Backup & Safe Restore](#3-database-backup--safe-restore)
4. [Built-in CLI Maintenance Commands](#4-built-in-cli-maintenance-commands)
5. [In-Memory Read Cache Performance & Invalidation](#5-in-memory-read-cache-performance--invalidation)
6. [Diagnostics Center (`/admin/diagnostics`)](#6-diagnostics-center-admindiagnostics)

## 1. Automated Dependency Management (Dependabot)

Trackarr uses GitHub Dependabot to keep Go modules, npm packages, Docker bases, and GitHub Actions up to date:
- **Weekly Version Updates**: Routine minor/patch updates are grouped weekly into consolidated PRs (`applies-to: version-updates`).
- **Immediate Security Alerts**: Security vulnerabilities (CVE/GHSA) immediately trigger dedicated standalone Pull Requests.

---

## 2. CI/CD GitHub Actions Workflows

- **Continuous Integration (`.github/workflows/ci.yml`)**:
  - Backend Go unit tests (`make test`) with in-memory SQLite and FTS5.
  - Backend linting (`golangci-lint`).
  - Frontend unit tests and production Vite compilation (`make test-front`).
  - Frontend type checks (`tsc`).
- **Multi-Arch GHCR Release (`.github/workflows/release.yml`)**:
  - Builds and publishes `linux/amd64` and `linux/arm64` Docker images to GitHub Container Registry on every Git tag push (`v*`).
- **Dependabot Auto-Merge (`.github/workflows/dependabot-auto-merge.yml`)**:
  - Automatically merges green Dependabot PRs using squash merge.
- **Dependabot Antigravity Fix (`.github/workflows/dependabot-antigravity-fix.yml`)**:
  - Automated diagnostic and resolution workflow for failing dependency PRs.
- **Private Daemon Routines**:
  - Weekly documentation & i18n audits and feature proposal routines run via the private monitoring daemon (previously `.github/workflows/weekly-*.yml`), preserving repository privacy and dispatching directly into the agent workspace.

---

## 3. Database Backup & Safe Restore

### 1-Click Web UI Export & Import (Recommended):
From **Admin ➔ Backup & Data Management** (`/admin/backups`):
- **Direct 1-Click Exports**:
  - `Full JSON` (`/api/admin/export/json`): Complete library archive with titles, seasons, episodes, ratings, and watch dates.
  - `SQLite Snapshot` (`/api/admin/export/sqlite`): Compacted point-in-time SQLite database snapshot generated via `VACUUM INTO`.
  - `Spreadsheet CSV` (`/api/admin/export/csv`): Spreadsheet export compatible with Excel, Google Sheets, and Numbers.
  - `Trakt.tv Sync` (`/api/admin/export/trakt`): Structured JSON sync format compatible with Trakt.tv and Simkl.
- **Universal Drag & Drop Import**:
  - Accepts `.zip`, `.gz`, `.json.gz`, `.json`, and `.csv` files from Trackarr, Simkl, Trakt, IMDb, and Letterboxd.
  - Opens a mandatory **Dry-Run Preview** (`BottomSheet`) before writing anything. The preview shows the detected format label (`BackupSummaryResult.format`: `Trackarr JSON v2`, `Simkl`, `Trackarr CSV`, `IMDb CSV`, `Letterboxd CSV`, or `Letterboxd ZIP`) along with total, to-create, skipped, and error counts.
  - **CSV Normalization**: Strips an optional leading UTF-8 BOM and matches column headers case-insensitively with `TrimLeadingSpace` and `LazyQuotes`.
  - **IMDb CSV**: Detected when headers include `const`, `title type`, `your rating`, and `date rated`. Rows with a valid `tt...` IMDb ID import as `confirmed` (`match_source = "imdb_csv"`) and queue a background metadata enrichment task after commit (`PreserveMatch: true`); missing or malformed IDs fall back to `pending_review` without enrichment. Valid `Your Rating` (`1..10`) or `Date Rated` (`YYYY-MM-DD` or RFC3339) values mark the title `completed` and advance `last_watched_at` without fabricating `watch_events`; unrated and undated rows import as `plan_to_watch`. Unrecognized title types or empty titles (after falling back to `Original Title`) increment the error count. Existing titles matched by IMDb ID or name/type/year are skipped unchanged.
  - **Letterboxd CSV & ZIP**: Detected by the `letterboxd uri` header. Multi-file ZIP exports merge `watched.csv`, `ratings.csv`, `watchlist.csv`, and `reviews.csv` (case-insensitive filenames, nested folders supported) and ignore other files such as `diary.csv`. Entries merge by Letterboxd URI (or `name|year` fallback), with `watched`, `ratings`, or `reviews` overriding `watchlist` to `completed`. Half-star ratings convert to Trackarr's 1–10 scale via `round(rating * 2)`, clamped to `[1, 10]` (empty, non-positive, `NaN`, `Inf`, and non-numeric values are ignored). Review text is capped at 10,000 runes and saved to `personal_notes` on new titles; on existing matched titles, a review only fills `personal_notes` when the local note is `NULL` or whitespace-only and never overwrites an existing note (matched titles still count under `skipped`). All Letterboxd rows import as movies with `match_status = pending_review`, `match_source = "letterboxd"`, and `arr_ignored = true`, deduplicated by name and year without queueing enrichment.
  - **ZIP Safety Limits**: Extraction stays in memory and ignores directories, dotfiles, and `__MACOSX/` segments. Archives are capped at `1000` entries, `50 MB` per entry, and `100 MB` aggregate extracted size. `SimklBackup.json` still takes priority over Letterboxd CSVs, which in turn take priority over generic `.json` and `.csv` entries.

### Online SQLite WAL Backup (CLI):
SQLite in WAL mode supports online backups without shutting down Trackarr:
```bash
# Inside container or host with sqlite3 CLI
sqlite3 /data/trackarr.db ".backup '/data/trackarr-backup.db'"
gzip /data/trackarr-backup.db
```

### Restoring a Backup:
```bash
# 1. Stop Trackarr container
docker compose down

# 2. Clean temporary WAL/SHM files
rm -f ./data/trackarr.db-wal ./data/trackarr.db-shm

# 3. Restore database file
gunzip -c /path/to/backup.db.gz > ./data/trackarr.db

# 4. Start Trackarr
docker compose up -d
```

### Automated Background Maintenance & WAL Checkpoint:
Trackarr runs an automatic daily maintenance cycle at 04:30 (and during scheduled passes):
- **Automated Daily Backups**: Writes compressed `.db.gz` and `.json.gz` snapshots to `<dataDir>/backups/` (`WriteAutomatedBackups`) with 7-day rolling retention.
- **Dead Tasks Pruning**: Purges dead tasks from `task_queue` whose `updated_at` is older than 14 days, preventing queue table bloating.
- **Passive WAL Checkpoint**: Executes `PRAGMA wal_checkpoint(PASSIVE)` to fold committed WAL pages back into the main database file without blocking in-flight reads or transactions.

---

## 4. Built-in CLI Maintenance Commands

The `trackarr` binary includes emergency maintenance subcommands (database migrations run automatically on startup):
```bash
# Emergency Password Reset (or pass TRACKARR_ADMIN_PASSWORD env var)
docker exec -t trackarr trackarr reset-password --password="MyNewPassword"

# Backfill Poster Accent Colors
docker exec -t trackarr trackarr backfill-accents --force

# Verify Binary Version & Build Metadata
docker exec -t trackarr trackarr version

# Historical Backup Import (Simkl CLI; web UI also supports IMDb and Letterboxd)
docker exec -t trackarr trackarr import --dry-run /path/to/backup.zip

# Outbound Jellyfin Rating Sync (with dry run)
docker exec -t trackarr trackarr sync-jellyfin-ratings --dry-run
```

---

## 5. In-Memory Read Cache Performance & Invalidation

Trackarr embeds a thread-safe (`sync.RWMutex`) in-memory read cache (`internal/cache/cache.go`) designed for minimal memory consumption (< 5–10 MB RAM) on low-power NAS devices and mini-PCs:
- **Cached High-Frequency Read Endpoints**: `/api/titles/continue-watching`, `/api/titles/upcoming`, `/api/stats`, `/api/calendar/events`, `/api/genres`, `/api/people`, `/api/countries`, and `/api/titles/review-count`. Upstream TMDB discovery endpoints also cache only the raw TMDB payload without `TagTitles` so local library writes never trigger extra TMDB requests while live SQLite reconciliation stays instant: `/api/person/{name}` (`30m`), `/api/titles/{id}/recommendations` (`6h`), and `/api/discover/trending` (`1h`).
- **Bounded Capacity & Safety TTL**: Configured with a default limit of `256` entries (FIFO eviction) and a `5-minute` safety TTL.
- **Deterministic Post-Commit Invalidation**: Any write transaction (via `database.WithTxContext` and `TitleWriter`, `EpisodeWriter`, `SeasonWriter`, etc.) marks active transactions dirty with domain tags (`titles`, `stats`, `calendar`). On successful commit, all related cache entries are atomically evicted. If a write rolls back or errors out, cache entries remain intact.
- **Operational Benefits**: Eliminates passive SQLite disk reads on dashboard browsing and mobile polling while guaranteeing 100% read-after-write consistency.

---

## 6. Diagnostics Center (`/admin/diagnostics`)

The **Diagnostics Center** (`GET /api/admin/diagnostics` + `GET /api/arr/activity`) gives a live snapshot of Trackarr's internal health without SSH or container logs, along with targeted controls to act on issues:
- **SQLite & Storage**: Main database and WAL journal sizes, `PRAGMA page_count` / `freelist_count`, cached cover count/bytes, and recent automated backups in `<dataDir>/backups/`.
- **In-Memory Read Cache**: Live entry count, capacity, hits, misses, evictions, invalidations, and hit rate (`cache.Stats()`).
- **Scheduled Jobs**: Last run timestamp, duration, status (`ok`, `error`, or `skipped`), summary, and last error (`Scheduler.JobStatuses()`). The five allowlisted jobs (`covers_fetch`, `extended_credits`, `jellyfin_unwatched`, `maintenance`, `metadata_refresh`) stay visible before their first run with a *Never run* badge and a *Run* button (`POST /api/admin/scheduler/{job}/run`, cookie/trusted-proxy `JWTAuth` only, `202` when started, `409` alert if already running). Other jobs such as `covers_cleanup` remain read-only.
- **Recent Browser Errors**: Bounded in-memory ring buffer of the last 50 sanitized frontend errors reported via `/api/client-errors`.
- **Live `*arr` Queue, Health & NAS Disk Space**: Reachability, `/api/v3/health` warnings, deduplicated mount gauges from `/api/v3/diskspace` (amber warning below 15% free, red critical below 5%), and active Radarr/Sonarr downloads reconciled to local Trackarr titles. Each queue item has a *Remove* button that opens a confirmation drawer (`DELETE /api/arr/queue/{app}/{queueID}`, `arr:write`) with *remove from download client* enabled by default and *blocklist* disabled by default.

