import { describe, it, expect } from 'vitest'
import { aniListMediaUrl, computeAniListUrl, getName, getAlternativeNames, getTypeLabel, getStatusLabel, formatMatchSource, formatDate, formatDateTime24h, hexToRgba, watchedCount, totalEpisodes, unwatchedEpisodesCount, formatBingeTime, formatHumanWatchtime, getCoverUrl, isEpisodeAired, isUnairedOrTBA, formatBytes } from './utils'
import type { Title, TitleName, Season, Episode, TitleType } from './types'

function makeTitle(overrides: Partial<Title> = {}): Title {
  return {
    id: 1, type: 'movie', is_anime: false, year: 2024, cover_url: null, accent_hex: null, imdb_id: null,
    simkl_id: null, simkl_slug: null, anilist_id: null,
    tmdb_id: null, tvdb_id: null, my_rating: null, status: 'watching', series_status: null,
    match_status: 'confirmed', original_title: null, match_source: null, names: [], seasons: [],
    overview: null, genres: null, runtime: null, tmdb_rating: null, credits: null,
    anilist_rating: null, release_date: null, total_watch_minutes: 0, created_at: '', updated_at: '',
    ...overrides,
  }
}

function makeName(name: string, lang: string, primary: boolean): TitleName {
  return { id: 1, title_id: 1, name, language: lang, is_primary: primary }
}

function makeEpisode(watched: boolean): Episode {
  return { id: 1, season_id: 1, episode: 1, name: null, air_date: null, watched, first_watched_at: null, last_watched_at: null }
}

function makeSeason(episodes: Episode[]): Season {
  return { id: 1, title_id: 1, season_number: 1, total_episodes: null, episodes }
}

describe('getName', () => {
  it('prefers French over English by default', () => {
    const t = makeTitle({ names: [makeName('Eng', 'en', true), makeName('Fr', 'fr', false)] })
    expect(getName(t, 'fr')).toBe('Fr')
  })

  it('prefers English when preferredLang is en', () => {
    const t = makeTitle({ names: [makeName('Eng', 'en', true), makeName('Fr', 'fr', false)] })
    expect(getName(t, 'en')).toBe('Eng')
  })

  it('prefers German when preferredLang is de', () => {
    const t = makeTitle({ names: [makeName('Eng', 'en', true), makeName('Fr', 'fr', false), makeName('De', 'de', false)] })
    expect(getName(t, 'de')).toBe('De')
  })

  it('falls back to English when preferred language is not present', () => {
    const t = makeTitle({ names: [makeName('Eng', 'en', false), makeName('Alt', 'it', false)] })
    expect(getName(t, 'de')).toBe('Eng')
  })

  it('falls back to romaji for anime when no preferred/en/fr', () => {
    const t = makeTitle({
      is_anime: true,
      names: [makeName('Shingeki no Kyojin', 'x-romaji', false), makeName('進撃の巨人', 'ja', false)],
    })
    expect(getName(t)).toBe('Shingeki no Kyojin')
  })

  it('falls back to ja when anime has no romaji', () => {
    const t = makeTitle({ is_anime: true, names: [makeName('進撃の巨人', 'ja', false)] })
    expect(getName(t)).toBe('進撃の巨人')
  })

  it('does not use romaji fallback for non-anime', () => {
    const t = makeTitle({ is_anime: false, names: [makeName('Something', 'x-romaji', false), makeName('Alt', 'de', false)] })
    expect(getName(t)).toBe('Something')
  })

  it('falls back to first name when nothing matches', () => {
    const t = makeTitle({ names: [makeName('De', 'de', false)] })
    expect(getName(t)).toBe('De')
  })

  it('returns (untitled) for empty names', () => {
    expect(getName(makeTitle())).toBe('(untitled)')
    expect(getName(makeTitle({ names: undefined as unknown as TitleName[] }))).toBe('(untitled)')
  })
})

describe('getAlternativeNames', () => {
  it('returns alternative names ordered with preferred language first', () => {
    const t = makeTitle({
      names: [
        makeName('Inception', 'en', true),
        makeName('Origine', 'fr', false),
        makeName('Inception (DE)', 'de', false),
      ],
    })
    const altFR = getAlternativeNames(t, 'fr')
    // Primary was 'Origine', alternatives should be 'Inception' (en) and 'Inception (DE)' (de)
    expect(altFR.map(a => a.name)).toEqual(['Inception', 'Inception (DE)'])

    const altEN = getAlternativeNames(t, 'en')
    // Primary was 'Inception', alternatives should be 'Origine' (fr) and 'Inception (DE)' (de)
    expect(altEN.map(a => a.name)).toEqual(['Origine', 'Inception (DE)'])
  })
})

