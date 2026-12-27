import { useEffect, useState, useCallback, useRef } from 'preact/hooks'
import { route } from 'preact-router'
import { apiFetch } from '../api'
import { useApi } from '../hooks/useApi'
import type { TrackarrSSEDetail } from '../hooks/useEventStream'
import { useScrollRestoration } from '../hooks/useScrollRestoration'
import { haptic, HAPTIC_SHORT } from '../utils/haptic'
import { formatWatchtimeShort, getCoverUrl } from '../utils'
import type { Title, ContinueWatchingTitle, UpcomingTitle, StatsResponse, Settings } from '../types'
import { colors } from '../theme'
import { useTitleStore, hasActiveFilters } from '../store'
import { routeTo } from '../routes'
import { useTranslation } from '../i18n'
import { useNotificationBell } from '../context/NotificationContext'
import { browserNav, useProxyAuthConfig } from '../utils/proxyAuth'
import { NotificationBell } from '../components/NotificationBell'
import { TitleCard } from '../components/TitleCard'
import { PosterCard } from '../components/PosterCard'
import { ErrorBanner } from '../components/ErrorBanner'
import { SectionCards, type CardItemProps } from '../components/SectionCards'
import { BottomSheet } from '../components/BottomSheet'
import { ConfirmationDrawer } from '../components/ConfirmationDrawer'
import { PullToRefresh } from '../components/PullToRefresh'
import s from './Library.module.css'

function EmptyOrOnboarding({
  hasActiveFilters,
  onResetFilters,
}: {
  hasActiveFilters: boolean
  onResetFilters: () => void
}) {
  const { t } = useTranslation()

  if (hasActiveFilters) {
    return (
      <div className={s.emptyWrapper}>
        <div className={s.emptyCard}>
          <div className={s.emptyIcon} aria-hidden="true">🔍</div>
          <p className={s.emptyText}>{t('library.emptyFiltered')}</p>
          <button type="button" className={s.resetFiltersBtn} onClick={onResetFilters}>
            {t('library.resetFilters')}
          </button>
        </div>
      </div>
    )
  }

  return (
    <div className={s.emptyWrapper}>
      <div className={s.onboardingCard}>
        <div className={s.onboardingBadge}>Trackarr</div>
        <h2 className={s.onboardingTitle}>{t('library.onboardingTitle')}</h2>
        <p className={s.onboardingDesc}>{t('library.onboardingDesc')}</p>
        <div className={s.onboardingActions}>
          <button
            type="button"
            className={s.onboardingPrimaryBtn}
            onClick={() => route(routeTo.search())}
          >
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <circle cx="11" cy="11" r="8" />
              <line x1="21" y1="21" x2="16.65" y2="16.65" />
            </svg>
            <span>{t('library.onboardingSearchAction')}</span>
          </button>
          <button
            type="button"
            className={s.onboardingSecondaryBtn}
            onClick={() => route(routeTo.admin())}
          >
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <circle cx="12" cy="12" r="3" />
              <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 0 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 0 1-2.83-2.83l.06-.06A1.65 1.65 0 0 0 4.68 15a1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 0 1 2.83-2.83l.06.06A1.65 1.65 0 0 0 9 4.68a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 0 1 2.83 2.83l-.06.06A1.65 1.65 0 0 0 19.4 9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
            </svg>
            <span>{t('library.onboardingAdminAction')}</span>
          </button>
        </div>
      </div>
    </div>
  )
}

function TitleList({ titles, onUpdate }: { titles: Title[]; onUpdate: () => void }) {
  if (titles.length === 0) return null
  return (
    <div className={s.titleList}>
      {titles.map((t) => <TitleCard key={t.id} title={t} onUpdate={onUpdate} />)}
    </div>
  )
}

function PosterGrid({ titles }: { titles: Title[] }) {
  if (titles.length === 0) return null
  return (
    <div className={s.posterGrid}>
      {titles.map((t) => <PosterCard key={t.id} title={t} />)}
    </div>
  )
}

interface MatchReviewBannerProps {
  count: number
  pendingCount: number
  unconfirmedCount: number
}

