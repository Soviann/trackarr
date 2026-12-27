# Journal des modifications (Changelog)

Toutes les modifications notables apportées à ce projet sont consignées dans ce fichier.

Le format est basé sur [Keep a Changelog](https://keepachangelog.com/fr/1.1.0/) et ce projet adhère à la gestion sémantique de version ([Semantic Versioning](https://semver.org/lang/fr/)).

## [Unreleased]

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

## [v1.39.1] — 2026-12-18

### Corrigé
- **Lint CI (`admin_settings.go`) & Workflow Dependabot** : Correction de la signature de `testGemini` (`error` retourné en dernier selon la règle `ST1008`) et suppression du heredoc sensible à l'indentation dans le workflow `dependabot-antigravity-fix.yml`.

## [v1.39.0] — 2026-12-18

### Ajouté
- **Synchronisation temps réel (SSE)** : Nouveau flux `GET /api/events` avec courtier mémoire (`EventBroker`) et connexion partagée entre onglets (`useEventStream` + `BroadcastChannel`), mettant à jour instantanément la lecture en cours avec repli automatique sur le polling.
- **Révocation des sessions JWT & Passkeys WebAuthn** : Validation atomique de `token_version` (`ver`), révocation automatique lors d'un changement/réinitialisation de mot de passe, bouton « Déconnecter tous les autres appareils » et authentification biométrique Passkeys (strictement désactivés lorsque l'authentification par reverse proxy est active).
- **Support IA multi-fournisseurs** : Client compatible OpenAI (`Ollama` local, LM Studio, OpenRouter, Mistral, Groq, OpenAI) et sélection dynamique du modèle IA (y compris Gemini) depuis les paramètres système avec bouton de test unifié.
- **Coffre-fort des sauvegardes automatiques** : Liste, déclenchement manuel, téléchargement, suppression et restauration (avec aperçu *dry-run* obligatoire) des archives quotidiennes depuis `/admin`.
- **Bandes-annonces TMDB & Bouclier anti-spoilers** : Extraction de `trailer_key` TMDB avec lecteur modal `youtube-nocookie.com` chargé uniquement au clic, synopsis/durée dépliables par épisode et bouclier anti-spoilers masquant titres et résumés des épisodes non vus.
- **Palette de commandes universelle (`Cmd+K` / `Ctrl+K`)** : Recherche unifiée (bibliothèque, personnalités, pages, thèmes), actions rapides au clavier (`+1 Épisode`, statut) et ajout direct par collage d'URL IMDb/TMDB/AniList.
- **Radar qualité Prowlarr** : Détection déterministe des tags qualité (`4K`, `HDR10`/`DV`, `REMUX`/`BluRay`/`WEB-DL`, `MULTI`/`VFF`/`VOSTFR`, `CAM/TS`), filtres dédiés, recherche `?q=` et raccourci depuis les fiches *À voir*.

### Modifié
- **Assouplissement de `task_queue.task_type`** : Suppression de la contrainte SQLite `CHECK(task_type IN (...))` au profit d'une validation Go dans `model.IsValidTaskType` / `TaskWriter.Enqueue`.

## [v1.38.7] — 2026-12-16

### Corrigé
- **Préservation du lien AniList lors d'un rematch** : Transmission de l'`anilist_id` et du drapeau `is_anime` existants dans le payload d'enrichissement de `TitleService.Rematch`, et copie automatique de l'`anilist_id` du titre sur la Saison 1 (`StampIfEmpty`) lors de la création/mise à jour des saisons par `refreshFromTMDB` et `refreshFromTVDB`, sans écraser une association de saison déjà confirmée.

## [v1.38.6] — 2026-12-16

### Corrigé
- **Qualité & Lint CI (`cmd/trackarr-mcp` & `handler/spa`)** : Résolution des alertes `golangci-lint` (`gocritic: exitAfterDefer` dans `cmd/trackarr-mcp/main.go` et `staticcheck: QF1012` dans `internal/handler/spa.go`).

## [v1.38.5] — 2026-12-16

### Corrigé
- **Localisation des titres d'épisodes (`TVDB` & `TMDB`)** : Prise en compte du paramètre `metadata_language` lors de la synchronisation des épisodes (`TVDBClient.GetSeriesEpisodes` via `/series/{id}/episodes/official/{lang}` avec repli vers `eng` puis langue d'origine pour les épisodes non traduits, et `TMDBClient.GetTVSeasonEpisodes` avec le paramètre `language`).

## [v1.38.4] — 2026-12-14

### Corrigé
- **Localisation & cohérence UI (`i18n`)** : Traduction des sources de correspondance manquantes (`jellyfin_sync`, `jellyfin_webhook`, `prowlarr`, `batch`) dans la revue des correspondances et la fiche titre, harmonisation des unités de taille de fichiers (`formatBytes`) dans les releases et la prévisualisation d'import, et factorisation des locales régionales (`getLocaleTag`) ainsi que du libellé *Anime* dans le calendrier et les sorties à venir.

## [v1.38.3] — 2026-12-13

### Corrigé
- **Centre de diagnostics (`/admin/diagnostics` & `ArrService.GetActiveQueue`)** : Préservation des tranches vides non nulles (`[]` au lieu de `null`) dans le cache de 15 s de `/api/arr/activity` et ajout de protections défensives dans `AdminDiagnostics` afin d'éviter l'erreur `TypeError: Cannot read properties of null (reading 'length')` lors d'un accès depuis le tableau de bord Admin ou d'un rafraîchissement.

## [v1.38.2] — 2026-12-13

### Corrigé
- **Test de connexion Prowlarr (`TestArr`)** : Interrogation de `/api/v1/system/status` pour Prowlarr au lieu de `/api/v3/system/status` (réservé à Radarr et Sonarr), corrigeant l'erreur HTTP 404 lors du test dans **Admin → Stack Arr**.

## [v1.38.1] — 2026-12-13

### Corrigé
- **Liens Radarr / Sonarr dans la modale `*arr` (`ArrPushSheet` & `AdminArr`)** : Ajout des paramètres optionnels `radarr_external_url` / `sonarr_external_url` (et variables `RADARR_EXTERNAL_URL` / `SONARR_EXTERNAL_URL`) pour construire les liens navigateur « Ouvrir dans Radarr / Sonarr » avec l'URL publique lorsque l'URL API configurée est une adresse interne Docker ou LAN.

## [v1.38.0] — 2026-12-11

### Ajouté
- **Liens de partage publics par titre (`/s/:token` & `/admin/shares`)** :
  - Génération de liens de partage publics révocables depuis la fiche d'un titre (bouton **Partager** dans la barre d'outils desktop et en haut à droite sur mobile, avec partage natif `navigator.share`, repli presse-papiers et feuille de gestion rapide lorsque le lien est actif).
  - Page publique autonome `/s/:token` reprenant la mise en page Studio Bento (affiche pleine largeur sur mobile, métadonnées, plateforme(s), distribution et note personnelle numérique si définie) tout en excluant strictement les notes personnelles, l'historique/dates de visionnage et les données `*arr`, avec aperçus OpenGraph générés côté serveur.
  - Page d'administration centralisée **Admin ➔ Liens partagés (`/admin/shares`)** pour copier ou révoquer en un clic les liens actifs.
- **Serveur MCP v2 (`cmd/trackarr-mcp`) : parité `v1.36+`, prompts réutilisables et transport Streamable HTTP** :
  - Ajout de 8 nouveaux outils MCP couvrant la recherche et le radar de personnalités (`trackarr_search_people`, `trackarr_get_person_radar`), l'historique et le revisionnage (`trackarr_get_history`, `trackarr_record_rewatch`), le suivi et le pilotage Radarr/Sonarr (`trackarr_get_arr_status`, `trackarr_set_sonarr_season_monitoring`, `trackarr_trigger_arr_search`) et les sorties Prowlarr (`trackarr_list_releases`).
  - Enregistrement de 3 prompts MCP guidant les enchaînements d'outils : `nightly_pick`, `director_catchup` et `weekly_briefing`.
  - Ajout du transport Streamable HTTP (`-transport http`, `-listen 127.0.0.1:8090`, `-auth-token`) avec authentification `Authorization: Bearer` obligatoire et refus de démarrage sur adresse non-loopback sans jeton configuré.
- **Centre de diagnostics & file `*arr` en direct (`/admin/diagnostics`, `GET /api/admin/diagnostics`, `GET /api/arr/activity`)** :
  - Ajout de la page **Centre de diagnostics** dans l'administration (avec badge d'alerte sur le tableau de bord) regroupant la taille de la base SQLite et du journal WAL, l'inventaire des affiches et sauvegardes, les statistiques du cache mémoire, l'historique des tâches planifiées et les 50 dernières erreurs navigateur.
  - Interrogation en parallèle de Radarr et Sonarr (file de téléchargement active et alertes de santé, cache mémoire 15 s, dégradation gracieuse par service) avec réconciliation automatique vers les fiches Trackarr et bandeau de téléchargement en direct dans `ArrPushSheet`.
- **Routeur de notifications multicanal & alertes localisées (`internal/service/notifications/`, `/admin/notifications`)** :
  - Ajout de la diffusion parallèle (délai maximal de 5 s par canal, isolation des erreurs) vers **ntfy** (canal principal, authentification Bearer/Basic), **Webhook JSON générique** (compatible ponts WhatsApp, n8n, avec signature optionnelle `X-Trackarr-Signature` HMAC-SHA256), **Discord**, **Gotify** et **Telegram** en complément du Web Push.
  - Validation des URL des canaux (schémas `http`/`https` uniquement, blocage des adresses de métadonnées cloud `169.254.169.254`, prise en charge des instances auto-hébergées locales) et masquage des secrets dans les paramètres système.
  - Centralisation et traduction automatique FR/EN de tous les messages d'alerte backend selon `metadata_language` (téléchargement `*arr`, fin de série, rappel de note, tâche échouée, Trackarr Wrapped).
  - Ajout d'une section repliable **Canaux externes** dans **Admin ➔ Notifications** avec interrupteur d'activation et bouton **Tester** par canal (`POST /api/admin/notifications/test`).

## [v1.37.1] — 2026-12-08

### Corrigé
- **Localisation i18n (`AdminJellyfin`, `MatchReviewCard`, `Validate`, `RematchSheet`)** : Traduction des types médias (`Film`/`Série`) et des libellés d'identifiants manuels (`ID TMDB`, `ID IMDb`, `ID AniList`, `ID TVDB` avec casse harmonisée `IMDb`).
- **Aide intégrée (`Help.tsx`, `en.ts`, `fr.ts`)** : Mise à jour des rubriques *Match Review* (ajout de l'action *Ignorer* et suppression de la mention d'auto-confirmation sur balayage complet) et *Audit des doublons & saisons*.
- **Hygiène i18n** : Suppression de 5 clés inutilisées et remplacement des ternaires de locale par `getLocaleTag(locale)` dans `Calendar`, `ComingUp`, `Releases` et `Stats`.

### Modifié
- **Documentation** : Ajout de la table `jellyfin_exclusions`, des routes d'exclusion, des invariants de fusion et des clés `settings` dans `docs/llm.md`, `docs/dev/database-model.md`, `docs/patterns.md` et `docs/integrations.md`, mise à jour de `docs/user-guide.md` et `docs/INDEX.md`, et simplification rédactionnelle des guides utilisateur.

## [v1.37.0] — 2026-12-08

### Ajouté
- **Authentification optionnelle par proxy inverse de confiance (`TRUSTED_PROXY_*`)** :
  - Prise en charge des variables `TRUSTED_PROXY_HEADER`, `TRUSTED_PROXY_CIDRS`, `TRUSTED_PROXY_ALLOWED_EMAILS` et `TRUSTED_PROXY_LOGOUT_URL` (désactivée par défaut lorsque `TRUSTED_PROXY_HEADER` est vide), avec validation stricte au démarrage (`TRUSTED_PROXY_CIDRS` sans `/0` et `TRUSTED_PROXY_ALLOWED_EMAILS` obligatoires) et découplage de `GOOGLE_ALLOWED_EMAIL`.
  - Capture de l'adresse IP TCP brute (`CaptureRawRemoteIP`) avant `middleware.RealIP` afin d'empêcher tout contournement par `X-Forwarded-For`, et vérification du CIDR source dans `JWTAuth` et `UnifiedAuth` tout en conservant la priorité des clés API (`Authorization: Bearer trck_live_...` / `X-Api-Key`) et les scopes associés.
  - Exposition de `proxy_auth_enabled` et `proxy_logout_url` dans `/api/config` et `/api/admin/auth-settings`, verrouillage (`403`) des routes locales d'authentification et d'inscription initiale sans modifier `auth_mode` en base.
  - Adaptation de l'interface Web (`apiFetch`, `App.tsx`, `Login.tsx`, `Setup.tsx`, `Library.tsx`, `AdminAuth.tsx`) : rechargement protégé contre les boucles via `sessionStorage` sur `401`, écran d'accès refusé sur `403`, bouton de déconnexion redirigé vers `proxy_logout_url` ou masqué s'il est vide, et maintien de la gestion des clés API dans `/admin/auth`.
  - Ajout de la variable `TRACKARR_HOST` (`0.0.0.0` par défaut) dans `docker-compose.yml` pour restreindre facilement le port hôte à `127.0.0.1` derrière un proxy inverse.

## [v1.36.4] — 2026-12-02

### Corrigé
- **Fusion de titres & exclusions Jellyfin (`TitleWriter.Merge`)** : Lors de la fusion d'un titre source disposant de son propre `external_source_id` vers une cible qui en possède déjà un différent, l'identifiant Jellyfin écarté est désormais enregistré automatiquement dans `jellyfin_exclusions` afin d'éviter sa réimportation lors des synchronisations suivantes.

## [v1.36.3] — 2026-12-02

### Corrigé
- **Migrations & i18n (`054_jellyfin_exclusions`, `en.ts`/`fr.ts`)** : Renommage de la migration `053_jellyfin_exclusions` en `054_jellyfin_exclusions` pour éviter la collision avec `053_titles_credits_refreshed_at`, et inclusion des clés de traduction `mediaServers.unwatchedSyncSummary` / `catchup*` manquantes.

## [v1.36.2] — 2026-12-02

### Ajouté
- **Exclusions Jellyfin (`jellyfin_exclusions`, `POST /api/titles/{id}/ignore`, `/admin/jellyfin`)** :
  - Ajout de la migration `054_jellyfin_exclusions` et du suivi persistant des identifiants Jellyfin (`external_source_id`) ignorés depuis la file de validation (`MatchReview` / `MatchReviewCard`).
  - Filtrage des éléments ignorés lors des synchronisations Jellyfin (`SyncUnwatchedMovies` / `SyncUnwatchedMedia`) ainsi que sur les webhooks `ItemAdded`, `PlaybackStart` et `PlaybackStop` afin qu'ils ne soient plus recréés.
  - Ajout des endpoints `GET /api/admin/jellyfin/exclusions` et `DELETE /api/admin/jellyfin/exclusions/{id}` avec liste et bouton **Restaurer** dans **Admin ➔ Serveurs multimédia (`/admin/jellyfin`)**.
- **Recherche TMDB en direct dans la correction de correspondance (`/admin/validate`)** : Recherche TMDB intégrée (bascule Film / Série) pour réassocier directement un titre sans passer par une URL.

