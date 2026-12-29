import { useState, useEffect, useCallback } from 'preact/hooks'
import { route } from 'preact-router'
import type { Title, TitleType, TitleStatus, PaginatedResponse, MatchResult } from '../types'
import { useApi } from '../hooks/useApi'
import { useSearchStore } from '../store'
import { getName } from '../utils'
import { isUrl } from '../utils/url'
import { StatusBadge } from '../components/StatusBadge'
import { apiFetch } from '../api'
import { colors } from '../theme'
import { CoverImage } from '../components/CoverImage'
import { ConfirmationDrawer } from '../components/ConfirmationDrawer'
import clsx from 'clsx'
import { PullToRefresh } from '../components/PullToRefresh'
import { useTranslation } from '../i18n'
import s from './Validate.module.css'

interface RematchPayload {
  tmdb_id?: number
  imdb_id?: string
  anilist_id?: number
  type?: TitleType
}

interface AddTitlePayload {
  status: TitleStatus
  match_status: string
  type?: string
  is_anime?: boolean
  year?: number
  names?: { name: string; language: string; is_primary: boolean }[]
  imdb_id?: string
  tmdb_id?: number
  tvdb_id?: number
  anilist_id?: number
  cover_url?: string | null
}

export function Validate({ path }: { path?: string }) {
  const { t } = useTranslation()
  const params = new URLSearchParams(window.location.search)
  const query = params.get('q') ?? ''
  const id = params.get('id')
  // Share fallback: when /add ships us here from an IMDb/AniList share, it
  // forwards the human title under `name`. If URL resolve later fails we use
  // it to bounce the user to the in-app TMDB search instead of stranding them
  // on a useless "add with empty data" card.
  const fallbackName = params.get('name')

  const searchPath = query && !isUrl(query) ? `/titles?search=${encodeURIComponent(query)}` : null
  const { data: resultsData, loading: loadingSearch, mutate: mutateSearch } = useApi<PaginatedResponse>(searchPath)
  const results = resultsData?.titles ?? []
  const filteredResults = id ? results.filter((tItem) => tItem.id !== Number(id)) : results

  const { data: currentTitle, loading: loadingCurrent, mutate: mutateCurrent } = useApi<Title>(id ? `/titles/${id}` : null)
  
  const [inputValue, setInputValue] = useState(query)
  const [adding, setAdding] = useState(false)
  const [selectedStatus, setSelectedStatus] = useState<TitleStatus>('plan_to_watch')
  const [resolved, setResolved] = useState<MatchResult | null>(null)
  const [loadingResolve, setLoadingResolve] = useState(false)
  const [tmdbType, setTmdbType] = useState<'movie' | 'tv'>('movie')
  const [tmdbResults, setTmdbResults] = useState<Array<{ id: number; title: string; year: number; poster_url: string | null }>>([])
  const [loadingTmdb, setLoadingTmdb] = useState(false)

  // Merge state
  const [mergeTarget, setMergeTarget] = useState<Title | null>(null)
  const [attaching, setAttaching] = useState(false)
  const [attachError, setAttachError] = useState<string | null>(null)

  useEffect(() => {
    setSelectedStatus(currentTitle?.status ?? 'plan_to_watch')
    if (currentTitle?.type) {
      setTmdbType(currentTitle.type === 'movie' ? 'movie' : 'tv')
    }
  }, [currentTitle])

  useEffect(() => {
    const trimmed = query.trim()
    if (!trimmed || isUrl(trimmed)) {
      setTmdbResults([])
      setLoadingTmdb(false)
      return
    }
    let cancelled = false
    setLoadingTmdb(true)
    apiFetch<Array<{ id: number; title: string; year: number; poster_url: string | null }>>(
      `/tmdb/search?query=${encodeURIComponent(trimmed)}&type=${tmdbType}`
    )
      .then((data) => {
        if (!cancelled) setTmdbResults(Array.isArray(data) ? data : [])
      })
      .catch(() => {
        if (!cancelled) setTmdbResults([])
      })
      .finally(() => {
        if (!cancelled) setLoadingTmdb(false)
      })
    return () => { cancelled = true }
  }, [query, tmdbType])

  useEffect(() => {
    if (isUrl(query)) {
      setLoadingResolve(true)
      apiFetch<MatchResult>(`/titles/resolve?q=${encodeURIComponent(query)}`)
        .then(setResolved)
        .catch(() => {
          setResolved(null)
          // Adding a title TMDB doesn't know is useless (no metadata edit in
          // Trackarr). Redirect to the in-app TMDB search prefilled with
          // the share-provided name so the user can pick the canonical entry.
          if (fallbackName) {
            useSearchStore.getState().setQuery(fallbackName)
            useSearchStore.getState().setSearchOnTMDB(true)
            route('/search')
          }
        })
        .finally(() => setLoadingResolve(false))
    } else {
      setResolved(null)
    }
  }, [query])

  const loading = loadingSearch || loadingResolve || loadingCurrent

  const handleSearch = (e: SubmitEvent) => {
    e.preventDefault()
    if (!inputValue.trim()) return
    const newParams = new URLSearchParams(window.location.search)
    newParams.set('q', inputValue.trim())
    route(`/admin/validate?${newParams.toString()}`, true)
  }

  const handleMerge = async () => {
    if (!id || !mergeTarget || adding) return
    setAdding(true)
    try {
      await apiFetch(`/titles/${id}/merge`, {
        method: 'POST',
        body: JSON.stringify({ target_id: mergeTarget.id }),
      })
      route(`/title/${mergeTarget.id}`)
    } catch (e) {
      console.error('Merge failed:', e)
      setAdding(false)
    }
  }

  const handleAction = async () => {
    if (adding) return
    setAdding(true)
    try {
      if (id) {
        // Rematch existing title
        const body: RematchPayload = {}
        if (resolved) {
          body.tmdb_id = resolved.tmdb_id ?? undefined
          body.imdb_id = resolved.imdb_id ?? undefined
          body.anilist_id = resolved.anilist_id ?? undefined
          body.type = resolved.type
        }
        
        // If it was just a name search, maybe we have nothing to rematch with IDs
        // but the backend Rematch requires at least one ID.
        // For now, only support rematching if we have resolved metadata.
        if (Object.keys(body).length > 0) {
          await apiFetch(`/titles/${id}/rematch`, {
            method: 'POST',
            body: JSON.stringify(body),
          })
        } else if (!isUrl(query)) {
          // If not an URL and no resolution, maybe we just want to confirm it as is?
          // No, rematch needs IDs. Let's just confirm if no IDs provided.
          await apiFetch(`/titles/${id}`, {
            method: 'PATCH',
            body: JSON.stringify({ match_status: 'confirmed' }),
          })
        }
        
        history.back()
      } else {
        // Add new title
        const body: AddTitlePayload = {
          status: selectedStatus,
          match_status: resolved?.match_status ?? 'unconfirmed',
        }

        if (resolved) {
          body.type = resolved.type
          body.is_anime = resolved.is_anime
          body.year = resolved.release_date ? parseInt(resolved.release_date.slice(0, 4)) : new Date().getFullYear()
          body.names = resolved.names
          body.imdb_id = resolved.imdb_id ?? undefined
          body.tmdb_id = resolved.tmdb_id ?? undefined
          body.tvdb_id = resolved.tvdb_id ?? undefined
          body.anilist_id = resolved.anilist_id ?? undefined
          body.cover_url = resolved.cover_file ? `/covers/${resolved.cover_file}` : null
        } else {
          body.type = 'series'
          body.year = new Date().getFullYear()
          body.names = [{ name: query, language: 'en', is_primary: true }]
        }

        const created = await apiFetch<Title>('/titles', {
          method: 'POST',
          body: JSON.stringify(body),
        })
        route(`/title/${created.id}`)
      }
    } finally {
      setAdding(false)
    }
  }

  const handleSelectTmdb = async (tmdb: { id: number; title: string; year: number; poster_url: string | null }) => {
    if (adding) return
    setAdding(true)
    try {
      const mappedType: TitleType = tmdbType === 'tv' ? 'series' : 'movie'
      if (id) {
        await apiFetch(`/titles/${id}/rematch`, {
          method: 'POST',
          body: JSON.stringify({
            tmdb_id: tmdb.id,
            type: mappedType,
          }),
        })
        history.back()
      } else {
        const created = await apiFetch<Title>('/titles', {
          method: 'POST',
          body: JSON.stringify({
            type: mappedType,
            year: tmdb.year,
            status: selectedStatus,
            match_status: 'confirmed',
            names: [{ name: tmdb.title, language: 'en', is_primary: true }],
            cover_url: tmdb.poster_url,
            tmdb_id: tmdb.id,
          }),
        })
        route(`/title/${created.id}`)
      }
    } finally {
      setAdding(false)
    }
  }

  const handleAttachToParent = async () => {
    const sp = resolved?.suggested_parent
    if (!sp || !resolved?.anilist_id || attaching || adding) return
    setAttaching(true)
    setAttachError(null)
    try {
      await apiFetch(`/titles/${sp.title_id}/seasons/attach-anilist`, {
        method: 'POST',
        body: JSON.stringify({
          anilist_id: String(resolved.anilist_id),
          season_number: sp.season_number,
        }),
      })
      route(`/title/${sp.title_id}`)
    } catch (e) {
      setAttachError(e instanceof Error ? e.message : t('validate.attachFailed'))
    } finally {
      setAttaching(false)
    }
  }

  const handleRefresh = useCallback(() => { mutateSearch(); mutateCurrent() }, [mutateSearch, mutateCurrent])

  return (
    <PullToRefresh onRefresh={handleRefresh}>
    <div className={s.page}>
      {/* Header */}
      <div className={s.header}>
        <button type="button" onClick={() => history.back()} className={s.backBtn} aria-label={t('common.back')}>
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke={colors.ink} stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <line x1="19" y1="12" x2="5" y2="12" /><polyline points="12 19 5 12 12 5" />
          </svg>
        </button>
        <div className={s.headerTitle}>
          {id ? t('validate.fixMatch') : isUrl(query) ? t('validate.addingByUrl') : t('validate.validatingTitle')}
        </div>
      </div>

      {/* Search Bar */}
      <form onSubmit={handleSearch} className={s.searchBar}>
        <input
          type="text"
          value={inputValue}
          onInput={(e) => setInputValue((e.target as HTMLInputElement).value)}
          placeholder={t('validate.searchPlaceholder')}
          className={s.searchInput}
        />
        <button type="submit" className={s.searchBtn}>
          {loadingSearch || loadingResolve ? '...' : t('validate.go')}
        </button>
      </form>

      {loading && !results.length && !resolved && !currentTitle && (
        <div className={s.loading}>
          <div className={s.spinner} />
          {loadingResolve ? t('validate.identifying') : t('validate.matching')}
        </div>
      )}

      {/* Existing title being fixed */}
      {currentTitle && (
        <div className={s.currentSection}>
          <div className={s.sectionLabel}>{t('validate.titleToFix')}</div>
          <div className={s.currentCard}>
            <CoverImage
              coverUrl={currentTitle.cover_url}
              type={currentTitle.type}
              is_anime={currentTitle.is_anime}
              alt={getName(currentTitle)}
              className={s.resultCover}
              iconSize="18px"
            />
            <div className={s.resultInfo}>
              <div className={s.resultNameRow}>
                <span className={s.resultName}>{getName(currentTitle)}</span>
                <StatusBadge status={currentTitle.status} />
              </div>
              <div className={s.resultMeta}>
                {currentTitle.type === 'movie' ? t('common.movie') : t('common.series')} · {currentTitle.year}
                {currentTitle.original_title && currentTitle.original_title !== getName(currentTitle) && (
                  <div className={s.originalLabel}>{t('validate.original', { name: currentTitle.original_title })}</div>
                )}
              </div>
            </div>
          </div>
        </div>
      )}

      {/* Existing results (search) */}
      {filteredResults.length > 0 && (
        <div className={s.resultsSection}>
          <div className={s.sectionLabel}>
            {t('validate.alreadyInLibrary')}
          </div>
          {filteredResults.map((tItem) => (
            <div
              key={tItem.id}
              onClick={() => route(`/title/${tItem.id}`)}
              className={clsx(s.resultCard, tItem.id === Number(id) && s.resultCardCurrent)}
            >
              <CoverImage
                coverUrl={tItem.cover_url}
                type={tItem.type}
                is_anime={tItem.is_anime}
                alt={getName(tItem)}
                className={s.resultCover}
                iconSize="18px"
              />
              <div className={s.resultInfo}>
                <div className={s.resultNameRow}>
                  <span className={s.resultName}>{getName(tItem)}</span>
                  <StatusBadge status={tItem.status} />
                </div>
                <div className={s.resultMeta}>
                  {tItem.type === 'movie' ? t('common.movie') : t('common.series')} · {tItem.year}
                </div>
              </div>

              {id && Number(id) !== tItem.id && (
                <button
                  type="button"
                  onClick={(e) => {
                    e.stopPropagation()
                    setMergeTarget(tItem)
                  }}
                  className={s.mergeBtn}
                >
                  {t('validate.mergeIntoThis')}
                </button>
              )}
            </div>
          ))}
        </div>
      )}

      {/* TMDB Live Search (when searching by name) */}
      {query.trim() && !isUrl(query) && (
        <div className={s.tmdbSection}>
          <div className={s.tmdbHeaderRow}>
            <div className={s.sectionLabel} style={{ marginBottom: 0 }}>
              {t('validate.tmdbSearchTitle')}
            </div>
            <div className={s.tmdbTypeToggle}>
              {(['movie', 'tv'] as const).map((tp) => (
                <button
                  key={tp}
                  type="button"
                  onClick={() => setTmdbType(tp)}
                  className={clsx(s.tmdbTypeBtn, tmdbType === tp && s.tmdbTypeBtnActive)}
                >
                  {tp === 'movie' ? t('common.movie') : t('common.tv')}
                </button>
              ))}
            </div>
          </div>
          {loadingTmdb && <div className={s.tmdbHint}>{t('validate.tmdbSearching')}</div>}
          {!loadingTmdb && tmdbResults.length === 0 && (
            <div className={s.tmdbHint}>{t('validate.tmdbNoResults')}</div>
          )}
          {!loadingTmdb && tmdbResults.length > 0 && (
            <>
              {id && <div className={s.tmdbHint}>{t('validate.tmdbSelectHint')}</div>}
              <div className={s.tmdbResultsList}>
                {tmdbResults.map((r) => (
                  <button
                    key={r.id}
                    type="button"
                    disabled={adding}
                    onClick={() => void handleSelectTmdb(r)}
                    className={s.tmdbResultBtn}
                  >
                    <CoverImage
                      coverUrl={r.poster_url}
                      type={tmdbType === 'tv' ? 'series' : 'movie'}
                      alt={r.title}
                      className={s.resultCover}
                      iconSize="18px"
                    />
                    <div className={s.resultInfo}>
                      <div className={s.resultName}>{r.title}</div>
                      {r.year > 0 && <div className={s.resultMeta}>{r.year}</div>}
                    </div>
                  </button>
                ))}
              </div>
            </>
          )}
        </div>
      )}

      {/* Manual / External Match Input */}
      {!loading && (
        <div className={s.manualSection}>
        <div className={s.sectionLabel}>
          {id ? t('validate.changeMatch') : t('validate.addNewTitle')}
        </div>

        <div className={s.addCard}>
          <div className={s.addCardTitle}>
            {id ? t('validate.newMatch') : t('validate.addToLibrary')}
          </div>

          {/* Preview of resolved metadata */}
          {resolved && (
            <div className={s.resolvedPreview}>
              <CoverImage
                coverUrl={resolved.cover_file ? `/covers/${resolved.cover_file}` : null}
                type={resolved.type}
                className={s.previewCover}
                iconSize="18px"
              />
              <div className={s.previewInfo}>
                <div className={s.previewName}>{resolved.names?.find(n => n.is_primary)?.name || resolved.names?.[0]?.name || ''}</div>
                <div className={s.previewMeta}>
                  {resolved.type === 'movie' ? t('common.movie') : t('common.series')} · {resolved.release_date?.slice(0, 4) || t('validate.unknownYear')}
                </div>
                <div className={s.previewIds}>
                  {!!resolved.imdb_id && <span className={s.idTag}>IMDb</span>}
                  {!!resolved.tmdb_id && <span className={s.idTag}>TMDB</span>}
                  {!!resolved.anilist_id && <span className={s.idTag}>AniList</span>}
                </div>
              </div>
            </div>
          )}

          {!resolved && isUrl(query) && !loading && (
            <div className={s.urlFallback}>
              {t('validate.urlFallback')}
            </div>
          )}

          {/* Safe season attach confirmation card when a sequel matches an existing series */}
          {!id && resolved?.suggested_parent && resolved.anilist_id && (
            <div className={s.attachCard} role="region" aria-label={t('validate.attachParentTitle')}>
              <div className={s.attachCardTitle}>{t('validate.attachParentTitle')}</div>
              <div className={s.attachReason}>
                {resolved.suggested_parent.match_reason === 'shared_ids'
                  ? t('validate.attachReasonSharedIds', {
                      title: resolved.suggested_parent.title_name,
                      season: resolved.suggested_parent.season_number,
                    })
                  : t('validate.attachReasonAniListSequel', {
                      title: resolved.suggested_parent.title_name,
                      season: resolved.suggested_parent.season_number,
                    })}
              </div>
              <div className={s.attachNote}>
                {resolved.suggested_parent.season_exists
                  ? t('validate.attachSeasonExistsNote', {
                      title: resolved.suggested_parent.title_name,
                      season: resolved.suggested_parent.season_number,
                    })
                  : t('validate.attachSeasonCreateNote', {
                      title: resolved.suggested_parent.title_name,
                      season: resolved.suggested_parent.season_number,
                    })}
              </div>
              {attachError && (
                <div className={s.attachError} role="alert">
                  {attachError}
                </div>
              )}
              <button
                type="button"
                onClick={handleAttachToParent}
                disabled={attaching || adding}
                className={s.attachBtn}
              >
                {attaching
                  ? t('validate.attaching')
                  : t('validate.attachToParentBtn', {
                      title: resolved.suggested_parent.title_name,
                      season: resolved.suggested_parent.season_number,
                    })}
              </button>
            </div>
          )}

          {/* Status picker (only for new titles) */}
          {!id && (
            <div className={s.statusPicker}>
              {(['watching', 'plan_to_watch', 'completed'] as TitleStatus[]).map((status) => (
                <button
                  key={status}
                  onClick={() => setSelectedStatus(status)}
                  className={clsx(s.statusOption, selectedStatus === status && s.statusOptionSelected)}
                >
                  {status === 'plan_to_watch' ? t('status.planToWatch') : status === 'watching' ? t('status.watching') : t('status.completed')}
                </button>
              ))}
            </div>
          )}

          {/* Block "Add to library" when the URL didn't resolve to a TMDB match —
              creating a title without metadata is dead weight (no edit UI to fix
              it later). The fallback name + redirect handles share flows; this
              guard catches the rare pasted-URL case. */}
          <button
            onClick={handleAction}
            disabled={adding || attaching || (!resolved && isUrl(query)) || (!!id && !resolved && !isUrl(query))}
            className={!id && resolved?.suggested_parent ? s.secondaryAddBtn : s.addBtn}
          >
            <span className={s.addBtnText}>
              {adding
                ? (id ? t('validate.updating') : t('validate.adding'))
                : (id
                    ? t('validate.updateMatch')
                    : resolved?.suggested_parent
                      ? t('validate.addAsSeparateBtn')
                      : t('validate.addToLibrary'))}
            </span>
          </button>
          
          {id && !resolved && !isUrl(query) && (
            <div className={s.hint}>
              {t('validate.hint')}
            </div>
          )}
        </div>
      </div>
      )}

      <ConfirmationDrawer
        open={!!mergeTarget}
        onClose={() => setMergeTarget(null)}
        onConfirm={handleMerge}
        title={t('validate.mergeTitle')}
        description={t('validate.mergeDesc', {
          source: currentTitle ? getName(currentTitle) : '',
          target: mergeTarget ? getName(mergeTarget) : '',
        })}
        confirmText={adding ? t('validate.merging') : t('validate.mergeNow')}
        cancelText={t('common.cancel')}
        isDangerous
      />
    </div>
    </PullToRefresh>
  )
}
