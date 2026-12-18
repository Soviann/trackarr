import { useState, useEffect, useCallback, useMemo } from 'preact/hooks'
import { route } from 'preact-router'
import { routeTo } from '../routes'
import { apiFetch } from '../api'
import { getCoverUrl, formatWatchtime } from '../utils'
import { useTranslation, getLocaleTag, type TranslationKey } from '../i18n'
import type { WrappedResponse, WrappedTitleItem } from '../types'
import s from './Wrapped.module.css'

const SLIDE_DURATION_MS = 8000 // 8 seconds per slide auto-advance

type CategoryKey = 'movies' | 'series' | 'anime'

type WrappedSlide =
  | { id: 'overview'; coverUrl: string | null; accentHex?: string | null; accentClass?: string }
  | { id: `favorites-${CategoryKey}`; category: CategoryKey; titles: WrappedTitleItem[]; coverUrl: string | null; accentHex?: string | null; accentClass: string }
  | { id: 'releases-podium'; coverUrl: string | null; accentHex?: string | null; accentClass: string }
  | { id: 'binge'; coverUrl: string | null; accentHex?: string | null; accentClass: string }
  | { id: 'habits'; coverUrl: string | null; accentHex?: string | null; accentClass: string }
  | { id: 'rewatch'; coverUrl: string | null; accentHex?: string | null; accentClass: string }
  | { id: 'cast-genres'; coverUrl: string | null; accentHex?: string | null; accentClass?: string }
  | { id: 'persona'; coverUrl: string | null; accentHex?: string | null; accentClass?: string }

function hexToRgba(hex: string, alpha: number): string | null {
  const clean = hex.trim().replace('#', '')
  if (!/^[0-9a-fA-F]{6}$/.test(clean)) return null
  const r = parseInt(clean.slice(0, 2), 16)
  const g = parseInt(clean.slice(2, 4), 16)
  const b = parseInt(clean.slice(4, 6), 16)
  return `rgba(${r}, ${g}, ${b}, ${alpha})`
}

function useCountUp(target: number, durationMs = 550): number {
  const [value, setValue] = useState(target)

  useEffect(() => {
    if (typeof window === 'undefined' || typeof window.requestAnimationFrame !== 'function') {
      setValue(target)
      return
    }
    const prefersReduced =
      typeof window.matchMedia === 'function' && window.matchMedia('(prefers-reduced-motion: reduce)').matches
    if (prefersReduced || target <= 0 || !Number.isFinite(target)) {
      setValue(target)
      return
    }

    let rafId = 0
    const start = performance.now()
    const tick = (now: number) => {
      const progress = Math.min(1, (now - start) / durationMs)
      const eased = 1 - Math.pow(1 - progress, 3)
      setValue(Math.round(target * eased))
      if (progress < 1) {
        rafId = window.requestAnimationFrame(tick)
      }
    }
    setValue(0)
    rafId = window.requestAnimationFrame(tick)
    return () => window.cancelAnimationFrame(rafId)
  }, [target, durationMs])

  return value
}

const WEEKDAY_ANCHOR_DATES: Record<string, string> = {
  Sunday: '2023-01-01',
  Monday: '2023-01-02',
  Tuesday: '2023-01-03',
  Wednesday: '2023-01-04',
  Thursday: '2023-01-05',
  Friday: '2023-01-06',
  Saturday: '2023-01-07',
}

const MONTH_INDEX: Record<string, number> = {
  January: 0, February: 1, March: 2, April: 3, May: 4, June: 5,
  July: 6, August: 7, September: 8, October: 9, November: 10, December: 11,
}

function localizeWeekday(day: string): string {
  const anchor = WEEKDAY_ANCHOR_DATES[day]
  if (!anchor) return day
  return new Intl.DateTimeFormat(getLocaleTag(), { weekday: 'long', timeZone: 'UTC' }).format(new Date(`${anchor}T12:00:00Z`))
}

function localizeMonth(month: string): string {
  const idx = MONTH_INDEX[month]
  if (idx === undefined) return month
  return new Intl.DateTimeFormat(getLocaleTag(), { month: 'long', timeZone: 'UTC' }).format(new Date(Date.UTC(2023, idx, 15, 12)))
}

const CATEGORY_ORDER: CategoryKey[] = ['movies', 'series', 'anime']

const CATEGORY_META: Record<CategoryKey, { emoji: string; labelKey: TranslationKey; accentClass: string }> = {
  movies: { emoji: '🎬', labelKey: 'wrapped.categoryMovies', accentClass: s.themeMovies },
  series: { emoji: '📺', labelKey: 'wrapped.categorySeries', accentClass: s.themeSeries },
  anime: { emoji: '⛩️', labelKey: 'wrapped.categoryAnime', accentClass: s.themeAnime },
}

interface WrappedProps {
  path?: string
  year?: string
}

