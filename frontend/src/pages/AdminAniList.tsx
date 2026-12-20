import type { JSX } from 'preact'
import { useState } from 'preact/hooks'
import clsx from 'clsx'
import { useApi } from '../hooks/useApi'
import { ApiError, apiFetch } from '../api'
import { routeTo } from '../routes'
import { PullToRefresh } from '../components/PullToRefresh'
import { ConfirmationDrawer } from '../components/ConfirmationDrawer'
import { AdminHeader } from '../components/AdminHeader'
import { BottomSheet } from '../components/BottomSheet'
import { useTranslation, type TranslationKey } from '../i18n'
import type {
  AniListCoverage,
  AniListInboundSummary,
  AniListPushAllSummary,
  Settings,
} from '../types'
import s from './AdminAniList.module.css'

const STATUS_LABEL_KEYS = new Map<string, TranslationKey>([
  ['plan_to_watch', 'status.planToWatch'],
  ['watching', 'status.watching'],
  ['completed', 'status.completed'],
  ['dropped', 'status.dropped'],
])

export function AdminAniList({ path }: { path?: string }): JSX.Element {
  const { t } = useTranslation()
  const { data: settings, mutate: refetch } = useApi<Settings>('/settings')
  const {
    data: coverage,
    error: coverageError,
    mutate: refetchCoverage,
  } = useApi<AniListCoverage>('/admin/anilist/coverage')

  const [busy, setBusy] = useState(false)
  const [confirmDisconnectOpen, setConfirmDisconnectOpen] = useState(false)
  const [pushingAll, setPushingAll] = useState(false)
  const [pushResult, setPushResult] = useState<AniListPushAllSummary | null>(null)
  const [previewingInbound, setPreviewingInbound] = useState(false)
  const [executingInbound, setExecutingInbound] = useState(false)
  const [inboundPreview, setInboundPreview] = useState<AniListInboundSummary | null>(null)
  const [inboundResult, setInboundResult] = useState<AniListInboundSummary | null>(null)
  const [errorMsg, setErrorMsg] = useState<string | null>(null)

  const handleRefresh = async () => {
    await Promise.all([refetch(), refetchCoverage()])
  }

  const handleConnect = () => {
    window.location.href = '/api/anilist/auth'
  }

  const handleDisconnect = async () => {
    if (busy) return
    setBusy(true)
    try {
      await apiFetch('/anilist/token', { method: 'DELETE' })
      refetch()
    } finally {
      setBusy(false)
    }
  }

  const handleSyncError = (err: unknown) => {
    if (err instanceof ApiError && err.status === 409) {
      refetch()
    }
    setErrorMsg(err instanceof Error ? err.message : String(err))
  }

  const handlePushAll = async () => {
    if (pushingAll || previewingInbound || executingInbound) return
    setPushingAll(true)
    setPushResult(null)
    setErrorMsg(null)
    try {
      const res = await apiFetch<AniListPushAllSummary>('/admin/anilist/push-all', {
        method: 'POST',
      })
      setPushResult(res)
    } catch (err: unknown) {
      handleSyncError(err)
    } finally {
      setPushingAll(false)
    }
  }

  const handlePreviewInbound = async () => {
    if (pushingAll || previewingInbound || executingInbound) return
    setPreviewingInbound(true)
    setInboundResult(null)
    setErrorMsg(null)
    try {
      const res = await apiFetch<AniListInboundSummary>('/admin/anilist/sync-inbound', {
        method: 'POST',
        body: JSON.stringify({ dry_run: true }),
      })
      setInboundPreview(res)
    } catch (err: unknown) {
      handleSyncError(err)
    } finally {
      setPreviewingInbound(false)
    }
  }

  const closeInboundPreview = () => {
    if (executingInbound) return
    setInboundPreview(null)
  }

  const handleConfirmInbound = async () => {
    if (!inboundPreview || executingInbound) return
    setExecutingInbound(true)
    setErrorMsg(null)
    try {
      const res = await apiFetch<AniListInboundSummary>('/admin/anilist/sync-inbound', {
        method: 'POST',
        body: JSON.stringify({ dry_run: false }),
      })
      setInboundPreview(null)
      setInboundResult(res)
      refetch()
      refetchCoverage()
    } catch (err: unknown) {
      setInboundPreview(null)
      handleSyncError(err)
    } finally {
      setExecutingInbound(false)
    }
  }

  const formatStatusChange = (raw: string): string => {
    const parts = raw.split(' -> ')
    if (parts.length !== 2) return raw
    const fromKey = STATUS_LABEL_KEYS.get(parts[0])
    const toKey = STATUS_LABEL_KEYS.get(parts[1])
    const fromLabel = fromKey ? t(fromKey) : parts[0]
    const toLabel = toKey ? t(toKey) : parts[1]
    return `${fromLabel} → ${toLabel}`
  }

  const connected = settings?.anilist_connected === true
  const tokenInvalid = settings?.anilist_token_invalid === true
  const syncDisabled = !connected || tokenInvalid || busy || pushingAll || previewingInbound || executingInbound

  const hasInboundChanges = Boolean(
    inboundPreview &&
      (inboundPreview.movies_created > 0 ||
        inboundPreview.movies_updated > 0 ||
        inboundPreview.series_created > 0 ||
        inboundPreview.episodes_marked > 0 ||
        inboundPreview.ratings_added > 0 ||
        inboundPreview.preview_items.length > 0)
  )

  const allMapped = Boolean(
    coverage &&
      coverage.missing_seasons_count === 0 &&
      coverage.missing_movies_count === 0 &&
      coverage.missing_seasons.length === 0 &&
      coverage.missing_movies.length === 0
  )

  return (
    <PullToRefresh onRefresh={handleRefresh} disabled={inboundPreview !== null}>
      <div className={s.page}>
        <AdminHeader title={t('adminAniList.title')} />

        {tokenInvalid && (
          <div className={s.reconnectBanner} role="alert">
            <div>
              <strong>{t('adminAniList.expiredTitle')}</strong>
              <p>{t('adminAniList.expiredDesc')}</p>
            </div>
            <a className={s.reconnectButton} href="/api/anilist/auth">{t('adminAniList.reconnect')}</a>
          </div>
        )}

        {!settings && <div className={s.loading}>{t('common.loading')}</div>}

        {settings && (
          <div className={s.list}>
            <div className={s.item}>
              <div className={s.itemInfo}>
                <div className={s.itemLabel}>{t('adminAniList.connectionLabel')}</div>
                <div className={s.itemDesc}>
                  {connected ? t('adminAniList.connectedDesc') : t('adminAniList.notConnectedDesc')}
                </div>
              </div>
              <span className={connected ? s.statusOn : s.statusOff}>
                {connected ? t('adminAniList.connected') : t('adminAniList.notConnected')}
              </span>
            </div>

            <div className={s.actions}>
              {connected ? (
                <button
                  type="button"
                  className={s.dangerBtn}
                  onClick={() => setConfirmDisconnectOpen(true)}
                  disabled={busy || pushingAll || previewingInbound || executingInbound}
                >
                  {busy ? t('adminAniList.disconnecting') : t('adminAniList.disconnect')}
                </button>
              ) : (
                <button
                  type="button"
                  className={s.primaryBtn}
                  onClick={handleConnect}
                  disabled={busy}
                >
                  {t('adminAniList.connect')}
                </button>
              )}
            </div>

            <section className={s.card} aria-label={t('adminAniList.coverageTitle')}>
              <div className={s.cardHeader}>
                <h2 className={s.cardTitle}>{t('adminAniList.coverageTitle')}</h2>
                <p className={s.cardDesc}>{t('adminAniList.coverageDesc')}</p>
              </div>

              {coverageError && (
                <div className={s.alertError} role="alert">
                  {t('adminAniList.coverageLoadError')}
                </div>
              )}

              {!coverage && !coverageError && (
                <div className={s.cardDesc}>{t('common.loading')}</div>
              )}

              {coverage && (
                <>
                  <div className={s.coverageGrid}>
                    <div className={s.coverageStatCard}>
                      <span className={clsx(s.coverageStatNum, s.coverageStatOk)}>
                        {coverage.mapped_anime_count}
                      </span>
                      <span className={s.coverageStatLabel}>
                        {t('adminAniList.coverageMappedAnime')}
                      </span>
                    </div>
                    <div className={s.coverageStatCard}>
                      <span
                        className={clsx(
                          s.coverageStatNum,
                          coverage.missing_seasons_count > 0 ? s.coverageStatWarn : s.coverageStatOk
                        )}
                      >
                        {coverage.missing_seasons_count}
                      </span>
                      <span className={s.coverageStatLabel}>
                        {t('adminAniList.coverageMissingSeasons')}
                      </span>
                    </div>
                    <div className={s.coverageStatCard}>
                      <span
                        className={clsx(
                          s.coverageStatNum,
                          coverage.missing_movies_count > 0 ? s.coverageStatWarn : s.coverageStatOk
                        )}
                      >
                        {coverage.missing_movies_count}
                      </span>
                      <span className={s.coverageStatLabel}>
                        {t('adminAniList.coverageMissingMovies')}
                      </span>
                    </div>
                  </div>

                  {allMapped ? (
                    <div className={s.coverageAllMapped}>{t('adminAniList.coverageAllMapped')}</div>
                  ) : (
                    <>
                      {coverage.missing_seasons.length > 0 && (
                        <div className={s.coverageGroup}>
                          <div className={s.coverageGroupTitle}>
                            {t('adminAniList.coverageMissingSeasonsTitle', {
                              count: coverage.missing_seasons_count,
                            })}
                          </div>
                          <div className={s.coverageList}>
                            {coverage.missing_seasons.map((item) => (
                              <a
                                key={`${item.title_id}-${item.season_id}`}
                                href={routeTo.title(item.title_id)}
                                className={s.coverageRow}
                              >
                                <div className={s.coverageRowInfo}>
                                  <span className={s.coverageRowName}>{item.title_name}</span>
                                  {item.year > 0 && (
                                    <span className={s.coverageRowYear}>({item.year})</span>
                                  )}
                                </div>
                                <span className={s.coverageBadge}>
                                  {t('adminAniList.coverageSeasonBadge', {
                                    number: item.season_number,
                                  })}
                                </span>
                              </a>
                            ))}
                          </div>
                          {coverage.missing_seasons_count > coverage.missing_seasons.length && (
                            <div className={s.coverageHint}>
                              {t('adminAniList.coverageTruncatedHint', {
                                shown: coverage.missing_seasons.length,
                                total: coverage.missing_seasons_count,
                              })}
                            </div>
                          )}
                        </div>
                      )}

                      {coverage.missing_movies.length > 0 && (
                        <div className={s.coverageGroup}>
                          <div className={s.coverageGroupTitle}>
                            {t('adminAniList.coverageMissingMoviesTitle', {
                              count: coverage.missing_movies_count,
                            })}
                          </div>
                          <div className={s.coverageList}>
                            {coverage.missing_movies.map((item) => (
                              <a
                                key={item.title_id}
                                href={routeTo.title(item.title_id)}
                                className={s.coverageRow}
                              >
                                <div className={s.coverageRowInfo}>
                                  <span className={s.coverageRowName}>{item.title_name}</span>
                                  {item.year > 0 && (
                                    <span className={s.coverageRowYear}>({item.year})</span>
                                  )}
                                </div>
                              </a>
                            ))}
                          </div>
                          {coverage.missing_movies_count > coverage.missing_movies.length && (
                            <div className={s.coverageHint}>
                              {t('adminAniList.coverageTruncatedHint', {
                                shown: coverage.missing_movies.length,
                                total: coverage.missing_movies_count,
                              })}
                            </div>
                          )}
                        </div>
                      )}
                    </>
                  )}
                </>
              )}
            </section>

            <section className={s.card} aria-label={t('adminAniList.syncActionsTitle')}>
              <div className={s.cardHeader}>
                <h2 className={s.cardTitle}>{t('adminAniList.syncActionsTitle')}</h2>
                <p className={s.cardDesc}>{t('adminAniList.syncActionsDesc')}</p>
              </div>

              <div className={s.syncBtnRow}>
                <button
                  type="button"
                  className={s.primaryBtn}
                  onClick={() => void handlePushAll()}
                  disabled={syncDisabled}
                >
                  {pushingAll ? t('adminAniList.pushingAll') : t('adminAniList.pushAllBtn')}
                </button>
                <button
                  type="button"
                  className={s.secondaryBtn}
                  onClick={() => void handlePreviewInbound()}
                  disabled={syncDisabled}
                >
                  {previewingInbound
                    ? t('adminAniList.previewingInbound')
                    : t('adminAniList.inboundBtn')}
                </button>
              </div>

              {errorMsg && (
                <div className={s.alertError} role="alert">
                  {errorMsg}
                </div>
              )}

              {pushResult && (
                <div className={s.alertSuccess} role="status">
                  {t('adminAniList.pushAllSummary', {
                    totalQueued: pushResult.total_queued,
                    seasonsQueued: pushResult.seasons_queued,
                    moviesQueued: pushResult.movies_queued,
                    totalSkipped: pushResult.total_skipped,
                    seasonsSkipped: pushResult.seasons_skipped,
                    moviesSkipped: pushResult.movies_skipped,
                  })}
                </div>
              )}

              {inboundResult && (
                <div className={s.alertSuccess} role="status">
                  {t('adminAniList.inboundSummary', {
                    moviesCreated: inboundResult.movies_created,
                    moviesUpdated: inboundResult.movies_updated,
                    moviesSkipped: inboundResult.movies_skipped,
                    seriesCreated: inboundResult.series_created,
                    episodesMarked: inboundResult.episodes_marked,
                    episodesSkipped: inboundResult.episodes_skipped,
                    ratingsAdded: inboundResult.ratings_added,
                    errors: inboundResult.errors,
                  })}
                </div>
              )}
            </section>
          </div>
        )}

        <BottomSheet
          open={inboundPreview !== null}
          onClose={closeInboundPreview}
          ariaLabel={t('adminAniList.inboundPreviewTitle')}
        >
          {inboundPreview && (
            <div className={s.previewSheet}>
              <div className={s.previewTitle}>{t('adminAniList.inboundPreviewTitle')}</div>
              <div className={s.previewDesc}>{t('adminAniList.inboundPreviewDesc')}</div>

              <div className={s.previewGrid}>
                <div className={s.previewStatCard}>
                  <span className={s.previewStatNum}>{inboundPreview.fetched}</span>
                  <span className={s.previewStatLabel}>{t('adminAniList.inboundFetched')}</span>
                </div>
                <div className={s.previewStatCard}>
                  <span className={clsx(s.previewStatNum, s.previewStatCreated)}>
                    {inboundPreview.movies_created}
                  </span>
                  <span className={s.previewStatLabel}>
                    {t('adminAniList.inboundMoviesCreated')}
                  </span>
                </div>
                <div className={s.previewStatCard}>
                  <span className={clsx(s.previewStatNum, s.previewStatUpdated)}>
                    {inboundPreview.movies_updated}
                  </span>
                  <span className={s.previewStatLabel}>
                    {t('adminAniList.inboundMoviesUpdated')}
                  </span>
                </div>
                <div className={s.previewStatCard}>
                  <span className={clsx(s.previewStatNum, s.previewStatSkipped)}>
                    {inboundPreview.movies_skipped}
                  </span>
                  <span className={s.previewStatLabel}>
                    {t('adminAniList.inboundMoviesSkipped')}
                  </span>
                </div>
                <div className={s.previewStatCard}>
                  <span className={clsx(s.previewStatNum, s.previewStatCreated)}>
                    {inboundPreview.series_created}
                  </span>
                  <span className={s.previewStatLabel}>
                    {t('adminAniList.inboundSeriesCreated')}
                  </span>
                </div>
                <div className={s.previewStatCard}>
                  <span className={clsx(s.previewStatNum, s.previewStatUpdated)}>
                    {inboundPreview.episodes_marked}
                  </span>
                  <span className={s.previewStatLabel}>
                    {t('adminAniList.inboundEpisodesMarked')}
                  </span>
                </div>
                <div className={s.previewStatCard}>
                  <span className={clsx(s.previewStatNum, s.previewStatSkipped)}>
                    {inboundPreview.episodes_skipped}
                  </span>
                  <span className={s.previewStatLabel}>
                    {t('adminAniList.inboundEpisodesSkipped')}
                  </span>
                </div>
                <div className={s.previewStatCard}>
                  <span className={clsx(s.previewStatNum, s.previewStatUpdated)}>
                    {inboundPreview.ratings_added}
                  </span>
                  <span className={s.previewStatLabel}>
                    {t('adminAniList.inboundRatingsAdded')}
                  </span>
                </div>
              </div>

              {inboundPreview.errors > 0 && (
                <div className={s.previewWarning}>
                  {t('adminAniList.inboundErrorsCount', { count: inboundPreview.errors })}
                </div>
              )}

              {inboundPreview.preview_items.length > 0 ? (
                <div className={s.previewListWrap}>
                  <div className={s.previewListHeader}>
                    {t('adminAniList.inboundSampleTitle', {
                      count: inboundPreview.preview_items.length,
                    })}
                  </div>
                  <div className={s.previewList}>
                    {inboundPreview.preview_items.map((item, idx) => (
                      <div
                        key={`${item.anilist_id}-${item.type}-${item.action}-${idx}`}
                        className={s.previewItem}
                      >
                        <div className={s.previewItemInfo}>
                          <span className={s.previewItemName}>{item.name}</span>
                          {item.year ? (
                            <span className={s.previewItemYear}>({item.year})</span>
                          ) : null}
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
                              ? t('adminAniList.inboundActionCreate')
                              : t('adminAniList.inboundActionUpdate')}
                          </span>
                          {item.episodes_count && item.episodes_count > 0 ? (
                            <span className={s.previewBadge}>
                              {t('adminAniList.inboundEpisodesCount', {
                                count: item.episodes_count,
                              })}
                            </span>
                          ) : null}
                          {item.rating_to_add && item.rating_to_add > 0 ? (
                            <span className={s.previewBadge}>
                              {t('adminAniList.inboundRatingBadge', {
                                rating: item.rating_to_add,
                              })}
                            </span>
                          ) : null}
                          {item.status_change ? (
                            <span className={s.previewBadge}>
                              {formatStatusChange(item.status_change)}
                            </span>
                          ) : null}
                        </div>
                      </div>
                    ))}
                  </div>
                </div>
              ) : !hasInboundChanges ? (
                <div className={s.previewEmpty}>{t('adminAniList.inboundNoChanges')}</div>
              ) : null}

              <div className={s.previewActions}>
                <button
                  type="button"
                  className={s.cancelBtn}
                  onClick={closeInboundPreview}
                  disabled={executingInbound}
                >
                  {t('common.cancel')}
                </button>
                <button
                  type="button"
                  className={s.confirmBtn}
                  onClick={() => void handleConfirmInbound()}
                  disabled={executingInbound || !hasInboundChanges}
                >
                  {executingInbound
                    ? t('adminAniList.applyingInbound')
                    : t('adminAniList.inboundConfirmBtn')}
                </button>
              </div>
            </div>
          )}
        </BottomSheet>

        <ConfirmationDrawer
          open={confirmDisconnectOpen}
          onClose={() => setConfirmDisconnectOpen(false)}
          onConfirm={handleDisconnect}
          title={t('adminAniList.disconnectModalTitle')}
          description={t('adminAniList.disconnectModalDesc')}
          confirmText={t('adminAniList.disconnect')}
          cancelText={t('common.cancel')}
          isDangerous
        />
      </div>
    </PullToRefresh>
  )
}
