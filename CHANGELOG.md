# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and this project adheres to [Semantic Versioning](https://semver.org/lang/en/).

## [Unreleased]

## [v1.47.0] — 2026-12-29

### Fixed
- **Merged anime seasons in side stories & franchise relations**: AniList relation lookups now fall back to season-level `season_external_ids` (without duplicating rows on multi-season spans), and self-referential relations matching the current title are hidden from Season Side Stories and Franchise Relations so merged seasons are no longer recommended again or accidentally marked complete as a whole series.

### Added
- **Safe AniList sequel attachment confirmation**: Adding an AniList sequel URL on the Validate screen now checks the prequel chain and external IDs (blocking any conflicting or unshared TMDB/TVDB/IMDb IDs so distinct series are never merged as seasons) and offers an explicit two-choice prompt to either attach it to the matching series as Season N or add it as a separate title, backed by a conflict-checked `POST /api/titles/{titleID}/seasons/attach-anilist` endpoint.

## [v1.46.2] — 2026-12-28

### Fixed
- **Localized Passkey/WebAuthn & notification errors**: translated the 6 hardcoded English WebAuthn error fallbacks into EN/FR and wired the unused `notificationsCenter.loadError` key in `useNotifications`.
- **Localized duration formatting**: replaced hardcoded minute/hour suffixes in `FranchiseRelationsSection` and `SeasonSideStories` with i18n keys.
- **Documentation accuracy**:
  - Updated 15 stale pre-reorganization doc paths in `docs/patterns.md` and fixed the `POST /api/titles/{titleID}/episodes/batch-watch` route in `docs/ai/llm.md`.
  - Aligned the `COOKIE_SECURE` webhook-secret rule in `docs/ops/deployment.md` (removed `ARR_WEBHOOK_SECRET`, added `PUBLIC_URL` to the main env vars table).
  - Fixed duplicate text, the *Caught Up* badge color (*green*), and residual French inline labels in `docs/user/user-guide.md`.

### Changed
- **Documentation & i18n maintenance**:
  - Documented `webauthn_credentials` (migration 057), `trailer_key` / episode `overview` & `runtime` (migration 058), and `ai_*` settings in `docs/dev/database-model.md`, plus WebAuthn Passkeys and global session revocation in `docs/patterns.md`.
  - Documented Ollama and OpenAI-compatible AI providers in `docs/ops/api-setup.md` and `docs/dev/matching-pipeline.md`.
  - Updated stack versions (`Go 1.26.0`, `Preact 11`) and `make lint-front` description in `CONTRIBUTING.md` and `README.md`, added the webhook event table in `docs/user/integrations.md`, and translated the `CHANGELOG.md` header to English.
  - Removed 8 unused i18n keys from `en.ts` and `fr.ts`.

## [v1.46.1] — 2026-12-27

### Fixed
- **MCP batch-watch payload cap alignment (`cmd/trackarr-mcp`)**: raised the client-side JSON payload cap and tool description from `4,096` to `32,768` bytes to match the backend limit in `POST /api/titles/{titleID}/episodes/batch-watch`.

### Changed
- **Documentation reorganization & token efficiency**:
  - Split `docs/` by audience (`docs/user/`, `docs/ops/`, `docs/dev/`, `docs/ai/`, `docs/archive/`, `docs/assets/`) and updated `docs/INDEX.md` and `README.md`.
  - Consolidated all 152 HTTP routes into a single authoritative `docs/dev/api-reference.md`, slimmed `docs/patterns.md`, and turned `docs/ai/llm.md` into a compact invariants card (−65% startup LLM context tokens; −96% for `llm.md`).
  - Archived pre-`v1.40.0` changelog entries into `docs/archive/changelog-2026-08-to-12.md` (−85% `CHANGELOG.md` size), removed completed 2026 roadmaps, and adopted an **English-only** policy for all active docs and future changelog entries.
  - Added Tables of Contents to the Integrations and Maintenance guides, deployment troubleshooting and SSE Nginx config, `PUBLIC_URL` in `.env.example`, `factory/jobs/` in `.gitignore`, and 3 Mermaid diagrams (deployment topology, scrobble/sync flow, and database ER diagram).
  - Updated stale references (`Go 1.26.0`, `tokens.css`, `AdminBackups.tsx`, passkey routes, `make lint-front` i18n check, and `api-setup.md` TOC).
- **Compressed WebP screenshots**: converted all 8 English UI screenshots from PNG to WebP (`8.64 MB` → `1.18 MB`, −86%) and added `scripts/capture-screenshots.mjs` for repeatable mobile and desktop captures.

## [v1.46.0] — 2026-12-27

