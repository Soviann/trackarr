import clsx from 'clsx'
import type { Title } from '../types'
import { getTypeLabel } from '../utils'
import { CoverImage } from './CoverImage'
import { StatusBadge } from './StatusBadge'
import { useTranslation } from '../i18n'
import s from '../pages/TitleDetail.module.css'

function formatSeriesStatus(st: string | null): string {
  if (!st) return ''
  return st.charAt(0).toUpperCase() + st.slice(1).replace('_', ' ')
}

function formatRuntime(minutes: number): string {
  const h = Math.floor(minutes / 60)
  const m = minutes % 60
  return h > 0 ? `${h}h ${m.toString().padStart(2, '0')}m` : `${m}m`
}

export interface TitleDetailTopBarProps {
  hasActiveShare: boolean
  shareLoading: boolean
  onShareClick: () => void
  onBack?: () => void
}

export function TitleDetailTopBar({
  hasActiveShare,
  shareLoading,
  onShareClick,
  onBack,
}: TitleDetailTopBarProps) {
  const { t } = useTranslation()

  return (
    <div className={s.hero}>
      <button
        onClick={() => (onBack ? onBack() : history.back())}
        aria-label={t('common.back')}
        className={s.backBtn}
      >
        <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <line x1="19" y1="12" x2="5" y2="12" />
          <polyline points="12 19 5 12 12 5" />
        </svg>
      </button>
      <button
        type="button"
        onClick={onShareClick}
        disabled={shareLoading}
        aria-label={hasActiveShare ? t('share.shareActive') : t('share.share')}
        className={clsx(s.shareHeaderBtn, hasActiveShare && s.shareHeaderBtnActive)}
      >
        <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <circle cx="18" cy="5" r="3" />
          <circle cx="6" cy="12" r="3" />
          <circle cx="18" cy="19" r="3" />
          <line x1="8.59" y1="13.51" x2="15.42" y2="17.49" />
          <line x1="15.41" y1="6.51" x2="8.59" y2="10.49" />
        </svg>
        {hasActiveShare && <span className={s.shareActiveDot} aria-hidden="true" />}
      </button>
    </div>
  )
}

export interface TitleDetailHeroProps {
  title: Title
  name: string
  prowlarrConfigured: boolean
  onOpenRewatch: () => void
  onOpenTrailer: () => void
  onCheckProwlarr: () => void
}

export function TitleDetailHero({
  title,
  name,
  prowlarrConfigured,
  onOpenRewatch,
  onOpenTrailer,
  onCheckProwlarr,
}: TitleDetailHeroProps) {
  const { t, locale } = useTranslation()
  const typeLabel = getTypeLabel(title.type, locale)
  const genres = title.genres

  const metaParts = [typeLabel, String(title.year)]
  if (title.runtime) metaParts.push(formatRuntime(title.runtime))
  if (title.series_status) metaParts.push(formatSeriesStatus(title.series_status))

  return (
    <div className={s.identity}>
      {/* Tablet-only authentic 2:3 poster (640px - 1023px) */}
      <div className={s.tabletPosterWrap}>
        <CoverImage
          coverUrl={title.cover_url}
          type={title.type}
          is_anime={title.is_anime}
          className={s.tabletPoster}
          iconSize="36px"
        />
      </div>

      <div className={s.identityInfo}>
        <div className={s.identityTitle}>{name}</div>
        <div className={s.identityMeta}>{metaParts.join(' · ')}</div>
        {genres && genres.length > 0 && (
          <div className={s.genrePills}>
            {genres.map((g) => <span key={g} className={s.genrePill}>{g}</span>)}
          </div>
        )}
        <div className={s.statusRow}>
          <div className={s.statusBadgesGroup}>
            <StatusBadge status={title.status} caughtUp={title.caught_up} />
            {(title.watch_count ?? 0) > 1 && (
              <span
                className={s.watchCountBadge}
                aria-label={t('details.watchCountAria', { count: title.watch_count ?? 0 })}
              >
                ×{title.watch_count}
              </span>
            )}
          </div>
          {title.status === 'completed' && (
            <button
              type="button"
              className={s.rewatchBtn}
              onClick={onOpenRewatch}
            >
              {t('details.rewatchAction')}
            </button>
          )}
          {title.trailer_key && (
            <button
              type="button"
              className={s.rewatchBtn}
              onClick={onOpenTrailer}
            >
              ▶ {t('details.trailerBtn')}
            </button>
          )}
          {title.status === 'plan_to_watch' && !title.downloaded_at && prowlarrConfigured && (
            <button
              type="button"
              className={s.rewatchBtn}
              onClick={onCheckProwlarr}
            >
              🔍 {t('details.checkProwlarrBtn')}
            </button>
          )}
        </div>
      </div>
    </div>
  )
}
