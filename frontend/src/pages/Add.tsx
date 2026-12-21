import { useState, useRef, useEffect, useMemo } from 'preact/hooks'
import { route } from 'preact-router'
import clsx from 'clsx'
import type { TMDBDiscoveryItem, Title, TitleStatus, TrendingMediaType } from '../types'
import { apiFetch, getTrendingDiscovery } from '../api'
import { getName, getPreferredMetadataLanguage } from '../utils'
import { detectUrlType } from '../utils/url'
import { routeTo } from '../routes'
import { getLocale, translate, useTranslation, type TranslationKey } from '../i18n'
import { useUndo } from '../context/UndoContext'
import { useSearchStore, useTitleStore } from '../store'
import { BatchImportSheet } from '../components/BatchImportSheet'
import { CoverImage } from '../components/CoverImage'
import { ErrorBanner } from '../components/ErrorBanner'
import { ExternalLinks } from '../components/ExternalLinks'
import { StatusBadge } from '../components/StatusBadge'
import s from './Add.module.css'

interface SearchItem {
  id: string
  title: string
  year: number
  type: 'movie' | 'series'
  isAnime: boolean
  posterUrl: string | null
  overview: string
  source: 'TMDB' | 'AniList'
  tmdbId?: number
  anilistId?: number
  imdbId?: string | null
  localTitleId?: number
  adding?: boolean
}

// extractSharedUrl scans share-target params for the first http(s) URL.
function extractSharedUrl(params: URLSearchParams): string | null {
  for (const key of ['url', 'text', 'title']) {
    const v = params.get(key)
    if (!v) continue
    const m = v.match(/https?:\/\/\S+/i)
    if (m) return m[0]
  }
  return null
}

// extractSharedName recovers a human title for TMDB search when the URL
// resolution fails. IMDb on Android sends EXTRA_SUBJECT (`title`) as the bare
// movie name; AniList sends similar. Strips trailing " - IMDb" / "- AniList".
function extractSharedName(params: URLSearchParams): string | null {
  const fromTitle = params.get('title')?.trim()
  if (fromTitle && !/^https?:\/\//i.test(fromTitle)) {
    return fromTitle.replace(/\s*[-–|·]\s*(IMDb|AniList)\s*$/i, '').trim() || null
  }
  const fromText = params.get('text')?.trim()
  if (fromText) {
    const stripped = fromText.replace(/https?:\/\/\S+/gi, '').trim()
    if (stripped) return stripped.replace(/\s*[-–|·]\s*(IMDb|AniList)\s*$/i, '').trim() || null
  }
  return null
}

const TRENDING_TABS: ReadonlyArray<{ value: TrendingMediaType; labelKey: TranslationKey }> = [
  { value: 'all', labelKey: 'add.trendingTabAll' },
  { value: 'movie', labelKey: 'add.trendingTabMovies' },
  { value: 'series', labelKey: 'add.trendingTabSeries' },
  { value: 'anime', labelKey: 'add.trendingTabAnime' },
]

function readShareParams(): { sharedUrl: string | null; sharedName: string | null } {
  if (typeof window === 'undefined' || !window.location.search) {
    return { sharedUrl: null, sharedName: null }
  }
  const params = new URLSearchParams(window.location.search)
  return {
    sharedUrl: extractSharedUrl(params),
    sharedName: extractSharedName(params),
  }
}

function isDiscoveryOwned(item: TMDBDiscoveryItem): boolean {
  return Boolean(item.in_library && item.local_title_id != null && item.local_title_id > 0)
}

function applyCreatedTitleToDiscovery(
  prev: TMDBDiscoveryItem[],
  target: TMDBDiscoveryItem,
  created: Title,
  fallbackStatus: TitleStatus
): TMDBDiscoveryItem[] {
  return prev.map((it) =>
    it.type === target.type && it.tmdb_id === target.tmdb_id
      ? {
          ...it,
          in_library: true,
          local_title_id: created.id,
          status: created.status ?? fallbackStatus,
          my_rating: created.my_rating ?? null,
          imdb_id: created.imdb_id ?? it.imdb_id ?? null,
          radarr_id: created.radarr_id ?? null,
          sonarr_id: created.sonarr_id ?? null,
        }
      : it
  )
}

