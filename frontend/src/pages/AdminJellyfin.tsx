import type { JSX } from 'preact'
import { useState, useEffect } from 'preact/hooks'
import clsx from 'clsx'
import { useApi } from '../hooks/useApi'
import { apiFetch } from '../api'
import { PullToRefresh } from '../components/PullToRefresh'
import { AdminHeader } from '../components/AdminHeader'
import { BottomSheet } from '../components/BottomSheet'
import { formatDateTime24h } from '../utils'
import { useTranslation } from '../i18n'
import type {
  JellyfinUnwatchedSyncResult,
  JellyfinWatchedCatchupResult,
  Settings,
} from '../types'
import s from './AdminJellyfin.module.css'

interface MediaServerSystemSettings {
  jellyfin_webhook_secret?: string
  jellyfin_webhook_url?: string
  jellyfin_url?: string
  jellyfin_api_key?: string
  jellyfin_user_id?: string
  jellyfin_api_configured?: boolean
  plex_webhook_secret?: string
  plex_webhook_url?: string
}

interface JellyfinSyncResult {
  dry_run: boolean
  matched: number
  updated: number
  skipped: number
  missing: number
  errors: number
}

interface JellyfinExclusion {
  id: number
  external_source_id: string
  title_name: string
  title_type: string
  created_at: string
}
export function AdminJellyfin({ path }: { path?: string }): JSX.Element {
  const { t } = useTranslation()
  const { data: settings, mutate: refetchSettings } = useApi<Settings>('/settings')
  const { data: sysSettings, mutate: refetchSysSettings } = useApi<MediaServerSystemSettings>('/admin/system-settings')
  const { data: exclusions, mutate: refetchExclusions } = useApi<JellyfinExclusion[]>('/admin/jellyfin/exclusions')

  const [jellyfinSecret, setJellyfinSecret] = useState('')
  const [jellyfinUrl, setJellyfinUrl] = useState('')
  const [jellyfinApiKey, setJellyfinApiKey] = useState('')
  const [jellyfinUserId, setJellyfinUserId] = useState('')
  const [plexSecret, setPlexSecret] = useState('')
  const [saving, setSaving] = useState(false)
  const [testingJf, setTestingJf] = useState(false)
  const [jfTestStatus, setJfTestStatus] = useState<{ ok: boolean; text: string } | null>(null)
  const [syncingJf, setSyncingJf] = useState(false)
  const [dryRunJf, setDryRunJf] = useState(false)
  const [jfSyncResult, setJfSyncResult] = useState<JellyfinSyncResult | null>(null)
  const [syncingUnwatched, setSyncingUnwatched] = useState(false)
  const [jfUnwatchedSyncResult, setJfUnwatchedSyncResult] = useState<JellyfinUnwatchedSyncResult | null>(null)
  const [previewingCatchup, setPreviewingCatchup] = useState(false)
  const [executingCatchup, setExecutingCatchup] = useState(false)
  const [catchupPreview, setCatchupPreview] = useState<JellyfinWatchedCatchupResult | null>(null)
  const [catchupResult, setCatchupResult] = useState<JellyfinWatchedCatchupResult | null>(null)
  const [copiedKey, setCopiedKey] = useState<'jellyfin' | 'plex' | null>(null)
  const [successMsg, setSuccessMsg] = useState<string | null>(null)
  const [errorMsg, setErrorMsg] = useState<string | null>(null)

  useEffect(() => {
    if (sysSettings) {
      setJellyfinSecret(sysSettings.jellyfin_webhook_secret || '')
      setJellyfinUrl(sysSettings.jellyfin_url || '')
      setJellyfinApiKey(sysSettings.jellyfin_api_key || '')
      setJellyfinUserId(sysSettings.jellyfin_user_id || '')
      setPlexSecret(sysSettings.plex_webhook_secret || '')
    }
  }, [sysSettings])

  const handleRefresh = async () => {
    await Promise.all([refetchSettings(), refetchSysSettings(), refetchExclusions()])
  }

  const handleRestoreExclusion = async (id: number) => {
    setErrorMsg(null)
    try {
      await apiFetch(`/admin/jellyfin/exclusions/${id}`, { method: 'DELETE' })
      await refetchExclusions()
    } catch (err: unknown) {
      setErrorMsg(err instanceof Error ? err.message : String(err))
    }
  }

  const handleCopy = (server: 'jellyfin' | 'plex', url: string) => {
    if (!url || !navigator.clipboard) return
    navigator.clipboard
      .writeText(url)
      .then(() => {
        setCopiedKey(server)
        setTimeout(() => setCopiedKey(null), 3000)
      })
      .catch(() => {})
  }

  const handleSave = async (e?: Event) => {
    if (e) e.preventDefault()
    setSaving(true)
    setSuccessMsg(null)
    setErrorMsg(null)

    try {
      await apiFetch('/admin/system-settings', {
        method: 'PUT',
        body: JSON.stringify({
          jellyfin_webhook_secret: jellyfinSecret,
          jellyfin_url: jellyfinUrl,
          jellyfin_api_key: jellyfinApiKey,
          jellyfin_user_id: jellyfinUserId,
          plex_webhook_secret: plexSecret,
        }),
      })
      setSuccessMsg(t('mediaServers.savedSuccess'))
      await handleRefresh()
      setTimeout(() => setSuccessMsg(null), 4000)
    } catch (err: unknown) {
      setErrorMsg(err instanceof Error ? err.message : String(err))
    } finally {
      setSaving(false)
    }
  }

  const handleTestJellyfin = async () => {
    setTestingJf(true)
    setJfTestStatus(null)
    try {
      const res = await apiFetch<{ ok: boolean; message?: string; error?: string }>(
        '/admin/system-settings/test/jellyfin',
        {
          method: 'POST',
          body: JSON.stringify({
            jellyfin_url: jellyfinUrl,
            jellyfin_api_key: jellyfinApiKey,
            jellyfin_user_id: jellyfinUserId,
          }),
        }
      )
      setJfTestStatus({
        ok: res.ok,
        text: res.ok ? res.message || 'OK' : res.error || t('common.error'),
      })
    } catch (err: unknown) {
      setJfTestStatus({ ok: false, text: err instanceof Error ? err.message : String(err) })
    } finally {
      setTestingJf(false)
    }
  }

  const handleSyncJellyfin = async () => {
    setSyncingJf(true)
    setJfSyncResult(null)
    setErrorMsg(null)
    try {
      const res = await apiFetch<JellyfinSyncResult>('/admin/jellyfin/sync-ratings', {
        method: 'POST',
        body: JSON.stringify({ dry_run: dryRunJf }),
      })
      setJfSyncResult(res)
    } catch (err: unknown) {
      setErrorMsg(err instanceof Error ? err.message : String(err))
    } finally {
      setSyncingJf(false)
    }
  }

  const handleSyncUnwatchedMedia = async () => {
    setSyncingUnwatched(true)
    setJfUnwatchedSyncResult(null)
    setErrorMsg(null)
    try {
      const res = await apiFetch<JellyfinUnwatchedSyncResult>('/admin/jellyfin/sync-unwatched', {
        method: 'POST',
        body: JSON.stringify({ dry_run: false }),
      })
      setJfUnwatchedSyncResult(res)
    } catch (err: unknown) {
      setErrorMsg(err instanceof Error ? err.message : String(err))
    } finally {
      setSyncingUnwatched(false)
    }
  }

  const handlePreviewCatchup = async () => {
    setPreviewingCatchup(true)
    setCatchupResult(null)
    setErrorMsg(null)
    try {
      const res = await apiFetch<JellyfinWatchedCatchupResult>('/admin/jellyfin/catchup-watched', {
        method: 'POST',
        body: JSON.stringify({ dry_run: true }),
      })
      setCatchupPreview(res)
    } catch (err: unknown) {
      setErrorMsg(err instanceof Error ? err.message : String(err))
    } finally {
      setPreviewingCatchup(false)
    }
  }

  const closeCatchupPreview = () => {
    if (executingCatchup) return
    setCatchupPreview(null)
  }

  const handleConfirmCatchup = async () => {
    if (!catchupPreview || executingCatchup) return
    setExecutingCatchup(true)
    setErrorMsg(null)
    try {
      const res = await apiFetch<JellyfinWatchedCatchupResult>('/admin/jellyfin/catchup-watched', {
        method: 'POST',
        body: JSON.stringify({ dry_run: false }),
      })
      setCatchupPreview(null)
      setCatchupResult(res)
    } catch (err: unknown) {
      setCatchupPreview(null)
      setErrorMsg(err instanceof Error ? err.message : String(err))
    } finally {
      setExecutingCatchup(false)
    }
  }

  const hasCatchupChanges = Boolean(
    catchupPreview &&
      (catchupPreview.movies_created > 0 ||
        catchupPreview.movies_updated > 0 ||
        catchupPreview.series_created > 0 ||
        catchupPreview.episodes_marked > 0)
  )

  const isJellyfinConfigured = Boolean(jellyfinSecret || settings?.jellyfin_configured)
  const isPlexConfigured = Boolean(plexSecret || settings?.plex_last_scrobble_at)

  const jellyfinLastScrobble = settings?.jellyfin_last_scrobble_at
    ? formatDateTime24h(settings.jellyfin_last_scrobble_at)
    : t('mediaServers.noneRecorded')

  const plexLastScrobble = settings?.plex_last_scrobble_at
    ? formatDateTime24h(settings.plex_last_scrobble_at)
    : t('mediaServers.noneRecorded')

  const isLoading = !settings && !sysSettings

  return (
    <PullToRefresh onRefresh={handleRefresh} disabled={catchupPreview !== null}>
      <div className={s.page}>
        <AdminHeader title={t('mediaServers.title')}>
          <button
            type="button"
            className={s.saveBtn}
            onClick={() => void handleSave()}
            disabled={saving}
          >
            {saving ? t('mediaServers.saving') : t('mediaServers.saveSettings')}
          </button>
        </AdminHeader>

        <p className={s.introText}>{t('mediaServers.desc')}</p>

        {successMsg && (
          <div className={s.alertSuccess} role="status">
            {successMsg}
          </div>
        )}
        {errorMsg && (
          <div className={s.alertError} role="alert">
            {errorMsg}
          </div>
        )}

        {isLoading ? (
          <div className={s.loading}>{t('common.loading')}</div>
        ) : (
          <>
            {/* 1. JELLYFIN */}
            <div className={s.section}>
              <div className={s.sectionHeader}>
                <div className={s.sectionTitleRow}>
                  <h2 className={s.sectionTitle}>
                    <span>🟣 {t('mediaServers.jellyfinTitle')}</span>
                  </h2>
                  <span
                    className={`${s.statusBadge} ${
                      isJellyfinConfigured ? s.statusOk : s.statusMissing
                    }`}
                  >
                    {isJellyfinConfigured
                      ? t('mediaServers.configured')
                      : t('mediaServers.missingSecret')}
                  </span>
                </div>
              </div>

              <div className={s.cardBody}>
                {/* Secret Token */}
                <div className={s.fieldGroup}>
                  <label htmlFor="jellyfin_webhook_secret" className={s.label}>
                    <span>{t('mediaServers.secretLabel', { server: 'Jellyfin' })}</span>
                  </label>
                  <input
                    id="jellyfin_webhook_secret"
                    name="jellyfin_webhook_secret"
                    type="text"
                    autoComplete="off"
                    value={jellyfinSecret}
                    onInput={(e) => setJellyfinSecret((e.target as HTMLInputElement).value)}
                    placeholder={t('mediaServers.secretPlaceholder', { server: 'Jellyfin' })}
                    className={`${s.input} ${s.inputCode}`}
                  />
                </div>

                {/* Webhook URL with Copy button */}
                <div className={s.fieldGroup}>
                  <label htmlFor="jellyfin_webhook_url" className={s.label}>
                    <span>{t('mediaServers.webhookUrlLabel')}</span>
                  </label>
                  <div className={s.fieldRow}>
                    <input
                      id="jellyfin_webhook_url"
                      name="jellyfin_webhook_url"
                      type="text"
                      readOnly
                      value={sysSettings?.jellyfin_webhook_url || ''}
                      placeholder={t('mediaServers.jellyfinWebhookPlaceholder')}
                      className={`${s.input} ${s.inputCode}`}
                    />
                    {sysSettings?.jellyfin_webhook_url && (
                      <button
                        type="button"
                        onClick={() => handleCopy('jellyfin', sysSettings.jellyfin_webhook_url || '')}
                        className={s.actionBtn}
                        aria-label={copiedKey === 'jellyfin' ? t('mediaServers.copied') : t('mediaServers.copyUrl')}
                      >
                        {copiedKey === 'jellyfin' ? t('mediaServers.copied') : t('mediaServers.copyUrl')}
                      </button>
                    )}
                  </div>
                </div>

                {/* Last Scrobble Stat */}
                <div className={s.statRow}>
                  <div className={s.statInfo}>
                    <div className={s.statLabel}>{t('mediaServers.lastScrobbleLabel')}</div>
                    <div className={s.statDesc}>
                      {t('mediaServers.lastScrobbleDesc', { server: 'Jellyfin' })}
                    </div>
                  </div>
                  <span
                    className={`${s.statValue} ${
                      settings?.jellyfin_last_scrobble_at ? s.statValueActive : ''
                    }`}
                  >
                    {jellyfinLastScrobble}
                  </span>
                </div>

                {/* Outbound API Config */}
                <div className={s.fieldGroup}>
                  <h3 className={s.helpTitle}>{t('mediaServers.jellyfinApiSectionTitle')}</h3>
                  <label htmlFor="jellyfin_url" className={s.label}>
                    <span>{t('mediaServers.jellyfinUrlLabel')}</span>
                  </label>
                  <input
                    id="jellyfin_url"
                    name="jellyfin_url"
                    type="url"
                    value={jellyfinUrl}
                    onInput={(e) => setJellyfinUrl((e.target as HTMLInputElement).value)}
                    placeholder="http://localhost:8096"
                    className={`${s.input} ${s.inputCode}`}
                  />
                </div>
                <div className={s.fieldGroup}>
                  <label htmlFor="jellyfin_api_key" className={s.label}>
                    <span>{t('mediaServers.jellyfinApiKeyLabel')}</span>
                  </label>
                  <input
                    id="jellyfin_api_key"
                    name="jellyfin_api_key"
                    type="password"
                    autoComplete="off"
                    value={jellyfinApiKey}
                    onInput={(e) => setJellyfinApiKey((e.target as HTMLInputElement).value)}
                    className={`${s.input} ${s.inputCode}`}
                  />
                </div>
                <div className={s.fieldGroup}>
                  <label htmlFor="jellyfin_user_id" className={s.label}>
                    <span>{t('mediaServers.jellyfinUserIdLabel')}</span>
                  </label>
                  <input
                    id="jellyfin_user_id"
                    name="jellyfin_user_id"
                    type="text"
                    autoComplete="off"
                    value={jellyfinUserId}
                    onInput={(e) => setJellyfinUserId((e.target as HTMLInputElement).value)}
                    className={`${s.input} ${s.inputCode}`}
                  />
                </div>
                <div className={s.fieldGroup}>
                  <div className={s.buttonRow}>
                    <button
                      type="button"
                      className={s.actionBtn}
                      onClick={() => void handleTestJellyfin()}
                      disabled={testingJf}
                    >
                      {testingJf ? t('mediaServers.testingConnection') : t('mediaServers.testConnection')}
                    </button>
                    <button
                      type="button"
                      className={s.actionBtn}
                      onClick={() => void handleSyncJellyfin()}
                      disabled={syncingJf || !sysSettings?.jellyfin_api_configured}
                    >
                      {syncingJf ? t('mediaServers.syncingRatings') : t('mediaServers.syncAllRatings')}
                    </button>
                    <button
                      type="button"
                      className={s.actionBtn}
                      onClick={() => void handleSyncUnwatchedMedia()}
                      disabled={syncingUnwatched || !sysSettings?.jellyfin_api_configured}
                    >
                      {syncingUnwatched ? t('mediaServers.syncingUnwatchedMedia') : t('mediaServers.syncUnwatchedMedia')}
                    </button>
                    <button
                      type="button"
                      className={s.actionBtn}
                      onClick={() => void handlePreviewCatchup()}
                      disabled={previewingCatchup || executingCatchup || !sysSettings?.jellyfin_api_configured}
                    >
                      {previewingCatchup ? t('mediaServers.previewingCatchup') : t('mediaServers.catchupWatched')}
                    </button>
                  </div>
                  <label className={clsx(s.label, s.dryRunToggle)}>
                    <input
                      type="checkbox"
                      checked={dryRunJf}
                      onChange={(e) => setDryRunJf((e.target as HTMLInputElement).checked)}
                    />
                    <span>{t('mediaServers.dryRunLabel')}</span>
                  </label>
                  {jfTestStatus && (
                    <div
                      role="status"
                      className={clsx(jfTestStatus.ok ? s.alertSuccess : s.alertError, s.inlineAlert)}
                    >
                      {jfTestStatus.ok ? `✅ ${jfTestStatus.text}` : `❌ ${jfTestStatus.text}`}
                    </div>
                  )}
                  {jfSyncResult && (
                    <div role="status" className={clsx(s.alertSuccess, s.inlineAlert)}>
                      {t('mediaServers.syncSummary', {
                        matched: jfSyncResult.matched,
                        updated: jfSyncResult.updated,
                        skipped: jfSyncResult.skipped,
                        missing: jfSyncResult.missing,
                        errors: jfSyncResult.errors,
                      })}
                    </div>
                  )}
                  {jfUnwatchedSyncResult && (
                    <div role="status" className={clsx(s.alertSuccess, s.inlineAlert)}>
                      {t('mediaServers.unwatchedSyncSummary', {
                        fetched: jfUnwatchedSyncResult.fetched,
                        unwatched: jfUnwatchedSyncResult.unwatched,
                        created: jfUnwatchedSyncResult.created,
                        skipped: jfUnwatchedSyncResult.skipped,
                        errors: jfUnwatchedSyncResult.errors,
                      })}
                    </div>
                  )}
                  {catchupResult && (
                    <div role="status" className={clsx(s.alertSuccess, s.inlineAlert)}>
                      {t('mediaServers.catchupSummary', {
                        moviesCreated: catchupResult.movies_created,
                        moviesUpdated: catchupResult.movies_updated,
                        moviesSkipped: catchupResult.movies_skipped,
                        seriesCreated: catchupResult.series_created,
                        episodesMarked: catchupResult.episodes_marked,
                        episodesSkipped: catchupResult.episodes_skipped,
                        errors: catchupResult.errors,
                      })}
                    </div>
                  )}
                </div>

                {/* Ignored Jellyfin Titles */}
                <div className={s.fieldGroup}>
                  <span className={s.label}>{t('mediaServers.ignoredTitlesTitle')}</span>
                  <p className={s.helpText}>{t('mediaServers.ignoredTitlesDesc')}</p>
                  {!Array.isArray(exclusions) || exclusions.length === 0 ? (
                    <div className={s.emptyMuted}>{t('mediaServers.ignoredTitlesEmpty')}</div>
                  ) : (
                    <div className={s.exclusionList}>
                      {exclusions.map((ex) => (
                        <div key={ex.id} className={s.exclusionRow}>
                          <div className={s.exclusionInfo}>
                            <span className={s.exclusionName}>{ex.title_name || ex.external_source_id}</span>
                            <span className={s.exclusionMeta}>
                              {ex.title_type === 'movie' ? t('common.movie') : t('common.series')} · {ex.external_source_id}
                            </span>
                          </div>
                          <button
                            type="button"
                            className={s.actionBtn}
                            onClick={() => void handleRestoreExclusion(ex.id)}
                          >
                            {t('mediaServers.restoreIgnored')}
                          </button>
                        </div>
                      ))}
                    </div>
                  )}
                </div>

                {/* Instructions */}
                <div className={s.helpCard}>
                  <h3 className={s.helpTitle}>{t('mediaServers.jellyfinHelpTitle')}</h3>
                  <p className={s.helpText}>{t('mediaServers.jellyfinHelpStep1')}</p>
                  <div className={s.helpCode}>
                    <strong>{t('mediaServers.webhookUrlLabel')}:</strong>{' '}
                    {sysSettings?.jellyfin_webhook_url || t('mediaServers.jellyfinWebhookPlaceholder')}
                    <br />
                    {t('mediaServers.jellyfinNotificationType')}
                    <br />
                    {t('mediaServers.jellyfinItemType')}
                  </div>
                </div>
              </div>
            </div>

            {/* 2. PLEX */}
            <div className={s.section}>
              <div className={s.sectionHeader}>
                <div className={s.sectionTitleRow}>
                  <h2 className={s.sectionTitle}>
                    <span>🟠 {t('mediaServers.plexTitle')}</span>
                  </h2>
                  <span
                    className={`${s.statusBadge} ${
                      isPlexConfigured ? s.statusOk : s.statusMissing
                    }`}
                  >
                    {isPlexConfigured
                      ? t('mediaServers.configured')
                      : t('mediaServers.missingSecret')}
                  </span>
                </div>
              </div>

              <div className={s.cardBody}>
                {/* Secret Token */}
                <div className={s.fieldGroup}>
                  <label htmlFor="plex_webhook_secret" className={s.label}>
                    <span>{t('mediaServers.secretLabel', { server: 'Plex' })}</span>
                  </label>
                  <input
                    id="plex_webhook_secret"
                    name="plex_webhook_secret"
                    type="text"
                    autoComplete="off"
                    value={plexSecret}
                    onInput={(e) => setPlexSecret((e.target as HTMLInputElement).value)}
                    placeholder={t('mediaServers.secretPlaceholder', { server: 'Plex' })}
                    className={`${s.input} ${s.inputCode}`}
                  />
                </div>

                {/* Webhook URL with Copy button */}
                <div className={s.fieldGroup}>
                  <label htmlFor="plex_webhook_url" className={s.label}>
                    <span>{t('mediaServers.webhookUrlLabel')}</span>
                  </label>
                  <div className={s.fieldRow}>
                    <input
                      id="plex_webhook_url"
                      name="plex_webhook_url"
                      type="text"
                      readOnly
                      value={sysSettings?.plex_webhook_url || ''}
                      placeholder={t('mediaServers.plexWebhookPlaceholder')}
                      className={`${s.input} ${s.inputCode}`}
                    />
                    {sysSettings?.plex_webhook_url && (
                      <button
                        type="button"
                        onClick={() => handleCopy('plex', sysSettings.plex_webhook_url || '')}
                        className={s.actionBtn}
                        aria-label={copiedKey === 'plex' ? t('mediaServers.copied') : t('mediaServers.copyUrl')}
                      >
                        {copiedKey === 'plex' ? t('mediaServers.copied') : t('mediaServers.copyUrl')}
                      </button>
                    )}
                  </div>
                </div>

                {/* Last Scrobble Stat */}
                <div className={s.statRow}>
                  <div className={s.statInfo}>
                    <div className={s.statLabel}>{t('mediaServers.lastScrobbleLabel')}</div>
                    <div className={s.statDesc}>
                      {t('mediaServers.lastScrobbleDesc', { server: 'Plex' })}
                    </div>
                  </div>
                  <span
                    className={`${s.statValue} ${
                      settings?.plex_last_scrobble_at ? s.statValueActive : ''
                    }`}
                  >
                    {plexLastScrobble}
                  </span>
                </div>

                {/* Instructions */}
                <div className={s.helpCard}>
                  <h3 className={s.helpTitle}>{t('mediaServers.plexHelpTitle')}</h3>
                  <p className={s.helpText}>{t('mediaServers.plexHelpStep1')}</p>
                  <div className={s.helpCode}>
                    <strong>{t('mediaServers.webhookUrlLabel')}:</strong>{' '}
                    {sysSettings?.plex_webhook_url || t('mediaServers.plexWebhookPlaceholder')}
                    <br />
                    {t('mediaServers.plexPayloadDesc')}
                  </div>
                </div>
              </div>
            </div>
          </>
        )}

        <BottomSheet
          open={catchupPreview !== null}
          onClose={closeCatchupPreview}
          ariaLabel={t('mediaServers.catchupPreviewTitle')}
        >
          {catchupPreview && (
            <div className={s.previewSheet}>
              <div className={s.previewTitle}>{t('mediaServers.catchupPreviewTitle')}</div>
              <div className={s.previewDesc}>{t('mediaServers.catchupPreviewDesc')}</div>

              <div className={s.previewGrid}>
                <div className={s.previewStatCard}>
                  <span className={clsx(s.previewStatNum, s.previewStatCreated)}>
                    {catchupPreview.movies_created}
                  </span>
                  <span className={s.previewStatLabel}>{t('mediaServers.catchupMoviesCreated')}</span>
                </div>
                <div className={s.previewStatCard}>
                  <span className={clsx(s.previewStatNum, s.previewStatUpdated)}>
                    {catchupPreview.movies_updated}
                  </span>
                  <span className={s.previewStatLabel}>{t('mediaServers.catchupMoviesUpdated')}</span>
                </div>
                <div className={s.previewStatCard}>
                  <span className={clsx(s.previewStatNum, s.previewStatSkipped)}>
                    {catchupPreview.movies_skipped}
                  </span>
                  <span className={s.previewStatLabel}>{t('mediaServers.catchupMoviesSkipped')}</span>
                </div>
                <div className={s.previewStatCard}>
                  <span className={clsx(s.previewStatNum, s.previewStatCreated)}>
                    {catchupPreview.series_created}
                  </span>
                  <span className={s.previewStatLabel}>{t('mediaServers.catchupSeriesCreated')}</span>
                </div>
                <div className={s.previewStatCard}>
                  <span className={clsx(s.previewStatNum, s.previewStatUpdated)}>
                    {catchupPreview.episodes_marked}
                  </span>
                  <span className={s.previewStatLabel}>{t('mediaServers.catchupEpisodesMarked')}</span>
                </div>
                <div className={s.previewStatCard}>
                  <span className={clsx(s.previewStatNum, s.previewStatSkipped)}>
                    {catchupPreview.episodes_skipped}
                  </span>
                  <span className={s.previewStatLabel}>{t('mediaServers.catchupEpisodesSkipped')}</span>
                </div>
              </div>

              {catchupPreview.errors > 0 && (
                <div className={s.previewWarning}>
                  {t('mediaServers.catchupErrorsCount', { count: catchupPreview.errors })}
                </div>
              )}

              {catchupPreview.preview_items.length > 0 ? (
                <div className={s.previewListWrap}>
                  <div className={s.previewListHeader}>
                    {t('mediaServers.catchupSampleTitle', { count: catchupPreview.preview_items.length })}
                  </div>
                  <div className={s.previewList}>
                    {catchupPreview.preview_items.map((item, idx) => (
                      <div
                        key={`${item.type}-${item.name}-${item.year ?? 0}-${item.action}-${idx}`}
                        className={s.previewItem}
                      >
                        <div className={s.previewItemInfo}>
                          <span className={s.previewItemName}>{item.name}</span>
                          {item.year ? <span className={s.previewItemYear}>({item.year})</span> : null}
                        </div>
                        <div className={s.previewItemBadges}>
                          <span className={s.previewBadge}>
                            {item.type === 'movie' ? t('common.movie') : t('common.series')}
                          </span>
                          <span
                            className={clsx(
                              s.previewBadge,
                              item.action === 'create' ? s.previewBadgeCreate : s.previewBadgeUpdate
                            )}
                          >
                            {item.action === 'create'
                              ? t('mediaServers.catchupActionCreate')
                              : t('mediaServers.catchupActionUpdate')}
                          </span>
                          {item.type === 'series' && item.episodes_count && item.episodes_count > 0 ? (
                            <span className={s.previewBadge}>
                              {t('mediaServers.catchupEpisodesCount', { count: item.episodes_count })}
                            </span>
                          ) : null}
                        </div>
                      </div>
                    ))}
                  </div>
                </div>
              ) : !hasCatchupChanges ? (
                <div className={s.previewEmpty}>{t('mediaServers.catchupNoChanges')}</div>
              ) : null}

              <div className={s.previewActions}>
                <button
                  type="button"
                  className={s.cancelBtn}
                  onClick={closeCatchupPreview}
                  disabled={executingCatchup}
                >
                  {t('common.cancel')}
                </button>
                <button
                  type="button"
                  className={s.confirmBtn}
                  onClick={() => void handleConfirmCatchup()}
                  disabled={executingCatchup || !hasCatchupChanges}
                >
                  {executingCatchup ? t('mediaServers.catchingUp') : t('mediaServers.catchupConfirmBtn')}
                </button>
              </div>
            </div>
          )}
        </BottomSheet>
      </div>
    </PullToRefresh>
  )
}
