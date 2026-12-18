# Maintenance, CI/CD & Operations

[← Back to Index](INDEX.md)

This document outlines ongoing maintenance, automated dependency updates, CI/CD pipelines, and local database operations.

---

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
From the **Admin Dashboard** (`/admin` → *Backup & Data Management*):
- **Direct 1-Click Exports**:
  - `Full JSON` (`/api/admin/export/json`): Complete library archive with titles, seasons, episodes, ratings, and watch dates.
  - `SQLite Snapshot` (`/api/admin/export/sqlite`): Compacted point-in-time SQLite database snapshot generated via `VACUUM INTO`.
  - `Spreadsheet CSV` (`/api/admin/export/csv`): Spreadsheet export compatible with Excel, Google Sheets, and Numbers.
  - `Trakt.tv Sync` (`/api/admin/export/trakt`): Structured JSON sync format compatible with Trakt.tv and Simkl.
- **Universal Drag & Drop Import**:
  - Supports `.zip`, `.gz`, `.json.gz`, `.json`, and `.csv` backup files.
  - Features an instant safe **Dry-Run Preview** before committing writes, detailing total items found, new titles to create, existing items to skip, and errors.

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

# Historical Backup Import (Simkl)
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

The **Diagnostics Center** (`GET /api/admin/diagnostics` + `GET /api/arr/activity`) gives a live snapshot of Trackarr's internal health without requiring SSH or container logs:
- **SQLite & Storage**: Main database and WAL journal sizes, `PRAGMA page_count` / `freelist_count`, cached cover count/bytes, and recent automated backups in `<dataDir>/backups/`.
- **In-Memory Read Cache**: Live entry count, capacity, hits, misses, evictions, invalidations, and hit rate (`cache.Stats()`).
- **Scheduled Jobs**: Last run timestamp, duration, status (`ok` / `error`), summary, and last error for each background job (`Scheduler.JobStatuses()`).
- **Recent Browser Errors**: Bounded in-memory ring buffer of the last 50 sanitized frontend errors reported via `/api/client-errors`.
- **Live `*arr` Queue & Health**: Reachability, `/api/v3/health` warnings, and active Radarr/Sonarr downloads reconciled to local Trackarr titles.