export function Wrapped({ year: urlYear }: WrappedProps) {
  const { t } = useTranslation()
  const [data, setData] = useState<WrappedResponse | null>(null)
  const [loading, setLoading] = useState(true)
  const [fetchError, setFetchError] = useState<string | null>(null)
  const [currentSlide, setCurrentSlide] = useState(0)
  const [isManuallyPaused, setIsManuallyPaused] = useState(false)
  const [isHolding, setIsHolding] = useState(false)
  const [slideProgress, setSlideProgress] = useState(0)

  const isPaused = isManuallyPaused || isHolding
  const queryYear = urlYear || new URLSearchParams(window.location.search).get('year') || ''

  const slides = useMemo<WrappedSlide[]>(() => {
    if (!data || data.overview.total_titles === 0) return []
    const list: WrappedSlide[] = [
      {
        id: 'overview',
        coverUrl:
          data.top_favorites.movies[0]?.cover_url ||
          data.top_favorites.series[0]?.cover_url ||
          data.top_favorites.anime[0]?.cover_url ||
          null,
      },
    ]

    for (const category of CATEGORY_ORDER) {
      const titles = data.top_favorites[category] || []
      if (titles.length > 0) {
        list.push({
          id: `favorites-${category}`,
          category,
          titles,
          coverUrl: titles[0]?.cover_url ?? null,
          accentHex: titles[0]?.accent_hex ?? null,
          accentClass: CATEGORY_META[category].accentClass,
        })
      }
    }

    const releaseChamps = CATEGORY_ORDER
      .map((cat) => data.top_releases[cat]?.[0])
      .filter((item): item is WrappedTitleItem => item != null)
      .sort((a, b) => (b.my_rating ?? 0) - (a.my_rating ?? 0) || b.watch_count - a.watch_count)
    if (releaseChamps.length > 0) {
      list.push({
        id: 'releases-podium',
        coverUrl: releaseChamps[0].cover_url ?? null,
        accentHex: releaseChamps[0].accent_hex ?? null,
        accentClass: s.themeMovies,
      })
    }

    if (data.habits && data.habits.longest_binge_eps && data.habits.longest_binge_eps > 1 && data.habits.longest_binge_title) {
      list.push({
        id: 'binge',
        coverUrl: data.habits.longest_binge_cover_url ?? null,
        accentHex: data.habits.longest_binge_accent_hex ?? null,
        accentClass: s.themeBinge,
      })
    }

    if (data.habits) {
      list.push({
        id: 'habits',
        coverUrl: null,
        accentClass: s.themeHabits,
      })
    }

    if (data.rewatch_champion) {
      list.push({
        id: 'rewatch',
        coverUrl: data.rewatch_champion.title?.cover_url ?? null,
        accentHex: data.rewatch_champion.title?.accent_hex ?? null,
        accentClass: s.themeRewatch,
      })
    }

    list.push({ id: 'cast-genres', coverUrl: null })
    list.push({ id: 'persona', coverUrl: null })
    return list
  }, [data])

  const totalSlides = slides.length

  // Load Wrapped data
  const loadData = useCallback(() => {
    setLoading(true)
    setFetchError(null)
    const endpoint = queryYear ? `/stats/wrapped?year=${encodeURIComponent(queryYear)}` : '/stats/wrapped'
    apiFetch<WrappedResponse>(endpoint)
      .then((res) => {
        setData(res)
        setCurrentSlide(0)
        setSlideProgress(0)
      })
      .catch((err) => {
        console.error('Failed to load Wrapped stats:', err)
        setFetchError(err instanceof Error ? err.message : String(err))
      })
      .finally(() => {
        setLoading(false)
      })
  }, [queryYear])

  useEffect(() => {
    loadData()
  }, [loadData])

  // Slide navigation
  const nextSlide = useCallback(() => {
    setCurrentSlide((prev) => {
      if (prev < totalSlides - 1) {
        setSlideProgress(0)
        return prev + 1
      }
      return prev
    })
  }, [totalSlides])

  const prevSlide = useCallback(() => {
    setCurrentSlide((prev) => {
      if (prev > 0) {
        setSlideProgress(0)
        return prev - 1
      }
      return 0
    })
  }, [])

  const goToSlide = (idx: number) => {
    setCurrentSlide(idx)
    setSlideProgress(0)
  }

  // Timer auto-advance (stops on the last slide to let the user review)
  useEffect(() => {
    if (loading || !data || totalSlides === 0 || isPaused || currentSlide >= totalSlides - 1) return

    const interval = 50
    const step = (interval / SLIDE_DURATION_MS) * 100

    const timer = setInterval(() => {
      setSlideProgress((prev) => {
        if (prev + step >= 100) {
          nextSlide()
          return 0
        }
        return prev + step
      })
    }, interval)

    return () => clearInterval(timer)
  }, [loading, data, totalSlides, isPaused, nextSlide, currentSlide])

  // Keyboard navigation
  useEffect(() => {
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'ArrowRight') {
        e.preventDefault()
        nextSlide()
      } else if (e.key === 'ArrowLeft') {
        e.preventDefault()
        prevSlide()
      } else if (e.key === ' ' || e.key === 'p' || e.key === 'P') {
        e.preventDefault()
        setIsManuallyPaused((prev) => !prev)
      } else if (e.key === 'Escape') {
        e.preventDefault()
        route(routeTo.stats())
      }
    }
    window.addEventListener('keydown', handleKeyDown)
    return () => window.removeEventListener('keydown', handleKeyDown)
  }, [nextSlide, prevSlide])

  const handleYearChange = (e: Event) => {
    const selected = (e.target as HTMLSelectElement).value
    route(routeTo.wrapped(parseInt(selected, 10)))
  }

  if (loading) {
    return (
      <div className={s.container}>
        <div className={s.topBar}>
          <div className={s.headerControls}>
            <div className={s.brand}>
              <span>Trackarr Wrapped</span>
            </div>
            <button className={s.controlBtn} onClick={() => route(routeTo.stats())} title={t('wrapped.backToStats')}>
              ✕
            </button>
          </div>
        </div>
        <div className={s.loadingState}>
          <div className={s.loadingSpinner}>✨</div>
          <h2 className={s.loadingTitle}>Trackarr Wrapped</h2>
          <p className={s.loadingSubtitle}>{t('wrapped.loadingMessage')}</p>
        </div>
      </div>
    )
  }

  if (fetchError || !data || data.overview.total_titles === 0) {
    const isErr = Boolean(fetchError)
    return (
      <div className={s.container}>
        <div className={s.topBar}>
          <div className={s.headerControls}>
            <div className={s.brand}>
              <span>Trackarr Wrapped</span>
              {data && <span className={s.yearBadge}>{data.year}</span>}
            </div>
            <button className={s.controlBtn} onClick={() => route(routeTo.stats())} title={t('wrapped.backToStats')}>
              ✕
            </button>
          </div>
        </div>
        <div className={s.emptyState}>
          <div className={s.emptyIcon}>{isErr ? '⚠️' : '🎬'}</div>
          <h2 className={s.emptyTitle}>
            {isErr ? t('wrapped.loadingError') : t('wrapped.noDataTitle', { year: data?.year || queryYear || new Date().getFullYear() })}
          </h2>
          <p className={s.emptyDesc}>
            {isErr ? fetchError : t('wrapped.noDataDesc')}
          </p>
          <div className={s.emptyActions}>
            {isErr && (
              <button className={s.replayBtn} onClick={loadData}>
                🔄 {t('wrapped.retry')}
              </button>
            )}
            <button className={s.exitBtn} onClick={() => route(routeTo.stats())}>
              {t('wrapped.backToStats')}
            </button>
          </div>
        </div>
      </div>
    )
  }

  // Dynamic backdrop cover & theme accent based on active slide
  const activeSlide = slides[currentSlide] ?? slides[0]
  const isHeroBackdropSlide =
    (activeSlide?.id.startsWith('favorites-') ?? false) || activeSlide?.id === 'binge'
  const backdropStyle = activeSlide?.coverUrl
    ? { backgroundImage: `url(${getCoverUrl(activeSlide.coverUrl)})` }
    : undefined

  const dynamicGlow = activeSlide?.accentHex ? hexToRgba(activeSlide.accentHex, 0.34) : null
  const dynamicAccent = activeSlide?.accentHex ? hexToRgba(activeSlide.accentHex, 0.92) : null
  const dynamicAccentSoft = activeSlide?.accentHex ? hexToRgba(activeSlide.accentHex, 0.7) : null
  const containerStyle = dynamicGlow
    ? ({
        '--slide-glow': dynamicGlow,
        ...(dynamicAccent && dynamicAccentSoft
          ? { '--slide-accent': `linear-gradient(135deg, ${dynamicAccent}, ${dynamicAccentSoft})` }
          : {}),
      } as Record<string, string>)
    : undefined

  const handleStageClick = (e: MouseEvent) => {
    const target = e.target as HTMLElement | null
    if (target?.closest('button, a, select, input, [role="button"]')) return
    if (e.clientX < window.innerWidth / 2) {
      prevSlide()
    } else {
      nextSlide()
    }
  }

  return (
    <div
      className={`${s.container} ${activeSlide?.accentClass ?? ''}`}
      style={containerStyle}
      onClick={handleStageClick}
      onMouseDown={() => setIsHolding(true)}
      onMouseUp={() => setIsHolding(false)}
      onTouchStart={() => setIsHolding(true)}
      onTouchEnd={() => setIsHolding(false)}
    >
      <div className={`${s.backdrop} ${isHeroBackdropSlide ? s.backdropHero : ''}`} style={backdropStyle} />
      <div className={`${s.gradientOverlay} ${isHeroBackdropSlide ? s.gradientOverlayHero : ''}`} />

      <button
        type="button"
        aria-label={t('wrapped.prevSlide')}
        data-testid="tap-left"
        className={s.tapZoneLeft}
        onClick={(e) => {
          e.stopPropagation()
          prevSlide()
        }}
      >
        <span className={s.navChevron} aria-hidden="true">‹</span>
      </button>
      <button
        type="button"
        aria-label={t('wrapped.nextSlide')}
        data-testid="tap-right"
        className={s.tapZoneRight}
        onClick={(e) => {
          e.stopPropagation()
          nextSlide()
        }}
      >
        <span className={s.navChevron} aria-hidden="true">›</span>
      </button>

      {/* Progress Bars & Controls */}
      <div className={s.topBar}>
        <div className={s.progressContainer}>
          {slides.map((slide, idx) => {
            let width = '0%'
            if (idx < currentSlide) width = '100%'
            else if (idx === currentSlide) width = currentSlide === totalSlides - 1 ? '100%' : `${slideProgress}%`
            return (
              <button
                key={slide.id}
                type="button"
                data-testid={`progress-${idx}`}
                className={s.progressBarBg}
                onClick={(e) => {
                  e.stopPropagation()
                  goToSlide(idx)
                }}
              >
                <div className={s.progressBarFill} style={{ width }} />
              </button>
            )
          })}
        </div>

        <div className={s.headerControls}>
          <div className={s.brand}>
            <span>Trackarr Wrapped</span>
            <span className={s.yearBadge}>{data.year}</span>
          </div>

          <div className={s.actions}>
            {data.available_years.length > 1 && (
              <select
                className={s.yearSelect}
                value={data.year}
                onChange={handleYearChange}
                onClick={(e) => e.stopPropagation()}
              >
                {data.available_years.map((y) => (
                  <option key={y} value={y}>
                    {y}
                  </option>
                ))}
              </select>
            )}
            <button
              className={s.controlBtn}
              onClick={(e) => {
                e.stopPropagation()
                setIsManuallyPaused((prev) => !prev)
              }}
              title={isManuallyPaused ? t('wrapped.resumeStory') : t('wrapped.pauseStory')}
            >
              {isManuallyPaused ? '▶' : '⏸'}
            </button>
            <button
              className={s.controlBtn}
              onClick={(e) => {
                e.stopPropagation()
                route(routeTo.stats())
              }}
              title={t('wrapped.backToStats')}
            >
              ✕
            </button>
          </div>
        </div>
      </div>

      {/* Main Interactive Stage */}
      <div className={s.mainStage}>
        {activeSlide?.id === 'overview' && <SlideOverview key="overview" data={data} t={t} />}
        {activeSlide && 'category' in activeSlide && (
          <SlideFavoritesHero
            key={activeSlide.id}
            category={activeSlide.category}
            titles={activeSlide.titles}
            year={data.year}
            t={t}
          />
        )}
        {activeSlide?.id === 'releases-podium' && (
          <SlideReleasesPodium key="releases-podium" topReleases={data.top_releases} year={data.year} t={t} />
        )}
        {activeSlide?.id === 'binge' && data.habits && (
          <SlideBinge key="binge" habits={data.habits} year={data.year} t={t} />
        )}
        {activeSlide?.id === 'habits' && data.habits && (
          <SlideHabits key="habits" habits={data.habits} year={data.year} t={t} />
        )}
        {activeSlide?.id === 'rewatch' && <SlideRewatch key="rewatch" rewatch={data.rewatch_champion} year={data.year} t={t} />}
        {activeSlide?.id === 'cast-genres' && (
          <SlideCastAndGenres
            key="cast-genres"
            actors={data.top_actors}
            directors={data.top_directors}
            genres={data.top_genres}
            year={data.year}
            t={t}
          />
        )}
        {activeSlide?.id === 'persona' && (
          <SlidePersona
            key="persona"
            persona={data.persona}
            year={data.year}
            createdAt={data.created_at}
            onReplay={() => goToSlide(0)}
            onExit={() => route(routeTo.stats())}
            t={t}
          />
        )}
      </div>
    </div>
  )
}

