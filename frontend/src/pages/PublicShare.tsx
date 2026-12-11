import { useEffect, useState, useMemo } from 'preact/hooks'
import type { CSSProperties } from 'preact'
import clsx from 'clsx'
import { CoverImage } from '../components/CoverImage'
import { coverBackground } from '../components/CoverPlaceholder'
import { WatchProviderBadges } from '../components/WatchProviderBadges'
import { useTranslation } from '../i18n'
import { formatDate, getTypeLabel, hexToRgba } from '../utils'
import type { PublicSharedTitle } from '../types'
import s from './TitleDetail.module.css'
import ps from './PublicShare.module.css'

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
    if (!Array.isArray(parsed)) return { crew: [], actors: [] }
    const crew: CreditItem[] = []
    const actors: string[] = []
    for (const item of parsed) {
      if (!item || typeof item !== 'object') continue
      const name = typeof (item as CreditItem).name === 'string' ? (item as CreditItem).name.trim() : ''
      const role = typeof (item as CreditItem).role === 'string' ? (item as CreditItem).role.trim().toLowerCase() : ''
      if (!name) continue
      if (CREW_ROLES.has(role)) {
        if (crew.length < 6) crew.push({ name, role })
      } else if (actors.length < 12) {
        actors.push(name)
      }
    }
    return { crew, actors }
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
        if (!res.ok) throw new Error('not_found')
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

  if (loading) {
    return <div className={s.loading}>{t('common.loading')}</div>
  }

  if (notFound || !data) {
    return (
      <div className={ps.stateWrapper}>
        <section className={ps.stateCard}>
          <h1 className={ps.stateTitle}>{t('share.notFoundTitle')}</h1>
          <p className={ps.stateDesc}>{t('share.notFoundDesc')}</p>
        </section>
      </div>
    )
  }

  const coverBg = coverBackground(data.cover_url, data.type)
  const pageStyle = {
    '--cover-bg': coverBg,
    ...(data.accent_hex && {
      '--cover-accent': data.accent_hex,
      '--cover-accent-wash': hexToRgba(data.accent_hex, 0.12),
      '--cover-accent-glow': hexToRgba(data.accent_hex, 0.24),
    }),
  } as CSSProperties

  const metaParts = [getTypeLabel(data.type)]
  if (data.year > 0) metaParts.push(String(data.year))
  if ((data.runtime ?? 0) > 0) metaParts.push(t('share.runtimeMin', { min: data.runtime! }))
  if (data.type === 'series' && (data.season_count ?? 0) > 0) {
    metaParts.push(
      data.season_count === 1
        ? t('share.seasonsCount', { count: data.season_count! })
        : t('share.seasonsCountPlural', { count: data.season_count! })
    )
  }

  const hasRatings =
    (data.my_rating != null && data.my_rating > 0) ||
    (data.tmdb_rating != null && data.tmdb_rating > 0) ||
    (data.anilist_rating != null && data.anilist_rating > 0)

  const hasExternalLinks = Boolean(
    data.imdb_id ||
    (data.tmdb_id != null && data.tmdb_id > 0) ||
    (data.anilist_id != null && data.anilist_id > 0)
  )

  return (
    <div className={s.page} style={pageStyle}>
      <div className={s.backdrop} aria-hidden="true" />
      <div className={s.ambientMesh} aria-hidden="true" />

      <div className={s.hero}>
        <span className={ps.brandPill}>
          <span className={ps.brandDot} aria-hidden="true" />
          {t('share.publicSubtitle')}
        </span>
      </div>

      <div className={s.layoutContainer}>
        <aside className={s.sidebarCol}>
          <div className={s.desktopPosterWrap}>
            <CoverImage
              coverUrl={data.cover_url}
              alt={data.title}
              type={data.type}
              is_anime={data.is_anime}
              className={s.desktopPoster}
              iconSize="48px"
            />
          </div>

          <div className={s.card}>
            <div className={s.cardLabel}>{t('details.mediaDetails')}</div>
            {data.release_date && (
              <div className={s.detailRow}>
                <span className={s.detailKey}>{t('share.releaseDate')}</span>
                <span className={s.detailVal}>{formatDate(data.release_date)}</span>
              </div>
            )}
            {data.origin_country && (
              <div className={s.detailRow}>
                <span className={s.detailKey}>{t('share.originCountry')}</span>
                <span className={s.detailVal}>{data.origin_country}</span>
              </div>
            )}
            {hasExternalLinks && (
              <div className={s.detailRow}>
                <span className={s.detailKey}>{t('details.sources')}</span>
                <div className={s.externalLinksWrap}>
                  {data.imdb_id && (
                    <a
                      href={`https://www.imdb.com/title/${data.imdb_id}/`}
                      target="_blank"
                      rel="noopener noreferrer"
                      className={`${s.extLinkBadge} ${s.extLinkImdb}`}
                    >
                      IMDb ↗
                    </a>
                  )}
                  {data.tmdb_id != null && data.tmdb_id > 0 && (
                    <a
                      href={`https://www.themoviedb.org/${data.type === 'movie' ? 'movie' : 'tv'}/${data.tmdb_id}`}
                      target="_blank"
                      rel="noopener noreferrer"
                      className={`${s.extLinkBadge} ${s.extLinkTmdb}`}
                    >
                      TMDB ↗
                    </a>
                  )}
                  {data.anilist_id != null && data.anilist_id > 0 && (
                    <a
                      href={`https://anilist.co/anime/${data.anilist_id}`}
                      target="_blank"
                      rel="noopener noreferrer"
                      className={`${s.extLinkBadge} ${s.extLinkAnilist}`}
                    >
                      AniList ↗
                    </a>
                  )}
                </div>
              </div>
            )}
          </div>
        </aside>

        <div className={s.mainCol}>
          <div className={s.identity}>
            <div className={s.tabletPosterWrap}>
              <CoverImage
                coverUrl={data.cover_url}
                alt={data.title}
                type={data.type}
                is_anime={data.is_anime}
                className={s.tabletPoster}
                iconSize="36px"
              />
            </div>

            <div className={s.identityInfo}>
              <h1 className={s.identityTitle}>{data.title}</h1>
              {data.original_title && data.original_title !== data.title && (
                <div className={s.identityMeta}>{data.original_title}</div>
              )}
              <div className={s.identityMeta}>{metaParts.join(' · ')}</div>
              {data.genres && data.genres.length > 0 && (
                <div className={s.genrePills}>
                  {data.genres.map(g => (
                    <span key={g} className={s.genrePill}>{g}</span>
                  ))}
                </div>
              )}
              {data.watch_providers && data.watch_providers.length > 0 && (
                <WatchProviderBadges providers={data.watch_providers} />
              )}
            </div>
          </div>

          {hasRatings && (
            <div className={clsx(s.card, s.ratingsCard)}>
              <div className={s.ratingHeaderRow}>
                {data.my_rating != null && data.my_rating > 0 && (
                  <div className={s.ratedScoreGroup}>
                    <span className={s.statLabelTerminal}>{t('share.myRating')}</span>
                    <span className={s.myRating}>{data.my_rating}</span>
                    <span className={s.myRatingSuffix}>/10</span>
                  </div>
                )}
                <div className={s.ratedActionsGroup}>
                  <div className={s.extRatings}>
                    {data.tmdb_rating != null && data.tmdb_rating > 0 && (
                      <div className={s.extItem}>
                        <div className={`${s.extScore} ${s.tmdbColor}`}>{data.tmdb_rating.toFixed(1)}</div>
                        <div className={s.extSource}>TMDB</div>
                      </div>
                    )}
                    {data.anilist_rating != null && data.anilist_rating > 0 && (
                      <div className={s.extItem}>
                        <div className={`${s.extScore} ${s.anilistColor}`}>{data.anilist_rating}%</div>
                        <div className={s.extSource}>AniList</div>
                      </div>
                    )}
                  </div>
                </div>
              </div>
            </div>
          )}

          {data.overview && (
            <div className={s.card}>
              <div className={s.cardLabel}>{t('details.overview')}</div>
              <p className={s.overview}>{data.overview}</p>
            </div>
          )}

          {(credits.crew.length > 0 || credits.actors.length > 0) && (
            <div className={s.card}>
              <div className={s.cardLabel}>{t('share.castAndCrew')}</div>
              <div className={ps.creditsList}>
                {credits.crew.map(c => (
                  <span key={`crew-${c.role}-${c.name}`} className={ps.creditChip}>
                    {c.name}
                    <span className={ps.creditRole}>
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
                  <span key={`act-${a}`} className={ps.creditChip}>{a}</span>
                ))}
              </div>
            </div>
          )}
        </div>
      </div>
    </div>
  )
}
