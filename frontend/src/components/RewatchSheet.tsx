import { useEffect, useMemo, useRef, useState } from 'preact/hooks'
import clsx from 'clsx'
import { apiFetch } from '../api'
import { useTranslation, type TranslationKey } from '../i18n'
import { useTitleStore } from '../store'
import type { RewatchRequest, RewatchScope, Season, Title } from '../types'
import { getName } from '../utils'
import { BottomSheet } from './BottomSheet'
import { ErrorBanner } from './ErrorBanner'
import s from './RewatchSheet.module.css'

export interface RewatchSheetProps {
  open: boolean
  onClose: () => void
  title: Title
  onSuccess?: (updatedTitle: Title) => void
}

type SeriesRewatchScope = Exclude<RewatchScope, 'movie'>

const SCOPE_OPTIONS: { value: SeriesRewatchScope; labelKey: TranslationKey }[] = [
  { value: 'series', labelKey: 'rewatch.scopeSeries' },
  { value: 'season', labelKey: 'rewatch.scopeSeason' },
  { value: 'episode', labelKey: 'rewatch.scopeEpisode' },
]

function getTodayDateString(): string {
  const now = new Date()
  const y = now.getFullYear()
  const m = String(now.getMonth() + 1).padStart(2, '0')
  const d = String(now.getDate()).padStart(2, '0')
  return `${y}-${m}-${d}`
}

function pickDefaultSeasonId(seasons: Season[]): number | null {
  if (seasons.length === 0) return null
  const regular = seasons.find((ss) => ss.season_number > 0)
  return (regular ?? seasons[0]).id
}

