import { useEffect, useMemo, useRef, useState } from 'preact/hooks'
import { route } from 'preact-router'
import { apiFetch } from '../api'
import { routeTo } from '../routes'
import { useTranslation } from '../i18n'
import { useUndo } from '../context/UndoContext'
import { getName, getStatusLabel, getTypeLabel } from '../utils'
import { applyTheme, THEMES, type ThemeId } from '../utils/theme'
import type { MatchResult, MatchStatus, PaginatedResponse, PersonSearchResult, Title, TitleName, TitleStatus, TitleType } from '../types'
import s from './CommandPalette.module.css'

interface CommandPaletteProps {
  open: boolean
  onClose: () => void
}

interface PaletteItem {
  id: string
  label: string
  subtitle?: string
  badge: string
  title?: Title
  run: () => void | Promise<void>
}

interface ResolvedUrlTitle {
  displayTitle: string
  names: TitleName[]
  year: number
  type: TitleType
  is_anime: boolean
  match_status: MatchStatus
  tmdb_id?: number
  imdb_id?: string
  anilist_id?: number
  tvdb_id?: number
}

function parseResolvedUrlTitle(res: MatchResult): ResolvedUrlTitle | null {
  const names = (res.names ?? []).filter((n) => n && typeof n.name === 'string' && n.name.trim().length > 0)
  const chosen = names.find((n) => n.is_primary) ?? names[0]
  if (!chosen) return null

  const yearMatch = typeof res.release_date === 'string' ? res.release_date.match(/^(\d{4})/) : null
  const year = yearMatch ? Number(yearMatch[1]) : 0

  return {
    displayTitle: chosen.name.trim(),
    names,
    year,
    type: res.type,
    is_anime: Boolean(res.is_anime),
    match_status: res.match_status,
    tmdb_id: res.tmdb_id && res.tmdb_id > 0 ? res.tmdb_id : undefined,
    imdb_id: res.imdb_id && res.imdb_id.trim() !== '' ? res.imdb_id.trim() : undefined,
    anilist_id: res.anilist_id && res.anilist_id > 0 ? res.anilist_id : undefined,
    tvdb_id: res.tvdb_id && res.tvdb_id > 0 ? res.tvdb_id : undefined,
  }
}

const URL_REGEX = /^https?:\/\/(www\.)?(imdb\.com|themoviedb\.org|anilist\.co)\//i

