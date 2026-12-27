# Overview & Project Scope

[← Back to Index](../INDEX.md)

---

## What is Trackarr?

**Trackarr** is a fast, lightweight, and self-hosted personal media tracker for movies, TV shows, and anime.

### What Trackarr Does
- **Automatic Scrobbling & Library Sync**: Automatically logs finished movies and episodes via Jellyfin and Plex webhooks, ingests newly added Jellyfin movies/series via `ItemAdded`, automatically syncs unwatched Jellyfin movies and series, and supports manual idempotent watched-media catchup with mandatory dry-run preview.
- **Unified Library**: Track your media across standard statuses: *Watching*, *Caught up*, *Plan to Watch*, *Completed*, and *Dropped*.
- **Instant Episode Progress**: One-tap progress tracking with episode counters, next episode hero actions, and upcoming air dates.
- **Ratings & AniList Sync**: Native 1–10 scoring with automatic background synchronization to AniList (including multi-part season chaining).
- ***arr Stack Integration**: Live checks with Radarr and Sonarr, colored status borders, and direct queue management.
- **Prowlarr Releases Feed**: 1-click addition from your indexer releases into Trackarr.
- **Smart Matching Engine & Duplicate Audit**: Resolves external IDs across TMDB, TVDB, IMDb, and AniList with multi-candidate AI disambiguation and Gemini episode verification, and detects duplicate movies, series, and split anime seasons in **Duplicate & Season Audit** for safe merging.
- **Contextual Discovery, Recommendations & Batch Add**: Weekly TMDB trending feed (*All*, *Movies*, *Series*, *Anime*) and batch import of up to 100 titles or media URLs on `/add`, plus lazy-loaded similar title recommendations on title detail pages.
- **Dedicated Upcoming Airing Page & Multi-View Calendar**: Rapid at-a-glance view of all titles airing soon with next episodes and dates (`/coming-up`), alongside a multi-view interactive calendar (monthly grid, weekly timeline, and chronological lists at `/calendar`) with token-secured RFC 5545 calendar subscription feed.
- **Sagas & Franchise Hub**: Chronological timeline ordering for movie collections, TV universes, and anime side stories with completion gauges, 1-click missing title additions, and Saga Smart Next-Up continuity across Continue Watching and hero cards.
- **Configurable Streaming Providers**: Availability badges for active streaming subscriptions (Netflix, Prime Video, Disney+, Apple TV+, Max, etc.).
- **Universal Undo & Haptics**: 5-second perimeter radial timer countdown allowing instant rollback of progress changes and deletions.
- **1-Click Backup & Universal Import**: Full JSON, SQLite snapshot (`VACUUM INTO`), spreadsheet CSV, and Trakt.tv archive exports, plus drag-and-drop import for Trackarr, Simkl, Trakt, IMDb CSV, and Letterboxd CSV/ZIP with a dry-run preview showing the detected format.
- **Trackarr Wrapped**: Interactive multi-slide annual retrospective with Gemini AI viewing persona, top favorites, release rankings, rewatch champion, and custom fun facts.

### What Trackarr Intentionally Does NOT Do
- **Not a Social Review Platform**: No lengthy review writing (provides 1-click links to TMDB, IMDb, and AniList instead).
- **Not a Heavy Native App**: Mobile-first Progressive Web App (PWA) optimized for Android WebAPK and desktop browsers.
- **Not a Multi-Tenant SaaS**: Engineered as a single-user private media vault with minimal footprint (~30 MB RAM).

---

## PWA Installation & Access

Trackarr is built as a **Progressive Web App (PWA)**:

### First Access & Setup
1. Open your Trackarr URL (e.g. `https://<your-trackarr-url>` or `http://<server-ip>:8080`) in your browser.
2. Log in using your local password, Google OAuth, or Trusted Reverse Proxy SSO (if configured).
3. **Install the App**:
   - **Android / Chrome**: Tap the "Install Trackarr" banner, or open the Chrome menu (⋮) ➔ *Install app* / *Add to Home screen*.
   - **iOS / Safari**: Tap the Share button ➔ *Add to Home Screen*.
   - **Desktop**: Click the install icon in the address bar.

### App Shortcuts
Long-pressing the Trackarr app icon on Android reveals 3 instant app shortcuts:
- **Add Title** (`/add`)
- **Library** (`/`)
- **Search** (`/search`)

### Dynamic App Badge
Trackarr updates its app icon badge count with the number of titles waiting for review in **Match Review**.