### Ajouté
- **Regroupement des alertes de téléchargement, heures calmes et centre de notifications (`060_notification_log`, `Coalescer`, `QuietHours`, `NotificationBell`, `NotificationSheet`)** :
  - **Journal intégré et cloche temps réel (`GET /api/notifications`, `POST /api/notifications/{id}/read`, `POST /api/notifications/read-all`)** : nouvelle table SQLite `notification_log` plafonnée aux 100 entrées les plus récentes (sans invalider les caches de lecture titres/stats/calendrier), routes authentifiées exclusivement par `JWTAuth` et diffusion SSE (`notification.created`, `notification.read`). Une icône cloche avec badge de non-lus (plafonné à `99+`) apparaît dans l’en-tête de la bibliothèque sur mobile (`< 1024px`) et dans la barre latérale sur desktop (`>= 1024px`), et ouvre un tiroir `BottomSheet` avec statuts (*Envoyée*, *Échouée*, *Ignorée*, *Différée*), bouton *Tout marquer comme lu* et liens internes vérifiés.
  - **Regroupement glissant sur 15 s (`notifications.Coalescer`)** : les webhooks `EventMediaDownloaded` de Radarr et Sonarr sont regroupés par titre sur une fenêtre glissante de 15 s. Un événement unique part tel quel, les packs d’épisodes additionnent leur compteur dans un seul message FR/EN et les doublons *Download* / *Upgrade* sur un même film sont fusionnés. Les alertes en attente sont vidées proprement à l’arrêt du serveur (délai de 5 s) avant la fermeture du flux SSE et de SQLite.
  - **Heures calmes et résumé matinal (`quiet_hours.go`, `AdminNotifications`)** : nouveaux réglages dans **Admin → Notifications** (`notif_quiet_enabled`, `notif_quiet_start`, `notif_quiet_end`, `notif_morning_digest`, évalués dans le fuseau horaire local du conteneur avec gestion du passage à minuit, validés côté API sur `PUT /api/admin/system-settings`). Pendant la plage active, les canaux push et externes sont mis en pause (hors tests manuels), les alertes sont enregistrées en *Différée* dans la cloche, puis un résumé matinal unique est envoyé à la sortie de plage si l’option est active.
- **Rattrapage d’épisodes « Marquer jusqu’ici (N) » (`EpisodeRow`, `TitleDetailBento`, `TitleDetail`)** : bouton compact (`min-height: 44px`) dans le panneau déplié d’un épisode (même sans synopsis ni durée) pour marquer tous les épisodes non vus jusqu’à cet épisode dans la saison active, sans inclure ceux déjà vus. Le bouton est isolé du clic de bascule et du geste de glissement horizontal, respecte le bouclier anti-spoilers (premier clic pour révéler le titre, second clic pour déplier le panneau) et propose une annulation pendant 5 s via `UndoSnackbar`.
- **Contrôles actifs et espace disque NAS dans le Centre de diagnostics (`/admin/diagnostics`)** :
  - **Espace disque NAS (`GET /api/arr/activity`, `ArrService.GetActiveQueue`)** : interrogation en parallèle de `/api/v3/diskspace` sur Radarr et Sonarr (délai de 4 s, cache mémoire de 15 s cloné en profondeur), déduplication des montages partagés (sources triées, capacité complète prioritaire, pourcentage libre borné entre 0 et 100) et isolation des erreurs disque pour ne jamais marquer une application joignable comme indisponible. L'interface affiche des jauges accessibles (`role="progressbar"`) passant en alerte sous `15 %` libre et en critique sous `5 %`.
  - **Suppression d'éléments de la file `*arr` (`DELETE /api/arr/queue/{app}/{queueID}`)** : nouvel endpoint protégé par `arr:write` avec validation stricte de `{app}` (`radarr`|`sonarr`) et `{queueID}`, suppression du client de téléchargement activée par défaut (`remove_from_client=true`), mise sur liste noire désactivée par défaut (`blocklist=false`), erreurs assainies et invalidation du cache d'activité uniquement en cas de succès (`200`/`204`). Dans `/admin/diagnostics`, chaque téléchargement propose un bouton *Retirer* ouvrant un tiroir de confirmation (`ConfirmationDrawer` avec options en ligne) qui conserve le tiroir ouvert en cas d'erreur et rafraîchit la file après confirmation.
  - **Déclenchement manuel des tâches planifiées (`POST /api/admin/scheduler/{job}/run`, `Scheduler.RunJobNow`)** : liste blanche de 5 tâches (`covers_fetch`, `extended_credits`, `jellyfin_unwatched`, `maintenance`, `metadata_refresh`) protégée exclusivement par `JWTAuth` (clés API refusées en `401`). Un verrou par tâche empêche toute exécution simultanée (`409 Conflict`) tout en laissant des tâches distinctes tourner en parallèle, sous suivi `shutdownWG` et récupération des paniques. Les 5 tâches apparaissent dès le chargement dans `/admin/diagnostics` (badge *Jamais exécutée* avant le premier lancement) avec leur bouton *Lancer*, tandis que `covers_cleanup` reste en lecture seule.
