import { useState, useCallback } from 'preact/hooks'
import { route } from 'preact-router'
import clsx from 'clsx'
import { ApiError, apiFetch } from '../api'
import { useApi } from '../hooks/useApi'
import { useTranslation } from '../i18n'
import { AdminHeader } from '../components/AdminHeader'
import { ConfirmationDrawer } from '../components/ConfirmationDrawer'
import { routeTo } from '../routes'
import { formatBytes, formatRelativeTime } from '../utils'
import type { ArrActivityResponse, ArrQueueItem, DiagnosticsResponse } from '../types'
import s from './AdminDiagnostics.module.css'

const RUNNABLE_SCHEDULER_JOBS = [
  'covers_fetch',
  'extended_credits',
  'jellyfin_unwatched',
  'maintenance',
  'metadata_refresh',
] as const

const RUNNABLE_SCHEDULER_JOB_SET = new Set<string>(RUNNABLE_SCHEDULER_JOBS)

const DISK_WARNING_THRESHOLD = 15
const DISK_CRITICAL_THRESHOLD = 5

type DiskState = 'normal' | 'warning' | 'critical'

function getDiskState(freePct: number): DiskState {
  if (freePct < DISK_CRITICAL_THRESHOLD) return 'critical'
  if (freePct < DISK_WARNING_THRESHOLD) return 'warning'
  return 'normal'
}

