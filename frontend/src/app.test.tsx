import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, fireEvent, cleanup, act } from '@testing-library/preact'
import { route } from 'preact-router'
import { App } from './app'
import { setLocale } from './i18n'
import type { Title } from './types'

const mockTitleState = {
  filter: {},
  sort: { field: 'updated_at', order: 'desc' },
  setFilter: vi.fn(),
  setSort: vi.fn(),
  titles: [],
  _fetchGen: 0,
  fetchTitles: vi.fn(),
  invalidate: vi.fn(),
}

const mockSearchState = {
  query: '',
  results: [] as Title[],
  total: 0,
  hasMore: false,
  loading: false,
  loadingMore: false,
  error: null,
  searchOnTMDB: false,
  sort: { field: 'relevance', order: 'desc' },
  discoveryResults: [],
  loadingDiscovery: false,
  setDiscoveryResults: vi.fn(),
  setLoadingDiscovery: vi.fn(),
  search: vi.fn(),
  loadMore: vi.fn(),
  setQuery: vi.fn(),
  clear: vi.fn(),
  setSearchOnTMDB: vi.fn(),
  setSort: vi.fn(),
}

vi.mock('./store', async () => {
  const actual = await vi.importActual<typeof import('./store')>('./store')
  const useTitleStore = (sel?: (s: typeof mockTitleState) => unknown) =>
    sel ? sel(mockTitleState) : mockTitleState
  useTitleStore.getState = () => mockTitleState
  useTitleStore.setState = vi.fn()

  const useSearchStore = (sel?: (s: typeof mockSearchState) => unknown) =>
    sel ? sel(mockSearchState) : mockSearchState
  useSearchStore.getState = () => mockSearchState
  useSearchStore.setState = vi.fn()

  return { ...actual, useTitleStore, useSearchStore }
})

vi.mock('./api', () => ({
  apiFetch: vi.fn().mockResolvedValue([]),
  getTitleRecommendations: vi.fn().mockResolvedValue([]),
  getTrendingDiscovery: vi.fn().mockResolvedValue([]),
}))

vi.mock('./hooks/usePush', () => ({
  usePush: vi.fn(),
}))

vi.mock('./hooks/useServiceWorker', () => ({
  useServiceWorker: vi.fn(),
}))

vi.mock('./utils/badge', () => ({
  updateBadge: vi.fn(),
}))

