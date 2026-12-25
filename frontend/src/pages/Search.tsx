import type { ComponentChildren } from 'preact'
import { useEffect, useMemo, useState } from 'preact/hooks'
import { route } from 'preact-router'
import clsx from 'clsx'
import type { Title, TitleStatus, DiscoveryItem, PersonRole } from '../types'
import { useTranslation, type TranslationKey } from '../i18n'
import { useTitleStore, useSearchStore, hasActiveFilters } from '../store'
import { getName, getTypeLabel } from '../utils'
import { apiFetch } from '../api'
import { routeTo } from '../routes'
import { useUndo } from '../context/UndoContext'
import { StatusBadge } from '../components/StatusBadge'
import { TypeBadge } from '../components/TypeBadge'
import { ArrBadge } from '../components/ArrBadge'
import { ErrorBanner } from '../components/ErrorBanner'
import { BottomSheet } from '../components/BottomSheet'
import { CoverImage } from '../components/CoverImage'
import { ExternalLinks } from '../components/ExternalLinks'
import { PosterCard } from '../components/PosterCard'
import { SearchBar } from '../components/SearchBar'
import { PullToRefresh } from '../components/PullToRefresh'
import { useScrollRestoration } from '../hooks/useScrollRestoration'
import { useIsDesktop } from '../hooks/useIsDesktop'
import s from './Search.module.css'

function getPersonRoleLabel(role: PersonRole, t: (key: TranslationKey) => string): string {
  switch (role) {
    case 'director':
      return t('stats.director')
    case 'writer':
      return t('stats.writer')
    case 'composer':
      return t('stats.composer')
    case 'actor':
      return t('stats.actor')
  }
}

function getMetadata(t: Title) {
  const parts = [getTypeLabel(t.type), String(t.year)]
  const seasons = t.seasons ?? []
  if (t.type !== 'movie' && seasons.length > 0) {
    const ss = seasons[seasons.length - 1]
    const w = ss.watched_count ?? (ss.episodes ?? []).filter((e) => e.watched).length
    const totalEp = ss.total_episodes ?? ss.episode_count ?? (ss.episodes ?? []).length
    parts.push(`S${ss.season_number} ${w}/${totalEp}`)
  }
  if (t.my_rating) parts.push(`\u2605 ${t.my_rating}`)
  return parts.join(' \u00b7 ')
}

interface SearchProps {
  path?: string
  url?: string
  mergeSourceId?: string
  mergeSourceName?: string
  matches?: Record<string, string | undefined>
  filterOpen?: boolean
  onToggleFilters?: () => void
  desktopFilterDrawer?: ComponentChildren
  activeFilterCount?: number
}

