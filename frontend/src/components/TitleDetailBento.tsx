import { useMemo } from 'preact/hooks'
import clsx from 'clsx'
import type { Season, Title, TitleRelation } from '../types'
import { SeasonAniListStrip } from './SeasonAniListStrip'
import { EpisodeRow } from './EpisodeRow'
import { SeasonSideStories } from './SeasonSideStories'
import { useTranslation } from '../i18n'
import s from '../pages/TitleDetail.module.css'

export interface TitleDetailBentoProps {
  title: Title
  sortedSeasons: Season[]
  current: Season | undefined
  spoilerShield: boolean
  onSelectSeason: (seasonNumber: number) => void
  onSeasonToggleAll: (season: Season, targetWatched: boolean) => void
  onEpisodeToggle: (episodeId: number) => void
  onToggleSideStoryWatched: (rel: TitleRelation) => void
  onToggleSpoilerShield: () => void
  onRematchSeason: (seasonId: number) => void
}

function buildFallbackAnimeSeason(title: Title): Season {
  return {
    id: 0,
    title_id: title.id,
    season_number: 1,
    total_episodes: null,
    episode_count: 0,
    watched_count: 0,
    anilist_id: title.anilist_id != null ? String(title.anilist_id) : null,
    anilist_parts: [],
    episodes: [],
  }
}