function getWatchtimeEquivalent(
  minutes: number,
  t: (key: TranslationKey, params?: Record<string, string | number>) => string
): string | null {
  if (!minutes || minutes < 60) return null

  const minutesPerDay = 60 * 24
  const minutesPerMonth = minutesPerDay * 30.4375
  const minutesPerYear = minutesPerDay * 365.25

  if (minutes >= minutesPerYear) {
    const years = (minutes / minutesPerYear).toFixed(1)
    const days = Math.round(minutes / minutesPerDay)
    return t('wrapped.watchTimeEquivalentYears', { years, days })
  }
  if (minutes >= minutesPerMonth) {
    const months = (minutes / minutesPerMonth).toFixed(1)
    const days = Math.round(minutes / minutesPerDay)
    return t('wrapped.watchTimeEquivalentMonths', { months, days })
  }
  if (minutes >= minutesPerDay) {
    const days = (minutes / minutesPerDay).toFixed(1)
    return t('wrapped.watchTimeEquivalentDays', { days })
  }
  const hours = Math.round(minutes / 60)
  return t('wrapped.watchTimeEquivalentHours', { hours })
}

// Slide 1: Overview
function SlideOverview({
  data,
  t,
}: {
  data: WrappedResponse
  t: (key: TranslationKey, params?: Record<string, string | number>) => string
}) {
  const animTitles = useCountUp(data.overview.total_titles)
  const animEpisodes = useCountUp(data.overview.episodes_watched)
  const animCompletion = useCountUp(Math.round(data.overview.completion_rate * 100))
  const watchTimeStr = formatWatchtime(data.total_watch_minutes) || '—'
  const equivalentStr = getWatchtimeEquivalent(data.total_watch_minutes, t)
  return (
    <div className={s.slideContent}>
      <div className={s.slideHeader}>
        <h1 className={s.slideTitle}>{t('wrapped.slide1Title')}</h1>
        <p className={s.slideSubtitle}>{t('wrapped.slide1Subtitle', { year: data.year })}</p>
      </div>

      <div className={s.overviewEditorial}>
        <div className={s.overviewHeroBlock}>
          <div className={s.overviewHeroValue}>{watchTimeStr}</div>
          <div className={s.overviewHeroLabel}>{t('wrapped.totalWatchTime')}</div>
          {equivalentStr && <div className={s.overviewHeroEquivalent}>{equivalentStr}</div>}
        </div>

        <div className={s.overviewStatStrip}>
          <div className={s.overviewStatCell}>
            <div className={s.overviewMiniValue}>{animTitles.toLocaleString(getLocaleTag())}</div>
            <div className={s.overviewMiniLabel}>{t('wrapped.titlesWatched')}</div>
          </div>

          <div className={s.overviewStatCell}>
            <div className={s.overviewMiniValue}>{animEpisodes.toLocaleString(getLocaleTag())}</div>
            <div className={s.overviewMiniLabel}>{t('wrapped.episodesWatched')}</div>
          </div>

          <div className={s.overviewStatCell}>
            <div className={s.overviewMiniValue}>
              {data.overview.average_rating > 0 ? `★ ${data.overview.average_rating.toFixed(1)}` : '—'}
            </div>
            <div className={s.overviewMiniLabel}>{t('wrapped.averageRating')}</div>
          </div>

          <div className={s.overviewStatCell}>
            <div className={s.overviewMiniValue}>{`${animCompletion}%`}</div>
            <div className={s.overviewMiniLabel}>{t('wrapped.completionRate')}</div>
          </div>
        </div>
      </div>
    </div>
  )
}

