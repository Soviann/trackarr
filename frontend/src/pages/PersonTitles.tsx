import { useEffect, useMemo, useRef, useState } from 'preact/hooks'
import clsx from 'clsx'
import { apiFetch } from '../api'
import { useApi } from '../hooks/useApi'
import { useScrollRestoration } from '../hooks/useScrollRestoration'
import { useUndo } from '../context/UndoContext'
import { useTitleStore } from '../store'
import { routeTo } from '../routes'
import { formatDate, getPreferredMetadataLanguage, getTypeLabel, getName } from '../utils'
import { useTranslation, type TranslationKey } from '../i18n'
import { TitleCard } from '../components/TitleCard'
import { CoverImage } from '../components/CoverImage'
import { TypeBadge } from '../components/TypeBadge'
import { ExternalLinks } from '../components/ExternalLinks'
import { ArrPushSheet } from '../components/ArrPushSheet'
import { ErrorBanner } from '../components/ErrorBanner'
import type {
  PersonCollectionItem,
  PersonMissingWork,
  PersonRadarResponse,
  PersonRadarRole,
  PersonRadarSort,
  PersonRadarStats,
  PersonRoleFilter,
  Title,
} from '../types'
import s from './PersonTitles.module.css'

const BASE_ROLE_FILTERS: ReadonlyArray<{ role: PersonRoleFilter; labelKey: TranslationKey }> = [
  { role: 'all', labelKey: 'person.roleAll' },
  { role: 'actor', labelKey: 'stats.actor' },
  { role: 'director', labelKey: 'stats.director' },
  { role: 'writer', labelKey: 'stats.writer' },
  { role: 'composer', labelKey: 'stats.composer' },
]

const ROLE_LABEL_KEYS: Record<PersonRadarRole, TranslationKey> = {
  actor: 'stats.actor',
  director: 'stats.director',
  writer: 'stats.writer',
  composer: 'stats.composer',
  crew: 'person.roleCrew',
}

const DEPARTMENT_LABEL_KEYS: Record<string, TranslationKey> = {
  Acting: 'person.deptActing',
  Directing: 'person.deptDirecting',
  Writing: 'person.deptWriting',
  Sound: 'person.deptSound',
  Production: 'person.deptProduction',
  Editing: 'person.deptEditing',
  Camera: 'person.deptCamera',
  Art: 'person.deptArt',
  'Visual Effects': 'person.deptVisualEffects',
  Crew: 'person.deptCrew',
}

const SORT_OPTIONS: ReadonlyArray<{ value: PersonRadarSort; labelKey: TranslationKey }> = [
  { value: 'year_desc', labelKey: 'person.sortYearDesc' },
  { value: 'year_asc', labelKey: 'person.sortYearAsc' },
  { value: 'rating_desc', labelKey: 'person.sortRatingDesc' },
  { value: 'popularity_desc', labelKey: 'person.sortPopularityDesc' },
  { value: 'title_asc', labelKey: 'person.sortTitleAsc' },
]

function parseRoleFilter(raw: string | null | undefined): PersonRoleFilter {
  const normalized = raw?.trim().toLowerCase()
  if (
    normalized === 'actor' ||
    normalized === 'director' ||
    normalized === 'writer' ||
    normalized === 'composer' ||
    normalized === 'crew'
  ) {
    return normalized
  }
  return 'all'
}

function readRoleFromLocation(
  url?: string,
  matches?: Record<string, string | undefined>
): PersonRoleFilter {
  if (url !== undefined) {
    const qIdx = url.indexOf('?')
    if (qIdx >= 0) {
      return parseRoleFilter(new URLSearchParams(url.slice(qIdx)).get('role'))
    }
    if (matches?.role) {
      return parseRoleFilter(matches.role)
    }
    return 'all'
  }
  if (matches?.role) {
    return parseRoleFilter(matches.role)
  }
  if (typeof window !== 'undefined' && window.location.search) {
    return parseRoleFilter(new URLSearchParams(window.location.search).get('role'))
  }
  return 'all'
}

function resolveYear(year: number | undefined, releaseDate?: string | null): number {
  if (year && year > 0) return year
  if (releaseDate) {
    const match = releaseDate.match(/^(\d{4})/)
    if (match) {
      const parsed = parseInt(match[1], 10)
      if (parsed > 0) return parsed
    }
  }
  return 0
}

