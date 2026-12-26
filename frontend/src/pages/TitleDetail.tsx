import { useState, useMemo, useEffect, useRef } from 'preact/hooks'
import type { CSSProperties } from 'preact'
import clsx from 'clsx'
import { route } from 'preact-router'
import type { CreateTitleShareResponse, Season, Settings, Title, TitleRelation } from '../types'
import { useApi } from '../hooks/useApi'
import type { TrackarrSSEDetail } from '../hooks/useEventStream'
import { computeAniListUrl, getName, getAlternativeNames, languageLabel, formatMatchSource, formatDate, formatDateTime, formatRelativeTime, formatWatchtime, hexToRgba, isUnairedOrTBA } from '../utils'
import { apiFetch } from '../api'
import { ActionDrawer } from '../components/ActionDrawer'
import { RatingPrompt } from '../components/RatingPrompt'
import { EditSheet } from '../components/EditSheet'
import { RewatchSheet } from '../components/RewatchSheet'
import { RematchSheet } from '../components/RematchSheet'
import { ArrPushSheet } from '../components/ArrPushSheet'
import { ConfirmationDrawer } from '../components/ConfirmationDrawer'
import { WatchProviderBadges } from '../components/WatchProviderBadges'
import { getMatchingProviders } from '../utils/providers'
import { ErrorBanner } from '../components/ErrorBanner'
import { coverBackground } from '../components/CoverPlaceholder'
import { CoverImage } from '../components/CoverImage'
import { StatusBadge } from '../components/StatusBadge'
import { TitleHistory } from '../components/TitleHistory'
import { FranchiseRelationsSection } from '../components/FranchiseRelationsSection'
import { BottomSheet } from '../components/BottomSheet'
import { PullToRefresh } from '../components/PullToRefresh'
import { NextEpisodeHero } from '../components/NextEpisodeHero'
import { PersonalNotesCard } from '../components/PersonalNotesCard'
import { RecommendationsCarousel } from '../components/RecommendationsCarousel'
import { TitleDetailTopBar, TitleDetailHero } from '../components/TitleDetailHero'
import { TitleDetailRatingsCard } from '../components/TitleDetailRatingsCard'
import { TitleDetailBento, sortSeasonsRegularFirst } from '../components/TitleDetailBento'
import { TitleDetailCastCrew } from '../components/TitleDetailCastCrew'
import { routeTo } from '../routes'
import { useTitleStore } from '../store'
import { useScrollRestoration } from '../hooks/useScrollRestoration'
import { useTranslation } from '../i18n'
import { useUndo } from '../context/UndoContext'
import s from './TitleDetail.module.css'

function toggleEpisodeWatched(title: Title, episodeId: number): Title {
  return {
    ...title,
    seasons: title.seasons.map((s) => ({
      ...s,
      episodes: (s.episodes ?? []).map((ep) =>
        ep.id === episodeId ? { ...ep, watched: !ep.watched } : ep
      ),
    })),
  }
}

export function applyArrDeletedToTitle(prev: Title, addImportExclusion: boolean): Title {
  if (prev.type === 'movie') {
    return {
      ...prev,
      radarr_id: null,
      downloaded_at: null,
    }
  }
  return {
    ...prev,
    sonarr_id: null,
    sonarr_deleted_at: addImportExclusion ? new Date().toISOString() : null,
    downloaded_at: null,
    seasons: (prev.seasons ?? []).map((season) => ({
      ...season,
      episodes: (season.episodes ?? []).map((ep) => ({
        ...ep,
        downloaded_at: null,
      })),
    })),
    ...(prev.next_episode
      ? { next_episode: { ...prev.next_episode, downloaded_at: null } }
      : {}),
  }
}

function shouldRefreshTitleFromSSE(data: unknown, id: string | undefined): boolean {
  if (!id) return false
  if (data == null || data === '') return true
  if (typeof data !== 'object' || Array.isArray(data)) return false
  const payload = data as Record<string, unknown>
  if (Object.keys(payload).length === 0) return true
  if (payload.bulk === true) return true
  if (payload.title_id != null && payload.title_id !== '' && Number(payload.title_id) === Number(id)) {
    return true
  }
  return false
}

