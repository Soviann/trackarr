import { Title, TitleType, TitleStatus } from './types'
import type { SortField } from './store'
import { getLocale, getLocaleTag, translate, type Locale, type TranslationKey } from './i18n'

/** Convert "#RRGGBB" to "rgba(R, G, B, alpha)". Returns empty string for invalid input. */
export function hexToRgba(hex: string | null | undefined, alpha: number): string {
  if (!hex || !/^#[0-9a-f]{6}$/i.test(hex)) return ''
  const n = parseInt(hex.slice(1), 16)
  return `rgba(${(n >> 16) & 0xff}, ${(n >> 8) & 0xff}, ${n & 0xff}, ${alpha})`
}

const METADATA_LANG_STORAGE_KEY = 'trackarr_metadata_lang'

let currentMetadataLanguage = 'fr'
if (typeof localStorage !== 'undefined') {
  const stored = localStorage.getItem(METADATA_LANG_STORAGE_KEY)
  if (stored) {
    currentMetadataLanguage = stored
  }
}

export function getPreferredMetadataLanguage(): string {
  return currentMetadataLanguage
}

export function setPreferredMetadataLanguage(lang: string): void {
  if (!lang) return
  currentMetadataLanguage = lang
  if (typeof localStorage !== 'undefined') {
    localStorage.setItem(METADATA_LANG_STORAGE_KEY, lang)
  }
}

/** Returns the best display name for a title according to preferred metadata language. Priority: preferred → en/fr → (x-romaji → ja when anime) → first. */
export function getName(title: Title, preferredLang?: string): string {
  if (!title.names || title.names.length === 0) return translate(getLocale(), 'common.untitled')
  const pref = preferredLang || currentMetadataLanguage || 'fr'
  const pick = (lang: string) => title.names.find((n) => n.language === lang)?.name
  
  const primary = pick(pref)
  if (primary) return primary

  if (pref !== 'en') {
    const en = pick('en')
    if (en) return en
  }
  if (pref !== 'fr') {
    const fr = pick('fr')
    if (fr) return fr
  }

  if (title.is_anime) {
    const romaji = pick('x-romaji') ?? pick('ja')
    if (romaji) return romaji
  }
  return title.names[0].name
}

/**
 * Returns the best query string for AniList search.
 * AniList indexes romaji, English, and native titles — rarely French.
 * Priority: x-romaji → en → original_title → ja → getName(title).
 */
export function getAniListSearchName(title: Title): string {
  const names = title.names ?? []
  const pick = (lang: string) => names.find((n) => n.language === lang && n.name.trim())?.name.trim()
  return (
    pick('x-romaji') ??
    pick('en') ??
    (title.original_title?.trim() || undefined) ??
    pick('ja') ??
    getName(title)
  )
}

/** Flag emoji + short label for a name's language code. Falls back to the uppercased code. */
export function languageLabel(lang: string): { flag: string; label: string } {
  switch (lang) {
    case 'fr': return { flag: '🇫🇷', label: 'FR' }
    case 'en': return { flag: '🇬🇧', label: 'EN' }
    case 'x-romaji': return { flag: '🇯🇵', label: 'Romaji' }
    case 'ja': return { flag: '🇯🇵', label: 'JP' }
    case 'de': return { flag: '🇩🇪', label: 'DE' }
    case 'es': return { flag: '🇪🇸', label: 'ES' }
    case 'it': return { flag: '🇮🇹', label: 'IT' }
    case 'pt': return { flag: '🇵🇹', label: 'PT' }
    default: return { flag: '🏳️', label: lang.toUpperCase() }
  }
}

/**
 * Returns the alternative titles to display on the detail page: every name in
 * `title.names`, deduplicated case-insensitively, excluding the one already shown
 * as the main title and the `original_title`. Ordered by language priority.
 */
export function getAlternativeNames(title: Title, preferredLang?: string): { name: string; language: string }[] {
  if (!title.names || title.names.length === 0) return []
  const pref = preferredLang || currentMetadataLanguage || 'fr'
  const norm = (s: string) => s.trim().toLowerCase()
  const shown = new Set<string>([norm(getName(title, pref))])
  if (title.original_title) shown.add(norm(title.original_title))
  const order = Array.from(new Set([pref, 'fr', 'en', 'x-romaji', 'ja', 'de', 'es', 'it', 'pt']))
  const langRank = (lang: string) => {
    const i = order.indexOf(lang)
    return i === -1 ? order.length : i
  }
  const seen = new Set<string>()
  const out: { name: string; language: string }[] = []
  for (const n of title.names) {
    const key = norm(n.name)
    if (shown.has(key) || seen.has(key)) continue
    seen.add(key)
    out.push({ name: n.name, language: n.language })
  }
  return out.sort((a, b) => langRank(a.language) - langRank(b.language))
}

/** Returns the display label for a title type. */
export function getTypeLabel(type: TitleType, locale: Locale = getLocale()): string {
  switch (type) {
    case 'movie': return translate(locale, 'common.movie')
    case 'series': return translate(locale, 'common.series')
    default: return type
  }
}

/** Returns the display label for a title status. */
export function getStatusLabel(status: TitleStatus, locale: Locale = getLocale()): string {
  switch (status) {
    case 'watching': return translate(locale, 'status.watching')
    case 'completed': return translate(locale, 'status.completed')
    case 'dropped': return translate(locale, 'status.dropped')
    case 'plan_to_watch': return translate(locale, 'status.planToWatch')
    default: return status
  }
}

/** Returns a human-friendly display label for a matching source strategy. */
export function formatMatchSource(source: string | null | undefined, locale: Locale = getLocale()): string {
  if (!source) return ''
  const map: Record<string, TranslationKey> = {
    plex_ids: 'common.matchSourceScrobble',
    scrobble_ids: 'common.matchSourceScrobble',
    scrobble: 'common.matchSourceScrobble',
    crossref: 'common.matchSourceCrossref',
    tmdb: 'common.matchSourceTmdb',
    tmdb_search: 'common.matchSourceTmdb',
    tvdb: 'common.matchSourceTvdb',
    tvdb_search: 'common.matchSourceTvdb',
    anilist: 'common.matchSourceAnilist',
    anilist_search: 'common.matchSourceAnilist',
    gemini_fuzzy: 'common.matchSourceGemini',
    manual: 'common.matchSourceManual',
    jellyfin_sync: 'common.matchSourceJellyfinSync',
    jellyfin_webhook: 'common.matchSourceJellyfinWebhook',
    prowlarr: 'common.matchSourceProwlarr',
    batch: 'common.matchSourceBatch',
  }
  const key = map[source]
  return key ? translate(locale, key) : source.replace(/_/g, ' ')
}

/** Formats a date string to locale short format. */
export function formatDate(dateStr: string | null | undefined, locale: Locale = getLocale()): string {
  if (!dateStr) return ''
  const d = new Date(dateStr)
  if (isNaN(d.getTime())) return ''
  return d.toLocaleDateString(getLocaleTag(locale), { day: 'numeric', month: 'short', year: 'numeric' })
}

/**
 * Formats a date as a short relative label ("now", "5m ago", "in 3h", "Apr 5").
 * Anything past 24h falls back to a day+month label — beyond that the absolute
 * date is more useful than "32d ago". Callers needing the exact date should
 * pair this with a tooltip via `formatDateTime`.
 */
export function formatRelativeTime(dateStr: string, locale: Locale = getLocale()): string {
  const d = new Date(dateStr)
  const now = new Date()
  const diffMs = d.getTime() - now.getTime()
  const absDiffMs = Math.abs(diffMs)

  if (absDiffMs < 60_000) return translate(locale, 'common.now')
  if (absDiffMs < 3_600_000) {
    const mins = Math.round(absDiffMs / 60_000)
    return diffMs > 0
      ? translate(locale, 'common.inMinutes', { n: mins })
      : translate(locale, 'common.minutesAgo', { n: mins })
  }
  if (absDiffMs < 86_400_000) {
    const hours = Math.round(absDiffMs / 3_600_000)
    return diffMs > 0
      ? translate(locale, 'common.inHours', { n: hours })
      : translate(locale, 'common.hoursAgo', { n: hours })
  }
  return d.toLocaleDateString(getLocaleTag(locale), { day: 'numeric', month: 'short' })
}

/** Full date + time for tooltips. */
export function formatDateTime(dateStr: string | null | undefined, locale: Locale = getLocale()): string {
  if (!dateStr) return ''
  const d = new Date(dateStr)
  if (isNaN(d.getTime())) return ''
  return d.toLocaleString(getLocaleTag(locale), { day: 'numeric', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit' })
}

/** Formats a date string to "DD/MM/YYYY, HH:mm" (24h format). */
export function formatDateTime24h(dateStr: string | null | undefined): string {
  if (!dateStr) return ''
  const d = new Date(dateStr)
  if (isNaN(d.getTime())) return ''
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${pad(d.getDate())}/${pad(d.getMonth() + 1)}/${d.getFullYear()}, ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

/**
 * Returns the value to surface on a card when the given sort is active,
 * so the order is self-explanatory at a glance. Returns null when the value
 * is missing or the sort doesn't warrant a caption (e.g. title sort).
 */
export function formatSortCaption(title: Title, sortField: SortField, locale: Locale = getLocale()): string | null {
  switch (sortField) {
    case 'last_watched_at':
      return title.last_watched_at ? translate(locale, 'common.sortWatched', { date: formatDate(title.last_watched_at, locale) }) : null
    case 'updated_at':
      return title.updated_at ? translate(locale, 'common.sortUpdated', { date: formatDate(title.updated_at, locale) }) : null
    case 'created_at':
      return title.created_at ? translate(locale, 'common.sortAdded', { date: formatDate(title.created_at, locale) }) : null
    case 'release_date':
      return title.year ? translate(locale, 'common.sortReleased', { year: title.year }) : null
    case 'my_rating':
      return title.my_rating != null ? `★ ${title.my_rating}/10` : null
    case 'original_title':
    case 'relevance':
      return null
  }
}

/** Returns the total watched episodes across all seasons. */
export function watchedCount(title: Title): number {
  return (title.seasons ?? []).reduce(
    (sum, s) => sum + (s.episodes ?? []).filter((e) => e.watched).length,
    0
  )
}

/** Returns the total episode count across all seasons. */
export function totalEpisodes(title: Title): number {
  return (title.seasons ?? []).reduce(
    (sum, s) => sum + (s.episodes ?? []).length,
    0
  )
}

/**
 * Natural decomposition of watch time into years, days, hours, minutes.
 * E.g. "3 ans 87 j 16 h" (FR) / "3 yrs 87 d 16 h" (EN).
 */
export function formatHumanWatchtime(minutes: number | null | undefined, locale: string = getLocale()): string {
  if (!minutes || minutes <= 0) return '0 h'
  const totalMins = Math.round(minutes)
  const years = Math.floor(totalMins / (365 * 24 * 60))
  const remAfterYears = totalMins % (365 * 24 * 60)
  const days = Math.floor(remAfterYears / (24 * 60))
  const remAfterDays = remAfterYears % (24 * 60)
  const hours = Math.floor(remAfterDays / 60)
  const mins = remAfterDays % 60

  const isFr = locale === 'fr'
  const yearUnit = isFr ? (years > 1 ? 'ans' : 'an') : (years > 1 ? 'yrs' : 'yr')
  const dayUnit = isFr ? 'j' : 'd'
  const hourUnit = 'h'
  const minUnit = 'm'

  if (years > 0) {
    return `${years} ${yearUnit} ${days} ${dayUnit} ${hours} ${hourUnit}`
  }
  if (days > 0) {
    if (mins > 0) {
      return `${days} ${dayUnit} ${hours} ${hourUnit} ${mins} ${minUnit}`
    }
    return `${days} ${dayUnit} ${hours} ${hourUnit}`
  }
  if (hours > 0) {
    if (mins > 0) {
      return `${hours} ${hourUnit} ${mins} ${minUnit}`
    }
    return `${hours} ${hourUnit}`
  }
  return `${mins} ${minUnit}`
}

/** Formats a watchtime in minutes to a human-readable string (e.g. "2h 30m"). Returns null if absent or <= 0. */
export function formatWatchtime(minutes: number | null | undefined): string | null {
  if (!minutes || minutes <= 0) return null
  const h = Math.floor(minutes / 60)
  const m = minutes % 60
  if (h === 0) return `${m}m`
  if (m === 0) return `${h}h`
  return `${h}h ${m}m`
}

/** Formats binge estimation duration (e.g. "3h 15m", "45m", "1j 4h" / "1d 4h", "2j" / "2d"). */
export function formatBingeTime(minutes: number | null | undefined, locale: Locale = getLocale()): string {
  if (!minutes || minutes <= 0) return '0m'
  const days = Math.floor(minutes / (24 * 60))
  const remainingMinsAfterDays = minutes % (24 * 60)
  const hours = Math.floor(remainingMinsAfterDays / 60)
  const mins = remainingMinsAfterDays % 60
  const dayUnit = locale === 'fr' ? 'j' : 'd'

  if (days > 0) {
    return hours > 0 ? `${days}${dayUnit} ${hours}h` : `${days}${dayUnit}`
  }
  if (hours > 0) {
    return mins > 0 ? `${hours}h ${mins.toString().padStart(2, '0')}m` : `${hours}h`
  }
  return `${mins}m`
}

/** Returns true if an episode title is a placeholder ("TBA", "TBD"). */
export function isTBAEpisodeName(name: string | null | undefined): boolean {
  if (!name) return false
  const upper = name.trim().toUpperCase()
  return upper === 'TBA' || upper === 'TBD'
}

/** Returns true if an episode air date is known and in the past or today (YYYY-MM-DD). */
export function isEpisodeAired(airDate: string | null | undefined): boolean {
  if (!airDate) return false
  const today = new Date().toISOString().slice(0, 10)
  return airDate <= today
}

/** Returns true if an episode is considered unaired / unreleased / TBA. */
export function isUnairedOrTBA(ep: { name?: string | null; air_date?: string | null; is_tba?: boolean } | null | undefined): boolean {
  if (!ep) return false
  if (ep.is_tba) return true
  if (isTBAEpisodeName(ep.name)) return true
  if (ep.air_date) {
    const today = new Date().toISOString().slice(0, 10)
    if (ep.air_date > today) return true
  }
  return false
}

/** Returns the total unwatched episodes across all seasons, excluding unaired / TBA placeholder episodes. */
export function unwatchedEpisodesCount(title: Title): number {
  return (title.seasons ?? []).reduce(
    (sum, s) => sum + (s.episodes ?? []).filter((e) => !e.watched && !isUnairedOrTBA(e)).length,
    0
  )
}

/**
 * Compact watchtime for tight strips (e.g. Library stats line). Always returns
 * a non-empty string — `0m` for zero — so the strip never shows a hole.
 * Drops the minutes once we cross the hour mark to keep glance-readable.
 */
export function formatWatchtimeShort(minutes: number | null | undefined): string {
  const total = Math.max(0, Math.round(minutes ?? 0))
  if (total < 60) return `${total}m`
  return `${Math.floor(total / 60)}h`
}

/**
 * Builds an AniList media URL from an ID.
 * Shared across pages/components to keep the URL shape consistent — Title.anilist_id is number,
 * Season.anilist_id is string, both coerce cleanly via template literal.
 */
export function aniListMediaUrl(id: number | string): string {
  return `https://anilist.co/anime/${id}`
}

/**
 * Resolves the AniList URL to expose for a title, or null if no usable mapping exists.
 * Movies use the title's anilist_id; single-season anime use the season's mapping (preferred
 * over the title's, since AniList tracks each season as its own entry); multi-season anime
 * resolve at season-level only and return null here.
 * When no seasons are fetched yet (e.g. a title still pending match review) the title's
 * anilist_id describes season 1, so it's the best link available until seasons load.
 */
export function computeAniListUrl(title: Title): string | null {
  if (!title.is_anime) return null
  if (title.type === 'movie') {
    return title.anilist_id ? aniListMediaUrl(title.anilist_id) : null
  }
  const seasons = title.seasons ?? []
  if (seasons.length === 0) {
    return title.anilist_id ? aniListMediaUrl(title.anilist_id) : null
  }
  if (seasons.length === 1) {
    const s1 = seasons[0]
    return s1?.anilist_id ? aniListMediaUrl(s1.anilist_id) : null
  }
  return null
}

/**
 * Resolves a cover image filename or URL to its full downloadable / displayable path.
 * Relative filenames (e.g. "abc123.webp") are prefixed with "/api/covers/".
 * Null, undefined, or empty values return null.
 */
export function getCoverUrl(coverUrl: string | null | undefined): string | null {
  if (!coverUrl) return null
  if (coverUrl.startsWith('http://') || coverUrl.startsWith('https://') || coverUrl.startsWith('/')) {
    return coverUrl
  }
  return `/api/covers/${coverUrl}`
}

/**
 * Formats a byte count into localized human-readable binary size units
 * (`B/KB/MB/GB/TB` for `en`, `o/Ko/Mo/Go/To` for `fr`).
 */
export function formatBytes(bytes: number | null | undefined, locale: Locale = getLocale()): string {
  const units = locale === 'fr'
    ? ['o', 'Ko', 'Mo', 'Go', 'To']
    : ['B', 'KB', 'MB', 'GB', 'TB']

  if (bytes == null || !Number.isFinite(bytes) || bytes <= 0) {
    return `0 ${units[0]}`
  }
  if (bytes < 1024) {
    return `${Math.round(bytes)} ${units[0]}`
  }

  const i = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1)
  const value = bytes / Math.pow(1024, i)
  const formatted = value.toFixed(1).replace(/\.0$/, '')
  return `${formatted} ${units[i]}`
}
