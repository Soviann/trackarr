import { useEffect, useMemo, useRef, useState } from 'preact/hooks'
import type { CSSProperties } from 'preact'
import { route } from 'preact-router'
import clsx from 'clsx'
import { apiFetch, getTitleRecommendations } from '../api'
import { useUndo } from '../context/UndoContext'
import { getLocale, translate, useTranslation } from '../i18n'
import { routeTo } from '../routes'
import { useTitleStore } from '../store'
import type { TMDBDiscoveryItem, Title } from '../types'
import { getPreferredMetadataLanguage, getTypeLabel, hexToRgba } from '../utils'
import { ArrPushSheet } from './ArrPushSheet'
import { CoverImage } from './CoverImage'
import { ErrorBanner } from './ErrorBanner'
import { ExternalLinks } from './ExternalLinks'
import { StatusBadge } from './StatusBadge'
import { TypeBadge } from './TypeBadge'
import s from './RecommendationsCarousel.module.css'

export interface RecommendationsCarouselProps {
  titleId: number
  accentHex?: string | null
}

type LoadSource = 'observer' | 'manual'

function isWideViewport(): boolean {
  if (typeof window === 'undefined') return false
  if (typeof window.matchMedia === 'function') {
    return window.matchMedia('(min-width: 640px)').matches
  }
  return typeof window.innerWidth === 'number' ? window.innerWidth >= 640 : false
}

function buildCreatePayload(item: TMDBDiscoveryItem, resolveExternalIDs: boolean) {
  const prefLang = getPreferredMetadataLanguage() || 'fr'
  return {
    type: item.type,
    is_anime: item.is_anime,
    year: item.year,
    status: 'plan_to_watch' as const,
    match_status: 'confirmed' as const,
    tmdb_id: item.tmdb_id,
    cover_url: item.cover_url,
    names: [{ name: item.title, language: prefLang, is_primary: true }],
    ...(resolveExternalIDs ? { resolve_external_ids: true } : {}),
  }
}

function applyCreatedTitleToItems(
  prev: TMDBDiscoveryItem[] | null,
  target: TMDBDiscoveryItem,
  created: Title
): TMDBDiscoveryItem[] | null {
  if (!prev) return prev
  return prev.map((it) =>
    it.type === target.type && it.tmdb_id === target.tmdb_id
      ? {
          ...it,
          in_library: true,
          local_title_id: created.id,
          status: created.status ?? 'plan_to_watch',
          my_rating: created.my_rating ?? null,
          imdb_id: created.imdb_id ?? it.imdb_id ?? null,
          radarr_id: created.radarr_id ?? null,
          sonarr_id: created.sonarr_id ?? null,
        }
      : it
  )
}

function restoreUnownedItem(
  prev: TMDBDiscoveryItem[] | null,
  target: TMDBDiscoveryItem
): TMDBDiscoveryItem[] | null {
  if (!prev) return prev
  return prev.map((it) =>
    it.type === target.type && it.tmdb_id === target.tmdb_id
      ? {
          ...it,
          in_library: false,
          local_title_id: null,
          status: null,
          my_rating: null,
          radarr_id: null,
          sonarr_id: null,
        }
      : it
  )
}

function updateItemArrByTitleId(
  prev: TMDBDiscoveryItem[] | null,
  localTitleId: number,
  patch: Partial<Pick<TMDBDiscoveryItem, 'radarr_id' | 'sonarr_id'>>
): TMDBDiscoveryItem[] | null {
  if (!prev) return prev
  return prev.map((it) =>
    it.local_title_id === localTitleId ? { ...it, ...patch } : it
  )
}