- **Parité v3 du serveur MCP `trackarr-mcp` (`cmd/trackarr-mcp`)** : ajout de 6 nouveaux outils (27 au total) sans modifier le backend REST :
  - `trackarr_get_calendar` (`GET /api/calendar/events`, `library:read`) : événements du calendrier sur une plage `YYYY-MM-DD` avec filtre `type` optionnel (omis quand vide ou `all`) et réponse compactée.
  - `trackarr_get_recommendations` (`GET /api/titles/{id}/recommendations`, `library:read`) et `trackarr_get_trending` (`GET /api/discover/trending`, `library:read`) : recommandations TMDB et tendances hebdomadaires réconciliées avec la bibliothèque locale, au format compact.
  - `trackarr_batch_watch_episodes` (`POST /api/titles/{titleID}/episodes/batch-watch`, `library:write`) : marquage vu/non vu par lot avec `watched` obligatoire et contrôle client de la limite JSON de 4 096 octets avant envoi.
  - `trackarr_manage_share` (`/api/titles/{id}/share`) : consultation (`get`, `library:read`, réponse `204` convertie en `{ "active": false }`), création (`create`, `library:write`) et révocation (`revoke`, `library:write`) des liens de partage publics, sans journaliser les jetons ni les URL de partage.
  - `trackarr_refresh_title` (`POST /api/titles/{id}/refresh`, `library:write`) : rafraîchissement asynchrone par défaut (`202 Accepted`) ou synchrone via `sync=true` (`200 OK`, délai pouvant atteindre 30 s).

### Modifié
- **Classement des Spéciaux (`S0`) et raccourcis clavier (`TitleDetailBento`, `TitleDetail`)** : les saisons régulières (`S1`, `S2`, …) s’affichent désormais avant les Spéciaux (`S0`), présentés sous le libellé localisé **Specials** / **Spéciaux** (avec `S0` conservé dans les messages d’annulation de saison complète). Les raccourcis clavier `1..9` et `0` excluent la saison `0`.
- **Limite et découpage SQL de `POST /api/titles/{titleID}/episodes/batch-watch`** : corps JSON porté de `4 096` à `32 768` octets, plafond explicite à `2 000` identifiants (`400 Bad Request` au-delà, sans écriture en base) et découpage `IN (...)` par paquets de `500` identifiants dans `BatchMarkWatched`, `BatchMarkUnwatched` et `distinctSeasonIDs` (fermeture explicite des curseurs par paquet et déduplication inter-paquets pour éviter les pushs AniList en double).
- **Filtre de recherche sur `trackarr_list_releases` et prompt `weekly_briefing` (`cmd/trackarr-mcp`)** : ajout du paramètre optionnel `query` (transmis encodé en `?q=` lorsqu'il n'est pas vide) sur `trackarr_list_releases` et prise en charge de `trackarr_get_calendar` dans le prompt `weekly_briefing` en complément de `trackarr_get_upcoming`.
- **Événements SSE temps réel et arrêt du polling admin (`EventBroker`, `Library`, `ContinueWatching`, `TitleDetail`, `Admin`)** : partage d’un `EventBroker` unique entre le routeur HTTP, `LibraryService`, `ArrWebhookService`, `BackgroundService` et `TaskQueueWorker`. Les événements `title.mutated`, `refresh.progress` et `counts.changed` partent uniquement après commit SQLite (et hors verrou), regroupés par lot pour limiter le trafic. Côté client, `Library`, `ContinueWatching` et `TitleDetail` temporisent les rafraîchissements `title.mutated` de 500 ms (filtrés par identifiant sur la fiche titre), et `Admin` suspend son polling toutes les 2 secondes tant que le flux SSE est connecté tout en appliquant `refresh.progress` et `counts.changed` en direct.
- **Tags de regroupement Web Push (`PushService`, `sw.js`)** : prise en charge d’un champ `tag` optionnel dans les payloads Web Push via `notifications.WithTag` / `TagFromContext` (repli sur le nom d’événement sémantique si différent de `notification`, omis sinon). Le service worker lit désormais `data.tag || 'trackarr'`.
- **Cache LRU borné pour Prowlarr (`ProwlarrService`)** : remplacement de la map mémoire non bornée par un cache `golang-lru/v2` limité à 64 entrées, tout en conservant les TTL de 10 minutes (liste par défaut) et 2 minutes (recherches) et en supprimant les entrées expirées à la lecture.

