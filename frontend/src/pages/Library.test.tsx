import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, fireEvent, cleanup, act } from '@testing-library/preact'
import { Library } from './Library'
import { apiFetch } from '../api'
import { browserNav, setProxyAuthConfig } from '../utils/proxyAuth'
import type { Title } from '../types'

const createMockTitle = (id: number, name: string): Title => ({
  id,
  type: 'movie',
  is_anime: false,
  year: 2024,
  cover_url: null,
  accent_hex: null,
  imdb_id: null,
  simkl_id: null,
  simkl_slug: null,
  anilist_id: null,
  tmdb_id: null,
  tvdb_id: null,
  sonarr_id: null,
  sonarr_deleted_at: null,
  total_watch_minutes: 0,
  my_rating: null,
  status: 'plan_to_watch',
  series_status: null,
  match_status: 'confirmed',
  original_title: name,
  names: [{ id: id, title_id: id, name, language: 'en', is_primary: true }],
  match_source: null,
  overview: null,
  genres: null,
  runtime: null,
  tmdb_rating: null,
  credits: null,
  anilist_rating: null,
  release_date: '2024-01-01',
  seasons: [],
  created_at: '',
  updated_at: '',
})

const mockTitles = [
  createMockTitle(1, 'Movie One'),
  createMockTitle(2, 'Movie Two'),
  createMockTitle(3, 'Movie Three'),
]

const mockStoreState = {
  titles: mockTitles,
  total: 3,
  hasMore: false,
  counts: null,
  filter: {},
  loading: false,
  loadingMore: false,
  error: null,
  fetchTitles: vi.fn(),
  loadMore: vi.fn(),
  invalidate: vi.fn(),
  sort: { field: 'updated_at', order: 'desc' },
}

vi.mock('../store', async () => {
  const actual = await vi.importActual<typeof import('../store')>('../store')
  return {
    ...actual,
    useTitleStore: (sel?: (s: typeof mockStoreState) => unknown) =>
      sel ? sel(mockStoreState) : mockStoreState,
  }
})

vi.mock('../api', () => ({
  apiFetch: vi.fn().mockResolvedValue([]),
}))

vi.mock('../hooks/useApi', () => ({
  useApi: vi.fn().mockReturnValue({ data: null }),
}))

vi.mock('../hooks/useScrollRestoration', () => ({
  useScrollRestoration: vi.fn(),
}))

