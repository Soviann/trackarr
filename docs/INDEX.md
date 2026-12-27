# Trackarr Documentation Index

Trackarr's documentation is organized by audience so humans and AI assistants can jump straight to what they need. All active docs are written in **English**.

---

## For Users

| Guide | What it covers |
|---|---|
| [Overview & Scope](user/overview.md) | What Trackarr does, PWA installation, shortcuts, badge counter, and core highlights |
| [User Guide](user/user-guide.md) | UI walkthrough (Library, Calendar, Stats, Wrapped, Title Detail, Search, Filters, Batch Add, Shares, shortcuts) & troubleshooting |
| [Integrations & Webhooks](user/integrations.md) | Jellyfin, Plex, AniList, Radarr/Sonarr/Prowlarr, multi-channel notifications, Quiet Hours, and watch providers |

## For Self-Hosters & Operators

| Guide | What it covers |
|---|---|
| [API Setup & Credentials](ops/api-setup.md) | Obtaining keys for TMDB, TVDB, Gemini AI, AniList, *arr Stack, and Trackarr API keys / MCP |
| [Deployment & Updates](ops/deployment.md) | Docker Compose, Watchtower, `update.sh`, bare-metal systemd, reverse proxy (with SSE), env vars, topology diagram, and troubleshooting |
| [Maintenance & Operations](ops/maintenance.md) | Web UI export/import, online SQLite backups, daily cron, Dependabot, CI/CD, and CLI commands |

## For Developers

| Guide | What it covers |
|---|---|
| [Codebase Map & Patterns](patterns.md) | Concise File Map (`path \| role \| pointer`), `topic → doc` routing, and repo conventions |
| [API Reference](dev/api-reference.md) | Single authoritative list of all Trackarr `/api/*` endpoints (plus upstream *arr calls) |
| [Database Model & SQLite WAL](dev/database-model.md) | Schema, ER diagram, reader/writer separation, `TitleWriter.Merge`, and transaction invariants |
| [Matching Pipeline & AI](dev/matching-pipeline.md) | 5-step resolution engine and Gemini AI verification |
| [AniList Sync & Multi-Parts](dev/anilist-sync.md) | Prequel trees, season/span mapping, token expiry alerts, coverage gaps, and GraphQL sync |
| [Arr Stack Integration](dev/arr-integration.md) | Radarr/Sonarr proxy, queue management, quality profiles, and deletion workflows |
| [Background Jobs & Task Queue](dev/background-jobs.md) | 24h refresh ticker, credits catch-up, async SQLite task queue, retry policies, and shutdown |
| [Native Go MCP Server](dev/mcp-server.md) | Model Context Protocol server (`trackarr-mcp`) for Claude Desktop, Cursor, and Antigravity |

## For AI Assistants

| Guide | What it covers |
|---|---|
| [AGENTS.md](../AGENTS.md) | Universal rules, Docker-first Makefile commands, coding/i18n/commit standards |
| [LLM Cross-Cutting Invariants](ai/llm.md) | Compact invariant card for AI sessions (SQLite, caching, security, UI, testing) |

## Archive

Historical snapshots kept for reference (not active guides):
- [Changelog Archive (v0.44.0 – v1.39.x)](archive/changelog-2026-08-to-12.md)
- [Q4 2026 Evolution Roadmap](archive/roadmap-2026-q4.md)
- [2026 Design Revamp Roadmap](archive/roadmap-design-revamp.md)