function MatchReviewBanner({ count, pendingCount, unconfirmedCount }: MatchReviewBannerProps) {
  const { t } = useTranslation()
  if (count === 0) return null
  return (
    <button type="button" onClick={() => route(routeTo.matchReview())} className={s.bannerWrapper}>
      <div className={s.banner}>
        <div className={s.bannerBadge}>
          <span className={s.bannerBadgeText}>{count}</span>
        </div>
        <div className={s.bannerBody}>
          <span className={s.bannerTitle}>
            {count === 1
              ? t('library.needReviewSingle', { count })
              : t('library.needReviewPlural', { count })}
          </span>
          <span className={s.bannerSub}>
            {t('library.pendingAndUnconfirmed', { pending: pendingCount, unconfirmed: unconfirmedCount })}
          </span>
        </div>
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke={colors.inkDim} stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <polyline points="9 18 15 12 9 6" />
        </svg>
      </div>
    </button>
  )
}

function LoadMoreButton({ onClick, loading }: { onClick: () => void; loading: boolean }) {
  const { t } = useTranslation()
  return (
    <div className={s.loadMoreWrapper}>
      <button onClick={onClick} disabled={loading} className={s.loadMoreBtn}>
        {loading ? t('common.loading') : t('common.loadMore')}
      </button>
    </div>
  )
}