describe('getTypeLabel', () => {
  const cases: [TitleType, string][] = [
    ['movie', 'Movie'],
    ['series', 'Series'],
  ]
  it.each(cases)('%s → %s', (input, expected) => {
    expect(getTypeLabel(input)).toBe(expected)
  })
})

describe('getStatusLabel', () => {
  const cases: [string, string][] = [
    ['watching', 'Watching'],
    ['completed', 'Completed'],
    ['dropped', 'Dropped'],
    ['plan_to_watch', 'Plan to Watch'],
  ]
  it.each(cases)('%s → %s', (input, expected) => {
    expect(getStatusLabel(input as any)).toBe(expected)
  })
})

describe('formatDate', () => {
  it('formats a valid date', () => {
    const result = formatDate('2024-03-15')
    expect(result).toContain('Mar')
    expect(result).toContain('15')
    expect(result).toContain('2024')
  })

  it('returns empty for null/undefined', () => {
    expect(formatDate(null)).toBe('')
    expect(formatDate(undefined)).toBe('')
  })

  it('returns empty for invalid date', () => {
    expect(formatDate('not-a-date')).toBe('')
  })
})

describe('formatDateTime24h', () => {
  it('formats valid ISO date into DD/MM/YYYY, HH:mm format', () => {
    const d = new Date(2026, 7, 19, 14, 5) // August 19, 2026 at 14:05
    expect(formatDateTime24h(d.toISOString())).toBe('19/08/2026, 14:05')
  })

  it('returns empty for null/undefined/invalid', () => {
    expect(formatDateTime24h(null)).toBe('')
    expect(formatDateTime24h(undefined)).toBe('')
    expect(formatDateTime24h('invalid-date')).toBe('')
  })
})

describe('watchedCount', () => {
  it('counts watched episodes across seasons', () => {
    const t = makeTitle({
      seasons: [
        makeSeason([makeEpisode(true), makeEpisode(false)]),
        makeSeason([makeEpisode(true), makeEpisode(true)]),
      ],
    })
    expect(watchedCount(t)).toBe(3)
  })

  it('returns 0 for no seasons', () => {
    expect(watchedCount(makeTitle())).toBe(0)
  })

  it('handles null seasons/episodes', () => {
    expect(watchedCount(makeTitle({ seasons: undefined as unknown as Season[] }))).toBe(0)
    const t = makeTitle({ seasons: [{ ...makeSeason([]), episodes: null as unknown as Episode[] }] })
    expect(watchedCount(t)).toBe(0)
  })
})

describe('totalEpisodes', () => {
  it('counts all episodes', () => {
    const t = makeTitle({
      seasons: [makeSeason([makeEpisode(true), makeEpisode(false)]), makeSeason([makeEpisode(true)])],
    })
    expect(totalEpisodes(t)).toBe(3)
  })

  it('returns 0 for empty', () => {
    expect(totalEpisodes(makeTitle())).toBe(0)
  })
})

describe('hexToRgba', () => {
  it('converts well-formed hex', () => {
    expect(hexToRgba('#d4ad7a', 0.10)).toBe('rgba(212, 173, 122, 0.1)')
  })

  it('returns empty for invalid input', () => {
    expect(hexToRgba(null, 0.1)).toBe('')
    expect(hexToRgba(undefined, 0.1)).toBe('')
    expect(hexToRgba('#xyz', 0.1)).toBe('')
    expect(hexToRgba('d4ad7a', 0.1)).toBe('')
  })
})

describe('aniListMediaUrl', () => {
  it('builds URL from numeric id', () => {
    expect(aniListMediaUrl(12345)).toBe('https://anilist.co/anime/12345')
  })

  it('builds URL from string id', () => {
    expect(aniListMediaUrl('98765')).toBe('https://anilist.co/anime/98765')
  })
})