function formatTitleMeta(
  item: WrappedTitleItem,
  t: (key: TranslationKey, params?: Record<string, string | number>) => string
): string {
  const isMovie = item.type === 'movie'
  const episodesCount = !isMovie && item.distinct_episodes != null && item.distinct_episodes > 0
    ? item.distinct_episodes
    : item.watch_count
  const countLabel = isMovie
    ? (item.watch_count > 1 ? t('wrapped.movieWatches', { count: item.watch_count }) : '')
    : (episodesCount > 0 ? t('wrapped.seriesEpisodesWatched', { count: episodesCount }) : '')
  const rewatchLabel = !isMovie && item.rewatch_count != null && item.rewatch_count > 0
    ? (item.rewatch_count === 1
      ? t('wrapped.seriesRewatchSingle')
      : t('wrapped.seriesRewatches', { count: item.rewatch_count }))
    : ''

  const metaParts: string[] = []
  if (item.year) metaParts.push(`${item.year}`)
  if (countLabel) metaParts.push(countLabel)
  if (rewatchLabel) metaParts.push(rewatchLabel)
  return metaParts.join(' • ')
}

// Full-bleed hero slide for Top Favorites per category
function SlideFavoritesHero({
  category,
  titles,
  year,
  t,
}: {
  category: CategoryKey
  titles: WrappedTitleItem[]
  year: number
  t: (key: TranslationKey, params?: Record<string, string | number>) => string
}) {
  const meta = CATEGORY_META[category]
  const [champion, ...runnersUp] = titles

  return (
    <div className={s.slideContent}>
      <div className={s.slideHeader}>
        <h1 className={s.slideTitle}>{t('wrapped.slide2Title')}</h1>
        <p className={s.slideSubtitle}>{t(meta.labelKey)} · {year}</p>
      </div>

      <div className={s.favoritesHeroWrap}>
        {champion && (
          <div className={s.favoritesHeroFocus}>
            <div className={s.favoritesHeroRankRow}>
              <span className={`${s.favoritesHeroRank} ${s.rank1}`}>#1</span>
              {champion.my_rating != null && (
                <span className={s.spotlightRating}>★ {champion.my_rating}</span>
              )}
            </div>
            <h2 className={s.favoritesHeroTitle}>{champion.title}</h2>
            <div className={s.favoritesHeroMeta}>{formatTitleMeta(champion, t)}</div>
          </div>
        )}

        {runnersUp.length > 0 && (
          <div className={s.runnerUpStrip}>
            {runnersUp.map((item, idx) => {
              const cover = getCoverUrl(item.cover_url)
              const rank = idx + 2
              const rankClass = rank === 2 ? s.rank2 : s.rank3
              return (
                <div key={item.id} className={s.runnerUpRow} style={{ animationDelay: `${(idx + 1) * 90}ms` }}>
                  <span className={`${s.runnerUpRank} ${rankClass}`}>#{rank}</span>
                  {cover && <img src={cover} alt={item.title} className={s.runnerUpThumb} />}
                  <div className={s.runnerUpInfo}>
                    <div className={s.runnerUpName}>{item.title}</div>
                    <div className={s.runnerUpMeta}>{formatTitleMeta(item, t)}</div>
                  </div>
                  {item.my_rating != null && <span className={s.ratingInline}>★ {item.my_rating}</span>}
                </div>
              )
            })}
          </div>
        )}
      </div>
    </div>
  )
}