export function TitleDetailBento({
  title,
  sortedSeasons,
  current,
  spoilerShield,
  onSelectSeason,
  onSeasonToggleAll,
  onEpisodeToggle,
  onToggleSideStoryWatched,
  onToggleSpoilerShield,
  onRematchSeason,
}: TitleDetailBentoProps) {
  const { t } = useTranslation()

  const activeSeasonSideStories = useMemo(() => {
    if (!current || !title.relations) return []
    return title.relations.filter(
      (r) =>
        (r.season_id != null && r.season_id === current.id) ||
        (r.season_number != null && r.season_number === current.season_number)
    )
  }, [current?.id, current?.season_number, title.relations])

  const isAllSeasonWatched = useMemo(() => {
    if (!current || !current.episodes || current.episodes.length === 0) return false
    return current.episodes.every((e) => e.watched)
  }, [current])

  if (title.type === 'movie') return null

  const currentEps = current?.episodes ?? []
  const watched = currentEps.filter((e) => e.watched).length
  const total = current?.total_episodes ?? currentEps.length
  const pct = total > 0 ? (watched / total) * 100 : 0

  return (
    <>
      {/* Seasons & Episodes Hub: Studio Bento */}
      {sortedSeasons.length > 0 && (
        <div className={s.bentoStudio}>
          {/* Left Bento Rail: Seasons & Progress */}
          <div className={s.bentoSeasonsCol}>
            <div className={s.bentoSeasonsHeader}>
              <span className={s.bentoSectionTitle}>{t('details.bentoSeasonHeader')}</span>
            </div>

            {/* Season tabs / rail items */}
            <div className={s.bentoSeasonsList}>
              {sortedSeasons.map((ss) => {
                const eps = ss.episodes ?? []
                const sWatched = eps.filter((e) => e.watched).length
                const sTotal = ss.total_episodes ?? eps.length
                const isAllW = sTotal > 0 && sWatched >= sTotal
                const isActive = ss.id === current?.id
                return (
                  <button
                    key={ss.id}
                    type="button"
                    className={clsx(s.bentoSeasonItem, isActive && s.bentoSeasonItemActive)}
                    onClick={() => onSelectSeason(ss.season_number)}
                    aria-label={t('details.seasonProgress', { season: ss.season_number, watched: sWatched, total: sTotal })}
                  >
                    <div className={s.bentoSeasonItemInfo}>
                      <span className={s.bentoSeasonNum}>S{ss.season_number}</span>
                      <span className={s.bentoSeasonCount}>{sWatched}/{sTotal}</span>
                    </div>
                    {isAllW && (
                      <svg width="12" height="12" viewBox="0 0 24 24" fill="var(--accent)" stroke="none">
                        <path d="M12 2C6.48 2 2 6.48 2 12s4.48 10 10 10 10-4.48 10-10S17.52 2 12 2zm-2 15l-5-5 1.41-1.41L10 14.17l7.59-7.59L19 8l-9 9z" />
                      </svg>
                    )}
                  </button>
                )
              })}
            </div>

            {/* Active season progress & bulk watch toggle */}
            {current && (
              <div className={s.bentoActiveSeasonMeta}>
                <div className={s.progressTrack}>
                  <div className={s.progressBar} style={{ width: `${pct}%` }} />
                </div>
                <div className={s.progressHeaderRow}>
                  <div className={s.progressLabel}>
                    {t('details.seasonProgress', { season: current.season_number, watched, total })}
                  </div>
                  <button
                    type="button"
                    className={clsx(s.seasonBatchToggle, isAllSeasonWatched && s.seasonBatchToggleWatched)}
                    onClick={() => onSeasonToggleAll(current, !isAllSeasonWatched)}
                    title={isAllSeasonWatched ? t('details.markSeasonUnwatched') : t('details.markSeasonWatched')}
                    aria-label={isAllSeasonWatched ? t('details.markSeasonUnwatched') : t('details.markSeasonWatched')}
                  >
                    <span className={s.seasonBatchLabel}>
                      {isAllSeasonWatched ? t('details.markSeasonUnwatched') : t('details.markSeasonWatched')}
                    </span>
                    <span className={s.seasonBatchBox}>
                      {isAllSeasonWatched ? (
                        <svg width="14" height="14" viewBox="0 0 24 24" fill="var(--accent)" stroke="none">
                          <path d="M20 6L9 17l-5-5 1.41-1.41L9 14.17 18.59 4.58z" />
                        </svg>
                      ) : (
                        <div className={s.seasonBatchEmpty} />
                      )}
                    </span>
                  </button>
                </div>
              </div>
            )}
          </div>

          {/* Right Bento Pane: Episode listing */}
          <div className={s.bentoEpisodesCol}>
            <div className={s.bentoEpisodesHeader}>
              <span className={s.bentoSectionTitle}>
                {t('details.bentoEpisodesHeader')} {current ? `— S${current.season_number}` : ''}
              </span>
              <div className={s.bentoEpisodesHeaderRight}>
                <button
                  type="button"
                  className={s.rewatchBtn}
                  title={spoilerShield ? t('details.spoilerShieldOn') : t('details.spoilerShieldOff')}
                  aria-pressed={spoilerShield}
                  onClick={onToggleSpoilerShield}
                >
                  {spoilerShield ? '🙈' : '👁️'}
                </button>
                <span className={s.bentoShortcutsBadge} title={t('details.bentoShortcutsHint')}>
                  {t('details.bentoShortcutsHint')}
                </span>
                <span className={s.bentoEpisodeCountPill}>
                  {watched} / {total}
                </span>
              </div>
            </div>

            {/* AniList strip for the active season or unmapped anime series */}
            {title.is_anime && (
              <SeasonAniListStrip
                season={current ?? buildFallbackAnimeSeason(title)}
                onEdit={() => onRematchSeason(current?.id ?? 0)}
              />
            )}

            {/* Scrollable episode list */}
            {current && ((current.episodes ?? []).length > 0 || activeSeasonSideStories.length > 0) && (
              <div className={s.bentoEpisodeScroll}>
                {[...(current.episodes ?? [])]
                  .sort((a, b) => a.episode - b.episode)
                  .map((ep) => (
                    <EpisodeRow key={ep.id} episode={ep} onToggle={onEpisodeToggle} spoilerShield={spoilerShield} />
                  ))}

                {/* Side stories for the active season */}
                {activeSeasonSideStories.length > 0 && (
                  <SeasonSideStories
                    seasonNumber={current.season_number}
                    sideStories={activeSeasonSideStories}
                    onToggleWatched={onToggleSideStoryWatched}
                  />
                )}
              </div>
            )}
          </div>
        </div>
      )}

      {/* AniList strip for anime series without seasons */}
      {sortedSeasons.length === 0 && title.is_anime && (
        <SeasonAniListStrip
          season={buildFallbackAnimeSeason(title)}
          onEdit={() => onRematchSeason(0)}
        />
      )}

      {/* Empty state for series without seasons/episodes */}
      {(sortedSeasons.length === 0 ||
        ((current?.episodes ?? []).length === 0 && activeSeasonSideStories.length === 0)) && (
        <div className={s.emptyEpisodes}>
          <span>{t('details.noEpisodesYet')}</span>
        </div>
      )}
    </>
  )
}