describe('App navigation & filter drawer', () => {
  beforeEach(() => {
    setLocale('en')
    localStorage.clear()
    window.scrollTo = vi.fn()
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({
      json: () => Promise.resolve({}),
    }))
  })

  afterEach(() => {
    cleanup()
    localStorage.clear()
    vi.unstubAllGlobals()
  })

  it('closes filter drawer when navigating to another page and returning', async () => {
    window.history.pushState({}, '', '/search')
    const { container, getByTitle } = render(<App />)

    // Open filter drawer on /search
    const filterBtn = getByTitle('Filters')
    expect(filterBtn).toBeDefined()
    expect(filterBtn.getAttribute('aria-expanded')).toBe('false')

    await act(async () => {
      fireEvent.click(filterBtn)
    })

    expect(filterBtn.getAttribute('aria-expanded')).toBe('true')
    expect(container.querySelector('.drawerExpanded')).not.toBeNull()

    // Navigate away to coming-up page
    await act(async () => {
      route('/coming-up')
    })

    // Navigate back to search page
    await act(async () => {
      route('/search')
    })

    // Drawer should now be closed
    const filterBtnAfter = getByTitle('Filters')
    expect(filterBtnAfter.getAttribute('aria-expanded')).toBe('false')
    expect(container.querySelector('.drawerExpanded')).toBeNull()
    expect(container.querySelector('.drawerCollapsed')).not.toBeNull()
  })

  it('closes filter drawer when navigating from Search directly to Library', async () => {
    window.history.pushState({}, '', '/search')
    const { container, getByTitle } = render(<App />)

    // Open filter drawer on /search
    const filterBtn = getByTitle('Filters')
    await act(async () => {
      fireEvent.click(filterBtn)
    })
    expect(container.querySelector('.drawerExpanded')).not.toBeNull()

    // Navigate directly to Library /
    await act(async () => {
      route('/')
    })

    // On Library, drawer must be closed
    expect(container.querySelector('.drawerExpanded')).toBeNull()
    expect(container.querySelector('.drawerCollapsed')).not.toBeNull()

    // Navigate back to Search
    await act(async () => {
      route('/search')
    })
    expect(container.querySelector('.drawerExpanded')).toBeNull()
    expect(container.querySelector('.drawerCollapsed')).not.toBeNull()
  })

  it('closes filter drawer when navigating away from Library and returning', async () => {
    window.history.pushState({}, '', '/')
    const { container, getByText } = render(<App />)

    // Open filter drawer on Library
    const handleText = getByText('Filters')
    await act(async () => {
      fireEvent.click(handleText)
    })
    expect(container.querySelector('.drawerExpanded')).not.toBeNull()

    // Navigate away to Stats
    await act(async () => {
      route('/stats')
    })

    // Navigate back to Library
    await act(async () => {
      route('/')
    })

    // Drawer must be closed on return
    expect(container.querySelector('.drawerExpanded')).toBeNull()
    expect(container.querySelector('.drawerCollapsed')).not.toBeNull()
  })

  it('clears search store when navigating away from /search to another page', async () => {
    window.history.pushState({}, '', '/search')
    render(<App />)
    mockSearchState.clear.mockClear()

    // Navigate away to coming-up page
    await act(async () => {
      route('/coming-up')
    })

    expect(mockSearchState.clear).toHaveBeenCalledTimes(1)
  })

  it('preserves search store when navigating from /search to a title detail page and back', async () => {
    window.history.pushState({}, '', '/search')
    render(<App />)
    mockSearchState.clear.mockClear()

    // Navigate to title detail
    await act(async () => {
      route('/title/42')
    })
    expect(mockSearchState.clear).not.toHaveBeenCalled()

    // Navigate back to search (e.g. browser back button)
    await act(async () => {
      route('/search')
    })
    expect(mockSearchState.clear).not.toHaveBeenCalled()
  })

  it('preserves search store across multiple nested detail pages and back to /search', async () => {
    window.history.pushState({}, '', '/search')
    render(<App />)
    mockSearchState.clear.mockClear()

    // /search -> /title/42 -> /person/Nolan -> /title/43 -> /search
    await act(async () => {
      route('/title/42')
    })
    expect(mockSearchState.clear).not.toHaveBeenCalled()

    await act(async () => {
      route('/person/Christopher%20Nolan')
    })
    expect(mockSearchState.clear).not.toHaveBeenCalled()

    await act(async () => {
      route('/title/43')
    })
    expect(mockSearchState.clear).not.toHaveBeenCalled()

    await act(async () => {
      route('/search')
    })
    expect(mockSearchState.clear).not.toHaveBeenCalled()
  })

  it('clears search store when navigating from a detail page that came from search to a main section', async () => {
    window.history.pushState({}, '', '/search')
    render(<App />)
    mockSearchState.clear.mockClear()

    // /search -> /title/42
    await act(async () => {
      route('/title/42')
    })
    expect(mockSearchState.clear).not.toHaveBeenCalled()

    // Navigate to /coming-up
    await act(async () => {
      route('/coming-up')
    })
    expect(mockSearchState.clear).toHaveBeenCalledTimes(1)
  })

  it('clears search store when entering /search freshly from another main page', async () => {
    window.history.pushState({}, '', '/coming-up')
    render(<App />)
    mockSearchState.clear.mockClear()

    await act(async () => {
      route('/search')
    })

    expect(mockSearchState.clear).toHaveBeenCalledTimes(1)
  })

  it('clears search store and filters when clicking the Explore navbar button from a detail view', async () => {
    window.history.pushState({}, '', '/search')
    const { getAllByRole } = render(<App />)
    mockSearchState.clear.mockClear()

    // Browse to detail view from search
    await act(async () => {
      route('/title/42')
    })
    expect(mockSearchState.clear).not.toHaveBeenCalled()

    // Click the Explore tab in the navbar to start another search
    const exploreBtn = getAllByRole('button', { name: 'Explore' })[0]
    await act(async () => {
      fireEvent.click(exploreBtn)
    })

    expect(mockSearchState.clear).toHaveBeenCalledTimes(1)
  })

  it('clears search store and filters when clicking the Explore navbar button while already on /search', async () => {
    window.history.pushState({}, '', '/search')
    const { getAllByRole } = render(<App />)
    mockSearchState.clear.mockClear()

    const exploreBtn = getAllByRole('button', { name: 'Explore' })[0]
    await act(async () => {
      fireEvent.click(exploreBtn)
    })

    expect(mockSearchState.clear).toHaveBeenCalledTimes(1)
  })

  it('clears search store when exiting merge mode on /search', async () => {
    window.history.pushState({}, '', '/search?mergeSourceId=12&mergeSourceName=Frieren')
    render(<App />)
    mockSearchState.clear.mockClear()

    // Navigate to plain /search (e.g. clicking Explore tab)
    await act(async () => {
      route('/search')
    })

    expect(mockSearchState.clear).toHaveBeenCalledTimes(1)
  })

  it('does not clear search store when navigating between non-search pages', async () => {
    window.history.pushState({}, '', '/coming-up')
    render(<App />)
    mockSearchState.clear.mockClear()

    await act(async () => {
      route('/continue-watching')
    })

    expect(mockSearchState.clear).not.toHaveBeenCalled()
  })

  it('opens merge drawer and prevents redirection when clicking a search result in merge mode', async () => {
    window.history.pushState({}, '', '/search?mergeSourceId=12&mergeSourceName=Frieren')
    mockSearchState.query = 'Frieren'
    mockSearchState.results = [
      {
        id: 99,
        type: 'series',
        is_anime: true,
        year: 2023,
        status: 'watching',
        names: [{ name: 'Frieren Season 2', language: 'en', is_primary: true }],
      } as unknown as Title,
    ]

    const { getByText, queryByText } = render(<App />)

    const titleCard = getByText('Frieren Season 2')
    await act(async () => {
      fireEvent.click(titleCard)
    })

    expect(queryByText('Merge titles?')).not.toBeNull()
    expect(window.location.pathname).not.toBe('/title/99')
  })

  it('sets --live-playback-height on root when playback is active', async () => {
    const { apiFetch } = await import('./api')
    vi.mocked(apiFetch).mockImplementation((path: string) => {
      if (path === '/playback/active') {
        return Promise.resolve({
          title_id: 101,
          title_name: 'Breaking Bad',
          source: 'plex',
        })
      }
      return Promise.resolve([])
    })

    const { container, getByText } = render(<App />)
    await act(async () => {
      await Promise.resolve()
    })

    const root = container.firstElementChild as HTMLElement
    expect(root.style.getPropertyValue('--live-playback-height')).toBe('44px')
    expect(root.className).toMatch(/withPlayback/)
    expect(getByText('Breaking Bad')).not.toBeNull()
  })
})