export function Search({
  path: _,
  url,
  mergeSourceId: propsMergeSourceId,
  mergeSourceName: propsMergeSourceName,
  matches,
  filterOpen = false,
  onToggleFilters,
  desktopFilterDrawer,
  activeFilterCount = 0,
}: SearchProps) {
  const { t } = useTranslation()
  const { showUndo } = useUndo()
  const isDesktop = useIsDesktop()
  const filter = useTitleStore(s => s.filter)
  const query = useSearchStore(s => s.query)
  const results = useSearchStore(s => s.results)
  const peopleResults = useSearchStore(s => s.peopleResults) ?? []
  const loadingPeople = useSearchStore(s => s.loadingPeople) ?? false
  const total = useSearchStore(s => s.total)
  const hasMore = useSearchStore(s => s.hasMore)
  const loading = useSearchStore(s => s.loading)
  useScrollRestoration('search', !loading)
  const loadingMore = useSearchStore(s => s.loadingMore)
  const error = useSearchStore(s => s.error)
  const search = useSearchStore(s => s.search)
  const loadMore = useSearchStore(s => s.loadMore)
  const searchOnTMDB = useSearchStore(s => s.searchOnTMDB)
  const setSearchOnTMDB = useSearchStore(s => s.setSearchOnTMDB)
  const sort = useSearchStore(s => s.sort)
  const discoveryResults = useSearchStore(s => s.discoveryResults) ?? []
  const setDiscoveryResults = useSearchStore(s => s.setDiscoveryResults) ?? (() => {})
  const loadingDiscovery = useSearchStore(s => s.loadingDiscovery) ?? false
  const setLoadingDiscovery = useSearchStore(s => s.setLoadingDiscovery) ?? (() => {})

  const hasActive = hasActiveFilters(filter)
  const hasQuery = Boolean(query.trim())
  const isSearching = hasQuery || hasActive

  const [viewMode, setViewMode] = useState<'grid' | 'list'>(() => {
    try {
      const stored = localStorage.getItem('trackarr_search_view_mode')
      return stored === 'list' ? 'list' : 'grid'
    } catch {
      return 'grid'
    }
  })

  const handleSetViewMode = (mode: 'grid' | 'list') => {
    setViewMode(mode)
    try {
      localStorage.setItem('trackarr_search_view_mode', mode)
    } catch {
      // ignore
    }
  }

  const params = useMemo(() => {
    if (url && url.includes('?')) {
      return new URLSearchParams(url.slice(url.indexOf('?')))
    }
    if (typeof window !== 'undefined' && window.location.search) {
      return new URLSearchParams(window.location.search)
    }
    return new URLSearchParams()
  }, [url])

  const mergeSourceId = propsMergeSourceId ?? matches?.mergeSourceId ?? params.get('mergeSourceId')
  const mergeSourceName = propsMergeSourceName ?? matches?.mergeSourceName ?? params.get('mergeSourceName')

  const filteredResults = useMemo(() => {
    if (!mergeSourceId) return results
    const sourceIdNum = Number(mergeSourceId)
    return results.filter((t) => t.id !== sourceIdNum)
  }, [results, mergeSourceId])

  const [mergeTarget, setMergeTarget] = useState<Title | null>(null)
  const [targetSeason, setTargetSeason] = useState(1)
  const [merging, setMerging] = useState(false)
  const [mergeError, setMergeError] = useState<string | null>(null)

  useEffect(() => {
    if (mergeSourceId) {
      useSearchStore.getState().setSearchOnTMDB(false)
      if (mergeSourceName) {
        useSearchStore.getState().setQuery(mergeSourceName)
      }
    }
  }, [mergeSourceId, mergeSourceName])

  useEffect(() => {
    const trimmed = query.trim()
    const searchOpts = mergeSourceId ? { includePeople: false } : undefined
    if (!trimmed) {
      search(filter, searchOpts)
      return
    }
    const timer = setTimeout(() => {
      search(filter, searchOpts)
    }, 150)
    return () => clearTimeout(timer)
  }, [
    search,
    query,
    mergeSourceId,
    filter.status,
    filter.type,
    filter.is_anime,
    filter.match_status,
    filter.series_status,
    filter.decade,
    filter.release_from,
    filter.release_to,
    filter.include_no_release,
    filter.genres,
    filter.genre_op,
    filter.origin_country,
    filter.my_rating_min,
    filter.tmdb_rating_min,
    sort.field,
    sort.order,
  ])

  // Load TMDB & AniList discovery results when toggle is on. Debounced.
  useEffect(() => {
    if (!searchOnTMDB || !query.trim()) {
      setDiscoveryResults([])
      setLoadingDiscovery(false)
      return
    }
    const trimmed = query.trim()
    let cancelled = false
    setLoadingDiscovery(true)
    const timer = setTimeout(async () => {
      try {
        const [tmdbRes, anilistRes] = await Promise.allSettled([
          apiFetch<Array<{ id: number; title: string; year: number; poster_url: string | null; type?: string; overview?: string; is_anime?: boolean }>>(
            `/tmdb/search?query=${encodeURIComponent(trimmed)}&type=all`
          ),
          apiFetch<Array<{ id: number; title: string; year?: number | null; format?: string; poster_url?: string | null; english_title?: string; romaji_title?: string }>>(
            `/anilist/search?query=${encodeURIComponent(trimmed)}`
          ),
        ])

        if (cancelled) return

        const items: DiscoveryItem[] = []

        if (tmdbRes.status === 'fulfilled' && Array.isArray(tmdbRes.value)) {
          for (const tmdb of tmdbRes.value) {
            const isSeries = tmdb.type === 'tv'
            const item: DiscoveryItem = {
              id: `tmdb-${tmdb.id}`,
              title: tmdb.title,
              year: tmdb.year,
              type: isSeries ? 'series' : 'movie',
              isAnime: isSeries && Boolean(tmdb.is_anime),
              posterUrl: tmdb.poster_url,
              source: 'TMDB',
              tmdbId: tmdb.id,
            }
            items.push(item)
          }
        }

        if (anilistRes.status === 'fulfilled' && Array.isArray(anilistRes.value)) {
          for (const al of anilistRes.value) {
            const itemTitle = al.title || al.english_title || al.romaji_title || ''
            if (!itemTitle) continue
            if (items.some(it => it.title.toLowerCase() === itemTitle.toLowerCase() && it.year === (al.year ?? 0))) continue

            const item: DiscoveryItem = {
              id: `anilist-${al.id}`,
              title: itemTitle,
              year: al.year ?? 0,
              type: al.format === 'MOVIE' ? 'movie' : 'series',
              isAnime: true,
              posterUrl: al.poster_url ?? null,
              source: 'AniList',
              anilistId: al.id,
            }
            items.push(item)
          }
        }

        setDiscoveryResults(items)
      } catch {
        if (!cancelled) setDiscoveryResults([])
      } finally {
        if (!cancelled) setLoadingDiscovery(false)
      }
    }, 350)
    return () => { cancelled = true; clearTimeout(timer) }
  }, [searchOnTMDB, query, setDiscoveryResults, setLoadingDiscovery])

  const [justAddedIds, setJustAddedIds] = useState<Set<string>>(() => new Set())

  useEffect(() => {
    setJustAddedIds(new Set())
  }, [query])

  const discoveryItems = useMemo(() => {
    return discoveryResults.map((item) => {
      if (item.localTitleId) return item
      const localHit = results.find(
        (t) =>
          (item.tmdbId && t.tmdb_id === item.tmdbId) ||
          (item.anilistId && t.anilist_id === item.anilistId) ||
          (getName(t).toLowerCase() === item.title.toLowerCase() && (!item.year || !t.year || t.year === item.year))
      )
      if (localHit) {
        return { ...item, localTitleId: localHit.id, imdbId: localHit.imdb_id ?? undefined }
      }
      return item
    })
  }, [discoveryResults, results])

  const { availableDiscoveryItems, hiddenInLibraryCount } = useMemo(() => {
    let hidden = 0
    const available: DiscoveryItem[] = []
    for (const item of discoveryItems) {
      if (item.localTitleId && !justAddedIds.has(item.id)) {
        hidden++
      } else {
        available.push(item)
      }
    }
    return { availableDiscoveryItems: available, hiddenInLibraryCount: hidden }
  }, [discoveryItems, justAddedIds])

  const handleAddDiscovery = async (item: DiscoveryItem, status: TitleStatus) => {
    if (item.localTitleId || item.adding) return
    setDiscoveryResults((prev) => prev.map((r) => (r.id === item.id ? { ...r, adding: true } : r)))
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

      setJustAddedIds((prev) => new Set(prev).add(item.id))
      setDiscoveryResults((prev) =>
        prev.map((r) => (r.id === item.id ? { ...r, localTitleId: created.id, adding: false } : r))
      )
      void useTitleStore.getState().invalidate()

      showUndo({
        message: t('undo.titleAdded', { title: item.title }),
        onUndo: async () => {
          setJustAddedIds((prev) => {
            const next = new Set(prev)
            next.delete(item.id)
            return next
          })
          setDiscoveryResults((prev) =>
            prev.map((r) => (r.id === item.id ? { ...r, localTitleId: undefined } : r))
          )
          await apiFetch(`/titles/${created.id}`, { method: 'DELETE' })
          void useTitleStore.getState().invalidate()
        },
      })
    } catch {
      setDiscoveryResults((prev) => prev.map((r) => (r.id === item.id ? { ...r, adding: false } : r)))
    }
  }

  const isMergeMode = Boolean(mergeSourceId)
  const visiblePeople = !isMergeMode && hasQuery ? peopleResults : []
  const isPeopleInFlight = !isMergeMode && hasQuery && loadingPeople

  const retry = () => search(filter, isMergeMode ? { includePeople: false } : undefined)

  const handleMerge = async () => {
    if (!mergeSourceId || !mergeTarget || merging) return
    setMerging(true)
    setMergeError(null)
    try {
      await apiFetch(`/titles/${mergeSourceId}/merge`, {
        method: 'POST',
        body: JSON.stringify({
          target_id: mergeTarget.id,
          season_offset: mergeTarget.type === 'series' ? targetSeason - 1 : 0,
        }),
      })
      route(routeTo.title(mergeTarget.id))
    } catch (e) {
      setMergeError(t('search.mergeError'))
      setMerging(false)
    }
  }

  const hasMatchedAlt = (t: Title) =>
    t.matched_name && t.matched_name !== getName(t)

  return (
    <PullToRefresh onRefresh={retry} disabled={filterOpen || Boolean(mergeTarget)}>
      <div className={s.page}>
        {/* Desktop Sticky Header */}
        {isDesktop && (
          <header className={s.desktopHeader}>
            <div className={s.desktopHeaderInner}>
              <SearchBar
                variant="top"
                showTMDBToggle={!mergeSourceId}
                isFiltersOpen={filterOpen}
                onToggleFilters={onToggleFilters}
                activeFilterCount={activeFilterCount}
              >
                {!mergeSourceId && (
                  <div className={s.viewSwitcher} role="group" aria-label={t('search.viewMode')}>
                    <button
                      type="button"
                      className={clsx(s.viewBtn, viewMode === 'grid' && s.viewBtnActive)}
                      onClick={() => handleSetViewMode('grid')}
                      aria-label={t('search.viewGrid')}
                      title={t('search.viewGrid')}
                    >
                      <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                        <rect x="3" y="3" width="7" height="7" />
                        <rect x="14" y="3" width="7" height="7" />
                        <rect x="14" y="14" width="7" height="7" />
                        <rect x="3" y="14" width="7" height="7" />
                      </svg>
                    </button>
                    <button
                      type="button"
                      className={clsx(s.viewBtn, viewMode === 'list' && s.viewBtnActive)}
                      onClick={() => handleSetViewMode('list')}
                      aria-label={t('search.viewList')}
                      title={t('search.viewList')}
                    >
                      <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                        <line x1="8" y1="6" x2="21" y2="6" />
                        <line x1="8" y1="12" x2="21" y2="12" />
                        <line x1="8" y1="18" x2="21" y2="18" />
                        <line x1="3" y1="6" x2="3.01" y2="6" />
                        <line x1="3" y1="12" x2="3.01" y2="12" />
                        <line x1="3" y1="18" x2="3.01" y2="18" />
                      </svg>
                    </button>
                  </div>
                )}
              </SearchBar>
            </div>
            {desktopFilterDrawer && filterOpen && (
              <div className={s.desktopFiltersSlot}>
                {desktopFilterDrawer}
              </div>
            )}
          </header>
        )}

        {/* Results area */}
        <div className={s.results}>
          {!isSearching && (
            <div className={s.emptyState}>
              <div className={s.emptyInner}>
                <div className={s.emptyIcon}>
                  <svg width="28" height="28" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <circle cx="11" cy="11" r="8" /><line x1="21" y1="21" x2="16.65" y2="16.65" />
                  </svg>
                </div>
                <div className={s.emptyText}>
                  {mergeSourceId ? t('search.emptyMerge') : t('search.emptyState')}
                </div>
                <div className={s.emptySubtext}>
                  {mergeSourceId
                    ? t('search.emptyMergeSub', { name: mergeSourceName ?? '' })
                    : t('search.emptyStateSub')}
                </div>
              </div>
            </div>
          )}

          {isSearching && error && <ErrorBanner message={error} onRetry={retry} />}

          {visiblePeople.length > 0 && (
            <section className={s.peopleSection} aria-label={t('search.peopleResults')}>
              <div className={clsx(s.sectionDivider, isDesktop && viewMode === 'grid' && !isMergeMode && s.sectionDividerGrid)}>
                <span>{t('search.peopleResults')}</span>
              </div>
              <div className={clsx(s.peopleList, isDesktop && viewMode === 'grid' && !isMergeMode && s.peopleGrid)}>
                {visiblePeople.map((person) => (
                  <a
                    key={person.name}
                    href={routeTo.person(person.name)}
                    onClick={(e) => {
                      if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button === 1) return
                      e.preventDefault()
                      e.stopPropagation()
                      route(routeTo.person(person.name))
                    }}
                    className={s.personCard}
                  >
                    <div className={s.personAvatar} aria-hidden="true">
                      <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                        <path d="M20 21v-2a4 4 0 0 0-4-4H8a4 4 0 0 0-4 4v2" />
                        <circle cx="12" cy="7" r="4" />
                      </svg>
                    </div>
                    <div className={s.personBody}>
                      <div className={s.personName}>{person.name}</div>
                      <div className={s.personMeta}>
                        <span className={s.personRoles}>
                          {person.roles.map((role) => (
                            <span key={role} className={s.personRoleBadge}>
                              {getPersonRoleLabel(role, t)}
                            </span>
                          ))}
                        </span>
                        <span className={s.personTitleCount}>
                          {t('search.personTitleCount', {
                            count: person.title_count,
                            plural: person.title_count === 1 ? '' : 's',
                          })}
                        </span>
                      </div>
                    </div>
                    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" className={s.cardChevron}>
                      <polyline points="9 18 15 12 9 6" />
                    </svg>
                  </a>
                ))}
              </div>
            </section>
          )}

          {filteredResults.length > 0 && (
            <>
              <div className={s.resultCount}>
                <span className={s.resultCountText}>
                  {total === 1
                    ? (hasQuery
                        ? t('search.resultCountSingle', { query: query.trim() })
                        : t('search.resultCountNoQuerySingle'))
                    : (hasQuery
                        ? t('search.resultCount', { count: results.length, total, query: query.trim() })
                        : t('search.resultCountNoQuery', { count: results.length, total }))}
                </span>
              </div>

              {isDesktop && viewMode === 'grid' && !mergeSourceId ? (
                <div className={s.posterGrid}>
                  {filteredResults.map((t) => (
                    <PosterCard key={t.id} title={t} />
                  ))}
                </div>
              ) : (
                <div className={s.cardList}>
                  {filteredResults.map((t) => (
                    <a
                      key={t.id}
                      href={mergeSourceId ? undefined : routeTo.title(t.id)}
                      data-native={mergeSourceId ? 'true' : undefined}
                      role={mergeSourceId ? 'button' : undefined}
                      tabIndex={mergeSourceId ? 0 : undefined}
                      onClick={(e) => {
                        if (mergeSourceId) {
                          e.preventDefault()
                          e.stopPropagation()
                          setMergeTarget(t)
                          setTargetSeason(1)
                        }
                      }}
                      onKeyDown={(e) => {
                        if (mergeSourceId && (e.key === 'Enter' || e.key === ' ')) {
                          e.preventDefault()
                          e.stopPropagation()
                          setMergeTarget(t)
                          setTargetSeason(1)
                        }
                      }}
                      className={s.card}
                    >
                      <div className={s.coverWrap}>
                        <CoverImage
                          coverUrl={t.cover_url}
                          type={t.type}
                          is_anime={t.is_anime}
                          alt={getName(t)}
                          className={s.cardCover}
                          iconSize="18px"
                        />
                        <div className={s.typeBadge}>
                          <TypeBadge type={t.type} size="sm" radarrId={t.radarr_id} sonarrId={t.sonarr_id} />
                        </div>
                      </div>
                      <div className={s.cardBody}>
                        <div className={s.cardHeader}>
                          <span className={s.cardTitle}>{getName(t)}</span>
                          <StatusBadge status={t.status} caughtUp={t.caught_up} />
                          <ArrBadge type={t.type} radarrId={t.radarr_id} sonarrId={t.sonarr_id} />
                        </div>
                        {hasMatchedAlt(t) && (
                          <div className={s.matchedRow}>
                            <span className={s.matchedName}>{t.matched_name}</span>
                            {t.matched_language && (
                              <span className={s.matchedLang}>{t.matched_language}</span>
                            )}
                          </div>
                        )}
                        <div className={s.cardMeta}>{getMetadata(t)}</div>
                      </div>
                      <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" className={s.cardChevron}>
                        {mergeSourceId ? (
                          <path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71" stroke="var(--accent)" />
                        ) : (
                          <polyline points="9 18 15 12 9 6" />
                        )}
                      </svg>
                    </a>
                  ))}
                </div>
              )}

              {hasMore && (
                <div className={s.loadMoreWrap}>
                  <button onClick={() => loadMore(filter)} disabled={loadingMore} className={s.loadMoreBtn}>
                    {loadingMore ? t('search.loadingMore') : t('search.loadMore')}
                  </button>
                </div>
              )}
            </>
          )}

          {isSearching && !loading && !isPeopleInFlight && results.length === 0 && visiblePeople.length === 0 && !error && (!searchOnTMDB || (!loadingDiscovery && discoveryItems.length === 0)) && (
            <div className={s.emptyPromptCard}>
              <p className={s.emptyPromptText}>
                {hasQuery
                  ? t('search.noResults', { query: query.trim() })
                  : t('library.noResults')}
              </p>
              {hasQuery && !searchOnTMDB ? (
                <div className={s.discoverPromptBox}>
                  <span className={s.discoverPromptSub}>{t('search.discoverPrompt')}</span>
                  <button
                    type="button"
                    className={s.discoverPromptBtn}
                    onClick={() => setSearchOnTMDB(true)}
                  >
                    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                      <circle cx="11" cy="11" r="8" />
                      <line x1="21" y1="21" x2="16.65" y2="16.65" />
                    </svg>
                    <span>{t('search.discoverAction')}</span>
                  </button>
                </div>
              ) : null}
            </div>
          )}

          {/* Discovery results when TMDB is active */}
          {searchOnTMDB && !mergeSourceId && (availableDiscoveryItems.length > 0 || hiddenInLibraryCount > 0) && (
            <>
              <div className={clsx(s.sectionDivider, isDesktop && viewMode === 'grid' && !mergeSourceId && s.sectionDividerGrid)}>
                <span>{t('search.tmdbResults')}</span>
                {hiddenInLibraryCount > 0 && availableDiscoveryItems.length > 0 && (
                  <span className={s.hiddenBadge}>
                    {t('search.hiddenInLibrary', { count: hiddenInLibraryCount })}
                  </span>
                )}
              </div>
              {availableDiscoveryItems.length === 0 ? (
                <div className={clsx(s.allHiddenNotice, isDesktop && viewMode === 'grid' && !mergeSourceId && s.allHiddenNoticeGrid)}>
                  <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="M22 11.08V12a10 10 0 1 1-5.93-9.14" />
                    <polyline points="22 4 12 14.01 9 11.01" />
                  </svg>
                  <span>{t('search.allExternalInLibrary')}</span>
                </div>
              ) : isDesktop && viewMode === 'grid' && !mergeSourceId ? (
                <div className={s.discoveryGrid}>
                  {availableDiscoveryItems.map((r) => {
                    const cardContent = (
                      <>
                        <div className={s.discoveryGridPosterWrap}>
                          <CoverImage
                            coverUrl={r.posterUrl}
                            type={r.type}
                            is_anime={r.isAnime}
                            alt={r.title}
                            className={s.discoveryGridCover}
                            iconSize="24px"
                          />
                          <div className={s.discoveryGridTopBadges}>
                            <TypeBadge type={r.type} size="sm" />
                            <ExternalLinks
                              tmdbId={r.tmdbId}
                              anilistId={r.anilistId}
                              imdbId={r.imdbId}
                              type={r.type}
                            />
                          </div>
                        </div>
                        <div className={s.discoveryGridBody}>
                          <span className={s.discoveryGridTitle} title={r.title}>{r.title}</span>
                          <span className={s.discoveryGridMeta}>
                            {getTypeLabel(r.type)} {r.year > 0 ? `· ${r.year}` : ''}
                          </span>
                          <div className={s.discoveryGridActions}>
                            {r.localTitleId ? (
                              <span className={s.gridInLibraryLink}>
                                {t('search.inLibrary')} ↗
                              </span>
                            ) : (
                              <>
                                <button
                                  type="button"
                                  disabled={r.adding}
                                  onClick={() => handleAddDiscovery(r, 'plan_to_watch')}
                                  className={s.btnGridAction}
                                >
                                  {r.adding ? '...' : t('search.addToPlan')}
                                </button>
                                <button
                                  type="button"
                                  disabled={r.adding}
                                  onClick={() => handleAddDiscovery(r, 'watching')}
                                  className={clsx(s.btnGridAction, s.btnActionPrimary)}
                                >
                                  {r.adding ? '...' : t('search.addToWatching')}
                                </button>
                              </>
                            )}
                          </div>
                        </div>
                      </>
                    )

                    return (
                      <div key={r.id} className={clsx(s.discoveryGridCard, r.localTitleId && s.cardInLibrary)}>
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
              ) : (
                <div className={s.discoveryList}>
                  {availableDiscoveryItems.map((r) => {
                    const cardContent = (
                      <>
                        <CoverImage
                          coverUrl={r.posterUrl}
                          type={r.type}
                          is_anime={r.isAnime}
                          alt={r.title}
                          className={s.cardCover}
                          iconSize="18px"
                        />
                        <div className={s.discoveryInfo}>
                          <div className={s.discoveryHeader}>
                            <span className={s.discoveryTitle}>{r.title}</span>
                            <ExternalLinks
                              tmdbId={r.tmdbId}
                              anilistId={r.anilistId}
                              imdbId={r.imdbId}
                              type={r.type}
                            />
                          </div>
                          <div className={s.discoveryMeta}>
                            {getTypeLabel(r.type)} {r.year > 0 ? `· ${r.year}` : ''}
                          </div>
                        </div>
                        <div className={s.discoveryActions}>
                          {r.localTitleId ? (
                            <span className={s.inLibraryLink}>
                              {t('search.inLibrary')} ↗
                            </span>
                          ) : (
                            <>
                              <button
                                type="button"
                                disabled={r.adding}
                                onClick={() => handleAddDiscovery(r, 'plan_to_watch')}
                                className={s.btnAction}
                              >
                                {r.adding ? '...' : t('search.addToPlan')}
                              </button>
                              <button
                                type="button"
                                disabled={r.adding}
                                onClick={() => handleAddDiscovery(r, 'watching')}
                                className={clsx(s.btnAction, s.btnActionPrimary)}
                              >
                                {r.adding ? '...' : t('search.addToWatching')}
                              </button>
                            </>
                          )}
                        </div>
                      </>
                    )

                    return (
                      <div key={r.id} className={clsx(s.discoveryCard, r.localTitleId && s.cardInLibrary)}>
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

          {isSearching && (loading || isPeopleInFlight || loadingDiscovery) && (
            <div className={s.statusMessage}>
              {t('search.searching')}
            </div>
          )}
        </div>

        <BottomSheet open={!!mergeTarget} onClose={() => setMergeTarget(null)} ariaLabel={t('search.mergeTitle')}>
          <div className={s.mergeDrawer}>
            <div className={s.mergeTitle}>{t('search.mergeTitle')}</div>
            <div className={s.mergeDesc}>
              {t('search.mergeDesc', {
                source: mergeSourceName ?? '',
                target: mergeTarget ? getName(mergeTarget) : '',
              })}
            </div>

            {mergeTarget?.type === 'series' && (
              <div className={s.seasonInputGroup}>
                <label htmlFor="target-season" className={s.seasonLabel}>{t('search.integrateAsSeason')}</label>
                <input
                  id="target-season"
                  type="number"
                  min="1"
                  value={targetSeason}
                  onInput={(e) => setTargetSeason(Number((e.target as HTMLInputElement).value))}
                  className={s.seasonInput}
                />
              </div>
            )}

            {mergeError && <div className={s.mergeError}>{t('search.mergeError')}</div>}

            <div className={s.mergeActions}>
              <button className={s.cancelBtn} onClick={() => setMergeTarget(null)}>{t('common.cancel')}</button>
              <button
                className={s.confirmBtn}
                onClick={handleMerge}
                disabled={merging}
              >
                {merging ? t('search.merging') : t('search.mergeNow')}
              </button>
            </div>
          </div>
        </BottomSheet>
      </div>
    </PullToRefresh>
  )
}