### Corrigé
- **Rafraîchissement et accord singulier du centre de notifications (`NotificationSheet`, `Coalescer`)** : l’ouverture du tiroir `NotificationSheet` force désormais un rafraîchissement pour rattraper d’éventuelles coupures SSE brèves, et le libellé français de repli du regroupement utilise `(+1 autre)` au singulier.
- **Contrats API de la palette de commandes (`CommandPalette.tsx`)** : correction du marquage rapide d’épisode et de son annulation (`PATCH /titles/:id/episodes/:epId` sans corps), de la résolution d’URL (`GET /titles/resolve?q=...` typé `MatchResult`, avec garde sur `names` et lecture de l’année sur 4 chiffres) et de l’ajout rapide (`POST /titles` avec `names: TitleName[]`, sans champ `title` ni identifiants externes vides ou nuls).

## [v1.45.0] — 2026-12-25

### Ajouté
- **Tri des résultats de recherche avec Pertinence par défaut (`Search.tsx`, `FilterBasicsTab.tsx`, `title_search.go`)** : le sélecteur de tri est désormais accessible sur `/search` avec **Pertinence** activé par défaut (sens unique du plus au moins pertinent), ainsi que tous les tris de la bibliothèque (*Dernière mise à jour*, *Titre*, *Date de sortie*, *Note*, *Date d’ajout*, *Dernier visionnage*) dans les deux sens croissant/décroissant (valeurs nulles placées en fin de liste).
- **Notification dédiée « Série annulée » (`notif_series_cancelled`, `series_cancelled`)** : les alertes de changement de statut TMDB distinguent désormais les séries terminées (`ended` → `« Série terminée »`) des séries annulées (`cancelled` → `« Série annulée »`), avec deux interrupteurs indépendants dans **Admin → Notifications** et les traductions FR/EN correspondantes (`FormatSeriesCancelled`).

## [v1.44.1] — 2026-12-25

### Corrigé
- **Plantage lors de la résolution d'une URL TVDB sur `/admin/validate` (`Pipeline.ResolveURL`, `Validate.tsx`)** : les URL `thetvdb.com/series/<slug>` et `thetvdb.com/movies/<slug>` transmettent désormais le nom renvoyé par TVDB à la recherche TMDB/AniList lorsqu'aucune correspondance n'est présente dans la table de références croisées, et passent par le contrôle d'identité (`MatchSourceNone` / `resultHasIdentity`) au lieu de renvoyer un résultat vide (`names: null`). La vue `Validate` protège également l'accès à `resolved.names` pour éviter toute erreur `TypeError` au rendu.

## [v1.44.0] — 2026-12-22

### Ajouté
- **Page dédiée *Sauvegarde & Gestion des Données* (`/admin/backups`)** : déplacement de la section d'exports 1-clic, de la zone d'import avec prévisualisation *dry-run* et du coffre de sauvegardes automatiques quotidiennes hors du tableau de bord `/admin` vers `AdminBackups.tsx` (avec `AdminHeader`). `/admin` conserve une carte de navigation dédiée dans *Sécurité & Maintenance* affichant le nombre d'archives disponibles.