export function TitleDetail({ id }: { id?: string; path?: string }) {
  const { data: title, loading, error, mutate, setData } = useApi<Title>(id ? `/titles/${id}` : null)
  const { data: settings, setData: setSettings } = useApi<Settings>('/settings')
  const autoOpenImdb = settings?.auto_open_imdb_on_rate === true
  useScrollRestoration(`title-${id ?? ''}`, !loading && title !== null)
  const [activeSeason, setActiveSeason] = useState<number | null>(null)
  const [showRating, setShowRating] = useState(false)
  const [showEdit, setShowEdit] = useState(false)
  const [showRematch, setShowRematch] = useState(false)
  const [rematchSeasonID, setRematchSeasonID] = useState<number | null>(null)
  const [showArrPush, setShowArrPush] = useState(false)
  const [showSonarrReaddConfirm, setShowSonarrReaddConfirm] = useState(false)
  const [showHistory, setShowHistory] = useState(false)
  const [showRewatch, setShowRewatch] = useState(false)
  const [synopsisExpanded, setSynopsisExpanded] = useState(false)
  const [actionError, setActionError] = useState<string | null>(null)
  const [drawerOpen, setDrawerOpen] = useState(false)
  const [showDeleteConfirm, setShowDeleteConfirm] = useState(false)
  const { data: shareData, mutate: mutateShare } = useApi<CreateTitleShareResponse | undefined>(
    id ? `/titles/${id}/share` : null
  )
  const [shareOverride, setShareOverride] = useState<boolean | null>(null)
  const hasActiveShare = shareOverride ?? Boolean(shareData?.share_url)
  const [shareCopied, setShareCopied] = useState(false)
  const [shareLoading, setShareLoading] = useState(false)
  const [showShareSheet, setShowShareSheet] = useState(false)
  const [showTrailer, setShowTrailer] = useState(false)
  const [trailerIframeLoaded, setTrailerIframeLoaded] = useState(false)
  const spoilerShield = settings?.spoiler_shield === true
  const { showUndo } = useUndo()
  const invalidate = useTitleStore((st) => st.invalidate)

  const sortedSeasons = useMemo(
    () => sortSeasonsRegularFirst(title?.seasons ?? []),
    [title?.id, title?.seasons]
  )

  const { t } = useTranslation()

  const mutateRef = useRef(mutate)
  mutateRef.current = mutate
  const idRef = useRef(id)
  idRef.current = id

  useEffect(() => {
    if (!id) return
    let timer: number | null = null
    const onSSE = (ev: Event) => {
      const detail = (ev as CustomEvent<TrackarrSSEDetail>).detail
      if (!detail || detail.type !== 'title.mutated') return
      if (!shouldRefreshTitleFromSSE(detail.data, idRef.current)) return
      if (timer !== null) window.clearTimeout(timer)
      timer = window.setTimeout(() => {
        timer = null
        if (idRef.current) mutateRef.current()
      }, 500)
    }
    window.addEventListener('trackarr:sse', onSSE)
    return () => {
      window.removeEventListener('trackarr:sse', onSSE)
      if (timer !== null) window.clearTimeout(timer)
    }
  }, [id])

  if (loading || !title) {
    return (
      <div className={s.loading}>
        {error ? <ErrorBanner message={error} onRetry={mutate} /> : loading ? t('common.loading') : t('common.notFound')}
      </div>
    )
  }
  const name = getName(title)
  const altNames = getAlternativeNames(title)
  const isSonarrDeleted = title.type === 'series' && title.sonarr_id == null && Boolean(title.sonarr_deleted_at)
  const showProwlarrCheck = title.status === 'plan_to_watch' && !title.downloaded_at && Boolean(settings?.prowlarr_configured)
  const current = sortedSeasons.find((ss) => ss.season_number === activeSeason)
    ?? sortedSeasons.find((ss) => (ss.episodes ?? []).some((e) => !e.watched))
    ?? sortedSeasons[sortedSeasons.length - 1]

  const handleSeasonToggleAll = async (season: Season, targetWatched: boolean) => {
    if (!season.episodes || season.episodes.length === 0) return
    const epIds = season.episodes.map((e) => e.id)
    const prevTitle = title

    setData((prev) => {
      if (!prev) return prev
      return {
        ...prev,
        seasons: (prev.seasons ?? []).map((ss) => {
          if (ss.id !== season.id) return ss
          return {
            ...ss,
            episodes: (ss.episodes ?? []).map((e) => ({ ...e, watched: targetWatched })),
          }
        }),
      }
    })

    try {
      const updated = await apiFetch<Title>(`/titles/${title.id}/episodes/batch-watch`, {
        method: 'POST',
        body: JSON.stringify({
          episode_ids: epIds,
          watched: targetWatched,
        }),
      })
      if (updated && updated.id) {
        setData(updated)
      } else {
        await mutate()
      }

      showUndo({
        message: targetWatched
          ? t('undo.seasonMarked', { season: `S${season.season_number}` })
          : t('undo.seasonUnmarked', { season: `S${season.season_number}` }),
        onUndo: async () => {
          setData(prevTitle)
          await apiFetch(`/titles/${title.id}/episodes/batch-watch`, {
            method: 'POST',
            body: JSON.stringify({
              episode_ids: epIds,
              watched: !targetWatched,
            }),
          })
          await mutate()
        },
      })
    } catch {
      setActionError(t('details.failedUpdateSeason'))
      mutate()
    }
  }

  const handleMarkUpToHere = async (season: Season, episodeIds: number[]) => {
    if (episodeIds.length === 0) return
    const targetIds = [...episodeIds]
    const targetIdSet = new Set(targetIds)
    const prevTitle = title
    const seasonLabel = season.season_number === 0 ? t('details.seasonSpecials') : `S${season.season_number}`

    setData((prev) => {
      if (!prev) return prev
      return {
        ...prev,
        seasons: (prev.seasons ?? []).map((ss) => {
          if (ss.id !== season.id) return ss
          return {
            ...ss,
            episodes: (ss.episodes ?? []).map((e) =>
              targetIdSet.has(e.id) ? { ...e, watched: true } : e
            ),
          }
        }),
      }
    })

    try {
      const updated = await apiFetch<Title>(`/titles/${title.id}/episodes/batch-watch`, {
        method: 'POST',
        body: JSON.stringify({
          episode_ids: targetIds,
          watched: true,
        }),
      })
      if (updated && updated.id) {
        setData(updated)
      } else {
        await mutate()
      }

      showUndo({
        message:
          targetIds.length === 1
            ? t('undo.episodesMarkedUpToOne', { season: seasonLabel })
            : t('undo.episodesMarkedUpTo', { count: targetIds.length, season: seasonLabel }),
        onUndo: async () => {
          setData(prevTitle)
          try {
            await apiFetch(`/titles/${title.id}/episodes/batch-watch`, {
              method: 'POST',
              body: JSON.stringify({
                episode_ids: targetIds,
                watched: false,
              }),
            })
            await mutate()
          } catch {
            setActionError(t('details.failedUpdateSeason'))
            await mutate()
          }
        },
      })
    } catch {
      setActionError(t('details.failedUpdateSeason'))
      mutate()
    }
  }

  const handleToggleSpoilerShield = () => {
    const next = !spoilerShield
    setSettings((prev) => (prev ? { ...prev, spoiler_shield: next } : prev))
    void apiFetch('/admin/system-settings', {
      method: 'PUT',
      body: JSON.stringify({ spoiler_shield: next ? 'true' : 'false' }),
    }).catch(() => { /* best effort */ })
  }

  const handleRefresh = async () => {
    try {
      const updated = await apiFetch<Title>(`/titles/${title.id}/refresh?sync=true`, { method: 'POST' })
      if (updated && updated.id) {
        setData(updated)
      } else {
        await mutate()
      }
    } catch {
      await mutate()
    }
  }

  const [desktopRefreshState, setDesktopRefreshState] = useState<'idle' | 'loading' | 'success' | 'error'>('idle')

  const handleDesktopRefresh = async () => {
    if (desktopRefreshState !== 'idle') return
    setDesktopRefreshState('loading')
    try {
      await handleRefresh()
      setDesktopRefreshState('success')
    } catch {
      setDesktopRefreshState('error')
    } finally {
      setTimeout(() => {
        setDesktopRefreshState('idle')
      }, 2000)
    }
  }

  // Pull-to-refresh: refetch the title so the spinner stays up until data lands.
  const handlePullRefresh = async () => {
    const updated = await apiFetch<Title>(`/titles/${title.id}`)
    setData(updated)
  }

  const handleEpisodeToggle = async (episodeId: number) => {
    const foundEp = title?.seasons?.flatMap((s) => s.episodes ?? []).find((e) => e.id === episodeId)
    const wasWatched = foundEp?.watched
    setData((prev) => prev ? toggleEpisodeWatched(prev, episodeId) : prev)
    try {
      const updated = await apiFetch<Title>(`/titles/${title.id}/episodes/${episodeId}`, { method: 'PATCH' })
      setData(updated)
      if (!wasWatched) {
        showUndo({
          message: t('undo.episodeMarked', { ep: `E${foundEp?.episode ?? episodeId}` }),
          onUndo: async () => {
            await handleEpisodeToggle(episodeId)
          },
        })
      }
    } catch (e) {
      setActionError(t('details.failedUpdateEpisode'))
      mutate()
    }
  }

  const handleEpisodeToggleRef = useRef(handleEpisodeToggle)
  handleEpisodeToggleRef.current = handleEpisodeToggle

  const isAnyModalOpen =
    showRating ||
    showEdit ||
    showRematch ||
    showArrPush ||
    showSonarrReaddConfirm ||
    showHistory ||
    showRewatch ||
    drawerOpen ||
    showDeleteConfirm

  useEffect(() => {
    if (!title || title.type === 'movie' || isAnyModalOpen) return

    const handleKeyDown = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null
      const isEditable =
        target &&
        (target.tagName === 'INPUT' ||
          target.tagName === 'TEXTAREA' ||
          target.tagName === 'SELECT' ||
          target.isContentEditable)

      if (isEditable) return
      if (e.metaKey || e.ctrlKey || e.altKey) return

      // Key 'w' or 'W': mark next unwatched episode
      if (e.key.toLowerCase() === 'w') {
        const targetEp =
          title.next_episode ??
          current?.episodes?.find((ep) => !ep.watched) ??
          sortedSeasons.flatMap((s) => s.episodes ?? []).find((ep) => !ep.watched)
        if (targetEp && !isUnairedOrTBA(targetEp)) {
          e.preventDefault()
          handleEpisodeToggleRef.current(targetEp.id)
        }
        return
      }

      // Keys '1'..'9': switch active season (Specials S0 excluded)
      if (e.key >= '1' && e.key <= '9') {
        const seasonNum = parseInt(e.key, 10)
        const targetSeason = sortedSeasons.find((s) => s.season_number > 0 && s.season_number === seasonNum)
        if (targetSeason) {
          e.preventDefault()
          setActiveSeason(targetSeason.season_number)
        }
      }
    }

    window.addEventListener('keydown', handleKeyDown)
    return () => window.removeEventListener('keydown', handleKeyDown)
  }, [title, isAnyModalOpen, current, sortedSeasons])

  const handleToggleSideStoryWatched = async (rel: TitleRelation) => {
    if (!rel.matched_title_id) return
    const isCompleted = rel.matched_status === 'completed'
    const newStatus = isCompleted ? 'plan_to_watch' : 'completed'
    try {
      await apiFetch(`/titles/${rel.matched_title_id}`, {
        method: 'PATCH',
        body: JSON.stringify({ status: newStatus }),
      })
      setData((prev) => {
        if (!prev) return prev
        return {
          ...prev,
          relations: (prev.relations ?? []).map((r) =>
            r.id === rel.id || r.external_id === rel.external_id
              ? { ...r, matched_status: newStatus }
              : r
          ),
        }
      })
    } catch (e) {
      setActionError(t('details.failedUpdateTitleStatus'))
    }
  }

  const handleSaveRating = async (rating: number, openImdb = autoOpenImdb) => {
    setShowRating(false)
    setData((prev) => prev ? { ...prev, my_rating: rating } : prev)
    if (openImdb && title.imdb_id) {
      window.open(`https://www.imdb.com/title/${title.imdb_id}/`, '_blank', 'noopener,noreferrer')
    }
    try {
      const updated = await apiFetch<Title>(`/titles/${title.id}`, {
        method: 'PATCH',
        body: JSON.stringify({ my_rating: rating }),
      })
      setData(updated)
    } catch (e) {
      setActionError(t('details.failedSaveRating'))
      mutate()
    }
  }

  const handleSaveEdit = async (updates: { type?: string; status?: string; is_anime?: boolean; delete_from_sonarr?: boolean }) => {
    setShowEdit(false)
    if (Object.keys(updates).length === 0) return
    try {
      const updated = await apiFetch<Title>(`/titles/${title.id}`, {
        method: 'PATCH',
        body: JSON.stringify(updates),
      })
      setData(updated)
    } catch (e) {
      setActionError(t('details.failedSaveChanges'))
      mutate()
    }
  }

  const handleArrPushSuccess = (arrId: number) => {
    setData((prev) => {
      if (!prev) return prev
      return prev.type === 'movie'
        ? { ...prev, radarr_id: arrId }
        : { ...prev, sonarr_id: arrId, sonarr_deleted_at: null }
    })
  }

  const handleArrDeleted = (opts?: { addImportExclusion: boolean }) => {
    const addImportExclusion = opts?.addImportExclusion ?? true
    setData((prev) => (prev ? applyArrDeletedToTitle(prev, addImportExclusion) : prev))
    void invalidate()
  }

  // Deleting removes the whole title (seasons, episodes, history). We can't stay
  // on a page whose subject no longer exists, so route back to the library and
  // invalidate its cache so the deleted title drops out of the list.
  const handleDelete = async () => {
    setShowDeleteConfirm(false)
    const targetId = title.id
    const targetName = getName(title)
    route(routeTo.home())
    showUndo({
      message: t('undo.titleDeleted', { title: targetName }),
      onUndo: () => {
        route(routeTo.title(targetId))
      },
      onExpire: async () => {
        try {
          await apiFetch(`/titles/${targetId}`, { method: 'DELETE' })
          invalidate()
        } catch (e) {
          console.error('Failed to delete title:', e)
        }
      },
    })
  }

  const handleShare = async () => {
    if (shareLoading) return
    setShareLoading(true)
    setActionError(null)
    try {
      const res = await apiFetch<CreateTitleShareResponse>(`/titles/${title.id}/share`, {
        method: 'POST',
      })
      setShareOverride(true)
      void mutateShare()
      const fullUrl = `${window.location.origin}${res.share_url}`
      if (typeof navigator !== 'undefined' && typeof navigator.share === 'function') {
        try {
          await navigator.share({ title: name, url: fullUrl })
          return
        } catch (err) {
          if (err instanceof Error && err.name === 'AbortError') {
            return
          }
        }
      }
      await navigator.clipboard.writeText(fullUrl)
      setShareCopied(true)
      setTimeout(() => setShareCopied(false), 2500)
    } catch {
      setActionError(t('share.shareError'))
    } finally {
      setShareLoading(false)
    }
  }

  const handleRevokeShare = async () => {
    if (shareLoading) return
    setShareLoading(true)
    setActionError(null)
    try {
      await apiFetch(`/titles/${title.id}/share`, { method: 'DELETE' })
      setShareOverride(false)
      setShareCopied(false)
      setShowShareSheet(false)
      void mutateShare()
      void mutateShare()
    } catch {
      setActionError(t('common.error'))
    } finally {
      setShareLoading(false)
    }
  }

  const coverBg = coverBackground(title.cover_url, title.type)

  const pageStyle = {
    '--cover-bg': coverBg,
    ...(title.accent_hex && {
      '--cover-accent': title.accent_hex,
      '--cover-accent-wash': hexToRgba(title.accent_hex, 0.12),
      '--cover-accent-glow': hexToRgba(title.accent_hex, 0.24),
    }),
  } as CSSProperties

  return (
    <PullToRefresh
      onRefresh={handlePullRefresh}
      disabled={drawerOpen || showRating || showEdit || showRematch || showHistory || showRewatch || showArrPush}
    >
    <div className={s.page} style={pageStyle}>
      {actionError && <ErrorBanner message={actionError} onRetry={() => setActionError(null)} />}

      {/* Atmospheric backdrop for wide/desktop view */}
      <div className={s.backdrop} aria-hidden="true" />
      <div className={s.ambientMesh} aria-hidden="true" />

      <TitleDetailTopBar
        hasActiveShare={hasActiveShare}
        shareLoading={shareLoading}
        onShareClick={() => (hasActiveShare ? setShowShareSheet(true) : void handleShare())}
      />

      {/* Layout Grid / Container */}
      <div className={s.layoutContainer}>
        {/* Left column (Desktop: sticky sidebar, Mobile: cards flow underneath) */}
        <aside className={s.sidebarCol}>
          {/* Desktop authentic 2:3 vertical poster */}
          <div className={s.desktopPosterWrap}>
            <CoverImage
              coverUrl={title.cover_url}
              type={title.type}
              is_anime={title.is_anime}
              className={s.desktopPoster}
              iconSize="48px"
            />
          </div>

          {/* Desktop Quick Action Toolbar */}
          <div className={s.desktopActionToolbar}>
            <div className={s.desktopActionRow}>
              <button
                type="button"
                className={clsx(s.desktopActionBtn, s.desktopActionBtnPrimary)}
                onClick={() => setShowEdit(true)}
              >
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                  <path d="M11 4H4a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7" />
                  <path d="M18.5 2.5a2.121 2.121 0 0 1 3 3L12 15l-4 1 1-4 9.5-9.5z" />
                </svg>
                {t('common.edit')}
              </button>
              <button
                type="button"
                className={clsx(s.desktopActionBtn, desktopRefreshState === 'loading' && s.desktopActionBtnDisabled)}
                onClick={handleDesktopRefresh}
                disabled={desktopRefreshState !== 'idle'}
              >
                <svg
                  width="14"
                  height="14"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="2"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  className={clsx(desktopRefreshState === 'loading' && s.spinIcon)}
                >
                  <polyline points="23 4 23 10 17 10" />
                  <polyline points="1 20 1 14 7 14" />
                  <path d="M3.51 9a9 9 0 0 1 14.85-3.36L23 10M1 14l4.64 4.36A9 9 0 0 0 20.49 15" />
                </svg>
                {desktopRefreshState === 'loading' ? '...' : desktopRefreshState === 'success' ? t('common.refreshDone') : desktopRefreshState === 'error' ? t('common.refreshFailed') : t('common.refresh')}
              </button>
            </div>

            <div className={s.desktopActionRow}>
              {isSonarrDeleted ? (
                <button
                  type="button"
                  onClick={() => setShowSonarrReaddConfirm(true)}
                  className={clsx(s.desktopActionBtn, s.desktopActionBtnArr)}
                >
                  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                    <polyline points="1 4 1 10 7 10" />
                    <path d="M3.51 15a9 9 0 1 0 2.13-9.36L1 10" />
                  </svg>
                  {t('details.readdToSonarr')}
                </button>
              ) : (
                <button
                  type="button"
                  onClick={() => setShowArrPush(true)}
                  className={clsx(s.desktopActionBtn, s.desktopActionBtnArr)}
                >
                  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                    {title.radarr_id != null || title.sonarr_id != null ? (
                      <>
                        <circle cx="12" cy="12" r="3" />
                        <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 0 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 0 1-2.83-2.83l.06-.06A1.65 1.65 0 0 0 4.68 15a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 0 1 2.83 2.83l-.06.06A1.65 1.65 0 0 0 19.4 9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
                      </>
                    ) : (
                      <>
                        <line x1="22" y1="2" x2="11" y2="13" />
                        <polygon points="22 2 15 22 11 13 2 9 22 2" />
                      </>
                    )}
                  </svg>
                  {title.radarr_id != null || title.sonarr_id != null
                    ? t('details.manageInArr', { app: title.type === 'movie' ? 'Radarr' : 'Sonarr' })
                    : t('details.sendToArr', { app: title.type === 'movie' ? 'Radarr' : 'Sonarr' })}
                </button>
              )}
              {showProwlarrCheck && (
                <button
                  type="button"
                  onClick={() => route(`${routeTo.releases()}?q=${encodeURIComponent(name)}`)}
                  className={s.desktopActionBtn}
                >
                  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                    <circle cx="11" cy="11" r="8" />
                    <line x1="21" y1="21" x2="16.65" y2="16.65" />
                  </svg>
                  {t('details.checkProwlarrBtn')}
                </button>
              )}
            </div>

            <div className={s.desktopActionRow}>
              <button
                type="button"
                className={s.desktopActionBtn}
                onClick={() => setShowRematch(true)}
              >
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                  <path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71" />
                  <path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71" />
                </svg>
                {t('common.rematch')}
              </button>
              <button
                type="button"
                className={s.desktopActionBtn}
                onClick={() => route(`/search?mergeSourceId=${title.id}&mergeSourceName=${encodeURIComponent(name)}`)}
              >
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                  <path d="M8 7v10M12 12l4 4m0-8l-4 4" />
                </svg>
                {t('common.merge')}
              </button>
            </div>

            <div className={s.desktopActionRow}>
              <button
                type="button"
                className={s.desktopActionBtn}
                onClick={handleShare}
                disabled={shareLoading}
              >
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                  <circle cx="18" cy="5" r="3" />
                  <circle cx="6" cy="12" r="3" />
                  <circle cx="18" cy="19" r="3" />
                  <line x1="8.59" y1="13.51" x2="15.42" y2="17.49" />
                  <line x1="15.41" y1="6.51" x2="8.59" y2="10.49" />
                </svg>
                {shareCopied ? t('share.shareCopied') : hasActiveShare ? t('share.shareActive') : t('share.share')}
              </button>
              {hasActiveShare && (
                <button
                  type="button"
                  className={clsx(s.desktopActionBtn, s.desktopActionBtnDanger)}
                  onClick={handleRevokeShare}
                  disabled={shareLoading}
                >
                  {t('share.shareRevoke')}
                </button>
              )}
            </div>

            <div className={s.desktopActionRow}>
              <button
                type="button"
                className={clsx(s.desktopActionBtn, s.desktopActionBtnDanger)}
                onClick={() => setShowDeleteConfirm(true)}
              >
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                  <polyline points="3 6 5 6 21 6" />
                  <path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" />
                </svg>
                {t('common.delete')}
              </button>
            </div>
          </div>

          {/* Details card (fiche technique) */}
          <div className={s.card}>
            <div className={s.cardLabel}>{t('details.mediaDetails')}</div>
            <div className={s.detailRow}>
              <span className={s.detailKey}>{t('editSheet.status')}</span>
              <span className={s.detailVal}>
                <StatusBadge status={title.status} caughtUp={title.caught_up} />
              </span>
            </div>
            <div className={s.detailRow}>
              <span className={s.detailKey}>{t('details.added')}</span>
              <span className={s.detailVal}>{formatDate(title.created_at)}</span>
            </div>
            {title.last_watched_at && (
              <div className={s.detailRow}>
                <span className={s.detailKey}>{t('details.lastWatched')}</span>
                <span className={s.detailVal}>{formatDate(title.last_watched_at)}</span>
              </div>
            )}
            {formatWatchtime(title.total_watch_minutes) && (
              <div className={s.detailRow}>
                <span className={s.detailKey}>{t('details.watchTime')}</span>
                <span className={s.detailVal}>{formatWatchtime(title.total_watch_minutes)}</span>
              </div>
            )}
            <div className={s.detailRow}>
              <span className={s.detailKey}>{t('details.lastRefreshed')}</span>
              <span
                className={s.detailVal}
                title={title.last_refreshed_at ? formatDateTime(title.last_refreshed_at) : undefined}
              >
                {title.last_refreshed_at ? formatRelativeTime(title.last_refreshed_at) : t('details.never')}
              </span>
            </div>
            {title.match_source && (
              <div className={s.detailRow}>
                <span className={s.detailKey}>{t('details.match')}</span>
                <span className={s.detailVal}>{formatMatchSource(title.match_source)}</span>
              </div>
            )}
            {(title.imdb_id || (title.tmdb_id != null && title.tmdb_id > 0) || (title.tvdb_id != null && title.tvdb_id > 0) || computeAniListUrl(title)) && (
              <div className={s.detailRow}>
                <span className={s.detailKey}>{t('details.sources')}</span>
                <div className={s.externalLinksWrap}>
                  {title.imdb_id && (
                    <a
                      href={`https://www.imdb.com/title/${title.imdb_id}/`}
                      target="_blank"
                      rel="noopener noreferrer"
                      className={`${s.extLinkBadge} ${s.extLinkImdb}`}
                    >
                      IMDb
                    </a>
                  )}
                  {title.tmdb_id != null && title.tmdb_id > 0 && (
                    <a
                      href={`https://www.themoviedb.org/${title.type === 'movie' ? 'movie' : 'tv'}/${title.tmdb_id}`}
                      target="_blank"
                      rel="noopener noreferrer"
                      className={`${s.extLinkBadge} ${s.extLinkTmdb}`}
                    >
                      TMDB
                    </a>
                  )}
                  {title.tvdb_id != null && title.tvdb_id > 0 && (
                    <a
                      href={`https://thetvdb.com/dereferrer/${title.type === 'movie' ? 'movie' : 'series'}/${title.tvdb_id}`}
                      target="_blank"
                      rel="noopener noreferrer"
                      className={`${s.extLinkBadge} ${s.extLinkTvdb}`}
                    >
                      TVDB
                    </a>
                  )}
                  {computeAniListUrl(title) && (
                    <a
                      href={computeAniListUrl(title)!}
                      target="_blank"
                      rel="noopener noreferrer"
                      className={`${s.extLinkBadge} ${s.extLinkAnilist}`}
                    >
                      AniList
                    </a>
                  )}
                </div>
              </div>
            )}
            {getMatchingProviders(title.watch_providers).length > 0 && (
              <div className={s.detailRow}>
                <span className={s.detailKey}>{t('details.platforms')}</span>
                <div className={s.externalLinksWrap}>
                  <WatchProviderBadges providers={title.watch_providers} />
                </div>
              </div>
            )}
            <div className={clsx(s.detailRow, s.mobileOnlyArrRow)}>
              <span className={s.detailKey}>{title.type === 'movie' ? 'Radarr' : 'Sonarr'}</span>
              <span className={clsx(s.detailVal, s.arrActionsGroup)}>
                {isSonarrDeleted ? (
                  <div className={s.arrDeletedGroup}>
                    <span className={s.sonarrDeletedBadge}>
                      {t('details.sonarrDeletedBadge')}
                    </span>
                    <button
                      type="button"
                      onClick={() => setShowSonarrReaddConfirm(true)}
                      className={`${s.arrAddBtn} ${s.sonarrReaddBtn}`}
                    >
                      <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                        <polyline points="1 4 1 10 7 10" />
                        <path d="M3.51 15a9 9 0 1 0 2.13-9.36L1 10" />
                      </svg>
                      {t('details.readdToSonarr')}
                    </button>
                  </div>
                ) : (
                  <button
                    type="button"
                    onClick={() => setShowArrPush(true)}
                    className={`${s.arrAddBtn} ${title.type === 'movie' ? s.radarrBtn : s.sonarrBtn}`}
                  >
                    {title.radarr_id != null || title.sonarr_id != null ? (
                      <>
                        <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                          <circle cx="12" cy="12" r="3" />
                          <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 0 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 0 1-2.83-2.83l.06-.06A1.65 1.65 0 0 0 4.68 15a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 0 1 2.83 2.83l-.06.06A1.65 1.65 0 0 0 19.4 9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
                        </svg>
                        {t('details.manageInArr', { app: title.type === 'movie' ? 'Radarr' : 'Sonarr' })}
                      </>
                    ) : (
                      <>
                        <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                          <line x1="22" y1="2" x2="11" y2="13" />
                          <polygon points="22 2 15 22 11 13 2 9 22 2" />
                        </svg>
                        {t('details.sendToArr', { app: title.type === 'movie' ? 'Radarr' : 'Sonarr' })}
                      </>
                    )}
                  </button>
                )}
                {showProwlarrCheck && (
                  <button
                    type="button"
                    onClick={() => route(`${routeTo.releases()}?q=${encodeURIComponent(name)}`)}
                    className={`${s.arrAddBtn} ${s.prowlarrBtn}`}
                  >
                    <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                      <circle cx="11" cy="11" r="8" />
                      <line x1="21" y1="21" x2="16.65" y2="16.65" />
                    </svg>
                    {t('details.checkProwlarrBtn')}
                  </button>
                )}
              </span>
            </div>
            {title.original_title && title.original_title !== name && (
              <div className={s.detailRow}>
                <span className={s.detailKey}>{t('details.originalTitle')}</span>
                <span className={s.detailVal}>{title.original_title}</span>
              </div>
            )}
            {altNames.length > 0 && (
              <div className={s.altNames}>
                <div className={s.altNamesLabel}>{t('details.altNames')}</div>
                {altNames.map((alt) => {
                  const lang = languageLabel(alt.language)
                  return (
                    <div key={`${alt.language}-${alt.name}`} className={s.altNameRow}>
                      <span className={s.altNameFlag} title={lang.label}>{lang.flag}</span>
                      <span className={s.altNameText}>{alt.name}</span>
                    </div>
                  )
                })}
              </div>
            )}
          </div>

          {/* Personal Notes */}
          <PersonalNotesCard
            titleId={title.id}
            initialNotes={title.personal_notes}
            onSaved={(notes) => setData((prev) => (prev ? { ...prev, personal_notes: notes } : prev))}
          />
        </aside>

        {/* Right column (Desktop: identity header, hero, ratings, synopsis, seasons & episodes, cast, franchise) */}
        <div className={s.mainCol}>
          {/* Identity zone */}
          <TitleDetailHero
            title={title}
            name={name}
          />

          {/* Hero & Rating Action Row */}
          <div className={s.actionRow}>
            {/* Next Episode Hero Button & Binge Estimator */}
            <NextEpisodeHero
              title={title}
              onEpisodeToggle={handleEpisodeToggle}
              onStatusChange={(status) => handleSaveEdit({ status })}
            />

            {/* Ratings card */}
            <TitleDetailRatingsCard
              title={title}
              autoOpenImdb={autoOpenImdb}
              onRate={handleSaveRating}
              onEditRating={() => setShowRating(true)}
            />
          </div>

          {/* Synopsis card */}
          {(title.overview || title.trailer_key) && (
            <div className={s.card}>
              <div className={s.overviewHeader}>
                <div className={s.cardLabel}>{t('details.overview')}</div>
                {title.trailer_key && (
                  <button
                    type="button"
                    className={s.trailerBtn}
                    onClick={() => {
                      setTrailerIframeLoaded(false)
                      setShowTrailer(true)
                    }}
                  >
                    ▶ {t('details.trailerBtn')}
                  </button>
                )}
              </div>
              {title.overview && (
                <>
                  <div className={`${s.synopsisText} ${!synopsisExpanded ? s.synopsisClamped : ''}`}>
                    {title.overview}
                  </div>
                  <button className={s.synopsisToggle} onClick={() => setSynopsisExpanded(!synopsisExpanded)}>
                    {synopsisExpanded ? t('details.showLess') : t('details.showMore')}
                  </button>
                </>
              )}
            </div>
          )}

          {/* Seasons & Episodes Hub: Studio Bento */}
          <TitleDetailBento
            title={title}
            sortedSeasons={sortedSeasons}
            current={current}
            spoilerShield={spoilerShield}
            onSelectSeason={setActiveSeason}
            onSeasonToggleAll={handleSeasonToggleAll}
            onMarkUpToHere={handleMarkUpToHere}
            onEpisodeToggle={handleEpisodeToggle}
            onToggleSideStoryWatched={handleToggleSideStoryWatched}
            onToggleSpoilerShield={handleToggleSpoilerShield}
            onRematchSeason={setRematchSeasonID}
          />

          {/* Cast & Crew card */}
          <TitleDetailCastCrew credits={title.credits} />

          {/* Franchise & Watch History Hub Bar */}
          <FranchiseRelationsSection
            relations={title.relations}
            accentHex={title.accent_hex}
            watchCount={title.watch_count}
            onOpenHistory={() => setShowHistory(true)}
          />

          {/* Similar TMDB Recommendations */}
          {title.tmdb_id != null && title.tmdb_id > 0 && (
            <div className={s.recommendationsWrap}>
              <RecommendationsCarousel titleId={title.id} accentHex={title.accent_hex} />
            </div>
          )}
        </div>
      </div>

      {/* Watch history bottom sheet drawer */}
      {showHistory && (
        <BottomSheet
          open={showHistory}
          onClose={() => setShowHistory(false)}
          ariaLabel={t('details.watchHistory')}
        >
          <TitleHistory
            titleId={title.id}
            canRewatch={title.status === 'completed'}
            onOpenRewatch={() => {
              setShowHistory(false)
              setShowRewatch(true)
            }}
            onClose={() => setShowHistory(false)}
            onMutate={(updatedTitle) => {
              if (updatedTitle && updatedTitle.id) {
                setData(updatedTitle)
              } else {
                void mutate()
              }
            }}
          />
        </BottomSheet>
      )}

      {/* Action drawer (mobile-only, hidden on desktop via CSS) */}
      <div className={s.mobileActionDrawerWrap}>
        <ActionDrawer
          title={title}
          onRate={() => setShowRating(true)}
          onEdit={() => setShowEdit(true)}
          onRematch={() => setShowRematch(true)}
          onMerge={() => route(`/search?mergeSourceId=${title.id}&mergeSourceName=${encodeURIComponent(name)}`)}
          onRefresh={handleRefresh}
          onDelete={() => setShowDeleteConfirm(true)}
          onOpenChange={setDrawerOpen}
        />
      </div>

      <BottomSheet
        open={showShareSheet}
        onClose={() => setShowShareSheet(false)}
        ariaLabel={t('share.shareActive')}
      >
        <div className={s.shareSheetBody}>
          <div className={s.cardLabel}>{t('share.shareActive')}</div>
          <button
            type="button"
            className={clsx(s.shareSheetBtn, s.shareSheetBtnPrimary)}
            onClick={() => {
              setShowShareSheet(false)
              void handleShare()
            }}
            disabled={shareLoading}
          >
            {shareCopied ? t('share.shareCopied') : t('share.copyLink')}
          </button>
          <button
            type="button"
            className={clsx(s.shareSheetBtn, s.shareSheetBtnDanger)}
            onClick={() => void handleRevokeShare()}
            disabled={shareLoading}
          >
            {t('share.shareRevoke')}
          </button>
        </div>
      </BottomSheet>

      <ConfirmationDrawer
        open={showDeleteConfirm}
        onClose={() => setShowDeleteConfirm(false)}
        onConfirm={handleDelete}
        title={t('details.deleteConfirmTitle', { name })}
        description={t('details.deleteConfirmDesc')}
        confirmText={t('common.delete')}
        isDangerous
      />

      <BottomSheet
        open={showShareSheet}
        onClose={() => setShowShareSheet(false)}
        ariaLabel={t('share.shareActive')}
      >
        <div className={s.shareSheetBody}>
          <div className={s.cardLabel}>{t('share.shareActive')}</div>
          <button
            type="button"
            className={clsx(s.shareSheetBtn, s.shareSheetBtnPrimary)}
            onClick={() => {
              setShowShareSheet(false)
              void handleShare()
            }}
            disabled={shareLoading}
          >
            {shareCopied ? t('share.shareCopied') : t('share.copyLink')}
          </button>
          <button
            type="button"
            className={clsx(s.shareSheetBtn, s.shareSheetBtnDanger)}
            onClick={() => void handleRevokeShare()}
            disabled={shareLoading}
          >
            {t('share.shareRevoke')}
          </button>
        </div>
      </BottomSheet>

      <ConfirmationDrawer
        open={showSonarrReaddConfirm}
        onClose={() => setShowSonarrReaddConfirm(false)}
        onConfirm={() => {
          setShowSonarrReaddConfirm(false)
          setShowArrPush(true)
        }}
        title={t('details.readdSonarrConfirmTitle')}
        description={t('details.readdSonarrConfirmDesc')}
        confirmText={t('details.readdSonarrConfirmAction')}
      />

      {/* Bottom sheets */}
      <ArrPushSheet
        open={showArrPush}
        onClose={() => setShowArrPush(false)}
        title={title}
        onSuccess={handleArrPushSuccess}
        onUnlinked={() => {
          setData((prev) => (prev ? { ...prev, sonarr_id: undefined, radarr_id: undefined } : prev))
        }}
        onDeleted={handleArrDeleted}
      />

      <RatingPrompt
        open={showRating}
        onClose={() => setShowRating(false)}
        titleName={name}
        initialRating={title.my_rating}
        hasImdb={!!title.imdb_id}
        autoOpenImdb={autoOpenImdb}
        onSave={handleSaveRating}
        onSaveAndImdb={(rating) => handleSaveRating(rating, true)}
      />

      <EditSheet
        open={showEdit}
        onClose={() => setShowEdit(false)}
        title={title}
        onSave={handleSaveEdit}
      />

      <RewatchSheet
        open={showRewatch}
        onClose={() => setShowRewatch(false)}
        title={title}
        onSuccess={(updated) => setData(updated)}
      />


      <RematchSheet
        open={showRematch || rematchSeasonID != null}
        onClose={() => { setShowRematch(false); setRematchSeasonID(null) }}
        title={title}
        seasonID={rematchSeasonID ?? undefined}
        onDone={() => { setRematchSeasonID(null); mutate() }}
      />

      {title.trailer_key && (
        <BottomSheet
          open={showTrailer}
          onClose={() => {
            setShowTrailer(false)
            setTrailerIframeLoaded(false)
          }}
          ariaLabel={t('details.trailerModalTitle')}
        >
          <div style={{ padding: '16px', display: 'flex', flexDirection: 'column', gap: '12px' }}>
            <div style={{ fontWeight: 700, fontSize: '16px' }}>{t('details.trailerModalTitle')} — {name}</div>
            {trailerIframeLoaded ? (
              <div style={{ position: 'relative', paddingBottom: '56.25%', height: 0, overflow: 'hidden', borderRadius: '10px', background: '#000' }}>
                <iframe
                  src={`https://www.youtube-nocookie.com/embed/${encodeURIComponent(title.trailer_key)}?autoplay=1`}
                  title={t('details.trailerModalTitle')}
                  allow="autoplay; encrypted-media; picture-in-picture"
                  allowFullScreen
                  style={{ position: 'absolute', top: 0, left: 0, width: '100%', height: '100%', border: 0 }}
                />
              </div>
            ) : (
              <button
                type="button"
                className={s.rewatchBtn}
                style={{ padding: '32px 16px', width: '100%', justifyContent: 'center', fontSize: '14px' }}
                onClick={() => setTrailerIframeLoaded(true)}
              >
                ▶ {t('details.trailerLoadBtn')}
              </button>
            )}
            <a
              href={`https://www.youtube.com/watch?v=${encodeURIComponent(title.trailer_key)}`}
              target="_blank"
              rel="noopener noreferrer"
              style={{ fontSize: '12px', color: 'var(--accent)', textAlign: 'center', textDecoration: 'none' }}
            >
              {t('details.trailerOpenYouTube')} ↗
            </a>
          </div>
        </BottomSheet>
      )}
    </div>
    </PullToRefresh>
  )
}
