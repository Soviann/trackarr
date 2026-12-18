import { useMemo, useState, useRef, useEffect } from 'preact/hooks'
import clsx from 'clsx'
import { apiFetch } from '../api'
import { useApi } from '../hooks/useApi'
import { useUndo } from '../context/UndoContext'
import { useTitleStore } from '../store'
import type {
  DeleteWatchEventResponse,
  EpisodeHistory,
  RestoreWatchEventRequest,
  Title,
  WatchEventEntry,
  WatchEventSource,
} from '../types'
import { formatDate, formatDateTime } from '../utils'
import { groupIntoRanges, formatRangeLabel, type EpisodeRangeGroup } from '../utils/episodeRanges'
import { useTranslation, type TranslationKey } from '../i18n'
import { ErrorBanner } from './ErrorBanner'
import s from './TitleHistory.module.css'

export interface TitleHistoryProps {
  titleId: number
  onClose: () => void
  onMutate?: (updatedTitle?: Title) => void
  canRewatch?: boolean
  onOpenRewatch?: () => void
}

interface SeasonGroup {
  seasonNumber: number | null
  ranges: EpisodeRangeGroup<EpisodeHistory>[]
  mostRecent: string
}

const SOURCE_LABEL_KEYS: Record<WatchEventSource, TranslationKey> = {
  plex: 'history.sourcePlex',
  jellyfin: 'history.sourceJellyfin',
  emby: 'history.sourceEmby',
  simkl: 'history.sourceSimkl',
  manual: 'history.sourceManual',
  backfill: 'history.sourceBackfill',
}

function getSourceLabel(
  source: WatchEventSource,
  t: (key: TranslationKey, params?: Record<string, string | number>) => string
): string {
  const key = Object.prototype.hasOwnProperty.call(SOURCE_LABEL_KEYS, source)
    ? SOURCE_LABEL_KEYS[source]
    : undefined
  return key ? t(key) : source
}

function buildSeasonGroups(episodes: EpisodeHistory[]): SeasonGroup[] {
  const bySeason = new Map<number | null, EpisodeHistory[]>()
  for (const ep of episodes) {
    const key = ep.season_number ?? null
    const list = bySeason.get(key) ?? []
    list.push(ep)
    bySeason.set(key, list)
  }

  const groups: SeasonGroup[] = []
  for (const [seasonNumber, eps] of bySeason) {
    eps.sort((a, b) => (a.episode_number ?? 0) - (b.episode_number ?? 0))
    const ranges = groupIntoRanges(eps)
    const mostRecent = eps.reduce(
      (max, e) => (e.last_watched_at > max ? e.last_watched_at : max),
      eps[0].last_watched_at
    )
    groups.push({ seasonNumber, ranges, mostRecent })
  }

  groups.sort((a, b) => b.mostRecent.localeCompare(a.mostRecent))
  return groups
}

function getRangeRewatchLabel(items: EpisodeHistory[]): string | null {
  if (items.length === 0) return null
  let min = items[0].watch_count
  let max = items[0].watch_count
  for (let i = 1; i < items.length; i++) {
    const count = items[i].watch_count
    if (count < min) min = count
    if (count > max) max = count
  }
  if (max <= 1) return null
  if (min === max) return `×${max}`
  return `×${min}–${max}`
}

function toDateInputValue(raw: string): string {
  const trimmed = raw.trim()
  if (/^\d{4}-\d{2}-\d{2}$/.test(trimmed)) return trimmed
  const d = new Date(trimmed)
  if (!Number.isNaN(d.getTime())) {
    const y = d.getFullYear()
    const m = String(d.getMonth() + 1).padStart(2, '0')
    const day = String(d.getDate()).padStart(2, '0')
    return `${y}-${m}-${day}`
  }
  const match = /^(\d{4}-\d{2}-\d{2})/.exec(trimmed)
  return match ? match[1] : ''
}

function formatEpisodeSubLabel(ep: EpisodeHistory): string {
  const base =
    ep.season_number != null && ep.episode_number != null
      ? `S${ep.season_number} E${ep.episode_number}`
      : ''
  if (base && ep.episode_name) return `${base} — ${ep.episode_name}`
  return base || ep.episode_name || ''
}