### Modifié
- **Rotation glissante sur 7 jours des sauvegardes automatiques (`BackupService.PruneAutomatedBackups`)** : extraction de la purge dans une méthode dédiée exécutée en `defer` dans `WriteAutomatedBackups` (même en cas d'échec de snapshot), avec suppression des archives `trackarr-YYYY-MM-DD.(db|json).gz` dépassant 7 jours par date du nom de fichier **ou** par date de modification (`ModTime`), journalisation des suppressions et libellé mis à jour dans l'interface (`en.ts`, `fr.ts`).

### Corrigé
- **Recherche de saison AniList dans `RematchSheet` (`getAniListSearchName`)** : la recherche automatique et le lien externe `anilist.co` privilégient désormais le titre `x-romaji`, puis `en`, `original_title` et `ja` avant de se rabattre sur le nom affiché (`getName(title)`), évitant les recherches infructueuses sur le nom français.

## [v1.43.0] — 2026-12-21

### Ajouté
- **Liaison AniList multi-saisons (1→N)** :
  - **Agrégation des pushs (`AniListPushService.PushSeasonState`, `SeasonRepository.ListWithProgressByTitleID`)** : possibilité de lier un même identifiant AniList à plusieurs saisons TMDB/TVDB consécutives sans migration SQL (`season_external_ids`). Les épisodes vus et totaux sont agrégés sur les saisons non-S0 partagées, les pushs sont ignorés avec avertissement si une saison mélange fiche partagée et multi-parties, un total AniList inconnu avec une saison non synchronisée empêche la complétion prématurée, la progression `COMPLETED` est bornée au total effectif et le backfill des métadonnées s'exécute une seule fois pour toutes les lignes liées.
  - **Aperçu et liaison par lot validée (`GET /api/titles/{titleID}/seasons/{seasonID}/anilist/span-preview`, `POST /api/titles/{titleID}/seasons/{seasonID}/anilist`)** : nouvel endpoint d'aperçu en lecture (`readDB`, limité à 30 req/min, vérification de propriété avant appel AniList, arrêt sur `incomplete_seasons`, `already_mapped`, `matched` ou `end_of_seasons`) et extension du `POST` avec `season_ids[]` optionnel (plafonné à 100, dédupliqué, corps JSON à 4 096 octets, vérification transactionnelle de propriété renvoyant `400` et mise en file d'un unique `anilist_push_season`).
  - **Confirmation en ligne dans `RematchSheet`** : affichage d'une vue de confirmation à 3 actions (*Lier Sx–Sy*, *Lier Sx uniquement*, *Annuler*) directement dans la `BottomSheet` existante (sans modale imbriquée), repli vers une liaison simple saison en cas d'erreur d'aperçu, annulation via `Échap`/arrière-plan/retour sans fermer la fiche et conservation de l'état avec `ErrorBanner` en cas d'erreur d'enregistrement.

### Modifié
- **Déduplication des rafraîchissements AniList (`background_anilist.go`)** : `refreshAniListSeasonScores` et `refreshAniListRelations` interrogent l'API AniList et attendent le limiteur de débit une seule fois par `external_id` unique (mise en cache négative des erreurs sur la passe du titre et mise à jour de toutes les saisons liées).

### Corrigé
- **Protection du découpage TMDB pour les fiches AniList partagées (`background_tmdb.go`)** : `refreshSeriesFromTMDB` n'écrase plus le nombre d'épisodes d'une saison avec le total combiné d'une fiche AniList liée à plusieurs saisons, préservant le découpage par saison.

## [v1.42.1] — 2026-12-21

### Corrigé
- **Finitions i18n et nettoyage dans Trackarr Wrapped (`Wrapped.tsx`, `en.ts`, `fr.ts`)** :
  - Gestion du singulier pour le compteur d'épisodes distincts (`wrapped.seriesEpisodeSingle` : `1 ep` / `1 épisode`).
  - Localisation des guillemets des citations du persona IA (`wrapped.quoteFormat` : `"{quote}"` en anglais, `« {quote} »` en français).
  - Suppression du repli devenu inaccessible dans `SlideRewatch` et de la clé inutilisée `wrapped.noFavorites`.

### Sécurité & Infrastructure
- **Correction des alertes `npm audit` (`frontend/package.json`, `frontend/package-lock.json`)** : mise à niveau de `node-html-parser` (`^9.0.22`) pour porter `css-what` à `8.1.0` (alerte Dependabot #41) et mise à jour de `semver` vers `6.3.2` (dépendances transitives de build).

## [v1.42.0] — 2026-12-21

### Ajouté
- **Import universel IMDb CSV et Letterboxd CSV/ZIP (`internal/service/backup_importers.go`, `backup.go`, `Admin.tsx`)** :
  - Prise en charge native des exports **IMDb CSV** (en-têtes `const`, `title type`, `your rating`, `date rated` ; détection avec BOM UTF-8, `confirmed` + enrichissement post-commit pour les ID `tt...` valides, repli en `pending_review` sinon, mise à jour de `last_watched_at` sans créer de faux `watch_events`) et **Letterboxd CSV / ZIP multi-fichiers** (`watched.csv`, `ratings.csv`, `watchlist.csv`, `reviews.csv` fusionnés par URI ou nom + année, conversion des demi-étoiles vers 1–10, notes personnelles tronquées à 10 000 caractères sans jamais écraser les notes existantes, import en `pending_review`).
  - Ajout du champ `format` sur `BackupSummaryResult` (`IMDb CSV`, `Letterboxd CSV`, `Letterboxd ZIP`, `Trackarr JSON v2`, `Simkl`, `Trackarr CSV`) affiché sous forme de badge dans la prévisualisation *dry-run* de `/admin`.
  - Renforcement de l'extraction ZIP en mémoire : plafond de `1 000` entrées, `50 Mo` par fichier et `100 Mo` extraits au total par archive, avec filtrage des dossiers, fichiers cachés et segments `__MACOSX/`.
- **Ajout par lot sur `/add` (`BatchImportSheet.tsx`, `Add.tsx`)** :
  - Nouveau bouton **Ajout par lot** ouvrant un `BottomSheet` raccordé à `POST /api/titles/batch` : saisie multiligne (URL IMDb, TMDB, TVDB ou AniList avec ou sans `https://`, `Titre (AAAA)` ou titre simple, lignes vides ignorées), sélecteur de statut par défaut (`plan_to_watch` par défaut) et compteur en direct `N / 100` bloquant l'envoi si la liste est vide ou dépasse 100 entrées.
  - Conservation du texte saisi en cas d'erreur réseau (`ErrorBanner`), invalidation conditionnelle du cache local quand `created > 0` et résumé détaillé par ligne (liens cliquables vers `/title/:id` sans jamais injecter d'URL utilisateur brute dans `href`, erreurs inline et bouton *Nouveau lot*).