export function RecommendationsCarousel({ titleId, accentHex }: RecommendationsCarouselProps) {
  const { t, locale } = useTranslation()
  const { showUndo } = useUndo()
  const invalidateTitleStore = useTitleStore((st) => st.invalidate)

  const [activeTitleId, setActiveTitleId] = useState(titleId)
  const [items, setItems] = useState<TMDBDiscoveryItem[] | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [loadSource, setLoadSource] = useState<LoadSource | null>(null)
  const [expanded, setExpanded] = useState(false)
  const [hideInLibrary, setHideInLibrary] = useState(false)
  const [busyKey, setBusyKey] = useState<string | null>(null)
  const [actionError, setActionError] = useState<string | null>(null)
  const [arrPushTitle, setArrPushTitle] = useState<Title | null>(null)
  const [showArrPush, setShowArrPush] = useState(false)
  const [reloadNonce, setReloadNonce] = useState(0)

  const activeTitleIdRef = useRef(titleId)
  activeTitleIdRef.current = titleId
  const sectionRef = useRef<HTMLElement>(null)

  useEffect(() => {
    setActiveTitleId(titleId)
    setItems(null)
    setLoading(false)
    setError(null)
    setLoadSource(null)
    setExpanded(false)
    setHideInLibrary(false)
    setBusyKey(null)
    setActionError(null)
    setArrPushTitle(null)
    setShowArrPush(false)
    setReloadNonce(0)
  }, [titleId])

  useEffect(() => {
    if (activeTitleId !== titleId || loadSource !== null) return
    if (!isWideViewport()) return
    if (typeof IntersectionObserver === 'undefined') return
    const el = sectionRef.current
    if (!el) return

    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          observer.disconnect()
          setExpanded(true)
          setLoadSource('observer')
        }
      },
      { rootMargin: '160px 0px', threshold: 0.01 }
    )

    observer.observe(el)
    return () => observer.disconnect()
  }, [activeTitleId, titleId, loadSource])

  useEffect(() => {
    if (activeTitleId !== titleId || loadSource === null) return
    const controller = new AbortController()
    setLoading(true)
    setError(null)

    getTitleRecommendations(titleId, controller.signal)
      .then((res) => {
        if (controller.signal.aborted || activeTitleIdRef.current !== titleId) return
        setItems(Array.isArray(res) ? res : [])
        setLoading(false)
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted || activeTitleIdRef.current !== titleId) return
        if (err instanceof Error && err.name === 'AbortError') return
        const fallback = translate(getLocale(), 'recommendations.loadFailed')
        setError(err instanceof Error && err.message ? err.message : fallback)
        setLoading(false)
      })

    return () => controller.abort()
  }, [activeTitleId, titleId, loadSource, reloadNonce])

  const isCurrent = activeTitleId === titleId
  const effectiveItems = isCurrent ? items : null
  const effectiveLoading = isCurrent ? loading : false
  const effectiveError = isCurrent ? error : null
  const effectiveLoadSource = isCurrent ? loadSource : null
  const effectiveExpanded = isCurrent ? expanded : false
  const effectiveHideInLibrary = isCurrent ? hideInLibrary : false
  const effectiveBusyKey = isCurrent ? busyKey : null
  const effectiveActionError = isCurrent ? actionError : null

  const sectionStyle = useMemo(() => {
    if (!accentHex) return undefined
    return {
      '--cover-accent': accentHex,
      '--cover-accent-wash': hexToRgba(accentHex, 0.12),
    } as CSSProperties
  }, [accentHex])

  const hasInLibrary = useMemo(
    () => Boolean(effectiveItems && effectiveItems.some((it) => it.in_library)),
    [effectiveItems]
  )

  const displayedItems = useMemo(() => {
    if (!effectiveItems) return []
    return effectiveHideInLibrary
      ? effectiveItems.filter((it) => !it.in_library)
      : effectiveItems
  }, [effectiveItems, effectiveHideInLibrary])

  if (
    effectiveLoadSource === 'observer' &&
    !effectiveLoading &&
    !effectiveError &&
    effectiveItems !== null &&
    effectiveItems.length === 0
  ) {
    return null
  }

  const handleToggleExpand = () => {
    if (!effectiveExpanded) {
      setExpanded(true)
      if (effectiveLoadSource === null) {
        setLoadSource('manual')
      }
      return
    }
    setExpanded(false)
  }

  const handleRetry = () => {
    setReloadNonce((n) => n + 1)
  }

  const handlePlanToWatch = async (item: TMDBDiscoveryItem) => {
    const key = `${item.type}-${item.tmdb_id}`
    if (effectiveBusyKey !== null || item.in_library) return
    const requestTitleId = titleId
    setBusyKey(key)
    setActionError(null)

    try {
      const created = await apiFetch<Title>('/titles', {
        method: 'POST',
        body: JSON.stringify(buildCreatePayload(item, false)),
      })

      void invalidateTitleStore()
      if (activeTitleIdRef.current !== requestTitleId) return

      setItems((prev) => applyCreatedTitleToItems(prev, item, created))

      showUndo({
        message: t('recommendations.addedToWatchlist', { title: item.title }),
        onUndo: async () => {
          try {
            await apiFetch(`/titles/${created.id}`, { method: 'DELETE' })
            void invalidateTitleStore()
            if (activeTitleIdRef.current !== requestTitleId) return
            setItems((prev) => restoreUnownedItem(prev, item))
          } catch {
            if (activeTitleIdRef.current !== requestTitleId) return
            setActionError(t('recommendations.undoFailed'))
          }
        },
      })
    } catch {
      if (activeTitleIdRef.current !== requestTitleId) return
      setActionError(t('recommendations.addFailed', { title: item.title }))
    } finally {
      if (activeTitleIdRef.current === requestTitleId) {
        setBusyKey(null)
      }
    }
  }

  const handleOpenArrPush = async (item: TMDBDiscoveryItem) => {
    const key = `${item.type}-${item.tmdb_id}`
    if (effectiveBusyKey !== null || item.in_library) return
    const requestTitleId = titleId
    setBusyKey(key)
    setActionError(null)

    try {
      const created = await apiFetch<Title>('/titles', {
        method: 'POST',
        body: JSON.stringify(buildCreatePayload(item, true)),
      })

      void invalidateTitleStore()
      if (activeTitleIdRef.current !== requestTitleId) return

      setItems((prev) => applyCreatedTitleToItems(prev, item, created))
      setArrPushTitle(created)
      setShowArrPush(true)
    } catch {
      if (activeTitleIdRef.current !== requestTitleId) return
      setActionError(t('recommendations.addFailed', { title: item.title }))
    } finally {
      if (activeTitleIdRef.current === requestTitleId) {
        setBusyKey(null)
      }
    }
  }

  const panelId = `recommendations-panel-${titleId}`

  return (
    <section
      ref={sectionRef}
      className={s.section}
      style={sectionStyle}
      aria-label={t('recommendations.title')}
    >
      <div className={s.headerRow}>
        <button
          type="button"
          className={s.headerToggle}
          aria-expanded={effectiveExpanded}
          aria-controls={effectiveExpanded ? panelId : undefined}
          onClick={handleToggleExpand}
        >
          <span className={s.headerTitleWrap}>
            <span className={s.headerTitle}>{t('recommendations.title')}</span>
            {effectiveItems && effectiveItems.length > 0 && (
              <span className={s.countBadge}>{effectiveItems.length}</span>
            )}
          </span>
          <svg
            width="16"
            height="16"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            strokeWidth="2"
            strokeLinecap="round"
            strokeLinejoin="round"
            className={clsx(s.chevron, effectiveExpanded && s.chevronExpanded)}
            aria-hidden="true"
          >
            <polyline points="6 9 12 15 18 9" />
          </svg>
        </button>

        {effectiveExpanded && hasInLibrary && (
          <button
            type="button"
            aria-pressed={effectiveHideInLibrary}
            className={clsx(s.filterChip, effectiveHideInLibrary && s.filterChipActive)}
            onClick={() => setHideInLibrary((prev) => !prev)}
          >
            {t('recommendations.hideInLibrary')}
          </button>
        )}
      </div>

      {effectiveActionError && (
        <div className={s.errorWrap}>
          <ErrorBanner message={effectiveActionError} onDismiss={() => setActionError(null)} />
        </div>
      )}

      {effectiveExpanded && (
        <div id={panelId} className={s.body}>
          {effectiveLoading && (
            <div className={s.carousel} role="status" aria-label={t('common.loading')}>
              {[0, 1, 2, 3].map((idx) => (
                <div key={idx} className={s.skeletonCard} aria-hidden="true">
                  <div className={s.skeletonPoster} />
                  <div className={s.skeletonLine} />
                  <div className={s.skeletonLineShort} />
                </div>
              ))}
            </div>
          )}

          {!effectiveLoading && effectiveError && (
            <ErrorBanner message={effectiveError} onRetry={handleRetry} />
          )}

          {!effectiveLoading && !effectiveError && effectiveItems !== null && effectiveItems.length === 0 && (
            <div className={s.emptyNotice}>{t('recommendations.empty')}</div>
          )}

          {!effectiveLoading &&
            !effectiveError &&
            effectiveItems !== null &&
            effectiveItems.length > 0 &&
            displayedItems.length === 0 && (
              <div className={s.emptyNotice}>{t('recommendations.allInLibrary')}</div>
            )}

          {!effectiveLoading && !effectiveError && displayedItems.length > 0 && (
            <div className={s.carousel}>
              {displayedItems.map((item) => {
                const itemKey = `${item.type}-${item.tmdb_id}`
                const isOwned = Boolean(
                  item.in_library && item.local_title_id != null && item.local_title_id > 0
                )
                const isMovie = item.type === 'movie'
                const isBusy = effectiveBusyKey === itemKey
                const typeText = getTypeLabel(item.type, locale)

                return (
                  <article
                    key={itemKey}
                    className={clsx(s.card, isOwned && s.cardOwned)}
                  >
                    {isOwned && (
                      <a
                        href={routeTo.title(item.local_title_id!)}
                        className={s.stretchedLink}
                        aria-label={item.title}
                        onClick={(e) => {
                          if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button === 1) {
                            return
                          }
                          e.preventDefault()
                          route(routeTo.title(item.local_title_id!))
                        }}
                      />
                    )}

                    <div className={s.posterWrap}>
                      <CoverImage
                        coverUrl={item.cover_url}
                        type={item.type}
                        is_anime={item.is_anime}
                        alt={item.title}
                        className={s.posterImg}
                        iconSize="28px"
                      />
                      <div className={s.posterTopLeft}>
                        <TypeBadge
                          type={item.type}
                          size="sm"
                          radarrId={item.radarr_id}
                          sonarrId={item.sonarr_id}
                        />
                        {item.is_anime && (
                          <span className={s.animeBadge}>{t('common.anime')}</span>
                        )}
                      </div>

                      {isOwned && item.status && (
                        <div className={s.posterTopRight}>
                          <StatusBadge status={item.status} />
                        </div>
                      )}

                      {isOwned && item.my_rating != null && item.my_rating > 0 && (
                        <span className={s.personalRatingBadge}>
                          {t('recommendations.personalRating', { rating: item.my_rating })}
                        </span>
                      )}
                    </div>

                    <div className={s.cardBody}>
                      <h3 className={s.cardTitle} title={item.title}>
                        {item.title}
                      </h3>

                      <div className={s.metaRow}>
                        <span>{item.year > 0 ? item.year : t('recommendations.unknownYear')}</span>
                        <span aria-hidden="true">·</span>
                        <span>{typeText}</span>
                        {item.vote_average > 0 && (
                          <>
                            <span aria-hidden="true">·</span>
                            <span
                              className={s.tmdbScore}
                              aria-label={t('recommendations.tmdbScoreAria', {
                                score: item.vote_average.toFixed(1),
                              })}
                            >
                              ★ {item.vote_average.toFixed(1)}
                            </span>
                          </>
                        )}
                      </div>

                      <div className={s.linksRow}>
                        <ExternalLinks
                          tmdbId={item.tmdb_id}
                          imdbId={item.imdb_id}
                          type={item.type}
                        />
                      </div>

                      <div className={s.cardFooter}>
                        {isOwned ? (
                          <span className={s.ownedHint}>{t('recommendations.inLibrary')} ↗</span>
                        ) : (
                          <div className={s.actionsRow}>
                            <button
                              type="button"
                              className={s.btnWatchlist}
                              disabled={effectiveBusyKey !== null}
                              onClick={() => void handlePlanToWatch(item)}
                            >
                              {isBusy
                                ? t('recommendations.addingToWatchlist')
                                : t('recommendations.planToWatchBtn')}
                            </button>
                            <button
                              type="button"
                              className={clsx(s.btnArr, isMovie ? s.btnRadarr : s.btnSonarr)}
                              disabled={effectiveBusyKey !== null}
                              aria-label={t(
                                isMovie
                                  ? 'recommendations.sendToRadarrAria'
                                  : 'recommendations.sendToSonarrAria',
                                { title: item.title }
                              )}
                              onClick={() => void handleOpenArrPush(item)}
                            >
                              {isMovie
                                ? t('recommendations.sendToRadarr')
                                : t('recommendations.sendToSonarr')}
                            </button>
                          </div>
                        )}
                      </div>
                    </div>
                  </article>
                )
              })}
            </div>
          )}
        </div>
      )}

      {showArrPush && arrPushTitle && (
        <ArrPushSheet
          open={showArrPush}
          onClose={() => {
            setShowArrPush(false)
            setArrPushTitle(null)
          }}
          title={arrPushTitle}
          onSuccess={(arrId) => {
            const target = arrPushTitle
            setItems((prev) =>
              updateItemArrByTitleId(
                prev,
                target.id,
                target.type === 'movie'
                  ? { radarr_id: arrId > 0 ? arrId : target.radarr_id }
                  : { sonarr_id: arrId > 0 ? arrId : target.sonarr_id }
              )
            )
            setShowArrPush(false)
            setArrPushTitle(null)
            void invalidateTitleStore()
          }}
          onUnlinked={() => {
            const targetId = arrPushTitle.id
            setItems((prev) =>
              updateItemArrByTitleId(prev, targetId, { radarr_id: null, sonarr_id: null })
            )
            void invalidateTitleStore()
          }}
          onDeleted={() => {
            const targetId = arrPushTitle.id
            setItems((prev) =>
              updateItemArrByTitleId(prev, targetId, { radarr_id: null, sonarr_id: null })
            )
            setShowArrPush(false)
            setArrPushTitle(null)
            void invalidateTitleStore()
          }}
        />
      )}
    </section>
  )
}
