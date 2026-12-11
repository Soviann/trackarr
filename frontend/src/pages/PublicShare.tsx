import { useEffect, useState, useMemo } from 'preact/hooks'
import { CoverImage } from '../components/CoverImage'
import { TypeBadge } from '../components/TypeBadge'
import { WatchProviderBadges } from '../components/WatchProviderBadges'
import { useTranslation } from '../i18n'
import { formatDate } from '../utils'
import type { PublicSharedTitle } from '../types'
import s from './PublicShare.module.css'

interface CreditItem {
  name: string
  role: string
}

interface ParsedCredits {
  crew: CreditItem[]
  actors: string[]
}

const CREW_ROLES = new Set(['director', 'writer', 'composer', 'creator'])

function parsePublicCredits(raw?: string): ParsedCredits {
  if (!raw) return { crew: [], actors: [] }
  try {
    const parsed = JSON.parse(raw) as unknown
    if (Array.isArray(parsed)) {
      const crew: CreditItem[] = []
      const actors: string[] = []
      for (const item of parsed) {
        if (!item || typeof item !== 'object') continue
        const name = typeof (item as CreditItem).name === 'string' ? (item as CreditItem).name.trim() : ''
        const role = typeof (item as CreditItem).role === 'string' ? (item as CreditItem).role.trim().toLowerCase() : ''
        if (!name) continue
        if (CREW_ROLES.has(role)) {
          if (crew.length < 5) crew.push({ name, role })
        } else if (actors.length < 10) {
          actors.push(name)
        }
      }
      return { crew, actors }
    }
    return { crew: [], actors: [] }
  } catch {
    return { crew: [], actors: [] }
  }
}