- **Alerte d'expiration du jeton AniList (`anilist_token_expired`, `GET /api/admin/counts`, `Admin.tsx`)** : notification localisée (FR/EN, lien vers `/admin/anilist`) envoyée une seule fois lors du passage de `settings.anilist_token_invalid` de faux à vrai après commit SQLite (partagée par `AniListPushService` et `AniListSyncService` sur HTTP `401`), et badge d'avertissement ambre (*Jeton expiré*) sur la carte AniList de `/admin`. Les rejets `401` suivants restent silencieux jusqu'à la reconnexion OAuth.
- **Couverture AniList, renvoi groupé et import entrant manuel (`GET /api/admin/anilist/coverage`, `POST /api/admin/anilist/push-all`, `POST /api/admin/anilist/sync-inbound`)** :
  - Carte *Couverture des associations* sur `/admin/anilist` comptant les animes associés ainsi que les saisons et films sans identifiant AniList (jusqu'à 200 entrées cliquables vers `/title/:id`).
  - Bouton *Tout renvoyer vers AniList* mettant en file une tâche dédupliquée (`anilist_push_season:<id>`, `anilist_push_movie:<id>`) par saison ou film associé et réveillant les tâches en sommeil via `TaskWriter.EnqueueResult`, sans dupliquer les tâches déjà en attente ou en cours.
  - Bouton *Importer / Rattraper depuis AniList* avec aperçu *dry-run* obligatoire dans un `BottomSheet` (jusqu'à 50 titres ; `dry_run` vaut `true` par défaut côté API) avant tout ajout : crée les animes manquants (`match_source = 'anilist_sync'`, enrichissement `enrichment` avec verrou AniList), marque les épisodes non vus avec des événements `backfill`, ajoute les notes manquantes sans écraser les notes Trackarr existantes, respecte les décalages multi-parties (et ignore les saisons dont une partie précédente n'a pas de nombre d'épisodes connu) et n'envoie aucun push sortant en écho.
  - Les trois routes sont protégées exclusivement par `JWTAuth` ; un jeton manquant renvoie `400`, un jeton invalide renvoie `409` (avec rafraîchissement immédiat du bandeau sur `/admin/anilist`), et les erreurs amont AniList sont assainies en `502` sans exposer de jeton ni de corps brut.

### Sécurité & Infrastructure
- **Mises à jour de dépendances (Dependabot #121, #122, #124)** : `actions/setup-node` (`7.1.0` → `7.2.0`), `vite` (`8.3.8` → `8.4.4`), `github.com/golang-jwt/jwt/v5` (`5.3.1` → `5.4.0`), `github.com/mark3labs/mcp-go` (`1.6.0` → `1.10.0`), `github.com/mattn/go-sqlite3` (`1.14.53` → `1.14.55`), `golang.org/x/crypto` (`0.59.0` → `0.62.0`), `golang.org/x/image` (`0.48.0` → `0.49.0`) et `golang.org/x/text` (`0.44.0` → `0.45.0`).

## [v1.41.1] — 2026-12-18

### Modifié
- **Contraste et cohérence des thèmes (`LivePlaybackDrawer`, `FranchiseRelationsSection`, `SeasonSideStories`, `TitleDetail`, `PosterCard`, `SeasonAniListStrip`)** : Utilisation de `var(--accent-fg)` / `var(--bg)` sur les boutons d'action accentués et de statut (suppression du blanc forcé peu lisible sur Vault, Cyber et Emerald, ainsi que des `!important` sur `.successBtn`), remplacement des gris figés de `SeasonAniListStrip` par les tokens de thème et passage des badges `.sortCaption` de `8px` à `10px`.
- **Ergonomie mobile à une main (`CalendarIcalModal`, `ActionDrawer`, `SearchBar`, `TitleHistory`, `AdminHeader`)** : Migration de `CalendarIcalModal` vers le tiroir `BottomSheet` (glisser-déposer vers le bas, bouton retour Android et modale centrée sur desktop ≥ 768 px), zones tactiles invisibles `44×44px` sur les boutons de fermeture/retour/effacement et poignée/boutons d'`ActionDrawer` portés à `44px`.
- **Affichage épuré sur `/stats` (`Stats.module.css`)** : Suppression de la bordure latérale épaisse (`border-left: 3px solid var(--accent)`) sur la carte de résumé.
- **Animations plus fluides (`AdminNotifications`, `AdminSettings`, `ActionDrawer`, `EpisodeRow`, `Admin`)** : Passage des interrupteurs de `left` à `transform: translateX(...)`, retrait de `bottom` de la transition d'`ActionDrawer` et restriction de `will-change` aux seuls états en cours de glissement.
- **Contexte produit (`PRODUCT.md`)** : Ajout de `PRODUCT.md` documentant le positionnement PWA mono-utilisateur, la priorité mobile à une main et les contraintes multi-thèmes.

### Corrigé
- **Variables CSS non définies** : Remplacement de 15+ variables orphelines (`--danger`, `--color-error`, `--text-main`, `--text-secondary`, `--muted`, `--mono`, `--font-size-base`, `--border-focus`, `--border-mute`, `--border-subtle`, `--bg-elev1`, `--bg-hover`, `--bg-card`, `--ink-muted`, `--ink-secondary`, `--radius-full`, `--radius-input`, `--radius-md`) par leurs équivalents dans `tokens.css` (17 fichiers mis à jour).

## [v1.41.0] — 2026-12-18

### Ajouté
- **Trackarr Wrapped — refonte éditoriale façon Spotify Wrapped (`Wrapped.tsx`, `Wrapped.module.css`, `stats_wrapped.go`)** :
  - Diapositives *Coups de Cœur* plein écran par catégorie non vide (`Films`, `Séries TV`, `Anime`) avec couverture hero nette en arrière-plan, teinte dynamique dérivée de `accent_hex`, titre `#1` flottant et bande `#2`/`#3` épurée.
  - Regroupement de *Meilleures Sorties* en une seule diapositive podium à 3 colonnes triée par note décroissante (affiches éditoriales sans bordure, note en coin et teinte issue du meilleur titre).
  - Exposition des métriques d'habitudes (`WrappedHabits`) déjà calculées pour Gemini : nouvelles diapositives **Plus Gros Binge** (compteur animé, affiche et date) et **Votre Rythme** (jauge Oiseau de nuit / Spectateur de jour, jour favori, mois record et meilleure série).
  - Animations de compteurs (`useCountUp`, respectant `prefers-reduced-motion`), barres de genres proportionnelles animées par `transform: scaleX`, typographie éditoriale sans cartes imbriquées (`tabular-nums`, filets fins) et chevrons de navigation gauche/droite au survol desktop.
- **Trackarr Wrapped — séparation épisodes uniques / revisionnages (`WrappedTitleItem`, `stats_wrapped.go`)** : Ajout de `distinct_episodes` et `rewatch_count` (`round(watch_count / distinct_episodes) - 1` si `> 1`) pour les séries et anime, avec toutes les requêtes Wrapped strictement limitées aux `watch_events` de l'année ciblée.

### Corrigé
- **Trackarr Wrapped — navigation latérale & typage (`Wrapped.tsx`, `internal/model/stats.go`)** : Correction des zones de clic gauche/droite désormais actives sur toute la hauteur/largeur du viewport (mobile et desktop, sans bloquer le scroll), suppression de la bordure latérale épaisse sur la citation persona, garde `null` sur `getCoverUrl(champion.cover_url)` et alignement `gofmt` de `WrappedTitleItem`.

## [v1.40.2] — 2026-12-18

### Modifié
- **Génération annuelle de Trackarr Wrapped au 15 décembre** : mise à jour de `Scheduler.CheckAnnualWrapped` (`checkAnnualWrappedAt`) pour planifier automatiquement la génération du snapshot annuel dès le 15 décembre de chaque année (tout en conservant la vérification de rattrapage de l'année précédente si nécessaire).

## [v1.40.1] — 2026-12-18

### Modifié
- **Épuration de la hero cover sur `TitleDetail`** : déplacement du badge de statut vers *Media Details*, du compteur `×N` vers la ligne *Watch History* (`FranchiseRelationsSection`), du bouton `▶ Trailer` dans l'en-tête de la carte *Overview*, et du bouton *Check Prowlarr* sur la ligne *Radarr / Sonarr* (icône SVG et style unifiés).

### Corrigé
- **Marges mobiles de `NextEpisodeHero`** : alignement des bandeaux *Estimated total runtime* et *Movie watchlist* sur les marges latérales (`var(--space-lg)`) des autres cartes en vue mobile.

## [v1.40.0] — 2026-12-18

### Ajouté
- **Relance groupée des tâches mortes (`/admin/tasks`, `POST /api/admin/tasks/batch-retry`)** : ajout d’un bouton *Réessayer la sélection* / *Retry selected* dans la barre d’action multiple lorsque la sélection contient au moins une tâche `dead`, permettant de remettre en file (`pending`) uniquement les tâches mortes sélectionnées (jusqu’à 1 000 identifiants par requête) tout en laissant les tâches `pending` ou `running` intactes et en conservant la sélection si une erreur survient.
- **Recommandations contextuelles sur la fiche d’un titre (`GET /api/titles/{id}/recommendations`)** : carrousel horizontal « Recommandations similaires » affiché en bas de `TitleDetail` (chargement différé au défilement via `IntersectionObserver` sur tablette et desktop, ou à la demande sur mobile) avec repli automatique TMDB sur `/similar`, filtre *Masquer en collection*, accès direct aux fiches déjà suivies et ajout rapide (*+ À voir* avec annulation sous 5 s, ou *Radarr* / *Sonarr* avec résolution des identifiants externes).
- **Tendances hebdomadaires sur la page d’ajout (`/add`, `GET /api/discover/trending`)** : lorsque la recherche est vide, affichage des tendances de la semaine filtrables par onglets (*Tous*, *Films*, *Séries*, *Animés*) avec masquage des titres déjà suivis, liens directs vers la collection, ajout en un clic (*+ À voir* / *+ En cours*) avec annulation, maintien de la détection d’URL et repli vers l’accueil manuel si TMDB est indisponible.
- **Limitation de débit & cache amont TMDB** : raccordement de `Pipeline` et du client TMDB au limiteur partagé `APILimiter` (conservé lors des rechargements à chaud) et mise en cache mémoire dédiée (`6 h` pour les recommandations, `1 h` pour les tendances) sans tag `titles`, tout en réconciliant à chaque requête l’état local (`in_library`, statut, note personnelle, identifiants `*arr`) sur `(type, tmdb_id)`.

### Modifié
- **Index relationnel des crédits (`title_credits`, migration `059_title_credits`)** : remplacement des lectures JSON sur `titles.credits` par une table relationnelle indexée (`idx_title_credits_norm_role`, `idx_title_credits_title`), maintenue dans les transactions d’écriture (`TitleWriter` : `Create`, `Update`, `UpdateCreditsCatchUp`, `Merge`, suppression en cascade `ON DELETE CASCADE`) et initialisée une seule fois au démarrage (`BackfillTitleCredits`). La recherche de personnalités (`GET /api/people`), le filtrage par personne et rôle (`GET /api/titles`), le radar filmographique (`ListByPersonNames`) et les classements *Top Cast & Crew* de `/stats` interrogent directement cet index sans désérialisation JSON ni `json_each`, tout en conservant intactes la colonne `titles.credits` et la génération de Trackarr Wrapped.
- **Organisation modulaire du code** : répartition de la synchronisation Jellyfin (`jellyfin_client.go`, `jellyfin_ratings.go`, `jellyfin_unwatched.go`, `jellyfin_catchup.go`), séparation des requêtes de statistiques (`stats_overview.go`, `stats_credits.go`, `stats_wrapped.go`) et extraction de quatre sous-composants dans `frontend/src/components/` (`TitleDetailHero.tsx`, `TitleDetailRatingsCard.tsx`, `TitleDetailBento.tsx`, `TitleDetailCastCrew.tsx`) sans changement fonctionnel.
- **Déplacement du bouton `+ Rewatch` dans *Watch History*** : retrait du bouton `+ Rewatch` de la hero cover de `TitleDetailHero` pour le placer dans l'en-tête du tiroir *Watch History* (`TitleHistory`), aligné avec le bouton de fermeture `✕` (`28px`).

### Corrigé
- **Compteur de validations en attente (`GET /api/admin/counts`)** : inclusion des titres `unconfirmed` en plus de `pending_review` dans `pending_validations`, alignant le badge d’administration sur `TitleRepository.ReviewCount` (`GET /api/titles/review-count`).

---

> Older releases (`v0.44.0` – `v1.39.x`, historical French entries) are archived in [docs/archive/changelog-2026-08-to-12.md](docs/archive/changelog-2026-08-to-12.md).
> Going forward, all new `CHANGELOG.md` entries are written in **English**.