// Single podium slide for Best Releases across all categories
function SlideReleasesPodium({
  topReleases,
  year,
  t,
}: {
  topReleases: WrappedResponse['top_releases']
  year: number
  t: (key: TranslationKey, params?: Record<string, string | number>) => string
}) {
  const entries = CATEGORY_ORDER.map((category) => ({
    category,
    meta: CATEGORY_META[category],
    item: topReleases[category]?.[0],
  }))
    .filter((entry): entry is { category: CategoryKey; meta: (typeof CATEGORY_META)[CategoryKey]; item: WrappedTitleItem } => entry.item != null)
    .sort((a, b) => (b.item.my_rating ?? 0) - (a.item.my_rating ?? 0) || b.item.watch_count - a.item.watch_count)

  return (
    <div className={s.slideContent}>
      <div className={s.slideHeader}>
        <h1 className={s.slideTitle}>{t('wrapped.slide3Title', { year })}</h1>
        <p className={s.slideSubtitle}>{t('wrapped.topReleasesSubtitle', { year })}</p>
      </div>

      <div className={s.podiumGrid}>
        {entries.map(({ category, meta, item }, idx) => {
          const cover = getCoverUrl(item.cover_url)
          return (
            <article key={category} className={s.podiumCard} style={{ animationDelay: `${idx * 90}ms` }}>
              <div className={s.podiumPosterWrap}>
                {cover && <img src={cover} alt={item.title} className={s.podiumPoster} />}
                {item.my_rating != null && (
                  <span className={s.podiumRatingBadge}>★ {item.my_rating}</span>
                )}
              </div>
              <div className={s.podiumInfo}>
                <div className={s.podiumCategory}>{t(meta.labelKey)}</div>
                <div className={s.podiumTitle}>{item.title}</div>
                <div className={s.podiumMeta}>{formatTitleMeta(item, t)}</div>
              </div>
            </article>
          )
        })}
      </div>
    </div>
  )
}

