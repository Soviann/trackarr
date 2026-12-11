import clsx from 'clsx'
import { useState, useEffect, useMemo, useRef } from 'preact/hooks'
import type { Title, TitleType, ArrTitleDetails, ArrSeasonDetails, ArrActivityResponse, ArrQueueItem } from '../types'
import { apiFetch } from '../api'
import { getName, getCoverUrl, formatBytes } from '../utils'
import { BottomSheet } from './BottomSheet'
import { TypeBadge } from './TypeBadge'
import { CoverPlaceholder, coverBackground } from './CoverPlaceholder'
import { useTranslation, type TranslationKey } from '../i18n'
import s from './ArrPushSheet.module.css'

interface RootFolder {
  id: number
  path: string
}

interface QualityProfile {
  id: number
  name: string
}

interface ArrSettings {
  radarr_std_monitored?: string
  radarr_std_search?: string
  radarr_std_root_folder?: string
  radarr_std_quality_profile?: string
  radarr_anime_monitored?: string
  radarr_anime_search?: string
  radarr_anime_root_folder?: string
  radarr_anime_quality_profile?: string
  sonarr_std_monitored?: string
  sonarr_std_search?: string
  sonarr_std_root_folder?: string
  sonarr_std_quality_profile?: string
  sonarr_anime_monitored?: string
  sonarr_anime_search?: string
  sonarr_anime_root_folder?: string
  sonarr_anime_quality_profile?: string
}

export interface ArrPushSheetProps {
  open: boolean
  onClose: () => void
  title: Title | null
  onSuccess?: (arrId: number) => void
  onUnlinked?: () => void
  onDeleted?: (opts?: { addImportExclusion: boolean }) => void
}

function getErrorMessage(err: unknown): string {
  if (err instanceof Error && err.message) return err.message
  if (typeof err === 'object' && err !== null && 'message' in err) {
    const msg = (err as { message: unknown }).message
    if (typeof msg === 'string' && msg.length > 0) return msg
  }
  return ''
}

function getSonarrStatusInfo(
  status: string | undefined,
  t: (key: TranslationKey) => string
): { label: string; badgeClass: string } {
  const normalized = status?.trim().toLowerCase() ?? ''
  switch (normalized) {
    case 'continuing':
      return { label: t('arrPush.sonarrStatusContinuing'), badgeClass: s.statusContinuing }
    case 'ended':
      return { label: t('arrPush.sonarrStatusEnded'), badgeClass: s.statusEnded }
    case 'upcoming':
      return { label: t('arrPush.sonarrStatusUpcoming'), badgeClass: s.statusUpcoming }
    case 'deleted':
      return { label: t('arrPush.sonarrStatusDeleted'), badgeClass: s.statusDeleted }
    default:
      return {
        label: status?.trim() ? status.trim() : t('arrPush.sonarrStatusUnknown'),
        badgeClass: s.statusNeutral,
      }
  }
}

