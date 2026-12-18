# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

A single primary owner running a private self-hosted media vault — primarily on a smartphone (installed Android WebAPK / mobile PWA, often one-handed) and secondarily in a desktop browser.

## Product Purpose

Track movies, TV series, and anime effortlessly with minimal friction and low server footprint (~30 MB RAM), syncing watch progress, ratings, and downloads automatically with the surrounding self-hosted media stack.

## Positioning

Unlike social review platforms or heavy multi-tenant SaaS trackers, Trackarr is a fast, private, single-user vault built around one-handed mobile ergonomics: slide-up drawers and bottom sheets keep primary actions within thumb reach, paired with automatic Jellyfin/Plex scrobbling, Radarr/Sonarr (`*arr`) integration, multi-part AniList chaining, and chronological saga continuity.

## Operating Context

- Daily mobile PWA usage (one-hand thumb navigation via bottom navbar, docked filter/action drawers, quick `+1` episode marks, and 5-second undo snackbar).
- Desktop browser usage for deeper library management, diagnostics, stats, and admin workflows (collapsible sidebar, keyboard shortcuts).
- Connected to Jellyfin, Plex, Radarr, Sonarr, Prowlarr, TMDB, TVDB, IMDb, AniList, and optional AI providers (Gemini/Ollama/OpenAI-compatible).
- Bilingual interface: English source (`en.ts`) and French translation (`fr.ts`), plus revocable single-title public share links (`/s/:token`).

## Capabilities and Constraints

- **Must preserve:** Automatic scrobbling & unwatched sync, `*arr` queue/push/monitoring controls, AniList multi-part season sync, saga smart next-up continuity, Prowlarr releases feed, duplicate & season audit, annual Wrapped, 1-click backups/imports, and ~30 MB RAM footprint.
- **Mobile ergonomics first:** Slide-up drawers and bottom sheets are the preferred interaction pattern on mobile so controls stay within one-hand thumb reach.
- **Intentionally out of scope:** Social feeds/long-form reviews, multi-tenant SaaS accounts, and heavy native app builds.
- **Code & i18n constraint:** No hardcoded non-English strings outside `frontend/src/i18n/locales/fr.ts`. All build/test/lint commands run inside Docker via `Makefile`.

## Brand Commitments

- Name: **Trackarr** (wordmark accents the `"arr"` suffix).
- Supports 4 selectable dark themes (`vault`, `cyber`, `sunset`, `emerald`) sharing a unified CSS token architecture (`frontend/src/tokens.css`).

## Product Principles

1. **One-hand mobile reach first:** Prefer bottom drawers, bottom sheets, and comfortably sized tap targets over top-corner or desktop-only controls.
2. **Instant, reversible actions:** Fast 1-tap progress tracking with 5-second undo rather than confirmation friction on routine tasks.
3. **Zero wasted footprint:** Stay lightweight, responsive, and snappy on self-hosted hardware and phones.
4. **Coherent multi-theme tokens:** Every surface and control must read cleanly across all 4 dark themes (`vault`, `cyber`, `sunset`, `emerald`) via `tokens.css`.

## Accessibility & Inclusion

- Primary priority is practical visual legibility and effortless one-handed mobile reach (readable contrast on buttons/badges across themes, comfortable tap targets).
- Deep screen-reader compliance (exhaustive ARIA landmarks, hidden labels, full WCAG conformance) is intentionally deprioritized for this private single-user repo.