function compareYearUndatedLast(yearA: number, yearB: number, dir: 'asc' | 'desc'): number {
  if (yearA === 0 && yearB === 0) return 0
  if (yearA === 0) return 1
  if (yearB === 0) return -1
  return dir === 'desc' ? yearB - yearA : yearA - yearB
}

function compareDateUndatedLast(dateA: string, dateB: string, dir: 'asc' | 'desc'): number {
  if (!dateA && !dateB) return 0
  if (!dateA) return 1
  if (!dateB) return -1
  return dir === 'desc' ? dateB.localeCompare(dateA) : dateA.localeCompare(dateB)
}

interface SortKey {
  title: string
  year: number
  releaseDate: string
  rating: number
  popularity: number
}

function compareRadarItems(a: SortKey, b: SortKey, sortBy: PersonRadarSort): number {
  switch (sortBy) {
    case 'year_desc': {
      const y = compareYearUndatedLast(a.year, b.year, 'desc')
      if (y !== 0) return y
      const d = compareDateUndatedLast(a.releaseDate, b.releaseDate, 'desc')
      if (d !== 0) return d
      return a.title.localeCompare(b.title, undefined, { sensitivity: 'base' })
    }
    case 'year_asc': {
      const y = compareYearUndatedLast(a.year, b.year, 'asc')
      if (y !== 0) return y
      const d = compareDateUndatedLast(a.releaseDate, b.releaseDate, 'asc')
      if (d !== 0) return d
      return a.title.localeCompare(b.title, undefined, { sensitivity: 'base' })
    }
    case 'rating_desc': {
      if (b.rating !== a.rating) return b.rating - a.rating
      if (b.popularity !== a.popularity) return b.popularity - a.popularity
      const y = compareYearUndatedLast(a.year, b.year, 'desc')
      if (y !== 0) return y
      return a.title.localeCompare(b.title, undefined, { sensitivity: 'base' })
    }
    case 'popularity_desc': {
      if (b.popularity !== a.popularity) return b.popularity - a.popularity
      if (b.rating !== a.rating) return b.rating - a.rating
      const y = compareYearUndatedLast(a.year, b.year, 'desc')
      if (y !== 0) return y
      return a.title.localeCompare(b.title, undefined, { sensitivity: 'base' })
    }
    case 'title_asc': {
      const t = a.title.localeCompare(b.title, undefined, { sensitivity: 'base' })
      if (t !== 0) return t
      return compareYearUndatedLast(a.year, b.year, 'desc')
    }
  }
}

function collectionSortKey(item: PersonCollectionItem): SortKey {
  const releaseDate = item.release_date || item.title.release_date || ''
  return {
    title: getName(item.title),
    year: resolveYear(item.title.year, releaseDate),
    releaseDate,
    rating: item.vote_average ?? item.title.tmdb_rating ?? 0,
    popularity: item.popularity ?? 0,
  }
}

function missingSortKey(work: PersonMissingWork): SortKey {
  const releaseDate = work.release_date || ''
  return {
    title: work.title,
    year: resolveYear(work.year, releaseDate),
    releaseDate,
    rating: work.vote_average ?? 0,
    popularity: work.popularity ?? 0,
  }
}

function recomputeRadarStats(
  collection: PersonCollectionItem[],
  missing: PersonMissingWork[]
): PersonRadarStats {
  const total_works = collection.length + missing.length
  const owned_count = collection.length
  let completed_count = 0
  let rated_count = 0
  let ratingSum = 0

  for (const item of collection) {
    if (item.title.status === 'completed') {
      completed_count++
    }
    if (item.title.my_rating != null && item.title.my_rating > 0) {
      rated_count++
      ratingSum += item.title.my_rating
    }
  }

  const completion_pct = total_works > 0 ? Math.round((completed_count * 100) / total_works) : 0
  const average_rating =
    rated_count > 0 ? Math.round((ratingSum / rated_count) * 10) / 10 : null

  return {
    total_works,
    owned_count,
    completed_count,
    completion_pct,
    rated_count,
    average_rating,
  }
}