describe('computeAniListUrl', () => {
  it('returns null for non-anime', () => {
    const t = makeTitle({ is_anime: false, type: 'movie', anilist_id: 42 })
    expect(computeAniListUrl(t)).toBeNull()
  })

  it('returns URL for anime movie with anilist_id', () => {
    const t = makeTitle({ is_anime: true, type: 'movie', anilist_id: 42 })
    expect(computeAniListUrl(t)).toBe('https://anilist.co/anime/42')
  })

  it('returns null for anime movie without anilist_id', () => {
    const t = makeTitle({ is_anime: true, type: 'movie', anilist_id: null })
    expect(computeAniListUrl(t)).toBeNull()
  })

  it('returns season URL for single-season anime with mapping (not title id)', () => {
    const season: Season = { ...makeSeason([]), anilist_id: '999' }
    const t = makeTitle({ is_anime: true, type: 'series', anilist_id: 1, seasons: [season] })
    expect(computeAniListUrl(t)).toBe('https://anilist.co/anime/999')
  })

  it('returns null for single-season anime without season mapping', () => {
    const season: Season = { ...makeSeason([]), anilist_id: null }
    const t = makeTitle({ is_anime: true, type: 'series', anilist_id: 1, seasons: [season] })
    expect(computeAniListUrl(t)).toBeNull()
  })

  it('returns null for multi-season anime', () => {
    const s1: Season = { ...makeSeason([]), anilist_id: '111' }
    const s2: Season = { ...makeSeason([]), id: 2, season_number: 2, anilist_id: '222' }
    const t = makeTitle({ is_anime: true, type: 'series', seasons: [s1, s2] })
    expect(computeAniListUrl(t)).toBeNull()
  })

  it('returns title URL for anime series with no seasons fetched yet (pending match review)', () => {
    const t = makeTitle({ is_anime: true, type: 'series', anilist_id: 1234, seasons: [] })
    expect(computeAniListUrl(t)).toBe('https://anilist.co/anime/1234')
  })

  it('returns null for anime series with no seasons array and no title id (unconfirmed title)', () => {
    const t = makeTitle({ is_anime: true, type: 'series', anilist_id: null, seasons: undefined as unknown as Season[] })
    expect(computeAniListUrl(t)).toBeNull()
  })
})

describe('getCoverUrl', () => {
  it('returns null for null, undefined, or empty coverUrl', () => {
    expect(getCoverUrl(null)).toBeNull()
    expect(getCoverUrl(undefined)).toBeNull()
    expect(getCoverUrl('')).toBeNull()
  })

  it('prefixes relative filenames with /api/covers/', () => {
    expect(getCoverUrl('abc123.webp')).toBe('/api/covers/abc123.webp')
  })

  it('leaves absolute URLs untouched', () => {
    expect(getCoverUrl('http://example.com/cover.jpg')).toBe('http://example.com/cover.jpg')
    expect(getCoverUrl('https://example.com/cover.jpg')).toBe('https://example.com/cover.jpg')
    expect(getCoverUrl('/custom/path/cover.jpg')).toBe('/custom/path/cover.jpg')
  })
})

describe('formatMatchSource', () => {
  it('returns empty string for null or undefined', () => {
    expect(formatMatchSource(null)).toBe('')
    expect(formatMatchSource(undefined)).toBe('')
    expect(formatMatchSource('')).toBe('')
  })

  it('maps plex_ids to Scrobble metadata', () => {
    expect(formatMatchSource('plex_ids')).toBe('Scrobble metadata')
    expect(formatMatchSource('scrobble_ids')).toBe('Scrobble metadata')
  })

  it('maps standard search sources to readable labels', () => {
    expect(formatMatchSource('tmdb')).toBe('TMDB Search')
    expect(formatMatchSource('tmdb_search')).toBe('TMDB Search')
    expect(formatMatchSource('tvdb_search')).toBe('TVDB Search')
    expect(formatMatchSource('anilist_search')).toBe('AniList Search')
    expect(formatMatchSource('crossref')).toBe('Anime Cross-Ref DB')
    expect(formatMatchSource('gemini_fuzzy')).toBe('Gemini AI Search')
    expect(formatMatchSource('manual')).toBe('Manual Match')
    expect(formatMatchSource('jellyfin_sync', 'en')).toBe('Jellyfin Sync')
    expect(formatMatchSource('jellyfin_sync', 'fr')).toBe('Synchro Jellyfin')
    expect(formatMatchSource('jellyfin_webhook', 'en')).toBe('Jellyfin Webhook')
    expect(formatMatchSource('jellyfin_webhook', 'fr')).toBe('Webhook Jellyfin')
    expect(formatMatchSource('prowlarr', 'en')).toBe('Prowlarr')
    expect(formatMatchSource('batch', 'en')).toBe('Batch Import')
    expect(formatMatchSource('batch', 'fr')).toBe('Import en lot')
  })

  it('formats unknown source by replacing underscores', () => {
    expect(formatMatchSource('custom_provider_test')).toBe('custom provider test')
  })
})