function formatSourceLabel(source: string): string {
  const lower = source.toLowerCase()
  if (lower === 'radarr') return 'Radarr'
  if (lower === 'sonarr') return 'Sonarr'
  return source
}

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
  const [queueTarget, setQueueTarget] = useState<ArrQueueItem | null>(null)
  const [removeFromClient, setRemoveFromClient] = useState(true)
  const [blocklist, setBlocklist] = useState(false)
  const [queueActionError, setQueueActionError] = useState<string | null>(null)
  const [runningJobs, setRunningJobs] = useState<Set<string>>(() => new Set())
  const [jobFeedback, setJobFeedback] = useState<{
    kind: 'success' | 'warning' | 'error'
    message: string
  } | null>(null)

  const handleRefresh = useCallback(async () => {
    setRefreshing(true)
    try {
      await Promise.all([mutateDiag(), mutateArr()])
    } finally {
      setRefreshing(false)
    }
  }, [mutateDiag, mutateArr])

  const openQueueRemove = useCallback((item: ArrQueueItem) => {
    setRemoveFromClient(true)
    setBlocklist(false)
    setQueueActionError(null)
    setQueueTarget(item)
  }, [])

  const closeQueueRemove = useCallback(() => {
    setQueueTarget(null)
    setQueueActionError(null)
  }, [])

  const handleConfirmQueueRemove = useCallback(async () => {
    if (!queueTarget) return
    setQueueActionError(null)
    try {
      await apiFetch(
        `/arr/queue/${encodeURIComponent(queueTarget.app)}/${encodeURIComponent(String(queueTarget.id))}`,
        {
          method: 'DELETE',
          body: JSON.stringify({
            remove_from_client: removeFromClient,
            blocklist,
          }),
        }
      )
      mutateArr()
    } catch (err) {
      setQueueActionError(t('adminDiagnostics.queueRemoveError'))
      throw err
    }
  }, [queueTarget, removeFromClient, blocklist, mutateArr, t])

  const handleRunJob = useCallback(async (jobName: string) => {
    setJobFeedback(null)
    setRunningJobs(prev => {
      const next = new Set(prev)
      next.add(jobName)
      return next
    })
    try {
      await apiFetch(`/admin/scheduler/${encodeURIComponent(jobName)}/run`, {
        method: 'POST',
      })
      setJobFeedback({
        kind: 'success',
        message: t('adminDiagnostics.jobTriggered', { job: jobName }),
      })
      mutateDiag()
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        setJobFeedback({
          kind: 'warning',
          message: t('adminDiagnostics.jobAlreadyRunning', { job: jobName }),
        })
      } else {
        setJobFeedback({
          kind: 'error',
          message: t('adminDiagnostics.jobRunError', { job: jobName }),
        })
      }
    } finally {
      setRunningJobs(prev => {
        const next = new Set(prev)
        next.delete(jobName)
        return next
      })
    }
  }, [mutateDiag, t])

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
  const diskSpaces = arrActivity?.disk_space ?? []
  const recordedJobs = diag?.scheduler ?? []
  const recordedJobsByName = new Map(recordedJobs.map(job => [job.job, job]))
  const extraJobNames = Array.from(
    new Set(recordedJobs.map(job => job.job).filter(name => !RUNNABLE_SCHEDULER_JOB_SET.has(name)))
  ).sort((a, b) => a.localeCompare(b))
  const schedulerEntries = [
    ...RUNNABLE_SCHEDULER_JOBS.map(name => ({
      name,
      runnable: true,
      record: recordedJobsByName.get(name) ?? null,
    })),
    ...extraJobNames.map(name => ({
      name,
      runnable: false,
      record: recordedJobsByName.get(name) ?? null,
    })),
  ]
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
                      <div className={s.queueActions}>
                        {item.title_id != null && (
                          <button
                            type="button"
                            className={s.linkBtn}
                            onClick={() => route(routeTo.title(item.title_id!))}
                          >
                            {t('adminDiagnostics.arrOpenTitle')}
                          </button>
                        )}
                        <button
                          type="button"
                          className={s.removeBtn}
                          onClick={() => openQueueRemove(item)}
                        >
                          {t('adminDiagnostics.queueRemove')}
                        </button>
                      </div>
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

      {/* NAS Disk Space */}
      <section className={s.section}>
        <h2 className={s.sectionTitle}>{t('adminDiagnostics.diskSpaceSection')}</h2>
        {arrActivity && (
          diskSpaces.length === 0 ? (
            <p className={s.emptyText}>{t('adminDiagnostics.diskSpaceEmpty')}</p>
          ) : (
            <div className={s.diskGrid}>
              {diskSpaces.map(disk => {
                const rawPct = Number.isFinite(disk.free_pct) ? disk.free_pct : 0
                const freePct = Math.min(100, Math.max(0, rawPct))
                const diskState = getDiskState(freePct)
                const label = disk.label?.trim()
                const sources = disk.sources ?? []
                return (
                  <div
                    key={disk.path}
                    className={clsx(
                      s.diskCard,
                      diskState === 'critical' && s.diskCardCrit,
                      diskState === 'warning' && s.diskCardWarn
                    )}
                  >
                    <div className={s.diskHeader}>
                      <div className={s.diskTitleGroup}>
                        <span className={s.diskLabel}>{label || disk.path}</span>
                        {label && <span className={s.diskPath}>{disk.path}</span>}
                      </div>
                      <div className={s.diskSources}>
                        {sources.map(src => (
                          <span
                            key={src}
                            className={clsx(
                              s.appTag,
                              src.toLowerCase() === 'radarr'
                                ? s.radarrTag
                                : src.toLowerCase() === 'sonarr'
                                  ? s.sonarrTag
                                  : s.badgeNeutral
                            )}
                          >
                            {formatSourceLabel(src)}
                          </span>
                        ))}
                      </div>
                    </div>
                    <div
                      className={s.diskTrack}
                      role="progressbar"
                      aria-valuenow={freePct}
                      aria-valuemin={0}
                      aria-valuemax={100}
                      aria-label={t('adminDiagnostics.diskGaugeAria', {
                        path: disk.path,
                        pct: freePct.toFixed(1),
                      })}
                    >
                      <div
                        className={clsx(
                          s.diskFill,
                          diskState === 'critical'
                            ? s.diskFillCrit
                            : diskState === 'warning'
                              ? s.diskFillWarn
                              : s.diskFillNormal
                        )}
                        style={{ width: `${freePct}%` }}
                      />
                    </div>
                    <div className={s.diskMeta}>
                      <span>
                        {t('adminDiagnostics.diskFree', {
                          free: formatBytes(disk.free_bytes, locale),
                          total: formatBytes(disk.total_bytes, locale),
                        })}
                      </span>
                      <div className={s.diskMetaRight}>
                        {diskState !== 'normal' && (
                          <span
                            className={clsx(
                              s.statusPill,
                              diskState === 'critical' ? s.badgeCrit : s.badgeWarn
                            )}
                          >
                            {diskState === 'critical'
                              ? t('adminDiagnostics.diskCritical')
                              : t('adminDiagnostics.diskWarning')}
                          </span>
                        )}
                        <span
                          className={clsx(
                            s.diskPct,
                            diskState === 'critical' && s.diskPctCrit,
                            diskState === 'warning' && s.diskPctWarn
                          )}
                        >
                          {freePct.toFixed(1)}%
                        </span>
                      </div>
                    </div>
                  </div>
                )
              })}
            </div>
          )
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
            {jobFeedback && (
              <div
                className={clsx(
                  s.jobFeedback,
                  jobFeedback.kind === 'success'
                    ? s.jobFeedbackSuccess
                    : jobFeedback.kind === 'warning'
                      ? s.jobFeedbackWarning
                      : s.jobFeedbackError
                )}
                role={jobFeedback.kind === 'success' ? 'status' : 'alert'}
              >
                {jobFeedback.message}
              </div>
            )}
            <div className={s.list}>
              {schedulerEntries.map(entry => {
                const isRunning = runningJobs.has(entry.name)
                const job = entry.record
                return (
                  <div key={entry.name} className={s.listRow}>
                    <div className={s.rowMain}>
                      <div className={s.jobHeaderLeft}>
                        <span className={s.rowTitle}>{entry.name}</span>
                        <span
                          className={clsx(
                            s.statusPill,
                            !job
                              ? s.badgeNeutral
                              : job.status === 'ok'
                                ? s.badgeOk
                                : job.status === 'error'
                                  ? s.badgeError
                                  : s.badgeNeutral
                          )}
                        >
                          {!job
                            ? t('adminDiagnostics.jobNeverRun')
                            : job.status === 'ok'
                              ? t('adminDiagnostics.jobOk')
                              : job.status === 'error'
                                ? t('adminDiagnostics.jobError')
                                : t('adminDiagnostics.jobSkipped')}
                        </span>
                      </div>
                      {entry.runnable && (
                        <button
                          type="button"
                          className={s.runJobBtn}
                          disabled={isRunning}
                          onClick={() => { void handleRunJob(entry.name) }}
                        >
                          {isRunning
                            ? t('adminDiagnostics.runningJob')
                            : t('adminDiagnostics.runJob')}
                        </button>
                      )}
                    </div>
                    {job && (
                      <div className={s.rowMeta}>
                        <span>{formatRelativeTime(job.last_run_at, locale)}</span>
                        <span>{job.duration_ms} ms</span>
                        {job.summary && <span>{job.summary}</span>}
                      </div>
                    )}
                    {job?.last_error && <p className={s.queueError}>{job.last_error}</p>}
                  </div>
                )
              })}
            </div>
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

      <ConfirmationDrawer
        open={queueTarget !== null}
        onClose={closeQueueRemove}
        onConfirm={handleConfirmQueueRemove}
        title={t('adminDiagnostics.queueRemoveTitle')}
        description={
          queueTarget
            ? t('adminDiagnostics.queueRemoveDesc', {
                title: queueTarget.title,
                app: queueTarget.app === 'radarr' ? 'Radarr' : 'Sonarr',
              })
            : undefined
        }
        confirmText={t('adminDiagnostics.queueRemoveConfirm')}
        isDangerous={true}
      >
        <div className={s.drawerOptions}>
          <label className={s.checkboxRow}>
            <input
              type="checkbox"
              className={s.checkbox}
              checked={removeFromClient}
              onChange={e => setRemoveFromClient(e.currentTarget.checked)}
            />
            <span>{t('adminDiagnostics.queueRemoveFromClient')}</span>
          </label>
          <label className={s.checkboxRow}>
            <input
              type="checkbox"
              className={s.checkbox}
              checked={blocklist}
              onChange={e => setBlocklist(e.currentTarget.checked)}
            />
            <span>{t('adminDiagnostics.queueBlocklist')}</span>
          </label>
          {queueActionError && (
            <div className={s.inlineError} role="alert">
              {queueActionError}
            </div>
          )}
        </div>
      </ConfirmationDrawer>
    </div>
  )
}