export function Library({ path: _path, filterOpen = false }: { path?: string; filterOpen?: boolean }) {
  const { t } = useTranslation()
  const proxyAuth = useProxyAuthConfig()
  const notifications = useNotificationBell()
  const titles = useTitleStore(s => s.titles)
  const total = useTitleStore(s => s.total)
  const hasMore = useTitleStore(s => s.hasMore)
  const counts = useTitleStore(s => s.counts)
  const filter = useTitleStore(s => s.filter)
  const loading = useTitleStore(s => s.loading)
  useScrollRestoration('library', !loading)
  const loadingMore = useTitleStore(s => s.loadingMore)
  const error = useTitleStore(s => s.error)
  const fetchTitles = useTitleStore(s => s.fetchTitles)
  const loadMore = useTitleStore(s => s.loadMore)
  const invalidate = useTitleStore(s => s.invalidate)

  const hasActive = hasActiveFilters(filter)

  const handleResetFilters = useCallback(() => {
    useTitleStore.setState({
      filter: {},
      titles: [],
      _fetchGen: useTitleStore.getState()._fetchGen + 1,
    })
    useTitleStore.getState().fetchTitles()
  }, [])

  // Strips state
  const [continueWatching, setContinueWatching] = useState<ContinueWatchingTitle[] | null>(null)
  const [upcoming, setUpcoming] = useState<UpcomingTitle[] | null>(null)
  const continueWatchingRef = useRef<ContinueWatchingTitle[] | null>(null)
  continueWatchingRef.current = continueWatching
  const upcomingRef = useRef<UpcomingTitle[] | null>(null)
  upcomingRef.current = upcoming
  const invalidateRef = useRef(invalidate)
  invalidateRef.current = invalidate
  const cwAbortRef = useRef<AbortController | null>(null)
  const upAbortRef = useRef<AbortController | null>(null)

  useEffect(() => () => {
    cwAbortRef.current?.abort()
    upAbortRef.current?.abort()
  }, [])

  const loadContinueWatching = useCallback(async (force = false) => {
    if (!force && continueWatchingRef.current !== null) return
    cwAbortRef.current?.abort()
    const ctrl = new AbortController()
    cwAbortRef.current = ctrl
    try {
      const data = await apiFetch<ContinueWatchingTitle[]>('/titles/continue-watching', { signal: ctrl.signal })
      if (!ctrl.signal.aborted) setContinueWatching(data)
    } catch (err) {
      if (ctrl.signal.aborted) return
      throw err
    }
  }, [])

  const loadUpcoming = useCallback(async (force = false) => {
    if (!force && upcomingRef.current !== null) return
    upAbortRef.current?.abort()
    const ctrl = new AbortController()
    upAbortRef.current = ctrl
    try {
      const data = await apiFetch<UpcomingTitle[]>('/titles/upcoming', { signal: ctrl.signal })
      if (!ctrl.signal.aborted) setUpcoming(data)
    } catch (err) {
      if (ctrl.signal.aborted) return
      throw err
    }
  }, [])

  useEffect(() => {
    let timer: number | null = null
    const onSSE = (ev: Event) => {
      const detail = (ev as CustomEvent<TrackarrSSEDetail>).detail
      if (!detail || detail.type !== 'title.mutated') return
      if (timer !== null) window.clearTimeout(timer)
      timer = window.setTimeout(() => {
        timer = null
        invalidateRef.current()
        if (continueWatchingRef.current !== null) {
          void loadContinueWatching(true).catch(() => {})
        }
        if (upcomingRef.current !== null) {
          void loadUpcoming(true).catch(() => {})
        }
      }, 500)
    }
    window.addEventListener('trackarr:sse', onSSE)
    return () => {
      window.removeEventListener('trackarr:sse', onSSE)
      if (timer !== null) window.clearTimeout(timer)
    }
  }, [loadContinueWatching, loadUpcoming])

  // Bulk selection state
  const [selecting, setSelecting] = useState(false)
  const [selected, setSelected] = useState<Set<number>>(new Set())
  const lastClickedIdRef = useRef<number | null>(null)
  const [statusSheetOpen, setStatusSheetOpen] = useState(false)
  const [deleteConfirmOpen, setDeleteConfirmOpen] = useState(false)
  const [bulkPending, setBulkPending] = useState(false)
  const [bulkError, setBulkError] = useState<string | null>(null)

  function toggleSelect(id: number) {
    setSelected(prev => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }

  function selectAll() {
    setSelected(new Set(titles.map(t => t.id)))
  }

  function exitSelect() {
    setSelecting(false)
    setSelected(new Set())
    lastClickedIdRef.current = null
  }

  const handleCardClick = (id: number, e: MouseEvent) => {
    if (e.shiftKey) {
      if (!selecting) {
        setSelecting(true)
      }
      const lastId = lastClickedIdRef.current
      if (lastId !== null && lastId !== id) {
        const lastIdx = titles.findIndex(x => x.id === lastId)
        const curIdx = titles.findIndex(x => x.id === id)
        if (lastIdx !== -1 && curIdx !== -1) {
          const start = Math.min(lastIdx, curIdx)
          const end = Math.max(lastIdx, curIdx)
          setSelected(prev => {
            const next = new Set(prev)
            for (let i = start; i <= end; i++) {
              next.add(titles[i].id)
            }
            return next
          })
          lastClickedIdRef.current = id
          return
        }
      }
      toggleSelect(id)
      lastClickedIdRef.current = id
      return
    }

    if (selecting) {
      toggleSelect(id)
      lastClickedIdRef.current = id
      return
    }

    lastClickedIdRef.current = id
    route(routeTo.title(id))
  }

  useEffect(() => {
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (deleteConfirmOpen) {
          setDeleteConfirmOpen(false)
          e.stopPropagation()
        } else if (statusSheetOpen) {
          setStatusSheetOpen(false)
          e.stopPropagation()
        } else if (selecting) {
          exitSelect()
          e.stopPropagation()
        }
      }
    }
    window.addEventListener('keydown', handleKeyDown)
    return () => window.removeEventListener('keydown', handleKeyDown)
  }, [deleteConfirmOpen, statusSheetOpen, selecting])

  async function applyBulkStatus(status: string) {
    if (bulkPending) return
    setBulkPending(true)
    setBulkError(null)
    try {
      await apiFetch('/titles/batch-status', {
        method: 'POST',
        body: JSON.stringify({ ids: [...selected], status }),
      })
      setStatusSheetOpen(false)
      exitSelect()
      invalidate()
    } catch (err) {
      setBulkError(err instanceof Error ? err.message : t('library.bulkStatusFailed'))
    } finally {
      setBulkPending(false)
    }
  }

  async function confirmBulkDelete() {
    if (bulkPending) return
    setBulkPending(true)
    setBulkError(null)
    try {
      await apiFetch('/titles/batch-delete', {
        method: 'POST',
        body: JSON.stringify({ ids: [...selected] }),
      })
      exitSelect()
      invalidate()
    } catch (err) {
      setBulkError(err instanceof Error ? err.message : t('library.bulkDeleteFailed'))
      throw err
    } finally {
      setBulkPending(false)
    }
  }

  // Initial fetch on mount
  useEffect(() => { fetchTitles() }, [fetchTitles])
  useEffect(() => { loadContinueWatching() }, [loadContinueWatching])
  useEffect(() => { loadUpcoming() }, [loadUpcoming])

  // Stats strip & settings
  const { data: stats } = useApi<StatsResponse>('/stats')
  const { data: settings } = useApi<Settings>('/settings')

  // Atmospheric backdrop: prefer first continue-watching cover, else first list cover
  const backdropCover =
    continueWatching?.find(t => t.cover_url)?.cover_url
    ?? titles.find(t => t.cover_url)?.cover_url
    ?? null

  const pendingCount = counts?.pending_review ?? 0
  const unconfirmedCount = counts?.unconfirmed ?? 0
  const reviewCount = pendingCount + unconfirmedCount

  const useListView = filter.status === 'watching_behind' || filter.status === 'up_to_date'

  const statusOptions: { value: string; label: string }[] = [
    { value: 'watching', label: t('status.watching') },
    { value: 'completed', label: t('status.completed') },
    { value: 'dropped', label: t('status.dropped') },
    { value: 'plan_to_watch', label: t('status.planToWatch') },
  ]

  return (
    <PullToRefresh onRefresh={invalidate} disabled={filterOpen || selecting || statusSheetOpen || deleteConfirmOpen}>
    <div className={s.page}>
      {backdropCover && (
        <div
          className={s.backdrop}
          style={{ backgroundImage: `url(${getCoverUrl(backdropCover)})` }}
          aria-hidden="true"
        />
      )}
      {/* Header */}
      <div className={s.header}>
        <div className={s.headerBrandGroup}>
          <span className={s.brandLogo}>
            Track<span className={s.brandAccent}>arr</span>
          </span>
          <span className={s.brandDivider}>/</span>
          <span className={s.headerTitle}>{t('library.title')}</span>
        </div>
        <div className={s.headerActions}>
          <NotificationBell
            variant="header"
            unreadCount={notifications.unreadCount}
            onClick={notifications.open}
          />
          {(!proxyAuth.enabled || Boolean(proxyAuth.logoutUrl)) && (
            <button
              onClick={async () => {
                if (proxyAuth.enabled) {
                  if (proxyAuth.logoutUrl) {
                    browserNav.assign(proxyAuth.logoutUrl)
                  }
                  return
                }
                await apiFetch('/auth/logout', { method: 'POST' })
                route(routeTo.login())
              }}
              className={s.logoutBtn}
              aria-label={t('auth.logout')}
            >
              <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke={colors.inkDim} stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                <path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4" />
                <polyline points="16 17 21 12 16 7" />
                <line x1="21" y1="12" x2="9" y2="12" />
              </svg>
            </button>
          )}
        </div>
      </div>

      {error && <ErrorBanner message={error} onRetry={invalidate} />}

      <div className={s.statsStrip}>
        <span className={s.statsStripYear}>{new Date().getFullYear()}</span>
        <span className={s.statsStripDot}>·</span>
        <span>{t('library.watchedThisYear', { count: stats?.watched_this_year ?? 0 })}</span>
        <span className={s.statsStripDot}>·</span>
        <span>{t('library.avgRatingThisYear', { rating: stats?.avg_rating_this_year ? stats.avg_rating_this_year.toFixed(1) : '—' })}</span>
        <span className={s.statsStripDot}>·</span>
        <span>{t('library.thisWeek', { time: formatWatchtimeShort(stats?.minutes_this_week ?? 0) })}</span>
      </div>

      {/* Section hub cards: Coming Up / In Progress / Releases (only if Prowlarr configured) */}
      <SectionCards
        cards={[
          {
            label: t('library.hubComingUp'),
            subText: upcoming === null ? undefined : t('library.airingSoon', { count: upcoming.length }),
            posters: upcoming ?? undefined,
            loading: upcoming === null,
            onClick: () => route(routeTo.comingUp()),
          },
          {
            label: t('library.hubInProgress'),
            subText: continueWatching === null ? undefined : t('continueWatching.inProgressCount', { count: continueWatching.length }),
            posters: continueWatching ?? undefined,
            loading: continueWatching === null,
            onClick: () => route(routeTo.continueWatching()),
          },
          ...(settings?.prowlarr_configured
            ? [
                {
                  label: t('library.hubReleases'),
                  subText: t('library.exploreProwlarr'),
                  variant: 'accent' as const,
                  loading: false,
                  onClick: () => route(routeTo.releases()),
                },
              ]
            : []),
        ]}
      />

      {selecting && (
        <div className={s.selectAllRow}>
          <button className={s.selectAllBtn} onClick={selectAll}>{t('library.selectAll')}</button>
          <span className={s.selectCount}>{t('library.selectedCount', { count: selected.size, total: titles.length })}</span>
          <button className={s.cancelBtn} onClick={exitSelect}>{t('common.cancel')}</button>
        </div>
      )}

      {loading && titles.length === 0 && (
        <div className={s.posterGrid} aria-busy="true" aria-label={t('common.loading')}>
          {Array.from({ length: 9 }).map((_, i) => (
            <div key={i} className={s.skeletonTile} aria-hidden="true" />
          ))}
        </div>
      )}

      {!loading && titles.length === 0 && (
        <EmptyOrOnboarding
          hasActiveFilters={hasActive}
          onResetFilters={handleResetFilters}
        />
      )}

      {titles.length > 0 && (
        <>
          <MatchReviewBanner count={reviewCount} pendingCount={pendingCount} unconfirmedCount={unconfirmedCount} />

          {total > 0 && (
            <div className={s.counter}>
              [ {String(titles.length).padStart(3, '0')} / {String(total).padStart(3, '0')} ]
            </div>
          )}

          {useListView ? (
            <TitleList titles={titles} onUpdate={invalidate} />
          ) : (
            <div className={s.posterGrid}>
              {titles.map(t => (
                <PosterCard
                  key={t.id}
                  title={t}
                  onClick={(e) => handleCardClick(t.id, e)}
                  onLongPress={selecting ? undefined : () => {
                    haptic(HAPTIC_SHORT)
                    setSelecting(true)
                    toggleSelect(t.id)
                    lastClickedIdRef.current = t.id
                  }}
                  selecting={selecting}
                  overlay={selecting && (
                    <div className={`${s.checkbox} ${selected.has(t.id) ? s.checked : ''}`}>
                      {selected.has(t.id) && '✓'}
                    </div>
                  )}
                />
              ))}
            </div>
          )}

          {hasMore && (
            <LoadMoreButton onClick={loadMore} loading={loadingMore} />
          )}
        </>
      )}

      {/* Bulk action bar */}
      {selecting && selected.size > 0 && (
        <div className={s.actionBar}>
          <span className={s.actionBarLabel}>{t('library.selectedCountShort', { count: selected.size })}</span>
          <button
            className={s.actionBtnStatus}
            onClick={() => setStatusSheetOpen(true)}
            disabled={bulkPending}
          >
            {t('editSheet.status')}
          </button>
          <button
            className={s.actionBtnDelete}
            onClick={() => setDeleteConfirmOpen(true)}
            disabled={bulkPending}
          >
            {t('common.delete')}
          </button>
        </div>
      )}

      {bulkError && <ErrorBanner message={bulkError} onDismiss={() => setBulkError(null)} />}

      {/* Status picker sheet */}
      <BottomSheet open={statusSheetOpen} onClose={() => { if (!bulkPending) setStatusSheetOpen(false) }} ariaLabel={t('library.statusPickerTitle')}>
        <div className={s.statusSheet}>
          {statusOptions.map(opt => (
            <button
              key={opt.value}
              className={s.statusOption}
              onClick={() => applyBulkStatus(opt.value)}
              disabled={bulkPending}
            >
              {opt.label}
            </button>
          ))}
        </div>
      </BottomSheet>

      {/* Delete confirmation */}
      <ConfirmationDrawer
        open={deleteConfirmOpen}
        onClose={() => setDeleteConfirmOpen(false)}
        onConfirm={confirmBulkDelete}
        title={t('library.bulkDeleteConfirmTitle', { count: selected.size, plural: selected.size > 1 ? 's' : '' })}
        description={t('library.bulkDeleteConfirmDesc')}
        confirmText={t('common.delete')}
        isDangerous
      />
    </div>
    </PullToRefresh>
  )
}
