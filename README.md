# Trackarr

<div align="center">
  <img src="frontend/public/favicon.svg" alt="Trackarr Logo" width="128" height="128" />
  <h3>Lightweight Self-Hosted Media Tracker & Watchlist Manager</h3>
  <p>Track movies, TV series, and anime with automated Jellyfin/Plex scrobbling, multi-part anime season mapping, AI-assisted title reconciliation, and *arr automation.</p>

  [![CI](https://github.com/Soviann/trackarr/actions/workflows/ci.yml/badge.svg)](https://github.com/Soviann/trackarr/actions/workflows/ci.yml)
  [![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
  [![Go Version](https://img.shields.io/badge/Go-1.26.0-00ADD8?logo=go)](go.mod)
  [![Docker](https://img.shields.io/badge/Docker-Multi--Arch-2496ED?logo=docker)](https://ghcr.io/soviann/trackarr)
</div>

---

## 📸 Showcase

<div align="center">
  <video src="docs/assets/preview/trackarr-preview.mp4" poster="docs/assets/preview/trackarr-preview.jpg" controls width="100%">
    <a href="docs/assets/preview/trackarr-preview.mp4">▶ Watch the Trackarr Overview Video</a>
  </video>
  <br /><br />
  <table>
    <tr>
      <td align="center" width="33%">
        <img src="docs/assets/screenshots/mobile/01-library.webp" alt="Library Grid & Stats" width="100%" />
        <br />
        <sub><b>Library & Quick Stats</b></sub>
      </td>
      <td align="center" width="33%">
        <img src="docs/assets/screenshots/mobile/02-continue-watching.webp" alt="Continue Watching Queue" width="100%" />
        <br />
        <sub><b>Continue Watching Queue</b></sub>
      </td>
      <td align="center" width="33%">
        <img src="docs/assets/screenshots/mobile/03-title-detail.webp" alt="Title Detail & Ratings" width="100%" />
        <br />
        <sub><b>Title Details & Hero Backdrop</b></sub>
      </td>
    </tr>
    <tr>
      <td align="center" width="33%">
        <img src="docs/assets/screenshots/mobile/04-search.webp" alt="Instant Live Search" width="100%" />
        <br />
        <sub><b>Live Instant Search</b></sub>
      </td>
      <td align="center" width="33%">
        <img src="docs/assets/screenshots/mobile/05-filters-drawer.webp" alt="Advanced Filters Drawer" width="100%" />
        <br />
        <sub><b>Filters & Multi-Criteria Sorting</b></sub>
      </td>
      <td align="center" width="33%">
        <img src="docs/assets/screenshots/mobile/06-stats.webp" alt="Stats & Analytics" width="100%" />
        <br />
        <sub><b>Stats & Analytics Dashboard</b></sub>
      </td>
    </tr>
  </table>
  <br />
  <img src="docs/assets/screenshots/desktop/01-library.webp" alt="Desktop Fluid Grid & Lateral Navigation" width="100%" />
  <br />
  <sub><b>Desktop Fluid Grid & Collapsible Sidebar (≥ 1024px)</b></sub>
</div>

---

## ⚡ Why Trackarr?

- 🚀 **Ultra-Lightweight Go Backend**: Single binary with embedded SQLite WAL and embedded web assets. Idles at **under 30 MB of RAM**, perfectly suited for low-power Synology NAS, Unraid, TrueNAS, Raspberry Pi, and VPS.
- 📱 **PWA Mobile-First for Android**: Tailored specifically for Android devices (Chrome / Android PWA engine) with native share sheet integration (`Share to Trackarr`), haptic feedback, swipe gestures, universal undo countdowns, and instant pull-to-refresh.
- 🖥️ **Adaptive Desktop & Power Shortcuts**: Responsive fluid poster grid (2–3 columns on phone, 6–8+ columns on widescreen), collapsible lateral sidebar (240px ↔ 68px), and fast keyboard shortcuts (`Cmd+K` / `Ctrl+K` & `/` search, `Escape`, `Shift+Click` range select).
- 🎬 **Universal Scrobbling**: Real-time webhook scrobbling from **Jellyfin** and **Plex** with automatic watch time, progress tracking, and catch-up badges.
- 📆 **Multi-View Calendar & iCal Subscription**: Monthly grid, weekly timeline, and chronological lists with token-secured RFC 5545 calendar feed for Apple Calendar and Google Calendar.
- 🌸 **AniList 2-Way Sync & Multi-Part Anime**: Handles anime seasons split across multiple AniList entries (e.g. Cour 1 / Cour 2) with automatic bidirectional rating, progress, and status sync.
- 🤖 **AI-Assisted Title Matching**: Multi-tiered reconciliation engine (Plex/Jellyfin IDs ➔ TMDB ➔ TVDB ➔ AniList ➔ Google Gemini AI fuzzy resolution) for zero-headache metadata accuracy.
- 🏛️ **Sagas, Universes & Franchise Hub**: Compact glance rows, chronological timeline ordering, watch completion gauges, and 1-click addition of missing movies/series.
- 📺 **Streaming Watch Providers**: Configurable active subscriptions that show availability directly on cards and sheets (Netflix, Prime Video, Disney+, Apple TV+, Max, etc.).
- 📥 ***arr Automation (Radarr & Sonarr)**: Check library status directly on title detail sheets and push missing movies/shows straight to your Radarr/Sonarr download queues.
- ✨ **Trackarr Wrapped**: Annual viewing retrospective story player with Gemini AI viewing persona, top favorites, release rankings, and past archive gallery.
- 🎨 **4 Modern Themes**: In-app theme switcher featuring *Cyber Cyan*, *Sunset Coral*, *Emerald Teal*, and *Vault Amber*.

---

## 💡 Project Scope & Philosophy

Trackarr was originally built as a personal homelab media tracker and watchlist manager. It is designed to be ultra-lightweight, single-user focused, and tailored for self-hosters with a deliberate set of integrations (Plex, Jellyfin, AniList, Radarr, Sonarr, Prowlarr).

While the project is open-source, development focuses on keeping the codebase fast and sticking to this scope.

---

## 🚀 Quickstart with Docker Compose

Create a `docker-compose.yml` file:

```yaml
services:
  trackarr:
    image: ghcr.io/soviann/trackarr:latest
    container_name: trackarr
    restart: unless-stopped
    ports:
      - "8080:8080"
    environment:
      - PUID=1000
      - PGID=1000
      - TZ=Europe/Paris
      - DATA_DIR=/data
      # Optional: Pre-configure OAuth / TMDB keys (can also be configured via /admin UI)
      # - TMDB_API_KEY=your_tmdb_api_key
      # - GOOGLE_CLIENT_ID=your_client_id.apps.googleusercontent.com
      # - GOOGLE_ALLOWED_EMAIL=user@example.com
    volumes:
      - ./data:/data
      # Optional: Mount custom init scripts (runs on container startup)
      # - ./my-init-scripts:/docker-entrypoint-init.d:ro
```

Start the container:

```bash
docker compose up -d
```

Open `https://<your-trackarr-url>` (or `http://<server-ip>:8080`) in your browser to access the initial setup wizard.

> **Note:** HTTPS is required for PWA installation, Web Push notifications, and `Share to Trackarr` (except on `http://localhost`).

### 🔌 Custom Startup & Init Scripts

Trackarr can execute custom `.sh` scripts automatically during container startup:
- **Pre-start scripts (user level)**: Place `.sh` scripts in a directory mounted to `/docker-entrypoint-init.d/` or inside `./data/init.d/` in your persistent data folder. They execute as `appuser` right before Trackarr starts (e.g. SQLite backups, pre-fetching offline databases, webhook notifications).
- **Pre-init scripts (root level)**: Place `.sh` scripts inside a mounted `/docker-entrypoint-init.d/root.d/` directory to run system-level tasks before dropping privileges.

---

## 🛠️ Development & Local Setup

Trackarr runs entirely inside Docker for consistent, reproducible builds across macOS, Linux, and Windows:

```bash
# Clone repository
git clone https://github.com/Soviann/trackarr.git
cd trackarr

# Start development container
make up

# Start Vite frontend with hot-module reload (HMR)
make dev-frontend

# Run full test suite
make test        # Go backend unit tests
make test-front  # Vitest frontend tests + build verification
make lint        # golangci-lint
make lint-front  # TypeScript type-checking + i18n parity check
```

---

## 📚 Documentation

Detailed guides and specifications are available in the [`docs/`](docs/INDEX.md) folder:

### For Users & Self-Hosters
- [**Overview & Project Scope**](docs/user/overview.md): Core capabilities, non-goals, and mobile PWA installation.
- [**User Guide & Troubleshooting**](docs/user/user-guide.md): Gestures, library organization, rating system, and troubleshooting.
- [**Integrations & Webhooks**](docs/user/integrations.md): Jellyfin & Plex webhook setup, AniList OAuth, notifications, and Radarr/Sonarr setup.
- [**API Setup & Credentials**](docs/ops/api-setup.md): How to obtain TMDB, TVDB, Gemini AI, AniList, *arr, and MCP API keys.
- [**Deployment & Updates**](docs/ops/deployment.md): Production deployment on NAS/VPS, reverse proxy, topology diagram, and troubleshooting.
- [**Maintenance & Backups**](docs/ops/maintenance.md): Exports/imports, SQLite backups, daily cron, and CLI commands.

### For Developers & AI Assistants
- [**Codebase Map & Patterns**](docs/patterns.md): Architecture map, conventions, and topic routing.
- [**API Reference**](docs/dev/api-reference.md): Single authoritative list of all HTTP endpoints.
- [**Matching Pipeline & AI**](docs/dev/matching-pipeline.md): How titles are matched and reconciled via Gemini AI.
- [**AniList Synchronization**](docs/dev/anilist-sync.md): Multi-part anime mapping and synchronization lifecycle.

---

## 🔒 Security

For security vulnerability disclosures, please review our [Security Policy](SECURITY.md).

---

## 📄 License

Trackarr is open-source software licensed under the [MIT License](LICENSE).
