import { useState, useEffect } from 'preact/hooks'
import { route } from 'preact-router'
import { useApi } from '../hooks/useApi'
import type { TrackarrSSEDetail } from '../hooks/useEventStream'
import { apiFetch } from '../api'
import { routeTo } from '../routes'
import { useTranslation, getLocaleTag } from '../i18n'
import { ConfirmationDrawer } from '../components/ConfirmationDrawer'
import type { RefreshAllProgress, Settings, ArrActivityResponse, DiagnosticsResponse, TitleShareWithTitle, AutomatedBackupsResponse } from '../types'
import s from './Admin.module.css'

interface AdminCounts {
  pending_validations: number
  dead_tasks: number
  anilist_token_invalid?: boolean
}

interface AuthSettings {
  auth_mode: 'google' | 'password' | 'hybrid'
  has_password: boolean
  has_google: boolean
  proxy_auth_enabled?: boolean
}

interface SystemSettings {
  app_version?: string
  tmdb_configured: boolean
  tvdb_configured: boolean
  gemini_configured: boolean
  anilist_configured: boolean
  radarr_configured: boolean
  sonarr_configured: boolean
  prowlarr_configured: boolean
  vapid_configured: boolean
  notif_ntfy_configured?: boolean
  notif_webhook_configured?: boolean
  notif_discord_configured?: boolean
  notif_gotify_configured?: boolean
  notif_telegram_configured?: boolean
}

