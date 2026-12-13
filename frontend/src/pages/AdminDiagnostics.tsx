import { useState, useCallback } from 'preact/hooks'
import { route } from 'preact-router'
import clsx from 'clsx'
import { useApi } from '../hooks/useApi'
import { useTranslation } from '../i18n'
import { AdminHeader } from '../components/AdminHeader'
import { routeTo } from '../routes'
import { formatBytes, formatRelativeTime } from '../utils'
import type { ArrActivityResponse, DiagnosticsResponse } from '../types'
import s from './AdminDiagnostics.module.css'

export function AdminDiagnostics({ path: _path }: { path?: string }) {
  const { t, locale } = useTranslation()
  const {
    data: diag,
    loading: diagLoading,
    error: diagError,
    mutate: mutateDiag,
  } = useApi<DiagnosticsResponse>('/admin/diagnostics')
  const {
    data: arrActivity,
    loading: arrLoading,
    mutate: mutateArr,
  } = useApi<ArrActivityResponse>('/arr/activity')

  const [refreshing, setRefreshing] = useState(false)

  const handleRefresh = useCallback(async () => {
    setRefreshing(true)
    try {
      await Promise.all([mutateDiag(), mutateArr()])
    } finally {
      setRefreshing(false)
    }
  }, [mutateDiag, mutateArr])

  const renderAppBadge = (label: string, configured: boolean, reachable: boolean, err?: string) => {
    const statusClass = !configured ? s.badgeNeutral : reachable ? s.badgeOk : s.badgeError
    const statusText = !configured
      ? t('adminDiagnostics.arrNotConfigured')
      : reachable
        ? t('adminDiagnostics.arrReachable')
        : t('adminDiagnostics.arrUnreachable')
    return (
      <div className={s.appStatusCard}>
        <div className={s.appStatusTop}>
          <span className={s.appName}>{label}</span>
          <span className={clsx(s.statusPill, statusClass)}>{statusText}</span>
        </div>
        {err && <p className={s.appError}>{err}</p>}
      </div>
    )
  }

  const healthIssues = [
    ...(arrActivity?.radarr?.health ?? []).map(h => ({ ...h, app: 'Radarr' })),
    ...(arrActivity?.sonarr?.health ?? []).map(h => ({ ...h, app: 'Sonarr' })),
  ]
  const arrQueue = arrActivity?.queue ?? []
  const schedulerJobs = diag?.scheduler ?? []
  const backupFiles = diag?.backups?.files ?? []
  const clientErrors = diag?.client_errors ?? []

  const hitRatePct = diag ? `${Math.round(diag.cache.hit_rate * 100)}%` : '—'

  return (
    <div className={s.page}>
      <AdminHeader title={t('adminDiagnostics.title')}>
        <button
          type="button"
          className={s.refreshBtn}
          onClick={handleRefresh}
          disabled={refreshing || diagLoading || arrLoading}
        >
          {refreshing ? t('adminDiagnostics.refreshing') : t('adminDiagnostics.refresh')}
        </button>
      </AdminHeader>

      {diag?.generated_at && (
        <p className={s.generatedAt}>
          {t('adminDiagnostics.generatedAt', { time: formatRelativeTime(diag.generated_at, locale) })}
        </p>
      )}

      {diagError && (
        <div className={s.errorBanner} role="alert">
          {t('adminDiagnostics.loadError')}
        </div>
      )}

      {/* Live *arr Queue & Health */}
      <section className={s.section}>
        <h2 className={s.sectionTitle}>{t('adminDiagnostics.arrSection')}</h2>
        {arrActivity && (
          <>
            <div className={s.appGrid}>
              {renderAppBadge('Radarr', arrActivity.radarr?.configured ?? false, arrActivity.radarr?.reachable ?? false, arrActivity.radarr?.error)}
              {renderAppBadge('Sonarr', arrActivity.sonarr?.configured ?? false, arrActivity.sonarr?.reachable ?? false, arrActivity.sonarr?.error)}
            </div>

            {healthIssues.length > 0 && (
              <div className={s.healthList}>
                {healthIssues.map((issue, idx) => (
                  <div
                    key={`${issue.app}-${issue.source}-${idx}`}
                    className={clsx(s.healthItem, issue.type === 'error' ? s.healthError : s.healthWarn)}
                  >
                    <span className={s.healthApp}>{issue.app}</span>
                    <span className={s.healthMsg}>{issue.message}</span>
                  </div>
                ))}
              </div>
            )}

            {arrQueue.length === 0 ? (
              <p className={s.emptyText}>{t('adminDiagnostics.arrQueueEmpty')}</p>
            ) : (
              <div className={s.queueList}>
                {arrQueue.map(item => (
                  <div key={`${item.app}-${item.id}`} className={s.queueCard}>
                    <div className={s.queueTop}>
                      <span className={clsx(s.appTag, item.app === 'radarr' ? s.radarrTag : s.sonarrTag)}>
                        {item.app === 'radarr' ? 'Radarr' : 'Sonarr'}
                      </span>
                      <span className={s.queueTitle}>{item.title}</span>
                      {item.title_id != null && (
                        <button
                          type="button"
                          className={s.linkBtn}
                          onClick={() => route(routeTo.title(item.title_id!))}
                        >
                          {t('adminDiagnostics.arrOpenTitle')}
                        </button>
                      )}
                    </div>
                    {item.season_number != null && item.episode_number != null && (
                      <div className={s.queueSub}>
                        S{String(item.season_number).padStart(2, '0')}E{String(item.episode_number).padStart(2, '0')}
                        {item.episode_title ? ` — ${item.episode_title}` : ''}
                      </div>
                    )}
                    <div className={s.progressTrack}>
                      <div className={s.progressFill} style={{ width: `${Math.min(100, Math.max(0, item.progress_percent))}%` }} />
                    </div>
                    <div className={s.queueMeta}>
                      <span>{item.progress_percent.toFixed(1)}%</span>
                      <span>{formatBytes(item.size_bytes - item.size_left_bytes, locale)} / {formatBytes(item.size_bytes, locale)}</span>
                      {item.time_left && <span>{item.time_left}</span>}
                      {item.download_client && <span>{item.download_client}</span>}
                    </div>
                    {item.error_message && <p className={s.queueError}>{item.error_message}</p>}
                  </div>
                ))}
              </div>
            )}
          </>
        )}
      </section>

      {/* Database & Storage */}
      {diag && (
        <>
          <section className={s.section}>
            <h2 className={s.sectionTitle}>{t('adminDiagnostics.storageSection')}</h2>
            <div className={s.metricsGrid}>
              <div className={s.metricCard}>
                <span className={s.metricLabel}>{t('adminDiagnostics.dbSize')}</span>
                <span className={s.metricValue}>{formatBytes(diag.database.db_size_bytes, locale)}</span>
              </div>
              <div className={s.metricCard}>
                <span className={s.metricLabel}>{t('adminDiagnostics.walSize')}</span>
                <span className={s.metricValue}>{formatBytes(diag.database.wal_size_bytes, locale)}</span>
              </div>
              <div className={s.metricCard}>
                <span className={s.metricLabel}>{t('adminDiagnostics.pageCount')}</span>
                <span className={s.metricValue}>{diag.database.page_count.toLocaleString(locale)}</span>
              </div>
              <div className={s.metricCard}>
                <span className={s.metricLabel}>{t('adminDiagnostics.freelistCount')}</span>
                <span className={s.metricValue}>{diag.database.freelist_count.toLocaleString(locale)}</span>
              </div>
              <div className={s.metricCard}>
                <span className={s.metricLabel}>{t('adminDiagnostics.coversCount')}</span>
                <span className={s.metricValue}>
                  {diag.covers.count} ({formatBytes(diag.covers.total_bytes, locale)})
                </span>
              </div>
              <div className={s.metricCard}>
                <span className={s.metricLabel}>{t('adminDiagnostics.backupsCount')}</span>
                <span className={s.metricValue}>
                  {diag.backups.count} ({formatBytes(diag.backups.total_bytes, locale)})
                </span>
              </div>
            </div>
          </section>

          {/* Cache Stats */}
          <section className={s.section}>
            <h2 className={s.sectionTitle}>{t('adminDiagnostics.cacheSection')}</h2>
            <div className={s.metricsGrid}>
              <div className={s.metricCard}>
                <span className={s.metricLabel}>{t('adminDiagnostics.cacheHitRate')}</span>
                <span className={s.metricValue}>{hitRatePct}</span>
              </div>
              <div className={s.metricCard}>
                <span className={s.metricLabel}>{t('adminDiagnostics.cacheEntries')}</span>
                <span className={s.metricValue}>{diag.cache.entries} / {diag.cache.max_entries}</span>
              </div>
              <div className={s.metricCard}>
                <span className={s.metricLabel}>{t('adminDiagnostics.cacheHitsMisses')}</span>
                <span className={s.metricValue}>{diag.cache.hits} / {diag.cache.misses}</span>
              </div>
              <div className={s.metricCard}>
                <span className={s.metricLabel}>{t('adminDiagnostics.cacheEvictions')}</span>
                <span className={s.metricValue}>{diag.cache.evictions} / {diag.cache.invalidations}</span>
              </div>
            </div>
          </section>

          {/* Scheduled Jobs */}
          <section className={s.section}>
            <h2 className={s.sectionTitle}>{t('adminDiagnostics.schedulerSection')}</h2>
            {schedulerJobs.length === 0 ? (
              <p className={s.emptyText}>{t('adminDiagnostics.schedulerEmpty')}</p>
            ) : (
              <div className={s.list}>
                {schedulerJobs.map(job => (
                  <div key={job.job} className={s.listRow}>
                    <div className={s.rowMain}>
                      <span className={s.rowTitle}>{job.job}</span>
                      <span
                        className={clsx(
                          s.statusPill,
                          job.status === 'ok' ? s.badgeOk : job.status === 'error' ? s.badgeError : s.badgeNeutral
                        )}
                      >
                        {job.status === 'ok'
                          ? t('adminDiagnostics.jobOk')
                          : job.status === 'error'
                            ? t('adminDiagnostics.jobError')
                            : t('adminDiagnostics.jobSkipped')}
                      </span>
                    </div>
                    <div className={s.rowMeta}>
                      <span>{formatRelativeTime(job.last_run_at, locale)}</span>
                      <span>{job.duration_ms} ms</span>
                      {job.summary && <span>{job.summary}</span>}
                    </div>
                    {job.last_error && <p className={s.queueError}>{job.last_error}</p>}
                  </div>
                ))}
              </div>
            )}
          </section>

          {/* Backups */}
          <section className={s.section}>
            <h2 className={s.sectionTitle}>{t('adminDiagnostics.backupsSection')}</h2>
            {backupFiles.length === 0 ? (
              <p className={s.emptyText}>{t('adminDiagnostics.backupsEmpty')}</p>
            ) : (
              <div className={s.list}>
                {backupFiles.slice(0, 10).map(file => (
                  <div key={file.name} className={s.listRow}>
                    <div className={s.rowMain}>
                      <span className={s.rowTitle}>{file.name}</span>
                      <span className={s.rowSize}>{formatBytes(file.size_bytes, locale)}</span>
                    </div>
                    <div className={s.rowMeta}>
                      <span>{formatRelativeTime(file.modified_at, locale)}</span>
                    </div>
                  </div>
                ))}
              </div>
            )}
          </section>

          {/* Client Errors */}
          <section className={s.section}>
            <h2 className={s.sectionTitle}>{t('adminDiagnostics.clientErrorsSection')}</h2>
            {clientErrors.length === 0 ? (
              <p className={s.emptyText}>{t('adminDiagnostics.clientErrorsEmpty')}</p>
            ) : (
              <div className={s.list}>
                {clientErrors.slice(0, 20).map((ce, i) => (
                  <div key={`${ce.timestamp}-${i}`} className={s.listRow}>
                    <div className={s.rowMeta}>
                      <span>{formatRelativeTime(ce.timestamp, locale)}</span>
                    </div>
                    <p className={s.errorMsg}>{ce.message}</p>
                    {ce.stack && <p className={s.errorStack}>{ce.stack}</p>}
                  </div>
                ))}
              </div>
            )}
          </section>
        </>
      )}
    </div>
  )
}