function restoreUnownedDiscovery(
  prev: TMDBDiscoveryItem[],
  target: TMDBDiscoveryItem
): TMDBDiscoveryItem[] {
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

export function Add({ path: _ }: { path?: string }) {
  const { t } = useTranslation()
  const { showUndo } = useUndo()
  const invalidateTitleStore = useTitleStore((st) => st.invalidate)
  const [query, setQuery] = useState(() => {
    const { sharedUrl, sharedName } = readShareParams()
    return sharedUrl ?? sharedName ?? ''
  })
  const [results, setResults] = useState<SearchItem[]>([])
  const [loading, setLoading] = useState(false)
  const [hideInLibrary, setHideInLibrary] = useState(false)
  const [batchOpen, setBatchOpen] = useState(false)

  const [trendingType, setTrendingType] = useState<TrendingMediaType>('all')
  const [trendingItems, setTrendingItems] = useState<TMDBDiscoveryItem[]>([])
  const [trendingLoading, setTrendingLoading] = useState(() => {
    const { sharedUrl, sharedName } = readShareParams()
    return !(sharedUrl || sharedName)
  })
  const [trendingError, setTrendingError] = useState<string | null>(null)
  const [trendingActionError, setTrendingActionError] = useState<string | null>(null)
  const [trendingReloadNonce, setTrendingReloadNonce] = useState(0)
  const [addingTrendingKeys, setAddingTrendingKeys] = useState<Record<string, boolean>>({})

  const inputRef = useRef<HTMLInputElement>(null)
  const isMountedRef = useRef(true)

  useEffect(() => {
    isMountedRef.current = true
    return () => {
      isMountedRef.current = false
    }
  }, [])

  const trimmedQuery = query.trim()
  const hasQuery = trimmedQuery.length > 0
  const urlType = trimmedQuery ? detectUrlType(trimmedQuery) : null

  const displayedResults = hideInLibrary ? results.filter((r) => !r.localTitleId) : results

  const hasTrendingInLibrary = useMemo(
    () => trendingItems.some((item) => isDiscoveryOwned(item)),
    [trendingItems]
  )

  const displayedTrending = useMemo(
    () => (hideInLibrary ? trendingItems.filter((item) => !isDiscoveryOwned(item)) : trendingItems),
    [trendingItems, hideInLibrary]
  )

  useEffect(() => {
    inputRef.current?.focus()

    const { sharedUrl, sharedName } = readShareParams()
    if (sharedUrl) {
      setQuery(sharedUrl)
      const target = sharedName
        ? `/admin/validate?q=${encodeURIComponent(sharedUrl)}&name=${encodeURIComponent(sharedName)}`
        : `/admin/validate?q=${encodeURIComponent(sharedUrl)}`
      route(target)
      return
    }
    if (sharedName) {
      setQuery(sharedName)
      useSearchStore.getState().setQuery(sharedName)
      useSearchStore.getState().setSearchOnTMDB(true)
    }
  }, [])

  // Live trending feed when search query is empty
  useEffect(() => {
    if (hasQuery) {
      setTrendingLoading(false)
      setTrendingActionError(null)
      return
    }

    const controller = new AbortController()
    setTrendingLoading(true)
    setTrendingError(null)
    setTrendingActionError(null)
    setTrendingItems([])

    getTrendingDiscovery(trendingType, controller.signal)
      .then((res) => {
        if (controller.signal.aborted) return
        setTrendingItems(Array.isArray(res) ? res : [])
        setTrendingLoading(false)
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted) return
        if (err instanceof Error && err.name === 'AbortError') return
        const fallback = translate(getLocale(), 'add.trendingLoadFailed')
        setTrendingItems([])
        setTrendingError(err instanceof Error && err.message ? err.message : fallback)
        setTrendingLoading(false)
      })

    return () => controller.abort()
  }, [hasQuery, trendingType, trendingReloadNonce])

  // Debounced live search across TMDB, AniList, and local library
  useEffect(() => {
    const trimmed = query.trim()
    if (!trimmed || urlType) {
      setResults([])
      setLoading(false)
      return
    }

    let cancelled = false
    setLoading(true)

    const timer = setTimeout(async () => {
      try {
        const [tmdbRes, anilistRes, localRes] = await Promise.allSettled([
          apiFetch<Array<{ id: number; title: string; year: number; poster_url: string | null; type?: string; overview?: string }>>(
            `/tmdb/search?query=${encodeURIComponent(trimmed)}&type=all`
          ),
          apiFetch<Array<{ id: number; title: string; year?: number | null; format?: string; poster_url?: string | null; english_title?: string; romaji_title?: string }>>(
            `/anilist/search?query=${encodeURIComponent(trimmed)}`
          ),
          apiFetch<{ titles: Title[] }>(`/titles?q=${encodeURIComponent(trimmed)}`),
        ])

        if (cancelled) return

        const localTitles: Title[] = localRes.status === 'fulfilled' && localRes.value && localRes.value.titles ? localRes.value.titles : []

        const items: SearchItem[] = []

        // Process TMDB results
        if (tmdbRes.status === 'fulfilled' && Array.isArray(tmdbRes.value)) {
          for (const tmdb of tmdbRes.value) {
            const isSeries = tmdb.type === 'tv'
            const item: SearchItem = {
              id: `tmdb-${tmdb.id}`,
              title: tmdb.title,
              year: tmdb.year,
              type: isSeries ? 'series' : 'movie',
              isAnime: false,
              posterUrl: tmdb.poster_url,
              overview: tmdb.overview ?? '',
              source: 'TMDB',
              tmdbId: tmdb.id,
            }

            const localHit = localTitles.find((t) => {
              if (t.tmdb_id && t.tmdb_id === tmdb.id) return true
              const localName = getName(t).toLowerCase()
              const searchName = tmdb.title.toLowerCase()
              return localName === searchName && (!tmdb.year || !t.year || t.year === tmdb.year)
            })
            if (localHit) {
              item.localTitleId = localHit.id
              if (localHit.imdb_id) item.imdbId = localHit.imdb_id
            }

            items.push(item)
          }
        }

        // Process AniList results
        if (anilistRes.status === 'fulfilled' && Array.isArray(anilistRes.value)) {
          for (const al of anilistRes.value) {
            const itemTitle = al.title || al.english_title || al.romaji_title || ''
            if (!itemTitle) continue

            // Deduplicate if already present from TMDB by title and year
            const duplicate = items.some(
              (it) => it.title.toLowerCase() === itemTitle.toLowerCase() && it.year === (al.year ?? 0)
            )
            if (duplicate) continue

            const isMovie = al.format === 'MOVIE'
            const item: SearchItem = {
              id: `anilist-${al.id}`,
              title: itemTitle,
              year: al.year ?? 0,
              type: isMovie ? 'movie' : 'series',
              isAnime: true,
              posterUrl: al.poster_url ?? null,
              overview: '',
              source: 'AniList',
              anilistId: al.id,
            }

            const localHit = localTitles.find((t) => {
              if (t.anilist_id && t.anilist_id === al.id) return true
              const localName = getName(t).toLowerCase()
              const searchName = itemTitle.toLowerCase()
              return localName === searchName && (!al.year || !t.year || t.year === al.year)
            })
            if (localHit) {
              item.localTitleId = localHit.id
              if (localHit.imdb_id) item.imdbId = localHit.imdb_id
            }

            items.push(item)
          }
        }

        setResults(items)
      } catch {
        if (!cancelled) setResults([])
      } finally {
        if (!cancelled) setLoading(false)
      }
    }, 300)

    return () => {
      cancelled = true
      clearTimeout(timer)
    }
  }, [query, urlType])

  const handleSubmit = () => {
    if (!query.trim()) return
    route(`/admin/validate?q=${encodeURIComponent(query.trim())}`)
  }

  const handleKeyDown = (e: KeyboardEvent) => {
    if (e.key === 'Enter') handleSubmit()
  }

  const handleAdd = async (item: SearchItem, status: TitleStatus) => {
    if (item.localTitleId || item.adding) return
    setResults((prev) => prev.map((r) => (r.id === item.id ? { ...r, adding: true } : r)))
    try {
      const created = await apiFetch<Title>('/titles', {
        method: 'POST',
        body: JSON.stringify({
          type: item.type,
          is_anime: item.isAnime,
          year: item.year,
          status,
          match_status: 'confirmed',
          names: [{ name: item.title, language: 'en', is_primary: true }],
          cover_url: item.posterUrl,
          tmdb_id: item.tmdbId,
          anilist_id: item.anilistId,
        }),
      })

      void invalidateTitleStore()
      if (!isMountedRef.current) return

      setResults((prev) =>
        prev.map((r) => (r.id === item.id ? { ...r, localTitleId: created.id, adding: false } : r))
      )

      showUndo({
        message: t('undo.titleAdded', { title: item.title }),
        onUndo: async () => {
          if (isMountedRef.current) {
            setResults((prev) =>
              prev.map((r) => (r.id === item.id ? { ...r, localTitleId: undefined } : r))
            )
          }
          await apiFetch(`/titles/${created.id}`, { method: 'DELETE' })
          void invalidateTitleStore()
        },
      })
    } catch {
      if (isMountedRef.current) {
        setResults((prev) => prev.map((r) => (r.id === item.id ? { ...r, adding: false } : r)))
      }
    }
  }

  const handleAddTrending = async (item: TMDBDiscoveryItem, status: TitleStatus) => {
    const itemKey = `${item.type}-${item.tmdb_id}`
    if (isDiscoveryOwned(item) || addingTrendingKeys[itemKey]) return

    setAddingTrendingKeys((prev) => ({ ...prev, [itemKey]: true }))
    setTrendingActionError(null)
    const prefLang = getPreferredMetadataLanguage() || 'fr'

    try {
      const created = await apiFetch<Title>('/titles', {
        method: 'POST',
        body: JSON.stringify({
          type: item.type,
          is_anime: item.is_anime,
          year: item.year,
          status,
          match_status: 'confirmed',
          names: [{ name: item.title, language: prefLang, is_primary: true }],
          cover_url: item.cover_url,
          tmdb_id: item.tmdb_id,
        }),
      })

      void invalidateTitleStore()
      if (!isMountedRef.current) return

      setTrendingItems((prev) => applyCreatedTitleToDiscovery(prev, item, created, status))

      showUndo({
        message: t('undo.titleAdded', { title: item.title }),
        onUndo: async () => {
          try {
            await apiFetch(`/titles/${created.id}`, { method: 'DELETE' })
            void invalidateTitleStore()
            if (!isMountedRef.current) return
            setTrendingItems((prev) => restoreUnownedDiscovery(prev, item))
          } catch {
            if (!isMountedRef.current) return
            setTrendingActionError(t('add.undoFailed'))
          }
        },
      })
    } catch {
      if (!isMountedRef.current) return
      setTrendingActionError(t('add.addFailed', { title: item.title }))
    } finally {
      if (isMountedRef.current) {
        setAddingTrendingKeys((prev) => {
          const next = { ...prev }
          delete next[itemKey]
          return next
        })
      }
    }
  }

  return (
    <div className={s.page}>
      {/* Top Search Bar */}
      <div className={s.searchBar}>
        <div className={s.searchBarRow}>
          <div className={s.inputWrapper}>
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="var(--ink-dim)" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <circle cx="11" cy="11" r="8" />
              <line x1="21" y1="21" x2="16.65" y2="16.65" />
            </svg>
            <input
              ref={inputRef}
              type="text"
              name="add-title"
              id="add-title"
              autocomplete="off"
              value={query}
              onInput={(e) => setQuery((e.target as HTMLInputElement).value)}
              onKeyDown={handleKeyDown}
              placeholder={t('add.placeholder')}
              className={s.input}
            />
            {query && (
              <button
                type="button"
                onClick={() => { setQuery(''); setResults([]) }}
                className={s.clearBtn}
                aria-label={t('search.clear')}
              >
                <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                  <line x1="18" y1="6" x2="6" y2="18" />
                  <line x1="6" y1="6" x2="18" y2="18" />
                </svg>
              </button>
            )}
            {urlType && (
              <button onClick={handleSubmit} className={s.goBtn}>
                {t('add.go')}
              </button>
            )}
          </div>
          <button
            type="button"
            className={s.batchBtn}
            onClick={() => setBatchOpen(true)}
          >
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <line x1="8" y1="6" x2="21" y2="6" />
              <line x1="8" y1="12" x2="21" y2="12" />
              <line x1="8" y1="18" x2="21" y2="18" />
              <line x1="3" y1="6" x2="3.01" y2="6" />
              <line x1="3" y1="12" x2="3.01" y2="12" />
              <line x1="3" y1="18" x2="3.01" y2="18" />
            </svg>
            <span>{t('batchImport.openButton')}</span>
          </button>
        </div>
      </div>

      {/* URL Detection Banner */}
      {urlType && (
        <div className={s.center}>
          <div className={s.centerContent}>
            <div className={s.urlBadge}>
              {t('add.urlDetected', { type: urlType.toUpperCase() })}
            </div>
            <p className={s.emptyText}>
              {t('add.pressEnter', { query: query.trim() })}
            </p>
          </div>
        </div>
      )}

      {/* Live Trending Feed when query is empty */}
      {!hasQuery && (
        <section className={s.trendingSection} aria-label={t('add.trendingTitle')}>
          <div className={s.trendingHeader}>
            <h2 className={s.trendingHeading}>{t('add.trendingTitle')}</h2>
            {hasTrendingInLibrary && (
              <button
                type="button"
                aria-pressed={hideInLibrary}
                className={clsx(s.filterChip, hideInLibrary && s.filterChipActive)}
                onClick={() => setHideInLibrary((prev) => !prev)}
              >
                {t('add.hideInLibrary')}
              </button>
            )}
          </div>

          <div
            className={s.trendingTabs}
            role="tablist"
            aria-label={t('add.trendingTabsAria')}
          >
            {TRENDING_TABS.map((tab) => {
              const selected = trendingType === tab.value
              return (
                <button
                  key={tab.value}
                  id={`trending-tab-${tab.value}`}
                  type="button"
                  role="tab"
                  aria-selected={selected}
                  aria-controls="trending-tabpanel"
                  className={clsx(s.trendingTab, selected && s.trendingTabActive)}
                  onClick={() => setTrendingType(tab.value)}
                >
                  {t(tab.labelKey)}
                </button>
              )
            })}
          </div>

          {trendingActionError && (
            <div className={s.errorWrap}>
              <ErrorBanner
                message={trendingActionError}
                onDismiss={() => setTrendingActionError(null)}
              />
            </div>
          )}

          <div
            id="trending-tabpanel"
            role="tabpanel"
            aria-labelledby={`trending-tab-${trendingType}`}
          >
            {trendingLoading && (
              <div
                className={s.resultsList}
                role="status"
                aria-label={t('add.trendingLoading')}
              >
                <span className={s.srOnly}>{t('add.trendingLoading')}</span>
                {[0, 1, 2, 3].map((idx) => (
                  <div key={idx} className={s.skeletonCard} aria-hidden="true">
                    <div className={s.skeletonPoster} />
                    <div className={s.skeletonBody}>
                      <div className={s.skeletonLine} />
                      <div className={s.skeletonLineShort} />
                      <div className={s.skeletonLineWide} />
                    </div>
                  </div>
                ))}
              </div>
            )}

            {!trendingLoading && trendingError && (
              <ErrorBanner
                message={trendingError}
                onRetry={() => setTrendingReloadNonce((n) => n + 1)}
              />
            )}

            {!trendingLoading && !trendingError && trendingItems.length === 0 && (
              <div className={s.center}>
                <div className={s.centerContent}>
                  <div className={s.emptyIcon}>
                    <svg width="28" height="28" viewBox="0 0 24 24" fill="none" stroke="var(--ink-mute)" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                      <circle cx="12" cy="12" r="10" />
                      <line x1="12" y1="8" x2="12" y2="16" />
                      <line x1="8" y1="12" x2="16" y2="12" />
                    </svg>
                  </div>
                  <div className={s.emptyText}>{t('add.emptyTitle')}</div>
                  <div className={s.emptyHint}>{t('add.emptyHint')}</div>
                </div>
              </div>
            )}

            {!trendingLoading &&
              !trendingError &&
              trendingItems.length > 0 &&
              displayedTrending.length === 0 && (
                <div className={s.allHiddenNotice}>
                  <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <path d="M22 11.08V12a10 10 0 1 1-5.93-9.14" />
                    <polyline points="22 4 12 14.01 9 11.01" />
                  </svg>
                  <span>{t('add.trendingAllInLibrary')}</span>
                </div>
              )}

            {!trendingLoading && !trendingError && displayedTrending.length > 0 && (
              <div className={s.resultsList}>
                {displayedTrending.map((item) => {
                  const itemKey = `${item.type}-${item.tmdb_id}`
                  const isOwned = isDiscoveryOwned(item)
                  const isBusy = Boolean(addingTrendingKeys[itemKey])
                  const typeLabel =
                    item.type === 'movie'
                      ? item.is_anime
                        ? `${t('add.movie')} • ${t('add.anime')}`
                        : t('add.movie')
                      : item.is_anime
                        ? t('add.anime')
                        : t('add.series')

                  return (
                    <div
                      key={itemKey}
                      className={clsx(s.resultCard, isOwned && s.cardInLibrary)}
                    >
                      {isOwned && (
                        <a
                          href={routeTo.title(item.local_title_id!)}
                          className={s.stretchedLink}
                          aria-label={item.title}
                          onClick={(e) => {
                            if (
                              e.metaKey ||
                              e.ctrlKey ||
                              e.shiftKey ||
                              e.altKey ||
                              e.button === 1
                            ) {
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
                          className={s.poster}
                          alt={item.title}
                        />
                      </div>

                      <div className={s.resultInfo}>
                        <div className={s.titleRow}>
                          <span className={s.titleName} title={item.title}>
                            {item.title}
                          </span>
                          <ExternalLinks
                            tmdbId={item.tmdb_id}
                            imdbId={item.imdb_id}
                            type={item.type}
                          />
                        </div>

                        <div className={s.subRow}>
                          <span>
                            {typeLabel}
                            {item.year > 0 ? ` • ${item.year}` : ''}
                          </span>
                          {item.vote_average > 0 && (
                            <>
                              {' • '}
                              <span
                                className={s.tmdbScore}
                                aria-label={t('add.tmdbScoreAria', {
                                  score: item.vote_average.toFixed(1),
                                })}
                              >
                                ★ {item.vote_average.toFixed(1)}
                              </span>
                            </>
                          )}
                        </div>

                        {item.overview && <p className={s.overview}>{item.overview}</p>}

                        <div className={s.actionsRow}>
                          {isOwned ? (
                            <>
                              <span className={s.inLibraryLink}>
                                {t('add.inLibrary')} ↗
                              </span>
                              {item.status && <StatusBadge status={item.status} />}
                              {item.my_rating != null && item.my_rating > 0 && (
                                <span className={s.personalRatingBadge}>
                                  {t('add.personalRating', { rating: item.my_rating })}
                                </span>
                              )}
                            </>
                          ) : (
                            <>
                              <button
                                type="button"
                                disabled={isBusy}
                                onClick={() => void handleAddTrending(item, 'plan_to_watch')}
                                className={s.btnAction}
                              >
                                {isBusy ? '...' : t('add.planToWatch')}
                              </button>
                              <button
                                type="button"
                                disabled={isBusy}
                                onClick={() => void handleAddTrending(item, 'watching')}
                                className={clsx(s.btnAction, s.btnActionPrimary)}
                              >
                                {isBusy ? '...' : t('add.watching')}
                              </button>
                            </>
                          )}
                        </div>
                      </div>
                    </div>
                  )
                })}
              </div>
            )}
          </div>
        </section>
      )}

      {/* Loading Indicator */}
      {loading && query.trim() && !urlType && (
        <div className={s.loadingNotice}>
          {t('add.searching')}
        </div>
      )}

      {/* Search Results List */}
      {!urlType && results.length > 0 && (
        <>
          {results.some((r) => r.localTitleId) && (
            <div className={s.resultsHeader}>
              <button
                type="button"
                aria-pressed={hideInLibrary}
                className={clsx(s.filterChip, hideInLibrary && s.filterChipActive)}
                onClick={() => setHideInLibrary((prev) => !prev)}
              >
                {t('add.hideInLibrary')}
              </button>
            </div>
          )}

          {displayedResults.length === 0 ? (
            <div className={s.allHiddenNotice}>
              <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M22 11.08V12a10 10 0 1 1-5.93-9.14" />
                <polyline points="22 4 12 14.01 9 11.01" />
              </svg>
              <span>{t('add.allExternalInLibrary')}</span>
            </div>
          ) : (
            <div className={s.resultsList}>
              {displayedResults.map((r) => {
                const cardContent = (
                  <>
                    <div className={s.posterWrap}>
                      <CoverImage
                        coverUrl={r.posterUrl}
                        type={r.type}
                        is_anime={r.isAnime}
                        className={s.poster}
                        alt={r.title}
                      />
                    </div>

                    <div className={s.resultInfo}>
                      <div className={s.titleRow}>
                        <span className={s.titleName} title={r.title}>{r.title}</span>
                        <ExternalLinks
                          tmdbId={r.tmdbId}
                          anilistId={r.anilistId}
                          imdbId={r.imdbId}
                          type={r.type}
                        />
                      </div>

                      <div className={s.subRow}>
                        {r.type === 'movie' ? t('add.movie') : r.isAnime ? t('add.anime') : t('add.series')} {r.year > 0 ? `• ${r.year}` : ''}
                      </div>

                      {r.overview && (
                        <p className={s.overview}>{r.overview}</p>
                      )}

                      <div className={s.actionsRow}>
                        {r.localTitleId ? (
                          <span className={s.inLibraryLink}>
                            {t('add.inLibrary')} ↗
                          </span>
                        ) : (
                          <>
                            <button
                              type="button"
                              disabled={r.adding}
                              onClick={() => handleAdd(r, 'plan_to_watch')}
                              className={s.btnAction}
                            >
                              {r.adding ? '...' : t('add.planToWatch')}
                            </button>
                            <button
                              type="button"
                              disabled={r.adding}
                              onClick={() => handleAdd(r, 'watching')}
                              className={clsx(s.btnAction, s.btnActionPrimary)}
                            >
                              {r.adding ? '...' : t('add.watching')}
                            </button>
                          </>
                        )}
                      </div>
                    </div>
                  </>
                )

                return (
                  <div key={r.id} className={clsx(s.resultCard, r.localTitleId && s.cardInLibrary)}>
                    {r.localTitleId && (
                      <a
                        href={routeTo.title(r.localTitleId)}
                        className={s.stretchedLink}
                        aria-label={r.title}
                        onClick={(e) => {
                          if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button === 1) return
                          e.preventDefault()
                          route(routeTo.title(r.localTitleId!))
                        }}
                      />
                    )}
                    {cardContent}
                  </div>
                )
              })}
            </div>
          )}
        </>
      )}

      {/* No results message */}
      {!loading && !urlType && query.trim() && results.length === 0 && (
        <div className={s.center}>
          <div className={s.centerContent}>
            <div className={s.emptyText}>
              {t('add.noResults', { query: query.trim() })}
            </div>
          </div>
        </div>
      )}

      <BatchImportSheet open={batchOpen} onClose={() => setBatchOpen(false)} />
    </div>
  )
}