export function Admin({ path: _path, sseConnected = false }: { path?: string; sseConnected?: boolean }) {
  const { t } = useTranslation()
  const { data: counts, mutate: mutateCounts } = useApi<AdminCounts>('/admin/counts')
  const { data: authSettings } = useApi<AuthSettings>('/admin/auth-settings')
  const { data: sysSettings } = useApi<SystemSettings>('/admin/system-settings')
  const { data: appSettings } = useApi<Settings>('/settings')
  const { data: arrActivity } = useApi<ArrActivityResponse>('/arr/activity')
  const { data: diagSummary } = useApi<DiagnosticsResponse>('/admin/diagnostics')
  const { data: activeShares } = useApi<TitleShareWithTitle[]>('/admin/shares')
  const { data: autoBackupsData } = useApi<AutomatedBackupsResponse>('/admin/backups')

  const diagnosticsWarnings =
    (arrActivity?.radarr?.configured && !arrActivity.radarr.reachable ? 1 : 0) +
    (arrActivity?.sonarr?.configured && !arrActivity.sonarr.reachable ? 1 : 0) +
    (arrActivity?.radarr?.health?.length ?? 0) +
    (arrActivity?.sonarr?.health?.length ?? 0) +
    (diagSummary?.scheduler?.filter(j => j.status === 'error').length ?? 0) +
    (diagSummary?.client_errors?.length ?? 0)

  const isMediaServerConfigured = Boolean(appSettings?.jellyfin_configured || appSettings?.plex_last_scrobble_at)

  const {
    data: refreshProgress,
    mutate: mutateRefreshProgress,
    setData: setRefreshProgress,
  } = useApi<RefreshAllProgress>('/admin/refresh-all/status')
  const [refreshing, setRefreshing] = useState(false)
  const [showRefreshModal, setShowRefreshModal] = useState(false)
  const [showRestartModal, setShowRestartModal] = useState(false)
  const [refreshSuccess, setRefreshSuccess] = useState(false)

  useEffect(() => {
    if (sseConnected || refreshProgress?.status !== 'running') return
    const timer = setInterval(() => {
      mutateRefreshProgress()
    }, 2000)
    return () => clearInterval(timer)
  }, [sseConnected, refreshProgress?.status, mutateRefreshProgress])

  useEffect(() => {
    const onSSE = (ev: Event) => {
      const detail = (ev as CustomEvent<TrackarrSSEDetail>).detail
      if (!detail) return
      if (detail.type === 'refresh.progress') {
        const data = detail.data
        if (
          data !== null &&
          typeof data === 'object' &&
          !Array.isArray(data) &&
          typeof (data as Record<string, unknown>).status === 'string'
        ) {
          setRefreshProgress(data as RefreshAllProgress)
        } else {
          mutateRefreshProgress()
        }
        return
      }
      if (detail.type === 'counts.changed') {
        mutateCounts()
      }
    }
    window.addEventListener('trackarr:sse', onSSE)
    return () => window.removeEventListener('trackarr:sse', onSSE)
  }, [setRefreshProgress, mutateRefreshProgress, mutateCounts])

  const handleStartRefresh = async (restart = false) => {
    setRefreshing(true)
    try {
      await apiFetch(`/admin/refresh-all${restart ? '?restart=true' : ''}`, { method: 'POST' })
      setRefreshSuccess(true)
      setTimeout(() => setRefreshSuccess(false), 4000)
      mutateRefreshProgress()
    } finally {
      setRefreshing(false)
      setShowRefreshModal(false)
      setShowRestartModal(false)
    }
  }

  const handleCancelRefresh = async () => {
    setRefreshing(true)
    try {
      await apiFetch('/admin/refresh-all/cancel', { method: 'POST' })
      mutateRefreshProgress()
    } finally {
      setRefreshing(false)
    }
  }

  // Auth mode badge label
  const authModeLabel = authSettings
    ? authSettings.proxy_auth_enabled
      ? t('admin.authModeProxy')
      : authSettings.auth_mode === 'hybrid'
        ? t('admin.authModeHybrid')
        : authSettings.auth_mode === 'google'
          ? t('admin.authModeGoogle')
          : t('admin.authModePassword')
    : t('admin.authModeSecured')

  // Arr stack status badge
  const arrStatusLabel = sysSettings
    ? sysSettings.radarr_configured || sysSettings.sonarr_configured
      ? t('admin.connected')
      : t('admin.notConfigured')
    : t('admin.configuration')

  const arrStatusClass = sysSettings && (sysSettings.radarr_configured || sysSettings.sonarr_configured)
    ? s.active
    : ''

  const anyNotifConfigured = Boolean(
    sysSettings?.vapid_configured ||
    sysSettings?.notif_ntfy_configured ||
    sysSettings?.notif_webhook_configured ||
    sysSettings?.notif_discord_configured ||
    sysSettings?.notif_gotify_configured ||
    sysSettings?.notif_telegram_configured
  )

  return (
    <div className={s.page}>
      {/* HEADER */}
      <div className={s.header}>
        <div className={s.headerLeft}>
          <h1 className={s.title}>{t('admin.dashboardTitle')}</h1>
        </div>
        {sysSettings?.app_version && (
          <span className={s.versionBadge}>{sysSettings.app_version}</span>
        )}
      </div>

      {/* SECTION 1: ACTIVITY & IMMEDIATE ACTIONS */}
      <div className={s.section}>
        <div className={s.sectionHeader}>
          <span className={s.sectionIcon}>
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5">
              <polygon points="12 2 15.09 8.26 22 9.27 17 14.14 18.18 21.02 12 17.77 5.82 21.02 7 14.14 2 9.27 8.91 8.26 12 2" />
            </svg>
          </span>
          <span className={s.sectionTitle}>{t('admin.activitySection')}</span>
        </div>

        <div className={s.cardGroup}>
          {/* Validations */}
          <button
            type="button"
            className={s.card}
            onClick={() => route(routeTo.adminValidate())}
            style={{ '--card-color': 'var(--accent)', '--badge-bg': 'var(--accent)', '--badge-color': 'var(--accent-fg)' } as Record<string, string>}
          >
            <div className={s.cardIconWrap}>
              <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <path d="M22 11.08V12a10 10 0 1 1-5.93-9.14" />
                <polyline points="22 4 12 14.01 9 11.01" />
              </svg>
            </div>
            <div className={s.cardContent}>
              <div className={s.cardTop}>
                <span className={s.cardLabel}>{t('admin.matchReview')}</span>
                {counts && counts.pending_validations > 0 && (
                  <span className={s.badgeCount}>{counts.pending_validations}</span>
                )}
              </div>
              <span className={s.cardDesc}>{t('admin.matchReviewDesc')}</span>
            </div>
            <svg className={s.cardArrow} width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <polyline points="9 18 15 12 9 6" />
            </svg>
          </button>

          {/* Tasks Queue & Errors */}
          <button
            type="button"
            className={s.card}
            onClick={() => route(routeTo.adminTasks())}
            style={{ '--card-color': 'var(--status-crit)', '--badge-bg': 'var(--status-crit)', '--badge-color': '#fff' } as Record<string, string>}
          >
            <div className={s.cardIconWrap}>
              <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <polyline points="22 12 18 12 15 21 9 3 6 12 2 12" />
              </svg>
            </div>
            <div className={s.cardContent}>
              <div className={s.cardTop}>
                <span className={s.cardLabel}>{t('admin.tasks')}</span>
                {counts && counts.dead_tasks > 0 && (
                  <span className={s.badgeCount}>{counts.dead_tasks}</span>
                )}
              </div>
              <span className={s.cardDesc}>{t('admin.tasksDesc')}</span>
            </div>
            <svg className={s.cardArrow} width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <polyline points="9 18 15 12 9 6" />
            </svg>
          </button>

          {/* Season Audit */}
          <button
            type="button"
            className={s.card}
            onClick={() => route(routeTo.adminSeasonAudit())}
            style={{ '--card-color': 'var(--brand-anilist)' } as Record<string, string>}
          >
            <div className={s.cardIconWrap}>
              <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <rect x="2" y="3" width="20" height="5" rx="2" />
                <rect x="2" y="10" width="20" height="5" rx="2" />
                <rect x="2" y="17" width="20" height="5" rx="2" />
              </svg>
            </div>
            <div className={s.cardContent}>
              <div className={s.cardTop}>
                <span className={s.cardLabel}>{t('admin.seasonAudit')}</span>
                <span className={`${s.badgeStatus} ${s.active}`}>{t('admin.upToDate')}</span>
              </div>
              <span className={s.cardDesc}>{t('admin.seasonAuditDesc')}</span>
            </div>
            <svg className={s.cardArrow} width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <polyline points="9 18 15 12 9 6" />
            </svg>
          </button>

          {/* Diagnostics Center */}
          <button
            type="button"
            className={s.card}
            onClick={() => route(routeTo.adminDiagnostics())}
            style={{
              '--card-color': diagnosticsWarnings > 0 ? 'var(--status-warn)' : 'var(--accent)',
              '--badge-bg': 'var(--status-warn)',
              '--badge-color': '#000',
            } as Record<string, string>}
          >
            <div className={s.cardIconWrap}>
              <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <path d="M12 20h9" />
                <path d="M16.5 3.5a2.121 2.121 0 0 1 3 3L7 19l-4 1 1-4L16.5 3.5z" />
              </svg>
            </div>
            <div className={s.cardContent}>
              <div className={s.cardTop}>
                <span className={s.cardLabel}>{t('admin.diagnostics')}</span>
                {diagnosticsWarnings > 0 ? (
                  <span className={s.badgeCount}>{diagnosticsWarnings}</span>
                ) : (
                  <span className={`${s.badgeStatus} ${s.active}`}>{t('admin.diagnosticsHealthy')}</span>
                )}
              </div>
              <span className={s.cardDesc}>{t('admin.diagnosticsDesc')}</span>
            </div>
            <svg className={s.cardArrow} width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <polyline points="9 18 15 12 9 6" />
            </svg>
          </button>
        </div>
      </div>

      {/* SECTION 2: INTEGRATIONS & CONFIGURATION */}
      <div className={s.section}>
        <div className={s.sectionHeader}>
          <span className={s.sectionIcon}>
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5">
              <circle cx="12" cy="12" r="3" />
              <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 0 1 0 2.83 2 2 0 0 1-2.83 0l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-2 2 2 2 0 0 1-2-2v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 0 1-2.83 0 2 2 0 0 1 0-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1-2-2 2 2 0 0 1 2-2h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 0 1 0-2.83 2 2 0 0 1 2.83 0l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 2-2 2 2 0 0 1 2 2v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 0 1 2.83 0 2 2 0 0 1 0 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 2 2 2 2 0 0 1-2 2h-.09a1.65 1.65 0 0 0-1.51 1z" />
            </svg>
          </span>
          <span className={s.sectionTitle}>{t('admin.integrationsSection')}</span>
        </div>

        <div className={s.cardGroup}>
          {/* System Settings & API Keys */}
          <button
            type="button"
            className={s.card}
            onClick={() => route(routeTo.adminSettings())}
            style={{ '--card-color': 'var(--accent)' } as Record<string, string>}
          >
            <div className={s.cardIconWrap}>
              <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <path d="M12 2v4M12 18v4M4.93 4.93l2.83 2.83M16.24 16.24l2.83 2.83M2 12h4M18 12h4M4.93 19.07l2.83-2.83M16.24 7.76l2.83-2.83" />
              </svg>
            </div>
            <div className={s.cardContent}>
              <div className={s.cardTop}>
                <span className={s.cardLabel}>{t('admin.systemSettings')}</span>
                <span className={`${s.badgeStatus} ${s.active}`}>{t('admin.systemSettingsBadge')}</span>
              </div>
              <span className={s.cardDesc}>{t('admin.systemSettingsDesc')}</span>
            </div>
            <svg className={s.cardArrow} width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <polyline points="9 18 15 12 9 6" />
            </svg>
          </button>

          {/* Radarr / Sonarr / Prowlarr defaults */}
          <button
            type="button"
            className={s.card}
            onClick={() => route(routeTo.adminArr())}
            style={{ '--card-color': 'var(--status-warn)' } as Record<string, string>}
          >
            <div className={s.cardIconWrap}>
              <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <circle cx="12" cy="12" r="10" />
                <line x1="12" y1="2" x2="12" y2="22" />
                <line x1="2" y1="12" x2="22" y2="12" />
              </svg>
            </div>
            <div className={s.cardContent}>
              <div className={s.cardTop}>
                <span className={s.cardLabel}>{t('admin.arrStack')}</span>
                <span className={`${s.badgeStatus} ${arrStatusClass}`}>{arrStatusLabel}</span>
              </div>
              <span className={s.cardDesc}>{t('admin.arrStackDesc')}</span>
            </div>
            <svg className={s.cardArrow} width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <polyline points="9 18 15 12 9 6" />
            </svg>
          </button>

          {/* AniList Sync */}
          <button
            type="button"
            className={s.card}
            onClick={() => route(routeTo.adminAniList())}
            style={{
              '--card-color': counts?.anilist_token_invalid ? 'var(--status-warn)' : 'var(--brand-anilist)',
            } as Record<string, string>}
          >
            <div className={s.cardIconWrap}>
              <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71" />
                <path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71" />
              </svg>
            </div>
            <div className={s.cardContent}>
              <div className={s.cardTop}>
                <span className={s.cardLabel}>{t('admin.anilist')}</span>
                {counts?.anilist_token_invalid ? (
                  <span className={`${s.badgeStatus} ${s.warning}`}>
                    {t('admin.anilistTokenExpired')}
                  </span>
                ) : (
                  <span className={`${s.badgeStatus} ${sysSettings?.anilist_configured ? s.active : ''}`}>
                    {sysSettings?.anilist_configured ? t('admin.synced') : t('common.optional')}
                  </span>
                )}
              </div>
              <span className={s.cardDesc}>{t('admin.anilistDesc')}</span>
            </div>
            <svg className={s.cardArrow} width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <polyline points="9 18 15 12 9 6" />
            </svg>
          </button>

          {/* Notifications */}
          <button
            type="button"
            className={s.card}
            onClick={() => route(routeTo.adminNotifications())}
            style={{ '--card-color': 'var(--accent)' } as Record<string, string>}
          >
            <div className={s.cardIconWrap}>
              <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <path d="M18 8A6 6 0 0 0 6 8c0 7-3 9-3 9h18s-3-2-3-9" />
                <path d="M13.73 21a2 2 0 0 1-3.46 0" />
              </svg>
            </div>
            <div className={s.cardContent}>
              <div className={s.cardTop}>
                <span className={s.cardLabel}>{t('admin.notifications')}</span>
                <span className={`${s.badgeStatus} ${anyNotifConfigured ? s.active : ''}`}>
                  {anyNotifConfigured ? t('admin.enabled') : t('common.optional')}
                </span>
              </div>
              <span className={s.cardDesc}>{t('admin.notificationsDesc')}</span>
            </div>
            <svg className={s.cardArrow} width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <polyline points="9 18 15 12 9 6" />
            </svg>
          </button>

          {/* Media Servers */}
          <button
            type="button"
            className={s.card}
            onClick={() => route(routeTo.adminJellyfin())}
            style={{ '--card-color': '#aa5cc3' } as Record<string, string>}
          >
            <div className={s.cardIconWrap}>
              <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <path d="M12 2L2 7l10 5 10-5-10-5z" />
                <path d="M2 17l10 5 10-5" />
                <path d="M2 12l10 5 10-5" />
              </svg>
            </div>
            <div className={s.cardContent}>
              <div className={s.cardTop}>
                <span className={s.cardLabel}>{t('admin.mediaServers')}</span>
                <span className={`${s.badgeStatus} ${isMediaServerConfigured ? s.active : ''}`}>
                  {isMediaServerConfigured ? t('arrSettings.configured') : t('arrSettings.optional')}
                </span>
              </div>
              <span className={s.cardDesc}>{t('admin.mediaServersDesc')}</span>
            </div>
            <svg className={s.cardArrow} width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <polyline points="9 18 15 12 9 6" />
            </svg>
          </button>
        </div>
      </div>

      {/* SECTION 3: SECURITY & MAINTENANCE */}
      <div className={s.section}>
        <div className={s.sectionHeader}>
          <span className={s.sectionIcon}>
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5">
              <rect x="3" y="11" width="18" height="11" rx="2" ry="2" />
              <path d="M7 11V7a5 5 0 0 1 10 0v4" />
            </svg>
          </span>
          <span className={s.sectionTitle}>{t('admin.securitySection')}</span>
        </div>

        <div className={s.cardGroup}>
          {/* Auth & Security */}
          <button
            type="button"
            className={s.card}
            onClick={() => route(routeTo.adminAuth())}
            style={{ '--card-color': 'var(--accent)' } as Record<string, string>}
          >
            <div className={s.cardIconWrap}>
              <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <rect x="3" y="11" width="18" height="11" rx="2" ry="2" />
                <path d="M7 11V7a5 5 0 0 1 10 0v4" />
              </svg>
            </div>
            <div className={s.cardContent}>
              <div className={s.cardTop}>
                <span className={s.cardLabel}>{t('admin.authSecurity')}</span>
                <span className={`${s.badgeStatus} ${s.active}`}>{authModeLabel}</span>
              </div>
              <span className={s.cardDesc}>{t('admin.authSecurityDesc')}</span>
            </div>
            <svg className={s.cardArrow} width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <polyline points="9 18 15 12 9 6" />
            </svg>
          </button>

          {/* Shared Links */}
          <button
            type="button"
            className={s.card}
            onClick={() => route(routeTo.adminShares())}
            style={{ '--card-color': 'var(--accent)' } as Record<string, string>}
          >
            <div className={s.cardIconWrap}>
              <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <circle cx="18" cy="5" r="3" />
                <circle cx="6" cy="12" r="3" />
                <circle cx="18" cy="19" r="3" />
                <line x1="8.59" y1="13.51" x2="15.42" y2="17.49" />
                <line x1="15.41" y1="6.51" x2="8.59" y2="10.49" />
              </svg>
            </div>
            <div className={s.cardContent}>
              <div className={s.cardTop}>
                <span className={s.cardLabel}>{t('share.adminTitle')}</span>
                {activeShares && activeShares.length > 0 && (
                  <span className={`${s.badgeStatus} ${s.active}`}>
                    {t('share.activeCount', { count: activeShares.length })}
                  </span>
                )}
              </div>
              <span className={s.cardDesc}>{t('share.adminSubtitle')}</span>
            </div>
            <svg className={s.cardArrow} width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <polyline points="9 18 15 12 9 6" />
            </svg>
          </button>

          {/* Backup & Data Management */}
          <button
            type="button"
            className={s.card}
            onClick={() => route(routeTo.adminBackups())}
            style={{ '--card-color': 'var(--accent)' } as Record<string, string>}
          >
            <div className={s.cardIconWrap}>
              <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
                <polyline points="7 10 12 15 17 10" />
                <line x1="12" y1="15" x2="12" y2="3" />
              </svg>
            </div>
            <div className={s.cardContent}>
              <div className={s.cardTop}>
                <span className={s.cardLabel}>{t('admin.dataManagement')}</span>
                {autoBackupsData?.backups && autoBackupsData.backups.length > 0 && (
                  <span className={`${s.badgeStatus} ${s.active}`}>
                    {autoBackupsData.backups.length}
                  </span>
                )}
              </div>
              <span className={s.cardDesc}>{t('admin.dataManagementDesc')}</span>
            </div>
            <svg className={s.cardArrow} width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <polyline points="9 18 15 12 9 6" />
            </svg>
          </button>

          {/* Help */}
          <button
            type="button"
            className={s.card}
            onClick={() => route(routeTo.adminHelp())}
            style={{ '--card-color': 'var(--ink-dim)' } as Record<string, string>}
          >
            <div className={s.cardIconWrap}>
              <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <circle cx="12" cy="12" r="10" />
                <path d="M9.09 9a3 3 0 0 1 5.83 1c0 2-3 3-3 3" />
                <line x1="12" y1="17" x2="12.01" y2="17" />
              </svg>
            </div>
            <div className={s.cardContent}>
              <div className={s.cardTop}>
                <span className={s.cardLabel}>{t('admin.helpDoc')}</span>
              </div>
              <span className={s.cardDesc}>{t('admin.helpDocDesc')}</span>
            </div>
            <svg className={s.cardArrow} width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <polyline points="9 18 15 12 9 6" />
            </svg>
          </button>
        </div>

        {/* REFRESH ACTION BOX */}
        <div className={s.refreshBox}>
          <div className={s.refreshTopRow}>
            <div className={s.refreshInfo}>
              <div className={s.refreshTitle}>{t('admin.refreshAll')}</div>
              <div className={s.refreshDesc}>
                {refreshSuccess ? (
                  t('admin.refreshSuccessStarted')
                ) : refreshProgress?.status === 'running' ? (
                  refreshProgress.current_title ? (
                    t('admin.refreshRunning', {
                      current: refreshProgress.current_title,
                      processed: refreshProgress.processed_titles,
                      total: refreshProgress.total_titles,
                      pct:
                        refreshProgress.total_titles > 0
                          ? Math.min(100, Math.round((refreshProgress.processed_titles / refreshProgress.total_titles) * 100))
                          : 0,
                    })
                  ) : (
                    t('admin.refreshRunningNoTitle', {
                      processed: refreshProgress.processed_titles,
                      total: refreshProgress.total_titles,
                      pct:
                        refreshProgress.total_titles > 0
                          ? Math.min(100, Math.round((refreshProgress.processed_titles / refreshProgress.total_titles) * 100))
                          : 0,
                    })
                  )
                ) : refreshProgress?.status === 'paused' ? (
                  t('admin.refreshPaused', {
                    processed: refreshProgress.processed_titles,
                    total: refreshProgress.total_titles,
                    pct:
                      refreshProgress.total_titles > 0
                        ? Math.min(100, Math.round((refreshProgress.processed_titles / refreshProgress.total_titles) * 100))
                        : 0,
                  })
                ) : refreshProgress?.status === 'completed' ? (
                  refreshProgress.completed_at ? (
                    `${t('admin.refreshCompleted', { total: refreshProgress.total_titles })} — ${t('admin.refreshCompletedAt', {
                      date: new Date(refreshProgress.completed_at).toLocaleDateString(getLocaleTag()),
                    })}`
                  ) : (
                    t('admin.refreshCompleted', { total: refreshProgress.total_titles })
                  )
                ) : refreshProgress?.status === 'failed' ? (
                  t('admin.refreshFailed', { error: refreshProgress.last_error || '' })
                ) : (
                  t('admin.refreshAllDesc')
                )}
              </div>
            </div>

            <div className={s.refreshActions}>
              {refreshProgress?.status === 'running' ? (
                <button
                  type="button"
                  className={s.refreshBtnDanger}
                  onClick={handleCancelRefresh}
                  disabled={refreshing}
                >
                  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5">
                    <rect x="6" y="6" width="12" height="12" rx="2" />
                  </svg>
                  <span>{t('admin.refreshBtnCancel')}</span>
                </button>
              ) : refreshProgress?.status === 'paused' || refreshProgress?.status === 'failed' ? (
                <>
                  <button
                    type="button"
                    className={s.refreshBtnSecondary}
                    onClick={() => setShowRestartModal(true)}
                    disabled={refreshing}
                  >
                    <span>{t('admin.refreshBtnRestart')}</span>
                  </button>
                  <button
                    type="button"
                    className={s.refreshBtn}
                    onClick={() => handleStartRefresh(false)}
                    disabled={refreshing}
                  >
                    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5">
                      <polygon points="5 3 19 12 5 21 5 3" fill="currentColor" />
                    </svg>
                    <span>{t('admin.refreshBtnResume')}</span>
                  </button>
                </>
              ) : (
                <button
                  type="button"
                  className={s.refreshBtn}
                  onClick={() => setShowRefreshModal(true)}
                  disabled={refreshing}
                >
                  <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5">
                    <polyline points="23 4 23 10 17 10" />
                    <polyline points="1 20 1 14 7 14" />
                    <path d="M3.51 9a9 9 0 0 1 14.85-3.36L23 10M1 14l4.64 4.36A9 9 0 0 0 20.49 15" />
                  </svg>
                  <span>{t('admin.refreshBtnRefresh')}</span>
                </button>
              )}
            </div>
          </div>

          {(refreshProgress?.status === 'running' || refreshProgress?.status === 'paused') && (
            <div className={s.progressBarTrack}>
              <div
                className={s.progressBarFill}
                style={{
                  transform: `scaleX(${
                    refreshProgress.total_titles > 0
                      ? Math.min(1, Math.max(0, refreshProgress.processed_titles / refreshProgress.total_titles))
                      : 0
                  })`,
                }}
              />
            </div>
          )}
        </div>
      </div>

      {/* REFRESH CONFIRMATION */}
      <ConfirmationDrawer
        open={showRefreshModal}
        onClose={() => setShowRefreshModal(false)}
        onConfirm={() => handleStartRefresh(false)}
        title={t('admin.refreshModalTitle')}
        description={t('admin.refreshModalDesc')}
        confirmText={t('admin.refreshBtnRefresh')}
        cancelText={t('common.cancel')}
      />

      {/* RESTART CONFIRMATION */}
      <ConfirmationDrawer
        open={showRestartModal}
        onClose={() => setShowRestartModal(false)}
        onConfirm={() => handleStartRefresh(true)}
        title={t('admin.refreshRestartTitle')}
        description={t('admin.refreshRestartDesc')}
        confirmText={t('admin.refreshBtnRestart')}
        cancelText={t('common.cancel')}
      />
    </div>
  )
}
