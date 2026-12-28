# LLM Cross-Cutting Invariants

Compact technical card for AI agents. Load focused specs only when your task touches that domain:
- **Codebase File Map & Routing**: [docs/patterns.md](../patterns.md)
- **API Routes (single source of truth)**: [docs/dev/api-reference.md](../dev/api-reference.md)
- **Database Schema & `TitleWriter.Merge`**: [docs/dev/database-model.md](../dev/database-model.md)
- **Matching Pipeline & AI**: [docs/dev/matching-pipeline.md](../dev/matching-pipeline.md)
- **AniList Sync & Multi-Parts/Spans**: [docs/dev/anilist-sync.md](../dev/anilist-sync.md)
- ***arr Integration & Queue**: [docs/dev/arr-integration.md](../dev/arr-integration.md)
- **Background Jobs & Scheduler**: [docs/dev/background-jobs.md](../dev/background-jobs.md)
- **MCP Server (`trackarr-mcp`)**: [docs/dev/mcp-server.md](../dev/mcp-server.md)

---

## Stack
- **Backend**: Go 1.26.0 (`go.mod`), `chi` v5, SQLite WAL + FTS5 (`MaxOpenConns=1`), `golang-lru/v2` cache.
- **Frontend**: Preact 11, TypeScript strict, Vite, CSS Modules (`frontend/src/tokens.css`), Zustand, PWA Service Worker (`frontend/public/sw.js`).
- **Build**: Docker-first via `Makefile` (`make test`, `make test-front`, `make lint`, `make lint-front`, `make build`, `make build-mcp`). Never run `go`/`node`/`npm` on host.

---

## Hard Invariants

1. **SQLite Concurrency & Writer Pattern**
   - All SQL lives in `internal/repository/`. Mutations live strictly in `*_writer.go` requiring `*sql.Tx`.
   - **Never nest** `database.WithTx` / `WithTxContext` inside an active tx (deadlock risk on `MaxOpenConns=1`).
   - **Always close `rows`** before issuing nested queries.
   - **Post-commit side effects only**: HTTP calls, webhooks, SSE emits, AniList pushes, and Web Push run **after** tx commit.
2. **In-Memory Read Cache (`internal/cache/`)**
   - Use `database.MarkTxDirty(ctx, tags...)` inside writers; cache invalidation fires deterministically on commit.
   - Never tag upstream transient caches (TMDB trending, recommendations, person radar) with `TagTitles` — reconcile live against `readDB` instead.
   - `notification_log` writes bypass `MarkTxDirty`.
3. **Security & Privacy**
   - Never leak secrets, tokens, or raw upstream bodies in API errors or logs.
   - Public routes (`/api/share/{token}`, `/api/calendar.ics`) use strict DTO whitelists and rate limits.
   - Proxy auth mode (`TRUSTED_PROXY_HEADER` + `TRUSTED_PROXY_CIDRS` + `TRUSTED_PROXY_ALLOWED_EMAILS`) returns `403` on local auth & passkey mutations.
   - `PUBLIC_URL` configures WebAuthn/Passkey origins (`internal/router/router.go:236`).
4. **Batch & API Limits**
   - `POST /api/titles/{titleID}/episodes/batch-watch` accepts `32768`-byte JSON body, `2000`-ID cap, chunked `500`-ID SQL `IN (...)` queries (`cmd/trackarr-mcp` enforces the same `32768`-byte limit).
   - `POST /api/titles/batch` caps at 100 items / 2 MB.
   - `POST /api/admin/tasks/batch-retry` caps at 1000 IDs.
5. **Integrations & Background Work**
   - Scheduler allowlist (`internal/service/scheduler.go`): `covers_fetch`, `extended_credits`, `jellyfin_unwatched`, `maintenance`, `metadata_refresh`.
   - Inbound AniList sync and Jellyfin watched catchup are **strictly manual** (never scheduled) and default `dry_run: true`.
   - Backup/import detected format badge (`admin.importDetectedFormat`) lives in `frontend/src/pages/AdminBackups.tsx`.
6. **Frontend & PWA**
   - All UI copy goes through `useTranslation()` with parity across `frontend/src/i18n/locales/en.ts` and `fr.ts` (`make lint-front` checks `tsc && npm run lint:i18n`).
   - Design tokens live in `frontend/src/tokens.css` (do not statically import legacy `theme.ts`).
   - After `make test-front`, run `touch main.go` so `air` re-embeds `frontend/dist`.
   - Append `?t=$(date +%s)` when testing UI changes in browser to bypass SW cache.
7. **Zero-Leak Repo Rules**
   - Never commit absolute paths, personal names/emails, private domains, IPs, or hardware models. Use `Soviann` / `13745196+Soviann@users.noreply.github.com` and generic placeholders (`example.com`, `localhost`).
