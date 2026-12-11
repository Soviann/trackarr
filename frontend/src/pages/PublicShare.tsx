import { useEffect, useState, useMemo } from 'preact/hooks'
import { CoverImage } from '../components/CoverImage'
import { TypeBadge } from '../components/TypeBadge'
import { useTranslation } from '../i18n'
import type { PublicSharedTitle } from '../types'
import s from './PublicShare.module.css'

interface ParsedCredits {
  directors: string[]
  actors: string[]
}

function parsePublicCredits(raw?: string): ParsedCredits {
  if (!raw) return { directors: [], actors: [] }
  try {
    const parsed = JSON.parse(raw) as {
      directors?: string[]
      cast?: Array<{ name?: string }>
      actors?: string[]
    }
    const directors = Array.isArray(parsed.directors) ? parsed.directors.slice(0, 3) : []
    let actors: string[] = []
    if (Array.isArray(parsed.cast)) {
      actors = parsed.cast
        .map(c => c?.name)
        .filter((n): n is string => Boolean(n))
        .slice(0, 8)
    } else if (Array.isArray(parsed.actors)) {
      actors = parsed.actors.slice(0, 8)
    }
    return { directors, actors }
  } catch {
    return { directors: [], actors: [] }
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
                  {data.year > 0 && <span className={s.metaText}>{data.year}</span>}
                  {data.runtime && data.runtime > 0 && (
                    <span className={s.metaText}>{t('share.runtimeMin', { min: data.runtime })}</span>
                  )}
                  {data.type === 'series' && data.season_count && data.season_count > 0 && (
                    <span className={s.metaText}>
                      {data.season_count === 1
                        ? t('share.seasonsCount', { count: data.season_count })
                        : t('share.seasonsCountPlural', { count: data.season_count })}
                    </span>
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
              </div>
            </section>

            {data.overview && (
              <section className={s.card}>
                <div className={s.cardLabel}>{t('details.overview')}</div>
                <p className={s.overview}>{data.overview}</p>
              </section>
            )}

            {(credits.directors.length > 0 || credits.actors.length > 0) && (
              <section className={s.card}>
                <div className={s.cardLabel}>{t('share.castAndCrew')}</div>
                <div className={s.creditsList}>
                  {credits.directors.map(d => (
                    <span key={`dir-${d}`} className={s.creditChip}>
                      {d}
                      <span className={s.creditRole}>({t('stats.director')})</span>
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