function applyCreatedTitleToRadar(
  prev: PersonRadarResponse | null,
  work: PersonMissingWork,
  created: Title
): PersonRadarResponse | null {
  if (!prev) return prev

  const nextMissing = prev.missing.filter(
    (m) => !(m.type === work.type && m.tmdb_id === work.tmdb_id)
  )
  const existsInCollection = prev.collection.some((c) => c.title.id === created.id)
  const nextCollection: PersonCollectionItem[] = existsInCollection
    ? prev.collection.map((c) => (c.title.id === created.id ? { ...c, title: created } : c))
    : [
        {
          title: created,
          roles: work.roles,
          characters: work.characters,
          jobs: work.jobs,
          vote_average: work.vote_average,
          popularity: work.popularity,
          release_date: work.release_date,
        },
        ...prev.collection,
      ]

  return {
    ...prev,
    collection: nextCollection,
    missing: nextMissing,
    stats: recomputeRadarStats(nextCollection, nextMissing),
  }
}

function restoreMissingWorkInRadar(
  prev: PersonRadarResponse | null,
  work: PersonMissingWork,
  removedTitleId: number
): PersonRadarResponse | null {
  if (!prev) return prev

  const nextCollection = prev.collection.filter((c) => c.title.id !== removedTitleId)
  const alreadyMissing = prev.missing.some(
    (m) => m.type === work.type && m.tmdb_id === work.tmdb_id
  )
  const nextMissing = alreadyMissing ? prev.missing : [work, ...prev.missing]

  return {
    ...prev,
    collection: nextCollection,
    missing: nextMissing,
    stats: recomputeRadarStats(nextCollection, nextMissing),
  }
}

function updateCollectionTitleArr(
  prev: PersonRadarResponse | null,
  titleId: number,
  patch: Partial<Pick<Title, 'radarr_id' | 'sonarr_id'>>
): PersonRadarResponse | null {
  if (!prev) return prev
  return {
    ...prev,
    collection: prev.collection.map((item) =>
      item.title.id === titleId
        ? { ...item, title: { ...item.title, ...patch } }
        : item
    ),
  }
}

function formatAverageRating(avg: number): string {
  return Number.isInteger(avg) ? String(avg) : avg.toFixed(1)
}

function buildCreatePayload(work: PersonMissingWork, resolveExternalIDs: boolean) {
  const prefLang = getPreferredMetadataLanguage() || 'fr'
  return {
    type: work.type,
    is_anime: work.is_anime,
    year: work.year,
    status: 'plan_to_watch' as const,
    match_status: 'confirmed' as const,
    tmdb_id: work.tmdb_id,
    cover_url: work.cover_url,
    names: [{ name: work.title, language: prefLang, is_primary: true }],
    ...(resolveExternalIDs ? { resolve_external_ids: true } : {}),
  }
}

export interface PersonTitlesProps {
  path?: string
  name?: string
  url?: string
  matches?: Record<string, string | undefined>
}