// Biggest Binge Slide
function SlideBinge({
  habits,
  year,
  t,
}: {
  habits: NonNullable<WrappedResponse['habits']>
  year: number
  t: (key: TranslationKey, params?: Record<string, string | number>) => string
}) {
  const eps = habits.longest_binge_eps ?? 0
  const animEps = useCountUp(eps)
  const cover = getCoverUrl(habits.longest_binge_cover_url ?? null)
  let formattedDate = habits.longest_binge_date ?? ''
  if (habits.longest_binge_date) {
    const parsed = new Date(`${habits.longest_binge_date}T12:00:00Z`)
    if (!Number.isNaN(parsed.getTime())) {
      formattedDate = new Intl.DateTimeFormat(getLocaleTag(), { dateStyle: 'long', timeZone: 'UTC' }).format(parsed)
    }
  }

  return (
    <div className={s.slideContent}>
      <div className={s.slideHeader}>
        <h1 className={s.slideTitle}>{t('wrapped.bingeTitle')}</h1>
        <p className={s.slideSubtitle}>{t('wrapped.bingeSubtitle', { year })}</p>
      </div>

      <div className={s.bingeHero}>
        <div className={s.bingeNumberWrap}>
          <div className={s.bingeBigNumber}>{animEps}</div>
          <div className={s.bingeUnit}>{t('wrapped.bingeEpsLabel')}</div>
        </div>
        {cover && <img src={cover} alt={habits.longest_binge_title ?? ''} className={s.bingePoster} />}
        <div className={s.bingeTitle}>{habits.longest_binge_title}</div>
        {formattedDate && <div className={s.bingeDate}>{t('wrapped.bingeDateLabel', { date: formattedDate })}</div>}
      </div>
    </div>
  )
}

