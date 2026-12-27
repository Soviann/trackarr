# Native Go Model Context Protocol (MCP) Server Guide

[← Back to Master Index](../INDEX.md) • [← Back to Codebase Map](../patterns.md)

---

## 🎯 Overview & Architecture

The **Trackarr MCP Server** (`cmd/trackarr-mcp`) is a native Go implementation of the official [Model Context Protocol (MCP)](https://modelcontextprotocol.io/) specification, built using `github.com/mark3labs/mcp-go`.

It allows AI assistants (such as Antigravity, Claude Desktop, and Cursor) and automated agents to securely explore and manage your Trackarr media library over standard input/output (`stdio`) JSON-RPC or Streamable HTTP (`-transport http`).

```
┌─────────────────────────────────┐
│ AI Client (Claude / Antigravity)│
└────────────────┬────────────────┘
                 │ stdio (JSON-RPC) or Streamable HTTP (Bearer auth)
┌────────────────▼────────────────┐
│      trackarr-mcp binary        │
│  (Token compaction & validation)│
└────────────────┬────────────────┘
                 │ HTTP (REST + Bearer API Key)
┌────────────────▼────────────────┐
│      Trackarr Web Service       │
│    (UnifiedAuth + Scopes DB)    │
└─────────────────────────────────┘
```

### Key Highlights
- **Zero Node.js Runtime**: Single compiled Go binary with a tiny memory footprint (~12–15 MB RAM).
- **Stdio Transport Hygiene**: `log.SetOutput(os.Stderr)` is strictly enforced on startup. Diagnostic and informational logs are directed to `stderr`, guaranteeing clean `stdout` framing for JSON-RPC messages.
- **Client-Side Token Compaction**: Tool outputs are pruned and formatted to minimize LLM context usage while preserving critical details (IDs, names, watch progress, external links).
- **Self-Correcting Error Reporting**: API and validation failures return `CallToolResult{IsError: true}` inside the protocol payload rather than terminating the RPC connection, enabling the LLM to inspect errors and self-correct.
- **Scoped API Key Protection**: Authenticates against Trackarr using multi-key API tokens (`trck_live_...`), honoring granular scopes (`library:read`, `library:write`, `library:delete`, `arr:read`, `arr:write`).
- **Streamable HTTP Transport (Opt-In)**: Supports `-transport http` with mandatory `Authorization: Bearer <token>` authentication and a startup guard that refuses non-loopback binds without `-auth-token`.

---

## 🚀 Building & Running

### Build Binary
Compile the binary using the Docker-first development target:
```bash
make build-mcp
```
The compiled executable will be placed in `./tmp/trackarr-mcp`.

### Command Line Flags & Environment Variables

| Flag | Env Var | Default | Description |
|---|---|---|---|
| `-url` | `TRACKARR_URL` | `http://127.0.0.1:8080` | Base URL of the Trackarr server. |
| `-api-key` | `TRACKARR_API_KEY` | *(Required)* | Secret API key token (`trck_live_...`). |
| `-timeout` | `TRACKARR_TIMEOUT` | `30` | HTTP request timeout in seconds. |
| `-transport` | `TRACKARR_MCP_TRANSPORT` | `stdio` | MCP transport mode (`stdio` or `http`). |
| `-listen` | `TRACKARR_MCP_LISTEN` | `127.0.0.1:8090` | HTTP listen address when `-transport http` is active. |
| `-auth-token` | `TRACKARR_MCP_AUTH_TOKEN` | *(Optional on loopback)* | Bearer token required on incoming HTTP MCP requests (required for non-loopback binds). |
| `-version` / `-v` | — | `false` | Print version information to stderr and exit. |

### Streamable HTTP Mode
Start the server over Streamable HTTP (with Bearer auth enforced on all requests):
```bash
./tmp/trackarr-mcp \
  -transport http \
  -listen 127.0.0.1:8090 \
  -auth-token "your-mcp-bearer-token"
```
Non-loopback addresses (such as `0.0.0.0:8090`) are refused at startup unless `-auth-token` (or `TRACKARR_MCP_AUTH_TOKEN`) is configured.

---

## 🔌 Client Configuration

### 1. Antigravity IDE (`~/.gemini/antigravity/mcp/trackarr.json`)
```json
{
  "name": "trackarr",
  "command": "/path/to/trackarr/tmp/trackarr-mcp",
  "env": {
    "TRACKARR_URL": "http://127.0.0.1:8080",
    "TRACKARR_API_KEY": "trck_live_YOUR_64_HEX_CHAR_API_KEY"
  }
}
```

### 2. Claude Desktop (`claude_desktop_config.json`)
```json
{
  "mcpServers": {
    "trackarr": {
      "command": "/path/to/trackarr/tmp/trackarr-mcp",
      "env": {
        "TRACKARR_URL": "http://127.0.0.1:8080",
        "TRACKARR_API_KEY": "trck_live_YOUR_64_HEX_CHAR_API_KEY"
      }
    }
  }
}
```

### 3. Cursor (`.cursor/mcp.json`)
```json
{
  "mcpServers": {
    "trackarr": {
      "command": "/path/to/trackarr/tmp/trackarr-mcp",
      "args": [
        "-url", "http://127.0.0.1:8080",
        "-api-key", "trck_live_YOUR_64_HEX_CHAR_API_KEY"
      ]
    }
  }
}
```

---

## 🛠️ MCP Tools Reference

### 1. Search & Discovery

#### `trackarr_search`
Search movies and series in Trackarr by title, keyword, or external URL.
- **Parameters**:
  - `query` (string, optional): Search keyword, title name, or external URL.
  - `type` (string, optional): `"movie"` or `"series"`.
  - `status` (string, optional): `"plan_to_watch"`, `"watching"`, `"completed"`, `"dropped"`.
  - `limit` (integer, optional, default: 20, max: 100): Results limit.
- **Scope**: `library:read`.

#### `trackarr_get_title`
Fetch complete details for a title by its Trackarr ID, including aliases, overview, genres, seasons, and episodes.
- **Parameters**:
  - `id` (integer, required): Title ID.
- **Scope**: `library:read`.

#### `trackarr_get_continue_watching`
List in-progress series with their next unwatched episode.
- **Parameters**: None.
- **Scope**: `library:read`.

#### `trackarr_resolve_url`
Resolve an external URL (IMDb, TMDb, TVDB, AniList) to check if the title exists in the local library, or extract metadata via the online enrichment pipeline.
- **Parameters**:
  - `url` (string, required): Full URL (e.g. `https://www.imdb.com/title/tt0137523/`).
- **Scope**: `library:read`.

#### `trackarr_get_stats`
Retrieve library statistics (movie count, series count, total watch minutes, episodes watched).
- **Parameters**: None.
- **Scope**: `library:read`.

#### `trackarr_get_upcoming`
Get upcoming episodes and movies from the Trackarr calendar for the next N days.
- **Parameters**:
  - `days` (integer, optional, default: 7, max: 90): Number of days ahead to query.
  - `type` (string, optional, default: `"all"`): Media type filter (`"all"`, `"movie"`, `"series"`, `"anime"`).
- **Scope**: `library:read`.

#### `trackarr_get_calendar`
Get calendar events (movies and TV/anime episodes) for a custom date range. Returns compacted events (omitting `cover_url`, `accent_hex`, `watch_providers`, and `overview`), or `[]` when no events match.
- **Parameters**:
  - `start` (string, optional): Start date in `YYYY-MM-DD` format.
  - `end` (string, optional): End date in `YYYY-MM-DD` format (must be on or after `start` when both are provided).
  - `type` (string, optional): Media type filter (`"all"`, `"movie"`, `"series"`, or `"anime"`). Omitted from the backend query string when empty or `"all"`.
- **Scope**: `library:read`.

#### `trackarr_get_active_playback`
Get the currently active Plex/Jellyfin playback session, or idle status if nothing is playing.
- **Parameters**: None.
- **Scope**: `library:read`.

#### `trackarr_search_people`
Search cast and crew (actors, directors, writers, composers) across the Trackarr library.
- **Parameters**:
  - `search` (string, optional): Person name or partial name.
  - `limit` (integer, optional, default: 20, max: 50): Maximum results to return.
- **Scope**: `library:read`.

#### `trackarr_get_person_radar`
Get a person's filmography radar: bio, library completion stats, owned titles, and missing TMDB works.
- **Parameters**:
  - `name` (string, required): Full name of the person.
- **Scope**: `library:read`.

#### `trackarr_get_recommendations`
Get TMDB recommendations for a library title, reconciled against owned titles. Returns compacted discovery items (omitting `cover_url` and `overview`), or `[]` when none are available.
- **Parameters**:
  - `id` (integer, required): Trackarr title ID (positive integer).
- **Scope**: `library:read`.

#### `trackarr_get_trending`
Get weekly TMDB trending movies, series, and anime, reconciled against the local library. Returns compacted discovery items (omitting `cover_url` and `overview`), or `[]` when empty.
- **Parameters**:
  - `type` (string, optional, default: `"all"`): Media type filter (`"all"`, `"movie"`, `"series"`, or `"anime"`). Omitted from the backend query string when empty or `"all"`.
- **Scope**: `library:read`.

#### `trackarr_get_history`
Get watch history grouped by episode (or movie) for a title, including timestamps and sources.
- **Parameters**:
  - `id` (integer, required): Title ID.
- **Scope**: `library:read`.

#### `trackarr_list_releases`
List recent movie and series releases from Prowlarr indexers.
- **Parameters**:
  - `type` (string, optional): `"movie"` or `"series"`.
  - `query` (string, optional): Search query to filter releases (trimmed and URL-encoded as `?q=`; omitted when empty or whitespace-only).
  - `refresh` (boolean, optional): Force refresh from Prowlarr instead of using cache.
  - `limit` (integer, optional, default: 25, max: 100): Maximum releases to return.
- **Scope**: `library:read`.

---

### 2. Library Modifications & Shares

#### `trackarr_add_title`
Add a single movie or TV series to Trackarr. Automatically deduplicates against existing titles and enqueues background metadata enrichment tasks.
- **Parameters**:
  - `title` (string, optional): Title name.
  - `type` (string, optional): `"movie"` or `"series"`.
  - `year` (integer, optional): Release year.
  - `url` (string, optional): External URL for auto-extraction.
  - `tmdb_id` (integer, optional): TMDb ID.
  - `tvdb_id` (integer, optional): TVDB ID.
  - `imdb_id` (string, optional): IMDb ID.
  - `anilist_id` (integer, optional): AniList ID.
  - `is_anime` (boolean, optional): Whether title is anime.
  - `status` (string, optional): Default `"plan_to_watch"`.
- **Scope**: `library:write`.

#### `trackarr_batch_add`
Ingest up to 100 titles in a single atomic transaction.
- **Parameters**:
  - `items` (array of objects, required): Up to 100 title entries with the fields described in `trackarr_add_title`.
- **Scope**: `library:write`.

#### `trackarr_update_title`
Update properties of an existing title (watch status, rating 0–10, notes, anime flag).
- **Parameters**:
  - `id` (integer, required): Title ID.
  - `status` (string, optional): Watch status.
  - `my_rating` (integer, optional): Rating from 0 to 10.
  - `personal_notes` (string, optional): User review / notes.
  - `is_anime` (boolean, optional): Anime flag.
  - `arr_ignored` (boolean, optional): Sonarr/Radarr sync exclusion.
- **Scope**: `library:write`.

#### `trackarr_set_episode_watched`
Set or toggle the watched state of a TV series episode idempotently. Provide either `episode_id`, `season_number` + `episode_number`, or `next_unwatched=true`.
- **Parameters**:
  - `title_id` (integer, required): Series ID.
  - `episode_id` (integer, optional): Episode ID (optional if `season_number` + `episode_number` or `next_unwatched` is provided).
  - `season_number` (integer, optional): Season number (used with `episode_number`).
  - `episode_number` (integer, optional): Episode number within the season (used with `season_number`).
  - `next_unwatched` (boolean, optional): If `true`, automatically targets the next unwatched episode.
  - `watched` (boolean, required): `true` to mark watched, `false` to mark unwatched.
- **Scope**: `library:write` (also needs `library:read` when resolving by `season_number` + `episode_number` or `next_unwatched=true`).

#### `trackarr_batch_watch_episodes`
Mark multiple episodes of a TV series as watched or unwatched in one request. Returns a compacted title summary. The client rejects payloads exceeding the backend's 32,768-byte JSON limit (and 2,000-ID cap) before sending so callers can split large batches.
- **Parameters**:
  - `title_id` (integer, required): Trackarr series title ID (positive integer).
  - `episode_ids` (array of integers, required): Non-empty array of positive integer episode IDs.
  - `watched` (boolean, required): `true` to mark episodes watched, `false` to mark unwatched.
- **Scope**: `library:write`.

#### `trackarr_record_rewatch`
Record a manual rewatch on a completed movie or series (full series, single season, or single episode).
- **Parameters**:
  - `id` (integer, required): Title ID.
  - `scope` (string, optional): `"movie"`, `"series"`, `"season"`, or `"episode"`.
  - `season_id` (integer, optional): Season ID (required when `scope` is `"season"`).
  - `episode_id` (integer, optional): Episode ID (required when `scope` is `"episode"`).
  - `watched_at` (string, optional): RFC3339 or `YYYY-MM-DD` timestamp.
- **Scope**: `library:write`.

#### `trackarr_refresh_title`
Trigger a metadata refresh for a single title. Async by default (`202 Accepted` returns `{"status": "accepted", "title_id": <id>, "sync": false}`). Setting `sync=true` passes `?sync=true` and waits for completion (`200 OK` returns `{"status": "refreshed", "title_id": <id>, "sync": true, "title": <CompactTitle>}`, omitting `title` if the response body is empty); synchronous refreshes can take up to 30 seconds (matching the default `TRACKARR_TIMEOUT`).
- **Parameters**:
  - `id` (integer, required): Trackarr title ID (positive integer).
  - `sync` (boolean, optional, default: `false`): Wait for refresh completion and return the refreshed compact title.
- **Scope**: `library:write`.

#### `trackarr_manage_share`
Get, create, or revoke a public share link for a title. Raw share tokens and `share_url` values are never logged to stderr or error messages.
- **Parameters**:
  - `id` (integer, required): Trackarr title ID (positive integer).
  - `action` (string, required): `"get"`, `"create"`, or `"revoke"`.
    - `"get"` returns `{"active": false}` on `204 No Content` (not an error) or `{"active": true, "share": <TitleShareDTO>, "share_url": "<url>"}` on `200 OK` (`share_url` omitted for legacy shares without a stored token).
    - `"create"` returns `{"active": true, "share": <TitleShareDTO>, "share_url": "<url>"}` on `200 OK`.
    - `"revoke"` returns `{"active": false, "revoked": true, "title_id": <id>}` on `204 No Content` (or `200 OK`).
- **Scope (split)**: `action="get"` requires `library:read`; `action="create"` and `action="revoke"` require `library:write`.

---

### 3. Deletion & External Integrations

#### `trackarr_delete_title`
Delete a title and its associated seasons, episodes, and watch history from Trackarr. Marked as destructive.
- **Parameters**:
  - `id` (integer, required): Title ID.
- **Scope**: `library:delete`.

#### `trackarr_push_to_arr`
Push a movie or series to Radarr or Sonarr for automated downloading.
- **Parameters**:
  - `id` (integer, required): Title ID.
- **Scope**: `arr:write`.

#### `trackarr_get_arr_status`
Get Radarr/Sonarr status for a specific title (when `title_id` is provided) or live Radarr/Sonarr download queue and health (when omitted).
- **Parameters**:
  - `title_id` (integer, optional): Trackarr title ID.
- **Scope**: `arr:read`.

#### `trackarr_set_sonarr_season_monitoring`
Enable or disable monitoring for a specific season of a series in Sonarr.
- **Parameters**:
  - `title_id` (integer, required): Trackarr series title ID.
  - `season_number` (integer, required): Season number (`0` for specials, `1+` for regular seasons).
  - `monitored` (boolean, required): `true` to monitor, `false` to unmonitor.
- **Scope**: `arr:write`.

#### `trackarr_trigger_arr_search`
Trigger an immediate Radarr `MoviesSearch` or Sonarr `SeriesSearch` for a title.
- **Parameters**:
  - `title_id` (integer, required): Trackarr title ID.
- **Scope**: `arr:write`.

---

### 4. Scope Mapping Summary (27 Tools)

| Tool | Trackarr Endpoint(s) | Required Scope(s) |
|---|---|---|
| `trackarr_search` | `GET /api/titles` | `library:read` |
| `trackarr_get_title` | `GET /api/titles/{id}` | `library:read` |
| `trackarr_get_continue_watching` | `GET /api/titles/continue-watching` | `library:read` |
| `trackarr_resolve_url` | `GET /api/titles`, `GET /api/titles/resolve` | `library:read` |
| `trackarr_get_stats` | `GET /api/stats` | `library:read` |
| `trackarr_get_upcoming` | `GET /api/calendar/events` | `library:read` |
| `trackarr_get_calendar` | `GET /api/calendar/events` | `library:read` |
| `trackarr_get_active_playback` | `GET /api/playback/active` | `library:read` |
| `trackarr_search_people` | `GET /api/people` | `library:read` |
| `trackarr_get_person_radar` | `GET /api/person/{name}` | `library:read` |
| `trackarr_get_recommendations` | `GET /api/titles/{id}/recommendations` | `library:read` |
| `trackarr_get_trending` | `GET /api/discover/trending` | `library:read` |
| `trackarr_get_history` | `GET /api/titles/{id}/history` | `library:read` |
| `trackarr_list_releases` | `GET /api/releases` | `library:read` |
| `trackarr_add_title` | `POST /api/titles/batch` | `library:write` |
| `trackarr_batch_add` | `POST /api/titles/batch` | `library:write` |
| `trackarr_update_title` | `PATCH /api/titles/{id}` | `library:write` |
| `trackarr_set_episode_watched` | `POST /api/titles/{titleID}/episodes/batch-watch` (+ `GET /api/titles/{id}` when resolving episode) | `library:write` (+ `library:read` when resolving) |
| `trackarr_batch_watch_episodes` | `POST /api/titles/{titleID}/episodes/batch-watch` | `library:write` |
| `trackarr_record_rewatch` | `POST /api/titles/{id}/rewatch` | `library:write` |
| `trackarr_refresh_title` | `POST /api/titles/{id}/refresh` | `library:write` |
| `trackarr_manage_share` | `GET` / `POST` / `DELETE /api/titles/{id}/share` | Split: `get` = `library:read`; `create`, `revoke` = `library:write` |
| `trackarr_delete_title` | `DELETE /api/titles/{id}` | `library:delete` |
| `trackarr_get_arr_status` | `GET /api/arr/title/{id}` or `GET /api/arr/activity` | `arr:read` |
| `trackarr_push_to_arr` | `POST /api/arr/push/{id}` | `arr:write` |
| `trackarr_set_sonarr_season_monitoring` | `PUT /api/arr/title/{id}/seasons/{seasonNumber}` | `arr:write` |
| `trackarr_trigger_arr_search` | `POST /api/arr/title/{id}/search` | `arr:write` |

---

## 📦 MCP Resources Reference

Trackarr exposes live read-only MCP resources formatted as JSON:

| URI | Name | Description |
|---|---|---|
| `trackarr://library/summary` | Trackarr Library Summary | Live library stats, media counts, and watch time. |
| `trackarr://continue-watching` | Continue Watching | Active in-progress series and next episodes to watch. |

---

## 💬 MCP Prompts Reference

Trackarr registers reusable MCP prompts that guide AI clients through multi-tool workflows:

| Prompt | Arguments | Workflow |
|---|---|---|
| `nightly_pick` | `mood` (optional), `type` (optional) | Checks active playback, in-progress series, and `plan_to_watch` backlog to recommend 3 picks for tonight. |
| `director_catchup` | `name` (required) | Audits a person's filmography radar against the library and lists missing TMDB works to add or push to `*arr`. |
| `weekly_briefing` | `days` (optional, default `7`) | Summarizes upcoming calendar releases via `trackarr_get_upcoming` (or `trackarr_get_calendar` with explicit `start`/`end` dates and optional `type` filter), live `*arr` download queue/health, and active series progress. |