export function RewatchSheet({ open, onClose, title, onSuccess }: RewatchSheetProps) {
  const { t } = useTranslation()
  const invalidate = useTitleStore((st) => st.invalidate)
  const isMovie = title.type === 'movie'

  const seasonsWithEpisodes = useMemo(
    () =>
      [...(title.seasons ?? [])]
        .filter((ss) => (ss.episodes ?? []).length > 0)
        .sort((a, b) => a.season_number - b.season_number),
    [title.seasons]
  )

  const [scope, setScope] = useState<SeriesRewatchScope>('series')
  const [selectedSeasonId, setSelectedSeasonId] = useState<number | null>(() =>
    pickDefaultSeasonId(seasonsWithEpisodes)
  )
  const [selectedEpisodeId, setSelectedEpisodeId] = useState<number | null>(null)
  const [watchedAt, setWatchedAt] = useState<string>(() => getTodayDateString())
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const isMountedRef = useRef(true)
  useEffect(() => {
    isMountedRef.current = true
    return () => {
      isMountedRef.current = false
    }
  }, [])

  const seasonsRef = useRef(seasonsWithEpisodes)
  seasonsRef.current = seasonsWithEpisodes
  const scopeBtnRefs = useRef<(HTMLButtonElement | null)[]>([])

  const handleScopeKeyDown = (e: KeyboardEvent, idx: number) => {
    if (saving) return
    let nextIdx: number | null = null
    if (e.key === 'ArrowRight' || e.key === 'ArrowDown') {
      nextIdx = (idx + 1) % SCOPE_OPTIONS.length
    } else if (e.key === 'ArrowLeft' || e.key === 'ArrowUp') {
      nextIdx = (idx - 1 + SCOPE_OPTIONS.length) % SCOPE_OPTIONS.length
    } else if (e.key === 'Home') {
      nextIdx = 0
    } else if (e.key === 'End') {
      nextIdx = SCOPE_OPTIONS.length - 1
    }
    if (nextIdx === null) return
    e.preventDefault()
    setError(null)
    setScope(SCOPE_OPTIONS[nextIdx].value)
    scopeBtnRefs.current[nextIdx]?.focus()
  }

  useEffect(() => {
    if (!open) return
    const availableSeasons = seasonsRef.current
    const defaultSeasonId = pickDefaultSeasonId(availableSeasons)
    const defaultSeason = availableSeasons.find((ss) => ss.id === defaultSeasonId)
    const firstEp = [...(defaultSeason?.episodes ?? [])].sort((a, b) => a.episode - b.episode)[0]

    setScope('series')
    setSelectedSeasonId(defaultSeasonId)
    setSelectedEpisodeId(firstEp ? firstEp.id : null)
    setWatchedAt(getTodayDateString())
    setError(null)
    setSaving(false)
  }, [open, title.id])

  const episodesInSelectedSeason = useMemo(() => {
    const season = seasonsWithEpisodes.find((ss) => ss.id === selectedSeasonId)
    if (!season) return []
    return [...(season.episodes ?? [])].sort((a, b) => a.episode - b.episode)
  }, [seasonsWithEpisodes, selectedSeasonId])

  const hasMissingSeriesTarget =
    !isMovie &&
    (seasonsWithEpisodes.length === 0 ||
      (scope === 'season' && selectedSeasonId == null) ||
      (scope === 'episode' && (selectedSeasonId == null || selectedEpisodeId == null)))

  const handleSeasonChange = (nextSeasonId: number) => {
    setSelectedSeasonId(nextSeasonId)
    const nextSeason = seasonsWithEpisodes.find((ss) => ss.id === nextSeasonId)
    const firstEp = [...(nextSeason?.episodes ?? [])].sort((a, b) => a.episode - b.episode)[0]
    setSelectedEpisodeId(firstEp ? firstEp.id : null)
  }

  const handleSubmit = async () => {
    if (saving) return

    const trimmedDate = watchedAt.trim()
    if (!/^\d{4}-\d{2}-\d{2}$/.test(trimmedDate)) {
      setError(t('rewatch.invalidDate'))
      return
    }

    if (hasMissingSeriesTarget) {
      setError(t('rewatch.noEligibleEpisodes'))
      return
    }

    const payload: RewatchRequest = isMovie
      ? { scope: 'movie', watched_at: trimmedDate }
      : scope === 'series'
      ? { scope: 'series', watched_at: trimmedDate }
      : scope === 'season'
      ? { scope: 'season', season_id: selectedSeasonId ?? undefined, watched_at: trimmedDate }
      : { scope: 'episode', episode_id: selectedEpisodeId ?? undefined, watched_at: trimmedDate }

    setError(null)
    setSaving(true)

    try {
      const updated = await apiFetch<Title>(`/titles/${title.id}/rewatch`, {
        method: 'POST',
        body: JSON.stringify(payload),
      })
      onSuccess?.(updated)
      void invalidate()
      onClose()
    } catch (err) {
      if (isMountedRef.current) {
        setError(err instanceof Error && err.message ? err.message : t('rewatch.submitFailed'))
      }
    } finally {
      if (isMountedRef.current) {
        setSaving(false)
      }
    }
  }

  const titleName = getName(title)

  return (
    <BottomSheet
      open={open}
      onClose={() => {
        if (!saving) onClose()
      }}
      ariaLabel={t('rewatch.title')}
    >
      <div className={s.sheet}>
        <div className={s.header}>
          <h2 className={s.heading}>{t('rewatch.title')}</h2>
          <div className={s.subtitle}>{titleName}</div>
        </div>

        {error && <ErrorBanner message={error} onDismiss={() => setError(null)} />}

        <form
          className={s.form}
          onSubmit={(e) => {
            e.preventDefault()
            void handleSubmit()
          }}
        >
          {!isMovie && (
            <>
              <div className={s.section}>
                <span className={s.sectionLabel} id="rewatch-scope-label">
                  {t('rewatch.scopeLabel')}
                </span>
                <div
                  className={s.scopeOptions}
                  role="radiogroup"
                  aria-labelledby="rewatch-scope-label"
                >
                  {SCOPE_OPTIONS.map((opt, idx) => {
                    const active = scope === opt.value
                    return (
                      <button
                        key={opt.value}
                        ref={(el) => {
                          scopeBtnRefs.current[idx] = el
                        }}
                        type="button"
                        role="radio"
                        aria-checked={active}
                        className={clsx(s.scopeBtn, active && s.scopeBtnActive)}
                        disabled={saving}
                        onKeyDown={(e) => handleScopeKeyDown(e, idx)}
                        onClick={() => {
                          setError(null)
                          setScope(opt.value)
                        }}
                      >
                        {t(opt.labelKey)}
                      </button>
                    )
                  })}
                </div>
              </div>

              {seasonsWithEpisodes.length === 0 ? (
                <div className={s.emptyNotice}>{t('rewatch.noEligibleEpisodes')}</div>
              ) : (
                <>
                  {(scope === 'season' || scope === 'episode') && (
                    <div className={s.section}>
                      <label htmlFor="rewatch-season-select" className={s.sectionLabel}>
                        {t('rewatch.seasonLabel')}
                      </label>
                      <select
                        id="rewatch-season-select"
                        className={s.select}
                        value={selectedSeasonId ?? ''}
                        disabled={saving}
                        onChange={(e) => handleSeasonChange(Number((e.target as HTMLSelectElement).value))}
                      >
                        {seasonsWithEpisodes.map((ss) => (
                          <option key={ss.id} value={ss.id}>
                            {t('details.seasonLabel', { season: ss.season_number })}
                          </option>
                        ))}
                      </select>
                    </div>
                  )}

                  {scope === 'episode' && (
                    <div className={s.section}>
                      <label htmlFor="rewatch-episode-select" className={s.sectionLabel}>
                        {t('rewatch.episodeLabel')}
                      </label>
                      <select
                        id="rewatch-episode-select"
                        className={s.select}
                        value={selectedEpisodeId ?? ''}
                        disabled={saving || episodesInSelectedSeason.length === 0}
                        onChange={(e) =>
                          setSelectedEpisodeId(Number((e.target as HTMLSelectElement).value))
                        }
                      >
                        {episodesInSelectedSeason.map((ep) => (
                          <option key={ep.id} value={ep.id}>
                            {ep.name
                              ? t('rewatch.episodeOption', { episode: ep.episode, name: ep.name })
                              : t('rewatch.episodeOptionUntitled', { episode: ep.episode })}
                          </option>
                        ))}
                      </select>
                    </div>
                  )}
                </>
              )}
            </>
          )}

          <div className={s.section}>
            <label htmlFor="rewatch-date-input" className={s.sectionLabel}>
              {t('rewatch.dateLabel')}
            </label>
            <input
              id="rewatch-date-input"
              type="date"
              className={s.dateInput}
              value={watchedAt}
              disabled={saving}
              onInput={(e) => setWatchedAt((e.target as HTMLInputElement).value)}
              onChange={(e) => setWatchedAt((e.target as HTMLInputElement).value)}
            />
          </div>

          <div className={s.actions}>
            <button
              type="button"
              className={s.cancelBtn}
              disabled={saving}
              onClick={onClose}
            >
              {t('common.cancel')}
            </button>
            <button
              type="submit"
              className={s.submitBtn}
              disabled={saving || hasMissingSeriesTarget}
            >
              {saving ? t('rewatch.submitting') : t('rewatch.submit')}
            </button>
          </div>
        </form>
      </div>
    </BottomSheet>
  )
}
