import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { h } from 'preact'
import { render, act, waitFor, cleanup } from '@testing-library/preact'
import { useNotifications, type UseNotificationsResult } from './useNotifications'
import { apiFetch } from '../api'
import type { NotificationLogItem } from '../types'

vi.mock('../api', () => ({
  apiFetch: vi.fn(),
}))

const sampleUnread: NotificationLogItem = {
  id: 1,
  event: 'media_downloaded',
  title: 'Movie Ready',
  body: 'Dune is available',
  url: '/title/42',
  status: 'sent',
  deferred: false,
  read_at: null,
  created_at: '2026-12-26T10:00:00Z',
}

const sampleRead: NotificationLogItem = {
  id: 2,
  event: 'series_ended',
  title: 'Series Ended',
  body: 'Dark has ended',
  url: '/title/7',
  status: 'deferred',
  deferred: true,
  read_at: '2026-12-26T11:00:00Z',
  created_at: '2026-12-26T09:00:00Z',
}

function mountHook(enabled = true) {
  let latest!: UseNotificationsResult
  function Harness({ active }: { active: boolean }) {
    latest = useNotifications(active)
    return null
  }
  const rendered = render(h(Harness, { active: enabled }))
  return {
    get current() {
      return latest
    },
    rerender: (nextEnabled: boolean) => rendered.rerender(h(Harness, { active: nextEnabled })),
    unmount: rendered.unmount,
  }
}

describe('useNotifications', () => {
  beforeEach(() => {
    vi.resetAllMocks()
  })

  afterEach(() => {
    cleanup()
  })

  it('fetches notifications on mount when enabled and populates items and unreadCount', async () => {
    vi.mocked(apiFetch).mockResolvedValueOnce({
      items: [sampleUnread, sampleRead],
      unread_count: 1,
    })

    const hook = mountHook(true)

    await waitFor(() => {
      expect(hook.current.loading).toBe(false)
      expect(hook.current.items).toHaveLength(2)
    })

    expect(apiFetch).toHaveBeenCalledWith('/notifications?limit=50')
    expect(hook.current.unreadCount).toBe(1)
    expect(hook.current.error).toBeNull()
  })

  it('does not fetch when disabled and resets state when turned off', async () => {
    vi.mocked(apiFetch).mockResolvedValueOnce({
      items: [sampleUnread],
      unread_count: 1,
    })

    const hook = mountHook(false)
    await act(async () => {
      await Promise.resolve()
    })
    expect(apiFetch).not.toHaveBeenCalled()
    expect(hook.current.items).toEqual([])
    expect(hook.current.unreadCount).toBe(0)

    hook.rerender(true)
    await waitFor(() => {
      expect(hook.current.items).toHaveLength(1)
    })

    hook.rerender(false)
    expect(hook.current.items).toEqual([])
    expect(hook.current.unreadCount).toBe(0)
  })

  it('defensively handles bare array and undefined mock responses', async () => {
    vi.mocked(apiFetch)
      .mockResolvedValueOnce([sampleUnread, sampleRead])
      .mockResolvedValueOnce(undefined)

    const hook = mountHook(true)
    await waitFor(() => {
      expect(hook.current.items).toHaveLength(2)
      expect(hook.current.unreadCount).toBe(1)
    })

    await act(async () => {
      await hook.current.refresh()
    })
    expect(hook.current.items).toEqual([])
    expect(hook.current.unreadCount).toBe(0)
  })

  it('refreshes on notification.created and notification.read SSE events and ignores others', async () => {
    vi.mocked(apiFetch)
      .mockResolvedValueOnce({ items: [sampleUnread], unread_count: 1 })
      .mockResolvedValueOnce({ items: [sampleUnread, { ...sampleRead, id: 3, read_at: null }], unread_count: 2 })
      .mockResolvedValueOnce({ items: [{ ...sampleUnread, read_at: '2026-12-26T12:00:00Z' }], unread_count: 0 })

    const hook = mountHook(true)
    await waitFor(() => {
      expect(hook.current.unreadCount).toBe(1)
    })

    await act(async () => {
      window.dispatchEvent(new CustomEvent('trackarr:sse', { detail: { type: 'title.mutated', data: {} } }))
      await Promise.resolve()
    })
    expect(apiFetch).toHaveBeenCalledTimes(1)

    await act(async () => {
      window.dispatchEvent(new CustomEvent('trackarr:sse', { detail: { type: 'notification.created', data: { id: 3 } } }))
    })
    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledTimes(2)
      expect(hook.current.unreadCount).toBe(2)
    })

    await act(async () => {
      window.dispatchEvent(new CustomEvent('trackarr:sse', { detail: { type: 'notification.read', data: { all: true } } }))
    })
    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledTimes(3)
      expect(hook.current.unreadCount).toBe(0)
    })
  })

  it('marks a single notification read idempotently and skips already-read entries', async () => {
    vi.mocked(apiFetch)
      .mockResolvedValueOnce({ items: [sampleUnread, sampleRead], unread_count: 1 })
      .mockResolvedValueOnce({ unread_count: 0 })

    const hook = mountHook(true)
    await waitFor(() => {
      expect(hook.current.items).toHaveLength(2)
    })

    await act(async () => {
      await hook.current.markRead(sampleRead.id)
    })
    expect(apiFetch).toHaveBeenCalledTimes(1)

    await act(async () => {
      await hook.current.markRead(sampleUnread.id)
    })
    expect(apiFetch).toHaveBeenCalledWith('/notifications/1/read', { method: 'POST' })
    expect(hook.current.unreadCount).toBe(0)
    expect(hook.current.items.find((i) => i.id === 1)?.read_at).not.toBeNull()
  })

  it('marks all notifications read and skips when unreadCount is zero', async () => {
    vi.mocked(apiFetch)
      .mockResolvedValueOnce({ items: [sampleUnread], unread_count: 1 })
      .mockResolvedValueOnce({ unread_count: 0 })

    const hook = mountHook(true)
    await waitFor(() => {
      expect(hook.current.unreadCount).toBe(1)
    })

    await act(async () => {
      await hook.current.markAllRead()
    })
    expect(apiFetch).toHaveBeenCalledWith('/notifications/read-all', { method: 'POST' })
    expect(hook.current.unreadCount).toBe(0)
    expect(hook.current.items[0].read_at).not.toBeNull()
    expect(hook.current.markingAll).toBe(false)

    await act(async () => {
      await hook.current.markAllRead()
    })
    expect(apiFetch).toHaveBeenCalledTimes(2)
  })

  it('surfaces errors from initial fetch, markRead, and markAllRead', async () => {
    vi.mocked(apiFetch)
      .mockRejectedValueOnce(new Error('Network down'))
      .mockResolvedValueOnce({ items: [sampleUnread], unread_count: 1 })
      .mockRejectedValueOnce(new Error('Read failed'))
      .mockRejectedValueOnce(new Error('Mark all failed'))

    const hook = mountHook(true)
    await waitFor(() => {
      expect(hook.current.error).toBe('Network down')
    })

    await act(async () => {
      await hook.current.refresh()
    })
    expect(hook.current.error).toBeNull()

    await act(async () => {
      await hook.current.markRead(1)
    })
    expect(hook.current.error).toBe('Read failed')
    expect(hook.current.unreadCount).toBe(1)

    await act(async () => {
      await hook.current.markAllRead()
    })
    expect(hook.current.error).toBe('Mark all failed')
    expect(hook.current.markingAll).toBe(false)
  })
})