export function PersonTitles({ name, url, matches }: PersonTitlesProps) {
  const { t, locale } = useTranslation()
  const { showUndo } = useUndo()
  const invalidateTitleStore = useTitleStore((st) => st.invalidate)

  const trimmedName = name?.trim() ?? ''
  const [selectedRole, setSelectedRole] = useState<PersonRoleFilter>(() =>
    readRoleFromLocation(url, matches)
  )
  const [sortBy, setSortBy] = useState<PersonRadarSort>('year_desc')
  const [avatarError, setAvatarError] = useState(false)
  const [bioExpanded, setBioExpanded] = useState(false)
  const [busyWorkKey, setBusyWorkKey] = useState<string | null>(null)
  const [actionError, setActionError] = useState<string | null>(null)
  const [arrPushTitle, setArrPushTitle] = useState<Title | null>(null)
  const [showArrPush, setShowArrPush] = useState(false)
  const activePersonRef = useRef(trimmedName)
  activePersonRef.current = trimmedName

  useEffect(() => {
    setSelectedRole(readRoleFromLocation(url, matches))
  }, [name, url, matches?.role])

  useEffect(() => {
    setBioExpanded(false)
    setActionError(null)
    setBusyWorkKey(null)
    setShowArrPush(false)
    setArrPushTitle(null)
  }, [trimmedName])

  const requestPath = trimmedName ? `/person/${encodeURIComponent(trimmedName)}` : null
  const { data, error, loading, mutate, setData } = useApi<PersonRadarResponse>(requestPath)
  useScrollRestoration(`person-${trimmedName}`, !loading)

  const profile = data?.person ?? null
  const profileUrl = profile?.profile_url ?? null

  useEffect(() => {
    setAvatarError(false)
  }, [profileUrl])

  const handleSelectRole = (nextRole: PersonRoleFilter) => {
    setSelectedRole(nextRole)
    if (trimmedName && typeof window !== 'undefined' && window.history?.replaceState) {
      window.history.replaceState(window.history.state, '', routeTo.person(trimmedName, nextRole))
    }
  }

  const handleSortChange = (e: { target: EventTarget | null }) => {
    const target = e.target as HTMLSelectElement | null
    if (target?.value) {
      setSortBy(target.value as PersonRadarSort)
    }
  }

  const hasCrewCredits = useMemo(() => {
    if (!data) return false
    return [...data.collection, ...data.missing].some((item) => item.roles.includes('crew'))
  }, [data])

  const roleFilters = useMemo(() => {
    if (hasCrewCredits || selectedRole === 'crew') {
      return [...BASE_ROLE_FILTERS, { role: 'crew' as const, labelKey: 'person.roleCrew' as const }]
    }
    return BASE_ROLE_FILTERS
  }, [hasCrewCredits, selectedRole])

  const filteredCollection = useMemo(() => {
    const items = data?.collection ?? []
    const byRole =
      selectedRole === 'all' ? items : items.filter((item) => item.roles.includes(selectedRole))
    return [...byRole].sort((a, b) =>
      compareRadarItems(collectionSortKey(a), collectionSortKey(b), sortBy)
    )
  }, [data?.collection, selectedRole, sortBy])

  const filteredMissing = useMemo(() => {
    const items = data?.missing ?? []
    const byRole =
      selectedRole === 'all' ? items : items.filter((work) => work.roles.includes(selectedRole))
    return [...byRole].sort((a, b) =>
      compareRadarItems(missingSortKey(a), missingSortKey(b), sortBy)
    )
  }, [data?.missing, selectedRole, sortBy])

  const handlePlanToWatch = async (work: PersonMissingWork) => {
    const key = `${work.type}-${work.tmdb_id}`
    if (busyWorkKey) return
    const requestPerson = trimmedName
    setBusyWorkKey(key)
    setActionError(null)

    try {
      const created = await apiFetch<Title>('/titles', {
        method: 'POST',
        body: JSON.stringify(buildCreatePayload(work, false)),
      })

      void invalidateTitleStore()
      if (activePersonRef.current !== requestPerson) return

      setData?.((prev) => applyCreatedTitleToRadar(prev, work, created))
      mutate()

      showUndo({
        message: t('person.addedToWatchlist', { title: work.title }),
        onUndo: async () => {
          try {
            await apiFetch(`/titles/${created.id}`, { method: 'DELETE' })
            void invalidateTitleStore()
            if (activePersonRef.current !== requestPerson) return
            setData?.((prev) => restoreMissingWorkInRadar(prev, work, created.id))
            mutate()
          } catch {
            if (activePersonRef.current !== requestPerson) return
            setActionError(t('person.undoFailed'))
            mutate()
          }
        },
      })
    } catch {
      if (activePersonRef.current !== requestPerson) return
      setActionError(t('person.addFailed', { title: work.title }))
    } finally {
      if (activePersonRef.current === requestPerson) {
        setBusyWorkKey(null)
      }
    }
  }

  const handleOpenArrPush = async (work: PersonMissingWork) => {
    const key = `${work.type}-${work.tmdb_id}`
    if (busyWorkKey) return
    const requestPerson = trimmedName
    setBusyWorkKey(key)
    setActionError(null)

    try {
      const created = await apiFetch<Title>('/titles', {
        method: 'POST',
        body: JSON.stringify(buildCreatePayload(work, true)),
      })

      void invalidateTitleStore()
      if (activePersonRef.current !== requestPerson) return

      setData?.((prev) => applyCreatedTitleToRadar(prev, work, created))
      mutate()

      setArrPushTitle(created)
      setShowArrPush(true)
    } catch {
      if (activePersonRef.current !== requestPerson) return
      setActionError(t('person.addFailed', { title: work.title }))
    } finally {
      if (activePersonRef.current === requestPerson) {
        setBusyWorkKey(null)
      }
    }
  }

  const displayName = profile?.name || data?.query || trimmedName

  const tmdbNotice = useMemo(() => {
    if (!data) return null
    if (!data.tmdb_configured) return t('person.tmdbUnconfiguredNotice')
    if (!data.tmdb_available) return t('person.tmdbUnavailableNotice')
    if (data.person === null) return t('person.tmdbNotFoundNotice')
    return null
  }, [data, t])

  const localizedDepartment = useMemo(() => {
    const raw = profile?.known_for_department?.trim()
    if (!raw) return null
    const key = DEPARTMENT_LABEL_KEYS[raw]
    return key ? t(key) : raw
  }, [profile?.known_for_department, t])

  const tmdbProfileUrl =
    profile && profile.tmdb_id > 0
      ? `https://www.themoviedb.org/person/${profile.tmdb_id}`
      : null
  const imdbProfileUrl =
    profile?.imdb_id && profile.imdb_id.trim() !== ''
      ? `https://www.imdb.com/name/${encodeURIComponent(profile.imdb_id.trim())}/`
      : null

  const formattedBirthday = profile?.birthday
    ? formatDate(profile.birthday, locale) || profile.birthday
    : ''
  const formattedDeathday = profile?.deathday
    ? formatDate(profile.deathday, locale) || profile.deathday
    : ''

  const stats = data?.stats
  const totalWorksCount = (data?.collection.length ?? 0) + (data?.missing.length ?? 0)
  const canDiscoverMissing = Boolean(data?.tmdb_configured && data?.tmdb_available && data?.person)
  const showEmptyAll =
    Boolean(data) &&
    totalWorksCount === 0 &&
    Boolean(data?.tmdb_configured)
  const showEmptyRole =
    Boolean(data) &&
    totalWorksCount > 0 &&
    filteredCollection.length === 0 &&
    filteredMissing.length === 0

  const renderRoleTags = (
    roles: PersonRadarRole[],
    characters?: string[],
    jobs?: string[]
  ) => {
    const hasCharacters = Boolean(characters && characters.length > 0)
    const hasJobs = Boolean(jobs && jobs.length > 0)
    if (roles.length === 0 && !hasCharacters && !hasJobs) return null

    return (
      <div className={s.roleTagsRow}>
        {roles.map((role) => (
          <span key={role} className={s.roleBadge}>
            {t(ROLE_LABEL_KEYS[role])}
          </span>
        ))}
        {hasCharacters && (
          <span className={s.characterText}>
            {t('person.asCharacter', { character: characters!.join(', ') })}
          </span>
        )}
        {hasJobs && <span className={s.jobsText}>{jobs!.join(', ')}</span>}
      </div>
    )
  }

  return (
    <div className={s.page}>
      <div className={s.topBar}>
        <button
          type="button"
          className={s.backBtn}
          onClick={() => history.back()}
          aria-label={t('common.back')}
        >
          <svg
            width="18"
            height="18"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            strokeWidth="2"
            strokeLinecap="round"
            strokeLinejoin="round"
            aria-hidden="true"
          >
            <polyline points="15 18 9 12 15 6" />
          </svg>
        </button>

        {(tmdbProfileUrl || imdbProfileUrl) && (
          <div className={s.profileExtLinks}>
            {tmdbProfileUrl && (
              <a
                href={tmdbProfileUrl}
                target="_blank"
                rel="noopener noreferrer"
                className={clsx(s.profileExtLink, s.profileExtTmdb)}
              >
                {t('person.tmdbProfileLink')} ↗
              </a>
            )}
            {imdbProfileUrl && (
              <a
                href={imdbProfileUrl}
                target="_blank"
                rel="noopener noreferrer"
                className={clsx(s.profileExtLink, s.profileExtImdb)}
              >
                {t('person.imdbProfileLink')} ↗
              </a>
            )}
          </div>
        )}
      </div>

      {/* Hero Header */}
      <section className={s.heroCard} aria-label={displayName}>
        <div className={s.heroTop}>
          <div className={s.portraitWrap}>
            {profileUrl && !avatarError ? (
              <img
                src={profileUrl}
                alt={t('person.portraitAlt', { name: displayName })}
                className={s.portraitImg}
                onError={() => setAvatarError(true)}
              />
            ) : (
              <div className={s.portraitFallback} aria-hidden="true">
                <svg
                  width="28"
                  height="28"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="1.75"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                >
                  <path d="M20 21v-2a4 4 0 0 0-4-4H8a4 4 0 0 0-4 4v2" />
                  <circle cx="12" cy="7" r="4" />
                </svg>
              </div>
            )}
          </div>

          <div className={s.heroIdentity}>
            <h1 className={s.personName}>{displayName}</h1>

            {(localizedDepartment || formattedBirthday || formattedDeathday || profile?.place_of_birth) && (
              <div className={s.heroMeta}>
                {localizedDepartment && (
                  <span className={s.deptBadge}>
                    {t('person.knownFor', { department: localizedDepartment })}
                  </span>
                )}
                {formattedBirthday && (
                  <span className={s.metaDetail}>
                    {t('person.bornOn', { date: formattedBirthday })}
                  </span>
                )}
                {formattedDeathday && (
                  <span className={s.metaDetail}>
                    {t('person.diedOn', { date: formattedDeathday })}
                  </span>
                )}
                {profile?.place_of_birth && (
                  <span className={s.metaDetail}>{profile.place_of_birth}</span>
                )}
              </div>
            )}

            {profile?.biography && profile.biography.trim() !== '' && (
              <div className={s.bioBlock}>
                <button
                  type="button"
                  className={s.bioToggle}
                  aria-expanded={bioExpanded}
                  onClick={() => setBioExpanded((prev) => !prev)}
                >
                  {bioExpanded ? t('person.hideBio') : t('person.showBio')}
                </button>
                {bioExpanded && <p className={s.bioText}>{profile.biography}</p>}
              </div>
            )}
          </div>
        </div>

        {stats && (
          <div className={s.statsGrid}>
            <div className={s.completionCard}>
              <div className={s.completionHeader}>
                <span className={s.statLabel}>{t('person.completionLabel')}</span>
                <div className={s.completionNumbers}>
                  <span className={s.completionFraction}>
                    {t('person.completionProgress', {
                      completed: stats.completed_count,
                      total: stats.total_works,
                    })}
                  </span>
                  <span className={s.completionPct}>{stats.completion_pct}%</span>
                </div>
              </div>
              <div
                role="progressbar"
                aria-valuenow={stats.completion_pct}
                aria-valuemin={0}
                aria-valuemax={100}
                aria-label={t('person.completionAria', { pct: stats.completion_pct })}
                className={s.progressTrack}
              >
                <div
                  className={s.progressFill}
                  style={{ width: `${Math.min(100, Math.max(0, stats.completion_pct))}%` }}
                />
              </div>
              <div className={s.statSubtext}>
                {t('person.inCollectionStat', { count: stats.owned_count })}
              </div>
            </div>

            <div className={s.ratingCard}>
              <span className={s.statLabel}>{t('person.avgRatingLabel')}</span>
              <div
                className={clsx(
                  s.avgRatingValue,
                  stats.average_rating == null && s.avgRatingMuted
                )}
              >
                {stats.average_rating != null
                  ? t('person.avgRatingValue', {
                      rating: formatAverageRating(stats.average_rating),
                    })
                  : t('person.avgRatingNone')}
              </div>
              <div className={s.statSubtext}>
                {t('person.ratedCount', {
                  count: stats.rated_count,
                  plural: stats.rated_count === 1 ? '' : 's',
                })}
              </div>
            </div>
          </div>
        )}
      </section>

      {tmdbNotice && (
        <div className={s.tmdbNotice} role="status">
          <svg
            width="16"
            height="16"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            strokeWidth="2"
            strokeLinecap="round"
            strokeLinejoin="round"
            className={s.tmdbNoticeIcon}
            aria-hidden="true"
          >
            <circle cx="12" cy="12" r="10" />
            <line x1="12" y1="16" x2="12" y2="12" />
            <line x1="12" y1="8" x2="12.01" y2="8" />
          </svg>
          <span>{tmdbNotice}</span>
        </div>
      )}

      {/* Role Filter & Sort Controls */}
      <div className={s.controlsBar}>
        <div className={s.rolePills} role="group" aria-label={t('person.roleFilterAria')}>
          {roleFilters.map(({ role, labelKey }) => {
            const active = selectedRole === role
            return (
              <button
                key={role}
                type="button"
                className={clsx(s.rolePill, active && s.rolePillActive)}
                aria-pressed={active}
                onClick={() => handleSelectRole(role)}
              >
                {t(labelKey)}
              </button>
            )
          })}
        </div>

        <div className={s.sortWrap}>
          <label htmlFor="person-radar-sort" className={s.sortLabel}>
            {t('person.sortLabel')}
          </label>
          <select
            id="person-radar-sort"
            className={s.sortSelect}
            aria-label={t('person.sortAria')}
            value={sortBy}
            onChange={handleSortChange}
            onInput={handleSortChange}
          >
            {SORT_OPTIONS.map((opt) => (
              <option key={opt.value} value={opt.value}>
                {t(opt.labelKey)}
              </option>
            ))}
          </select>
        </div>
      </div>

      {error && <ErrorBanner message={error} onRetry={mutate} />}
      {actionError && (
        <ErrorBanner message={actionError} onDismiss={() => setActionError(null)} />
      )}

      {loading && <div className={s.centered}>{t('common.loading')}</div>}

      {!loading && !error && !trimmedName && (
        <div className={s.centered}>{t('person.emptyAll')}</div>
      )}

      {!loading && !error && data && (
        <>
          {showEmptyAll ? (
            <div className={s.centered}>{t('person.emptyAll')}</div>
          ) : showEmptyRole && data.tmdb_configured ? (
            <div className={s.centered}>{t('person.emptyRole')}</div>
          ) : (
            <div className={s.sections}>
              {/* Section 1: In My Collection */}
              <section className={s.section} aria-labelledby="person-collection-heading">
                <div className={s.sectionHeader}>
                  <h2 id="person-collection-heading" className={s.sectionTitle}>
                    {t('person.collectionTitle')}
                  </h2>
                  <span className={s.sectionCount}>{filteredCollection.length}</span>
                </div>

                {filteredCollection.length === 0 ? (
                  <div className={s.sectionEmpty}>
                    {selectedRole === 'all'
                      ? t('person.collectionEmpty')
                      : t('person.collectionEmptyRole')}
                  </div>
                ) : (
                  <div className={s.cardGrid}>
                    {filteredCollection.map((item) => {
                      const hasRating =
                        item.title.my_rating != null && item.title.my_rating > 0
                      const hasMetaBar =
                        item.roles.length > 0 ||
                        Boolean(item.characters?.length) ||
                        Boolean(item.jobs?.length) ||
                        hasRating

                      return (
                        <div key={item.title.id} className={s.collectionItem}>
                          <div className={s.collectionCardSlot}>
                            <TitleCard
                              title={item.title}
                              onUpdate={mutate}
                              showSortCaption={false}
                            />
                          </div>
                          {hasMetaBar && (
                            <div className={s.collectionMetaBar}>
                              <div className={s.collectionRoles}>
                                {renderRoleTags(item.roles, item.characters, item.jobs)}
                              </div>
                              {hasRating && (
                                <span className={s.personalRatingBadge}>
                                  {t('person.personalRating', { rating: item.title.my_rating! })}
                                </span>
                              )}
                            </div>
                          )}
                        </div>
                      )
                    })}
                  </div>
                )}
              </section>

              {/* Section 2: Missing to Discover */}
              {(canDiscoverMissing || !data.tmdb_configured) && (
                <section className={s.section} aria-labelledby="person-missing-heading">
                  <div className={s.sectionHeader}>
                    <h2 id="person-missing-heading" className={s.sectionTitle}>
                      {t('person.missingTitle')}
                    </h2>
                    <span className={s.sectionCount}>{filteredMissing.length}</span>
                  </div>

                  {!data.tmdb_configured ? (
                    <div className={s.sectionEmpty}>{t('person.missingEmptyTmdbOff')}</div>
                  ) : filteredMissing.length === 0 ? (
                    <div className={s.sectionEmpty}>
                      {selectedRole === 'all'
                        ? t('person.missingEmpty')
                        : t('person.missingEmptyRole')}
                    </div>
                  ) : (
                    <div className={s.cardGrid}>
                      {filteredMissing.map((work) => {
                        const workKey = `${work.type}-${work.tmdb_id}`
                        const isBusy = busyWorkKey === workKey
                        const isMovie = work.type === 'movie'
                        const yearLabel =
                          work.year > 0 ? String(work.year) : t('person.unknownYear')
                        const typeLabel = getTypeLabel(work.type, locale)

                        return (
                          <article key={workKey} className={s.missingCard}>
                            <div className={s.missingPosterWrap}>
                              <CoverImage
                                coverUrl={work.cover_url}
                                type={work.type}
                                is_anime={work.is_anime}
                                alt={work.title}
                                className={s.missingPoster}
                                iconSize="22px"
                              />
                              <div className={s.missingTypeBadge}>
                                <TypeBadge type={work.type} size="sm" />
                              </div>
                            </div>

                            <div className={s.missingBody}>
                              <div className={s.missingTopRow}>
                                <h3 className={s.missingTitle} title={work.title}>
                                  {work.title}
                                </h3>
                                <ExternalLinks tmdbId={work.tmdb_id} type={work.type} />
                              </div>

                              <div className={s.missingMetaRow}>
                                <span>{yearLabel}</span>
                                <span aria-hidden="true">·</span>
                                <span>{typeLabel}</span>
                                {work.type === 'series' &&
                                  work.episode_count != null &&
                                  work.episode_count > 0 && (
                                    <>
                                      <span aria-hidden="true">·</span>
                                      <span>
                                        {t('person.episodesCount', { count: work.episode_count })}
                                      </span>
                                    </>
                                  )}
                                {work.vote_average > 0 && (
                                  <>
                                    <span aria-hidden="true">·</span>
                                    <span
                                      className={s.tmdbScore}
                                      aria-label={t('person.tmdbScoreAria', {
                                        score: work.vote_average.toFixed(1),
                                      })}
                                    >
                                      ★ {work.vote_average.toFixed(1)}
                                    </span>
                                  </>
                                )}
                              </div>

                              {renderRoleTags(work.roles, work.characters, work.jobs)}

                              <div className={s.missingActions}>
                                <button
                                  type="button"
                                  className={s.btnWatchlist}
                                  disabled={busyWorkKey !== null}
                                  onClick={() => void handlePlanToWatch(work)}
                                >
                                  {isBusy ? t('person.addingToWatchlist') : t('person.planToWatchBtn')}
                                </button>
                                <button
                                  type="button"
                                  className={clsx(
                                    s.btnArr,
                                    isMovie ? s.btnRadarr : s.btnSonarr
                                  )}
                                  disabled={busyWorkKey !== null}
                                  aria-label={t(
                                    isMovie ? 'person.sendToRadarrAria' : 'person.sendToSonarrAria',
                                    { title: work.title }
                                  )}
                                  onClick={() => void handleOpenArrPush(work)}
                                >
                                  {isMovie ? t('person.sendToRadarr') : t('person.sendToSonarr')}
                                </button>
                              </div>
                            </div>
                          </article>
                        )
                      })}
                    </div>
                  )}
                </section>
              )}
            </div>
          )}
        </>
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
            setData?.((prev) =>
              updateCollectionTitleArr(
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
            mutate()
          }}
          onUnlinked={() => {
            const targetId = arrPushTitle.id
            setData?.((prev) =>
              updateCollectionTitleArr(prev, targetId, { radarr_id: null, sonarr_id: null })
            )
            void invalidateTitleStore()
            mutate()
          }}
          onDeleted={() => {
            const targetId = arrPushTitle.id
            setData?.((prev) =>
              updateCollectionTitleArr(prev, targetId, { radarr_id: null, sonarr_id: null })
            )
            setShowArrPush(false)
            setArrPushTitle(null)
            void invalidateTitleStore()
            mutate()
          }}
        />
      )}
    </div>
  )
}