// Viewing Rhythm / Habits Slide
function SlideHabits({
  habits,
  year,
  t,
}: {
  habits: NonNullable<WrappedResponse['habits']>
  year: number
  t: (key: TranslationKey, params?: Record<string, string | number>) => string
}) {
  const isNightOwl = habits.night_owl_pct >= 50
  const displayPct = isNightOwl ? habits.night_owl_pct : 100 - habits.night_owl_pct
  const animPct = useCountUp(displayPct)
  const animStreak = useCountUp(habits.best_streak_days ?? 0)

  return (
    <div className={s.slideContent}>
      <div className={s.slideHeader}>
        <h1 className={s.slideTitle}>{t('wrapped.habitsTitle')}</h1>
        <p className={s.slideSubtitle}>{t('wrapped.habitsSubtitle', { year })}</p>
      </div>

      <div className={s.habitsWrap}>
        <div className={s.rhythmHeroCard}>
          <div className={s.rhythmPct}>{animPct}%</div>
          <div className={s.rhythmBadge}>
            {isNightOwl ? `🌙 ${t('wrapped.nightOwlLabel')}` : `☀️ ${t('wrapped.earlyBirdLabel')}`}
          </div>
          <div className={s.rhythmDesc}>
            {isNightOwl
              ? t('wrapped.nightOwlDesc', { pct: habits.night_owl_pct })
              : t('wrapped.earlyBirdDesc', { pct: 100 - habits.night_owl_pct })}
          </div>
          <div className={s.rhythmMeter}>
            <div className={s.rhythmFill} style={{ transform: `scaleX(${Math.min(1, Math.max(0.04, displayPct / 100))})` }} />
          </div>
        </div>

        <div className={s.habitsMiniGrid}>
          {habits.peak_day_of_week && (
            <div className={s.habitCard}>
              <div className={s.habitValue}>{localizeWeekday(habits.peak_day_of_week)}</div>
              <div className={s.habitLabel}>{t('wrapped.peakDayLabel')}</div>
            </div>
          )}
          {habits.peak_month && (
            <div className={s.habitCard}>
              <div className={s.habitValue}>{localizeMonth(habits.peak_month)}</div>
              <div className={s.habitLabel}>{t('wrapped.peakMonthLabel')}</div>
            </div>
          )}
          {habits.best_streak_days != null && habits.best_streak_days > 0 && (
            <div className={s.habitCard}>
              <div className={s.habitValue}>{t('wrapped.streakDays', { count: animStreak })}</div>
              <div className={s.habitLabel}>{t('wrapped.bestStreakLabel')}</div>
            </div>
          )}
        </div>
      </div>
    </div>
  )
}

// Slide 4: Rewatch Champion
function SlideRewatch({
  rewatch,
  year,
  t,
}: {
  rewatch?: WrappedResponse['rewatch_champion']
  year: number
  t: (key: TranslationKey, params?: Record<string, string | number>) => string
}) {
  if (!rewatch) {
    return (
      <div className={s.slideContent}>
        <div className={s.slideHeader}>
          <h1 className={s.slideTitle}>{t('wrapped.slide4Title')}</h1>
          <p className={s.slideSubtitle}>{t('wrapped.slide4Subtitle')}</p>
        </div>
        <p className={s.emptyDesc}>{t('wrapped.noFavorites')}</p>
      </div>
    )
  }

  const cover = getCoverUrl(rewatch.title.cover_url)
  const isMovie = rewatch.is_movie
  const mainBadgeLabel = isMovie
    ? t('wrapped.totalPlaysMovie', { count: rewatch.total_plays, year })
    : rewatch.total_plays > 1
      ? t('wrapped.seriesCycles', { count: rewatch.total_plays, year })
      : t('wrapped.seriesCyclesSingle', { year })

  const hasEpDetail = !isMovie && rewatch.total_episodes != null && rewatch.distinct_episodes != null && rewatch.total_episodes > 0

  return (
    <div className={s.slideContent}>
      <div className={s.slideHeader}>
        <h1 className={s.slideTitle}>{t('wrapped.slide4Title')}</h1>
        <p className={s.slideSubtitle}>{t('wrapped.slide4Subtitle')}</p>
      </div>

      <div className={s.rewatchHero}>
        {cover && <img src={cover} alt={rewatch.title.title} className={s.rewatchCover} />}
        <div className={s.rewatchTitle}>{rewatch.title.title}</div>
        <div className={s.rewatchBadge}>
          {mainBadgeLabel}
        </div>
        {hasEpDetail && (
          <div className={s.rewatchSubBadge}>
            🔁 {t('wrapped.seriesEpisodesDetail', {
              plays: rewatch.total_episodes!,
              distinct: rewatch.distinct_episodes!,
            })}
          </div>
        )}
        <p className={s.slideSubtitle}>
          {isMovie ? t('wrapped.movieRewatch') : t('wrapped.seriesRewatch')}
        </p>
      </div>
    </div>
  )
}