describe('Library desktop features', () => {
  beforeEach(() => {
    setProxyAuthConfig(false, '')
    mockStoreState.titles = mockTitles
    mockStoreState.total = 3
    mockStoreState.loading = false
  })

  afterEach(() => {
    setProxyAuthConfig(false, '')
    cleanup()
  })

  it('renders all titles in grid', () => {
    const { getByText } = render(<Library />)
    expect(getByText('Movie One')).toBeDefined()
    expect(getByText('Movie Two')).toBeDefined()
    expect(getByText('Movie Three')).toBeDefined()
  })

  it('supports Shift+Click for range selection and Escape to exit select mode', () => {
    const { getByText, queryByText } = render(<Library />)

    // Regular click on title 1 (sets lastClickedIdRef)
    const card1 = getByText('Movie One').closest('a')!
    fireEvent.click(card1)

    // Shift+Click on title 3 triggers range select from title 1 to title 3
    const card3 = getByText('Movie Three').closest('a')!
    fireEvent.click(card3, { shiftKey: true })

    // Bulk selection bar should appear showing "3 of 3"
    expect(getByText(/3 of 3/)).toBeDefined()

    // Press Escape to cancel selection mode
    fireEvent.keyDown(window, { key: 'Escape' })

    // Bulk selection bar is dismissed
    expect(queryByText(/3 of 3/)).toBeNull()
  })

  it('hides logout button in proxy mode when proxy_logout_url is empty and uses proxy_logout_url when set', () => {
    setProxyAuthConfig(true, '')
    const { queryByLabelText, rerender } = render(<Library />)
    expect(queryByLabelText('Logout')).toBeNull()

    setProxyAuthConfig(true, 'https://auth.example.com/oauth2/sign_out')
    rerender(<Library />)
    const logoutBtn = queryByLabelText('Logout')
    expect(logoutBtn).not.toBeNull()

    const assignSpy = vi.spyOn(browserNav, 'assign').mockImplementation(() => {})
    fireEvent.click(logoutBtn!)
    expect(assignSpy).toHaveBeenCalledWith('https://auth.example.com/oauth2/sign_out')
    assignSpy.mockRestore()
  })

  describe('SSE title.mutated debounce', () => {
    const dispatchSSE = (type: string, data: unknown = null) => {
      window.dispatchEvent(new CustomEvent('trackarr:sse', { detail: { type, data } }))
    }

    beforeEach(() => {
      vi.useFakeTimers()
      mockStoreState.invalidate.mockClear()
      vi.mocked(apiFetch).mockClear()
      vi.mocked(apiFetch).mockResolvedValue([])
    })

    afterEach(() => {
      vi.useRealTimers()
    })

    it('debounces a burst of title.mutated events to one invalidate and refreshes loaded strips after 500 ms', async () => {
      render(<Library />)
      await act(async () => {
        await Promise.resolve()
        await Promise.resolve()
      })

      expect(vi.mocked(apiFetch)).toHaveBeenCalledWith('/titles/continue-watching', expect.any(Object))
      expect(vi.mocked(apiFetch)).toHaveBeenCalledWith('/titles/upcoming', expect.any(Object))
      mockStoreState.invalidate.mockClear()
      vi.mocked(apiFetch).mockClear()

      act(() => {
        dispatchSSE('title.mutated', { title_id: 1 })
        vi.advanceTimersByTime(300)
        dispatchSSE('title.mutated', { title_id: 2 })
        vi.advanceTimersByTime(300)
        dispatchSSE('title.mutated', { bulk: true, count: 2 })
      })

      expect(mockStoreState.invalidate).not.toHaveBeenCalled()
      expect(apiFetch).not.toHaveBeenCalled()

      await act(async () => {
        vi.advanceTimersByTime(499)
      })
      expect(mockStoreState.invalidate).not.toHaveBeenCalled()

      await act(async () => {
        vi.advanceTimersByTime(1)
        await Promise.resolve()
      })

      expect(mockStoreState.invalidate).toHaveBeenCalledTimes(1)
      expect(vi.mocked(apiFetch)).toHaveBeenCalledTimes(2)
      expect(vi.mocked(apiFetch)).toHaveBeenCalledWith('/titles/continue-watching', expect.any(Object))
      expect(vi.mocked(apiFetch)).toHaveBeenCalledWith('/titles/upcoming', expect.any(Object))
    })

    it('ignores unrelated SSE events and does not force-fetch unloaded strips', async () => {
      let resolveCW!: (v: unknown[]) => void
      let resolveUp!: (v: unknown[]) => void
      vi.mocked(apiFetch).mockImplementation((path: string) => {
        if (path === '/titles/continue-watching') return new Promise(res => { resolveCW = res })
        if (path === '/titles/upcoming') return new Promise(res => { resolveUp = res })
        return Promise.resolve([])
      })

      render(<Library />)
      expect(vi.mocked(apiFetch)).toHaveBeenCalledTimes(2)
      mockStoreState.invalidate.mockClear()
      vi.mocked(apiFetch).mockClear()

      await act(async () => {
        dispatchSSE('counts.changed', { source: 'taskqueue' })
        vi.advanceTimersByTime(600)
      })
      expect(mockStoreState.invalidate).not.toHaveBeenCalled()
      expect(apiFetch).not.toHaveBeenCalled()

      await act(async () => {
        dispatchSSE('title.mutated', { title_id: 1 })
        vi.advanceTimersByTime(500)
      })
      expect(mockStoreState.invalidate).toHaveBeenCalledTimes(1)
      expect(apiFetch).not.toHaveBeenCalled()

      // Resolve initial promises cleanly so no dangling mocks linger
      await act(async () => {
        resolveCW([])
        resolveUp([])
        await Promise.resolve()
      })
    })

    it('clears pending debounce timer and listener on unmount', async () => {
      const { unmount } = render(<Library />)
      await act(async () => {
        await Promise.resolve()
      })
      mockStoreState.invalidate.mockClear()
      vi.mocked(apiFetch).mockClear()

      act(() => {
        dispatchSSE('title.mutated', { title_id: 1 })
        vi.advanceTimersByTime(250)
      })
      act(() => {
        unmount()
      })

      await act(async () => {
        vi.advanceTimersByTime(1000)
        dispatchSSE('title.mutated', { title_id: 2 })
        vi.advanceTimersByTime(1000)
      })

      expect(mockStoreState.invalidate).not.toHaveBeenCalled()
      expect(apiFetch).not.toHaveBeenCalled()
    })
  })
})