describe('formatBingeTime', () => {
  it('formats 0 or negative minutes as 0m', () => {
    expect(formatBingeTime(0)).toBe('0m')
    expect(formatBingeTime(-10)).toBe('0m')
    expect(formatBingeTime(null)).toBe('0m')
  })

  it('formats minutes under 1 hour', () => {
    expect(formatBingeTime(45)).toBe('45m')
  })

  it('formats hours and minutes', () => {
    expect(formatBingeTime(195)).toBe('3h 15m')
    expect(formatBingeTime(60)).toBe('1h')
    expect(formatBingeTime(65)).toBe('1h 05m')
  })

  it('formats days and hours', () => {
    expect(formatBingeTime(1500, 'en')).toBe('1d 1h')
    expect(formatBingeTime(1440, 'en')).toBe('1d')
    expect(formatBingeTime(2880, 'en')).toBe('2d')
    expect(formatBingeTime(1500, 'fr')).toBe('1j 1h')
    expect(formatBingeTime(1440, 'fr')).toBe('1j')
    expect(formatBingeTime(2880, 'fr')).toBe('2j')
  })
})

describe('unwatchedEpisodesCount', () => {
  it('counts unwatched episodes correctly across seasons', () => {
    const s1 = makeSeason([makeEpisode(true), makeEpisode(false)])
    const s2 = makeSeason([makeEpisode(false), makeEpisode(false)])
    const t = makeTitle({ seasons: [s1, s2] })
    expect(unwatchedEpisodesCount(t)).toBe(3)
  })

  it('returns 0 when all episodes are watched or seasons empty', () => {
    const s1 = makeSeason([makeEpisode(true), makeEpisode(true)])
    const t = makeTitle({ seasons: [s1] })
    expect(unwatchedEpisodesCount(t)).toBe(0)
    expect(unwatchedEpisodesCount(makeTitle({ seasons: [] }))).toBe(0)
  })

  it('ignores TBA placeholder episodes when counting unwatched', () => {
    const epTBA: Episode = { id: 2, season_id: 1, episode: 2, name: 'TBA', air_date: null, watched: false, first_watched_at: null, last_watched_at: null }
    const s1 = makeSeason([makeEpisode(true), epTBA])
    const t = makeTitle({ seasons: [s1] })
    expect(unwatchedEpisodesCount(t)).toBe(0)
  })

  it('ignores future unaired episodes when counting unwatched', () => {
    const epFuture: Episode = { id: 2, season_id: 1, episode: 2, name: '7:00 A.M.', air_date: '2099-01-01', watched: false, first_watched_at: null, last_watched_at: null }
    const s1 = makeSeason([makeEpisode(true), epFuture])
    const t = makeTitle({ seasons: [s1] })
    expect(unwatchedEpisodesCount(t)).toBe(0)
  })
})

describe('isEpisodeAired', () => {
  it('returns true for past dates and today', () => {
    expect(isEpisodeAired('2020-01-01')).toBe(true)
    const today = new Date().toISOString().slice(0, 10)
    expect(isEpisodeAired(today)).toBe(true)
  })

  it('returns false for future dates, null, undefined or empty', () => {
    expect(isEpisodeAired('2099-01-01')).toBe(false)
    expect(isEpisodeAired(null)).toBe(false)
    expect(isEpisodeAired(undefined)).toBe(false)
    expect(isEpisodeAired('')).toBe(false)
  })
})

describe('isUnairedOrTBA', () => {
  it('returns true for placeholder names TBA and TBD', () => {
    expect(isUnairedOrTBA({ name: 'TBA' })).toBe(true)
    expect(isUnairedOrTBA({ name: 'tbd' })).toBe(true)
  })

  it('returns true for future air dates even with real titles', () => {
    expect(isUnairedOrTBA({ name: '7:00 A.M.', air_date: '2099-01-01' })).toBe(true)
  })

  it('returns true when is_tba is set', () => {
    expect(isUnairedOrTBA({ is_tba: true })).toBe(true)
  })

  it('returns false for past air dates with real titles', () => {
    expect(isUnairedOrTBA({ name: 'Pilot', air_date: '2024-01-01' })).toBe(false)
  })
})