export function PublicShare({ token }: { token?: string; path?: string }) {
  const { t } = useTranslation()
  const [data, setData] = useState<PublicSharedTitle | null>(null)
  const [loading, setLoading] = useState(true)
  const [notFound, setNotFound] = useState(false)

  useEffect(() => {
    if (!token) {
      setNotFound(true)
      setLoading(false)
      return
    }
    let cancelled = false
    setLoading(true)
    setNotFound(false)

    fetch(`/api/share/${encodeURIComponent(token)}`)
      .then(async res => {
        if (!res.ok) {
          throw new Error('not_found')
        }
        return res.json() as Promise<PublicSharedTitle>
      })
      .then(json => {
        if (!cancelled) {
          setData(json)
          setLoading(false)
        }
      })
      .catch(() => {
        if (!cancelled) {
          setNotFound(true)
          setLoading(false)
        }
      })

    return () => {
      cancelled = true
    }
  }, [token])

  const credits = useMemo(() => parsePublicCredits(data?.credits), [data?.credits])

  const glowStyle = data?.accent_hex
    ? ({ '--share-accent-glow': `${data.accent_hex}33` } as Record<string, string>)
    : undefined

  return (
    <div className={s.page} style={glowStyle}>
      <div className={s.ambientGlow} aria-hidden="true" />
      <main className={s.container}>
        <div className={s.brandBar}>
          <span className={s.brandPill}>
            <span className={s.brandDot} aria-hidden="true" />
            {t('share.publicSubtitle')}
          </span>
        </div>

        {loading && <div className={s.skeleton} aria-busy="true" />}

        {!loading && notFound && (
          <section className={s.stateCard}>
            <h1 className={s.stateTitle}>{t('share.notFoundTitle')}</h1>
            <p className={s.stateDesc}>{t('share.notFoundDesc')}</p>
          </section>
        )}

        {!loading && data && (
          <>
            <section className={s.heroCard}>
              <div className={s.posterWrap}>
                <CoverImage
                  coverUrl={data.cover_url}
                  alt={data.title}
                  type={data.type}
                  is_anime={data.is_anime}
                />
              </div>
              <div className={s.metaCol}>
                <div className={s.badgeRow}>
                  <TypeBadge type={data.type} />
                  {data.release_date ? (
                    <span className={s.metaText}>{formatDate(data.release_date)}</span>
                  ) : (
                    data.year > 0 && <span className={s.metaText}>{data.year}</span>
                  )}
                  {(data.runtime ?? 0) > 0 && (
                    <span className={s.metaText}>{t('share.runtimeMin', { min: data.runtime! })}</span>
                  )}
                  {data.type === 'series' && (data.season_count ?? 0) > 0 && (
                    <span className={s.metaText}>
                      {data.season_count === 1
                        ? t('share.seasonsCount', { count: data.season_count! })
                        : t('share.seasonsCountPlural', { count: data.season_count! })}
                    </span>
                  )}
                  {data.origin_country && (
                    <span className={s.metaText}>{data.origin_country}</span>
                  )}
                </div>

                <h1 className={s.title}>{data.title}</h1>
                {data.original_title && data.original_title !== data.title && (
                  <p className={s.originalTitle}>{data.original_title}</p>
                )}

                <div className={s.scoresRow}>
                  {data.my_rating != null && data.my_rating > 0 && (
                    <span className={s.myRatingBadge}>
                      <span>★</span>
                      <span className={s.myRatingValue}>{data.my_rating}/10</span>
                      <span>· {t('share.myRating')}</span>
                    </span>
                  )}
                  {data.tmdb_rating != null && data.tmdb_rating > 0 && (
                    <span className={s.scorePill}>TMDB {data.tmdb_rating.toFixed(1)}</span>
                  )}
                  {data.anilist_rating != null && data.anilist_rating > 0 && (
                    <span className={s.scorePill}>AniList {data.anilist_rating}%</span>
                  )}
                </div>

                {data.genres && data.genres.length > 0 && (
                  <div className={s.genresRow}>
                    {data.genres.map(g => (
                      <span key={g} className={s.genreChip}>{g}</span>
                    ))}
                  </div>
                )}

                {data.watch_providers && data.watch_providers.length > 0 && (
                  <WatchProviderBadges providers={data.watch_providers} />
                )}
              </div>
            </section>

            {data.overview && (
              <section className={s.card}>
                <div className={s.cardLabel}>{t('details.overview')}</div>
                <p className={s.overview}>{data.overview}</p>
              </section>
            )}

            {(credits.crew.length > 0 || credits.actors.length > 0) && (
              <section className={s.card}>
                <div className={s.cardLabel}>{t('share.castAndCrew')}</div>
                <div className={s.creditsList}>
                  {credits.crew.map(c => (
                    <span key={`crew-${c.role}-${c.name}`} className={s.creditChip}>
                      {c.name}
                      <span className={s.creditRole}>
                        ({c.role === 'director'
                          ? t('stats.director')
                          : c.role === 'writer'
                            ? t('stats.writer')
                            : c.role === 'composer'
                              ? t('stats.composer')
                              : c.role})
                      </span>
                    </span>
                  ))}
                  {credits.actors.map(a => (
                    <span key={`act-${a}`} className={s.creditChip}>{a}</span>
                  ))}
                </div>
              </section>
            )}

            {(data.tmdb_id || data.imdb_id || data.anilist_id) && (
              <section className={s.card}>
                <div className={s.cardLabel}>{t('share.externalLinks')}</div>
                <div className={s.extRow}>
                  {data.tmdb_id && (
                    <a
                      className={s.extLink}
                      href={`https://www.themoviedb.org/${data.type === 'movie' ? 'movie' : 'tv'}/${data.tmdb_id}`}
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      TMDB ↗
                    </a>
                  )}
                  {data.imdb_id && (
                    <a
                      className={s.extLink}
                      href={`https://www.imdb.com/title/${data.imdb_id}/`}
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      IMDb ↗
                    </a>
                  )}
                  {data.anilist_id && (
                    <a
                      className={s.extLink}
                      href={`https://anilist.co/anime/${data.anilist_id}`}
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      AniList ↗
                    </a>
                  )}
                </div>
              </section>
            )}
          </>
        )}
      </main>
    </div>
  )
}
