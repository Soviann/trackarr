import { useState, useEffect, useCallback, useRef } from 'preact/hooks'
import { apiFetch } from '../api'
import { getLocale, translate } from '../i18n'
import type { NotificationLogItem, NotificationsResponse } from '../types'
import type { TrackarrSSEDetail } from './useEventStream'

const DEFAULT_LIMIT = 50

function normalizeNotificationsResponse(data: unknown): { items: NotificationLogItem[]; unreadCount: number } {
  if (data && !Array.isArray(data) && typeof data === 'object') {
    const resp = data as Partial<NotificationsResponse>
    const items = Array.isArray(resp.items) ? resp.items : []
    const unreadCount =
      typeof resp.unread_count === 'number' && Number.isFinite(resp.unread_count)
        ? Math.max(0, resp.unread_count)
        : items.filter((item) => !item.read_at).length
    return { items, unreadCount }
  }
  if (Array.isArray(data)) {
    const items = data as NotificationLogItem[]
    return {
      items,
      unreadCount: items.filter((item) => !item.read_at).length,
    }
  }
  return { items: [], unreadCount: 0 }
}

export interface UseNotificationsResult {
  items: NotificationLogItem[]
  unreadCount: number
  loading: boolean
  error: string | null
  markingAll: boolean
  refresh: () => Promise<void>
  markRead: (id: number) => Promise<void>
  markAllRead: () => Promise<void>
}

export function useNotifications(enabled = true): UseNotificationsResult {
  const [items, setItems] = useState<NotificationLogItem[]>([])
  const [unreadCount, setUnreadCount] = useState(0)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [markingAll, setMarkingAll] = useState(false)

  const mountedRef = useRef(true)
  const loadedRef = useRef(false)
  const reqGenRef = useRef(0)
  const markingIdsRef = useRef<Set<number>>(new Set())
  const markingAllRef = useRef(false)
  const itemsRef = useRef<NotificationLogItem[]>([])
  itemsRef.current = items
  const unreadRef = useRef(0)
  unreadRef.current = unreadCount

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
    }
  }, [])

  const refresh = useCallback(async () => {
    if (!enabled) return
    const gen = ++reqGenRef.current
    if (!loadedRef.current) {
      setLoading(true)
    }
    try {
      const data = await apiFetch<NotificationsResponse | NotificationLogItem[] | undefined>(
        `/notifications?limit=${DEFAULT_LIMIT}`
      )
      if (!mountedRef.current || gen !== reqGenRef.current) return
      const normalized = normalizeNotificationsResponse(data)
      setItems(normalized.items)
      setUnreadCount(normalized.unreadCount)
      setError(null)
      loadedRef.current = true
    } catch (err: unknown) {
      if (!mountedRef.current || gen !== reqGenRef.current) return
      setError(err instanceof Error && err.message ? err.message : translate(getLocale(), 'notificationsCenter.loadError'))
    } finally {
      if (mountedRef.current && gen === reqGenRef.current) {
        setLoading(false)
      }
    }
  }, [enabled])

  useEffect(() => {
    if (!enabled) {
      reqGenRef.current += 1
      loadedRef.current = false
      setItems([])
      setUnreadCount(0)
      setLoading(false)
      setError(null)
      setMarkingAll(false)
      markingAllRef.current = false
      markingIdsRef.current.clear()
      return
    }

    void refresh()

    const onSSE = (ev: Event) => {
      const detail = (ev as CustomEvent<TrackarrSSEDetail>).detail
      if (!detail) return
      if (detail.type === 'notification.created' || detail.type === 'notification.read') {
        void refresh()
      }
    }

    window.addEventListener('trackarr:sse', onSSE)
    return () => {
      window.removeEventListener('trackarr:sse', onSSE)
    }
  }, [enabled, refresh])

  const markRead = useCallback(async (id: number) => {
    if (!enabled || !Number.isFinite(id) || id <= 0) return
    const existing = itemsRef.current.find((item) => item.id === id)
    if (existing?.read_at) return
    if (markingIdsRef.current.has(id)) return

    markingIdsRef.current.add(id)
    try {
      const res = await apiFetch<{ unread_count?: number }>(`/notifications/${id}/read`, {
        method: 'POST',
      })
      if (!mountedRef.current) return
      // Invalidate any older in-flight GET so it cannot restore an unread state.
      reqGenRef.current += 1
      const now = new Date().toISOString()
      setItems((prev) =>
        prev.map((item) => (item.id === id ? { ...item, read_at: item.read_at ?? now } : item))
      )
      setUnreadCount((prev) => {
        if (typeof res?.unread_count === 'number' && Number.isFinite(res.unread_count)) {
          return Math.max(0, res.unread_count)
        }
        return Math.max(0, prev - 1)
      })
      setError(null)
    } catch (err: unknown) {
      if (!mountedRef.current) return
      setError(err instanceof Error && err.message ? err.message : translate(getLocale(), 'notificationsCenter.loadError'))
    } finally {
      markingIdsRef.current.delete(id)
    }
  }, [enabled])

  const markAllRead = useCallback(async () => {
    if (!enabled || markingAllRef.current || unreadRef.current === 0) return
    markingAllRef.current = true
    setMarkingAll(true)
    try {
      await apiFetch<{ unread_count?: number }>('/notifications/read-all', {
        method: 'POST',
      })
      if (!mountedRef.current) return
      reqGenRef.current += 1
      const now = new Date().toISOString()
      setItems((prev) => prev.map((item) => ({ ...item, read_at: item.read_at ?? now })))
      setUnreadCount(0)
      setError(null)
    } catch (err: unknown) {
      if (!mountedRef.current) return
      setError(err instanceof Error && err.message ? err.message : translate(getLocale(), 'notificationsCenter.loadError'))
    } finally {
      markingAllRef.current = false
      if (mountedRef.current) {
        setMarkingAll(false)
      }
    }
  }, [enabled])

  return {
    items,
    unreadCount,
    loading,
    error,
    markingAll,
    refresh,
    markRead,
    markAllRead,
  }
}