// Slide 5: Cast, Crew & Genres
function SlideCastAndGenres({
  actors,
  directors,
  genres,
  year,
  t,
}: {
  actors: WrappedResponse['top_actors']
  directors: WrappedResponse['top_directors']
  genres: WrappedResponse['top_genres']
  year: number
  t: (key: TranslationKey, params?: Record<string, string | number>) => string
}) {
  return (
    <div className={s.slideContent}>
      <div className={s.slideHeader}>
        <h1 className={s.slideTitle}>{t('wrapped.slide5Title')}</h1>
        <p className={s.slideSubtitle}>{t('wrapped.slide5Subtitle', { year })}</p>
      </div>

      <div className={s.castGrid}>
        {/* Actors */}
        <div className={s.castSection}>
          <div className={s.castSectionTitle}>🌟 {t('wrapped.favoriteActors')}</div>
          <div className={s.castList}>
            {actors.slice(0, 4).map((a) => (
              <div key={a.name} className={s.castItem}>
                <span className={s.castName}>{a.name}</span>
                <span className={s.castCount}>{t('wrapped.titlesCount', { count: a.count })}</span>
              </div>
            ))}
          </div>
        </div>

        {/* Directors */}
        <div className={s.castSection}>
          <div className={s.castSectionTitle}>🎬 {t('wrapped.favoriteDirectors')}</div>
          <div className={s.castList}>
            {directors.slice(0, 4).map((d) => (
              <div key={d.name} className={s.castItem}>
                <span className={s.castName}>{d.name}</span>
                <span className={s.castCount}>{t('wrapped.titlesCount', { count: d.count })}</span>
              </div>
            ))}
          </div>
        </div>

        {/* Top Genres */}
        {genres.length > 0 && (() => {
          const maxCount = Math.max(...genres.map((g) => g.count), 1)
          return (
            <div className={s.genresSection}>
              <div className={s.castSectionTitle}>🏷️ {t('wrapped.favoriteGenres')}</div>
              <div className={s.genreBars}>
                {genres.map((g) => (
                  <div key={g.genre} className={s.genreBarRow}>
                    <span className={s.genreBarName}>{g.genre}</span>
                    <div className={s.genreBarTrack}>
                      <div className={s.genreBarFill} style={{ transform: `scaleX(${g.count / maxCount})` }} />
                    </div>
                    <span className={s.genreBarCount}>{g.count}</span>
                  </div>
                ))}
              </div>
            </div>
          )
        })()}
      </div>
    </div>
  )
}

// Slide 6: Gemini AI Persona
function SlidePersona({
  persona,
  year,
  createdAt,
  onReplay,
  onExit,
  t,
}: {
  persona: WrappedResponse['persona']
  year: number
  createdAt?: string | null
  onReplay: () => void
  onExit: () => void
  t: (key: TranslationKey, params?: Record<string, string | number>) => string
}) {
  return (
    <div className={s.slideContent}>
      <div className={s.slideHeader}>
        <h1 className={s.slideTitle}>{t('wrapped.slide6Title')}</h1>
        <p className={s.slideSubtitle}>{t('wrapped.slide6Subtitle', { year })}</p>
      </div>

      <div className={s.personaCard}>
        <div className={s.personaIcon}>🔮</div>
        <h2 className={s.personaArchetype}>{persona.title}</h2>

        {persona.badges && persona.badges.length > 0 && (
          <div className={s.personaBadges}>
            {persona.badges.map((b) => (
              <span key={b} className={s.personaBadgeItem}>
                {b}
              </span>
            ))}
          </div>
        )}

        {persona.quote && <blockquote className={s.personaQuote}>« {persona.quote} »</blockquote>}

        {persona.summary && <p className={s.personaSummary}>{persona.summary}</p>}

        {persona.fun_facts && persona.fun_facts.length > 0 && (
          <div className={s.funFactsBox}>
            <div className={s.funFactsTitle}>💡 {t('wrapped.funFactsTitle')}</div>
            <ul className={s.funFactsList}>
              {persona.fun_facts.map((fact: string, i: number) => (
                <li key={i}>{fact}</li>
              ))}
            </ul>
          </div>
        )}

        <div className={s.finalActions} onClick={(e) => e.stopPropagation()}>
          <button className={s.replayBtn} onClick={onReplay}>
            🔄 {t('wrapped.replay')}
          </button>
          <button className={s.exitBtn} onClick={onExit}>
            ✨ {t('wrapped.backToStats')}
          </button>
        </div>

        {createdAt && (
          <div className={s.archivedDateLabel}>
            {t('wrapped.archivedOn', { date: new Date(createdAt).toLocaleDateString(getLocaleTag()) })}
          </div>
        )}
      </div>
    </div>
  )
}