describe('formatHumanWatchtime', () => {
  it('handles null, undefined, 0 or negative minutes', () => {
    expect(formatHumanWatchtime(null, 'fr')).toBe('0 h')
    expect(formatHumanWatchtime(undefined, 'fr')).toBe('0 h')
    expect(formatHumanWatchtime(0, 'fr')).toBe('0 h')
    expect(formatHumanWatchtime(-50, 'fr')).toBe('0 h')
  })

  it('formats minutes only under 1 hour', () => {
    expect(formatHumanWatchtime(45, 'fr')).toBe('45 m')
    expect(formatHumanWatchtime(1, 'fr')).toBe('1 m')
  })

  it('formats hours and minutes', () => {
    expect(formatHumanWatchtime(60, 'fr')).toBe('1 h')
    expect(formatHumanWatchtime(135, 'fr')).toBe('2 h 15 m')
  })

  it('formats days and hours', () => {
    expect(formatHumanWatchtime(1440, 'fr')).toBe('1 j 0 h')
    expect(formatHumanWatchtime(1440 + 120, 'fr')).toBe('1 j 2 h')
    expect(formatHumanWatchtime(1440 + 120 + 30, 'fr')).toBe('1 j 2 h 30 m')
  })

  it('formats years, days, hours correctly in French and English', () => {
    // 3 years (3 * 365 * 24 * 60 = 1576800), 87 days (87 * 24 * 60 = 125280), 16 hours (16 * 60 = 960) -> 1703040 mins
    const mins = 3 * 365 * 24 * 60 + 87 * 24 * 60 + 16 * 60
    expect(formatHumanWatchtime(mins, 'fr')).toBe('3 ans 87 j 16 h')
    expect(formatHumanWatchtime(mins, 'en')).toBe('3 yrs 87 d 16 h')

    const oneYear = 1 * 365 * 24 * 60 + 10 * 24 * 60 + 5 * 60
    expect(formatHumanWatchtime(oneYear, 'fr')).toBe('1 an 10 j 5 h')
    expect(formatHumanWatchtime(oneYear, 'en')).toBe('1 yr 10 d 5 h')
  })
})

describe('formatBytes', () => {
  it('handles null, undefined, zero, negative, and non-finite inputs', () => {
    for (const invalid of [null, undefined, 0, -512, Number.NaN, Number.POSITIVE_INFINITY]) {
      expect(formatBytes(invalid, 'en')).toBe('0 B')
      expect(formatBytes(invalid, 'fr')).toBe('0 o')
    }
  })

  it('formats sub-kilobyte values in bytes', () => {
    expect(formatBytes(1, 'en')).toBe('1 B')
    expect(formatBytes(512, 'en')).toBe('512 B')
    expect(formatBytes(1023, 'en')).toBe('1023 B')
    expect(formatBytes(512, 'fr')).toBe('512 o')
  })

  it('formats KB, MB, GB, and TB cleanly in English and French', () => {
    expect(formatBytes(1024, 'en')).toBe('1 KB')
    expect(formatBytes(1024, 'fr')).toBe('1 Ko')

    expect(formatBytes(1536, 'en')).toBe('1.5 KB')
    expect(formatBytes(1536, 'fr')).toBe('1.5 Ko')

    expect(formatBytes(5 * 1024 * 1024, 'en')).toBe('5 MB')
    expect(formatBytes(1.5 * 1024 * 1024, 'fr')).toBe('1.5 Mo')

    expect(formatBytes(Math.round(16.4 * 1024 ** 3), 'en')).toBe('16.4 GB')
    expect(formatBytes(Math.round(16.4 * 1024 ** 3), 'fr')).toBe('16.4 Go')

    expect(formatBytes(Math.round(2.5 * 1024 ** 4), 'en')).toBe('2.5 TB')
    expect(formatBytes(Math.round(2.5 * 1024 ** 4), 'fr')).toBe('2.5 To')
  })

  it('clamps values exceeding TB to the largest supported unit', () => {
    expect(formatBytes(2 * 1024 ** 5, 'en')).toBe('2048 TB')
    expect(formatBytes(2 * 1024 ** 5, 'fr')).toBe('2048 To')
  })
})


