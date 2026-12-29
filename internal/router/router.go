package router

import (
	"context"
	"database/sql"
	"embed"
	"os"
	"sync"
	"time"

	"github.com/Soviann/trackarr/internal/cache"
	"github.com/Soviann/trackarr/internal/config"
	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/handler"
	"github.com/Soviann/trackarr/internal/handler/httputil"
	mw "github.com/Soviann/trackarr/internal/middleware"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/service/matching"
	"github.com/Soviann/trackarr/internal/service/notifications"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

func New(ctx context.Context, cfg *config.Config, writeDB, readDB *sql.DB, distFS embed.FS, bgSvc *service.BackgroundService, pipeline *matching.Pipeline, shutdownWG *sync.WaitGroup) *chi.Mux {
	return NewWithNotifier(ctx, cfg, writeDB, readDB, distFS, bgSvc, pipeline, shutdownWG, nil, nil)
}

func NewWithNotifier(ctx context.Context, cfg *config.Config, writeDB, readDB *sql.DB, distFS embed.FS, bgSvc *service.BackgroundService, pipeline *matching.Pipeline, shutdownWG *sync.WaitGroup, sharedPush *service.PushService, sharedDispatcher *notifications.Dispatcher) *chi.Mux {
	return NewWithDeps(ctx, cfg, writeDB, readDB, distFS, bgSvc, pipeline, shutdownWG, sharedPush, sharedDispatcher, nil, nil)
}

func NewWithDeps(ctx context.Context, cfg *config.Config, writeDB, readDB *sql.DB, distFS embed.FS, bgSvc *service.BackgroundService, pipeline *matching.Pipeline, shutdownWG *sync.WaitGroup, sharedPush *service.PushService, sharedDispatcher *notifications.Dispatcher, scheduler *service.Scheduler, eventBroker *service.EventBroker, apiLimiter ...*service.APILimiter) *chi.Mux {
	r := chi.NewRouter()

	// Capture raw socket peer IP before RealIP overwrites RemoteAddr from X-Forwarded-For / X-Real-IP.
	r.Use(mw.CaptureRawRemoteIP)
	r.Use(middleware.RealIP) //nolint:staticcheck // Chi deprecated RealIP in v5.3
	r.Use(mw.RedactingLogger("/api/webhook/jellyfin/", "/api/webhook/plex/", "/api/webhook/arr/"))
	r.Use(middleware.Recoverer)
	r.Use(middleware.Compress(5))
	r.Use(mw.SecurityHeaders)

	// Repositories (writes)
	titleRepo := repository.NewTitleRepository(writeDB)
	seasonRepo := repository.NewSeasonRepository(writeDB)
	episodeRepo := repository.NewEpisodeRepository(writeDB)
	eventRepo := repository.NewWatchEventRepository(writeDB)
	settingRepo := repository.NewSettingRepository(writeDB)
	taskRepo := repository.NewTaskRepository(writeDB)

	// Repositories (reads — use readDB so list queries don't block on background writes)
	titleReadRepo := repository.NewTitleRepository(readDB)
	settingReadRepo := repository.NewSettingRepository(readDB)
	apiKeyReadRepo := repository.NewAPIKeyRepository(readDB)

	// Services
	realPushSvc := sharedPush
	var webPushBackend notifications.WebPushBackend
	if realPushSvc != nil {
		webPushBackend = realPushSvc
	} else {
		vapidPub, vapidPriv, vapidSub, _ := service.EnsureVAPIDKeys(ctx, writeDB, settingRepo, cfg.VAPIDPublicKey, cfg.VAPIDPrivateKey, cfg.VAPIDSubject)
		if vapidPub != "" && vapidPriv != "" {
			realPushSvc = service.NewPushService(writeDB, settingRepo, vapidPub, vapidPriv, vapidSub)
			webPushBackend = realPushSvc
		} else {
			webPushBackend = service.NewNoopNotifier()
		}
	}

	if eventBroker == nil {
		eventBroker = service.NewEventBroker()
	}
	if bgSvc != nil {
		bgSvc.SetEventBroker(eventBroker)
	}

	notifDispatcher := sharedDispatcher
	if notifDispatcher == nil {
		notifDispatcher = notifications.NewDispatcher(
			settingReadRepo,
			webPushBackend,
			notifications.WithLogDB(writeDB),
			notifications.WithEventPublisher(eventBroker.Publish),
		)
		if bgSvc != nil {
			bgSvc.SetPushNotifier(notifDispatcher)
		}
	}
	var pushSvc service.PushNotifier = notifDispatcher

	// Backfill service (optional — requires TMDB for full backfill)
	var tmdbClient *matching.TMDBClient
	if pipeline != nil {
		tmdbClient = pipeline.TMDB()
	}
	backfillSvc := service.NewBackfillService(writeDB, tmdbClient)

	titleSvc := service.NewTitleService(writeDB, titleRepo, taskRepo, pipeline)
	libSvc := service.NewLibraryService(writeDB, titleRepo, seasonRepo, episodeRepo, eventRepo, settingRepo, pushSvc, backfillSvc, pipeline)
	libSvc.SetEventBroker(eventBroker)

	playbackHub := service.NewPlaybackHubService()
	playbackHub.SetEventBroker(eventBroker)
	playbackHandler := handler.NewPlaybackHandler(playbackHub)
	eventStreamHandler := handler.NewEventStreamHandler(ctx, eventBroker)

	jellyfinSvc := service.NewJellyfinService(writeDB, pipeline, titleSvc, libSvc, playbackHub)
	plexSvc := service.NewPlexService(writeDB, pipeline, titleSvc, libSvc, playbackHub)

	// Stats repository (read-only)
	statsRepo := repository.NewStatsRepository(readDB)
	activityRepo := repository.NewActivityRepository(readDB)
	historyRepo := repository.NewHistoryRepository(readDB)
	matchEventRepo := repository.NewMatchEventRepository(readDB)

	// Genre & People repositories (read-only)
	genreReadRepo := repository.NewGenreRepository(readDB)
	peopleReadRepo := repository.NewPeopleRepository(readDB)

	// Handlers
	titles := handler.NewTitleHandler(ctx, writeDB, titleRepo, titleReadRepo, seasonRepo, episodeRepo, eventRepo, taskRepo, pipeline, titleSvc, bgSvc)
	titles.SetShutdownWG(shutdownWG)
	titles.SetPlaybackHub(playbackHub)
	library := handler.NewLibraryHandler(titleReadRepo)

	// TMDB search handler (optional — requires TMDB key)
	tmdbSearch := handler.NewTMDBHandler(tmdbClient)
	var anilistClient *matching.AniListClient
	if pipeline != nil {
		anilistClient = pipeline.AniList()
	}
	if anilistClient == nil {
		anilistClient = matching.NewAniListClient()
	}
	anilistSearch := handler.NewAniListSearchHandler(anilistClient)
	episodes := handler.NewEpisodeHandler(writeDB, libSvc, titleReadRepo)
	episodes.SetPlaybackHub(playbackHub)
	backupSvc := service.NewBackupService(writeDB, titleRepo, seasonRepo, episodeRepo, eventRepo, taskRepo)
	admin := handler.NewAdminHandler(ctx, writeDB, taskRepo, titleRepo, settingRepo, bgSvc, backupSvc)
	admin.SetShutdownWG(shutdownWG)
	admin.SetNotificationDispatcher(notifDispatcher)
	arrSvc := service.NewArrService(cfg, settingRepo, titleRepo, writeDB)
	titleSvc.SetArrService(arrSvc)
	arr := handler.NewArrHandler(arrSvc, titleRepo, writeDB)
	prowlarrSvc := service.NewProwlarrService(cfg, settingRepo, titleReadRepo, tmdbClient)
	releasesHandler := handler.NewReleasesHandler(writeDB, prowlarrSvc, titleRepo, taskRepo)
	covers := handler.NewCoverHandler(cfg.DataDir)
	arrWebhookSvc := service.NewArrWebhookService(writeDB, titleRepo, settingRepo, pushSvc)
	arrWebhookSvc.SetEventBroker(eventBroker)
	webhooks := handler.NewWebhookHandler(jellyfinSvc, plexSvc, arrWebhookSvc, cfg.JellyfinWebhookSecret, cfg.PlexWebhookSecret, cfg.ArrWebhookSecret, cfg.WebhookSecret)
	push := handler.NewPushHandler(pushSvc)
	notificationsHandler := handler.NewNotificationHandler(writeDB, readDB, eventBroker)
	anilistAuth := handler.NewAniListAuthHandler(writeDB, settingRepo, cfg.AniListClientID)
	anilistSyncSvc := service.NewAniListSyncService(writeDB, readDB, anilistClient, notifDispatcher, nil)
	adminAniList := handler.NewAdminAniListHandler(anilistSyncSvc)
	tvdbReady := pipeline != nil && pipeline.TVDB() != nil
	settings := handler.NewSettingsHandler(settingRepo, eventRepo, tvdbReady, cfg.JellyfinWebhookSecret != "" || cfg.PlexWebhookSecret != "" || cfg.WebhookSecret != "", prowlarrSvc)
	wrappedRepo := repository.NewWrappedRepository(writeDB)
	stats := handler.NewStatsHandler(writeDB, statsRepo, wrappedRepo, pipeline)
	genres := handler.NewGenreHandler(genreReadRepo)
	people := handler.NewPeopleHandler(peopleReadRepo)
	var discoverLimiter matching.RateLimiter
	if len(apiLimiter) > 0 && apiLimiter[0] != nil {
		discoverLimiter = apiLimiter[0]
		if pipeline != nil && pipeline.RateLimiter() == nil {
			pipeline.SetRateLimiter(apiLimiter[0])
		}
	}
	defaultLang := ""
	if cfg != nil {
		defaultLang = cfg.MetadataLanguage
	}
	personRadar := handler.NewPersonHandler(titleReadRepo, settingReadRepo, pipeline, defaultLang)
	discover := handler.NewDiscoverHandler(titleReadRepo, settingReadRepo, pipeline, discoverLimiter, defaultLang)
	activity := handler.NewActivityHandler(activityRepo)
	history := handler.NewHistoryHandler(historyRepo, libSvc)
	matchEvents := handler.NewMatchEventHandler(matchEventRepo)
	seasonAuditSvc := service.NewSeasonAuditService(writeDB, titleRepo, repository.NewSeasonAuditRepository(readDB), pipeline, titleSvc)
	seasonAudit := handler.NewSeasonAuditHandler(seasonAuditSvc)
	clientErrors := &handler.ClientErrorHandler{}

	calendarSvc := service.NewCalendarService(writeDB, titleReadRepo, settingRepo)
	calendarHandler := handler.NewCalendarHandler(calendarSvc)

	// In-memory read cache with tag-based invalidation
	readCache := cache.New(cache.DefaultMaxEntries, cache.DefaultTTL)
	database.SetInvalidator(readCache)
	admin.SetDiagnosticsDeps(cfg.DataDir, readCache, scheduler, clientErrors)
	titles.SetCache(readCache)
	library.SetCache(readCache)
	stats.SetCache(readCache)
	calendarHandler.SetCache(readCache)
	genres.SetCache(readCache)
	people.SetCache(readCache)
	personRadar.SetCache(readCache)
	discover.SetCache(readCache)

	reloader := service.NewDynamicConfigReloader(
		cfg, writeDB, settingRepo, pipeline, bgSvc, nil, nil, realPushSvc,
		func(jellyfin, plex, arr, fallback string) {
			webhooks.SetSecrets(jellyfin, plex, arr, fallback)
		},
	)
	adminSettings := handler.NewAdminSettingsHandler(writeDB, settingRepo, reloader)

	apiKeySvc := service.NewAPIKeyService(writeDB, apiKeyReadRepo)
	adminAPIKeys := handler.NewAdminAPIKeyHandler(apiKeySvc)

	shareReadRepo := repository.NewShareRepository(readDB)
	shareSvc := service.NewShareService(writeDB, shareReadRepo, titleReadRepo)
	shareHandler := handler.NewShareHandler(shareSvc)

	// API routes
	r.Route("/api", func(r chi.Router) {
		r.Get("/health", handler.Health)

		// Auth (unauthenticated, rate-limited)
		authRateLimit := mw.RateLimit(ctx, 10, time.Minute)
		initialTokenVer, _ := settingReadRepo.Get(repository.SettingKeyAuthTokenVersion)
		tokenVerStore := mw.NewTokenVersionStore(initialTokenVer)
		webauthnReadRepo := repository.NewWebAuthnRepository(readDB)

		proxyCfg := mw.TrustedProxyConfig{
			Header:        cfg.TrustedProxyHeader,
			CIDRs:         cfg.TrustedProxyCIDRs,
			AllowedEmails: cfg.TrustedProxyAllowedEmails,
			TokenVersion:  tokenVerStore,
		}
		auth := handler.NewAuthHandler(writeDB, settingRepo, cfg.JWTSecret, cfg.GoogleAllowedEmail, cfg.GoogleClientID, cfg.CookieSecure).
			WithTrustedProxy(cfg.TrustedProxyHeader != "", cfg.TrustedProxyLogoutURL)
		auth.SetTokenVersionStore(tokenVerStore)
		auth.SetWebAuthnRepository(webauthnReadRepo)
		passkeys := handler.NewPasskeyHandler(auth, writeDB, webauthnReadRepo, settingReadRepo, os.Getenv("PUBLIC_URL"))
		jwtSecret := auth.JWTSecret()

		r.Get("/config", httputil.WrapHandler(auth.PublicConfig))
		r.With(authRateLimit).Post("/auth/setup", httputil.WrapHandler(auth.Setup))
		r.With(authRateLimit).Post("/auth/login", httputil.WrapHandler(auth.Login))
		r.With(authRateLimit).Post("/auth/google", httputil.WrapHandler(auth.GoogleCallback))
		r.With(authRateLimit).Post("/auth/recover", httputil.WrapHandler(auth.Recover))
		r.With(authRateLimit).Post("/auth/passkey/login/begin", httputil.WrapHandler(passkeys.LoginBegin))
		r.With(authRateLimit).Post("/auth/passkey/login/finish", httputil.WrapHandler(passkeys.LoginFinish))
		r.Post("/auth/logout", httputil.WrapHandler(auth.Logout))

		// Media server webhooks (secured by secret token in URL, rate-limited)
		webhookRateLimit := mw.RateLimit(ctx, 60, time.Minute)
		r.With(webhookRateLimit).Post("/webhook/jellyfin/{secret}", httputil.WrapHandler(webhooks.HandleJellyfin))
		r.With(webhookRateLimit).Post("/webhook/plex/{secret}", httputil.WrapHandler(webhooks.HandlePlex))
		r.With(webhookRateLimit).Post("/webhook/arr/{secret}", httputil.WrapHandler(webhooks.HandleArr))

		// Calendar iCal feed (unauthenticated, secured by secret token query parameter, rate-limited)
		calendarRateLimit := mw.RateLimit(ctx, 60, time.Minute)
		r.With(calendarRateLimit).Get("/calendar.ics", httputil.WrapHandler(calendarHandler.ServeICS))

		// Covers (unauthenticated for caching)
		r.Get("/covers/{filename}", covers.Serve)

		// Public single-title share endpoint (unauthenticated, rate-limited)
		shareRateLimit := mw.RateLimit(ctx, 60, time.Minute)
		r.With(shareRateLimit).Get("/share/{token}", httputil.WrapHandler(shareHandler.GetPublicShare))

		// Interactive Admin Session Routes (browser cookie token or trusted proxy)
		r.Group(func(r chi.Router) {
			r.Use(mw.JWTAuth(jwtSecret, proxyCfg))

			r.Get("/events", eventStreamHandler.ServeSSE)

			r.Get("/calendar/token", httputil.WrapHandler(calendarHandler.GetToken))
			r.Post("/calendar/token/regenerate", httputil.WrapHandler(calendarHandler.RegenerateToken))

			r.Post("/auth/change-password", httputil.WrapHandler(auth.ChangePassword))
			r.Post("/auth/recovery-key/regenerate", httputil.WrapHandler(auth.RegenerateRecoveryKey))
			r.Post("/auth/sessions/revoke-all", httputil.WrapHandler(auth.RevokeAllSessions))
			r.Get("/auth/passkeys", httputil.WrapHandler(passkeys.List))
			r.Post("/auth/passkey/register/begin", httputil.WrapHandler(passkeys.RegisterBegin))
			r.Post("/auth/passkey/register/finish", httputil.WrapHandler(passkeys.RegisterFinish))
			r.Delete("/auth/passkeys/{id}", httputil.WrapHandler(passkeys.Delete))
			r.Get("/admin/auth-settings", httputil.WrapHandler(auth.GetAuthSettings))
			r.Put("/admin/auth-settings", httputil.WrapHandler(auth.UpdateAuthSettings))

			// API Keys Management
			r.Get("/admin/api-keys", httputil.WrapHandler(adminAPIKeys.List))
			r.Post("/admin/api-keys", httputil.WrapHandler(adminAPIKeys.Create))
			r.Post("/admin/api-keys/{id}/revoke", httputil.WrapHandler(adminAPIKeys.Revoke))
			r.Delete("/admin/api-keys/{id}", httputil.WrapHandler(adminAPIKeys.Delete))

			r.Post("/push/subscribe", httputil.WrapHandler(push.Subscribe))
			r.Delete("/push/subscribe", httputil.WrapHandler(push.Unsubscribe))

			// Register static /read-all before /{id}/read so chi routes it correctly.
			r.Get("/notifications", httputil.WrapHandler(notificationsHandler.List))
			r.Post("/notifications/read-all", httputil.WrapHandler(notificationsHandler.MarkAllRead))
			r.Post("/notifications/{id}/read", httputil.WrapHandler(notificationsHandler.MarkRead))

			r.Get("/anilist/auth", httputil.WrapHandler(anilistAuth.Authorize))
			r.Post("/anilist/token", httputil.WrapHandler(anilistAuth.SaveToken))
			r.Delete("/anilist/token", httputil.WrapHandler(anilistAuth.Disconnect))

			r.Get("/admin/counts", httputil.WrapHandler(admin.Counts))
			r.Get("/admin/tasks", httputil.WrapHandler(admin.ListTasks))
			r.Post("/admin/tasks/{id}/retry", httputil.WrapHandler(admin.RetryTask))
			r.Delete("/admin/tasks/{id}", httputil.WrapHandler(admin.DeleteTask))
			r.Post("/admin/tasks/batch-delete", httputil.WrapHandler(admin.DeleteTasksBatch))
			r.Post("/admin/tasks/batch-retry", httputil.WrapHandler(admin.RetryTasksBatch))
			r.Get("/admin/notifications", httputil.WrapHandler(admin.GetNotificationPrefs))
			r.Put("/admin/notifications", httputil.WrapHandler(admin.UpdateNotificationPrefs))
			r.Post("/admin/notifications/test", httputil.WrapHandler(admin.TestNotificationChannel))
			r.Get("/admin/arr", httputil.WrapHandler(admin.GetArrSettings))
			r.Put("/admin/arr", httputil.WrapHandler(admin.UpdateArrSettings))
			r.Post("/admin/arr/reconcile", httputil.WrapHandler(arr.ReconcileLibrary))
			r.Get("/admin/system-settings", httputil.WrapHandler(adminSettings.GetSystemSettings))
			r.Put("/admin/system-settings", httputil.WrapHandler(adminSettings.UpdateSystemSettings))
			r.Post("/admin/system-settings/test/tmdb", httputil.WrapHandler(adminSettings.TestTMDB))
			r.Post("/admin/system-settings/test/tvdb", httputil.WrapHandler(adminSettings.TestTVDB))
			r.Post("/admin/system-settings/test/gemini", httputil.WrapHandler(adminSettings.TestGemini))
			r.Post("/admin/system-settings/test/ai", httputil.WrapHandler(adminSettings.TestAI))
			r.Post("/admin/system-settings/test/jellyfin", httputil.WrapHandler(adminSettings.TestJellyfin))
			r.Post("/admin/system-settings/test/{app}", httputil.WrapHandler(adminSettings.TestArr))
			r.Post("/admin/jellyfin/sync-ratings", httputil.WrapHandler(adminSettings.SyncJellyfinRatings))
			r.Post("/admin/jellyfin/sync-movies", httputil.WrapHandler(adminSettings.SyncJellyfinMovies))
			r.Post("/admin/jellyfin/sync-unwatched", httputil.WrapHandler(adminSettings.SyncJellyfinUnwatched))
			r.Post("/admin/jellyfin/catchup-watched", httputil.WrapHandler(adminSettings.CatchupJellyfinWatched))
			r.Get("/admin/jellyfin/exclusions", httputil.WrapHandler(adminSettings.ListJellyfinExclusions))
			r.Delete("/admin/jellyfin/exclusions/{id}", httputil.WrapHandler(adminSettings.DeleteJellyfinExclusion))
			r.Get("/admin/anilist/coverage", httputil.WrapHandler(adminAniList.Coverage))
			r.Post("/admin/anilist/push-all", httputil.WrapHandler(adminAniList.PushAll))
			r.Post("/admin/anilist/sync-inbound", httputil.WrapHandler(adminAniList.SyncInbound))
			r.Post("/admin/system-settings/vapid/generate", httputil.WrapHandler(adminSettings.GenerateVAPIDKeys))
			r.Post("/admin/refresh-all", httputil.WrapHandler(admin.RefreshAll))
			r.Get("/admin/refresh-all/status", httputil.WrapHandler(admin.GetRefreshAllStatus))
			r.Post("/admin/refresh-all/cancel", httputil.WrapHandler(admin.CancelRefreshAll))
			r.Get("/admin/export/json", httputil.WrapHandler(admin.ExportJSON))
			r.Get("/admin/export/sqlite", httputil.WrapHandler(admin.ExportSQLite))
			r.Get("/admin/export/csv", httputil.WrapHandler(admin.ExportCSV))
			r.Get("/admin/export/trakt", httputil.WrapHandler(admin.ExportTrakt))
			r.Post("/admin/import", httputil.WrapHandler(admin.ImportBackup))
			r.Get("/admin/backups", httputil.WrapHandler(admin.ListAutomatedBackups))
			r.Post("/admin/backups/run", httputil.WrapHandler(admin.RunAutomatedBackup))
			r.Get("/admin/backups/{filename}", httputil.WrapHandler(admin.DownloadAutomatedBackup))
			r.Delete("/admin/backups/{filename}", httputil.WrapHandler(admin.DeleteAutomatedBackup))
			r.Post("/admin/backups/{filename}/restore", httputil.WrapHandler(admin.RestoreAutomatedBackup))
			r.Get("/admin/season-audit", httputil.WrapHandler(seasonAudit.List))
			r.Post("/admin/season-audit/accept", httputil.WrapHandler(seasonAudit.Accept))
			r.Post("/admin/season-audit/dismiss", httputil.WrapHandler(seasonAudit.Dismiss))
			r.Get("/admin/diagnostics", httputil.WrapHandler(admin.Diagnostics))
			r.Post("/admin/scheduler/{job}/run", httputil.WrapHandler(admin.RunSchedulerJob))
			r.Get("/admin/shares", httputil.WrapHandler(shareHandler.ListAdminShares))
			r.Delete("/admin/shares/{id}", httputil.WrapHandler(shareHandler.RevokeAdminShare))

			clientErrorsRateLimit := mw.RateLimit(ctx, 30, time.Minute)
			r.With(clientErrorsRateLimit).Post("/client-errors", httputil.WrapHandler(clientErrors.Handle))
		})

		// Automation & Library Group (API Key with Granular Scopes, trusted proxy, or cookie session)
		r.Group(func(r chi.Router) {
			r.Use(mw.UnifiedAuth(jwtSecret, apiKeySvc, proxyCfg))

			seasonExternal := handler.NewSeasonExternalHandler(writeDB)
			seasonExternal.SetReadDB(readDB)
			seasonExternal.SetAniListClient(anilistClient)

			// Library Read
			r.Group(func(r chi.Router) {
				r.Use(mw.RequireScope(model.ScopeLibraryRead))

				r.Get("/playback/active", httputil.WrapHandler(playbackHandler.GetActivePlayback))
				r.Get("/calendar/events", httputil.WrapHandler(calendarHandler.GetEvents))

				// Static sub-routes must come BEFORE /{id} to avoid chi matching them as ID params
				r.Get("/titles", httputil.WrapHandler(titles.List))
				r.Get("/titles/review-count", httputil.WrapHandler(titles.ReviewCount))
				r.Get("/titles/resolve", httputil.WrapHandler(titles.Resolve))
				r.Get("/titles/continue-watching", httputil.WrapHandler(library.ContinueWatching))
				r.Get("/titles/upcoming", httputil.WrapHandler(library.Upcoming))
				r.Get("/titles/{id}", httputil.WrapHandler(titles.GetByID))
				r.Get("/titles/{id}/recommendations", httputil.WrapHandler(discover.GetRecommendations))
				r.Get("/titles/{id}/history", httputil.WrapHandler(history.Get))
				r.Get("/titles/{id}/share", httputil.WrapHandler(shareHandler.GetTitleShare))

				spanPreviewRateLimit := mw.RateLimit(ctx, 30, time.Minute)
				r.With(spanPreviewRateLimit).Get("/titles/{titleID}/seasons/{seasonID}/anilist/span-preview", httputil.WrapHandler(seasonExternal.SpanPreview))

				r.Get("/tmdb/search", httputil.WrapHandler(tmdbSearch.Search))
				r.Get("/discover/trending", httputil.WrapHandler(discover.GetTrending))
				r.Get("/anilist/search", httputil.WrapHandler(anilistSearch.Search))
				r.Get("/releases", httputil.WrapHandler(releasesHandler.List))

				r.Get("/stats", httputil.WrapHandler(stats.Get))
				r.Get("/stats/wrapped", httputil.WrapHandler(stats.GetWrapped))
				r.Get("/stats/wrapped/archives", httputil.WrapHandler(stats.GetWrappedArchives))
				r.Get("/stats/activity", httputil.WrapHandler(activity.List))
				r.Get("/match-events", httputil.WrapHandler(matchEvents.List))
				r.Get("/genres", httputil.WrapHandler(genres.List))
				r.Get("/people", httputil.WrapHandler(people.Search))
				r.Get("/person/{name}", httputil.WrapHandler(personRadar.GetRadar))
				r.Get("/countries", httputil.WrapHandler(titles.Countries))
				r.Get("/settings", httputil.WrapHandler(settings.Get))
			})

			// Library Write
			r.Group(func(r chi.Router) {
				r.Use(mw.RequireScope(model.ScopeLibraryWrite))

				r.Post("/titles", httputil.WrapHandler(titles.Create))
				r.Post("/titles/batch", httputil.WrapHandler(titles.BatchCreate))
				r.Post("/titles/batch-status", httputil.WrapHandler(titles.BatchStatus))
				r.Patch("/titles/{id}", httputil.WrapHandler(titles.Update))
				r.Post("/titles/{id}/rematch", httputil.WrapHandler(titles.Rematch))
				r.Put("/titles/{id}/external-ids", httputil.WrapHandler(titles.SetExternalIDs))
				r.Post("/titles/{id}/merge", httputil.WrapHandler(titles.Merge))
				r.Post("/titles/{id}/refresh", httputil.WrapHandler(titles.RefreshOne))
				r.Post("/titles/{id}/share", httputil.WrapHandler(shareHandler.CreateTitleShare))
				r.Delete("/titles/{id}/share", httputil.WrapHandler(shareHandler.RevokeTitleShare))
				r.Post("/titles/{id}/rewatch", httputil.WrapHandler(history.Rewatch))
				r.Post("/titles/{id}/history/restore", httputil.WrapHandler(history.RestoreEvent))
				r.Patch("/titles/{id}/history/{eventID}", httputil.WrapHandler(history.UpdateEvent))
				r.Delete("/titles/{id}/history/{eventID}", httputil.WrapHandler(history.DeleteEvent))
				r.Post("/releases/add", httputil.WrapHandler(releasesHandler.Add))

				r.Patch("/titles/{titleID}/episodes/{episodeID}", httputil.WrapHandler(episodes.ToggleWatched))
				r.Post("/titles/{titleID}/episodes/batch-watch", httputil.WrapHandler(episodes.BatchMarkWatched))

				r.Post("/titles/{titleID}/seasons/attach-anilist", httputil.WrapHandler(seasonExternal.AttachAniListToSeasonNumber))
				r.Post("/titles/{titleID}/seasons/{seasonID}/anilist", httputil.WrapHandler(seasonExternal.AddAniListID))
				r.Delete("/titles/{titleID}/seasons/{seasonID}/anilist/{externalID}", httputil.WrapHandler(seasonExternal.RemoveAniListID))
				r.Put("/titles/{titleID}/seasons/{seasonID}/anilist/order", httputil.WrapHandler(seasonExternal.ReorderAniList))

				r.Post("/stats/wrapped/generate", httputil.WrapHandler(stats.RegenerateWrapped))
			})

			// Library Delete
			r.Group(func(r chi.Router) {
				r.Use(mw.RequireScope(model.ScopeLibraryDelete))

				r.Delete("/titles/{id}", httputil.WrapHandler(titles.Delete))
				r.Post("/titles/{id}/ignore", httputil.WrapHandler(titles.Ignore))
				r.Post("/titles/batch-delete", httputil.WrapHandler(titles.BatchDelete))
			})

			// Arr API
			r.Route("/arr", func(r chi.Router) {
				r.With(mw.RequireScope(model.ScopeArrRead)).Get("/{app}/rootfolder", httputil.WrapHandler(arr.ProxyRootFolder))
				r.With(mw.RequireScope(model.ScopeArrRead)).Get("/{app}/qualityprofile", httputil.WrapHandler(arr.ProxyQualityProfile))
				r.With(mw.RequireScope(model.ScopeArrRead)).Get("/activity", httputil.WrapHandler(arr.GetActivity))
				r.With(mw.RequireScope(model.ScopeArrRead)).Get("/title/{id}", httputil.WrapHandler(arr.GetTitleArr))
				r.With(mw.RequireScope(model.ScopeArrWrite)).Put("/title/{id}", httputil.WrapHandler(arr.UpdateTitleArr))
				r.With(mw.RequireScope(model.ScopeArrWrite)).Delete("/title/{id}", httputil.WrapHandler(arr.DeleteTitleArr))
				r.With(mw.RequireScope(model.ScopeArrWrite)).Put("/title/{id}/seasons/{seasonNumber}", httputil.WrapHandler(arr.UpdateSeasonMonitoring))
				r.With(mw.RequireScope(model.ScopeArrWrite)).Post("/title/{id}/search", httputil.WrapHandler(arr.SearchTitleArr))
				r.With(mw.RequireScope(model.ScopeArrWrite)).Post("/push/{id}", httputil.WrapHandler(arr.PushToArr))
				r.With(mw.RequireScope(model.ScopeArrWrite)).Post("/queue/{id}/push", httputil.WrapHandler(arr.PushToArr))
				r.With(mw.RequireScope(model.ScopeArrWrite)).Delete("/queue/{app}/{queueID}", httputil.WrapHandler(arr.RemoveQueueItem))
			})
		})
	})

	// Top-level cover route to support legacy /covers/{filename} URLs without /api prefix
	r.Get("/covers/{filename}", covers.Serve)

	// SPA catch-all
	r.Handle("/*", handler.SPAHandlerWithShare(distFS, shareSvc))

	return r
}