function formatEventTargetLabel(ep: EpisodeHistory, movieLabel: string): string {
  if (ep.season_number != null && ep.episode_number != null) {
    return `S${ep.season_number} E${ep.episode_number}`
  }
  return movieLabel
}

export function TitleHistory({ titleId, onClose, onMutate, canRewatch, onOpenRewatch }: TitleHistoryProps) {
  const { t, locale } = useTranslation()
  const { data, loading, error, mutate } = useApi<EpisodeHistory[]>(`/titles/${titleId}/history`)
  const { showUndo } = useUndo()
  const invalidate = useTitleStore((st) => st.invalidate)

  const [expandedKeys, setExpandedKeys] = useState<Record<string, boolean>>({})
  const [editingEventId, setEditingEventId] = useState<number | null>(null)
  const [editDateValue, setEditDateValue] = useState('')
  const [savingEventId, setSavingEventId] = useState<number | null>(null)
  const [deletingEventId, setDeletingEventId] = useState<number | null>(null)
  const [actionError, setActionError] = useState<string | null>(null)

  const isMountedRef = useRef(true)
  useEffect(() => {
    isMountedRef.current = true
    return () => {
      isMountedRef.current = false
    }
  }, [])

  useEffect(() => {
    setExpandedKeys({})
    setEditingEventId(null)
    setEditDateValue('')
    setActionError(null)
  }, [titleId])

  const seasonGroups = useMemo(() => (data ? buildSeasonGroups(data) : []), [data])

  const toggleRange = (rangeKey: string) => {
    setExpandedKeys((prev) => ({ ...prev, [rangeKey]: !prev[rangeKey] }))
  }

  const startEdit = (ev: WatchEventEntry) => {
    setActionError(null)
    setEditingEventId(ev.id)
    setEditDateValue(toDateInputValue(ev.created_at))
  }

  const cancelEdit = () => {
    setEditingEventId(null)
    setEditDateValue('')
  }

  const handleSaveDate = async (eventId: number) => {
    const trimmed = editDateValue.trim()
    if (!/^\d{4}-\d{2}-\d{2}$/.test(trimmed)) {
      setActionError(t('history.invalidDate'))
      return
    }
    setActionError(null)
    setSavingEventId(eventId)
    try {
      const updatedTitle = await apiFetch<Title>(`/titles/${titleId}/history/${eventId}`, {
        method: 'PATCH',
        body: JSON.stringify({ created_at: trimmed }),
      })
      if (isMountedRef.current) {
        setEditingEventId(null)
        setEditDateValue('')
        mutate()
      }
      onMutate?.(updatedTitle)
      void invalidate()
    } catch (err) {
      if (isMountedRef.current) {
        setActionError(err instanceof Error ? err.message : t('history.updateFailed'))
      }
    } finally {
      if (isMountedRef.current) {
        setSavingEventId(null)
      }
    }
  }

  const handleDeleteEvent = async (ep: EpisodeHistory, ev: WatchEventEntry) => {
    setActionError(null)
    setDeletingEventId(ev.id)
    try {
      const res = await apiFetch<DeleteWatchEventResponse>(
        `/titles/${titleId}/history/${ev.id}`,
        { method: 'DELETE' }
      )
      if (isMountedRef.current) {
        if (editingEventId === ev.id) {
          setEditingEventId(null)
          setEditDateValue('')
        }
        mutate()
      }
      onMutate?.(res.title)
      void invalidate()

      const eventLabel = formatEventTargetLabel(ep, t('common.movie'))
      showUndo({
        message: t('undo.watchEventDeleted', { label: eventLabel }),
        onUndo: async () => {
          try {
            const payload: RestoreWatchEventRequest = {
              episode_id: res.deleted_event.episode_id,
              source: res.deleted_event.source,
              created_at: res.deleted_event.created_at,
              raw_payload: res.deleted_event.raw_payload,
              previous_status: res.previous_status,
            }
            const restoredTitle = await apiFetch<Title>(`/titles/${titleId}/history/restore`, {
              method: 'POST',
              body: JSON.stringify(payload),
            })
            if (isMountedRef.current) {
              mutate()
            }
            onMutate?.(restoredTitle)
            void invalidate()
          } catch (err) {
            if (isMountedRef.current) {
              setActionError(err instanceof Error ? err.message : t('history.restoreFailed'))
            }
            throw err
          }
        },
      })
    } catch (err) {
      if (isMountedRef.current) {
        setActionError(err instanceof Error ? err.message : t('history.deleteFailed'))
      }
    } finally {
      if (isMountedRef.current) {
        setDeletingEventId(null)
      }
    }
  }

  const renderEventRow = (ep: EpisodeHistory, ev: WatchEventEntry) => {
    const isEditing = editingEventId === ev.id
    const isSaving = savingEventId === ev.id
    const isDeleting = deletingEventId === ev.id
    const isBusy = isSaving || isDeleting
    const formattedTimestamp = formatDateTime(ev.created_at, locale) || ev.created_at

    return (
      <div key={ev.id} className={s.eventRow}>
        <div className={s.eventMain}>
          <span
            className={clsx(
              s.sourceBadge,
              ev.source === 'manual' && s.sourceManual
            )}
          >
            {getSourceLabel(ev.source, t)}
          </span>
          {!isEditing && (
            <span className={s.eventTimestamp}>{formattedTimestamp}</span>
          )}
          {!isEditing && (
            <div className={s.eventActions}>
              <button
                type="button"
                className={s.iconBtn}
                onClick={() => startEdit(ev)}
                aria-label={t('history.editDate')}
                title={t('history.editDate')}
                disabled={isBusy}
              >
                <svg
                  width="14"
                  height="14"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="2"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                  aria-hidden="true"
                >
                  <path d="M11 4H4a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7" />
                  <path d="M18.5 2.5a2.121 2.121 0 0 1 3 3L12 15l-4 1 1-4 9.5-9.5z" />
                </svg>
              </button>
              <button
                type="button"
                className={clsx(s.iconBtn, s.deleteBtn)}
                onClick={() => {
                  void handleDeleteEvent(ep, ev)
                }}
                aria-label={t('history.deleteEvent')}
                title={t('history.deleteEvent')}
                disabled={isBusy}
              >
                <svg
                  width="14"
                  height="14"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="2"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                  aria-hidden="true"
                >
                  <polyline points="3 6 5 6 21 6" />
                  <path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" />
                </svg>
              </button>
            </div>
          )}
        </div>

        {isEditing && (
          <form
            className={s.editRow}
            onSubmit={(e) => {
              e.preventDefault()
              void handleSaveDate(ev.id)
            }}
          >
            <input
              type="date"
              className={s.dateInput}
              value={editDateValue}
              aria-label={t('history.dateInputLabel')}
              disabled={isSaving}
              onInput={(e) => setEditDateValue((e.target as HTMLInputElement).value)}
              onChange={(e) => setEditDateValue((e.target as HTMLInputElement).value)}
            />
            <div className={s.editActions}>
              <button type="submit" className={s.saveBtn} disabled={isSaving}>
                {isSaving ? t('common.saving') : t('common.save')}
              </button>
              <button
                type="button"
                className={s.cancelBtn}
                disabled={isSaving}
                onClick={cancelEdit}
              >
                {t('common.cancel')}
              </button>
            </div>
          </form>
        )}
      </div>
    )
  }

  return (
    <div className={s.container}>
      <div className={s.header}>
        <span className={s.title}>
          <svg
            width="18"
            height="18"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            strokeWidth="2"
            strokeLinecap="round"
            strokeLinejoin="round"
            className={s.clockIcon}
            aria-hidden="true"
          >
            <circle cx="12" cy="12" r="10" />
            <polyline points="12 6 12 12 16 14" />
          </svg>
          {t('details.watchHistory')}
        </span>
        <div className={s.headerActions}>
          {canRewatch && onOpenRewatch && (
            <button
              type="button"
              className={s.rewatchBtn}
              onClick={onOpenRewatch}
            >
              {t('details.rewatchAction')}
            </button>
          )}
          <button
            type="button"
            className={s.closeBtn}
            onClick={onClose}
            aria-label={t('common.close')}
          >
            ✕
          </button>
        </div>
      </div>

      <div className={s.content}>
        {error && <ErrorBanner message={error} onRetry={mutate} />}
        {actionError && (
          <ErrorBanner message={actionError} onDismiss={() => setActionError(null)} />
        )}
        {loading && <div className={s.loading}>{t('common.loading')}</div>}

        {seasonGroups.map((sg) => (
          <div key={sg.seasonNumber ?? 'movie'}>
            {sg.seasonNumber != null && (
              <div className={s.seasonDivider}>
                {t('details.seasonLabel', { season: sg.seasonNumber })}
              </div>
            )}
            {sg.ranges.map((range) => {
              const rangeKey = `${sg.seasonNumber ?? 'movie'}-${range.startEp ?? 'null'}-${range.endEp ?? 'null'}-${range.items[0]?.episode_id ?? 'movie'}`
              const isExpanded = Boolean(expandedKeys[rangeKey])
              const label = formatRangeLabel(range, t('common.movie'))
              const isSingle = range.items.length === 1
              const displayLabel =
                isSingle && range.episodeName ? `${label} — ${range.episodeName}` : label
              const maxDate = range.items.reduce(
                (max, e) => (e.last_watched_at > max ? e.last_watched_at : max),
                range.items[0].last_watched_at
              )
              const totalEvents = range.items.reduce(
                (sum, ep) => sum + (ep.events?.length ?? 0),
                0
              )
              const rewatchLabel = getRangeRewatchLabel(range.items)
              const formattedMaxDate = formatDate(maxDate, locale) || maxDate

              return (
                <div key={rangeKey} className={s.rangeGroup}>
                  <button
                    type="button"
                    className={s.rowTrigger}
                    aria-expanded={isExpanded}
                    onClick={() => toggleRange(rangeKey)}
                  >
                    <div className={s.info}>
                      <span className={s.epLabel}>{displayLabel}</span>
                      <span className={s.date}>
                        {formattedMaxDate}
                        {totalEvents > 1 && ` · ${t('history.eventCount', { count: totalEvents })}`}
                      </span>
                    </div>
                    {rewatchLabel && (
                      <span className={s.rewatchBadge}>{rewatchLabel}</span>
                    )}
                    <svg
                      width="16"
                      height="16"
                      viewBox="0 0 24 24"
                      fill="none"
                      stroke="currentColor"
                      strokeWidth="2"
                      strokeLinecap="round"
                      strokeLinejoin="round"
                      className={clsx(s.chevron, isExpanded && s.chevronExpanded)}
                      aria-hidden="true"
                    >
                      <polyline points="6 9 12 15 18 9" />
                    </svg>
                  </button>

                  {isExpanded && (
                    <div className={s.eventsPanel}>
                      {isSingle
                        ? (range.items[0].events ?? []).map((ev) =>
                            renderEventRow(range.items[0], ev)
                          )
                        : range.items.map((ep) => (
                            <div
                              key={ep.episode_id ?? `${ep.season_number}-${ep.episode_number}`}
                              className={s.episodeBlock}
                            >
                              <div className={s.episodeSubHeader}>
                                <span className={s.episodeSubTitle}>
                                  {formatEpisodeSubLabel(ep)}
                                </span>
                                {ep.watch_count > 1 && (
                                  <span className={s.rewatchBadge}>×{ep.watch_count}</span>
                                )}
                              </div>
                              {(ep.events ?? []).map((ev) => renderEventRow(ep, ev))}
                            </div>
                          ))}
                    </div>
                  )}
                </div>
              )
            })}
          </div>
        ))}

        {!loading && !error && data?.length === 0 && (
          <div className={s.loading}>{t('details.noWatchesRecorded')}</div>
        )}
      </div>
    </div>
  )
}