export function ArrPushSheet({ open, onClose, title, onSuccess, onUnlinked, onDeleted }: ArrPushSheetProps) {
  const { t, locale } = useTranslation()
  const isRadarr = title?.type === 'movie'
  const app = isRadarr ? 'radarr' : 'sonarr'
  const appLabel = isRadarr ? 'Radarr' : 'Sonarr'
  const prefix = isRadarr
    ? (title?.is_anime ? 'radarr_anime' : 'radarr_std')
    : (title?.is_anime ? 'sonarr_anime' : 'sonarr_std')

  const hasRequiredID = isRadarr
    ? (title?.tmdb_id != null && title.tmdb_id > 0)
    : (title?.tvdb_id != null && title.tvdb_id > 0)

  const [loadingOptions, setLoadingOptions] = useState(false)
  const [rootFolders, setRootFolders] = useState<RootFolder[]>([])
  const [qualityProfiles, setQualityProfiles] = useState<QualityProfile[]>([])
  const [arrDetails, setArrDetails] = useState<ArrTitleDetails | null>(null)
  const [activeDownloads, setActiveDownloads] = useState<ArrQueueItem[]>([])
  const [staleMissing, setStaleMissing] = useState(false)

  const [monitored, setMonitored] = useState('true')
  const [search, setSearch] = useState('false')
  const [rootFolder, setRootFolder] = useState('')
  const [qualityProfile, setQualityProfile] = useState('')

  const [saving, setSaving] = useState(false)
  const [togglingSeason, setTogglingSeason] = useState<number | null>(null)
  const [searching, setSearching] = useState(false)
  const [searchSuccess, setSearchSuccess] = useState(false)
  const [confirmingDelete, setConfirmingDelete] = useState(false)
  const [addImportExclusion, setAddImportExclusion] = useState(true)
  const [deleting, setDeleting] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const sessionRef = useRef(0)

  useEffect(() => {
    sessionRef.current += 1
    if (!open || !title) {
      setLoadingOptions(false)
      setError(null)
      setStaleMissing(false)
      setArrDetails(null)
      setActiveDownloads([])
      setTogglingSeason(null)
      setSearching(false)
      setSearchSuccess(false)
      setConfirmingDelete(false)
      setAddImportExclusion(true)
      setDeleting(false)
      return
    }

    let cancelled = false
    setLoadingOptions(true)
    setError(null)
    setStaleMissing(false)
    setArrDetails(null)
    setActiveDownloads([])
    setTogglingSeason(null)
    setSearching(false)
    setSearchSuccess(false)
    setConfirmingDelete(false)
    setAddImportExclusion(true)
    setDeleting(false)

    Promise.all([
      apiFetch<ArrSettings>('/admin/arr').catch(() => ({} as ArrSettings)),
      apiFetch<RootFolder[]>(`/arr/${app}/rootfolder`).catch(() => [] as RootFolder[]),
      apiFetch<QualityProfile[]>(`/arr/${app}/qualityprofile`).catch(() => [] as QualityProfile[]),
      apiFetch<ArrTitleDetails>(`/arr/title/${title.id}`).catch(() => null),
      apiFetch<ArrActivityResponse>('/arr/activity').catch(() => null),
    ]).then(([settings, rfList, qpList, liveDetails, activity]) => {
      if (cancelled) return
      setRootFolders(rfList)
      setQualityProfiles(qpList)
      setArrDetails(liveDetails)
      setActiveDownloads((activity?.queue ?? []).filter(item => item.title_id === title.id))

      if (liveDetails?.exists) {
        setMonitored(liveDetails.monitored ? 'true' : 'false')
        if (liveDetails.quality_profile_id > 0) {
          setQualityProfile(String(liveDetails.quality_profile_id))
        } else {
          setQualityProfile(qpList.length > 0 ? String(qpList[0].id) : '')
        }
        if (liveDetails.root_folder_path) {
          setRootFolder(liveDetails.root_folder_path)
        } else {
          setRootFolder(rfList.length > 0 ? rfList[0].path : '')
        }
      } else {
        if ((!isRadarr && title.sonarr_id != null) || (isRadarr && title.radarr_id != null)) {
          setStaleMissing(true)
          onUnlinked?.()
        }
        const settingsMap = settings as Record<string, string | undefined>
        const defMonitored = settingsMap[`${prefix}_monitored`] || 'true'
        const defSearch = settingsMap[`${prefix}_search`] || 'false'
        const defRoot = settingsMap[`${prefix}_root_folder`] || (rfList.length > 0 ? rfList[0].path : '')
        const defQuality = settingsMap[`${prefix}_quality_profile`] || (qpList.length > 0 ? String(qpList[0].id) : '')

        setMonitored(defMonitored)
        setSearch(defSearch)
        setRootFolder(defRoot)
        setQualityProfile(defQuality)
      }
      setLoadingOptions(false)
    }).catch((err: unknown) => {
      if (cancelled) return
      setError(getErrorMessage(err) || t('arrPush.errorUpdating', { app: appLabel }))
      setLoadingOptions(false)
    })

    return () => {
      cancelled = true
    }
  }, [open, app, prefix, title?.id])

  const sortedSeasons = useMemo(
    () => [...(arrDetails?.seasons ?? [])].sort((a, b) => a.season_number - b.season_number),
    [arrDetails?.seasons]
  )

  if (!title) return null

  const handleSave = async () => {
    if (!hasRequiredID) return
    if (!rootFolder || !qualityProfile) {
      setError(t('arrPush.selectFolderAndProfile'))
      return
    }

    const session = sessionRef.current
    setSaving(true)
    setSearchSuccess(false)
    setError(null)

    try {
      const isExisting = arrDetails?.exists
      const endpoint = isExisting ? `/arr/title/${title.id}` : `/arr/push/${title.id}`
      const method = isExisting ? 'PUT' : 'POST'

      const res = await apiFetch<{ status?: string; arr_id?: number }>(endpoint, {
        method,
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          monitored: monitored === 'true',
          search: search === 'true',
          root_folder: rootFolder,
          quality_profile: parseInt(qualityProfile, 10),
        }),
      })
      if (sessionRef.current !== session) return
      const finalID = res.arr_id ?? arrDetails?.arr_id ?? 0
      onSuccess?.(finalID)
      onClose()
    } catch (err: unknown) {
      if (sessionRef.current !== session) return
      setError(getErrorMessage(err) || t('arrPush.errorUpdating', { app: appLabel }))
    } finally {
      if (sessionRef.current === session) {
        setSaving(false)
      }
    }
  }

  const handleToggleSeason = async (season: ArrSeasonDetails) => {
    if (togglingSeason !== null || deleting || saving || loadingOptions) return
    const session = sessionRef.current
    setTogglingSeason(season.season_number)
    setSearchSuccess(false)
    setError(null)

    try {
      const updated = await apiFetch<ArrTitleDetails>(
        `/arr/title/${title.id}/seasons/${season.season_number}`,
        {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ monitored: !season.monitored }),
        }
      )
      if (sessionRef.current !== session) return
      setArrDetails(updated)
    } catch (err: unknown) {
      if (sessionRef.current !== session) return
      setError(getErrorMessage(err) || t('arrPush.errorSeasonMonitoring'))
    } finally {
      if (sessionRef.current === session) {
        setTogglingSeason(null)
      }
    }
  }

  const handleSearchNow = async () => {
    if (searching || deleting || saving || loadingOptions) return
    const session = sessionRef.current
    setSearching(true)
    setSearchSuccess(false)
    setError(null)

    try {
      await apiFetch<{ status?: string }>(`/arr/title/${title.id}/search`, {
        method: 'POST',
      })
      if (sessionRef.current !== session) return
      setSearchSuccess(true)
    } catch (err: unknown) {
      if (sessionRef.current !== session) return
      setError(getErrorMessage(err) || t('arrPush.errorSearching', { app: appLabel }))
    } finally {
      if (sessionRef.current === session) {
        setSearching(false)
      }
    }
  }

  const handleDeleteConfirm = async () => {
    if (deleting) return
    const session = sessionRef.current
    setDeleting(true)
    setError(null)

    try {
      await apiFetch<{ status?: string }>(`/arr/title/${title.id}`, {
        method: 'DELETE',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          delete_files: true,
          add_import_exclusion: addImportExclusion,
        }),
      })
      if (sessionRef.current !== session) return
      if (onDeleted) {
        onDeleted({ addImportExclusion })
      } else {
        onUnlinked?.()
      }
      onClose()
    } catch (err: unknown) {
      if (sessionRef.current !== session) return
      setError(getErrorMessage(err) || t('arrPush.errorDeleting', { app: appLabel }))
    } finally {
      if (sessionRef.current === session) {
        setDeleting(false)
      }
    }
  }

  const name = getName(title)
  const coverUrl = getCoverUrl(title.cover_url)
  const isLinked = Boolean(arrDetails ? arrDetails.exists : (!staleMissing && ((!isRadarr && title.sonarr_id != null) || (isRadarr && title.radarr_id != null))))
  const isStaleMissing = staleMissing || Boolean(arrDetails && !arrDetails.exists && ((!isRadarr && title.sonarr_id != null) || (isRadarr && title.radarr_id != null)))
  const isPreviouslyDeleted = !isRadarr && !isLinked && Boolean(title.sonarr_deleted_at)
  const isLinkedSeries = !isRadarr && arrDetails?.exists === true
  const canDeleteFromArr = arrDetails?.exists === true

  const hasTopLevelCounts = arrDetails?.episode_file_count != null || arrDetails?.total_episode_count != null
  const downloadedEpisodes = hasTopLevelCounts
    ? (arrDetails?.episode_file_count ?? 0)
    : sortedSeasons.reduce((sum, item) => sum + item.episode_file_count, 0)
  const totalEpisodesCount = hasTopLevelCounts
    ? (arrDetails?.total_episode_count ?? 0)
    : sortedSeasons.reduce((sum, item) => sum + item.total_episode_count, 0)
  const sizeOnDisk = arrDetails?.size_on_disk ?? sortedSeasons.reduce((sum, item) => sum + item.size_on_disk, 0)
  const statusInfo = getSonarrStatusInfo(arrDetails?.status, t)

  return (
    <BottomSheet
      open={open}
      onClose={() => {
        if (!deleting) onClose()
      }}
      ariaLabel={
        confirmingDelete
          ? t('arrPush.deleteConfirmTitle', { title: name, app: appLabel })
          : (isLinked ? t('arrPush.manageInApp', { app: appLabel }) : t('arrPush.sendToApp', { app: appLabel }))
      }
    >
      <div className={s.sheet}>
        {/* Header with Poster & Essential info */}
        <div className={s.header}>
          <div
            className={s.posterWrap}
            style={{ background: coverBackground(coverUrl, title.type) }}
          >
            {coverUrl ? (
              <div
                className={s.poster}
                style={{ backgroundImage: `url(${coverUrl})` }}
              />
            ) : (
              <CoverPlaceholder type={title.type as TitleType} iconSize="24px" />
            )}
          </div>

          <div className={s.headerInfo}>
            <h2 className={s.title}>{name}</h2>
            <div className={s.badgesRow}>
              {title.year > 0 && <span className={s.year}>{title.year}</span>}
              <TypeBadge type={title.type as TitleType} size="sm" />
              <span className={clsx(s.serviceBadge, isRadarr ? s.radarrBadge : s.sonarrBadge)}>
                {isLinked ? t('arrPush.linked') : appLabel}
              </span>
            </div>
            {arrDetails?.web_url && (
              <a
                href={arrDetails.web_url}
                target="_blank"
                rel="noopener noreferrer"
                className={s.webLink}
              >
                <span>{t('arrPush.openInApp', { app: appLabel })}</span>
                <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                  <path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6" />
                  <polyline points="15 3 21 3 21 9" />
                  <line x1="10" y1="14" x2="21" y2="3" />
                </svg>
              </a>
            )}
          </div>
        </div>

        {activeDownloads.length > 0 && (
          <div className={s.downloadBanner} role="status">
            <div className={s.downloadBannerHeader}>
              <span>{t('arrPush.activeDownloadTitle')}</span>
              <span>{activeDownloads[0].progress_percent.toFixed(0)}%</span>
            </div>
            {activeDownloads.map(dl => (
              <div key={`${dl.app}-${dl.id}`} className={s.downloadItem}>
                <div className={s.progressTrack}>
                  <div className={s.progressFill} style={{ width: `${Math.min(100, Math.max(0, dl.progress_percent))}%` }} />
                </div>
                <div className={s.downloadMeta}>
                  <span>
                    {dl.season_number != null && dl.episode_number != null
                      ? `S${String(dl.season_number).padStart(2, '0')}E${String(dl.episode_number).padStart(2, '0')} • `
                      : ''}
                    {formatBytes(dl.size_bytes - dl.size_left_bytes, locale)} / {formatBytes(dl.size_bytes, locale)}
                  </span>
                  {dl.time_left && <span>{t('arrPush.activeDownloadRemaining', { time: dl.time_left })}</span>}
                </div>
              </div>
            ))}
          </div>
        )}

        {confirmingDelete ? (
          <div className={s.confirmSection}>
            <div className={s.confirmWarning}>
              <div className={s.confirmHeader}>
                <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" className={s.confirmIcon} aria-hidden="true">
                  <path d="M10.29 3.86L1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z" />
                  <line x1="12" y1="9" x2="12" y2="13" />
                  <line x1="12" y1="17" x2="12.01" y2="17" />
                </svg>
                <h3 className={s.confirmTitle}>{t('arrPush.deleteConfirmTitle', { title: name, app: appLabel })}</h3>
              </div>
              <p className={s.confirmDesc}>
                {t(isRadarr ? 'arrPush.deleteConfirmDescMovie' : 'arrPush.deleteConfirmDescSeries')}
              </p>
            </div>

            {!isRadarr && (
              <div className={s.metricsGrid}>
                <div className={s.metricCard}>
                  <span className={s.metricLabel}>{t('arrPush.sonarrStatusLabel')}</span>
                  <span className={clsx(s.statusPill, statusInfo.badgeClass)}>{statusInfo.label}</span>
                </div>
                <div className={s.metricCard}>
                  <span className={s.metricLabel}>{t('arrPush.downloadedEpisodes')}</span>
                  <span className={s.metricValue}>{downloadedEpisodes} / {totalEpisodesCount}</span>
                </div>
                <div className={s.metricCard}>
                  <span className={s.metricLabel}>{t('arrPush.sizeOnDisk')}</span>
                  <span className={s.metricValue}>{formatBytes(sizeOnDisk, locale)}</span>
                </div>
              </div>
            )}

            {error && (
              <div className={s.errorBanner} role="alert">
                {error}
              </div>
            )}

            <label htmlFor="arr-add-import-exclusion" className={s.checkboxContainer}>
              <input
                id="arr-add-import-exclusion"
                type="checkbox"
                className={s.checkbox}
                checked={addImportExclusion}
                disabled={deleting}
                onChange={e => setAddImportExclusion((e.target as HTMLInputElement).checked)}
              />
              <span className={s.checkboxText}>{t('arrPush.addImportExclusion', { app: appLabel })}</span>
            </label>

            <div className={s.confirmActions}>
              <button
                type="button"
                className={s.btnCancel}
                onClick={() => {
                  setError(null)
                  setConfirmingDelete(false)
                }}
                disabled={deleting}
              >
                {t('common.cancel')}
              </button>
              <button
                type="button"
                className={s.btnConfirmDanger}
                onClick={() => void handleDeleteConfirm()}
                disabled={deleting}
              >
                {deleting ? t('arrPush.deleting') : t('arrPush.confirmDelete')}
              </button>
            </div>
          </div>
        ) : (
          <>
            {/* Error / Warning notices */}
            {!hasRequiredID && (
              <div className={s.warningBox}>
                <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                  <circle cx="12" cy="12" r="10" />
                  <line x1="12" y1="8" x2="12" y2="12" />
                  <line x1="12" y1="16" x2="12.01" y2="16" />
                </svg>
                <span>
                  {t('arrPush.missingIdWarning', { idType: isRadarr ? 'TMDB' : 'TVDB', app: appLabel })}
                </span>
              </div>
            )}

            {isStaleMissing && (
              <div className={s.warningBox}>
                <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                  <circle cx="12" cy="12" r="10" />
                  <line x1="12" y1="8" x2="12" y2="12" />
                  <line x1="12" y1="16" x2="12.01" y2="16" />
                </svg>
                <span>
                  {t('arrPush.staleEntryNotice', { app: appLabel })}
                </span>
              </div>
            )}

            {isPreviouslyDeleted && (
              <div className={s.warningBox}>
                <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                  <circle cx="12" cy="12" r="10" />
                  <line x1="12" y1="8" x2="12" y2="12" />
                  <line x1="12" y1="16" x2="12.01" y2="16" />
                </svg>
                <span>
                  {t('arrPush.previouslyDeletedNotice')}
                </span>
              </div>
            )}

            {error && (
              <div className={s.errorBanner} role="alert">
                {error}
              </div>
            )}

            {/* Sonarr Season Monitoring Chips */}
            {isLinkedSeries && sortedSeasons.length > 0 && (
              <div className={s.section}>
                <div className={s.seasonsHeader}>
                  <div className={s.sectionLabel}>{t('arrPush.seasons')}</div>
                  {(totalEpisodesCount > 0 || downloadedEpisodes > 0) && (
                    <span className={s.seasonsSummary}>
                      {downloadedEpisodes}/{totalEpisodesCount}
                    </span>
                  )}
                </div>
                <div className={s.seasonsGrid}>
                  {sortedSeasons.map(season => {
                    const seasonLabel = season.season_number === 0
                      ? t('arrPush.seasonSpecials')
                      : t('arrPush.seasonShort', { season: season.season_number })
                    const ariaLabel = t(
                      season.monitored ? 'arrPush.seasonMonitoredLabel' : 'arrPush.seasonUnmonitoredLabel',
                      {
                        season: seasonLabel,
                        downloaded: season.episode_file_count,
                        total: season.total_episode_count,
                      }
                    )

                    return (
                      <button
                        key={season.season_number}
                        type="button"
                        className={clsx(
                          s.seasonChip,
                          season.monitored ? s.seasonChipMonitored : s.seasonChipUnmonitored,
                          togglingSeason === season.season_number && s.seasonChipBusy
                        )}
                        aria-pressed={season.monitored}
                        aria-label={ariaLabel}
                        disabled={togglingSeason !== null || loadingOptions || saving || deleting || searching}
                        onClick={() => void handleToggleSeason(season)}
                      >
                        <svg
                          width="13"
                          height="13"
                          viewBox="0 0 24 24"
                          fill={season.monitored ? 'currentColor' : 'none'}
                          stroke="currentColor"
                          stroke-width="2"
                          stroke-linecap="round"
                          stroke-linejoin="round"
                          className={s.seasonIcon}
                          aria-hidden="true"
                        >
                          <path d="M19 21l-7-5-7 5V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2z" />
                        </svg>
                        <span className={s.seasonName}>{seasonLabel}</span>
                        <span className={s.seasonCount}>
                          {season.episode_file_count}/{season.total_episode_count}
                        </span>
                      </button>
                    )
                  })}
                </div>
              </div>
            )}

            {/* Configuration Options */}
            <div className={s.section}>
              <div className={s.sectionLabel}>{t('arrPush.appOptions', { app: appLabel })}</div>

              <div className={s.formGrid}>
                <div className={s.formGroup}>
                  <label htmlFor="arr-root-folder" className={s.formLabel}>{t('arrPush.rootFolder')}</label>
                  <select
                    id="arr-root-folder"
                    name="root_folder"
                    className={s.select}
                    value={rootFolder}
                    disabled={loadingOptions || saving || togglingSeason !== null || searching}
                    onChange={e => setRootFolder((e.target as HTMLSelectElement).value)}
                  >
                    {rootFolders.length === 0 && <option value="">{rootFolder || t('arrPush.noFolders')}</option>}
                    {rootFolders.map(rf => (
                      <option key={rf.id} value={rf.path}>{rf.path}</option>
                    ))}
                  </select>
                </div>

                <div className={s.formGroup}>
                  <label htmlFor="arr-quality-profile" className={s.formLabel}>{t('arrPush.qualityProfile')}</label>
                  <select
                    id="arr-quality-profile"
                    name="quality_profile"
                    className={s.select}
                    value={qualityProfile}
                    disabled={loadingOptions || saving || togglingSeason !== null || searching}
                    onChange={e => setQualityProfile((e.target as HTMLSelectElement).value)}
                  >
                    {qualityProfiles.length === 0 && <option value="">{t('arrPush.noProfiles')}</option>}
                    {qualityProfiles.map(qp => (
                      <option key={qp.id} value={qp.id}>{qp.name}</option>
                    ))}
                  </select>
                </div>

                <div className={s.formGroup}>
                  <label htmlFor="arr-monitored" className={s.formLabel}>{t('arrPush.monitored')}</label>
                  <select
                    id="arr-monitored"
                    name="monitored"
                    className={s.select}
                    value={monitored}
                    disabled={loadingOptions || saving || togglingSeason !== null || searching}
                    onChange={e => setMonitored((e.target as HTMLSelectElement).value)}
                  >
                    <option value="true">{t('common.yes')}</option>
                    <option value="false">{t('common.no')}</option>
                  </select>
                </div>

                <div className={s.formGroup}>
                  <label htmlFor="arr-search" className={s.formLabel}>{t('arrPush.searchForMissing')}</label>
                  <select
                    id="arr-search"
                    name="search"
                    className={s.select}
                    value={search}
                    disabled={loadingOptions || saving || togglingSeason !== null || searching}
                    onChange={e => setSearch((e.target as HTMLSelectElement).value)}
                  >
                    <option value="false">{t('common.no')}</option>
                    <option value="true">{t('common.yes')}</option>
                  </select>
                </div>
              </div>
            </div>

            {/* Primary & Destructive Actions */}
            <div className={s.actionWrap}>
              <button
                type="button"
                className={clsx(s.btnPush, isRadarr ? s.btnRadarr : s.btnSonarr)}
                onClick={() => void handleSave()}
                disabled={!hasRequiredID || saving || loadingOptions || togglingSeason !== null || searching || !rootFolder || !qualityProfile}
              >
                {saving ? (
                  t('arrPush.saving')
                ) : isLinked ? (
                  <>
                    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                      <path d="M19 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h11l5 5v11a2 2 0 0 1-2 2z" />
                      <polyline points="17 21 17 13 7 13 7 21" />
                      <polyline points="7 3 7 8 15 8" />
                    </svg>
                    {t('arrPush.updateInApp', { app: appLabel })}
                  </>
                ) : isPreviouslyDeleted ? (
                  <>
                    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                      <polyline points="1 4 1 10 7 10" />
                      <path d="M3.51 15a9 9 0 1 0 2.13-9.36L1 10" />
                    </svg>
                    {t('arrPush.readdToSonarr')}
                  </>
                ) : (
                  <>
                    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                      <line x1="22" y1="2" x2="11" y2="13" />
                      <polygon points="22 2 15 22 11 13 2 9 22 2" />
                    </svg>
                    {t('arrPush.sendToApp', { app: appLabel })}
                  </>
                )}
              </button>

              {isLinkedSeries && (
                <>
                  <button
                    type="button"
                    className={s.btnSearch}
                    onClick={() => void handleSearchNow()}
                    disabled={searching || saving || loadingOptions || deleting || togglingSeason !== null}
                  >
                    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                      <circle cx="11" cy="11" r="8" />
                      <line x1="21" y1="21" x2="16.65" y2="16.65" />
                    </svg>
                    {searching ? t('arrPush.searchingNow') : t('arrPush.searchNow')}
                  </button>
                  {searchSuccess && (
                    <div className={s.successBanner} role="status">
                      <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                        <polyline points="20 6 9 17 4 12" />
                      </svg>
                      <span>{t('arrPush.searchTriggered', { app: appLabel })}</span>
                    </div>
                  )}
                </>
              )}

              {canDeleteFromArr && (
                <button
                  type="button"
                  className={s.btnDelete}
                  onClick={() => {
                    setError(null)
                    setSearchSuccess(false)
                    setAddImportExclusion(true)
                    setConfirmingDelete(true)
                  }}
                  disabled={saving || loadingOptions || togglingSeason !== null || searching}
                >
                  <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <polyline points="3 6 5 6 21 6" />
                    <path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" />
                    <line x1="10" y1="11" x2="10" y2="17" />
                    <line x1="14" y1="11" x2="14" y2="17" />
                  </svg>
                  {t('arrPush.deleteFromApp', { app: appLabel })}
                </button>
              )}
            </div>
          </>
        )}
      </div>
    </BottomSheet>
  )
}