### Corrigé
- **Validation & Lecture en cours (`SwipeActions`, `Validate`, `Search`, `app.module.css`)** :
  - Suppression de l'exécution automatique de la première action lors d'un glissement prolongé vers la gauche sur `SwipeActions` (un appui explicite sur le bouton d'action est désormais requis).
  - Exclusion du titre en cours de correction dans les résultats locaux de `/admin/validate`, correction du compteur de résultats en mode fusion dans `Search.tsx`, et prise en compte de `--live-playback-height` sur desktop et `/admin/validate` pour éviter le chevauchement avec la barre *En cours de lecture*.

## [v1.36.1] — 2026-12-02

### Ajouté
- **Serveur MCP (`cmd/trackarr-mcp`)** : Prise en charge de la variable d'environnement `TRACKARR_TIMEOUT` (avec repli sécurisé à 30 s et priorité au flag `-timeout`).
- **Audit i18n (`frontend/src/i18n/checker.ts`)** : Ajout de l'option `checkEnglishJsx` permettant de détecter les textes JSX littéraux non traduits (avec support de `i18n-ignore`).

### Corrigé
- **Internationalisation & formatage des locales (`frontend/src/`)** :
  - Localisation des chaînes anglaises résiduelles dans `Stats.tsx` / `Wrapped.tsx` (`{count} titres`), `CalendarWeekTimeline.tsx` (libellé `Animé` et singulier `Film`/`Série`), `LivePlaybackDrawer.tsx` (`EN DIRECT`), `RematchSheet.tsx` (`{count} ép.`), `FilterDatesTab.tsx` / `FilterDrawer.tsx` (`Années {decade}`), `BottomSheet.tsx` (`ariaLabel` par défaut), `AdminJellyfin.tsx` (placeholders webhook) et `AdminSettings.tsx` (noms de langues localisés via `Intl.DisplayNames`), ainsi que `releases.title` (`Sorties`) en français.
  - Centralisation de la balise de locale (`getLocaleTag`) pour les appels `.toLocaleDateString()` / `.toLocaleString()` (`Admin.tsx`, `AdminAuth.tsx`, `MatchReview.tsx`, `Wrapped.tsx`, `utils.ts`), alignement de `formatHumanWatchtime` sur `getLocale()`, et synchronisation dynamique de `<html lang="...">` à l'initialisation et au changement de langue.
- **Documentation & fiabilité opérationnelle (`docs/`, `AGENTS.md`)** :
  - Alignement du schéma `task_queue` (`sleeping`, colonne `day`) et de la clé `arr_webhook_secret` dans `docs/llm.md` et `docs/dev/database-model.md`.
  - Documentation complète des événements de suppression `*arr` (`ARR_WEBHOOK_SECRET`), des variables CLI (`TRACKARR_ADMIN_PASSWORD`, `JELLYFIN_*`), des cibles `Makefile` manquantes dans `AGENTS.md`, et sécurisation SQLite WAL (`sqlite3 ".backup ..."`) du script `update.sh` dans `docs/deployment.md`.
  - Clôture et mise à jour de `docs/roadmap-2026-q4.md` (`app.tsx`, statut archivé).

## [v1.36.0] — 2026-12-02

### Ajouté
- **Radar de filmographie par personnalité (`/person/:name`, `GET /api/person/{name}`)** :
  - **Client TMDB Personnalités & IDs externes (`internal/service/matching/tmdb_person.go`)** : ajout de `SearchPerson` (`/search/person`), `SelectBestPersonMatch` (correspondance exacte tolérante aux accents via `NormalizePersonName` avec repli sur le premier résultat TMDB), `GetPersonWithCredits` (`/person/{id}?append_to_response=combined_credits`), `ResolvePersonWithCredits`, mappage de langue `MapTMDBLanguage` (`fr` → `fr-FR`, `en` → `en-US`, etc.), déduplication stricte de `combined_credits` par `(media_type, tmdb_id)` fusionnant rôles multiples (`actor`, `director`, `writer`, `composer`, `crew` avec conservation des personnages/postes et détection `is_anime`), et `GetTVExternalIDs` (`/tv/{id}/external_ids`).
  - **Endpoint `GET /api/person/{name}`, requêtes bulk & résolution `tvdb_id` synchrone (`PersonHandler`, `TitleRepository`, `TitleHandler.Create`)** :
    - Ajout de `TitleRepository.ListByTMDBIDs` (découpage par lots de 500 IDs avec hydratation légère des relations) et `TitleRepository.ListByPersonNames` (correspondance NFD tolérante aux accents dans `titles.credits` sans plafond de pagination).
    - Nouvel endpoint `GET /api/person/{name}` (`ScopeLibraryRead`) résolvant dynamiquement `pipeline.TMDB()` et `metadata_language`, mettant en cache la réponse TMDB 30 min (`tmdb:person:<lang>:<normalized_name>`, sans étiquette `TagTitles`), réconciliant en direct contre `readDB` (y compris les fiches AniList-only/manuelles), calculant `stats` (`completion_pct`, `average_rating`) et se dégradant proprement (`200 OK`) si TMDB est non configuré, indisponible ou sans résultat.
    - Résolution synchrone de `tvdb_id` (et `imdb_id` absent) via `/tv/{id}/external_ids` avant toute transaction SQLite dans `POST /api/titles` (`TitleHandler.Create`) pour les séries TMDB (avec rattrapage sur doublon existant lorsque `resolve_external_ids: true`), permettant l'envoi immédiat vers Sonarr sans attendre l'enrichissement asynchrone.
  - **Interface Radar de Filmographie (`PersonTitles.tsx`, `types.ts`, `routes.ts`, `en.ts`/`fr.ts`)** :
    - En-tête artiste enrichi (portrait avec repli avatar, département localisé, dates de naissance/décès, biographie dépliable, liens TMDB/IMDb, jauge de complétion personnelle `role="progressbar"` et note moyenne personnelle) avec bandeau non bloquant si TMDB est inactif ou absent.
    - Pilules de filtrage par rôle synchronisées via `?role=` (`Tous`, `Acteur`, `Réalisateur`, `Scénariste`, `Compositeur`, plus `Équipe` dynamique lorsque d'autres postes techniques existent) et sélecteur de tri à 5 modes (année décroissante/croissante avec œuvres `TBA` en fin de liste, note TMDB, popularité, titre A–Z).
    - Séparation claire entre **Ma collection** (`TitleCard` avec rôles/personnages et badge de note personnelle) et **Manquants à découvrir** avec ajout en 1 clic (`+ À voir` + `UndoSnackbar` de 5 s, et boutons `Radarr`/`Sonarr` ouvrant directement `ArrPushSheet`).
- **Optimisation du push unitaire des notes vers Jellyfin (`JellyfinSyncService.SyncSingleTitle`, `TaskQueueWorker`)** :
  - Court-circuit sans requête HTTP lorsque le titre est absent, non noté (`my_rating <= 0`) ou dépourvu d'identifiant externe (`external_source_id`, `tmdb_id`, `tvdb_id`, `imdb_id`).
  - Résolution directe de l'élément Jellyfin via `GET /Users/{userId}/Items/{external_source_id}` (avec validation stricte du type `Movie`/`Series` et non-conflit des identifiants fournisseurs) puis `AnyProviderIdEquals` (`tmdb.<id>`, `tvdb.<id>`, `imdb.<id>`), avant tout repli vers le catalogue complet `FetchUserItems` (uniquement en cas d'erreur de requête directe hors `401`/`403`).
  - Partage d'un cache mémoire à TTL court (`*cache.Cache`, 5 min / 256 entrées) et du limiteur `APILimiter` au sein de `TaskQueueWorker` pour les tâches `jellyfin_rating_push` consécutives, avec mise à jour du cache après push et éviction sur HTTP `404`.
- **Synchronisation Jellyfin des séries non vues & rattrapage manuel des médias déjà vus (`SyncUnwatchedMedia`, `CatchupWatchedMedia`)** :
  - Extension de la synchronisation automatique (démarrage + toutes les 24h via `Scheduler.SetJellyfinMediaSyncer`) et manuelle (`POST /api/admin/jellyfin/sync-unwatched` protégé par `JWTAuth`, en conservant `POST /api/admin/jellyfin/sync-movies` pour compatibilité) aux films (`downloaded_at` renseigné) et aux séries non vus (`downloaded_at` laissé à `nil`, déduplication incluant `tvdb_id`).
  - Ajout du rattrapage manuel uniquement (jamais planifié) des films et épisodes déjà vus sur Jellyfin (`POST /api/admin/jellyfin/catchup-watched`, `dry_run: true` par défaut) : exécution des appels HTTP Jellyfin via `APILimiter` avant toute transaction SQLite, aperçu structuré (`preview_items` jusqu'à 50 entrées), création/mise à jour idempotente sans doublonner les `watch_events` ni modifier `total_watch_minutes` lors des relances, préservation stricte des notes `my_rating` existantes, création des séries parentes en `watching` (avec promotion `completed` si `ended`/`cancelled` et tous épisodes diffusés vus, sans écraser `dropped`) et mise en file d'`enrichment` / `anilist_push_season`.
  - Interface `/admin/jellyfin` (`AdminJellyfin.tsx`, `en.ts`/`fr.ts`) : déclenchement de la synchronisation des médias non vus (`sync-unwatched`) et bouton **Rattraper les médias vus** imposant un aperçu `dry_run` dans un `BottomSheet` avant confirmation explicite (`{"dry_run": false}`).
- **Audit général des doublons (`/admin/season-audit`, `SeasonAuditRepository`, `TitleWriter.Merge`, `SeasonAuditService`)** :
  - Extension de `SeasonAuditRepository.DuplicateGroups` aux films et séries sur tous les statuts de correspondance (`confirmed`, `pending_review`, `unconfirmed`) avec isolation stricte par type, regroupement par identifiants externes (`imdb_id` insensible à la casse, `tvdb_id`, `tmdb_id`, `anilist_id`) et repli par nom normalisé (`normalizePersonText`) + année non nulle (`year > 0`), protégé contre les collisions à `year == 0` et les identifiants externes conflictuels.
  - Sécurisation de `TitleWriter.Merge` pour les films et fusions directes sans saison (aucune ligne `seasons` créée pour les films ou séries sans saison avec `seasonOffset == 0` et sans ID AniList, transfert via `COALESCE` de `downloaded_at`, `release_date`, `credits`, `tmdb_rating`, `anilist_rating`, `simkl_id`, `simkl_slug`, réconciliation des statuts film, et préservation de `total_watch_minutes` sur les films).
  - Enrichissement de `SeasonAuditProposal` (`title_type`, `source_match_status`, `target_match_status`, `merge_mode`: `"direct"` | `"season"`), priorisation de la cible (racine AniList → `match_status` → nombre de saisons → richesse métadonnées/visionnage → plus petit ID), rejet HTTP `400` sur fusion inter-types (`ErrMergeTypeMismatch`), et mise à jour de `/admin/season-audit` et `/admin` (`AdminSeasonAudit.tsx`, `Admin.tsx`) avec badges type/statut de correspondance et fusion directe en 1 clic hors saisons scindées.
- **Parité Sonarr dans `ArrPushSheet` (contrôle par saison, recherche immédiate et suppression synchrone)** :
  - Exposition de `episodes.downloaded_at` dans `TitleRepository.GetByID` (`GET /api/titles/{id}`) et extension de `GET /api/arr/title/{id}` (`ArrTitleDetails`, `ArrSeasonDetails` via `buildArrTitleDetails`) avec `status`, `episode_file_count`, `total_episode_count`, `size_on_disk` et `seasons[]` triées par numéro de saison.
  - Nouveaux endpoints protégés par `ScopeArrWrite` : `PUT /api/arr/title/{id}/seasons/{seasonNumber}` (`ArrHandler.UpdateSeasonMonitoring` / `ArrService.UpdateSonarrSeasonMonitoring`, y compris saison `0` Spéciaux) pour basculer la surveillance par saison via `GET` + `PUT /api/v3/series`, et `POST /api/arr/title/{id}/search` (`ArrHandler.SearchTitleArr` / `ArrService.SearchTitleInArr`) pour déclencher `SeriesSearch` / `MoviesSearch` via `POST /api/v3/command`.
  - Généralisation de `DELETE /api/arr/title/{id}` (`ArrHandler.DeleteTitleArr`) aux séries via `ArrService.DeleteSeriesFromSonarr` (recherche de repli unifiée `lookupArrID`, propagation des erreurs avant toute écriture SQLite, réponses HTTP sanitisées, nettoyage transactionnel de `sonarr_id`, `titles.downloaded_at` et `episodes.downloaded_at` via `EpisodeWriter.ClearDownloadedForTitle`, mise à jour conditionnelle de `sonarr_deleted_at` selon `add_import_exclusion`, et préservation de `status`, `my_rating`, `personal_notes`, `watch_events` et `arr_ignored`).
  - Mise à jour de `ArrPushSheet` (`en.ts`/`fr.ts`, `formatBytes` localisé en `B..TB`/`o..To` dans `utils.ts`, mise en page responsive ≤ 480 px) avec puces de surveillance par saison cliquables, bouton **Rechercher maintenant** avec retour inline sans fermer le tiroir, et bouton **Supprimer de Sonarr** ouvrant une confirmation enrichie (statut Sonarr localisé, épisodes téléchargés, taille sur disque et case d'exclusion cochée par défaut).
  - Synchronisation immédiate des appelants (`TitleDetail.applyArrDeletedToTitle` nettoyant `radarr_id`/`sonarr_id`, `downloaded_at` sur le titre/épisodes/`next_episode` et `sonarr_deleted_at` selon `addImportExclusion` ; `FranchiseRelationsSection.clearRelationArrIds` effaçant `matched_radarr_id` et `matched_sonarr_id`) et invalidation de `useTitleStore`.
- **Historique de visionnage éditable & action `+ Rewatch` (`POST /api/titles/{id}/rewatch`, `PATCH/DELETE /api/titles/{id}/history/{eventID}`, `POST /api/titles/{id}/history/restore`)** :
  - Exposition du compteur `watch_count` sur `Title` (`TitleRepository.GetByID`) et du détail granulaire `events` (`id`, `source`, `created_at` normalisés en RFC3339 UTC) dans `GET /api/titles/{id}/history` (`HistoryRepository.GetByTitleID`).
  - Nouveaux endpoints `ScopeLibraryWrite` orchestrés transactionnellement dans `LibraryService` (`RecordRewatchTx`, `UpdateWatchEventDateTx`, `DeleteWatchEventTx`, `RestoreWatchEventTx`) : ajout d'un revisionnage manuel (`source = 'manual'`) sur titre `completed` (film par date ; série/anime en portée `series` hors spéciaux S0 non vus et épisodes TBA/non diffusés, `season` ou `episode`), édition de date avec recalcul des bornes épisode/titre, suppression avec instantané d'annulation (décochage de l'épisode et retour en `watching` + push AniList si dernier événement d'une série, conservation du statut `completed` pour les films), restauration complète via `POST /history/restore` et invalidation du cache post-commit (`TagTitles`, `TagStats`, `TagCalendar`), sans modifier les calculs de revisionnage de Trackarr Wrapped (`StatsRepository.GetWrappedData`).
  - Ajout du badge `×N` à côté du `StatusBadge` (lorsque `watch_count > 1`) et du bouton `+ Rewatch` / `+ Revisionnage` sur les fiches `completed` dans `TitleDetail.tsx` ouvrant `RewatchSheet.tsx` (sélecteur de date pour les films ; sélecteur de portée série/saison/épisode + date pour les séries et animés).
  - Transformation de `TitleHistory.tsx` en tiroir dépliable affichant les badges `×N` / `×min–max`, les pastilles de source localisées (*Plex*, *Jellyfin*, *Emby*, *Simkl*, *Manuel*, *Rattrapage*), l'édition de date en ligne (`PATCH`), les cibles tactiles de 44 px sur mobile, la suppression avec restauration via `UndoSnackbar` (`POST /history/restore` y compris lorsque le tiroir `BottomSheet` reste ouvert ou après fermeture) et la synchronisation immédiate de `TitleDetail` (`onMutate` + `useTitleStore.invalidate()`).
  - Navigation clavier par flèches (`ArrowLeft`/`ArrowRight`/`ArrowUp`/`ArrowDown`/`Home`/`End`) dans le sélecteur de portée de `RewatchSheet.tsx` et élévation de `UndoSnackbar` (`z-index: 2100`) au-dessus de `BottomSheet`.
- **Recherche de personnes (cast & crew) (`GET /api/people`, `/search`)** :
  - Nouvel endpoint `GET /api/people?search=...&limit=...` (`ScopeLibraryRead`, exécuté sur `readDB` et mis en cache sous le tag `titles`) recherchant dans `titles.credits` de façon insensible à la casse et tolérante aux accents (`NFD` via `golang.org/x/text/unicode/norm`), avec prise en charge des requêtes partielles, complètes et multi-mots, classification déterministe des rôles (`director`, `writer`, `composer`, `actor`), comptage des titres distincts, classement par qualité de correspondance et tolérance aux lignes JSON malformées.
  - Nouvelle section **Personnalités** sur `/search` (`useSearchStore` avec garde anti-race `_searchGen`) affichant les profils correspondants (nom, badges de rôle traduits, nombre de titres) en liens sémantiques vers `/person/:name`, masquée en mode fusion (`mergeSourceId`) et supprimant le panneau « Aucun résultat » lorsqu'au moins une personne correspond ou pendant le chargement.
- **Classements étendus & sélecteur de rôle (`GET /api/stats`, `/stats`, `PersonFilmographyDrawer`)** :
  - Extension de `GET /api/stats` avec `top_writers` et `top_composers` (top 10 chacun, tableaux non nuls) filtrés par `timeframe` (`all`, `year`, `30d`), `year` et `media_type` (`all`, `movie`, `series`, `anime`) via un helper SQL paramétré.
  - Remplacement des blocs empilés Acteurs/Réalisateurs dans `Stats.tsx` par une section unifiée **Casting & Équipe favoris** dotée d'un sélecteur à 4 rôles (*Acteurs*, *Réalisateurs*, *Scénaristes*, *Compositeurs*), de barres accessibles `role="meter"` et d'un état vide contextuel sous filtres actifs.
  - Extension de `PersonFilmographyDrawer` avec icône et libellé de rôle, requête filtrée par rôle (`/titles?person=...&role=...&limit=100`) et lien vers `/person/:name?role=...`.
- **Filtrage par rôle des filmographies & libellés de rôles localisés (`/person/:name`, `GET /api/titles`, `TitleDetail.tsx`)** :
  - Prise en charge du paramètre `?role=` (`all`, `actor`, `director`, `writer`, `composer`, rejet `400 Bad Request` sur valeur invalide) dans `GET /api/titles` (`TitleFilter.PersonRole`, filtrage `json_valid`/`json_type` et correspondance `COLLATE NOCASE` dans la même clause `EXISTS` sur `json_each(t.credits)`).
  - Ajout de 5 filtres pilules de rôle (*Tous*, *Acteur*, *Réalisateur*, *Scénariste*, *Compositeur*) sur `/person/:name` initialisés depuis `?role=` et synchronisés via `window.history.replaceState` sans polluer l'historique navigateur.
  - Localisation des rôles canoniques (`Director` ➔ *Réalisateur*, `Writer` ➔ *Scénariste*, `Composer` ➔ *Compositeur*, `Actor` ➔ *Acteur*) dans `TitleDetail.tsx` avec liens vers `/person/:name?role=...`.
- **Extraction TMDB `created_by` & rattrapage incrémental des crédits (`migration 053`, `BackgroundService`, `Scheduler`)** :
  - Extraction des créateurs de séries (`TMDBTVDetails.CreatedBy`) sous le rôle canonique `"Writer"` (dédupliqués avec les scénaristes de l'équipe technique) dans `ExtractTVMetadata`.
  - Migration `053_titles_credits_refreshed_at` ajoutant `titles.credits_refreshed_at` (renseigné lors des rafraîchissements et enrichissements TMDB, effacé lors d'un réappariement ou d'une modification d'ID TMDB).
  - Rattrapage incrémental `BackgroundService.CatchUpExtendedCredits` (`DefaultCreditsCatchUpBatchSize = 25`, déclenché par `Scheduler` après `RefreshTitles` au démarrage et toutes les 24h) pour les titres `completed`/`dropped` avec `tmdb_id` dépourvus de crédits étendus : appels TMDB limités par `APILimiter` hors transaction SQLite, marquage des 404 TMDB (`MarkCreditsRefreshed`) pour éviter les boucles infinies, conservation des erreurs réessayables, arrêt immédiat sur HTTP 429 et préservation stricte de `status`, `seasons`, `episodes`, `watch_events` et `updated_at`.

### Corrigé
- **Localisation de l'historique & des plages d'épisodes (`episodeRanges.ts`, `TitleHistory.tsx`)** :
  - Remplacement de la chaîne codée en dur `'Movie'` par `translate(getLocale(), 'common.movie')` par défaut dans `formatRangeLabel` (et passage explicite de `t('common.movie')` depuis `TitleHistory.tsx` et `Stats.tsx`), remplacement de `'Season {n}'` par `t('details.seasonLabel')` et formatage des dates via `formatDate` / `formatDateTime` selon la locale active.

### Documentation
- **Radar de filmographie par personnalité (`docs/patterns.md`, `docs/llm.md`, `docs/user-guide.md`, `docs/INDEX.md`, `docs/maintenance.md`)** :
  - Documentation de `GET /api/person/{name}`, des méthodes `TMDBClient` (`SearchPerson`, `GetPersonWithCredits`, `GetTVExternalIDs`), de `ListByTMDBIDs`/`ListByPersonNames`, du cache TMDB 30 min sans `TagTitles`, de `resolve_external_ids` sur `POST /api/titles` et du radar frontend (`PersonTitles.tsx`).
- **Sync Jellyfin complète & audit général des doublons (`docs/patterns.md`, `docs/llm.md`, `docs/integrations.md`, `docs/user-guide.md`, `docs/background-jobs.md`, `docs/dev/database-model.md`, `docs/overview.md`, `docs/INDEX.md`)** :
  - Documentation de la résolution directe et du cache partagé pour le push unitaire des notes Jellyfin, de l'extension aux séries non vues (`POST /api/admin/jellyfin/sync-unwatched`), du rattrapage manuel des médias déjà vus avec aperçu `dry_run` obligatoire (`POST /api/admin/jellyfin/catchup-watched`), et de la généralisation de l'audit des doublons (`/admin/season-audit`) aux films et fiches non confirmées avec fusion directe.
- **Parité Sonarr & gestion `*arr` (`docs/patterns.md`, `docs/llm.md`, `docs/dev/arr-integration.md`, `docs/integrations.md`, `docs/user-guide.md`, `docs/background-jobs.md`)** :
  - Documentation des nouveaux endpoints `PUT /api/arr/title/{id}/seasons/{seasonNumber}` et `POST /api/arr/title/{id}/search`, de l'extension de `GET/DELETE /api/arr/title/{id}`, de l'exposition de `episodes.downloaded_at` et des contrôles Sonarr de `ArrPushSheet`.
- **Mise à jour des guides techniques & utilisateur** :
  - Synchronisation de `docs/patterns.md`, `docs/llm.md`, `docs/user-guide.md` et `docs/INDEX.md` avec les endpoints d'historique/rewatch, `watch_count`, `RewatchSheet`, `TitleHistory` éditable et l'exclusion des revisionnages manuels dans Wrapped.
  - Mise à jour de `docs/patterns.md`, `docs/llm.md`, `docs/user-guide.md`, `docs/background-jobs.md`, `docs/dev/database-model.md`, `docs/maintenance.md` et `docs/INDEX.md` pour documenter `GET /api/people`, `?role=`, `top_writers`/`top_composers`, la migration `053`, `CatchUpExtendedCredits` et les vues frontend mises à jour.

## [v1.35.1] — 2026-11-24

### Modifié
- **Séparation visuelle Équipe / Acteurs sur la fiche titre (`TitleDetail.tsx`, `TitleDetail.module.css`)** :
  - Distinction visuelle claire entre l'équipe principale (réalisateurs, scénaristes, compositeurs) affichée en tête de carte et la section « Acteurs » (`details.actors`) introduite par un sous-titre dédié et une ligne de séparation subtile.
  - Plafonnement des acteurs aux 10 premiers profils par défaut avec bouton interactif « Afficher plus » / « Réduire » lorsque la liste dépasse 10 acteurs.

## [v1.35.0] — 2026-11-24

### Ajouté
- **Enrichissement des crédits (scénaristes, compositeurs, casting étendu) & affichage progressif (`internal/service/matching/tmdb_details.go`, `TitleDetail.tsx`)** :
  - Extraction complète des réalisateurs, scénaristes (`Writer`, `Screenplay`, `Story`, `Author` ou département `Writing`), compositeurs (`Original Music Composer`, `Music`, `Composer`, `Original Score`, `Music Score`, `Music Composer`) et des acteurs principaux jusqu'à 20 membres depuis les crédits TMDB (avec déduplication stricte par personne et fonction).
  - Affichage dans la fiche titre (`TitleDetail`) plafonné à 10 entrées par défaut avec un bouton de bascule dynamique « Afficher plus » / « Afficher moins » lorsque la liste dépasse 10 personnes.
  - Mise à jour des requêtes de statistiques et de Wrapped annuel (`internal/repository/stats.go`) pour exclure les scénaristes et compositeurs des classements d'acteurs.

## [v1.34.2] — 2026-11-23

### Corrigé
- **Interpolation i18n (`mediaServers.syncSummary` & `checker.ts`)** :
  - Correction des doubles accolades `{{...}}` sur `mediaServers.syncSummary` dans `en.ts` / `fr.ts` (qui laissaient apparaître `{N}` dans `/admin/jellyfin`), élargissement du titre `mediaServers.jellyfinApiSectionTitle`, et ajout d'une détection des doubles accolades dans `checkDictionaryParity()`.
- **Internationalisation complète de l'interface** :
  - Localisation des filtres, tris, puces actives (`FilterBasicsTab`, `FilterDrawer`, `filter/types.ts`) et des noms de pays (`Intl.DisplayNames` selon la locale active dans `lib/country.ts`).
  - Localisation des helpers d'affichage (`utils.ts` : `getTypeLabel`, `formatMatchSource`, `formatDate`, `formatDateTime`, `formatRelativeTime`, `formatSortCaption`, `formatBingeTime` avec `j`/`d` selon la locale) et de `NextEpisodeHero.tsx`.
  - Traduction des 8 types de tâches manquants et libellés résiduels dans `AdminTasks.tsx`, des attributs `aria-label` / `placeholder`, des descriptions de thèmes (`theme.ts` / `AdminSettings.tsx`), des erreurs de `store.ts`, et suppression de la clé orpheline `nav.help`.
- **Configuration & déploiement** :
  - Correction de `ExecStart=/usr/local/bin/trackarr serve` dans `docs/deployment.md` et de `GEMINI_API_KEYS=` → `GEMINI_API_KEY=` dans `.env.example` (avec ajout de `METADATA_LANGUAGE`, `DISABLE_BACKGROUND_TASKS` et `ARR_WEBHOOK_SECRET`).

### Documentation
- **Synchronisation des guides (`v1.32.0`–`v1.33.0`)** :
  - Mise à jour de `docs/dev/mcp-server.md` et `docs/llm.md` (13 outils MCP, paramètres étendus de `trackarr_set_episode_watched`, chemins `trackarr-mcp`).
  - Mise à jour de `docs/integrations.md`, `docs/dev/arr-integration.md`, `docs/patterns.md`, `docs/user-guide.md`, `docs/background-jobs.md`, `docs/dev/database-model.md`, `docs/maintenance.md`, `docs/INDEX.md` et `docs/overview.md` (template Jellyfin Live Playback, Plex `media.rate`, push auto des notes Jellyfin, webhooks de suppression `*arr` & réconciliation, 1-Tap Arr dans `/releases`, migration 052, export SQLite `VACUUM INTO` et sauvegardes quotidiennes rotatives).

## [v1.34.1] — 2026-11-22

### Corrigé
- **Lien Google Calendar dans la modale d'abonnement iCal (`CalendarIcalModal.tsx`)** :
  - Restauration du schéma `webcal://` (`tokenData.webcal_url`) dans le paramètre `cid=` de `https://calendar.google.com/calendar/r?cid=...`, Google Agenda rejetant les URLs `https://` dans `cid=` (*« Impossible d'ajouter l'agenda. Vérifiez l'url »*).
- **Création manuelle de titres (`POST /api/titles`, `TitleHandler.Create`)** :
  - Déduplication par identifiants externes (`IMDBID`, `TMDBID`, `AniListID`, `TVDBID`) via `FindByExternalID` avant création (renvoie `200 OK` avec le titre existant au lieu de créer un doublon) et normalisation des identifiants vides ou nuls (`0` / `""`) vers `nil`.

## [v1.34.0] — 2026-11-22

### Ajouté
- **Regroupement des épisodes du même jour dans le flux iCal (`ical_group_same_day`, `CalendarService`, `/admin/settings`)** :
  - Regroupement par défaut dans `/api/calendar.ics` des épisodes d'une même série diffusés le même jour en un seul événement RFC 5545 (`UID:trackarr-group-<TitleID>-<YYYYMMDD>@trackarr`), avec titre condensé (`S01E01-E03` pour les épisodes contigus, ou `S01E01, S01E03` / `(+N)` au-delà de 3 épisodes) et description listant chaque épisode (`Episodes (N)`), tout en conservant des `VEVENT` distincts pour les épisodes uniques, les films, les séries différentes, les dates de repli `next_air_date` et le découpage UTF-8 à 75 octets.
  - Nouveau paramètre système `ical_group_same_day` (activé par défaut), exposé via `GET`/`PUT /api/admin/system-settings` et configurable dans *Admin ➔ Paramètres système* (*« Regrouper les épisodes du même jour dans le flux iCal »*) pour revenir au mode un événement par épisode.

### Documentation
- **Synchronisation des guides iCal & paramètres système (`docs/patterns.md`, `docs/user-guide.md`, `docs/llm.md`, `docs/dev/database-model.md`)** :
  - Documentation du regroupement des épisodes du même jour dans le flux iCal, du format `VEVENT` associé et du paramètre système `ical_group_same_day`.

## [v1.33.1] — 2026-11-22

### Corrigé
- **Flux iCal (`/api/calendar.ics` & modal d'abonnement)** :
  - Détection fiable du schéma `https://` derrière un reverse proxy (prise en charge de `X-Forwarded-Ssl`, `Forwarded`, `Origin` et `Referer` en plus de `X-Forwarded-Proto`).
  - Utilisation de l'URL HTTP/HTTPS directe dans le lien d'abonnement Google Calendar (au lieu de `webcal://` qui force le port 80).
  - Découpage des lignes RFC 5545 (`writeICSLine`) sur les frontières UTF-8 afin de ne plus tronquer les caractères multi-octets.

## [v1.33.0] — 2026-11-21

### Ajouté
- **Synchronisation planifiée et manuelle des films non vus depuis Jellyfin (`JellyfinSyncService`, `Scheduler`, `/admin/jellyfin`)** :
  - Ajout de la synchronisation périodique des films non vus depuis l'API REST Jellyfin (`FetchUserMovies`, `SyncUnwatchedMovies` avec résolution dynamique de `jellyfin_url`, `jellyfin_api_key` et `jellyfin_user_id` via `SettingKeyJellyfin*`, limitation de débit partagée `APILimiter` et exécution avant le rafraîchissement des métadonnées dans `Scheduler`, désactivée si `DISABLE_BACKGROUND_TASKS=true`).
  - Création transactionnelle des films manquants au statut `plan_to_watch` avec `downloaded_at` renseigné, `arr_ignored = true`, aucun `watch_event`, et mise en file asynchrone de `TaskTypeEnrichment`, tout en préservant strictement les titres déjà existants (déduplication par ID externes ou nom/type/année).
  - Nouvel endpoint d'administration `POST /api/admin/jellyfin/sync-movies` protégé par session JWT (`mw.JWTAuth`, option `{"dry_run": bool}`, erreurs sanitisées sans fuite de secrets) et bouton **Synchroniser les films non vus** dans `/admin/jellyfin` avec résumé détaillé (`fetched`, `unwatched`, `created`, `skipped`, `errors`).
- **Ingestion automatique des nouveaux titres via webhook Jellyfin `ItemAdded` (`JellyfinService`)** :
  - Prise en charge de la notification `ItemAdded` (insensible à la casse) pour les types `Movie` et `Series` afin d'ajouter automatiquement les médias absents en statut `plan_to_watch` (`downloaded_at` uniquement sur les films) et d'enclencher leur enrichissement asynchrone (`TaskTypeEnrichment` puis backfill de saisons `TaskTypeRefresh` pour les séries), tout en ignorant les événements `Episode` et en laissant intacts les titres et historiques existants.
  - Mise à jour de la documentation intégrée dans `/admin/jellyfin` (EN/FR) pour inclure le type de notification **Item Added**.

### Documentation
- **Synchronisation des guides Jellyfin & architecture (`docs/integrations.md`, `docs/background-jobs.md`, `docs/patterns.md`, `docs/llm.md`, `docs/user-guide.md`, `docs/INDEX.md`, `docs/overview.md`)** :
  - Documentation du flux `ItemAdded`, de la synchronisation planifiée et manuelle des films non vus Jellyfin, de l'endpoint `POST /api/admin/jellyfin/sync-movies` et des contrôles d'administration associés.

## [v1.32.1] — 2026-11-20

### Corrigé
- **Compagnon de direct et création automatique des titres non répertoriés (`internal/service/jellyfin.go`, `internal/service/plex.go`)** :
  - Création automatique du titre avec le statut `watching` via `CreateFromScrobble` lors d'un événement `PlaybackStart` (Jellyfin) ou `media.play`/`media.resume` (Plex) pour les films et séries non encore présents dans la collection locale, garantissant l'affichage immédiat du bandeau live dès le lancement de la lecture.

## [v1.32.0] — 2026-11-20

### Ajouté
- **Sauvegardes fidèles sans perte (JSON v2 + SQLite `VACUUM INTO`) & rotation automatique** :
  - Export/Import JSON v2 natif sans perte (`personal_notes`, `watch_providers`, `origin_country`, `season_external_ids`, `watch_events`, `title_relations`, `wrapped_snapshots`, liaisons `*arr` et support `.json.gz`).
  - Export SQLite 1-clic (`GET /api/admin/export/sqlite` + bouton dans `/admin`) et génération nocturne rotative (`.db.gz` + `.json.gz`, rétention 7 jours) dans `<DATA_DIR>/backups/` via `Scheduler.RunMaintenance`.
- **Réconciliation bidirectionnelle `*arr`** :
  - Prise en charge des webhooks de suppression Radarr/Sonarr (`MovieFileDelete`, `MovieDelete`, `EpisodeFileDelete`, `SeriesDelete`).
  - Action de réconciliation d'état à la demande (`POST /api/admin/arr/reconcile` et bouton dans `/admin/arr`).
- **Synchronisation sortante automatique des notes vers Jellyfin** :
  - Enqueue automatique de `TaskTypeJellyfinRatingPush` lors de la notation d'un titre dans Trackarr, configuration API (`jellyfin_url`, `jellyfin_api_key`, `jellyfin_user_id`), test de connexion et synchronisation globale (avec option Dry-Run) dans `/admin/jellyfin`.
- **Parité Plex / Jellyfin & Live Playback** :
  - Support du webhook Plex `media.rate`, enrichissement du Live Playback Jellyfin (`overview`, `runtime_ticks`, `playback_position_ticks`) et purge automatique de la session active (`ClearByTitleID`) lors du marquage manuel d'un titre ou d'un épisode.
- **Flux 1-Tap Prowlarr (`/releases`)** :
  - Action « À voir & Envoyer vers Radarr/Sonarr » (`ArrPushSheet`) directement depuis `ReleaseDetailSheet` et filtre par statut en collection (`Tous`, `Nouveaux`, `Dans ma liste À voir`).
- **Extension du serveur MCP (`trackarr-mcp`)** :
  - Nouveaux outils `trackarr_get_upcoming` et `trackarr_get_active_playback`, et résolution directe `season_number` + `episode_number` ou `next_unwatched` dans `trackarr_set_episode_watched`.

### Corrigé
- **Internationalisation (i18n) complète du frontend** :
  - Extraction et traduction (`en.ts` / `fr.ts`) des chaînes anglaises codées en dur dans `MatchReview`, `MatchReviewCard`, `RematchSheet`, `AnilistCallback`, `PersonTitles`, `ErrorBanner`, `ErrorBoundary`, `TypeBadge`, `ConfirmationDrawer`, `Help`, ainsi que des messages/libellés résiduels dans `Setup`, `Login`, `AdminSettings`, `AdminArr`, `AdminAuth`, `ContinueWatching`, `Stats`, `PosterCard` et `PosterTile`.
  - Correction du badge anglais `common.dispoBadge` (`AVAIL`), de `stats.watchTimeCumulative` en français, de `mediaServers.jellyfinItemType` (ajout de `Series` et traduction du libellé), et suppression des clés i18n orphelines.
- **Serveur MCP (`trackarr-mcp`) & Routage SPA** :
  - Suppression du statut inexistant `"paused"` dans les outils MCP `trackarr_search` et `trackarr_add_title`.
  - Remplacement des appels `route()` en dur par `routeTo.*` dans `MatchReview`, `MatchReviewCard` et `PosterTile`.
- **Documentation (`docs/`, `Help.tsx`)** :
  - Correction de l'URL de redirection OAuth AniList (`/anilist/callback`), de la route `/match-review`, des instructions d'import (`--dry-run` / Web `/admin`), de la documentation de synchronisation des notes Jellyfin, du schéma SQLite (`docs/dev/database-model.md`), des variables webhook dans `docs/deployment.md` et des références `app.tsx` / `/wrapped/:year` / `migrate`.

## [v1.31.1] — 2026-11-20

### Modifié
- **UX de notation IMDb automatique (`RatingPrompt`, `TitleDetail`)** :
  - Masquage du bouton redondant *« Enregistrer la note »* dans le drawer d'édition lorsque l'ouverture automatique d'IMDb est activée et que le titre possède un `imdb_id` (seul *« IMDb — Enregistrer et noter »* reste affiché).
  - Affichage d'un badge `IMDb ↗` à côté de *« Noter ce titre »* dans le bloc de notation non noté lorsque l'option est active.

## [v1.31.0] — 2026-11-20

### Ajouté
- **Ouverture automatique d’IMDb à la notation (`auto_open_imdb_on_rate`, `AdminSettings`, `TitleDetail`)** :
  - Nouveau paramètre système `auto_open_imdb_on_rate` (désactivé par défaut), exposé via `GET /api/settings` et configurable via `GET`/`PUT /api/admin/system-settings` avec un interrupteur dédié dans *Admin ➔ Paramètres système* (*« Ouverture automatique d’IMDb à la notation »*).
  - Lorsqu'il est activé et que le titre possède un `imdb_id`, noter un titre depuis la barre de notation directe (`1..10`) ou via *Enregistrer* dans la feuille de notation ouvre automatiquement la fiche IMDb correspondante dans un nouvel onglet, tout en conservant le bouton *« Enregistrer et noter »* dans le drawer d'édition sans ouverture en double.

### Corrigé
- **Test calendrier dépendant de la date (`CalendarMonthGrid.test.tsx`)** :
  - Utilisation de `getAllByText('Dune 3')` pour éviter les faux négatifs le 20 du mois lorsque la carte apparaît simultanément dans la grille mensuelle et dans le panneau du jour sélectionné.

## [v1.30.0] — 2026-11-17

### Ajouté
- **Suppression d'un film dans Radarr et sur le disque depuis le tiroir Arr (`DELETE /api/arr/title/{id}`, `ArrPushSheet`)** :
  - Nouvel endpoint synchrone `DELETE /api/arr/title/{id}` (protégé par le scope `arr:write`, réservé aux films) acceptant les options `delete_files` et `add_import_exclusion` (`true` par défaut) pour supprimer un film de Radarr et effacer ses fichiers sur disque tout en conservant intacts le statut Trackarr, la note et l'historique de visionnage.
  - Nettoyage automatique des exclusions d'import Radarr (`DELETE /api/v3/exclusions/{id}`) dans `ArrService.PushTitle` lors du réenvoi ultérieur d'un film vers Radarr.
  - Bouton **Supprimer de Radarr** dans `ArrPushSheet` (affiché uniquement pour les films confirmés présents dans Radarr) avec vue de confirmation intégrée dans la même feuille, avertissement de suppression définitive sur disque/NAS, case d'exclusion d'import cochée par défaut, gestion d'erreur inline (`errorBanner`) et mise à jour immédiate de l'état local et du cache (`TitleDetail`, `FranchiseRelationsSection`).

### Corrigé
- **Nettoyage atomique et propagation des erreurs lors de la suppression Radarr (`ArrService.DeleteMovieFromRadarr`)** :
  - Propagation des erreurs réseau, de configuration ou HTTP lors de la recherche de repli par `tmdbId` dans Radarr au lieu de les assimiler à une absence.
  - Réinitialisation transactionnelle de `radarr_id` et `downloaded_at` dans SQLite après suppression confirmée ou absence avérée, sans modifier `status`, `my_rating`, `watch_events` ni `arr_ignored`.

### Documentation
- **Synchronisation des guides Arr & API (`docs/dev/arr-integration.md`, `docs/patterns.md`, `docs/llm.md`, `docs/integrations.md`, `docs/user-guide.md`, `docs/INDEX.md`)** :
  - Documentation de l'endpoint `DELETE /api/arr/title/{id}`, du flux de confirmation dans `ArrPushSheet` et du nettoyage des exclusions Radarr au réenvoi.

## [v1.29.4] — 2026-11-17

### Corrigé
- **Adaptation du compagnon de lecture en cours pour les films (`frontend/src/components/LivePlaybackDrawer.tsx`)** :
  - Suppression du préfixe `+1` sur le bouton d'action lorsqu'un film est en cours de lecture (`Marquer vu` au lieu de `+1 Marquer vu`, réservé aux épisodes de séries).
  - Masquage de l'année entre parenthèses lorsque celle-ci vaut `0`.

### Sécurité & Infrastructure
- **Mise à jour des dépendances** : Mise à niveau des dépendances Go et frontend via Dependabot (#105, #106).

## [v1.29.3] — 2026-11-13

### Corrigé
- **Hauteur et cascade du bandeau de lecture en cours (`frontend/src/components/LivePlaybackIndicator.module.css`, `frontend/src/app.module.css`, `frontend/src/app.tsx`)** :
  - Découplage de la hauteur intrinsèque de `LivePlaybackIndicator` (`min-height: 44px`, `padding: 8px 14px`) pour empêcher tout écrasement accidentel à 0px.
  - Définition robuste de la variable CSS `--live-playback-height` via la classe `.withPlayback` sur `.root`, assurant la cascade prévisible vers les tiroirs d'actions et snackbars.

## [v1.29.2] — 2026-11-12

### Corrigé
- **Superposition mobile du bandeau de lecture en cours et du tiroir d'actions (`frontend/src/components/ActionDrawer.module.css`, `frontend/src/components/LivePlaybackIndicator.module.css`, `frontend/src/app.tsx`)** :
  - Introduction de la variable CSS dynamique `--live-playback-height` (44px active, 0px inactive) positionnant la poignée `ActionDrawer` (`ACTIONS`) au-dessus du bandeau de lecture au lieu de la laisser recouverte.
  - Ajustement des marges de défilement du bas de page (`TitleDetail`, `.withNavbar`, `.withSearchBar`) et élévation synchronisée du snackbar d'annulation (`UndoSnackbar`) et de la barre de sélection multiple (`.actionBar`).

## [v1.29.1] — 2026-11-08

### Corrigé
- **Recherche par filtres sans terme textuel (`frontend/src/store.ts`, `frontend/src/pages/Search.tsx`)** :
  - Autorisation de la recherche et de la pagination dans `useSearchStore` dès lors que des filtres sont actifs, sans exiger la saisie d'un caractère dans le champ de recherche.
  - Masquage de l'état vide initial (`search.emptyState`) dès qu'un filtre est sélectionné et affichage immédiat des résultats correspondants ou du message d'absence de résultat.
  - Formatage adapté du compteur de résultats sans terme de recherche (`resultCountNoQuery`, `resultCountNoQuerySingle`).

### Sécurité & Infrastructure
- **Mise à jour des dépendances** : Mise à niveau de `vitest` et `github.com/mark3labs/mcp-go`.

## [v1.29.0] — 2026-11-01

### Ajouté
- **Ingestion des notes Jellyfin via webhook (`UserDataSaved`) & synchronisation sortante (`sync-jellyfin-ratings`)** :
  - Ingestion automatique des notes Jellyfin sur les événements webhook `UserDataSaved` avec coercition sur l'échelle entière 1–10 et déclenchement de la synchronisation AniList en arrière-plan.
  - Outil CLI `sync-jellyfin-ratings` et cible `make jellyfin-sync-ratings` pour propager les notes Trackarr vers l'API REST de Jellyfin avec support du mode simulation (`--dry-run` / `DRY_RUN=1`).

### Documentation & Maintenance
- **Audit de la documentation & synchronisation (`docs/INDEX.md`, `docs/maintenance.md`, `docs/llm.md`, `docs/patterns.md`)** :
  - Mise à jour des références de navigation et des routes : séparation de `/calendar` (calendrier multi-vues) et `/coming-up` (sorties imminentes).
  - Alignement de la section CI/CD avec la suppression des workflows publics d'audit hebdomadaire au profit du démon privé de monitoring.

## [v1.28.0] — 2026-10-25

### Ajouté
- **Page dédiée « À venir » (`/coming-up`) et séparation de la route Calendrier (`/calendar`) (`frontend/src/pages/ComingUp.tsx`, `frontend/src/pages/Calendar.tsx`, `frontend/src/routes.ts`)** :
  - Transformation de `/coming-up` en page dédiée aux sorties imminentes affichant l'intégralité des titres à venir directement depuis `/api/titles/upcoming`.
  - Visualisation immédiate sur chaque tuile de la date de diffusion et de l'épisode suivant (`S2 E4 · 25 oct.`).
  - Filtrage rapide par catégorie (Tous, Séries, Anime, Films).
  - Raccourci d'accès direct vers le calendrier multi-vues depuis l'en-tête.
  - Déplacement du calendrier interactif multi-vues (grille mensuelle, timeline hebdomadaire, vue liste et abonnement iCal) vers sa route dédiée `/calendar`.
  - Mise à jour des onglets de navigation (`components/navItems.tsx`) pour associer le calendrier à `/calendar` et la page d'accueil sous-jacente à `/coming-up`.

## [v1.27.1] — 2026-10-24

### Corrigé
- **Webhook Jellyfin & Live Playback (`internal/service/jellyfin.go`, `docs/integrations.md`)** :
  - Support des champs optionnels `device_name` (`{{{DeviceName}}}`) et `client_name` (`{{{Client}}}`) dans le payload Jellyfin pour afficher le nom convivial de l'appareil lecteur au lieu de l'UUID interne.
  - Mise à jour de la documentation et des instructions dans l'interface (`/admin/jellyfin`) pour indiquer de cocher **Playback Start** et **Playback Stop** dans le plugin Webhook Jellyfin.

## [v1.27.0] — 2026-10-24

### Ajouté
- **Recherche plein texte trigramme SQLite FTS5 (`internal/repository/title_search.go`, migration `051`)** :
  - Création de la table virtuelle `title_names_trigram_fts` avec tokenizer `trigram` et triggers de synchronisation automatique sur `title_names`.
  - Remplacement du scan lourd Levenshtein en mémoire Go par un fallback direct SQL `MATCH` pondéré par le scoring natif `bm25(title_names_trigram_fts)` lors de recherches avec fautes de frappe ou sous-chaînes.
- **Mode compagnon de lecture en direct / Live Playback (`internal/service/playback_hub.go`, `LivePlaybackDrawer.tsx`)** :
  - Service en mémoire singleton `PlaybackHubService` (thread-safe, RWMutex, expiration 4h) sans écriture disque continue sur SQLite pour préserver les disques NAS et éviter toute contention de verrou.
  - Écoute des événements `media.play` / `media.resume` / `media.stop` (Plex) et `PlaybackStart` / `PlaybackStop` (Jellyfin).
  - Exposition de la route `GET /api/playback/active` (`204 No Content` si inactif, `200 OK` avec session JSON si actif).
  - Pastille visuelle pulsante `LivePlaybackIndicator` au-dessus de la barre de navigation mobile.
  - Tiroir coulissant ergonomique `LivePlaybackDrawer` affichant la jaquette, le titre, la saison/épisode, le résumé et un bouton direct `[ +1 Marquer vu ]`.

### Sécurité & Infrastructure
- **Mise à jour des dépendances Go & Frontend** : Mise à niveau groupée des dépendances Go (`go.mod`, `go.sum`) et Frontend (`package.json`, `package-lock.json`).

## [v1.26.21] — 2026-10-22

### Corrigé
- **Performance de « Continuer à regarder » et prévention de la famine SQLite (`TitleRepository.ListContinueWatching`, `TitleRelationRepository`)** :
  - **Suppression de la jointure multi-OR non indexée** : Remplacement de la jointure `JOIN titles mt ON ((tr.provider = 'anilist' AND mt.anilist_id = tr.external_id) OR ...)` par des jointures gauches ciblées utilisant les index couvrants de chaque fournisseur (`idx_titles_anilist_id`, `idx_titles_tmdb_id`, `idx_titles_tvdb_id`). Le temps de calcul de la requête de continuité de sagas passe de ~40–80 secondes à moins de 20 millisecondes sur les bibliothèques volumineuses.
  - **Élimination des sous-requêtes corrélées superflues** : Remplacement des sous-requêtes `COUNT(*)` globales calculées pour chaque ligne candidate par `0` pour les épisodes vus (toujours nuls sur les œuvres à voir) et calcul ciblé du total d'épisodes uniquement sur les séries retenues disposant d'un épisode diffusé.
  - **Résolution des blocages généraux de l'application** : En évitant la monopolisation prolongée des 4 connexions de lecture de `readDB` par des requêtes de plus d'une minute, toutes les autres pages et API (accueil, fiches titres, recherche, stats) répondent à nouveau instantanément même lors du rechargement de la file « Continuer à regarder ».

## [v1.26.20] — 2026-10-17

### Corrigé
- **Sélection et fusion de titres dans la recherche (`Search.tsx`)** :
  - **Résolution de la redirection intempestive en mode fusion** : Suppression de l'attribut `href` sur les cartes de résultats en mode fusion et ajout de l'attribut `data-native="true"`, empêchant l'intercepteur de navigation global de `preact-router` de rediriger vers la fiche titre `/title/:id` lors du clic sur le résultat cible.
  - **Accessibilité clavier et sémantique WAI-ARIA** : Rendu des cartes de sélection avec `role="button"` et `tabIndex={0}`, supportant l'activation par les touches `Entrée` et `Espace` avec arrêt de la propagation de l'événement.
  - **Flux de fusion dédié sur bureau** : Masquage du commutateur de vue grille/liste sur grand écran en mode fusion et maintien de la vue liste détaillée avec son icône de maillon de fusion.
  - **Isolation de la découverte externe** : Désactivation et masquage automatique des résultats externes TMDB/AniList en mode fusion afin de garantir la sélection exclusive parmi les œuvres de la bibliothèque locale.
  - **Extraction réactive des paramètres d'URL** : Prise en charge des propriétés `url` et `matches` injectées par `preact-router` en complément de `window.location.search`.

### Sécurité & Infrastructure
- **Mise à jour des dépendances Go (`go.mod`, `go.sum`)** : Mise à niveau groupée de `golang.org/x/crypto` (v0.58.0), `golang.org/x/image` (v0.47.0) et `golang.org/x/text` (v0.43.0).

## [v1.26.19] — 2026-10-16

### Ajouté
- **Mesh d'ambiance radial GPU & Vignettage dynamique du hero (`TitleDetail`, Issue #92 - Lot 3 / Lot 8)** :
  - **Diffusion d'ambiance zéro-reflow (`TitleDetail.tsx`, `TitleDetail.module.css`)** : Projection d'un maillage radial fluide dérivé de la couleur dominante de l'affiche (`accent_hex`) via les variables CSS `--cover-accent-glow` (opacité 0.24) et `--cover-accent-wash` (opacité 0.12).
  - **Optimisation GPU multi-écrans** : Dégradé radial doux au bas de l'affiche sur mobile (<640px) sans filtre lourd `blur()`, et doubles gradients radiaux profonds avec accélération matérielle (`transform: translateZ(0)`, `filter: blur(72px)`) ancrés derrière l'affiche et le bandeau d'identité sur tablette et bureau (>=1024px).
  - **Immersion chromatique du Hub de Sagas & du tiroir (`FranchiseRelationsSection.tsx`, `.module.css`)** : Teinte dynamique de la barre de saga au survol (`.hubBar:hover`), fond de l'icône de franchise (`.iconWrapperFranchise`), jauge de progression et halo radial immersif dans l'en-tête du tiroir de saga `BottomSheet`.

## [v1.26.18] — 2026-10-16

### Ajouté
- **Sagas & Continuité Chronologique Smart Next-Up (Issue #92 - Lot 2 / Lot 7)** :
  - **Préférence configurable (`saga_chronological_next_up`)** : Paramètre dans **Admin ➔ Préférences** (activé par défaut) contrôlant la proposition automatique du prochain volet chronologique d'une saga lorsqu'un titre est terminé.
  - **Résolution intelligente dans Continuer à regarder (`TitleRepository.ListContinueWatching`)** : Lorsqu'un film ou une série d'une saga est marqué comme terminé (`completed`), Trackarr inspecte le graphe de relations (`title_relations`) et insère le premier volet chronologique non terminé présent en bibliothèque (`plan_to_watch` ou film `watching`) dans la file de lecture avec les métadonnées de source (`is_saga_next_up`, `saga_source_title`, `saga_source_id`).
  - **Carte Hero « Poursuivre la saga » (`NextEpisodeHero.tsx`)** : Lorsqu'une série ou un film est terminé ou à jour, la bannière d'action principale se transforme automatiquement en carte d'invitation vers la suite de la saga, avec navigation directe vers l'œuvre locale ou bouton d'ajout en 1-tap (`+ À voir`).
  - **Badge Saga & Marquage rapide 1-tap (`ContinueWatching.tsx`, `PosterTile.tsx`)** : Affichage d'un badge violet distinctif *Saga* sur les jaquettes de continuité et activation du bouton d'incrémentation rapide circulaire sur les films avec support du toast d'annulation `UndoSnackbar`.

## [v1.26.17] — 2026-10-16

### Ajouté
- **Cache de lecture en mémoire indexé par tags (`internal/cache`, Issue #92 - Lot 6)** :
  - **Mise en cache passive bornée et thread-safe** : Réduction drastique des I/O disque SQLite sur les routes de consultation fréquentes (`/api/titles/continue-watching`, `/api/titles/upcoming`, `/api/stats`, `/api/calendar/events`, `/api/genres`, `/api/countries`, `/api/titles/review-count`) avec éviction FIFO (`maxEntries = 256`) et TTL de sécurité (5 min).
  - **Invalidation transactionnelle post-commit déterministe** : Traçage des tags modifiés (`TagTitles`, `TagStats`, `TagCalendar`) au niveau des `*_writer.go` et invalidation automatique strictement post-commit dans `database.WithTxContext` / `database.CommitTx`, garantissant une cohérence read-after-write stricte sans risque d'invalidation prématurée ou lors d'un rollback.
  - **Isolation du worker de tâches d'arrière-plan** : Le polling périodique de la file d'attente (`FetchDue`) n'invalide pas le cache de lecture.

### Modifié
- **Injection dynamique de la version au build (`Dockerfile`, `release.yml`, `Makefile`)** :
  - Remplacement de la constante de version figée dans `internal/version/version.go` par une valeur fallback `dev`.
  - Injection dynamique de la version (`Version`), du SHA (`Commit`) et de la date (`BuildDate`) au moment de la compilation via `-ldflags` dans le `Dockerfile` (`ARG APP_VERSION`), le workflow GitHub Actions `release.yml` et le `Makefile`.

## [v1.26.15] — 2026-10-11

### Ajouté
- **Déduplication & Filtrage des Résultats TMDB Déjà en Collection (Lot 5 / Roadmap Q4 2026)** :
  - **Exclusion automatique des doublons (`Search.tsx`)** : Les titres découverts via TMDB/AniList déjà indexés dans la bibliothèque locale sont automatiquement filtrés de la section des résultats externes afin d'éviter la redondance avec la section supérieure des résultats locaux.
  - **Indicateur discret d'éléments masqués** : Affichage d'une puce sobre dans l'en-tête de section (`X déjà en collection`) et d'un message d'information épuré lorsque l'intégralité des résultats externes est déjà présente en collection.
  - **Stabilité de session lors de l'ajout** : Les titres ajoutés en 1-tap (`+ À voir` / `+ En cours`) restent visibles durant la recherche active pour préserver l'accès immédiat à l'action d'annulation `UndoSnackbar`.
  - **Cartes entières cliquables (`Search.tsx` & `Add.tsx`)** : Rendu des jaquettes et cartes d'œuvres en collection sous forme de liens sémantiques complets navigables vers `/title/:id` (curseur pointer, surélévation au survol, raccourcis nouvel onglet), tout en maintenant l'isolation stricte des liens d'inspection externes (`TMDB ↗`, `AniList ↗`, `IMDb ↗`).
  - **Harmonisation de la page `/add` (`Add.tsx`)** : Cartes entières cliquables vers `/title/:id` pour les titres possédés et puce filtre interactive optionnelle permettant de masquer à la volée les titres déjà en bibliothèque.

## [v1.26.14] — 2026-10-11

### Ajouté
- **Hub de Sagas & Franchises avec actions 1-tap (`MED-1` / Lot 4)** :
  - **Suppression de la redirection perturbante** : Clic sur une œuvre non présente dans la bibliothèque ne redirige plus vers `/admin/validate`.
  - **Action 1-tap `+ À voir`** : Bouton immédiat sur chaque œuvre absente pour l'ajouter à la liste *À voir* en un clic, avec toast d'annulation `UndoSnackbar`.
  - **Action directe `Arr`** : Bouton d'envoi immédiat vers Radarr ou Sonarr via la feuille modale `ArrPushSheet` sans quitter la fiche média.
- **Webhooks descendants Arr temps réel & Badge Disponible (`MED-2` / Lot 4)** :
  - **Point de terminaison Webhook sécurisé (`POST /api/webhook/arr/{secret}`)** : Réception automatique des événements *On Download* et *On Upgrade* de Radarr et Sonarr avec masquage automatique du jeton dans les journaux Docker.
  - **Badge « Disponible » immédiat** : Horodatage `downloaded_at` persisté dans SQLite, affichant un badge vert émeraude *Disponible* / *Available* sur le `NextEpisodeHero` (film et prochain épisode d'une série) et un indicateur sur les lignes d'épisodes (`EpisodeRow`).
  - **Configuration guidée dans l'interface admin** : Affichage de l'URL du webhook avec bouton de copie en 1 clic dans **Admin ➔ Arr Stack** (`/admin/arr`).
  - **Notification Web Push optionnelle** : Nouveau déclencheur paramétrable `notif_media_downloaded` dans **Admin ➔ Notifications** (`/admin/notifications`) alertant dès qu'un média est prêt à être visionné.

## [v1.26.13] — 2026-10-11

### Ajouté
- **Hover Card Desktop au survol des jaquettes (`UX-1` / Lot 3)** :
  - **Aperçu contextuel instantané (`PosterHoverCard`)** : Bulle contextuelle flottante déclenchée au survol des cartes jaquettes sur grand écran (`@media (hover: hover)`) après une temporisation de 280ms pour éviter les apparitions intempestives lors d'un défilement rapide.
  - **Détails enrichis et actions directes** : Affiche le synopsis court, les notes (TMDB, AniList, note personnelle), les badges de plateformes de streaming (`WatchProviderBadges`), le prochain épisode avec bouton `+1` réactif, et une lueur ambiante douce de la couleur dominante (`accent_hex`).
- **Studio Bento sur la fiche média et raccourcis clavier (`UX-2` / Lot 3)** :
  - **Organisation Bento synchronisée 2 colonnes** : Sur grand écran (≥ 1024px), le bloc Saisons & Épisodes se restructure en deux colonnes équilibrées : rail vertical des saisons à gauche avec jauges de complétion et action de validation globale, et panneau scrollable indépendant des épisodes à droite (`max-height: 520px`), éliminant le défilement asymétrique de 2000px sur les séries longues.
  - **Raccourcis clavier ergonomiques** : Raccourci `W` pour valider instantanément le prochain épisode non vu, et touches `1` à `9` pour changer immédiatement de saison active (sécurisés contre les éléments éditables).
- **Geste tactile de glissement horizontal Swipe-to-Complete sur mobile (`UX-3` / Lot 3)** :
  - **Validation d'épisode au pouce (`EpisodeRow`)** : Glissement horizontal fluide d'une ligne d'épisode révélant un fond d'action vert/accentué avec retour haptique instantané (`HAPTIC_SHORT`) au franchissement du seuil (64px) pour valider un épisode sans viser la case 18px.

### Corrigé
- **Alignement Bento Studio et recherche Desktop** :
  - **Badge des raccourcis clavier repositionné** : Déplacement de l'indicateur ergonomique de raccourcis (`[W] Épisode suivant · [1..9] Saisons`) depuis l'en-tête étroit du rail des saisons vers l'en-tête spacieux du panneau des épisodes, éliminant tout retour à la ligne et désalignement.
  - **Conformité du mode Grille pour la découverte TMDB** : En mode grille (`viewMode = 'grid'`), les résultats TMDB adoptent désormais l'affichage en jaquettes posters (`discoveryGridCard`) aligné avec la grille de la bibliothèque locale, avec jaquette 2:3, puces externes et boutons d'ajout direct.
  - **Symétrie 2 colonnes en mode Liste sur grand écran** : En mode liste (`viewMode = 'list'`), les résultats locaux de la bibliothèque s'affichent en deux colonnes équilibrées (50% de largeur) identiques aux résultats TMDB, supprimant l'étirement excessif sur 1040px.

## [v1.26.12] — 2026-10-11

### Ajouté
- **Liens d'inspection externes directs sans perte de contexte (`SEARCH-1` / Lot 2)** :
  - **Puces d'inspection externes discrètes (`ExternalLinks`)** : Ajout de liens cliquables (`TMDB ↗`, `AniList ↗`, `IMDb ↗`) sur chaque carte de résultat de recherche et de découverte (`Add.tsx` et `Search.tsx`).
  - **Attributs stricts et préservation de l'état** : Les liens s'ouvrent en nouvel onglet (`target="_blank" rel="noopener noreferrer"`) avec arrêt de propagation d'événement (`e.stopPropagation()`), garantissant la conservation intégrale de la saisie utilisateur, des filtres actifs et du défilement dans l'onglet Trackarr.
  - **Stylisation harmonieuse et conformité i18n** : Puces stylisées selon les tokens de couleur officiels (`--brand-tmdb`, `--brand-anilist`, `--brand-imdb`) avec labels ARIA et tooltips localisés en anglais et français.

## [v1.26.11] — 2026-10-11

### Ajouté
- **Optimisation I/O SQLite WAL et maintenance automatique du serveur (`ARCH-1`)** :
  - **Pragmas DSN SQLite haute performance** : Paramétrage du DSN avec `_synchronous=NORMAL`, `_cache_size=-32000` (32 Mo de cache en RAM) et `_temp_store=MEMORY` (`PRAGMA temp_store = 2`), éliminant les `fsync` bloquants à chaque commit de transaction sur les disques durs de NAS tout en garantissant une résilience totale aux pannes.
  - **Purge automatique de la file de tâches (`PurgeCompletedTasks`)** : Implémentation du nettoyage des tâches au statut `dead` avec rétention de 14 jours dans `TaskWriter`.
  - **Cron de maintenance quotidienne et checkpoint WAL** : Planification automatique chaque jour à 04:30 (et lors des cycles périodiques de fond) exécutant la purge des tâches suivie d'un `PRAGMA wal_checkpoint(PASSIVE)` pour recycler les pages WAL sur disque sans interruption de service.
- **Découpage de code frontend (Code Splitting) et gestion de cache HTTP SPA (`ARCH-2`)** :
  - **Lazy loading des routes secondaires** : Découpage asynchrone via `lazy()` et `<Suspense>` pour l'ensemble des pages d'administration (`Admin*`, `AdminSettings`, `AdminAuth`, `AdminTasks`, `AdminNotifications`, `AdminJellyfin`, `AdminAniList`, `AdminArr`, `AdminSeasonAudit`, `Help`, `Validate`), les statistiques (`Stats`), le rétrospectif (`Wrapped`) et la révision de correspondance (`MatchReview`). Le bundle initial téléchargé au premier affichage est réduit à ~191 Ko.
  - **En-têtes HTTP de cache pour la SPA** : Injection d'en-têtes `Cache-Control: public, max-age=31536000, immutable` pour les assets statiques hachés (`/assets/*`), et `Cache-Control: no-cache, no-store, must-revalidate` pour `index.html` et les routes SPA clientes.
- **Workflow GitHub Actions hebdomadaire de propositions d'améliorations et d'idées audacieuses (`weekly-improvements-proposal.yml`)** :
  - Déclenchement automatique chaque vendredi matin à 04:00 UTC (ou via `workflow_dispatch`).
  - Création automatique d'une issue avec labels `antigravity` et `proposal` invitant à l'exploration via 4 sous-agents spécialisés : UX/UI & design émotionnel (mobile-first et grand écran desktop), fonctionnalités & écosystème média, architecture & performance, et concepts décalés/audacieux (*out-of-the-box*).
  - Prévention des doublons si une issue précédente est toujours ouverte, et inclusion du contexte des commits récents des 14 derniers jours.

## [v1.26.10] — 2026-10-11

### Ajouté
- **Désambiguïsation IA multi-candidats et transmission des indices d'épisode (`EpisodeHints`)** :
  - **Désambiguïsation multi-candidats dans la recherche TMDB (`DisambiguateCandidates`)** : Lorsque la recherche TMDB renvoie plusieurs résultats pertinents et que le moteur IA (Gemini) est actif, les 5 premiers candidats (titre, année, synopsis) sont soumis à l'IA pour sélectionner le candidat exact avec confiance élevée ou moyenne, évitant de retenir aveuglément le premier résultat.
  - **Transmission d'indices d'épisode lors des scrobbles (`EpisodeHints`)** : Extraction du titre d'épisode, numéros de saison/épisode et identifiant IMDb d'épisode depuis les webhooks Jellyfin et Plex vers le pipeline de correspondance (`CreateFromScrobble` → `MatchInput`), enrichissant la vérification `VerifyMatch` et la désambiguïsation de catalogue.

### Amélioré
- **Garde d'ambiguïté locale dans `FindByNameAndType`** :
  - Lorsque l'année n'est pas spécifiée (`year <= 0`), la méthode vérifie désormais le nombre de titres locaux distincts portant ce nom. Si plusieurs titres existent (`count > 1`), la méthode renvoie `sql.ErrNoRows` au lieu d'en choisir un arbitrairement via `LIMIT 1`, forçant le pipeline à passer par la désambiguïsation en ligne enrichie des indices d'épisode.

## [v1.26.9] — 2026-10-11

### Corrigé
- **Préservation de la recherche lors de la consultation d'un titre et réinitialisation conjointe des filtres** :
  - **Conservation de l'état de recherche lors de l'accès aux fiches détaillées** : Le champ de recherche, ses résultats, les découvertes externes et les filtres actifs ne sont plus effacés lors de la consultation d'un titre (`/title/:id`) ou d'une personne (`/person/:name`) depuis la recherche. L'utilisation du bouton précédent du navigateur ou du bouton retour de l'interface restaure fidèlement la recherche et sa position de défilement.
  - **Réinitialisation synchronisée des filtres et de la recherche** : Lors de la sortie explicite de la recherche vers une autre section principale (Collection, Calendrier, En cours, etc.), lors de l'effacement volontaire du champ ou lors de l'ouverture d'une nouvelle recherche (notamment via le bouton Explorer de la barre de navigation ou de la barre latérale), les filtres du tiroir sont désormais remis à zéro en même temps que le texte de recherche pour débuter systématiquement sur une page vierge.

## [v1.26.8] — 2026-10-11

### Corrigé
- **Scrobble et correspondance locale de séries homonymes à travers différentes années** :
  - **Filtrage strict sur l'année de sortie dans `FindByNameAndType`** : exigence d'une correspondance exacte sur `year` lorsque l'année est spécifiée (> 0), empêchant un scrobble entrant (ex. Jellyfin/Plex) ou un import de détourner par erreur une adaptation ou un reboot plus ancien partageant le même nom exact (ex. Sherlock Holmes de 1984 détourné vers la version de 1965).

## [v1.26.7] — 2026-10-10

### Ajouté
- **Refonte ergonomique et visuelle de la page de recherche sur grand écran (Desktop ≥ 1024px)** :
  - **Barre de recherche haute fixe sur desktop** : Repositionnement de la barre de recherche au sommet de la page sur desktop, éliminant l'inversion ergonomique du champ ancré en bas de l'écran tout en préservant intacte la barre basse sur mobile (< 1024px).
  - **Bascule d'affichage Grille / Liste** : Intégration d'un sélecteur de vue (grille de posters réactive `PosterCard` ou liste détaillée compacte) avec mémorisation de la préférence dans le stockage local.
  - **Navigation sémantique et clavier** : Remplacement des conteneurs génériques par des liens natifs `<a>` avec styles de survol `:hover` et focus clavier accessible (`:focus-visible`), restaurant l'ouverture dans un nouvel onglet (clic molette / Cmd+clic).
  - **Disposition en grille multi-colonnes pour les résultats de découverte TMDB / AniList** : Adaptation responsive en bento 2 colonnes sur écran large au lieu de bandes étirées sur toute la largeur.

### Amélioré
- **Performance et réactivité de la recherche** :
  - **Debounce de 150ms sur les recherches locales** : Élimination du spam de requêtes simultanées vers SQLite FTS5 lors de la frappe rapide.
  - **Persistance des résultats de découverte TMDB/AniList** : Conservation des résultats externes dans le store Zustand lors de la navigation vers la fiche d'un titre et du retour arrière.
  - **Désactivation des gestes tactiles verticaux sur desktop** : Désactivation du hook de glissement tactile (`useSwipeDownToClose`) sur desktop dans le tiroir de filtres pour éliminer les conflits d'interaction à la souris.

## [v1.26.6] — 2026-10-10

### Amélioré
- **Réinitialisation automatique de la recherche et préremplissage lors des fusions** :
  - **Vidage automatique du champ de recherche** : Le champ de recherche et ses résultats sont désormais automatiquement vidés lors de la navigation hors de la page de recherche (`/search`) ou lors de la sortie du mode fusion, évitant de conserver une recherche obsolète à travers les différentes pages de l'application.
  - **Préremplissage du titre de série en mode fusion** : Lors du déclenchement d'une fusion depuis la fiche d'un titre (`TitleDetail`), le champ de recherche de la page de sélection est automatiquement prérempli avec le nom localisé exact de la série (`mergeSourceName`), lançant directement la recherche des doublons cibles potentiels.

## [v1.26.5] — 2026-10-10

### Ajouté
- **Gestion du déliement et suppression Arr lors du rematch ou modification d'identifiants externes** :
  - **Tiroir de confirmation `ArrUnlinkDrawer`** : lorsqu'une fiche est liée à Sonarr ou Radarr, toute réassociation (rematch TMDB) ou modification d'identifiants externes présente un tiroir de confirmation à 3 choix : supprimer l'entrée dans Sonarr/Radarr et réassocier, délier uniquement dans Trackarr et réassocier, ou annuler.
  - **Suppression côté backend** : implémentation de `DeleteMovieFromRadarr` et `DeleteTitleFromArr` dans `ArrService` pour purger proprement le film de Radarr ou la série de Sonarr si demandé (`delete_from_arr: true`).
- **Détection en direct des entrées Arr supprimées (`ArrPushSheet`)** :
  - Détection automatique lorsqu'une fiche liée dans Trackarr n'existe plus dans Sonarr ou Radarr (`liveDetails.exists === false`).
  - Affichage d'un bandeau d'avertissement et bascule automatique du bouton vers « Envoyer à {App} ».
  - Notification du composant parent (`TitleDetail`) pour réinitialiser immédiatement l'état lié local sans nécessiter de rechargement manuel.

### Corrigé
- **Réinitialisation des identifiants dépendants lors du rematch TMDB** :
  - Réinitialisation systématique de `tvdb_id` et `imdb_id` lors d'un rematch via TMDB sans `tvdb_id` explicite, permettant à l'enrichissement de redériver les identifiants frais depuis TMDB au lieu de conserver un identifiant tiers obsolète ou erroné.
  - Déliement systématique des identifiants Sonarr/Radarr (`ClearSonarrID`, `ClearRadarrID`, `ClearSonarrDeletedAt`) lors d'un changement de correspondance pour éviter toute mise à jour involontaire d'une mauvaise entrée.

## [v1.26.4] — 2026-10-10

### Sécurité & Dépendances
- **Résolution de la vulnérabilité Dependabot #40 (GHSA-68fv-2mgg-jv7q / CVE-2026-93749)** :
  - Mise à jour de la dépendance de développement transitive `source-map-js` vers la version `1.2.2` afin d'éliminer le risque de déni de service par blocage synchrone de la boucle d'événements lors du parsing de source maps indexées (#87).
- **Mises à jour des dépendances frontend & CI** :
  - Mise à niveau du groupe de dépendances frontend : `vite` (`8.3.3`) et `jsdom` (`30.1.2`) (#85).
  - Mise à niveau du groupe de dépendances GitHub Actions (`actions/checkout`, `actions/setup-go`, `actions/setup-node`) (#86).

## [v1.26.3] — 2026-10-09

### Amélioré
- **Page Statistiques (`/stats`) — Refonte UX/UI Desktop & Accessibilité** :
  - **Mise en page Desktop Bento Dashboard (≥ 1024px)** : Conteneur centré (`max-width: 1200px`), barre d'outils filtres intégrée avec le titre, grille de KPIs en 4 colonnes avec carte héros équilibrée, et disposition en bento 2 colonnes équilibrées (genres et notes à gauche, acteurs, réalisateurs, séries de jours et résumé annuel à droite).
  - **Accessibilité (A11y)** : Résolution des boutons imbriqués dans les cartes interactives (`WrappedBanner` et `ArchiveCard`), séparation nette du lien d'action et du bouton de fermeture, et ajout des rôles sémantiques `role="meter"` avec attributs `aria-valuenow`, `aria-valuemin`, `aria-valuemax` sur l'ensemble des jauges de statistiques.
  - **Affordances & Thèmes** : Ajout d'indicateurs visuels de navigation (`→`) sur les lignes interactives d'acteurs et de réalisateurs (ouverture du tiroir de filmographie), suppression des couleurs en dur (`#1e2029`, cyan non lié au thème) et respect strict des jetons de design `tokens.css`.

### Corrigé
- **Tiroir de filtres de recherche (`FilterDrawer`)** :
  - Fermeture automatique du tiroir de filtres lors de tout changement de page / navigation (`handleRoute`), garantissant que le tiroir est systématiquement fermé lorsqu'on revient sur la page de recherche ou de bibliothèque.

## [v1.26.2] — 2026-10-09

### Corrigé
- **Association AniList & Gestion des séries sans saisons/épisodes** :
  - **Fallback TVDB → TMDB** : Correction de `refreshSeriesFromTVDB` pour ne renvoyer `true` que si au moins un épisode d'une saison régulière (`> 0`) a été synchronisé. Quand TVDB ne contient aucun épisode (ex: animes en production ou récemment annoncés), Trackarr bascule correctement vers TMDB au lieu d'ignorer la création de saisons.
  - **Création automatique de la Saison 1 lors de l'association AniList** :
    - Dans `TitleService.SetExternalIDs`, l'ajout d'un identifiant AniList sur une série sans saisons crée automatiquement la Saison 1 (`GetOrCreate`) et y attache l'entrée dans `season_external_ids`.
    - Dans `SeasonExternalHandler.AddAniListID`, acceptation de `seasonID = 0` pour provisionner la Saison 1 et y rattacher l'identifiant AniList.
  - **Interface utilisateur (`TitleDetail` & `RematchSheet`)** :
    - Affichage permanent du bandeau `SeasonAniListStrip` pour les séries anime même en l'absence de saison (`current == null`), avec bouton direct « Associer une entrée ».
    - Affichage d'un état vide explicite pour les épisodes (« Aucun épisode annoncé pour le moment » / « No episodes announced yet ») pour les séries sans saisons ni épisodes.
    - Prise en charge de `seasonID === 0` dans `RematchSheet` affichant « AniList for S1 ».

## [v1.26.1] — 2026-10-09

### Corrigé
- **Séries terminées lors d'un rafraîchissement métadonnées** :
  - Restriction de la complétion automatique d'épisodes (`completeEpisodes`) au premier backfill d'une série terminée importée sans liste d'épisodes (`!HasSyncedSeasons`). Les séries existantes dont les saisons sont déjà synchronisées ne cochent plus automatiquement les nouveaux épisodes diffusés lors de l'ajout d'une nouvelle saison sur TMDB.
  - Réversion automatique du statut d'une série terminée vers `watching` lorsqu'elle reçoit de nouveaux épisodes non vus déjà diffusés et que la série n'est ni terminée ni annulée (`series_status` en cours/returning).
- **Détection automatique d'anime pour les séries japonaises d'animation** :
  - Détection automatique d'anime (`is_anime = true`) lors du rafraîchissement des séries TMDB (`refreshSeriesFromTMDB`) lorsque le pays d'origine est le Japon (`origin_country` = JP) et que le genre comprend l'animation.
  - Détection précoce du statut anime dans les résultats de recherche TMDB (`/api/tmdb/search`), évitant d'ajouter les séries d'animation japonaises avec `is_anime: false` lorsque la recherche AniList est temporairement indisponible ou limitée en débit.

## [v1.26.0] — 2026-10-09

### Ajouté
- **Architecture de Clés d'API nommées & Scopes granulaires (Milestone 2 - Chunk 5)** :
  - Migration de base de données `049_api_keys.up.sql` avec table `api_keys` (`id`, `name`, `key_hash`, `key_prefix`, `scopes`, `created_at`, `last_used_at`, `revoked_at`).
  - Entropie cryptographique de 256 bits (`crypto/rand`, jeton préfixé `trck_live_`, validation regex stricte `^trck_live_[0-9a-f]{64}$`).
  - Scopes administrables granulaires (`library:read`, `library:write`, `library:delete`, `arr:read`, `arr:write`) avec sanctuarisation absolue des identifiants et secrets système.
  - Middleware `mw.UnifiedAuth` assurant la compatibilité ascendante entre les sessions web interactives et les clients automatisés tiers, avec limitation de débit conforme aux en-têtes IETF (`RateLimit-Limit`, `RateLimit-Remaining`, `RateLimit-Reset` et `Retry-After` sur 429).
  - Section de gestion des clés API dans l'interface d'administration (`/admin/auth`) : liste tabulaire des clés, sélection des scopes par cases à cocher, affichage unique du jeton avec bouton de copie, révocation et suppression définitive.
  - Harmonisation des erreurs en format JSON via `httputil.WrapHandler` sur `/api/*` et décodage intelligent dans le client frontend `apiFetch`.
- **Ingestion par lot de titres & Priorisation de la file de tâches (Milestone 2 - Chunk 6)** :
  - Endpoint `POST /api/titles/batch` permettant l'ingestion massive de titres (jusqu'à 100 éléments par requête, tampon maximal de 2 Mo) au sein d'une transaction SQLite atomique unique.
  - Extraction synchrone locale des identifiants et métadonnées d'URLs médias (IMDb, TMDB, AniList, TVDB) via expressions régulières (0 appel réseau sortant) et neutralisation stricte de tout risque SSRF (rejet des adresses IP privées et d'adresses locales).
  - Détection avancée des doublons au sein de la transaction active par identifiants externes et par triplet titre / type / année.
  - Réponses de succès partiel conformes : code HTTP 201 Created si l'intégralité des titres est créée, ou code HTTP 200 OK si des titres existaient déjà ou ont été ignorés.
  - Ordonnancement prioritaire de la file de tâches (`FetchDue` dans `TaskWriter`) privilégiant les synchronisations interactives (`anilist_push_season`, `anilist_push_movie`, `radarr_push`, `sonarr_push`, `sonarr_delete`) devant les enrichissements et rafraîchissements de métadonnées en arrière-plan.
- **Serveur MCP Go natif (Model Context Protocol) & Outils pour Assistants IA (Milestone 2 - Chunk 7)** :
  - Binaire Go autonome (`cmd/trackarr-mcp`) conforme à la spécification officielle MCP via `github.com/mark3labs/mcp-go`, sans runtime Node.js et avec une empreinte mémoire minimale (~12-15 Mo).
  - Hygiène stricte du transport stdio (`log.SetOutput(os.Stderr)`) garantissant un flux JSON-RPC exempt de toute pollution de logs diagnostiques sur la sortie standard.
  - 11 outils MCP complets avec gestion d'erreur auto-corrective (`CallToolResult{IsError: true}`) : `trackarr_search`, `trackarr_get_title`, `trackarr_get_continue_watching`, `trackarr_resolve_url`, `trackarr_get_stats`, `trackarr_add_title`, `trackarr_batch_add`, `trackarr_update_title`, `trackarr_set_episode_watched`, `trackarr_delete_title` (marqué destructif et protégé par le scope `library:delete`) et `trackarr_push_to_arr` (protégé par le scope `arr:write`).
  - Compaction de tokens côté client pour préserver la fenêtre de contexte des modèles de langage.
  - 2 ressources MCP en direct : `trackarr://library/summary` et `trackarr://continue-watching`.
  - Cible Makefile `make build-mcp` pour la compilation standardisée du serveur MCP dans `./tmp/trackarr-mcp`.
  - Documentation développeur dédiée : `docs/dev/mcp-server.md`.

### Modifié
- **Consolidation du flux d'authentification par clé d'API & Hygiène mémoire** :
  - Unification du traitement des en-têtes `Authorization: Bearer` et `X-Api-Key` au sein d'une routine d'authentification commune dans `UnifiedAuth`.
  - Éviction des identifiants de clés supprimées du cache mémoire de limitation de débit `last_used`.

## [v1.25.0] — 2026-10-09

### Ajouté
- **Composant d'en-tête unifié `<AdminHeader>`** : En-tête réutilisable et sticky pour les pages d'administration avec bouton de retour circulaire (34px), navigation déterministe, titre, et slot d'actions personnalisées.

### Modifié
- **Menus déroulants stylisés et réorganisation des paramètres système (`/admin/settings`)** :
  - Remplacement des grilles d'options encombrantes par des menus déroulants compacts et élégants : sélecteur de thème avec pastille dégradée, sélecteur de langue d'interface avec drapeaux nationaux, et sélecteur de langue principale des métadonnées avec drapeaux.
  - Menu déroulant multi-sélection pour les plateformes de streaming (Watch Providers) : affichage des badges actifs dans le déclencheur, cases à cocher interactives avec statut actif/désactivé sans fermeture prématurée, et boutons « Tout sélectionner » / « Tout désélectionner ».
  - Repositionnement hiérarchique de la section des clés d'API et intelligence artificielle (TMDB, TVDB, Gemini, AniList) en dernière position de la page.
- **Standardisation de la largeur des conteneurs d'administration** : Normalisation à `max-width: 840px; margin: 0 auto;` sur AniList, Jellyfin, Notifications et Authentification, à `max-width: 1040px;` sur le hub Admin, et à `max-width: 1200px;` sur les files de tâches et audits de saison, éliminant l'étirement à 100vw sur moniteurs larges.
- **Polissage desktop et internationalisation complète du hub, des tâches et de l'audit de saison** :
  - **Hub d'administration (`/admin`)** : Grille responsive en 2 colonnes (`max-width: 1040px; margin: 0 auto;`) pour les cartes de navigation avec étirement automatique des éléments impairs terminaux.
  - **Tâches en arrière-plan (`/admin/tasks`)** : Intégration de `<AdminHeader>`, disposition en tableau scannable sur écran large (colonnes principales, détails des erreurs, actions alignées), barre d'action groupée flottante centrée et suite de tests unitaires dédiée (`AdminTasks.test.tsx`).
  - **Audit des saisons (`/admin/season-audit`)** : Intégration de `<AdminHeader>`, connecteurs de diff visuels responsifs (badge directionnel avec numéro de saison suggéré, horizontal sur desktop et vertical sur mobile) entre animes scindés et séries mères.
  - **Internationalisation complète (i18n)** : Traduction systématique de tous les badges, statuts, filtres et modales d'administration en anglais et en français (`en.ts`, `fr.ts`).
- **Refonte desktop complète de la page Arr Stack (`/admin/arr`)** :
  - Suppression définitive du tiroir d'actions fixe en bas d'écran (`.actionDrawer`) et de l'espacement artificiel (`.bottomPad`).
  - Intégration de l'en-tête unifié sticky `<AdminHeader>` avec bouton d'enregistrement persistant.
  - Rapatriement de la configuration des connexions (URLs, clés API, tests de connectivité en direct et badges de statut) pour Radarr, Sonarr et Prowlarr en tête de page.
  - Nouvelle grille responsive en 2 colonnes sur écran large (`>= 768px`) : colonne 1 pour Radarr (Standard & Animé) et colonne 2 pour Sonarr (Standard & Animé), avec alignement split-row des options.
  - Normalisation au conteneur standard de 840px centré (`max-width: 840px; margin: 0 auto;`).
  - Internationalisation complète (anglais et français) et accessibilité conforme (labels, `aria-label`, `role="status"`).
- **Refonte et consolidation de la page Notifications Web Push (`/admin/notifications`)** :
  - Intégration de la gestion des clés VAPID (génération automatique, contact administrateur, bouton de regénération et copie rapide de la clé publique).
  - Regroupement des déclencheurs de notification automatisés (rappel d'évaluation, tâche échouée, fin de série).
  - Adoption de l'en-tête sticky `<AdminHeader>` avec bouton d'enregistrement persistant et retour d'information.
- **Évolution de la page Serveurs Multimédia (`/admin/jellyfin`)** :
  - Gestion unifiée et symétrique pour Jellyfin et Plex : jetons secrets de scrobble, URLs de webhook dynamiques avec action de copie en un clic, horodatage du dernier scrobble enregistré et guides détaillés de configuration in-app.
  - En-tête sticky `<AdminHeader>` avec bouton d'enregistrement persistant.
- **Nettoyage et simplification des paramètres système (`/admin/settings`)** :
  - Suppression des sections relocalisées (Stack Arr déplacée vers `/admin/arr`, serveurs multimédia déplacés vers `/admin/jellyfin`, VAPID déplacé vers `/admin/notifications`).
  - Recentrage sur l'Apparence & Thèmes, les Métadonnées & IA (TMDB, TVDB, Gemini, AniList OAuth, langue des métadonnées) et les plateformes de streaming (Watch Providers).
  - Adoption de l'en-tête sticky unifié `<AdminHeader>` et normalisation du conteneur à 840px centré.

### Corrigé
- **Localisation complète des pages d'administration (`/admin/auth`, `/admin/anilist`, `/admin/settings`, `/admin/validate`, `/admin/arr`, `/admin/jellyfin`)** :
  - Traduction intégrale en français et en anglais des écrans de gestion de la sécurité (`AdminAuth`), de synchronisation AniList (`AdminAniList`), des paramètres d'API et métadonnées (`AdminSettings`), de l'outil de validation des correspondances (`Validate`), et des instructions de configuration de webhook Jellyfin (`AdminJellyfin`).
  - Élimination des chaînes textuelles en anglais brut dans le JSX et les dictionnaires (statuts, boutons de test, placeholders, modales de confirmation, sélecteurs de statut et libellés d'instructions d'intégration).
  - Parité stricte des dictionnaires `en.ts` et `fr.ts`.
- **Défilement horizontal sur mobile du hub d'administration (`/admin`)** :
  - Définition de `grid-template-columns: minmax(0, 1fr)` sur `.cardGroup` pour empêcher le débordement des pistes CSS Grid au-delà de la largeur de l'écran.
  - Ajout de `flex-wrap: wrap` et `min-width: 0` sur `.cardTop` et `.cardLabel` pour permettre aux badges d'état volumineux (ex. « TMDB • TVDB • Webhooks ») de passer à la ligne sur écran étroit sans forcer l'élargissement de la carte.
  - Sécurisation du conteneur `.page` avec `width: 100%; box-sizing: border-box;` et adaptation responsive de la boîte d'actualisation globale (`.refreshTopRow`).

## [v1.24.2] — 2026-10-08

### Corrigé
- **Disposition des cartes sans affiche en grille desktop (`PosterCard` & `PosterTile`)** :
  - Suppression du style inline `position: relative` sur `CoverImage` qui écrasait le positionnement absolu de la classe `.coverImage` (`position: absolute; inset: 0`).
  - Remplacement du conteneur flexbox par un positionnement absolu explicite (`bottom: 0; left: 0; right: 0`) pour le bandeau de texte (`labelOverlay`) sur `PosterCard`, évitant que le placeholder stylisé et le titre ne soient disposés côte-à-côte en colonnes sur grand écran.
  - Transmission propre de `className` et gestion uniforme du placeholder à 100% de largeur/hauteur sur `PosterTile` et `CoverPlaceholder`.


## [v1.24.1] — 2026-10-08

### Corrigé
- **Résolution des saisons anime multi-parties sur AniList (#84)** :
  - Détection automatique des split-cours / parties successives d'une même saison (`Part 2`, `Cour 2`, `Part II`, etc.) lors du parcours des relations `PREQUEL` dans `ResolveSeasonChain`.
  - Évite le gonflement erroné du numéro de saison (ex. *Mushoku Tensei* ou *Moi, quand je me réincarne en Slime* comptabilisés en saison 6 au lieu de la saison 3 partie 2).
  - Ajout d'un bouton explicite « + Part » (« + Partie ») sur le bandeau `SeasonAniListStrip` pour associer directement une nouvelle partie AniList à la saison sélectionnée.


### Ajouté
- **Refonte desktop de la fiche titre (« Studio Sidebar »)** : Nouvelle ergonomie en 2 colonnes asymétriques pour les écrans larges (`>= 1024px`) avec :
  - Colonne latérale gauche (300px sticky) : affiche verticale respectant son ratio authentique 2:3 (`<CoverImage />`), barre d'actions rapides desktop (Éditer, Actualiser TMDB, Gérer Sonarr/Radarr, Relier/Rematch, Fusionner, Supprimer), fiche technique et notes personnelles.
  - Colonne principale droite (jusqu'à 1440px) : en-tête d'identité du titre, rangée d'actions ergonomique côte-à-côte associant le bandeau de visionnage (`NextEpisodeHero`) et la carte de notation directe (1 à 10 ou note existante), synopsis, hub des saisons et épisodes élevé directement sous le synopsis pour les séries, distribution et relations de franchise.
  - Disposition intermédiaire tablette portrait (`640px` à `1023px`) : intégration harmonieuse d'une affiche verticale dédiée (130px) dans la zone d'identité du titre avec alignement typographique.
  - Masquage sur grand écran du tiroir rétractable mobile (`ActionDrawer`) au profit de la barre d'outils desktop, avec préservation stricte à 100% du parcours mobile existant.
- **Transformation responsive des BottomSheets en modales centrées sur grand écran** :
  - Sur écrans `>= 768px`, les tiroirs coulissants (`BottomSheet`) se transforment en fenêtres de dialogue modales centrées (`max-width: 480px`, coins arrondis, bordure et ombre élévée), évitant l'étalement à 100% de la largeur d'écran.
  - Encadrement à 600px max et centrage horizontal du tiroir d'actions mobile (`ActionDrawer`) sur les formats tablettes intermédiaires.

## [v1.23.1] — 2026-10-05

### Corrigé
- **Polyfill cancelAnimationFrame dans l'environnement de test Vitest/JSDOM** : Fiabilisation du polyfill global afin d'éviter les exceptions non gérées `ReferenceError: cancelAnimationFrame is not defined` déclenchées lors du démontage ou de l'exécution asynchrone des hooks de rendu.

### Documentation
- **Audit hebdomadaire de la documentation, de l'i18n et des règles LLM** : Synchronisation des spécifications d'ergonomie desktop/mobile, des invariants de navigation unifiée 5 onglets, des raccourcis clavier et de Preact 11 dans `docs/llm.md` et `docs/patterns.md` (#80).

## [v1.23.0] — 2026-10-05

### Modifié
- **Mise à niveau du framework frontend vers Preact 11** :
  - Passage de `preact` en version `^11.0.0` avec synchronisation des dépendances et de l'environnement de build Vite.
  - Durcissement de la gestion du verrouillage de défilement du corps (`body scroll lock`) dans `BottomSheet` via `useLayoutEffect` garantissant la restauration synchrone du style `overflow` lors des transitions d'affichage et du démontage.
  - Alignement des typages TypeScript Preact 11 (`RefObject`, `CSSProperties`, attributs d'accessibilité ARIA sur les images).
  - Ajout du polyfill de test `cancelAnimationFrame` dans l'environnement d'exécution Vitest/JSDOM.

### Sécurité & Infrastructure
- **Verrouillage semver-major dans Dependabot** : Restriction des mises à jour automatiques Dependabot aux versions mineures et correctives (`minor` et `patch`) pour gomod, npm et docker afin d'éviter les montées de versions majeures automatisées inattendues (#82).

## [v1.22.1] — 2026-10-04

### Corrigé
- **Navigation active lors de l'ajout depuis un partage** : Correction de l'état actif dans la barre de navigation et la barre latérale qui mettait en surbrillance l'onglet « Admin » lors de l'arrivée sur `/admin/validate` ou `/add` via le partage PWA ou un lien média. L'onglet « Explorer » (`Explore`) est désormais correctement actif.

## [v1.22.0] — 2026-10-04

### Ajouté
- **Internationalisation complète du frontend & Durcissement i18n (`en` & `fr`)** :
  - Traduction et couverture multilingue intégrale des composants du coeur applicatif (`TitleDetail`, `Library`, `FilterDrawer`, `Sidebar`, `Navbar`, `Search`, `ArrBadge`, `AniListSheet`, `RatingPrompt`, `SeasonAniListStrip`).
  - Correction des chaînes françaises résiduelles en dur dans les composants TypeScript/TSX (notamment « Autres titres » dans `TitleDetail`).
  - Élargissement des règles du linter i18n (`checker.ts`) pour détecter les mots-clés français et garantir la parité stricte des dictionnaires anglais et français.
- **Barre latérale repliable grand écran (`Sidebar`)** :
  - Bascule automatique sur écran large (≥ 1024px) de la barre d'onglets inférieure vers une barre latérale élégante avec logo Trackarr MEDIA, onglets de navigation verticaux et indicateur d'état actif.
  - Mode compact/replié (68px) avec icônes centrées, infobulles accessibles et persistance du choix de réduction dans le stockage local (`localStorage`).
  - Décalage fluide du contenu principal et de la barre de recherche ancrée au bas de la vue bureau (`margin-left: var(--sidebar-width)`).
- **Rayonnage adaptatif fluide sur grand écran (`Library`)** :
  - Remplacement des 3 colonnes figées par une grille adaptative `auto-fill, minmax(105px..160px, 1fr)` s'étirant de 2-3 colonnes sur smartphone jusqu'à 6-8+ colonnes sur bureau et moniteurs larges.
  - Alignement automatique des tuiles de chargement squelettes sur l'empreinte exacte des jaquettes 2:3 sans saut d'affichage.
- **Accélérateurs clavier pour Power Users & Sélection par plage** :
  - Déclenchement universel de la recherche via `Cmd+K` / `Ctrl+K` ou la touche `/` depuis n'importe quel écran avec ciblage immédiat du champ de recherche.
  - Fermeture immédiate des tiroirs (`FilterDrawer`), dialogues et modes de sélection avec la touche `Escape`.
  - Prise en charge de la sélection multiple par plage avec `Shift+Clic` sur les jaquettes de la bibliothèque (`Library`).
- **Barre de navigation unifiée 5 onglets (`Navbar`)** :
  - Remplacement des trigrammes cryptiques (`LIB`, `SCH`, `ADD`, `STA`, `ADM`) par 5 onglets explicites avec libellés traduits (`Collection`, `Explorer`, `Calendrier`, `Stats`, `Admin`), icônes SVG universelles, typographie sans-serif affinée et cibles tactiles de 48px.
  - Mise en surbrillance contextuelle intelligente préservant l'onglet actif lors de la navigation dans les sous-vues (`/continue-watching` reste sous `Collection`, `/releases` sous `Calendrier`).
- **Découverte et ajout unifiés au pouce (`SearchBar` & `Search`)** :
  - Auto-détection des liens partagés ou collés (IMDb, TMDB, AniList) dans la barre de recherche avec redirection instantanée vers la validation de métadonnées.
  - Recherche instantanée multi-sources intégrant la collection locale et la découverte TMDB / AniList avec boutons d'ajout direct en 1 clic (`+ À voir`, `+ En cours`) et notification d'annulation (`UndoSnackbar`).
  - Carte d'incitation à la découverte lorsque aucun média local ne correspond à la requête de recherche.
- **Onboarding guidé et accueil chaleureux (`Library`)** :
  - Remplacement du message brut d'état vide par une carte d'accueil guidée expliquant les webhooks Jellyfin/Plex et la découverte avec boutons d'action directs.
  - État vide accueillant avec bouton direct de réinitialisation des filtres lorsqu'aucun média ne correspond aux critères appliqués.

### Modifié
- **Synchronisation intégrale des captures d'écran et de la documentation utilisateur** :
  - Régénération complète des 7 captures d'écran de référence (`docs/screenshots/01-library.png` à `07-admin.png`) en haute définition mobile (1000×1610) ainsi que la capture d'écran bureau (`08-desktop-library.png`), reflétant fidèlement la navigation à 5 onglets, la recherche unifiée, les badges d'état humanisés et le rayonnage adaptatif.
  - Mise à jour du guide utilisateur (`docs/user-guide.md`), de la vitrine (`README.md`) et de l'index maître (`docs/INDEX.md`) pour documenter la barre latérale bureau, les raccourcis clavier universels et la recherche unifiée.
- **Humanisation du wording & Dé-geekification** :
  - Élimination des en-têtes préfixés par des commentaires de code (`// IN PROGRESS`, `// COMING UP`, `// RELEASES`, `// ` dans `Stats`) au profit d'une titraille éditoriale élégante et localisée.
  - Remplacement des libellés de badges bruts en majuscules (`PLAN`, etc.) par des badges d'état traduits et humanisés (« À voir » / « Watchlist », « En cours », « À jour », « Terminé », « Abandonné »).
- **Fluidité & Zéro-Reflow (`SwipeActions`)** :
  - Suppression du reflow forcé synchrone (`containerEl.offsetHeight`) et remplacement de la transition combinée `max-height` + `margin-bottom` par un effondrement matériel CSS Grid (`grid-template-rows: 1fr -> 0fr`).
  - Accélération matérielle GPU du glissement horizontal (`transform: translateX(...)`) avec restauration instantanée et sans reflow en cas d'erreur.
- **Transitions matérielles GPU des tiroirs bas d'écran (`ActionDrawer` & `FilterDrawer`)** :
  - Élimination de `transition: max-height` au profit d'animations sur le compositeur GPU (`transform: translateY(...)`) garantissant 60–120 FPS sur smartphone sans recalcul géométrique du layout.
  - Fixation de la hauteur de poignée à 38px sur `ActionDrawer` avec translation calculée (`calc(100% - var(--drawer-handle-height))`), et effondrement par grille CSS isolée (`.drawerInner`) sur `FilterDrawer`.
- **Fluidification de la barre de progression (`Admin`)** :
  - Remplacement de l'animation de `width` par une transformation matricielle fluide `transform: scaleX(...)` avec point d'ancrage à gauche (`transform-origin: left`).
- **Résolution des conflits de gestes tactiles avec `PullToRefresh`** :
  - Confinement strict du défilement vertical (`overscroll-behavior-y: contain`) sur les conteneurs de tiroirs et onglets de filtres pour bloquer le chaînage d'overscroll du navigateur Android.
  - Détection du défilement interne (`scrollTop > 0`) dans `useSwipeDownToClose` pour préserver le scroll naturel des listes d'options sans fermeture accidentelle du tiroir.
  - Isolation des événements tactiles (`stopPropagation`) lors du glissement descendant et désactivation automatique de `PullToRefresh` sur `Library` et `Search` tant qu'un tiroir ou une feuille modale est ouverte.
- **Ergonomie tactile des boutons d'action rapide sur jaquettes (`PosterCard` & `PosterTile`)** :
  - Agrandissement de la zone de frappe tactile à 44×44px minimum via pseudo-élément sans altérer la taille visuelle du bouton.
  - Isolation stricte des événements tactiles (`pointerdown` `stopPropagation`) pour éliminer tout déclenchement parasite du clic de navigation ou du geste d'appui long sur la carte.
  - Remplacement de l'animation élastique cartoon (`springPop`) par une micro-transition de confirmation sobre et nette de 180ms (`quickConfirm`).
- **Contraste des thèmes & Accessibilité WCAG AA (`tokens.css`)** :
  - Rehaussement du contraste du jeton de texte secondaire `--ink-mute` à ≥ 4.5:1 sur fond sombre à travers les 4 thèmes (`vault`, `cyber`, `sunset`, `emerald`).
  - Correction du contraste des boutons d'accent du thème Sunset (`--accent-fg: var(--bg)` garantissant un contraste ≥ 5.1:1 sur corail).
- **Élimination des tics visuels « AI Slop »** :
  - Suppression de la bordure gauche arbitraire de 3px sur `MatchReviewCard` et du bandeau d'accent de 3px sur `NextEpisodeHero`.
  - Remplacement des dégradés avec découpe de texte (`background-clip: text`) dans `Wrapped` par des contrastes solides nets.
- **Accessibilité technique (Audit & Repères structurels)** :
  - Ajout du repère structurel `<main id="main-content">` autour des pages routées dans `App.tsx`.
  - Ajout de `role="img"` sur le composant `TypeBadge` pour conformité avec la spécification des éléments portant un `aria-label`.

## [v1.21.9] — 2026-10-02

### Modifié
- **Lisibilité du badge de statut « DROPPED »** : application d'un fond plein sémantique rouge (`var(--status-crit)`) avec texte blanc (`#fff`) sur le composant `StatusBadge` pour garantir un contraste optimal et homogène avec les autres statuts de la carte.
- **Audit hebdomadaire de la documentation, de l'i18n et des règles LLM (#77)** :
  - Spécification détaillée du cycle de vie de suppression et de réajout Sonarr dans `docs/dev/arr-integration.md`, `docs/dev/database-model.md`, `docs/background-jobs.md`, `docs/llm.md`, `docs/integrations.md` et `docs/user-guide.md`.
  - Documentation de la migration 048 (`sonarr_deleted_at`) et du rôle protecteur de `ConfirmationDrawer` lors du réajout à Sonarr.
  - Validation de la parité stricte des dictionnaires de traduction (`en.ts` / `fr.ts`) et de l'absence de chaînes ou commentaires non anglais dans les composants frontend.

### Sécurité & Infrastructure
- Mise à jour de la dépendance de développement `jsdom` (#76).

## [v1.21.8] — 2026-09-27

### Ajouté
- **Confirmation de réajout à Sonarr pour les séries supprimées** :
  - Détection et persistance de l'historique de suppression de Sonarr via la colonne `titles.sonarr_deleted_at`.
  - Affichage d'un badge distinctif « Supprimée » et remplacement du bouton d'envoi par « Réajouter à Sonarr » sur la fiche d'une série préalablement supprimée de Sonarr.
  - Validation de l'intention de l'utilisateur par un tiroir de confirmation (`ConfirmationDrawer`) avant d'ouvrir la feuille de configuration du push Sonarr.
  - Nettoyage automatique des exclusions de listes d'import Sonarr (`DELETE /api/v3/importlistexclusion/{id}`) lors du réajout réussi et réinitialisation de `sonarr_deleted_at` et `arr_ignored`.

## [v1.21.7] — 2026-09-25

### Ajouté
- **Synchronisation de la suppression des séries abandonnées avec Sonarr (#74)** :
  - Option dans le tiroir d'édition (`EditSheet`) pour supprimer une série de Sonarr lors du passage au statut « Abandonné » (cochée par défaut lors du basculement, ou décochée pour les séries déjà abandonnées).
  - Tâche d'arrière-plan `sonarr_delete` envoyant la requête `DELETE /api/v3/series/{id}?deleteFiles=true&addImportListExclusion=true` à Sonarr pour purger les fichiers du disque et ajouter l'exclusion de liste d'import (évite la réimportation automatique par une collection ou liste).
  - Nettoyage automatique de `sonarr_id` et marquage de `arr_ignored = 1` en base de données.

## [v1.21.6] — 2026-09-21

### Sécurité & Dépendances
- Mise à jour des dépendances de développement frontend : Vite (`8.3.0`), Vitest (`5.0.1`) et plugins associés (#71).

### Modifié
- **Audit hebdomadaire de la documentation, de l'i18n et des règles LLM** (#72) :
  - Vérification de la parité stricte i18n (`en.ts` / `fr.ts`) et de l'absence totale de chaînes en dur ou commentaires non anglais.
  - Spécification formelle de l'alignement de type au Rematch et des garanties de payload `CreateAndEnrich` dans `docs/dev/matching-pipeline.md`.

## [v1.21.5] — 2026-09-15

### Modifié
- **Audit exhaustif et synchronisation de la documentation et des captures d'écran** :
  - Régénération intégrale des captures d'écran de l'application (`docs/screenshots/01-library.png` à `07-admin.png`) en haute définition mobile (1000x1610) sur une base de données réelle (7 532 titres), reflétant fidèlement le tiroir de filtres compact avec menus déroulants, la poignée fermée mono-ligne, le héros du prochain épisode avec estimateur de binge, les badges de disponibilité Arr/streaming, le snackbar d'annulation universel et la décomposition naturelle du temps de visionnage.
  - Mise à jour et enrichissement du sommaire maître (`docs/INDEX.md`), du guide d'introduction (`docs/overview.md`), du guide utilisateur (`docs/user-guide.md`), de la configuration API (`docs/api-setup.md`), des intégrations (`docs/integrations.md`), du déploiement (`docs/deployment.md`), de la maintenance (`docs/maintenance.md`), de la référence LLM (`docs/llm.md`), des patterns d'architecture (`docs/patterns.md`), des tâches de fond (`docs/background-jobs.md`), du modèle de BDD (`docs/dev/database-model.md`), du pipeline de matching (`docs/dev/matching-pipeline.md`) et du fichier `README.md`.
  - Harmonisation des routes d'administration SPA vers `/admin/settings` (correction des anciennes références `/admin/system-settings`).

## [v1.21.4] — 2026-09-15

### Ajouté
- **Affichage de la version de l'application sur le tableau de bord Admin** :
  - Exposition du champ `app_version` dans la réponse de l'endpoint `GET /api/admin/system-settings`.
  - Affichage d'un badge de version épuré (`vX.Y.Z`) en haut à droite du tableau de bord d'administration (`Admin.tsx`).

### Supprimé
- **Nettoyage de l'en-tête d'administration** :
  - Suppression du badge redondant « Online » et du sous-titre « Personal instance » dans l'en-tête du tableau de bord d'administration.

## [v1.21.3] — 2026-09-14

### Corrigé
- **Alignement du type de titre lors du Rematch et fiabilisation de l'enrichissement d'arrière-plan** :
  - `POST /api/titles/{id}/rematch` et le composant `RematchSheet` transmettent et mettent désormais à jour le type du titre (`type: 'series' | 'movie'`) en fonction de l'onglet de recherche sélectionné, évitant qu'une série remariée ne reste figée en film en base de données.
  - Correction de l'erreur d'envoi aux applications Arr (`radarr add returned 400: Root folder does not exist`) provoquée par le routage erroné d'une série vers Radarr au lieu de Sonarr lorsque le type en base était corrompu.
  - Correction de `CreateAndEnrich` qui programmait une tâche d'enrichissement avec un payload vide (`{"title_id": id}`) écrasant le titre nouvellement créé en film non confirmé lors de son exécution.
  - Ajout d'une protection dans `handleEnrichment` récupérant les données en base si le payload reçu est incomplet, et protection dans `buildEnrichmentUpdate` empêchant tout changement de type de titre lors d'un matching non confirmé.

## [v1.21.2] — 2026-09-14

### Modifié
- **Audit hebdomadaire de la documentation et des règles LLM** :
  - Synchronisation de `docs/patterns.md`, `docs/llm.md` et `docs/user-guide.md`.
  - Harmonisation et nettoyage de l'inventaire des routes API (suppression des doublons d'administration) et des composants frontend (`PrimeBadge`).
  - Documentation approfondie de la persistance de session des filtres, du tiroir de filtres compact, du Hub Bar unifié et des protections par `ConfirmationDrawer`.

### Sécurité & Dépendances
- Mise à jour des dépendances Go (`go-dependencies`) et développement frontend (`vitest`).

## [v1.21.1] — 2026-09-11

### Corrigé
- **Tiroir de filtres (`FilterDrawer`) en bas de page** :
  - Suppression de la première ligne de poignée redondante (`FILTERS (count)`) lorsque le tiroir est ouvert, l'en-tête du tiroir assurant le rôle d'en-tête unique avec chevron de fermeture et bouton Réinitialiser.
  - Ajout d'un espacement vertical (`bottomPad`) entre la dernière rangée de contrôles de filtres et la barre de navigation (`Navbar`).
  - Correction du rognage des filtres en bas de tiroir (notamment le champ de pays dans l'onglet Genres & Origine) grâce à l'augmentation de la hauteur maximale (`max-height: min(70vh, 460px)` pour le tiroir et `min(55vh, 380px)` pour le contenu).

## [v1.21.0] — 2026-09-11

### Modifié
- **Refonte des blocs Univers & Franchise et Historique de visionnage (`TitleDetail`)** :
  - Remplacement de l'ancien bloc double empilé (~720px de hauteur) par une barre de raccourcis compacte unifiée (Hub Bar ~100px) regroupant Univers/Franchise et Historique de visionnage (Proposition 3C).
  - Réduction de plus de 600px de défilement vertical, rendant la progression et la liste des saisons et épisodes immédiatement visibles sans défilement sur mobile.
  - Affichage de l'aperçu synthétique dans chaque rangée (titre, nombre d'éléments, pourcentage de complétion, prochain titre chronologique ou dernier visionnage).
  - Intégration de tiroirs coulissants modernes (`BottomSheet`) avec fermeture au glisser, support du bouton retour Android et a11y pour explorer l'univers étendu ou l'historique détaillé.

## [v1.20.1] — 2026-09-11

### Corrigé
- **Résolution et affichage des affiches sur la page « À venir » (`/coming-up`)** :
  - Correction de l'affichage des jaquettes dans les vues mensuelle (`CalendarMonthGrid`) et hebdomadaire (`CalendarWeekTimeline`).
  - Utilisation de `getCoverUrl()` pour les vignettes miniatures d'événements et intégration du composant `CoverImage` pour les cartes de sorties du jour sélectionné et la frise de la semaine, évitant la résolution erronée en chemin relatif par rapport à la route courante (`/coming-up/<cover>`).
  - Ajout d'un repli propre avec icône de remplacement (`CoverPlaceholder`) en cas d'erreur de chargement ou d'absence d'affiche.
  - Couverture de test unitaire enrichie avec des noms de fichiers de jaquettes relatifs pour prévenir toute régression.

## [v1.20.0] — 2026-09-11

### Ajouté
- **Case à cocher de marquage en masse de saison avec annulation universelle (`TitleDetail`)** :
  - Case à cocher d'en-tête de saison (`18x18px`) parfaitement alignée avec la colonne des cases à cocher d'épisodes (`padding: 0 12px` dans le bloc de progression).
  - Permet de marquer l'intégralité des épisodes de la saison active comme vus ou non vus en un seul tap avec mise à jour optimiste immédiate.
  - Intégration complète avec le snackbar d'annulation universel (`UndoSnackbar`) permettant d'annuler immédiatement l'opération.
  - Support backend complet dans `POST /api/titles/{titleID}/episodes/batch-watch` pour le marquage inverse (`watched: false`), avec ajustement du temps de visionnage cumulé, rétrogradation automatique du statut du titre (`Completed` vers `Watching`), et synchronisation AniList.
- **Découverte et ajout en direct sur la page d'ajout (`/add`)** :
  - Barre de recherche supérieure avec détection de saisie, effacement rapide (`✕`) et interrogation simultanée décalée (debounced 300ms) de TMDB (`type=all`), AniList et de la bibliothèque locale.
  - Détection automatique des médias déjà présents dans la collection avec badge cliquable *« Dans la bibliothèque ↗ »* redirigeant directement vers la fiche détaillée (`/title/:id`).
  - Boutons de suivi rapide en 1 tap `[+ À voir]` et `[+ En cours]` créant instantanément le média enrichi et affichant le toast d'annulation universel avec suppression de rollback en cas d'annulation.
- **Rafraîchissement synchrone immédiat des métadonnées** :
  - Prise en charge du paramètre de requête `?sync=true` sur la route `POST /api/titles/{id}/refresh`.
  - Exécution synchrone de la mise à jour des métadonnées (affiches, résumés, saisons, épisodes) et rechargement direct dans `TitleDetail` sans nécessiter de rafraîchir manuellement la page.

### Modifié
- **Zéro chaîne codée en dur & stricte parité i18n** :
  - Remplacement de l'ensemble des textes statiques en anglais dans `ActionDrawer.tsx`, `Login.tsx`, `Setup.tsx`, `Add.tsx` et `TitleDetail.tsx` par des clés de traduction typées.
  - Parité stricte 1-pour-1 entre les dictionnaires `en.ts` et `fr.ts` validée par l'audit automatisé de linter i18n (`scripts/lint-i18n.mjs`).

## [v1.19.0] — 2026-09-11

### Ajouté
- **Notification universelle d'annulation avec compte à rebours circulaire périmétrique (`UndoSnackbar`)** :
  - Composant toast snackbar flottant centré au-dessus de la barre de navigation avec minuterie circulaire SVG radiale animée (compte à rebours de 5 secondes avec anneau périmétrique s'épuisant en sens horaire et affichage des secondes restantes).
  - Déclenchement automatique sur les actions modifiant l'état : marquage rapide « +1 », marquage d'épisode vu, marquage de film vu, suppression de titre.
  - Bouton d'annulation (« Annuler » / « Undo ») permettant d'inverser immédiatement l'action effectuée sans friction.
  - Exécution différée sécurisée pour la suppression de titre (`onExpire`) garantissant un véritable retour en arrière en cas d'annulation.
  - Nettoyage et vidage automatique des actions en attente lors du déchargement de la fenêtre (`beforeunload`).
- **Retour haptique et animation de ressort sur les boutons « +1 »** :
  - Animation physique de ressort (`@keyframes springPop`) avec rebond dynamique à l'appui sur le bouton `+1` des affiches (`PosterCard`, `PosterTile`).
  - Déclenchement d'une vibration haptique courte (`haptic([15, 30, 15])`) via l'API Vibration des terminaux mobiles.
- **Vagues de chargement shimmer sur les squelettes (`shimmerWave`)** :
  - Remplacement des pulsations d'opacité statiques par une vague de brillance animée directionnelle (`background-position` sur dégradé linéaire multi-stops) pour l'ensemble des squelettes de l'application (`Library`, `Releases`, `ComingUp`, `PresetLibrary`, `SectionCards`, `SectionRow`).
  - Intégration harmonieuse avec les 4 thèmes via le token dynamique `--skeleton-bg` et `@keyframes shimmerWave`.

## [v1.18.9] — 2026-09-11

### Ajouté
- **Poignée fermée unifiée à ligne unique avec puces dismissibles défilantes (`FilterDrawer`)** :
  - Barre horizontale de 42 px au-dessus de la barre de navigation avec déclencheur `[ FILTRES (compte) ⌄ ]` à gauche et conteneur à défilement horizontal fluide de puces de filtres actifs à droite.
  - Chaque filtre actif (statut, type, anime, genre, pays, dates, notes, tri) est affiché sous forme de puce cliquable avec croix de suppression `×` permettant de retirer individuellement le critère sans rouvrir le tiroir.
  - Prévention de la propagation du clic sur les puces et sur la zone de défilement pour garantir un usage tactile sans ouverture involontaire du tiroir.

### Modifié
- **Persistance des filtres de session** :
  - Conservation des filtres actifs en mémoire Zustand lors de la navigation entre les vues de détail de titre et la bibliothèque ou la barre de navigation.
  - Réinitialisation des filtres strictement restreinte au clic explicite de l'utilisateur sur le bouton de réinitialisation (« Réinitialiser »), à la suppression des puces, ou au rechargement de la page.
- **Protection anti-débordement des onglets sur écrans étroits (320 px)** :
  - Prise en charge du défilement horizontal (`overflow-x: auto`) sans barre visible sur la barre d'onglets du tiroir de filtres.
  - Ajustement responsive par média-requête (`@media (max-width: 360px)`) des paddings, espacements et taille de police pour les viewports très compacts (320 px type iPhone SE).
  - Internationalisation complète des libellés de sous-onglets (`tabBasics`, `tabGenres`, `tabDates`) et labels d'accessibilité de retrait de filtres.

## [v1.18.8] — 2026-09-11

### Ajouté
- **Système de tokens de contraste et d'accessibilité WCAG AAA (`--accent-fg`)** :
  - Introduction du token dynamique `--accent-fg` calibré sur l'ensemble des 4 thèmes (Vault: 8.55:1 AAA, Cyber: 8.00:1 AAA, Sunset: 3.67:1 AA bold / contraste élevé, Emerald: 7.40:1 AAA).
  - Élimination des tokens fantômes dans `tokens.css` (`--bg-surface`, `--surface`, `--surface-hover`, `--text-dim`, `--text-muted`, `--radius-xs`, `--radius-sm`, `--radius-lg`, `--shadow-modal`, `--wash-anilist`).
  - Unification des tokens de marque Radarr (`--brand-radarr: #ffc230`) et Sonarr (`--brand-sonarr: #00c0ff`).
  - Carte d'intégration Jellyfin dédiée dans le panneau d'administration (`Admin.tsx`) sous la section *Intégrations & Services Externes*.
- **Tiroirs de confirmation pour les actions destructives et de masse (`ConfirmationDrawer`)** :
  - Sécurisation de la validation en masse des correspondances dans `MatchReview` (« Tout confirmer »).
  - Sécurisation de la fusion globale des saisons dans `AdminSeasonAudit` (« Tout fusionner »).
  - Sécurisation de la déconnexion du compte OAuth dans `AdminAniList` (« Se déconnecter »).

### Modifié
- **Thématisation dynamique des icônes SVG** :
  - Remplacement des imports de couleurs statiques `colors.*` par `stroke="currentColor"` et variables CSS dans `Navbar`, `EpisodeRow`, `SearchBar`, `typeIcons` et `Admin`, adaptant immédiatement les glyphes lors d'un changement de thème.
  - Nettoyage des paramètres d'URL (`cleanPath.split('?')[0]`) pour l'activation des onglets de la barre de navigation.
  - Remplacement du fond d'alerte `ErrorBanner` par un voile sémantique rouge `color-mix(in srgb, var(--status-crit) 12%, var(--bg-elev))` au lieu d'un voile de couleur d'accent.

## [v1.18.7] — 2026-09-11

### Modifié
- **Refonte compacte UX/UI des filtres et du tri (`FilterDrawer`)** :
  - Remplacement des 20+ boutons puces (chips) encombrants par des contrôles compacts : sélecteur de tri stylisé avec bouton toggle d'ordre rapide `[ ↑ / ↓ ]`, sélecteur de statut de visionnage et contrôle segmenté pour le type (`Tout`, `Film`, `Série`) avec pastille Anime.
  - Réduction de plus de 60 % de la hauteur du tiroir déplié (passant de 480 px à ~170 px), laissant plus de 80 % de l'écran visible pour la grille de jaquettes.
  - Élimination complète du vide sous le tiroir grâce à un ajustement automatique au contenu sans padding mort au-dessus de la barre de navigation.
  - Ajout d'un sélecteur contextuel de statut de série s'affichant uniquement lorsque le type `Série` est actif.



### Modifié
- **Refonte UX/UI du bouton rapide « +1 » sur les cartes de la bibliothèque et des strips** :
  - Remplacement du disque cyan opaque par un bouton circulaire en verre sombre translucide (*dark glassmorphism* avec `backdrop-filter: blur(8px)` et fine bordure).
  - Typographie nette avec symbole `+` en couleur d'accent et chiffre `1` en blanc fixe (`#ffffff`) sur tous les thèmes.
  - Troncature automatique du titre de la carte avec points de suspension (`...`) juste avant le badge (`padding-right: 38px`), évitant toute collision ou superposition de texte.
- **Déplacement des badges de plateformes de streaming sur la fiche du titre** :
  - Retrait des badges de la zone d'en-tête/identité du titre pour alléger la présentation.
  - Intégration dans la carte *Détails* immédiatement sous la ligne « Sources », avec libellé i18n dédié (*Plateformes* / *Platforms*).

### Corrigé
- **Élimination des superpositions de badges en haut des cartes de la liste** :
  - Retrait de l'indicateur de plateforme de streaming sur `PosterCard` et `TitleCard`. La présence sur une plateforme restant consultable sur la page dédiée du titre, les badges de type (gauche) et de statut (droite) ne risquent plus de se chevaucher sur les affiches compactes.
- **Masquage du badge de disponibilité Arr et du bouton rapide +1 pour les épisodes non diffusés** :
  - Harmonisation de la détection des épisodes non disponibles : un épisode est désormais considéré non disponible s'il possède une date de diffusion future (`air_date > aujourd'hui`), s'il est un placeholder indicatif (`TBA`, `TBD`) ou si la série est déjà à jour (`caught_up`).
  - Résolution de l'anomalie sur *The Pitt* (et les séries avec saisons futures déjà référencées dans TMDB) où S03E01 s'affichait `DISPO` avec un bouton `+1` actif alors que sa diffusion n'intervient qu'en 2027.
  - Masquage du bandeau `NextEpisodeHero` et du bouton d'incrémentation `TitleCard` lorsqu'aucun épisode diffusé n'est en attente de visionnage.
  - Exclusion des épisodes futurs non diffusés du décompte d'épisodes restants et de l'estimation de binge (`unwatchedEpisodesCount`).
- **Exclusion des épisodes non diffusés lors du marquage complet et de l'évaluation de fin de série** :
  - `MarkAllWatchedForTitle` ignore désormais strictement les épisodes dont la date de diffusion est dans le futur (`air_date > aujourd'hui`) ainsi que les placeholders `TBA`/`TBD`, évitant de marquer artificiellement comme vus des épisodes futurs lors de l'auto-complétion ou du backfill.
  - `HasUnwatchedEpisodes` filtre les épisodes non diffusés dans le futur et les placeholders `TBA`/`TBD`, permettant aux séries terminées ou annulées de basculer correctement en statut `completed` dès lors que tous les épisodes diffusés ont été visionnés.
  - Couverture complète par des tests unitaires dédiés validant la préservation des épisodes futurs et des placeholders lors d'un marquage global.

## [v1.18.5] — 2026-09-10

### Ajouté
- **Indicateur de progression et contrôle de l'actualisation complète de la bibliothèque (`/admin`)** :
  - Affichage d'une barre de progression en temps réel avec pourcentage, titre en cours de traitement et compteur (`X / Total`).
  - Nouveaux contrôles permettant d'interrompre/suspendre (`Arrêter`), reprendre (`Reprendre`) ou réinitialiser (`Recommencer`) le balayage des métadonnées.
  - Nouveaux endpoints d'API `GET /api/admin/refresh-all/status` et `POST /api/admin/refresh-all/cancel` (avec support de `?restart=true` sur `POST /api/admin/refresh-all`).
- **Persistance du curseur d'actualisation de la médiathèque** :
  - Sauvegarde automatique de l'état et du curseur dans la table `settings` (`refresh_job_progress`), permettant la reprise automatique ou manuelle sans perte de progression après un redémarrage du conteneur.

### Modifié
- **Priorisation des titres jamais actualisés** :
  - `TitleRepository.ListAllForRefresh` ordonne désormais par `last_refreshed_at ASC NULLS FIRST, id ASC` au lieu de `updated_at DESC`. Les titres n'ayant jamais été enrichis sont traités en priorité absolue, empêchant les relances répétées de bloquer indéfiniment sur les mêmes titres récents.

### Corrigé
- **Relations TheTVDB pour les films** :
  - `refreshTVDBRelations` filtre désormais les films (`TitleTypeMovie`) et les identifiants TheTVDB invalides avant d'appeler `/series/{id}/extended`, éliminant les requêtes en erreur HTTP 404 et 400 dans les journaux d'arrière-plan.

## [v1.18.4] — 2026-09-09

### Corrigé
- **Génération et affichage des rétrospectives Wrapped** :
  - Suppression de la rétroactivité sur Wrapped : le `Scheduler` ne balaie plus les années passées et n'enclenche la génération de snapshot qu'« à date » pour l'année écoulée (`time.Now().Year() - 1`), sous condition d'activité réelle (`total_titles > 0`).
  - Correction de `StatsRepository.AvailableYears` pour renvoyer uniquement les années d'activité de visionnage (`watch_events`) plutôt que l'année de sortie minimale des médias en bibliothèque (`titles.year`).
  - Suppression de la sauvegarde automatique de snapshots lors de la simple consultation `GET` d'une année passée.
  - Le worker `generate_wrapped` ignore désormais les années à 0 titres (aucun appel IA Gemini inutile, aucun snapshot vide enregistré, aucune notification push).
  - Migration de base de données 046 nettoyant automatiquement tous les instantanés vides (`total_titles = 0`) dans `wrapped_snapshots`.
  - `WrappedRepository.ListArchives` et le frontend ignorent désormais tout snapshot vide éventuel.

### Ajouté
- **Contrôles d'affichage et réduction des Wrapped sur la page Stats** :
  - Bouton de masquage (✕) sur la bannière Wrapped de l'année en cours, mémorisé dans `localStorage` pour l'année.
  - Section des bilans passés réductible en une barre compacte à une seule ligne avec pastilles d'accès rapide par année (`[ 2025 ]`) et bouton Développer/Réduire, mémorisé dans `localStorage`.
  - Masquage complet de la section des archives lorsqu'aucun bilan contenant des titres n'est disponible.

## [v1.18.3] — 2026-09-05

### Modifié
- **Statut « À jour » (Caught Up) pour les séries en cours sans épisode restant (ex. Dan Da Dan)** :
  - `TitleRepository.GetByID` calcule et hydrate désormais le champ dérivé `caught_up` (via la condition SQL unifiée `caughtUpCond`).
  - Les pages `TitleDetail`, `Search`, et les composants `TitleCard` et `PosterCard` transmettent désormais systématiquement `caughtUp` à `StatusBadge`, affichant le badge cyan `CAUGHT UP` lorsque tous les épisodes diffusés ont été visionnés.
  - Le bandeau héros de prochain épisode (`NextEpisodeHero`) est masqué lorsque la série est à jour (`caught_up`) ou lorsque l'épisode suivant est un placeholder "TBA" / "TBD".
  - `HasUnwatchedEpisodes` et `MarkAllWatchedForTitle` ignorent les épisodes indicatifs non diffusés "TBA" / "TBD".
  - Suppression du forçage inconditionnel du statut `watching` dans la synchronisation TMDB pour les séries `returning`.
- **Affichage et actions sur les cartes et listes de titres** :
  - Masquage du bouton d'action rapide `+1` épisode et du badge de disponibilité Arr (`SxxExx DISPO`) pour les titres abandonnés (`dropped`).
  - Masquage du badge de disponibilité Arr pour les épisodes déclarés "TBA" / "TBD".
  - Exclusion des épisodes "TBA" du décompte d'épisodes restants et du temps d'estimation de binge (`unwatchedEpisodesCount`).

## [v1.18.2] — 2026-09-05

### Modifié
- **Modularisation des services d'arrière-plan (`Scheduler` & `MetadataSyncService`)** :
  - Décomposition de l'orchestration des crons récurrents (`internal/service/scheduler.go`) et de la synchronisation de métadonnées (`internal/service/background.go`).
  - Migration de base de données 045 ajoutant `generate_wrapped` à la contrainte CHECK de `task_queue.task_type`.
  - Nettoyage des dépendances non utilisées injectées dans `CalendarHandler` (`writeDB`, `settingRepo`).
- **Refactorisation frontend & Gestion des gestes tactiles** :
  - Extraction du hook partagé `useSwipeDownToClose` (`frontend/src/hooks/useSwipeDownToClose.ts`) avec écouteurs non-passifs `{ passive: false }` prévenant le défilement parasite lors du glisser vers le bas dans `FilterDrawer` et `ActionDrawer`.
  - Décomposition modulaire de `FilterDrawer` en sous-composants par onglet (`FilterBasicsTab`, `FilterGenresTab`, `FilterDatesTab`).
  - Consolidation de la signature des 32 props individuelles de `FilterDrawer` en structures typées `FilterState` et `FilterActions`.

## [v1.18.1] — 2026-09-05

### Sécurité & Infrastructure
- **Protection contre le listage de répertoires et traversal** : Sécurisation du endpoint de covers (`/api/covers/`) empêchant le parcours de répertoires et l'accès arbitraire aux dossiers parents ou dotfiles.
- **Protection DoS sur les requêtes entrantes** : Limitation de la taille des réponses distantes à 15 Mo pour les posters AniList et limitation stricte à 50 Mo pour les archives ZIP de sauvegarde décompressées.
- **Limitation de débit sur le flux calendrier** : Application du middleware de rate limiting (60 requêtes/minute) sur `/api/calendar.ics`.
- **Qualité de code & Linters** : Mise à niveau de `golangci-lint` en version `v2.13.2` compatible Go 1.24+ avec 0 erreur.

### Modifié
- **Architecture de persistance & Modèle Writer** :
  - Isolation compile-time stricte des mutations SQL via `WrappedWriter`, `SeasonExternalIDsWriter` et `TitleRelationWriter` exigeant une transaction `*sql.Tx`.
  - Migration de l'orchestration des transactions SQL depuis les handlers HTTP (`internal/handler/`) vers les services métier (`TitleService`, `LibraryService`).
  - Découplage de la file de tâches asynchrones (`TaskQueueWorker`) avec dispatch de handlers enregistrables (`TaskHandlerFunc`).
  - Déduplication de l'extraction et du scan de lignes de titres SQLite via `scanTitleRow`.
  - Amélioration de la concurrence : suppression des verrous prolongés lors de l'authentification externe TVDB dans `DynamicConfigService`.

## [v1.18.0] — 2026-09-05

### Ajouté
- **Module Sauvegarde & Exportation 1-Clic et Restauration d'Archive ([#58](https://github.com/Soviann/trackarr/issues/58))** :
  - Boutons d'exportation directe 1-clic : `JSON Complet` (`/api/admin/export/json`), `CSV Tableur` (`/api/admin/export/csv`), et `Trakt.tv Sync` (`/api/admin/export/trakt`).
  - Zone de glisser-déposer pour importer des archives et fichiers de sauvegarde (.zip, .json, .csv).
  - Mode prévisualisation sécurisé (*dry-run*) affichant les statistiques de sauvegarde (titres détectés, nouveaux titres à importer, doublons déjà présents ignorés, erreurs) avant confirmation des écritures.
  - Exécution transactionnelle de l'import avec mise en file d'attente automatique des tâches d'enrichissement asynchrones.
- **Harmonisation UI de System Settings & API Keys ([#58](https://github.com/Soviann/trackarr/issues/58))** :
  - En-tête standardisé avec bouton circulaire `←` (retour arrière) et alignement visuel identique aux pages Tâches et Audit.
  - Aération des cartes de sections avec un espacement uniforme de 20px (`gap: 20px`).

## [v1.17.0] — 2026-09-05

### Ajouté
- **Décomposition naturelle du temps de visionnage et filtres avancés sur la page Stats ([#57](https://github.com/Soviann/trackarr/issues/57))** :
  - Décomposition humaine du watch time cumulé en années, jours, heures et minutes (ex: `3 ans 87 j 16 h` en FR / `3 yrs 87 d 16 h` en EN) dans une carte Hero dédiée, avec sous-titre détaillé (`Équivalent à 28 392 heures • 50 251 épisodes`).
  - Ligne de filtres temporels avec bouton `Tout l'historique`, sélecteur compact en pilule `<select>` pour filtrer par année spécifique (généré dynamiquement de la première année en base à l'année courante), et bouton `30 derniers jours`.
  - Ligne de filtres par type de média : `Tous Médias`, `🎬 Films`, `📺 Séries`, `⛩️ Anime`.
  - Filtrage complet backend (`GET /api/stats?timeframe=...&year=...&media_type=...`) sur l'ensemble des métriques, genres, acteurs, réalisateurs, notes et rétrospectives.


## [v1.16.0] — 2026-09-05

### Ajouté
- **Barre de recherche et tiroir de filtres fusionnés en bas de page (`SearchBar` / `FilterDrawer`)** :
  - Champ de recherche docké en bas de l'écran (au-dessus de la barre de navigation) avec bouton d'accès aux filtres et badge de compteur actif (`[ N ]`) directement intégré dans la barre.
  - Tiroir de filtres flottant s'ouvrant au-dessus de la barre de recherche lors de l'activation des filtres.
  - Séparation claire des réinitialisations : bouton `✕` pour effacer uniquement la saisie de texte dans le champ de recherche, et bouton dédié `✕ Réinitialiser` dans l'en-tête du tiroir avec libellé `FILTRES (N ACTIFS)` pour remettre à zéro les critères de tri, de statut et de filtrage sans toucher au texte saisi.
  - Clamping fluide des titres longs sur 2 lignes propres (`-webkit-line-clamp: 2`) sur les cartes de résultats et de la bibliothèque pour éviter les troncatures abruptes.

## [v1.15.0] — 2026-09-05

### Ajouté
- **Notation directe conditionnelle sur la fiche titre (`TitleDetail`)** :
  - Affichage d'une bande tactile de notation 1-tap directe (`1` à `10`) sur la carte de note lorsque le titre n'est pas encore noté, avec enregistrement instantané et synchronisation AniList/IMDb.
  - Affichage épuré de la note (`8/10`) avec bouton d'action *« Modifier »* ouvrant le tiroir de modification/suppression de note lorsque le titre est déjà noté.
- **Module de suivi de Sagas / Univers par titres (`FranchiseRelationsSection`)** :
  - Carte de suivi de franchise enrichie affichant la progression globale basée sur les titres (*« X / Y Titres vus »*) avec barre de progression graduée.
  - Puce encadrée indiquant le prochain titre chronologique à visionner (*« Suivant : ... »*) ou message de complétion intégrale.
  - Bandeau horizontal fluide des opus de la saga avec scrollbar masquée (`scrollbar-width: none`), puces stylisées (vu `✓`, prochain `▶`, à venir) et navigation directe au clic.

## [v1.14.0] — 2026-09-05

### Ajouté
- **Bouton rapide +1 épisode sur Continue Watching & Bibliothèque (`PosterCard` / `PosterTile`)** :
  - Ajout du chargement groupé de l'épisode suivant (`NextEpisode`) dans la requête `ListContinueWatching` du backend Go (`GET /api/titles/continue-watching`).
  - Bouton circulaire d'action rapide `+1` superposé avec espacement symétrique (`bottom: 10px; right: 10px;`) sur les affiches de reprise de lecture et de la grille bibliothèque, conforme à la maquette (`v1.9-ux-ui-improvements.html`).
  - Mise à jour immédiate et optimiste de la barre de progression et du compteur d'épisodes en place avec appel API asynchrone (`PATCH /titles/{id}/episodes/{epId}`).
  - Affichage sous le titre du code de l'épisode à regarder (`S{saison} E{épisode}`).
- **Badge de disponibilité Arr Stack (`DISPO`) & Streaming** :
  - Badge discret `S{saison}E{épisode} DISPO` en haut à droite des affiches si le titre est suivi dans Sonarr/Radarr et possède un épisode disponible.
  - Intégration du composant `WatchProviderBadges` sur les affiches de la bibliothèque en vue grille (`PosterCard`) et en vue liste (`TitleCard`) pour visualiser instantanément la disponibilité des plateformes de streaming configurées (Netflix, Prime Video, Disney+, Apple TV+, Max, Canal+, Crunchyroll, Paramount+, ADN).

## [v1.13.0] — 2026-09-04

### Ajouté
- **Recherche AniList intégrée et raccourcis de recherche pour les saisons d'anime** :
  - Endpoint API `GET /api/anilist/search?query=...` interrogeant l'API GraphQL publique d'AniList pour renvoyer les correspondances d'animes avec jaquettes, titres (anglais et romaji), formats (TV, ONA, Movie, OVA...), années et nombre d'épisodes.
  - Recherche AniList interactive dans la feuille de liaison de saison (`RematchSheet`) : pré-remplissage et recherche instantanée dès l'ouverture, sélection en 1 clic pour lier une saison, et lien rapide *« Search on AniList.co ↗ »* ouvrant la recherche dans un nouvel onglet de navigateur.
  - Conservation de la gestion des parties multiples (ordre et suppression) et de la saisie manuelle d'ID ou d'URL.



## [v1.12.1] — 2026-09-03

### Ajouté
- **Sélecteur d'indexeur et badges sur la page Releases (`/releases`)** :
  - Extraction dynamique des indexeurs Prowlarr disponibles depuis les résultats et ajout d'un menu déroulant interactif pour filtrer la liste par indexeur.
  - Affichage du badge de l'indexeur sur chaque carte de release et dans le panneau de détails (`ReleaseDetailSheet`).

### Corrigé
- **Scintillement rapide (*flickering*) de la liste des releases (`/releases`)** :
  - Mémoïsation de la fonction de traduction `t` dans `useTranslation()` via `useCallback` pour éviter l'instanciation de nouvelles références à chaque rendu, éliminant la boucle infinie de re-fetch et d'affichage des skeletons.
  - Génération de clés composites déterministes `${indexerId}-${guid}` pour empêcher les collisions de clés Preact lorsque plusieurs indexeurs sont activés dans Prowlarr.
  - Internationalisation complète des labels et boutons du composant `ReleaseDetailSheet`.


## [v1.12.0] — 2026-09-01
  - **Expérience interactive multi-diapositives (Story Player)** : Lecteur immersif à 6 diapositives avec défilement automatique, barre de progression dynamique, mise en pause par appui prolongé ou bouton dédié, navigation tactile/clavier et sélecteur d'année.
  - **Diapositive 1 (Vue d'ensemble)** : Métriques annuelles clés (temps total de visionnage avec équivalents parlants en jours/mois/années, titres découverts, épisodes scrobblés, note moyenne, taux de complétion précis).
  - **Diapositive 2 (Coups de Cœur)** : Top 3 par catégorie (Films, Séries TV, Anime) avec médailles, affiches et notes personnelles.
  - **Diapositive 3 (Meilleures Sorties)** : Top des nouveautés parues et visionnées au cours de l'année.
  - **Diapositive 4 (Champion du Revisionnage)** : Calcul rigoureux des véritables cycles de revisionnage (différenciation des scrobbles automatiques Plex/Jellyfin/Emby comptabilisés en intégralité et des marquages manuels en lot/fusions plafonnés à 1, avec détail des épisodes distincts).
  - **Diapositive 5 (Cast, Équipe & Genres)** : Répartition des genres favoris et classement des acteurs et réalisateurs les plus vus de l'année.
  - **Diapositive 6 (Persona IA Gemini)** : Profil cinéphile sur mesure généré par Gemini (titre d'archétype concis, badges, citation marquante, rétrospective synthétique d'une phrase et anecdotes/faits insolites percutants) avec repli déterministe hors-ligne.
  - **Instantanés Immuables en Base & Compilation Automatique au 1er Janvier** : Table SQLite `wrapped_snapshots` figeant les rétrospectives des années passées (aucun recalcul entre consultations). Tâche de fond `generate_wrapped` s'exécutant au 1er janvier pour compiler automatiquement l'année écoulée et envoyer une notification Web Push (`notif_wrapped_ready`).
  - **Galerie d'Archives des Bilans Passés sur `/stats`** : Section dédiée affichant les cartes d'archives de toutes les années précédentes (année, affiche principale, archétype IA, badges de persona, temps total de visionnage et lien direct vers l'histoire).
  - **Bannière d'accès direct sur `/stats`** et support bilingue complet (anglais & français).


## [v1.11.1] — 2026-08-30

### Ajouté
- **Audit et Linter i18n anti-français hardcodé (`make test-front` & `make lint-front`)** :
  - Mise en place d'un moteur d'analyse statique (`frontend/src/i18n/checker.ts`) détectant automatiquement les chaînes de caractères, textes JSX, attributs UI et commentaires en français hors du dictionnaire `locales/fr.ts`.
  - Intégration d'un test Vitest (`src/i18n/i18n-audit.test.ts`) et d'un script CLI (`npm run lint:i18n`) vérifiant à la fois l'absence de texte hardcodé et la parité stricte des clés et paramètres de traduction entre `en.ts` et `fr.ts`.
  - Prise en charge des annotations d'exception inline `// i18n-ignore`.
  - Internationalisation complète de la page des releases (`Releases.tsx`).

## [v1.11.0] — 2026-08-30

### Ajouté
- **Statistiques des Acteurs et Réalisateurs les plus vus (`/stats`)** :
  - Extraction et classement dynamique des 10 acteurs et 10 réalisateurs les plus vus basés sur les crédits de la bibliothèque (`titles.credits`) et l'état de visionnage réel (`last_watched_at` ou statuts `completed` / `watching`).
  - Barres de progression proportionnelles interactives sur la page Statistiques.
  - **Tiroir de filmographie interactif (`PersonFilmographyDrawer`)** : Clic sur un acteur ou un réalisateur pour ouvrir un volet déroulant répertoriant tous les titres associés présents dans la médiathèque locale, avec accès direct aux fiches et lien vers la filmographie complète (`/person/:name`).
- **Internationalisation complète de la page Statistiques (`Stats.tsx`)** :
  - Support multilingue rigoureux (Français & Anglais) via `useTranslation()` couvrant l'intégralité des libellés de cartes, insights, barres de statistiques et dates d'activité récente.


## [v1.10.1] — 2026-08-30

### Modifié
- **Internationalisation Frontend & Uniformisation i18n (`en.ts` / `fr.ts`)** :
  - Extraction de l'ensemble des textes statiques résiduels dans le dictionnaire i18n (`en.ts` pour l'anglais par défaut et `fr.ts` pour le français).
  - Internationalisation complète des composants : `NextEpisodeHero`, `PersonalNotesCard`, `ComingUp`, `CalendarMonthGrid`, `CalendarWeekTimeline`, `CalendarIcalModal`, `FranchiseRelationsSection`, et `SeasonSideStories`.
  - Formatage dynamique des dates et jours de la semaine selon la locale active (`fr-FR` ou `en-US`).
  - Ajout d'une règle d'architecture stricte dans `AGENTS.md` interdisant les chaînes de caractères localisées en dur dans les composants JSX/TSX.

## [v1.10.0] — 2026-08-30

### Ajouté
- **Calendrier In-App Multi-Vues (`/coming-up`)** : Refonte complète de la page des sorties à venir avec un sélecteur de mode de vue à 3 options :
  - **Grille Mensuelle (`CalendarMonthGrid`)** : Calendrier 7 colonnes (Lundi–Dimanche) avec navigation temporelle fluide, retour « Aujourd'hui », pastilles interactives par statut et miniatures de sorties du jour sélectionné.
  - **Frise Hebdomadaire (`CalendarWeekTimeline`)** : Colonnes détaillées pour chaque jour de la semaine avec jaquettes, badge épisode (`S02E08`), titre d'épisode et badges de plateformes de streaming.
  - **Vue Liste Classique** : Préservation du mode grille d'affiches avec badges relatifs (`Today`, `in 5d`) et restauration automatique de la position de défilement (`useScrollRestoration`).
  - **Filtres par Catégorie** : Filtrage instantané par *Tous*, *🎬 Films*, *📺 Séries* et *⛩️ Anime*.
  - **Persistance des préférences** : Sauvegarde automatique du mode de vue favori dans le `localStorage`.
- **Flux d'Abonnement iCal Synchronisé (RFC 5545)** :
  - Endpoint public tokenisé `GET /api/calendar.ics?token=...` servant un flux d'agenda iCalendar conforme (all-day events, `VEVENT`, UIDs déterministes, repliement de lignes à 75 octets et échappement des caractères spéciaux).
  - Modal d'abonnement `CalendarIcalModal` avec copie d'URL 1-clic, boutons directs d'abonnement Apple Calendar (`webcal://`) et Google Calendar, guides d'utilisation pas-à-pas et rotation de token secret (`POST /api/calendar/token/regenerate`).
- **Nouveaux Endpoints Backend** :
  - `GET /api/calendar.ics` : Flux calendrier RFC 5545.
  - `GET /api/calendar/events` : Données d'événements calendaires enrichies pour l'interface utilisateur.
  - `GET /api/calendar/token` & `POST /api/calendar/token/regenerate` : Gestion et rotation du token de calendrier dans SQLite `settings`.

## [v1.9.0] — 2026-08-30

### Ajouté
- **Watch Providers Configurables (`WatchProviderBadges`)** : Remplacement de l'ancien badge statique Prime par un composant multi-plateformes dynamique prenant en charge 9 services de streaming reconnus (Netflix, Amazon Prime Video, Disney+, Apple TV+, Max, Canal+, Crunchyroll, Paramount+, Animation Digital Network).
- **Gestion des plateformes actives dans les Paramètres (`/admin/settings`)** : Nouvelle section permettant d'activer ou désactiver individuellement chaque plateforme de streaming avec prévisualisation des badges colorés.
- **Support complet multi-écrans** : Affichage des badges de streaming sur la fiche titre (`TitleDetail`), les cartes compactes de reprise de lecture (`ContinueWatching`), et les sorties à venir (`ComingUp`).
- **Synchronisation backend des préférences** : Clé de paramètre `enabled_watch_providers` stockée dans SQLite, exposée dans `/api/config`, `/api/settings` et `/api/admin/system-settings` avec rechargement à chaud.

## [v1.8.1] — 2026-08-30

### Modifié
- **Épuration de la fiche titre (`NextEpisodeHero`)** : Suppression du bandeau redondant de félicitations lorsque tous les épisodes sont vus, l'état étant déjà clairement indiqué par le badge et le statut de la série.

## [v1.8.0] — 2026-08-30

### Ajouté
- **Bouton Héroïque Épisode Suivant (`NextEpisodeHero`)** : Bouton d'action proéminent sur la fiche titre permettant de marquer le prochain épisode non visionné comme vu d'un seul clic (`▶ Marquer S02E06 comme vu`), sans avoir à déplier la liste des saisons.
- **Calculateur de Binge & Temps restant** : Estimation en temps réel de la durée nécessaire pour rattraper une série en cours (*« ⏱️ Reste ~3h 15m (4 ép.) »*) ou de la durée totale estimée pour les œuvres en liste à voir (*Plan to Watch*) et les films.
- **Notes Personnelles (`PersonalNotesCard`)** : Bloc de texte épuré sur chaque fiche titre avec auto-sauvegarde asynchrone débouncée (500ms) permettant d'ajouter et d'éditer des notes, mémos ou recommandations privées.
- **Migration de schéma SQLite (043)** : Ajout de la colonne `personal_notes TEXT` sur la table `titles`, intégrée aux modèles Go, à la lecture/écriture transactionnelle (`TitleWriter`), à l'endpoint `PATCH /api/titles/{id}` et à la fusion de titres (`Merge`).

### Documentation
- **Architecture des tâches d'arrière-plan et Task Queue (`docs/background-jobs.md`)** : Documentation exhaustive du service de rafraîchissement quotidien (`BackgroundService`), de la file de tâches asynchrone SQLite (`TaskQueueWorker`), du cycle de vie des tâches (`pending`, `running`, `sleeping`, `dead`), du rate limiter partagé (`APILimiter`) et du protocole d'arrêt gracieux (`shutdownWG`).

## [v1.7.0] — 2026-08-30

### Ajouté
- **Sagas de films (TMDB Collections)** : Détection et affichage de l'ensemble des films d'une même saga cinématographique (ex: *Harry Potter*, *Dune*, *Le Seigneur des Anneaux*, *Star Wars*, *Fast & Furious*) dans la section « Saga & Collection », avec correspondance automatique des films possédés et bouton `[+ Ajouter]` pour les manquants.
- **Univers de séries & Spin-offs (TheTVDB Franchises)** : Regroupement et affichage des séries préquelles, suites et spin-offs rattachés à un univers télévisé (ex: *Breaking Bad* ↔ *Better Call Saul* ↔ *El Camino*, *Game of Thrones* ↔ *House of the Dragon*).
- **Sélecteur d'ordre de visionnage (Chronologique vs Date de sortie)** : Bascule dynamique permettant de visionner une saga ou un univers soit par ordre chronologique de l'histoire (⏱️ Chronologie), soit par ordre de diffusion historique (📅 Sortie).
- **Intégration visuelle en carte standard & Repliage par défaut** : Formatage harmonieux au design de la fiche titre (`.card` avec fond élevé, bordure et typographie standard) et repliage automatique au-dessus de 3 résultats avec bouton interactif « Voir plus (+N) » / « Voir moins ».
- **Intégration au rafraîchissement unitaire et global** : Récupération et mise à jour automatique des sagas TMDB et univers TVDB lors du rafraîchissement d'une fiche (`POST /api/titles/:id/refresh`) et lors du cycle global (`POST /api/admin/refresh-all` et cron).
- **Réconciliation multi-providers unifiée** : Extension de la jointure SQL de relations pour réconcilier en simultané les identifiants AniList, TMDB et TheTVDB avec l'état de la bibliothèque locale.

## [v1.6.0] — 2026-08-30

### Ajouté
- **Side Stories & Films AniList dans la timeline des saisons** : Intégration directe des films et OAVs rattachés à la fin des épisodes de la saison parente (ex: *My Hero Academia: Two Heroes* affiché chronologiquement après la Saison 2), avec support de plusieurs hors-séries par saison, statuts de visionnage et bascule rapide.
- **Section Univers & Franchise** : Ajout d'une section dédiée sur la fiche des animes récapitulant l'ensemble des films, OAVs, résumés et spin-offs reliés via AniList, avec filtres par catégorie (*Tous*, *Films*, *OAVs*, *Spin-offs*) et indicateurs de suivi.
- **Ajout direct des titres manquants** : Bouton d'action direct `[+ Ajouter]` sur les cartes et blocs de side stories absentes de la médiathèque redirigeant automatiquement vers l'écran d'ajout/validation (`/admin/validate`) pré-rempli avec l'entrée AniList.
- **Réconciliation automatique & Push AniList** : Détection dynamique des films et hors-séries présents dans la médiathèque locale avec synchronisation croisée du statut de visionnage vers AniList.

### Corrigé
- **Content-Security-Policy pour les jaquettes distantes** : Prise en charge des domaines CDN AniList (`s4.anilist.co`, `*.anilist.co`) et TVDB (`artworks.thetvdb.com`) dans la directive `img-src` de la CSP pour l'affichage direct des affiches externes.

## [v1.5.0] — 2026-08-29

### Ajouté
- **Langue des métadonnées configurable** : Ajout d'un paramètre dédié dans l'administration (`/admin/settings`) permettant de choisir la langue source prioritaire pour les titres et métadonnées (Français, Anglais, Allemand, Espagnol, Italien, Portugais, Japonais), distinct de la langue de l'interface utilisateur.
- **Support multilingue étendu (TMDB & TVDB)** : Extraction et enrichissement des traductions de titres dans plusieurs langues lors des recherches et de la synchronisation en arrière-plan.
- **Résolution dynamique des titres & alternatives** : Priorisation automatique de la langue configurée pour le titre principal et classement adapté des titres alternatifs sur l'ensemble de l'interface.

## [v1.4.0] — 2026-08-24

### Ajouté
- **Scripts de pré-lancement & init Docker** : Prise en charge des scripts personnalisés utilisateur et root (`/docker-entrypoint-init.d/`, `/data/init.d/`) lors du démarrage du conteneur.
- **Audit de saisons & Consolidation** : Détection intelligente des faux doublons, consolidation simplifiée des saisons et tri déterministe dans l'outil d'audit (`/admin/season-audit`).
- **Documentation exhaustive & Aide intégrée** : Ajout d'une page d'aide in-app (`/help`), d'un guide d'installation pour toutes plateformes (`docs/deployment.md`) et de spécifications techniques (`docs/dev/*`).

### Sécurité & Infrastructure
- **Préparation Open-Source** : Standardisation du `docker-compose.yml` public (`ghcr.io/soviann/trackarr`), suppression de tous les résidus d'infrastructure privée et sécurisation des workflows GitHub Actions.
- **Refactoring & Qualité** : Migration du namespace de module Go vers `github.com/Soviann/trackarr`, centralisation des constantes de configuration et standardisation des parsers JSON `httputil`.

## [v1.3.4] — 2026-08-24

### Corrigé
- **Restauration de défilement & Navigation** : Préservation rigoureuse de la position de défilement dans les listes (`Library`, `ComingUp`, `ContinueWatching`, `Search`) lors du retour arrière (`Back`) tout en garantissant l'ouverture au sommet (`scrollY = 0`) lors de la navigation vers une nouvelle page ou fiche titre.

## [v1.3.3] — 2026-08-24

### Corrigé
- **Défilement lors des changements de page** : Réinitialisation systématique de la position de défilement en haut de page (`window.scrollTo(0, 0)`) lors des navigations SPA (notamment vers la page d'aide et les pages d'administration).

## [v1.3.2] — 2026-08-24

### Modifié
- **Tableau de bord Admin** : Affichage de 'Arr Stack' en titre principal et 'Radarr / Sonarr / Prowlarr' en sous-titre sur la carte d'intégration.

## [v1.3.1] — 2026-08-24

### Modifié
- **Carte Releases & Prowlarr** : Remplacement de l'intitulé d'indexeur spécifique par 'Explore Prowlarr' sur la carte d'accueil de la bibliothèque et neutralisation du nom d'indexeur par défaut dans la fiche de release et l'aide.

## [v1.3.0] — 2026-08-24

### Ajouté
- **Gestion des options Radarr & Sonarr** : Ajout d'un drawer interactif complet permettant de consulter et mettre à jour les options d'un média (profil de qualité, dossier racine, statut surveillé, recherche immédiate) directement depuis l'application via `GET/PUT /api/arr/title/:id`.
- **Réorganisation des sources externes** : Déplacement des boutons d'accès direct (IMDb, TMDB, TVDB, AniList) dans la section Détails de la fiche titre.

### Corrigé
- **Liens directs Radarr & Sonarr** : Résolution des erreurs 404 en construisant dynamiquement les URLs basées sur le `titleSlug` et l'instance configurée (`/movie/{slug}` et `/series/{slug}`).
- **Affichage dynamique des Releases** : Masquage automatique de la carte Releases et répartition à 50% des cartes restantes sur la bibliothèque lorsque Prowlarr n'est pas configuré.

## [v1.2.1] — 2026-08-24

### Corrigé
- **Orientation du Progress Ring Orbital** : Inversion et calage de la progression dans le sens horaire partant de 12h (midi) en trait plein (65%) et se terminant par les pointillés (35%) sur tous les assets vectoriels, favicons et icônes PWA.

## [v1.2.0] — 2026-08-24

### Corrigé
- **Authentification par mot de passe local** : Prise en charge complète des sessions JWT en mode mot de passe seul lorsque `GOOGLE_ALLOWED_EMAIL` n'est pas configuré, empêchant le rejet erroné des requêtes par le middleware `JWTAuth`.

### Modifié
- **Audit de qualité & Refactoring DRY** : Factorisation de l'émission et de la pose des cookies de session JWT (`issueAuthCookie`), centralisation des déclenchements de rafraîchissement asynchrone (`asyncRefresh`), et standardisation du parsing des paramètres et requêtes d'administration via `httputil`.

### Corrigé
- **Icônes PWA d'installation (192, 512, Maskable)** : Regénération complète de tous les fichiers PNG d'icônes en véritable 32-bit RGBA avec le monogramme TR et anneau orbital dans la zone de sécurité (safe zone 70%) sur fond `#0b0f19`, et ajout de cache-busting `?v=2` dans `manifest.json`.

## [v1.1.0] — 2026-08-23

### Ajouté
- **Abstraction Multi-IA (`AIProvider`)** : Formalisation de l'interface `AIProvider` (`VerifyMatch`, `FuzzyResolve`, `IdentifyAnimeSeason`) permettant de brancher facilement d'autres moteurs d'IA (OpenAI, Claude, Ollama) en plus de Gemini.
- **En-tête de marque Trackarr** : Ajout de la typographie de marque stylisée avec dégradé thématique dynamique dans l'en-tête de la bibliothèque (`Trackarr / Library`).
- **Guide des scripts personnalisés** : Section dédiée dans la documentation de déploiement pour exécuter des scripts de maintenance ou de backup personnalisés via `docker exec`.

### Corrigé
- **Favicons transparents pour onglets Chrome** : Suppression du fond sombre sur `favicon.svg`, `favicon.ico` et les PNGs multi-tailles pour un affichage net et contrasté quel que soit le thème du navigateur.
- **Sécurité du démon webhook d'automatisation** : Autorisation explicite des bots CI vérifiés (`github-actions[bot]`, `dependabot[bot]`) pour permettre l'auto-réparation automatique des dépendances tout en conservant le verrouillage strict HMAC et dépôts.
- **Scanners de secrets & CLI** : Renommage de la variable d'environnement de réinitialisation de mot de passe en `TRACKARR_ADMIN_PASSWORD` pour éliminer les faux positifs GitGuardian.
- **Nettoyage Plextracker** : Suppression de toutes les mentions résiduelles dans les fichiers de configuration, les modèles, les services et la documentation technique.

## [v1.0.1] — 2026-08-23

### Corrigé
- **Icônes PWA Android & Favicon Desktop** : Ajout du fichier `favicon.ico` multi-résolutions et paramètres de cache-busting dans `index.html` pour Chrome Desktop.
- **Support Maskable Icon Android** : Refonte de `icon-maskable.png` avec fond plein sans transparence et centrage dans la zone de sécurité (safe zone 75%) pour garantir la génération et l'affichage de l'icône sous Android WebAPK.

## [v1.0.0] — 2026-08-23

### Ajouté
- **Rebranding officiel Trackarr** : Transition open-source complète du projet avec nouveau nom, identité visuelle et typographique.
- **Logo officiel Monogramme "TR"** : Monogramme géométrique avec lettres distinctes resserrées et anneau orbital de progression 60% plein / 40% pointillés.
- **Sélecteur de 4 thèmes in-app** : *Cyber Cyan*, *Sunset Coral*, *Emerald Teal*, et *Vault Amber* sélectionnables en temps réel dans `/admin/settings`.
- **Publication Docker Multi-Arch (GHCR)** : Workflows GitHub Actions pour compiler et publier automatiquement les images `linux/amd64` et `linux/arm64` sur GitHub Container Registry (`ghcr.io/soviann/trackarr`).
- **Support dynamique `PUID` / `PGID`** : Compatibilité totale avec les environnements Synology, Unraid, TrueNAS, Docker Compose sans conflit de permissions.
- **Commande et package Version** : CLI `trackarr version` et injection de version au build (`-ldflags`) exposée sur `/api/health`.
- **Gouvernance & Templates Open Source** : Licence MIT, `SECURITY.md`, `CODE_OF_CONDUCT.md`, templates d'issues et de pull requests GitHub.
- **Documentation complète en anglais** : Nouveau `README.md` vitrine, `CONTRIBUTING.md`, guides utilisateur et développeur précisant la conception PWA Android-first et l'architecture Go ultra-légère (~30 Mo RAM).

### Modifié
- Renommage du module Go : `github.com/Soviann/plextracker` ➔ `github.com/Soviann/trackarr`.
- Détection et rétrocompatibilité automatique de la base de données (`plextracker.db` conservé sans migration manuelle si existant, `trackarr.db` par défaut pour les nouvelles installations).

### Corrigé
- Nettoyage automatique des saisons et épisodes résiduels lors de la conversion d'une série en film, et réinitialisation de l'affiche pour forcer le rafraîchissement des métadonnées du film.
- Réinitialisation de l'affiche lors du rematch manuel pour télécharger l'affiche du nouveau titre associé.

## [v0.46.0] — 2026-08-23

### Ajouté
- Envoi direct vers Radarr et Sonarr via un tiroir coulissant (Drawer / `ArrPushSheet`) depuis la fiche d'un titre et le menu d'actions, avec sélection du dossier racine et du profil de qualité.

### Supprimé
- Suppression de la file d'attente globale Radarr / Sonarr (`Arr Queue`) et de sa page d'administration au profit de l'envoi direct synchrone.

## [v0.45.0] — 2026-08-22

### Ajouté
- Workflow GitHub Actions hebdomadaire (`weekly-docs-audit.yml`) vérifiant l'activité récente et déléguant l'audit de la documentation à Antigravity.
- Activation de la suppression automatique des branches après fusion (`delete_branch_on_merge` et `--delete-branch`).

## [v0.44.3] — 2026-08-22

### Corrigé
- Préservation des métadonnées, du statut de file d'attente Arr et de l'état de visionnage lors de la fusion de titres (`TitleWriter.Merge`).
- Harmonisation complète et audit de l'écosystème d'instructions LLM, des agents et des skills (gestion du changelog, plans sous `docs/plans/`, Chrome DevTools).

## [v0.44.2] — 2026-08-22

### Corrigé
- Correction du traitement des résolutions d'identifiants externes et fiabilisation du pipeline de matching.

## [v0.44.1] — 2026-08-15

### Amélioré
- Optimisation des requêtes de statistiques et affinage de l'interface mobile PWA.

## [v0.44.0] — 2026-08-01

### Ajouté
- Support multi-parts pour les saisons AniList et enrichissement des informations de diffusion.
