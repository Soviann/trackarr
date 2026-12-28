# Matching Pipeline Specification

[← Back to Index](../INDEX.md)

---

## Architecture & Workflow

```mermaid
graph TD
    A[New Title / Rematch] --> B{Step 1: Plex / Webhook IDs?}
    B -- Found --> C[Confirmed Match]
    B -- None --> D{Step 2: CrossRef DB?}
    D -- Found --> C
    D -- None --> E[Step 3 & 4: Search TMDB / AniList]
    E --> F{Step 5: Gemini AI Verify}
    F -- Confidence High --> C
    F -- Medium / Low / Error --> G[Unconfirmed / Pending Review]
    F -- Gemini Nil --> H[Pending Review]
```

## Source Files
- Pipeline Coordinator: `internal/service/matching/pipeline.go`
- Strategy Implementations: `internal/service/matching/strategy_*.go`
- External Clients: `internal/service/matching/tmdb*.go`, `tvdb*.go`, `anilist*.go`, `ai_provider.go`, `gemini.go`, `openai_compat.go`, `crossref.go`
  - AI calls go through the `AIProvider` interface (`ai_provider.go`), backed by **Google Gemini** (`gemini.go`) or any **OpenAI-compatible / Ollama** `/chat/completions` endpoint (`openai_compat.go`).
- Task Handler: `internal/service/task_enrichment.go`
- URL Parsing: `internal/service/matching/urls.go`

## Matching Steps

| Step | Strategy | Description | Output Source |
|---|---|---|---|
| 1 | `strategy_plexids.go` | Extracts TMDB/IMDb IDs provided in Jellyfin webhook metadata. | `MatchSourcePlexIDs` (`plex_ids`) |
| 2 | `strategy_crossref.go` | Queries `anime-offline-database` by title/slug. | `MatchSourceCrossRef` (`crossref`) |
| 3 | `strategy_tmdb.go` | Textual search against TMDB by title and release year. Disambiguates with AI when multiple candidates exist. | `MatchSourceTMDBSearch` (`tmdb_search`) |
| 4 | `strategy_anilist.go` | GraphQL search against AniList (anime only). | `MatchSourceAniListSearch` (`anilist_search`) |
| 5 | `strategy_gemini_fuzzy.go` | AI fuzzy resolution and verification when search results are ambiguous. | `MatchSourceGeminiFuzzy` (`gemini_fuzzy`) |

## Multi-Candidate AI Disambiguation & Episode Hints

When scrobbling an episode for a series not yet matched in Trackarr:
- Webhooks transmit `EpisodeHints` (Episode name, season number, episode number, episode IMDb ID).
- In TMDB search (`searchTMDB`), when `len(searchResults) > 1` and `p.gemini != nil`:
  - `p.gemini.DisambiguateCandidates` is called with the top candidates (up to 5) alongside the source title, year, and `EpisodeHints`.
  - If Gemini selects a candidate with `ConfidenceHigh` or `ConfidenceMedium`, that candidate's TMDB ID is selected. Otherwise, falls back to `searchResults[0]`.
- In `verifyAndEnrich`: `input.EpisodeHints` are forwarded to `gemini.VerifyMatch` to evaluate whether the scrobbled episode belongs to the candidate series catalog.
- In `repository.TitleRepository.FindByNameAndType`: when `year <= 0`, counts distinct matching titles. If `count > 1`, returns `sql.ErrNoRows` to guard against arbitrary `LIMIT 1` selection when multiple local titles exist, allowing online matching with episode hints to disambiguate.

## Verification & Auto-Confirm Rules

`verifyAndEnrich` in `pipeline.go`:
- **Confidence Constants**: `ConfidenceHigh`, `ConfidenceMedium`, `ConfidenceLow`.
- **Auto-Confirm Policy (Migration 026+)**:
  - When Gemini returns `ConfidenceHigh` AND `MatchSource` is a search strategy (`tmdb_search`, `anilist_search`, `gemini_fuzzy`) AND `PreserveMatch` is `false`:
    - `match_status = confirmed` directly (bypasses `pending_review`).
    - An audit event row `match_events(kind='auto_confirmed')` is recorded in the same transaction.
  - When Gemini returns `ConfidenceMedium` or `ConfidenceLow`, or errors:
    - `match_status = unconfirmed`.
  - When Gemini client is absent (`p.gemini == nil`):
    - `match_status = pending_review`.

## Metadata Fusion
After ID resolution:
- Parallel fetch: TMDB details (`TMDBClient.GetDetails`) + TVDB details (`TVDBClient.GetSeriesDetails`/`GetMovieDetails`).
- Fusion rules:
  - **Overview**: Longest available text.
  - **Genres**: Union of distinct genre names.
  - **Covers**: Priority order: TMDB > TVDB > AniList.
  - **Origin Country**: TMDB `origin_country` (ISO-3166-1 alpha-2) or AniList `countryOfOrigin`.

## Key Invariants
- **`year` and `release_date`**: Populated **strictly during enrichment** (`buildEnrichmentUpdate` in `task_enrichment.go`), **NEVER** modified during routine refresh (`BackgroundService.refreshTitle`). If a title has `year=0`, trigger a rematch (`POST /api/titles/{id}/rematch`).
- **Seasons creation**: Seasons are created only by refresh (`TaskTypeRefresh` via TMDB) or first watched episode scrobble (`SeasonWriter.GetOrCreate`), never during initial enrichment payload generation.
- **Title Type Alignment on Rematch**: `POST /api/titles/{id}/rematch` accepts an optional `type` parameter (`movie` / `series`). When provided, it updates `titles.type` and propagates the type to `EnrichmentPayload` with `PreserveMatch = true`, so type corrections stick without resetting confirmed match status.
- **Creation Enrichment Payloads**: New titles created via `CreateAndEnrich` enqueue a fully populated `EnrichmentPayload` (including primary name, year, type, anime flag, external IDs, and match status) using deduplication key `enrichment:%d`. If bare `{"title_id": ...}` payloads are encountered, `HandleEnrichment` safely recovers the existing type and state from the database without defaulting to movie.

### Rematch & Type Realignment
When rematching a title via `POST /api/titles/{id}/rematch`, Trackarr allows changing the media kind (`type: "movie" | "series"`). 
The service updates the core title record transactionally, triggers a full metadata re-fetch for the target provider, and cascades season/episode structures accordingly.

