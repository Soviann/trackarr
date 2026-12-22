import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks'
import type { AniListSearchResult, AniListSpanPreview, Title } from '../types'
import { apiFetch } from '../api'
import { getAniListSearchName, getName } from '../utils'
import { BottomSheet } from './BottomSheet'
import { ArrUnlinkDrawer } from './ArrUnlinkDrawer'
import { ErrorBanner } from './ErrorBanner'
import { useTranslation } from '../i18n'
import s from './RematchSheet.module.css'

interface RematchSheetProps {
  open: boolean
  onClose: () => void
  title: Title
  seasonID?: number
  onDone: () => void
}

interface TMDBResult {
  id: number
  title: string
  year: number
  poster_url: string | null
}

function extractAniListID(input: string): string {
  const trimmed = input.trim()
  const match = trimmed.match(/anilist\.co\/anime\/(\d+)/i)
  if (match) return match[1]
  return trimmed
}

export function RematchSheet({ open, onClose, title, seasonID, onDone }: RematchSheetProps) {
  const { t } = useTranslation()
  const season = seasonID != null ? (title.seasons ?? []).find((s) => s.id === seasonID) : undefined
  const [query, setQuery] = useState(getName(title))
  const [mediaType, setMediaType] = useState<'movie' | 'tv'>(title.type === 'movie' ? 'movie' : 'tv')
  const [results, setResults] = useState<TMDBResult[]>([])
  const [hasSearched, setHasSearched] = useState(false)
  const [searching, setSearching] = useState(false)
  const [saving, setSaving] = useState(false)
  const [showManual, setShowManual] = useState(false)
  const [manualTmdb, setManualTmdb] = useState('')
  const [manualImdb, setManualImdb] = useState('')
  const [manualAnilist, setManualAnilist] = useState('')
  const [manualTvdb, setManualTvdb] = useState('')
  const [autoFill, setAutoFill] = useState(false)
  const [seasonAniListID, setSeasonAniListID] = useState('')
  const [anilistQuery, setAnilistQuery] = useState(getAniListSearchName(title))
  const [anilistResults, setAnilistResults] = useState<AniListSearchResult[]>([])
  const [searchingAniList, setSearchingAniList] = useState(false)
  const [hasSearchedAniList, setHasSearchedAniList] = useState(false)
  const [showManualSeason, setShowManualSeason] = useState(false)
  const [showArrUnlink, setShowArrUnlink] = useState(false)
  const [pendingRematch, setPendingRematch] = useState<{ type: 'tmdb'; result: TMDBResult } | { type: 'manual' } | null>(null)
  const [pendingSpan, setPendingSpan] = useState<{ result: AniListSearchResult; preview: AniListSpanPreview } | null>(null)
  const [spanError, setSpanError] = useState('')
  const pendingSpanRef = useRef(pendingSpan)
  const seasonIDRef = useRef(seasonID)
  const onCloseRef = useRef(onClose)
  useLayoutEffect(() => {
    pendingSpanRef.current = pendingSpan
    seasonIDRef.current = seasonID
    onCloseRef.current = onClose
  })

  const isRadarr = title.type === 'movie'
  const appLabel = isRadarr ? 'Radarr' : 'Sonarr'
  const hasArrLink = Boolean((title.radarr_id != null && title.radarr_id > 0) || (title.sonarr_id != null && title.sonarr_id > 0))

  // For a series the on-screen AniList link is driven by a season, not
  // the title row — so the manual editor edits that season's mapping (prefer
  // S1, else the first season). Movies use the title row.
  const anilistSeason =
    title.type !== 'movie'
      ? ((title.seasons ?? []).find((sn) => sn.season_number === 1) ?? (title.seasons ?? [])[0])
      : undefined

  // Resynchronize season state whenever the season changes or sheet opens.
  useEffect(() => {
    setSeasonAniListID('')
    setPendingSpan(null)
    setSpanError('')
  }, [seasonID])

  // Prefill fields and perform initial search each time the sheet opens
  useEffect(() => {
    if (!open) {
      setPendingSpan(null)
      setSpanError('')
      return
    }
    if (seasonID != null) {
      const initialQuery = getAniListSearchName(title)
      setAnilistQuery(initialQuery)
      setSeasonAniListID('')
      setShowManualSeason(false)
      doAniListSearch(initialQuery)
      return
    }
    setManualTmdb(title.tmdb_id != null ? String(title.tmdb_id) : '')
    setManualImdb(title.imdb_id ?? '')
    setManualTvdb(title.tvdb_id != null ? String(title.tvdb_id) : '')
    const titleAniList = title.anilist_id != null ? String(title.anilist_id) : ''
    // For a series, prefer the season mapping but fall back to the title
    // row, so an existing (invisible) title-level ID surfaces and can migrate to
    // the season on save.
    setManualAnilist(anilistSeason ? (anilistSeason.anilist_id ?? titleAniList) : titleAniList)
    setAutoFill(false)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, title.id, seasonID])

  const doAniListSearch = async (q: string) => {
    if (!q.trim()) {
      setAnilistResults([])
      return
    }
    setSearchingAniList(true)
    setHasSearchedAniList(true)
    try {
      const data = await apiFetch<AniListSearchResult[]>(`/anilist/search?query=${encodeURIComponent(q.trim())}`)
      setAnilistResults(data)
    } catch {
      setAnilistResults([])
    } finally {
      setSearchingAniList(false)
    }
  }

  const handleSelectAniListResult = async (res: AniListSearchResult) => {
    if (seasonID == null) return
    setSaving(true)
    setSpanError('')
    try {
      const canPreviewSpan =
        seasonID > 0 &&
        season != null &&
        season.season_number > 0 &&
        season.total_episodes != null &&
        season.total_episodes > 0 &&
        res.episodes != null &&
        res.episodes > season.total_episodes &&
        (title.seasons ?? []).some(
          (sn) => sn.season_number > 0 && sn.season_number > season.season_number,
        )

      if (canPreviewSpan) {
        try {
          const preview = await apiFetch<AniListSpanPreview>(
            `/titles/${title.id}/seasons/${seasonID}/anilist/span-preview?anilist_id=${res.id}`,
          )
          if (preview?.should_span === true && preview.proposed_seasons.length >= 2) {
            setPendingSpan({ result: res, preview })
            return
          }
        } catch (err) {
          console.warn('Failed to preview AniList span, falling back to single season:', err)
        }
      }

      await apiFetch(`/titles/${title.id}/seasons/${seasonID}/anilist`, {
        method: 'POST',
        body: JSON.stringify({ anilist_id: String(res.id) }),
      })
      onDone()
      onClose()
    } catch (err) {
      console.error('Failed to link AniList anime:', err)
    } finally {
      setSaving(false)
    }
  }

  const handleCancelSpan = () => {
    setPendingSpan(null)
    setSpanError('')
  }

  const handleSheetClose = () => {
    if (seasonIDRef.current != null && pendingSpanRef.current != null) {
      handleCancelSpan()
      return
    }
    onCloseRef.current()
  }

  const handleConfirmSpan = async (linkAll: boolean) => {
    if (seasonID == null || pendingSpan == null) return
    setSaving(true)
    setSpanError('')
    try {
      const body: { anilist_id: string; season_ids?: number[] } = {
        anilist_id: String(pendingSpan.result.id),
      }
      if (linkAll) {
        body.season_ids = pendingSpan.preview.proposed_seasons.map((p) => p.id)
      }
      await apiFetch(`/titles/${title.id}/seasons/${seasonID}/anilist`, {
        method: 'POST',
        body: JSON.stringify(body),
      })
      setPendingSpan(null)
      setSpanError('')
      onDone()
      onClose()
    } catch (err) {
      const message = err instanceof Error && err.message ? err.message : t('rematch.spanLinkError')
      setSpanError(message)
    } finally {
      setSaving(false)
    }
  }

  const getSpanReasonMessage = (preview: AniListSpanPreview, first: number, last: number): string => {
    const cumulative = preview.cumulative_episodes ?? 0
    const total = preview.anilist_episodes ?? 0
    if (preview.exact_match && (preview.stopped_reason === 'matched' || preview.stopped_reason === 'end_of_seasons')) {
      return t('rematch.spanReasonExact', { cumulative, total, first, last })
    }
    switch (preview.stopped_reason) {
      case 'matched':
        return t('rematch.spanReasonMatched', { total, cumulative, first, last })
      case 'incomplete_seasons':
        return t('rematch.spanReasonIncomplete', { cumulative, total })
      case 'already_mapped':
        return t('rematch.spanReasonAlreadyMapped', { cumulative, total })
      case 'end_of_seasons':
        return t('rematch.spanReasonEndOfSeasons', { cumulative, total })
      default:
        return ''
    }
  }

  const doSearch = async (q: string, type: 'movie' | 'tv') => {
    if (!q.trim()) {
      setResults([])
      return
    }
    setSearching(true)
    setHasSearched(true)
    try {
      const data = await apiFetch<TMDBResult[]>(`/tmdb/search?query=${encodeURIComponent(q)}&type=${type}`)
      setResults(data)
    } catch {
      setResults([])
    } finally {
      setSearching(false)
    }
  }

  const handleSubmit = () => doSearch(query, mediaType)

  const handleKeyDown = (e: KeyboardEvent) => {
    if (e.key === 'Enter') {
      e.preventDefault()
      handleSubmit()
    }
  }

  const handleTypeChange = (type: 'movie' | 'tv') => {
    setMediaType(type)
    doSearch(query, type)
  }

  const executeRematch = async (result: TMDBResult, deleteFromArr: boolean) => {
    setSaving(true)
    try {
      await apiFetch(`/titles/${title.id}/rematch`, {
        method: 'POST',
        body: JSON.stringify({
          tmdb_id: result.id,
          type: mediaType === 'tv' ? 'series' : 'movie',
          delete_from_arr: deleteFromArr,
        }),
      })
      onDone()
      onClose()
    } finally {
      setSaving(false)
    }
  }

  const executeManualSave = async (deleteFromArr: boolean) => {
    // Authoritative snapshot: every field is sent, empty = clear the ID. The
    // server locks what's filled in; auto_fill lets it back-fill the blanks.
    setSaving(true)
    try {
      await apiFetch(`/titles/${title.id}/external-ids`, {
        method: 'PUT',
        body: JSON.stringify({
          tmdb_id: manualTmdb.trim(),
          imdb_id: manualImdb.trim(),
          anilist_id: extractAniListID(manualAnilist),
          tvdb_id: manualTvdb.trim(),
          anilist_season_id: anilistSeason ? anilistSeason.id : null,
          auto_fill: autoFill,
          delete_from_arr: deleteFromArr,
        }),
      })
      onDone()
      onClose()
    } finally {
      setSaving(false)
    }
  }

  const handleSelect = async (result: TMDBResult) => {
    if (hasArrLink) {
      setPendingRematch({ type: 'tmdb', result })
      setShowArrUnlink(true)
      return
    }
    await executeRematch(result, false)
  }

  const handleManualSave = async () => {
    if (hasArrLink) {
      setPendingRematch({ type: 'manual' })
      setShowArrUnlink(true)
      return
    }
    await executeManualSave(false)
  }

  const handleArrUnlinkConfirm = async (deleteFromArr: boolean) => {
    if (pendingRematch?.type === 'tmdb') {
      await executeRematch(pendingRematch.result, deleteFromArr)
    } else if (pendingRematch?.type === 'manual') {
      await executeManualSave(deleteFromArr)
    }
    setShowArrUnlink(false)
    setPendingRematch(null)
  }

  const handleAddPart = async () => {
    const cleanID = extractAniListID(seasonAniListID)
    if (seasonID == null || !cleanID) return
    setSaving(true)
    try {
      await apiFetch(`/titles/${title.id}/seasons/${seasonID}/anilist`, {
        method: 'POST',
        body: JSON.stringify({ anilist_id: cleanID }),
      })
      setSeasonAniListID('')
      onDone()
      onClose()
    } catch (err) {
      console.error('Failed to add AniList part:', err)
    } finally {
      setSaving(false)
    }
  }

  const handleReorder = async (index: number, direction: -1 | 1) => {
    if (seasonID == null) return
    const parts = season?.anilist_parts ?? []
    const target = index + direction
    if (target < 0 || target >= parts.length) return
    const ids = parts.map((p) => p.external_id)
    ;[ids[index], ids[target]] = [ids[target], ids[index]]
    setSaving(true)
    try {
      await apiFetch(`/titles/${title.id}/seasons/${seasonID}/anilist/order`, {
        method: 'PUT',
        body: JSON.stringify({ ordered_ids: ids }),
      })
      onDone()
    } catch (err) {
      console.error('Failed to reorder AniList parts:', err)
    } finally {
      setSaving(false)
    }
  }

  const handleRemovePart = async (externalID: string) => {
    if (seasonID == null) return
    setSaving(true)
    try {
      await apiFetch(`/titles/${title.id}/seasons/${seasonID}/anilist/${encodeURIComponent(externalID)}`, {
        method: 'DELETE',
      })
      onDone()
    } catch (err) {
      console.error('Failed to remove AniList part:', err)
    } finally {
      setSaving(false)
    }
  }

  return (
    <>
      <BottomSheet open={open} onClose={handleSheetClose} ariaLabel={seasonID != null ? t('rematch.linkAnilistSeason') : t('rematch.rematchTitle')}>
      <div className={s.content}>
        {seasonID != null ? (
          pendingSpan != null ? (() => {
            const { result, preview } = pendingSpan
            const proposed = preview.proposed_seasons
            const firstSeasonNum = proposed[0]?.season_number ?? season?.season_number ?? 1
            const lastSeasonNum = proposed[proposed.length - 1]?.season_number ?? firstSeasonNum
            const targetSeasonNum = season?.season_number ?? firstSeasonNum
            const totalEpisodes = preview.anilist_episodes ?? result.episodes ?? 0
            const cumulativeEpisodes = preview.cumulative_episodes ?? 0
            const alreadyLinked = proposed.filter((p) => p.already_linked)
            const reasonMessage = getSpanReasonMessage(preview, firstSeasonNum, lastSeasonNum)
            return (
              <div className={s.spanConfirm}>
                <h3 className={s.spanHeading}>{t('rematch.spanConfirmTitle')}</h3>
                <div className={s.spanSummaryCard}>
                  <div className={s.spanSelectedTitle}>
                    <span>{result.title}</span>
                    <span className={s.resultID}>#{result.id}</span>
                  </div>
                  <div className={s.spanTotals}>
                    {t('rematch.spanConfirmSummary', {
                      first: firstSeasonNum,
                      last: lastSeasonNum,
                      cumulative: cumulativeEpisodes,
                      total: totalEpisodes,
                    })}
                  </div>
                  <div className={s.spanSeasonList}>
                    {proposed.map((p) => (
                      <span
                        key={p.id}
                        className={`${s.spanSeasonPill} ${p.already_linked ? s.spanSeasonPillLinked : ''}`}
                      >
                        {`S${p.season_number} · ${t('rematch.episodesCount', { count: p.total_episodes })}`}
                        {p.already_linked && (
                          <span className={s.spanLinkedTag}>({t('rematch.spanSeasonAlreadyLinked')})</span>
                        )}
                      </span>
                    ))}
                  </div>
                  {alreadyLinked.length > 0 && (
                    <p className={s.spanAlreadyLinkedNote}>
                      {t('rematch.spanAlreadyLinked', {
                        count: alreadyLinked.length,
                        seasons: alreadyLinked.map((p) => `S${p.season_number}`).join(', '),
                      })}
                    </p>
                  )}
                  {reasonMessage && <p className={s.spanReason}>{reasonMessage}</p>}
                </div>

                <ErrorBanner message={spanError} onDismiss={() => setSpanError('')} />

                <div className={s.spanActions}>
                  <button
                    type="button"
                    onClick={() => handleConfirmSpan(true)}
                    disabled={saving}
                    className={s.saveButton}
                  >
                    <span className={s.saveButtonLabel}>
                      {saving
                        ? t('common.saving')
                        : t('rematch.spanLinkAll', { first: firstSeasonNum, last: lastSeasonNum })}
                    </span>
                  </button>
                  <button
                    type="button"
                    onClick={() => handleConfirmSpan(false)}
                    disabled={saving}
                    className={s.spanSecondaryButton}
                  >
                    {t('rematch.spanLinkSingle', { season: targetSeasonNum })}
                  </button>
                  <button
                    type="button"
                    onClick={handleCancelSpan}
                    disabled={saving}
                    className={s.spanCancelButton}
                  >
                    {t('common.cancel')}
                  </button>
                </div>
              </div>
            )
          })() : (
          <>
            <div className={s.status}>{t('rematch.anilistForSeason', { season: season?.season_number ?? (seasonID === 0 ? 1 : '?') })}</div>

            {/* Search row */}
            <div className={s.searchRow}>
              <input
                type="text"
                value={anilistQuery}
                onInput={(e) => setAnilistQuery((e.target as HTMLInputElement).value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault()
                    doAniListSearch(anilistQuery)
                  }
                }}
                placeholder={t('rematch.searchAnilistPlaceholder')}
                className={s.searchInput}
                autoFocus
              />
              <button
                onClick={() => doAniListSearch(anilistQuery)}
                disabled={searchingAniList}
                className={s.searchBtn}
                aria-label={t('rematch.searchAnilistAria')}
              >
                <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                  <circle cx="11" cy="11" r="8" />
                  <line x1="21" y1="21" x2="16.65" y2="16.65" />
                </svg>
              </button>
            </div>

            {/* Browser search shortcut */}
            <div className={s.externalSearchRow}>
              <span className={s.externalSearchPrompt}>{t('rematch.orSearchDirectly')}</span>
              <a
                href={`https://anilist.co/search/anime?search=${encodeURIComponent(anilistQuery.trim() || getAniListSearchName(title))}`}
                target="_blank"
                rel="noopener noreferrer"
                className={s.externalSearchLink}
              >
                {t('rematch.searchOnAnilistCo')}
              </a>
            </div>

            {/* Results */}
            <div className={s.results}>
              {searchingAniList && <div className={s.status}>{t('rematch.searchingAnilist')}</div>}
              {!searchingAniList && anilistResults.length === 0 && hasSearchedAniList && (
                <div className={s.status}>{t('rematch.noAnilistResults')}</div>
              )}
              {anilistResults.map((r) => (
                <button
                  key={r.id}
                  onClick={() => handleSelectAniListResult(r)}
                  disabled={saving}
                  className={s.resultCard}
                >
                  <div className={s.poster}>
                    {r.poster_url ? (
                      <img src={r.poster_url} alt={r.title} loading="lazy" />
                    ) : (
                      <div className={s.noPoster}>?</div>
                    )}
                  </div>
                  <div className={s.resultInfo}>
                    <div className={s.resultTitle}>{r.title}</div>
                    {r.romaji_title && r.romaji_title !== r.title && (
                      <div className={s.resultRomaji}>{r.romaji_title}</div>
                    )}
                    <div className={s.resultMeta}>
                      {r.format && <span className={s.formatBadge}>{r.format}</span>}
                      {r.year != null && <span>{r.year}</span>}
                      {r.episodes != null && <span>{t('rematch.episodesCount', { count: r.episodes })}</span>}
                      <span className={s.resultID}>#{r.id}</span>
                    </div>
                  </div>
                </button>
              ))}
            </div>

            {/* Current mapped parts section if any exist */}
            {(season?.anilist_parts ?? []).length > 0 && (
              <div className={s.currentPartsSection}>
                <div className={s.sectionHeader}>{t('rematch.currentParts', { count: season?.anilist_parts?.length ?? 0 })}</div>
                {(season?.anilist_parts ?? []).map((p, i) => {
                  const parts = season?.anilist_parts ?? []
                  return (
                    <div key={p.external_id} className={s.partManageRow}>
                      <span>{t('rematch.partLabel', { num: i + 1, id: p.external_id })}{p.score != null ? ` · ${p.score}%` : ''}</span>
                      <span className={s.partManageActions}>
                        {parts.length > 1 && (
                          <span className={s.reorderControls}>
                            <button onClick={() => handleReorder(i, -1)} disabled={saving || i === 0} aria-label={t('rematch.movePartUpAria', { num: i + 1 })}>▲</button>
                            <button onClick={() => handleReorder(i, 1)} disabled={saving || i === parts.length - 1} aria-label={t('rematch.movePartDownAria', { num: i + 1 })}>▼</button>
                          </span>
                        )}
                        <button onClick={() => handleRemovePart(p.external_id)} disabled={saving} className={s.removeMapping}>
                          {t('common.remove')}
                        </button>
                      </span>
                    </div>
                  )
                })}
              </div>
            )}

            {/* Manual ID toggle */}
            <button onClick={() => setShowManualSeason(!showManualSeason)} className={s.manualToggle}>
              {showManualSeason ? '▾' : '▸'} {t('rematch.manualAnilistId')}
            </button>

            {showManualSeason && (
              <div className={s.manualSection}>
                <label className={s.fieldLabel}>
                  {t('rematch.addAnilistIdOrUrl')}
                  <input
                    type="text"
                    value={seasonAniListID}
                    onInput={(e) => setSeasonAniListID((e.target as HTMLInputElement).value)}
                    className={s.fieldInput}
                    placeholder={t('rematch.anilistIdPlaceholder')}
                  />
                </label>
                <div className={s.manualActions}>
                  <button onClick={handleAddPart} disabled={saving || !seasonAniListID.trim()} className={s.saveButton}>
                    <span className={s.saveButtonLabel}>{saving ? t('common.saving') : t('common.add')}</span>
                  </button>
                </div>
              </div>
            )}
          </>
          )
        ) : ( /* title-mode unchanged */
          /* Title-mode: existing TMDB search + manual IDs UI */
          <>
            {/* Search bar */}
            <div className={s.searchRow}>
              <input
                type="text"
                value={query}
                onInput={(e) => setQuery((e.target as HTMLInputElement).value)}
                onKeyDown={handleKeyDown}
                placeholder={t('rematch.searchTmdbPlaceholder')}
                className={s.searchInput}
                autoFocus
              />
              <button onClick={handleSubmit} disabled={searching} className={s.searchBtn} aria-label={t('common.search')}>
                <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                  <circle cx="11" cy="11" r="8" />
                  <line x1="21" y1="21" x2="16.65" y2="16.65" />
                </svg>
              </button>
            </div>

            {/* Type toggle */}
            <div className={s.typeToggle}>
              {(['movie', 'tv'] as const).map((tp) => (
                <button
                  key={tp}
                  onClick={() => handleTypeChange(tp)}
                  className={`${s.typeBtn} ${mediaType === tp ? s.active : ''}`}
                >
                  {tp === 'movie' ? t('common.movie') : t('common.tv')}
                </button>
              ))}
            </div>

            {/* Results grid */}
            <div className={s.results}>
              {searching && <div className={s.status}>{t('common.searching')}</div>}
              {!searching && results.length === 0 && hasSearched && (
                <div className={s.status}>{t('common.noResults')}</div>
              )}
              {results.map((r) => (
                <button
                  key={r.id}
                  onClick={() => handleSelect(r)}
                  disabled={saving}
                  className={s.resultCard}
                >
                  <div className={s.poster}>
                    {r.poster_url ? (
                      <img src={r.poster_url} alt={r.title} loading="lazy" />
                    ) : (
                      <div className={s.noPoster}>?</div>
                    )}
                  </div>
                  <div className={s.resultInfo}>
                    <div className={s.resultTitle}>{r.title}</div>
                    {r.year > 0 && <div className={s.resultYear}>{r.year}</div>}
                  </div>
                </button>
              ))}
            </div>

            {/* Manual IDs section */}
            <button onClick={() => setShowManual(!showManual)} className={s.manualToggle}>
              {showManual ? '▾' : '▸'} {t('rematch.manualIds')}
            </button>

            {showManual && (
              <div className={s.manualSection}>
                <label className={s.fieldLabel}>
                  {t('rematch.tmdbId')}
                  <input type="text" value={manualTmdb} onInput={(e) => setManualTmdb((e.target as HTMLInputElement).value)} className={s.fieldInput} placeholder={t('common.examplePrefix', { example: '550' })} />
                </label>
                <label className={s.fieldLabel}>
                  {t('rematch.imdbId')}
                  <input type="text" value={manualImdb} onInput={(e) => setManualImdb((e.target as HTMLInputElement).value)} className={s.fieldInput} placeholder={t('common.examplePrefix', { example: 'tt0137523' })} />
                </label>
                <label className={s.fieldLabel}>
                  {anilistSeason ? t('rematch.anilistIdSeason', { season: anilistSeason.season_number }) : t('rematch.anilistId')}
                  <input type="text" value={manualAnilist} onInput={(e) => setManualAnilist((e.target as HTMLInputElement).value)} className={s.fieldInput} placeholder={t('common.examplePrefix', { example: '21' })} />
                </label>
                <label className={s.fieldLabel}>
                  {t('rematch.tvdbId')}
                  <input type="text" value={manualTvdb} onInput={(e) => setManualTvdb((e.target as HTMLInputElement).value)} className={s.fieldInput} placeholder={t('common.examplePrefix', { example: '81189' })} />
                </label>
                <label className={s.autoFillRow}>
                  <input type="checkbox" checked={autoFill} onChange={(e) => setAutoFill((e.target as HTMLInputElement).checked)} />
                  <span>{t('rematch.autoFindOtherIds')}</span>
                </label>
                <p className={s.autoFillHint}>
                  {t('rematch.autoFindHint')}
                </p>
                <button onClick={handleManualSave} disabled={saving} className={s.saveButton}>
                  <span className={s.saveButtonLabel}>{saving ? t('common.saving') : t('common.save')}</span>
                </button>
              </div>
            )}
          </>
        )}
      </div>
    </BottomSheet>
    <ArrUnlinkDrawer
      open={showArrUnlink}
      appName={appLabel}
      onClose={() => {
        setShowArrUnlink(false)
        setPendingRematch(null)
      }}
      onConfirm={handleArrUnlinkConfirm}
    />
    </>
  )
}