export function CommandPalette({ open, onClose }: CommandPaletteProps) {
  const { t } = useTranslation()
  const { showUndo } = useUndo()
  const inputRef = useRef<HTMLInputElement>(null)
  const [query, setQuery] = useState('')
  const [activeIndex, setActiveIndex] = useState(0)
  const [titles, setTitles] = useState<Title[]>([])
  const [people, setPeople] = useState<PersonSearchResult[]>([])
  const [actionTarget, setActionTarget] = useState<Title | null>(null)
  const [actionError, setActionError] = useState<string | null>(null)
  const [resolvedUrlTitle, setResolvedUrlTitle] = useState<ResolvedUrlTitle | null>(null)

  useEffect(() => {
    if (!open) {
      setQuery('')
      setTitles([])
      setPeople([])
      setActionTarget(null)
      setActionError(null)
      setResolvedUrlTitle(null)
      setActiveIndex(0)
      return
    }
    setTimeout(() => inputRef.current?.focus(), 20)
  }, [open])

  useEffect(() => {
    if (!open || actionTarget) return
    const q = query.trim()
    if (!q) {
      setTitles([])
      setPeople([])
      setResolvedUrlTitle(null)
      return
    }

    const controller = new AbortController()
    const timer = window.setTimeout(async () => {
      if (URL_REGEX.test(q)) {
        try {
          const res = await apiFetch<MatchResult>(`/titles/resolve?q=${encodeURIComponent(q)}`, {
            signal: controller.signal,
          })
          if (controller.signal.aborted) return
          setResolvedUrlTitle(parseResolvedUrlTitle(res))
        } catch {
          if (!controller.signal.aborted) setResolvedUrlTitle(null)
        }
        return
      }
      setResolvedUrlTitle(null)
      try {
        const [titlesRes, peopleRes] = await Promise.all([
          apiFetch<PaginatedResponse>(`/titles?search=${encodeURIComponent(q)}&limit=8`, { signal: controller.signal }),
          apiFetch<{ results: PersonSearchResult[] }>(`/people?search=${encodeURIComponent(q)}&limit=5`, { signal: controller.signal }).catch(() => ({ results: [] })),
        ])
        if (controller.signal.aborted) return
        setTitles(titlesRes.titles || [])
        setPeople(peopleRes.results || [])
        setActiveIndex(0)
      } catch {
        // ignore transient or aborted search errors
      }
    }, 150)

    return () => {
      window.clearTimeout(timer)
      controller.abort()
    }
  }, [query, open, actionTarget])

  const navItems: PaletteItem[] = useMemo(() => {
    const go = (path: string) => () => {
      onClose()
      route(path)
    }
    const themeLabels: Record<ThemeId, string> = {
      vault: t('palette.themeVault'),
      cyber: t('palette.themeCyber'),
      sunset: t('palette.themeSunset'),
      emerald: t('palette.themeEmerald'),
    }
    return [
      { id: 'nav-home', label: t('nav.collection'), badge: t('palette.badgeNav'), run: go(routeTo.home()) },
      { id: 'nav-calendar', label: t('nav.calendar'), badge: t('palette.badgeNav'), run: go(routeTo.calendar()) },
      { id: 'nav-releases', label: t('releases.title'), badge: t('palette.badgeNav'), run: go(routeTo.releases()) },
      { id: 'nav-stats', label: t('nav.stats'), badge: t('palette.badgeNav'), run: go(routeTo.stats()) },
      { id: 'nav-wrapped', label: t('palette.navWrapped'), badge: t('palette.badgeNav'), run: go(routeTo.wrapped()) },
      { id: 'nav-admin', label: t('nav.admin'), badge: t('palette.badgeNav'), run: go(routeTo.admin()) },
      { id: 'nav-jellyfin', label: t('palette.navAdminJellyfin'), badge: t('palette.badgeNav'), run: go(routeTo.adminJellyfin()) },
      { id: 'nav-audit', label: t('palette.navAdminAudit'), badge: t('palette.badgeNav'), run: go(routeTo.adminSeasonAudit()) },
      { id: 'nav-tasks', label: t('palette.navAdminTasks'), badge: t('palette.badgeNav'), run: go(routeTo.adminTasks()) },
      ...THEMES.map((th) => ({
        id: `theme-${th.id}`,
        label: themeLabels[th.id],
        badge: t('palette.badgeTheme'),
        run: () => {
          applyTheme(th.id)
          onClose()
        },
      })),
    ]
  }, [onClose, t])

  const items: PaletteItem[] = useMemo(() => {
    if (actionTarget) {
      const target = actionTarget
      const titleName = getName(target)
      const actions: PaletteItem[] = [
        {
          id: 'act-open',
          label: t('palette.actionOpen'),
          subtitle: titleName,
          badge: 'Enter',
          run: () => {
            onClose()
            route(routeTo.title(target.id))
          },
        },
      ]
      if (target.next_episode) {
        const nextEp = target.next_episode
        actions.push({
          id: 'act-next-ep',
          label: `${t('palette.actionNextEp')} (S${nextEp.season_number}E${nextEp.episode})`,
          subtitle: nextEp.name ?? undefined,
          badge: '+1',
          run: async () => {
            await apiFetch(`/titles/${target.id}/episodes/${nextEp.id}`, { method: 'PATCH' })
            showUndo({
              message: t('palette.actionNextEpDone', { ep: `S${nextEp.season_number}E${nextEp.episode}` }),
              onUndo: async () => {
                await apiFetch(`/titles/${target.id}/episodes/${nextEp.id}`, { method: 'PATCH' })
              },
            })
            onClose()
          },
        })
      }
      for (const st of ['watching', 'completed', 'plan_to_watch', 'dropped'] as TitleStatus[]) {
        actions.push({
          id: `act-status-${st}`,
          label: `${t('palette.actionSetStatus')}: ${getStatusLabel(st)}`,
          badge: t('palette.badgeStatus'),
          run: async () => {
            await apiFetch(`/titles/${target.id}`, {
              method: 'PATCH',
              body: JSON.stringify({ status: st }),
            })
            onClose()
          },
        })
      }
      return actions
    }

    const q = query.trim().toLowerCase()
    const out: PaletteItem[] = []

    if (resolvedUrlTitle) {
      out.push({
        id: 'url-add',
        label: t('palette.addResolved', { title: resolvedUrlTitle.displayTitle }),
        subtitle: resolvedUrlTitle.year > 0 ? String(resolvedUrlTitle.year) : undefined,
        badge: t('palette.badgeAdd'),
        run: async () => {
          const created = await apiFetch<Title>('/titles', {
            method: 'POST',
            body: JSON.stringify({
              names: resolvedUrlTitle.names,
              type: resolvedUrlTitle.type,
              is_anime: resolvedUrlTitle.is_anime,
              year: resolvedUrlTitle.year,
              status: 'plan_to_watch',
              match_status: resolvedUrlTitle.match_status,
              tmdb_id: resolvedUrlTitle.tmdb_id,
              imdb_id: resolvedUrlTitle.imdb_id,
              anilist_id: resolvedUrlTitle.anilist_id,
              tvdb_id: resolvedUrlTitle.tvdb_id,
            }),
          })
          onClose()
          route(routeTo.title(created.id))
        },
      })
    }

    for (const ti of titles) {
      const display = getName(ti)
      const statusText = getStatusLabel(ti.status)
      out.push({
        id: `title-${ti.id}`,
        label: display,
        subtitle: ti.year ? `${ti.year} · ${statusText}` : statusText,
        badge: getTypeLabel(ti.type),
        title: ti,
        run: () => {
          onClose()
          route(routeTo.title(ti.id))
        },
      })
    }

    for (const p of people) {
      out.push({
        id: `person-${p.name}`,
        label: p.name,
        subtitle: t('palette.personCredits', { count: p.title_count }),
        badge: t('palette.badgePerson'),
        run: () => {
          onClose()
          route(routeTo.person(p.name))
        },
      })
    }

    const filteredNav = q
      ? navItems.filter((n) => n.label.toLowerCase().includes(q))
      : navItems
    out.push(...filteredNav)
    return out
  }, [actionTarget, query, resolvedUrlTitle, titles, people, navItems, onClose, showUndo, t])

  if (!open) return null

  const executeItem = async (item: PaletteItem) => {
    setActionError(null)
    try {
      await item.run()
    } catch (err: unknown) {
      setActionError(err instanceof Error ? err.message : t('common.error'))
    }
  }

  const handleKeyDown = (e: KeyboardEvent) => {
    if (e.key === 'Escape') {
      e.preventDefault()
      if (actionTarget) {
        setActionTarget(null)
        setActiveIndex(0)
      } else {
        onClose()
      }
      return
    }
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      setActiveIndex((i) => (items.length ? (i + 1) % items.length : 0))
      return
    }
    if (e.key === 'ArrowUp') {
      e.preventDefault()
      setActiveIndex((i) => (items.length ? (i - 1 + items.length) % items.length : 0))
      return
    }
    if ((e.key === 'Tab' || e.key === 'ArrowRight') && !actionTarget) {
      const current = items[activeIndex]
      if (current?.title) {
        e.preventDefault()
        setActionTarget(current.title)
        setActiveIndex(0)
      }
      return
    }
    if (e.key === 'Enter') {
      const current = items[activeIndex]
      if (current) {
        e.preventDefault()
        void executeItem(current)
      }
    }
  }

  const activeItem = items[activeIndex]

  return (
    <div
      className={s.backdrop}
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose()
      }}
    >
      <div
        className={s.dialog}
        role="dialog"
        aria-modal="true"
        aria-label={t('palette.ariaLabel')}
        onKeyDown={handleKeyDown}
      >
        <div className={s.inputRow}>
          <input
            ref={inputRef}
            type="text"
            role="combobox"
            aria-expanded="true"
            aria-controls="command-palette-list"
            aria-activedescendant={activeItem ? `palette-item-${activeItem.id}` : undefined}
            value={query}
            onInput={(e) => setQuery((e.target as HTMLInputElement).value)}
            placeholder={actionTarget ? t('palette.actionsPlaceholder') : t('palette.placeholder')}
            className={s.input}
          />
          <span className={s.kbdHint}>Esc</span>
        </div>

        <div id="command-palette-list" role="listbox" className={s.list}>
          {actionError && (
            <div style={{ padding: '6px 12px', color: 'var(--status-crit)', fontSize: '12px' }}>
              ⚠️ {actionError}
            </div>
          )}
          {items.length === 0 ? (
            <div className={s.empty}>{t('palette.noResults')}</div>
          ) : (
            items.map((item, idx) => (
              <button
                key={item.id}
                id={`palette-item-${item.id}`}
                type="button"
                role="option"
                aria-selected={idx === activeIndex}
                className={`${s.item} ${idx === activeIndex ? s.itemActive : ''}`}
                onMouseEnter={() => setActiveIndex(idx)}
                onClick={() => void executeItem(item)}
              >
                <div className={s.itemLeft}>
                  <span className={s.itemTitle}>{item.label}</span>
                  {item.subtitle && <span className={s.itemSub}>{item.subtitle}</span>}
                </div>
                <span className={s.itemBadge}>{item.badge}</span>
              </button>
            ))
          )}
        </div>

        <div className={s.footer}>
          <span>{t('palette.footerHint')}</span>
          <span>Cmd+K / Ctrl+K</span>
        </div>
      </div>
    </div>
  )
}
