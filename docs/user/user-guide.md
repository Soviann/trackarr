# User Guide & Troubleshooting

[← Back to Index](../INDEX.md)

Welcome to the **Trackarr User Guide**. This document explains how to navigate, organize, and get the most out of your personal media tracking vault.

---

## 📑 Table of Contents
1. [Library & Navigation](#1-library--navigation)
   - [1.1. Dedicated Upcoming Airing Page (`/coming-up`) & Multi-View Calendar (`/calendar`)](#11-dedicated-upcoming-airing-page-coming-up--multi-view-calendar-calendar)
   - [1.2. Stats Insights & Annual Retrospective (`/stats` & `/wrapped`)](#12-stats-insights--annual-retrospective-stats--wrapped)
2. [Managing Titles & Episodes](#2-managing-titles--episodes)
3. [Search, Live Discovery & Mobile Sharing](#3-search-live-discovery--mobile-sharing)
4. [Match Review & Rematching](#4-match-review--rematching)
5. [Duplicate & Season Audit & Title Merges](#5-duplicate--season-audit--title-merges)
6. [Arr Stack (Radarr, Sonarr, Prowlarr)](#6-arr-stack-radarr-sonarr-prowlarr)
7. [AniList Synchronization](#7-anilist-synchronization)
8. [Q&A & Troubleshooting](#8-qa--troubleshooting)

---

## 1. Library & Navigation

The **Library** screen is your media command center:

<div align="center">
  <img src="../assets/screenshots/mobile/01-library.webp" alt="Library Screen" width="300" />
  &nbsp;&nbsp;&nbsp;&nbsp;
  <img src="../assets/screenshots/mobile/05-filters-drawer.webp" alt="Filters Drawer Open" width="300" />
</div>

### Status Categories & Filters:
- **Watching**: Series with at least one aired, unwatched episode.
- **Caught Up**: A special cyan sub-status badge on watching cards when you have watched every currently aired episode, but future episodes or seasons are scheduled. It automatically flips back to Watching when a new episode airs.
- **Plan to Watch**: Titles you intend to start later.
- **Completed**: Finished movies, or series where every episode has been watched and the series has ended or was cancelled.
- **Dropped**: Abandoned titles (quick mark `+1` and Arr availability badges are automatically suppressed on dropped titles).

### Navigation & Responsive Layouts:
- **Mobile Bottom Navigation**: 5 explicit, translated tabs with universal SVG icons and 48px touch targets:
  - **Collection** (`/`): Your personal media library with poster grid and watching progress lists.
  - **Explore** (`/search`): Unified search across your collection and external TMDB/AniList discovery.
  - **Calendar** (`/calendar`): Multi-view release calendar and iCal export feed.
  - **Stats** (`/stats`): In-depth viewing analytics, top cast & crew, and annual Wrapped retrospectives.
  - **Admin** (`/admin`): System settings, task queue, integrations, and metadata maintenance.
- **Desktop Navigation Sidebar (≥ 1024px)**: On wider screens, the mobile bottom bar is automatically hidden and replaced by a lateral desktop `<aside>` sidebar:
  - **Header & Branding**: Full Trackarr brand logo and subtitle in expanded mode; compact mini-logo (`Ta`) in collapsed mode.
  - **Vertical Navigation Tabs**: Direct links with active state indicator bars and hover tooltips.
  - **Collapsible Footer**: Toggle between full expanded width (240px) and compact icon-only width (68px). State is saved in `localStorage` (`trackarr_sidebar_collapsed`).
- **Responsive Fluid Poster Grid**: Rather than rigid fixed columns, the library uses an adaptive `repeat(auto-fill, minmax(105px..160px, 1fr))` grid:
  - **Mobile (Phone)**: 2–3 columns (e.g. 3 columns on Google Pixel 9 Pro and standard smartphones).
  - **Tablet (≥ 640px)**: 4–5 columns.
  - **Desktop (≥ 1024px)**: 6–7 columns.
  - **Widescreen (≥ 1440px)**: 8+ columns.

### Unified Search & Compact Filter Drawer:
- **Viewport-Aware Search Bar**: On mobile devices (< 1024px), docked cleanly above bottom navigation tabs with an integrated text clear button (`✕`) and filter launcher badge (`[ N ]`). On desktop workstations (≥ 1024px), anchors as a sticky top header alongside the filters trigger and the view mode switcher.
- **Single-Line Closed Filter Handle (Mobile)**: A 42px row docked above the navigation bar featuring `[ FILTERS (N) ⌃ ]` trigger and horizontally scrolling dismissible chips (`✕`) to remove active filter criteria directly without opening the drawer.
- **Compact Slide-Up Drawer**: Slide-up filter panel featuring styled native selects for *Sort* and *Status*, an inline order invert toggle, a *Type* segmented control with an *Anime* pill toggle, and 3 segmented sub-tabs (*Status & Type*, *Genres & Origin*, *Dates & Ratings*). Features smooth swipe-down-to-close touch gestures on mobile (< 1024px) and a fixed max-width card panel (1040px) on desktop without gesture interference.
- **Session Filter Persistence**: Active filters persist across title navigation and navbar tab switches via Zustand (`useTitleStore`), resetting only on explicit user click (`✕ Reset`) or full page reload.
- **Dedicated Reset Button**: Dedicated `✕ Reset` button in the drawer header (`FILTERS (N ACTIVE) ⌄`) to clear filter criteria independently without erasing typed search text.

### Dynamic Views & Stats:
- **Year-to-Date Stats Pill**: Displays your viewing summary under the *Library* header (e.g. `2026 · 47 watched · ★ 7.8 avg · 3h this week`).
- **Dynamic Layout**: Displays a poster grid by default. When filtering by *Watching* or *Caught up*, the view switches automatically to horizontal cards with progress bars and next episode pills.
- **Advanced Filters Drawer**:
  - **Series Status**: Filter series by *Returning* (ongoing), *Ended*, *Cancelled*, or *Not started*.
  - **Origin Country**: Multi-select filter by country of origin (e.g. South Korea, Japan, France, United States).
  - **Rating Sliders**: Dual range sliders for *My rating* (1–10) and *TMDB community rating*.
- **Sorting Options**: 6 sort criteria (Last updated, Title, Release date, Rating, Date added, Last watched). Tap to activate; tap again to invert ascending/descending.

### Gestures & Shortcuts:
- **Desktop Hover Card**: On desktop devices with fine pointers (`@media (hover: hover)`), hovering over any poster card for 280ms reveals an interactive floating hover card displaying the title synopsis, TMDB/AniList ratings, watch providers, ambient accent glow (`accent_hex`), and a direct `+1` button for the next episode.
- **Power User Keyboard Shortcuts**:
  - `Cmd+K` (Mac) or `Ctrl+K` (Windows/Linux): Instantly trigger universal search from anywhere.
  - `/`: Quick search trigger (when focus is not inside an active editable field).
  - `W`: On title detail, validate and mark the next unwatched episode as watched.
  - `1..9`: On title detail, switch directly to the corresponding regular season number (Specials `S0` are excluded).
  - `Escape`: Dismiss open drawers (Filters, Actions, Hover Card) or exit multi-selection mode.
  - `Shift+Click`: Contiguous range multi-selection across library cards.
- **Mobile Swipe-to-Complete Gesture**: On smartphones and touch screens, horizontally swipe any episode row with your thumb past the 64px threshold to mark it watched (or unwatched) with instantaneous haptic vibration feedback (`HAPTIC_SHORT`), avoiding the need to tap the small 18px checkbox.
- **Universal Undo Toast (`UndoSnackbar`)**: Any state-changing progression (`+1` quick mark, episode/movie watch mark, title deletion) triggers a floating snackbar with a 5-second perimeter radial countdown and haptic feedback (`[15, 30, 15]`), allowing 1-tap instant rollback.
- **One-Tap Quick Progress & Saga Next-Up**: In the *Watching* list view or poster cards, tap the circular glassmorphic `+1` episode button (with generous 44×44px touch target) to immediately mark the next episode as watched without opening the title. In the Continue Watching queue, when `saga_chronological_next_up` is enabled (configurable in *Admin ➔ System Settings*), completed titles surface the next uncompleted chronological saga sequel with a distinct violet *Saga* badge, allowing instant movie quick-marking with undo.
- **Multi-Selection Mode**: Long-press (~500ms) on any card to enter multi-selection mode with haptic feedback. Tap additional cards or `Shift+Click` a range to select them, then use the bottom action bar for bulk status changes or deletion.
- **Swipe Actions (Match Review)**: Swipe a card left to reveal the **Confirm**, **Fix Match**, and **Ignore** buttons, then tap an action explicitly (full left swipes do not auto-trigger).
- **Pull to Refresh**: Pull down at the top of the Library to refresh data and re-evaluate air dates.
- **Android App Shortcuts**: Long-press the Trackarr home screen icon for instant shortcuts to **Add Title** (`/add`), **Library** (`/`), and **Search** (`/search`).

---

## 1.1. Dedicated Upcoming Airing Page (`/coming-up`) & Multi-View Calendar (`/calendar`)

### Dedicated Upcoming Airing Page (`/coming-up`)
Clicking the "Coming Up" card on the Home page opens the dedicated upcoming airing view:
- **At-a-Glance Release Info**: Displays every title scheduled to air soon with cover image, next air date (with relative badges such as "Today", day of week, or "in X days"), and next episode tag (e.g. `S2 E4 · 25 Oct`).
- **Complete Airing List**: No truncation or arbitrary limits; lists all matching upcoming titles.
- **Direct Filtering**: Category chips (*All*, *Series*, *Anime*, *Movies*) for instant filtering.
- **Calendar Shortcut**: One-tap header button jumping directly to the interactive multi-view calendar.

### Multi-View Calendar & iCal Export (`/calendar`)
The **Calendar** page (`/calendar`) provides a complete schedule of upcoming episodes and movie releases for all titles in your watchlist (`watching`, `plan_to_watch`, or returning `completed`):

- **3 Visualisation Modes**:
  - **📅 Monthly Grid (Grille Mois)**: Standard 7-column calendar (Mon–Sun) with month navigation, "Today" highlight, per-day event pills and category color coding (Anime, Series, Movies). Tapping any day opens a rich card overview below the grid.
  - **📆 Weekly Timeline (Semaine)**: 7-day detailed view showing day-by-day releases with high-res posters, episode badges (`S02E08`), episode titles, and streaming provider badges.
  - **📋 Classic List (Liste)**: Poster grid sorted chronologically with relative countdown badges (`Today`, `Wed`, `in 5d`) and scroll position restoration.
- **Category Filter Chips**: Quick filtering by *Tous*, *🎬 Films*, *📺 Séries TV*, and *⛩️ Anime*.
- **iCal Subscription Feed (RFC 5545)**:
  - Accessible via the **📅 Flux iCal** button in the header.
  - Generates a personal, token-secured feed (`/api/calendar.ics?token=...`).
  - 1-click subscription buttons for **Apple Calendar** (`webcal://`) and **Google Calendar**.
  - **Same-Day Episode Grouping**: By default, multiple episodes of the same series airing on the same date are grouped into a single calendar event (using compact titles such as `Title - S01E01-E03` for consecutive episodes or `S01E01, S01E03` / `(+N)` when non-contiguous or multi-season) with every episode enumerated in the description, while single-episode days, distinct series, movies, and title-level `next_air_date` fallback entries remain separate events. Toggle **Group same-day episodes in iCal feed** (`ical_group_same_day`) anytime under *Admin ➔ System Settings* (`/admin/settings`) to revert to one event per episode.
  - Includes detailed event descriptions (episode number or grouped episode list, streaming platforms, status, overview, and direct Trackarr link) with background 6-hour refresh interval.
  - Security option to regenerate and rotate the secret calendar token at any time.

---

## 1.2. Stats Insights & Annual Retrospective (`/stats` & `/wrapped`)

The **Stats** section offers rich analytics and automated annual retrospectives:

<div align="center">
  <img src="../assets/screenshots/mobile/06-stats.webp" alt="Stats & Analytics Dashboard" width="300" />
</div>

### Global Analytics & Filterable Insights (`/stats`)
- **Natural Watch Time Decomposition**: Total watch time is decomposed into human-readable units (*e.g. 3 yrs 87 d 16 h / 3 ans 87 j 16 h*) in a dedicated hero card with precise episode and hour subtitles.
- **Timeframe & Media Filtering**: Dynamically filter all statistics by timeframe (*All time*, *Year selector dropdown*, *Last 30 days*) and media type (*All*, *🎬 Movies*, *📺 TV Series*, *⛩️ Anime*).
- **Top Cast & Crew**: Dynamic top-10 rankings with a 4-role selector (**Actors**, **Directors**, **Writers**, **Composers**), automatically filtered by your active timeframe and media type filters (displaying a contextual empty message if no titles match the selected role under active filters).
- **Interactive Filmography Drawer (`PersonFilmographyDrawer`)**: Tapping any person in the stats view opens a slide-up drawer displaying their role icon and label alongside all matching titles in your collection for that role, with watch status badges and 1-tap navigation to their full filmography (`/person/:name?role=...`).
- **Person Filmography Radar (`/person/:name`)**: Full artist radar pairing TMDB discovery with your personal collection:
  - **Artist Hero & Metrics**: Displays the TMDB portrait (with clean avatar fallback), localized *Known for* department, birth/death dates, expandable biography, external **TMDB ↗** / **IMDb ↗** profile links, a personal completion progress bar (`completed / total seen`, percentage, and owned count), and your average personal rating (`★ X/10` or `—`).
  - **Role Filter Pills & Sorting**: Filter by **All**, **Actor**, **Director**, **Writer**, or **Composer** (plus a dynamic **Crew** pill whenever other crew credits like Producer, Cinematographer, or Editor appear in the filmography), with `?role=` synced in the URL (`history.replaceState`). Sort both sections by *Release year (newest/oldest)* (keeping undated `TBA` titles last), *TMDB rating*, *Popularity*, or *Title (A–Z)*.
  - **Collection vs. Missing to Discover**: Separates owned library titles (`TitleCard` with role tags, character/job labels, and personal rating badge) from missing TMDB works. Each missing work offers **1-click `+ Plan to Watch`** (creating the title immediately with a 5-second `UndoSnackbar`) and **1-click `Radarr` / `Sonarr`** (adding to watchlist and opening `ArrPushSheet`, with synchronous `tvdb_id` lookup for TMDB TV series so Sonarr pushes work right away).
  - **Graceful Local Fallback**: If TMDB is unconfigured, temporarily unavailable, or finds no matching profile, Trackarr displays a non-blocking status notice and still renders all matching titles from your local library.

### Trackarr Wrapped Story Player (`/wrapped`)
- **Immersive Multi-Slide Experience**: Dynamic story player inspired by Spotify Wrapped, featuring automated progression, animated count-up metrics, poster-driven `accent_hex` color themes, full-bleed hero backdrops, pause controls, full-side left/right click navigation with hover chevrons, and keyboard navigation.
  - **Overview**: Total watch time with vivid equivalents (days/months/years), discovered titles, scrobbled episodes, average rating, and completion rate.
  - **Favorites (one slide per non-empty category)**: Full-bleed `#1` hero cover slides for Movies, TV Series, and Anime with a centered champion focus card and compact `#2`/`#3` chips tucked below. Series and anime split unique episodes from rewatch cycles (e.g., `30 eps • 2 rewatches`).
  - **Best Releases Podium**: Single 3-category podium slide highlighting the top new Movie, TV Series, and Anime released and watched that year.
  - **Biggest Binge** *(when multi-episode binge data exists)*: Hero poster and animated count-up for your single highest-episode marathon day of the year.
  - **Your Viewing Rhythm** *(when habit data exists)*: Night Owl / Daytime visual meter, peak day of the week, peak month, and longest watching streak.
  - **Rewatch Champion**: Analysis of true rewatch loops within the year, separating Plex/Jellyfin automatic scrobbles from bulk-marked items.
  - **Cast & Genres**: Top actors, top directors, and proportional horizontal genre bars.
  - **Gemini AI Persona**: Tailored cinephile persona archetype generated by Gemini (title, badges, memorable quote, retrospective summary, and fun trivia facts) with deterministic offline fallback.
- **Immutable Annual Snapshots & Past Archives Gallery**: Annual Wrapped summaries are compiled automatically starting December 15th of each year (via background task `generate_wrapped`) and stored immutably in SQLite (`wrapped_snapshots`). Browse and replay all previous yearly retrospectives anytime from the **Bilans passés** archive gallery at `/stats`.

---

## 2. Managing Titles & Episodes

<div align="center">
  <img src="../assets/screenshots/mobile/03-title-detail.webp" alt="Title Details View" width="300" />
  &nbsp;&nbsp;&nbsp;&nbsp;
  <img src="../assets/screenshots/mobile/02-continue-watching.webp" alt="Continue Watching Queue" width="300" />
</div>

Opening a title displays its rich details:
- **Hero & Accent Color**: High-resolution cover art with dynamic backdrop gradient extracted from poster colors, enhanced by a zero-reflow, GPU-accelerated ambient glow mesh (`--cover-accent-glow`, `--cover-accent-wash`) creating deep immersive color bleeds behind the poster and title identity in dark mode.
- **Next Episode Action, Binge Estimator & Continue Saga**: A prominent call-to-action hero card right under the title identity allowing 1-click progression (`▶ Marquer S02E06 comme vu`) without unfolding season lists. Includes real-time binge estimation (*« ⏱️ Reste ~3h 15m (4 épisodes) »* or total duration for Plan to Watch titles). When a series is completed or caught up, if an uncompleted prequel, sequel, or chronological saga entry exists, the hero transitions into a **Continue Saga** (*« Poursuivre la saga »*) card displaying the next movie or series with direct navigation or 1-tap addition (`+ À voir`). Hidden when series is caught up with no saga relations or when episode is TBA.
- **Personal Notes (Notes personnelles)**: A private notes card on every title with debounced auto-save (500ms) to jot down reminders, personal reviews, quotes, or recommendations.
- **Streaming Badges**: Displays multi-provider streaming badges (Netflix, Amazon Prime Video, Disney+, Apple TV+, Max, Canal+, Crunchyroll, Paramount+, ADN) when the title is available on active subscription platforms configured in *Admin ➔ System Settings*.
- **Conditional Direct Rating Card & Jellyfin Sync**:
  - **Unrated Title**: A responsive 1-tap touch strip of buttons (`1` to `10`) is displayed directly on the rating card for instant scoring without opening a drawer, automatically syncing with AniList in the background. When *Auto-open IMDb when rating* (`auto_open_imdb_on_rate`) is enabled in *Admin ➔ System Settings*, rating a title with an IMDb ID also opens its IMDb page in a new tab automatically.
  - **Rated Title**: Displays a clean, prominent rating (`MY RATING: 8/10`) alongside community ratings (TMDB, AniList) and an *« Edit »* button to open the rating bottom sheet for modifications or IMDb sync (`Save & rate` remains available regardless of the auto-open setting).
  - **Jellyfin Rating Ingestion**: When rating a movie or series in Jellyfin, a `UserDataSaved` webhook notification automatically syncs your rating to Trackarr (normalized to the 1–10 scale) and triggers downstream AniList sync.
  - **Initial Jellyfin Rating Sync**: Run the **Sync All Ratings to Jellyfin** button in `/admin/jellyfin` (or `docker exec -t trackarr trackarr sync-jellyfin-ratings`) (or CLI `trackarr sync-jellyfin-ratings`) to cross-reference and push all existing Trackarr ratings to your Jellyfin user profile.
- **Cast & Crew**: Separated display of key crew (localized **Director**, **Writer**, including TV show creators, and **Composer** roles) and top-20 **Actors** with a progressive *Show more / Show less* toggle above 10 actors. Tapping any person opens their **Person** filmography view (`/person/:name?role=...`) pre-filtered to that role.
- **Media Management & History**: Status badge, add and last watched dates, cumulative watch time, original title, a `×N` watch count badge on the **Watch History** hub row when a title has been watched multiple times, a `▶ Trailer` button in the **Overview** header (when a trailer is available), a **Check Prowlarr** shortcut on the **Radarr / Sonarr** row for undownloaded watchlist items, and grouped watch history sessions (e.g. `S1 E1–4 · Apr 12`).
- **Manual Rewatches (`+ Rewatch` / `+ Revisionnage`)**: Completed titles expose a **+ Rewatch** button in the header of the **Watch History** drawer (accessible on both mobile and desktop). Tapping it opens a slide-up sheet to log a rewatch date for movies, or choose a scope (**Full series**, **Specific season**, or **Single episode**) and date for series and anime. This updates watch count, total watch time, and last watched date while leaving Trackarr Wrapped's automatic rewatch stats unaffected.
- **Studio Bento Seasons & Episodes**: On widescreen monitors (≥ 1024px), seasons and episodes are structured as a 2-column Studio Bento Box: the left column provides a dedicated season rail with completion gauges, total counts, and the batch toggle, while the right column hosts an internally scrollable episode list (max-height 520px). Regular seasons (`S1`, `S2`, …) appear first and **Specials** (`S0`, labeled **Spéciaux** in French) appear last, selectable by clicking the tab (or shown by default when a series has only Specials) and excluded from the `1..9` and `0` keyboard shortcuts. On touch screens, horizontal thumb swipe on episode rows toggles watch state with haptic feedback.
  - **Mark up to here (N)**: Click an episode row (or focus it and press `Enter` or `Space`) to expand it, then tap **Mark up to here (N)** to mark every unwatched episode up to and including that row in the active season (already-watched episodes are skipped, and the row expands even without a synopsis or runtime). When the **Spoiler shield** is enabled on an unwatched episode, the first activation reveals the episode title and the second expands the panel with the button. The update runs optimistically and offers a 5-second Undo toast to revert the exact episodes marked.
  - **Season Batch Watched Toggle**: A dedicated batch checkbox header aligned with the episode checkbox column (`18px`) allows toggling an entire season as watched or unwatched in a single tap, supported by optimistic UI updates and universal undo notification.
  - **Immediate Metadata Refresh**: Tapping **Actions ➔ More ➔ Refresh Metadata** performs a synchronous update (`?sync=true`), immediately refreshing the cover art, season trees, and air dates in place without needing a manual page reload.
- **Sagas, Universes & Franchise Hub**: Compact glance row within the unified Hub Bar (~100px) alongside Watch History, preserving vertical space for immediate season visibility, dynamically accented with the title's dominant poster color (subtle border glow on hover, tinted icon background, custom progress fill, and ambient drawer header wash):
  - **Glance Row**: Displays total titles, seen progress gauge (*« 24 / 34 Titles seen (71%) »*), next chronological title, and 1-tap drawer trigger.
  - **Slide-up BottomSheet Drawer**: Full interactive drawer with progress bar, highlighted *Next Chronological Title* priority card, sorting toggle (⏱️ Timeline vs 📅 Release), category filters (*Movies*, *Series*, *OVAs*, *Spin-offs*), local library status badges (`✓ Watched`, `Plan to Watch`), and 1-click `[+ Add]` for missing titles.
- **Watch History Drawer**: Slide-up bottom sheet replacing static overlays, featuring localized season/movie headers, uniform or mixed rewatch badges (`×2`, `×1–2`), and locale-formatted watch dates. Tap any row or episode range to expand individual watch logs with source badges (*Plex*, *Jellyfin*, *Emby*, *Simkl*, *Manual*, *Backfill*), edit a watch date inline, or delete an event with a 5-second **Undo** toast to restore it (removing an episode's only watch event automatically unmarks the episode and reverts a completed series back to *Watching*, while completed movies retain their status).
- **AniList Season Strip**: Per-season community scores and direct ✎ link editor for anime seasons (including split *Part 1 / Part 2* entries). Clicking **Link entry** or ✎ opens the season linker with instant in-app AniList search (with posters, media format, episode count, and 1-click linking) plus a direct *Search on AniList.co ↗* browser shortcut.
- **Actions Drawer**:
  - **Rate**: Set personal 1–10 star score.
  - **Edit**: Modify title type (Movie/Series), anime flag, or watch status. When changing a TV series to *Dropped* (Abandonné), an optional checkbox allows automatically deleting the series from Sonarr (including disk file purge and import list exclusion).
  - **More**: Send to Radarr/Sonarr (File Arr), Rematch, Merge into another title, Refresh Metadata, or Delete. For titles already managed in Radarr or Sonarr (**Manage in Radarr** / **Manage in Sonarr**), the drawer includes **Delete from Radarr** / **Delete from Sonarr** (showing live Sonarr status, downloaded episodes, and size on disk for series) to purge the media and its files from disk/NAS (with an optional import exclusion enabled by default) while keeping your Trackarr watch status, rating, notes, and history intact. Linked Sonarr series also expose clickable per-season monitoring chips (`Specials`, `S1`, `S2`…) and a **Search now** button. If a series was previously deleted from Sonarr with an import exclusion, Trackarr displays a distinct *« Deleted »* (*« Supprimée »*) badge and substitutes the action with *« Re-add to Sonarr »* (*« Réajouter à Sonarr »*), prompting a protective `ConfirmationDrawer` before configuring push settings and clearing Sonarr import exclusions.
  - **External Links**: Instant shortcuts to IMDb, TMDB, TVDB, and AniList.
- **Notification Alerts, Bell Center & Quiet Hours**: Trackarr sends alerts (rating prompts, finished or cancelled series, failed tasks, Radarr/Sonarr downloads, and annual Wrapped recaps) in your configured `metadata_language` (French or English). Beyond browser Web Push, open **External Channels** in *Admin ➔ Notifications* (`/admin/notifications`) to forward alerts to **ntfy**, **Generic JSON Webhook** (such as WhatsApp bridges or n8n), **Discord**, **Gotify**, or **Telegram**, and verify each destination with **Send Test**.
  - **In-App Notification Bell**: Tap the bell icon (in the Library header on mobile `< 1024px`, or in the left sidebar on desktop `>= 1024px`) to open the recent alert log (latest 100 entries, unread badge capped at `99+`, live SSE updates). Click an alert to mark it read and follow safe internal links, or use **Mark all read**.
  - **Download Grouping**: Back-to-back Radarr/Sonarr webhooks for the same title within 15 seconds collapse into one alert (summing episode counts for series packs and deduplicating movie upgrades).
  - **Quiet Hours & Morning Digest**: Under *Admin ➔ Notifications* (`/admin/notifications`), enable Quiet Hours with 24-hour `HH:MM` start and end times (evaluated in the server container's local timezone; midnight wrap-around such as `23:00` to `08:00` works automatically). Alerts triggered during Quiet Hours are held back from push/external channels, logged as **Deferred** in the bell center, and optionally summarized in one morning digest when the window ends. Channel test alerts bypass Quiet Hours.
- **Similar Recommendations**: Titles linked to TMDB show a **Similar recommendations** carousel near the bottom of the detail page. On tablets and desktop screens, it loads automatically when scrolled into view; on phones, tap the header to expand and load recommendations on demand. Cards already in your collection display your status badge, personal rating, and link straight to their detail page, and a **Hide in library** toggle filters them out. Unowned cards include `TMDB ↗` / `IMDb ↗` inspection links, **+ Plan to Watch** (with a 5-second undo toast), and **Radarr** / **Sonarr** buttons to queue the title right away.

---

## 3. Search, Live Discovery & Mobile Sharing

Adding media to Trackarr is fast and versatile:

<div align="center">
  <img src="../assets/screenshots/mobile/04-search.webp" alt="Instant Live Search & Discovery" width="300" />
</div>

1. **Unified Search & Live Discovery (`/search`, "Explore" Tab)**:
   - The **Explore** tab combines personal collection search and external database discovery into a single interface.
   - **Adaptive Desktop Interface (≥ 1024px)**: On desktop monitors, search controls are anchored at the top of the viewport in a sticky header, leaving full screen height for results. Includes an integrated **Grid / List** view switcher (`⊞` vs `☰`, persisted in `localStorage`) displaying library matches either as fluid `PosterCard` posters or compact metadata strips.
   - **Local Library Prioritization & Debouncing**: Search queries first search your local collection using SQLite full-text search (FTS5) with a 150ms debounce for instantaneous yet server-friendly filtering.
   - **People Search (Cast & Crew)**: Typing a query (such as `"Hans Zimmer"`, `"Denis Villeneuve"`, or `"Timothee"`) concurrently searches cast & crew across your entire library (`GET /api/people`) with accent-tolerant, case-insensitive, and partial/multi-token matching. Matching profiles appear in a dedicated **People** section showing localized role badges (*Actor*, *Director*, *Writer*, *Composer*) and distinct title counts, linking directly to `/person/:name` (and suppressing the empty *"No results"* card whenever people match, while staying hidden in merge mode).
   - **Semantic Navigation & Multitasking**: Local search results render as native HTML links (`<a>`), allowing standard middle-click, `Cmd+Click`, `Ctrl+Click` (open in new tab), and accessible keyboard focus navigation.
   - **1-Click External Discovery & Persistence**: Concurrently queries TMDB and AniList in a multi-column responsive grid. External results persist in the search store across detail view navigation. If a title is absent from your library, you can add it directly to *Plan to Watch* (`+ À voir`) or *Watching* (`+ En cours`) with a single tap, accompanied by a 5-second universal undo toast notification.
   - **Discrete External Inspection Links**: Every discovery card in `/search` and `/add` includes clickable inspection badges (`TMDB ↗`, `AniList ↗`, `IMDb ↗`) styled with official brand tokens. Clicking an inspection link opens the official external database entry in a separate browser tab (`target="_blank" rel="noopener noreferrer"`) without resetting the search query, active filters, or scroll position.
   - **External Discovery Deduplication & Full-Card Links**: In `/search`, external results (TMDB/AniList) that already exist in your collection are automatically filtered out from the discovery section to eliminate duplicate cards, accompanied by a discrete counter badge (`· X already in library`) or friendly empty state when all external hits are already owned. Any discovery card for an owned title renders as an entire clickable link leading directly to its detail page (`/title/:id`), with inspection links isolated from card navigation. In `/add`, owned cards are similarly fully clickable, with an optional toggle to hide titles already in library.
2. **Weekly Trending & Quick Add (`/add`)**:
   - Opening `/add` before typing a query loads **Trending this week** from TMDB with **All**, **Movies**, **Series**, and **Anime** tabs.
   - Cards already in your library display their status badge and personal rating, link straight to `/title/:id`, and can be filtered out using **Hide items in library**.
   - Unowned picks offer external inspection links (`TMDB ↗`, `IMDb ↗`) and 1-tap **+ Plan to Watch** / **+ Watching** buttons with a 5-second undo toast.
   - Typing a title name switches immediately to debounced live search across TMDB, AniList, and your local library. If TMDB is unconfigured or unavailable, the page falls back to the manual search and URL prompt.
3. **Batch Add (`/add`)**:
   - Tap **Batch add** in the `/add` header to open the bulk import sheet (up to 100 lines per request, backed by `POST /api/titles/batch`).
   - Paste one entry per line: IMDb, TMDB, TVDB, or AniList URLs (full `https://` or bare links), `Title (YYYY)` (years `1800` to `2100`), or plain titles. Blank lines are ignored.
   - Pick a default status (`Plan to Watch` by default, or `Watching`, `Completed`, `Dropped`). The live `N / 100` counter disables submission when the box is empty or exceeds 100 lines.
   - If the request fails, an error banner appears without clearing your pasted text.
   - After submission, the summary displays total, created, existing, and failed counts plus a per-line list. Created and existing rows link directly to their `/title/:id` page, failed rows show inline error messages (raw user URLs are never rendered as links), and **New batch** resets the form.
4. **Universal Import (IMDb, Letterboxd, Simkl, Trakt & Trackarr)**:
   - Open **Admin ➔ Backup & Data Management** (`/admin/backups`) to upload `.zip`, `.json`, or `.csv` exports (as well as `.gz`/`.json.gz` Trackarr backups) from IMDb, Letterboxd (single CSV or multi-file ZIP), Simkl, Trakt, or Trackarr.
   - The dry-run preview sheet shows the detected format label (`IMDb CSV`, `Letterboxd CSV`, `Letterboxd ZIP`, `Trackarr JSON v2`, `Simkl`, or `Trackarr CSV`) and item counts before anything is saved.
   - IMDb rows with valid `tt...` IDs import as confirmed and queue metadata enrichment; IMDb rows without valid IDs and all Letterboxd entries land in **Match Review** as `pending_review` so you can verify the match. Letterboxd reviews fill empty `personal_notes` without overwriting notes you already wrote.
5. **Direct URL & Identifier Paste**: Paste an IMDb (`https://imdb.com/title/tt...`), TMDB (`https://themoviedb.org/movie/...`), TVDB (`https://thetvdb.com/series/...`), or AniList (`https://anilist.co/anime/...`) link into the search bar to import the exact entry via the validation flow.
6. **Native Mobile Share**: Trackarr registers as a Web Share Target on Android and iOS. Share a title link directly from your browser or streaming app into Trackarr.
7. **Public Single-Title Share Links (`/s/:token` & `/admin/shares`)**: On any title detail page, tap **Share** (desktop toolbar or the top-right **Share** button on mobile) to generate a revocable public link (`/s/:token`) using your phone's native share sheet or clipboard. Guests see the title's metadata, poster, overview, cast & crew, and your numeric score (if rated) with rich OpenGraph link previews (while personal notes, watch history/dates, and `*arr` details stay strictly private). Manage or revoke active links anytime from the title page or **Admin ➔ Shared Links (`/admin/shares`)**.
8. **Desktop Hotkeys**: Press `Cmd+K` / `Ctrl+K` or `/` from any page to focus search immediately.
9. **Automatic Jellyfin Library Sync, Watched Catchup & `ItemAdded` Webhook**:
   - **Real-Time Addition (`ItemAdded`)**: When **Item Added** is enabled in the Jellyfin Webhook plugin, newly added movies and TV series appear automatically in Trackarr under *Plan to Watch* (*À voir*), with movies marked as available (`downloaded_at`) and without altering existing titles or watch history (`Episode` notifications are ignored).
   - **Scheduled & Manual Unwatched Media Sync**: Once Jellyfin API credentials (Server URL, API Key, User ID) are saved under **Admin ➔ Media Servers (`/admin/jellyfin`)**, Trackarr automatically checks Jellyfin on startup and every 24 hours for unwatched movies and TV series not yet in your collection, adding them as *Plan to Watch* (*À voir*). You can also trigger this sync on demand using **Sync Unwatched Media** on `/admin/jellyfin`.
   - **Manual Watched-Media Catchup**: Click **Catch up Watched Media** on `/admin/jellyfin` to import movies and episodes already marked as watched in Jellyfin. Trackarr always runs a **Dry-Run Preview** first (`BottomSheet` displaying created/updated/skipped counts and an affected media sample) before applying changes on explicit confirmation, and it never duplicates watch events or overwrites existing Trackarr ratings.

> [!TIP]
> **Fast-Track Mobile Addition Workflow**:
> When finding a title on your phone (e.g. from the IMDb or TMDB app):
> 1. Tap **Share ➔ Trackarr** (import creates the title entry).
> 2. Open the title sheet ➔ **Actions ➔ More ➔ Rematch** ➔ search & confirm the match.
> 3. Tap **Actions ➔ More ➔ Refresh Metadata** to pull high-res covers, full season/episode trees, and air dates immediately.

---

## 4. Match Review & Rematching

When Trackarr ingests a scrobble from Jellyfin/Plex or an imported title:
- **Automatic Disambiguation & Verification**: When multiple candidates exist (e.g. distinct series or adaptations sharing the same name), Gemini AI evaluates up to 5 candidates using episode clues (name, season, episode number, IMDb ID) to pick the correct series and verify catalog belonging.
- **High-Confidence Matches**: Auto-confirmed by AI (Gemini) or exact cross-reference IDs, bypassing manual review.
- **Unconfirmed / Pending Review**: Placed in the **Match Review** queue (`/match-review`) for quick human verification when confidence is medium or low. Swipe a card left to reveal **Confirm**, **Fix Match**, or **Ignore** (which deletes the entry and adds its Jellyfin GUID to exclusions, restorable under **Ignored Jellyfin Titles** on `/admin/jellyfin`).
- **Live TMDB Search in Validate (`/admin/validate`)**: When fixing a match or adding a title by name, `/admin/validate` runs a live TMDB search with a **Movie** / **TV** toggle alongside library deduplication and direct URL resolution.
- **Mass Action Protection (`ConfirmationDrawer`)**: Bulk operations like *« Confirm all matches »* are secured by a slide-up confirmation sheet with affirmative/cancel actions before execution.
- **Rematch**: Open any title ➔ **Actions (Bottom Bar) ➔ More ➔ Rematch** to re-link or paste a new URL.

---

## 5. Duplicate & Season Audit & Title Merges

Duplicate entries can appear across imports or unconfirmed matches (duplicate movies, duplicate series, or split anime/TV seasons such as *JoJo's Bizarre Adventure: Stone Ocean* or *Frieren Season 2*).

- **Duplicate & Season Audit Tool (`/admin/season-audit`)**: Scans both **movies** and **series** across all match statuses (*Confirmed*, *Pending review*, *Unconfirmed*) using shared external IDs (`IMDb`, `TVDB`, `TMDB`, `AniList`) or accent-insensitive normalized title + release year. Displays side-by-side comparison cards with media type and match status badges:
  - **Direct Merge**: Duplicate movies and non-split series duplicates merge directly in **1 click** without asking for a season number, preserving movie watch time, status, metadata, and watch history.
  - **Split-Season Merge**: Split anime and multi-season entries suggest the target season number and open a season picker drawer (`BottomSheet`) when manual assignment is needed.
  - **Dismiss & Merge All**: Dismiss false positives anytime, or use **Merge all** (guarded by `ConfirmationDrawer`, enabled whenever no split-season proposal requires manual season assignment).
- **Manual Title Merge**: Open the title to discard ➔ **Actions ➔ More ➔ Merge** ➔ Search the destination parent title ➔ Choose destination season number (for split seasons). All episodes, watch timestamps, and ratings migrate over.

---

## 6. Arr Stack (Radarr, Sonarr, Prowlarr)

<div align="center">
  <img src="../assets/screenshots/mobile/07-admin.webp" alt="Admin and Integrations Dashboard" width="300" />
</div>

Trackarr bridges media tracking with your download managers:
- **Visual Status Lines (Liserés)**:
  - **Yellow top border**: Movie is tracked in **Radarr**.
  - **Cyan top border**: Series is tracked in **Sonarr**.
- **Arr Icon Badges**: 18px indicator pills on search and list cards showing Radarr target or Sonarr waveform.
- **Direct Arr Push & Live Sonarr Controls**: Send titles directly to Radarr or Sonarr from the title detail sheet (**Actions ➔ More ➔ Send to Radarr/Sonarr**), with defaults configurable at `/admin/arr`. When managing an existing Sonarr series (**Manage in Sonarr**), click per-season chips (`Specials`, `S1`, `S2`… showing downloaded/total episodes) to toggle season monitoring in real time, or tap **Search now** to trigger an immediate Sonarr search with inline confirmation.
- **Delete Movies & Series from Radarr / Sonarr**: On titles already linked in Radarr or Sonarr (**Manage in Radarr** / **Manage in Sonarr**), tap **Delete from Radarr** or **Delete from Sonarr** to open an inline confirmation prompt warning that disk/NAS files will be permanently deleted (also showing live Sonarr status, downloaded episodes, and size on disk for series). An **import exclusion** checkbox is checked by default to prevent Radarr/Sonarr lists from re-adding the title automatically, while your Trackarr watch status, rating, notes, and history stay preserved (and `Available` badges are cleared from episodes and the Next Episode Hero). On Sonarr deletion, leaving the exclusion checked marks the series *Deleted* with a **Re-add to Sonarr** workflow, whereas unchecking it returns cleanly to **Send to Sonarr**; re-pushing later clears matching exclusions automatically.
- **Prowlarr Releases**: Access incoming releases on `/releases` with multi-indexer filtering, year filtering, library presence filtering, 1-click **+ Add** to Trackarr, and 1-tap **Add & Send to Radarr/Sonarr**.

---

## 7. AniList Synchronization

When AniList OAuth is connected:
- **Automatic Push**: Episode watch events, status changes, and ratings push to AniList in the background.
- **Multi-Part & Prequel Trees**: Trackarr automatically maps multi-part seasons (such as *Attack on Titan Final Season*) to individual AniList media entries using its internal season parts resolver.
- **Season AniList Strip & Live Search**: View community scores per season and re-link specific anime entries with the edit button or *Link entry*. The season mapping sheet searches AniList using the series title and displays result cards (poster, Romaji/English title, format, year, episode count) that you can link in one tap, alongside a *Search on AniList.co ↗* browser shortcut and manual ID fallback.
- **Mapping Coverage & Manual Sync (`/admin/anilist`)**: Review mapped anime counts alongside direct links to anime seasons and movies missing an AniList ID. Use **Resync all to AniList** to queue deduplicated pushes for every mapped anime, or **Import / Catch up from AniList** to preview missing anime, episodes, and ratings in a dry-run sheet before importing. Existing Trackarr ratings and already-watched episodes are kept intact.
- **Token Expiry Warning**: If AniList rejects your session token, Trackarr shows an amber **Token expired** badge on the AniList card in `/admin`, pauses outbound sync, and sends a single localized notification linking back to `/admin/anilist` to reconnect.
- **Disconnection Safeguard**: Disconnecting AniList in *Admin ➔ AniList* opens a confirmation drawer (`ConfirmationDrawer`) to avoid accidental token revocation.

---

## 8. Q&A & Troubleshooting

### Why didn't my anime score push to AniList?
> **Answer**: AniList's API strictly rejects rating scores on anime entries whose status is still *Current/Watching*. Trackarr automatically holds the score and sends it the moment the anime status flips to **Completed** or **Dropped**.

### How does Trackarr handle split seasons like "Solo Leveling Season 2"?
> **Answer**: Trackarr queries AniList relations to trace prequel/sequel edges back to the root series. When confirmed, it automatically attaches the new entry as Season 2 of the parent series rather than creating a duplicate standalone show.

### Why do some cards show "CAUGHT UP" instead of "WATCHING"?
> **Answer**: "Caught Up" is a sub-state of Watching. It means you have watched all episodes that have aired up to today, while future episodes are still scheduled. When a new episode airs, the card switches back to "WATCHING".

### What if TMDB and TVDB disagree on external IDs?
> **Answer**: Trackarr's matching pipeline prioritizes TMDB as the primary source of truth, falls back to TVDB, and flags the item as **Pending Review** in Match Review so you can verify the match instead of silently accepting conflicting data.

### How do I reset my password if I lose access?
> **Answer**: Trackarr provides two recovery methods:
> 1. **From the Browser (Emergency Recovery Key)**:
      On the login screen (`/login`), click **"Forgot password?"**, enter the `TRCK-XXXX-XXXX-XXXX` emergency recovery key saved during initial setup, and set a new password. Trackarr will issue a new recovery key.
> 2. **From the Terminal (CLI)**:
      Run the built-in command in your container or host:
      ```bash
      docker exec -t trackarr trackarr reset-password --password="MyNewSecurePassword"
      ```
      *(Omit `--password` to enter it interactively. A new emergency recovery key is displayed upon completion).* 

### Why is the PWA showing older assets after an update?
> **Answer**: Service Workers aggressively cache web app bundles for instant offline access. Hard-refresh the page (or append `?t=1234` to the URL) to let the service worker install the new version.

### What causes a "database table is locked" error in logs?
> **Answer**: SQLite in WAL mode allows unlimited concurrent readers but only one active writer (`MaxOpenConns=1`). Trackarr handles transactions with automatic retry and short timeouts. Ensure custom external tools do not lock the SQLite database file during runtime.

### Can duplicate scrobbles occur if Jellyfin and Plex send simultaneous webhooks?
> **Answer**: No. Trackarr computes an event fingerprint (media ID + title + timestamp window) and discards duplicate scrobble events received within a short threshold.

### How do Jellyfin ratings sync with Trackarr?
> **Answer**: Inbound ratings from Jellyfin are captured via the Jellyfin Webhook plugin configured with the `UserDataSaved` notification type and `"rating": "{{Rating}}"` in its JSON payload. Scores are clamped and normalized to Trackarr's 1–10 scale. To populate your Jellyfin library with ratings already saved in Trackarr, run the **Sync All Ratings to Jellyfin** button in `/admin/jellyfin` (or `docker exec -t trackarr trackarr sync-jellyfin-ratings`) (supports dry-run mode via `DRY_RUN=1`) or use **Sync All Ratings to Jellyfin** in **Admin ➔ Media Servers (`/admin/jellyfin`)**.

### How do unwatched and already-watched Jellyfin media appear in Trackarr?
> **Answer**: Trackarr supports real-time webhook additions, scheduled unwatched sync, and manual watched catchup:
> - **Webhook (`ItemAdded`)**: Check **Item Added** alongside **Playback Start**, **Playback Stop**, and **User Data Saved** in your Jellyfin Webhook destination. Newly added `Movie` and `Series` items are added to Trackarr as *Plan to Watch* (*À voir*) while `Episode` events and already-tracked titles are untouched.
> - **Unwatched Media Sync**: Configure your Jellyfin Server URL, API Key, and User ID in **Admin ➔ Media Servers (`/admin/jellyfin`)**. Trackarr automatically imports missing unwatched movies and TV series on startup and every 24 hours (or anytime you click **Sync Unwatched Media**), never overwriting existing titles' watch status, ratings, or history.
> - **Manual Watched Catchup**: To import movies and episodes already marked watched in Jellyfin, click **Catch up Watched Media** on `/admin/jellyfin`. Trackarr first shows a mandatory dry-run preview (`BottomSheet`) before writing anything, never duplicates watch events on repeat runs, and preserves your existing Trackarr ratings.

