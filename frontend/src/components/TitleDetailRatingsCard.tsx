import clsx from 'clsx'
import type { Title } from '../types'
import { useTranslation } from '../i18n'
import s from '../pages/TitleDetail.module.css'

const RATE_VALUES = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10] as const

export interface TitleDetailRatingsCardProps {
  title: Title
  autoOpenImdb: boolean
  onRate: (rating: number) => void
  onEditRating: () => void
}

export function TitleDetailRatingsCard({
  title,
  autoOpenImdb,
  onRate,
  onEditRating,
}: TitleDetailRatingsCardProps) {
  const { t } = useTranslation()

  const extRatings = (
    <div className={s.extRatings}>
      {title.tmdb_rating != null && (
        <div className={s.extItem}>
          <div className={`${s.extScore} ${s.tmdbColor}`}>{title.tmdb_rating.toFixed(1)}</div>
          <div className={s.extSource}>TMDB</div>
        </div>
      )}
      {title.anilist_rating != null && (
        <div className={s.extItem}>
          <div className={`${s.extScore} ${s.anilistColor}`}>{title.anilist_rating}%</div>
          <div className={s.extSource}>AniList</div>
        </div>
      )}
    </div>
  )

  return (
    <div className={clsx(s.card, s.ratingsCard)}>
      {title.my_rating != null && title.my_rating > 0 ? (
        /* State B: Already Rated (Clean display + Edit action) */
        <div className={s.ratingHeaderRow}>
          <div className={s.ratedScoreGroup}>
            <span className={s.statLabelTerminal}>{t('details.myRating')}</span>
            <span className={s.myRating}>{title.my_rating}</span>
            <span className={s.myRatingSuffix}>/10</span>
          </div>
          <div className={s.ratedActionsGroup}>
            {extRatings}
            <button
              type="button"
              className={s.btnEditRating}
              onClick={onEditRating}
            >
              {t('details.editRating')}
            </button>
          </div>
        </div>
      ) : (
        /* State A: Unrated (Direct 1-to-10 1-tap strip) */
        <div>
          <div className={s.ratingHeaderRow} style={{ marginBottom: '8px' }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
              <span className={s.statLabelTerminal}>{t('details.rateThisTitle')}</span>
              {autoOpenImdb && title.imdb_id ? (
                <span
                  className={`${s.extLinkBadge} ${s.extLinkImdb}`}
                  title={t('ratingPrompt.saveAndRate')}
                  data-testid="rate-strip-imdb-badge"
                >
                  IMDb ↗
                </span>
              ) : (
                <span className={s.noRating}>{t('details.notRated')}</span>
              )}
            </div>
            {extRatings}
          </div>
          <div className={s.rateStrip}>
            {RATE_VALUES.map((val) => (
              <button
                key={val}
                type="button"
                className={s.rateBtn}
                onClick={() => onRate(val)}
                aria-label={t('ratingPrompt.rateValueAria', { val })}
              >
                {val}
              </button>
            ))}
          </div>
        </div>
      )}
    </div>
  )
}
