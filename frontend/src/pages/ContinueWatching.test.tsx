import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, cleanup, act } from '@testing-library/preact'
import { ContinueWatching } from './ContinueWatching'
import { apiFetch } from '../api'
import { setLocale } from '../i18n'

vi.mock('../api', () => ({
  apiFetch: vi.fn(),
}))

vi.mock('../hooks/useScrollRestoration', () => ({
  useScrollRestoration: vi.fn(),
}))

vi.mock('../context/UndoContext', () => ({
  useUndo: () => ({
    showUndo: vi.fn(),
  }),
}))

const dispatchSSE = (type: string, data: unknown = null) => {
  window.dispatchEvent(new CustomEvent('trackarr:sse', { detail: { type, data } }))
}

describe('ContinueWatching SSE debounce', () => {
  beforeEach(() => {
    setLocale('en')
    vi.useFakeTimers()
    vi.mocked(apiFetch).mockReset()
    vi.mocked(apiFetch).mockResolvedValue([])
  })

  afterEach(() => {
    vi.useRealTimers()
    cleanup()
  })

  it('debounces a burst of title.mutated events into a single refetch after 500 ms', async () => {
    render(<ContinueWatching />)
    await act(async () => {
      await Promise.resolve()
    })

    expect(apiFetch).toHaveBeenCalledTimes(1)
    expect(apiFetch).toHaveBeenCalledWith('/titles/continue-watching', expect.any(Object))
    vi.mocked(apiFetch).mockClear()

    act(() => {
      dispatchSSE('title.mutated', { title_id: 1 })
      vi.advanceTimersByTime(300)
      dispatchSSE('title.mutated', { title_id: 2 })
      vi.advanceTimersByTime(499)
    })

    expect(apiFetch).not.toHaveBeenCalled()

    await act(async () => {
      vi.advanceTimersByTime(1)
      await Promise.resolve()
    })

    expect(apiFetch).toHaveBeenCalledTimes(1)
    expect(apiFetch).toHaveBeenCalledWith('/titles/continue-watching', expect.any(Object))
  })

  it('ignores non-title.mutated SSE events', async () => {
    render(<ContinueWatching />)
    await act(async () => {
      await Promise.resolve()
    })
    vi.mocked(apiFetch).mockClear()

    await act(async () => {
      dispatchSSE('playback.changed', { title_id: 1 })
      dispatchSSE('counts.changed', {})
      vi.advanceTimersByTime(1000)
    })

    expect(apiFetch).not.toHaveBeenCalled()
  })

  it('clears pending debounce timer and removes listener on unmount', async () => {
    const { unmount } = render(<ContinueWatching />)
    await act(async () => {
      await Promise.resolve()
    })
    vi.mocked(apiFetch).mockClear()

    act(() => {
      dispatchSSE('title.mutated', { title_id: 1 })
      vi.advanceTimersByTime(200)
    })
    act(() => {
      unmount()
    })

    await act(async () => {
      vi.advanceTimersByTime(1000)
      dispatchSSE('title.mutated', { title_id: 2 })
      vi.advanceTimersByTime(1000)
    })

    expect(apiFetch).not.toHaveBeenCalled()
  })
})
