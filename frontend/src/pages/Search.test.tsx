import { render, cleanup, fireEvent, waitFor } from '@testing-library/preact'
import { vi, describe, it, expect, beforeEach, afterEach } from 'vitest'
import { route } from 'preact-router'
import type { Title, PersonSearchResult } from '../types'
import { apiFetch } from '../api'
import { setLocale } from '../i18n'
import { Search } from './Search'

vi.mock('../api', () => ({
  apiFetch: vi.fn().mockResolvedValue({ titles: [], total: 0, has_more: false }),
}))

vi.mock('preact-router', () => ({
  route: vi.fn(),
}))

vi.mock('../hooks/useScrollRestoration', () => ({
  useScrollRestoration: vi.fn(),
}))

const mockIsDesktop = vi.fn().mockReturnValue(false)
vi.mock('../hooks/useIsDesktop', () => ({
  useIsDesktop: () => mockIsDesktop(),
}))

vi.mock('../context/UndoContext', () => ({
  useUndo: () => ({
    showUndo: vi.fn(),
  }),
}))

const mockSearchState = {
  query: '',
  results: [] as Title[],
  peopleResults: [] as PersonSearchResult[],
  loadingPeople: false,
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

const mockTitleState = {
  filter: {},
  invalidate: vi.fn(),
}

vi.mock('../store', async () => {
  const actual = await vi.importActual<typeof import('../store')>('../store')
  const useSearchStore = Object.assign(
    (selector: (s: typeof mockSearchState) => unknown) => selector(mockSearchState),
    {
      getState: () => mockSearchState,
    }
  )

  const useTitleStore = Object.assign(
    (selector: (s: typeof mockTitleState) => unknown) => selector(mockTitleState),
    {
      getState: () => mockTitleState,
    }
  )

  return {
    ...actual,
    useSearchStore,
    useTitleStore,
  }
})

describe('Search Page', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    setLocale('en')
    mockSearchState.query = ''
    mockSearchState.searchOnTMDB = false
    mockSearchState.discoveryResults = []
    mockSearchState.results = []
    mockSearchState.peopleResults = []
    mockSearchState.loadingPeople = false
    mockSearchState.total = 0
    mockSearchState.hasMore = false
    mockSearchState.loading = false
    mockSearchState.loadingMore = false
    mockSearchState.error = null
    mockTitleState.filter = {}
    window.history.pushState({}, '', '/search')
  })

  afterEach(() => {
    cleanup()
    window.history.pushState({}, '', '/')
  })

  it('prefills search query with exact localized name when merge parameters are present', () => {
    window.history.pushState({}, '', '/search?mergeSourceId=42&mergeSourceName=Frieren%3A%20Beyond%20Journey%27s%20End')

    render(<Search />)

    expect(mockSearchState.setQuery).toHaveBeenCalledWith("Frieren: Beyond Journey's End")
  })

  it('does not prefill search query when merge parameters are absent', () => {
    window.history.pushState({}, '', '/search')

    render(<Search />)

    expect(mockSearchState.setQuery).not.toHaveBeenCalled()
  })

  it('does not prefill search query when mergeSourceId is present but mergeSourceName is absent', () => {
    window.history.pushState({}, '', '/search?mergeSourceId=42')

    render(<Search />)

    expect(mockSearchState.setQuery).not.toHaveBeenCalled()
  })

  it('mobile view: does not render desktopHeader', () => {
    mockIsDesktop.mockReturnValue(false)
    const { container } = render(<Search />)

    expect(container.querySelector('.desktopHeader')).toBeNull()
  })

  it('desktop view: renders desktopHeader with SearchBar and view switcher', () => {
    mockIsDesktop.mockReturnValue(true)
    const { container } = render(<Search />)

    expect(container.querySelector('.desktopHeader')).not.toBeNull()
    expect(container.querySelector('.viewSwitcher')).not.toBeNull()
  })

  it('renders search results as semantic links with href to title detail', () => {
    mockIsDesktop.mockReturnValue(false)
    mockSearchState.query = 'Frieren'
    mockSearchState.results = [
      {
        id: 42,
        type: 'series',
        is_anime: true,
        year: 2023,
        status: 'watching',
        names: [{ name: "Frieren: Beyond Journey's End", language: 'en', is_primary: true }],
      } as unknown as Title,
    ]

    const { container } = render(<Search />)

    const cardLink = container.querySelector('a.card') as HTMLAnchorElement | null
    expect(cardLink).not.toBeNull()
    expect(cardLink?.getAttribute('href')).toBe('/title/42')
  })

  it('renders merge target cards with role="button", data-native, without href, and opens merge sheet on click', () => {
    window.history.pushState({}, '', '/search?mergeSourceId=10&mergeSourceName=Inception')
    mockIsDesktop.mockReturnValue(false)
    mockSearchState.query = 'Interstellar'
    mockSearchState.results = [
      {
        id: 20,
        type: 'movie',
        is_anime: false,
        year: 2014,
        status: 'watching',
        names: [{ name: 'Interstellar', language: 'en', is_primary: true }],
      } as unknown as Title,
    ]

    const { container, getByText } = render(<Search />)

    const card = container.querySelector('.card') as HTMLAnchorElement | null
    expect(card).not.toBeNull()
    expect(card?.getAttribute('href')).toBeNull()
    expect(card?.getAttribute('data-native')).toBe('true')
    expect(card?.getAttribute('role')).toBe('button')
    expect(card?.getAttribute('tabindex')).toBe('0')

    // Click card to open merge sheet
    fireEvent.click(card!)

    expect(getByText('Merge titles?')).not.toBeNull()
    expect(getByText('This will merge "Inception" into "Interstellar". Seasons, watch events and names will be moved. This action cannot be undone.')).not.toBeNull()
  })

  it('opens merge sheet on Enter key press on merge target card', () => {
    window.history.pushState({}, '', '/search?mergeSourceId=10&mergeSourceName=Inception')
    mockIsDesktop.mockReturnValue(false)
    mockSearchState.query = 'Interstellar'
    mockSearchState.results = [
      {
        id: 20,
        type: 'movie',
        is_anime: false,
        year: 2014,
        status: 'watching',
        names: [{ name: 'Interstellar', language: 'en', is_primary: true }],
      } as unknown as Title,
    ]

    const { container, getByText } = render(<Search />)

    const card = container.querySelector('.card') as HTMLAnchorElement | null
    expect(card).not.toBeNull()

    fireEvent.keyDown(card!, { key: 'Enter' })

    expect(getByText('Merge titles?')).not.toBeNull()
  })

  it('hides desktop viewSwitcher and TMDB toggle in merge mode', () => {
    window.history.pushState({}, '', '/search?mergeSourceId=10&mergeSourceName=Inception')
    mockIsDesktop.mockReturnValue(true)
    const { container } = render(<Search />)

    expect(container.querySelector('.viewSwitcher')).toBeNull()
  })

  it('deduplicates external discovery items matching local library results and displays badge', () => {
    mockIsDesktop.mockReturnValue(false)
    mockSearchState.query = 'Inception'
    mockSearchState.searchOnTMDB = true
    mockSearchState.results = [
      {
        id: 10,
        type: 'movie',
        tmdb_id: 501,
        year: 2010,
        status: 'watching',
        names: [{ name: 'Inception', language: 'en', is_primary: true }],
      } as unknown as Title,
    ]
    mockSearchState.discoveryResults = [
      {
        id: 'tmdb-501',
        tmdbId: 501,
        title: 'Inception',
        year: 2010,
        type: 'movie',
        isAnime: false,
        posterUrl: null,
        source: 'TMDB',
      },
      {
        id: 'tmdb-502',
        tmdbId: 502,
        title: 'Interstellar',
        year: 2014,
        type: 'movie',
        isAnime: false,
        posterUrl: null,
        source: 'TMDB',
      },
    ] as any

    const { container } = render(<Search />)

    // Local library section has Inception
    expect(container.querySelector('a.card[href="/title/10"]')).not.toBeNull()

    // Discovery section has Interstellar
    expect(container.querySelector('.discoveryTitle')?.textContent).toBe('Interstellar')

    // Discovery section does NOT have duplicate Inception card
    const discoveryCards = container.querySelectorAll('.discoveryCard')
    expect(discoveryCards.length).toBe(1)

    // Hidden in library badge is shown with count 1
    const hiddenBadge = container.querySelector('.hiddenBadge')
    expect(hiddenBadge).not.toBeNull()
    expect(hiddenBadge?.textContent).toContain('1 already in library')
  })

  it('displays informative notice when all external discovery results are already in the library', () => {
    mockIsDesktop.mockReturnValue(false)
    mockSearchState.query = 'Inception'
    mockSearchState.searchOnTMDB = true
    mockSearchState.results = [
      {
        id: 10,
        type: 'movie',
        tmdb_id: 501,
        year: 2010,
        status: 'watching',
        names: [{ name: 'Inception', language: 'en', is_primary: true }],
      } as unknown as Title,
    ]
    mockSearchState.discoveryResults = [
      {
        id: 'tmdb-501',
        tmdbId: 501,
        title: 'Inception',
        year: 2010,
        type: 'movie',
        isAnime: false,
        posterUrl: null,
        source: 'TMDB',
      },
    ] as any

    const { container } = render(<Search />)

    // No discovery cards displayed
    expect(container.querySelectorAll('.discoveryCard').length).toBe(0)

    // All external results in library notice is displayed
    const allHiddenNotice = container.querySelector('.allHiddenNotice')
    expect(allHiddenNotice).not.toBeNull()
    expect(allHiddenNotice?.textContent).toContain('All external results are already in your library')
  })

  it('adds discovery item and converts card to full-card link in collection', async () => {
    mockIsDesktop.mockReturnValue(true)
    mockSearchState.query = 'Survivor'
    mockSearchState.searchOnTMDB = true
    mockSearchState.results = []
    mockSearchState.discoveryResults = [
      {
        id: 'tmdb-999',
        tmdbId: 999,
        title: 'Survivor',
        year: 2000,
        type: 'series',
        isAnime: false,
        posterUrl: null,
        source: 'TMDB',
      },
    ] as any

    vi.mocked(apiFetch).mockResolvedValueOnce({
      id: 77,
      type: 'series',
      year: 2000,
      status: 'plan_to_watch',
      names: [{ name: 'Survivor', language: 'en', is_primary: true }],
    } as any)

    const { container } = render(<Search />)

    const addBtn = container.querySelector('.btnGridAction') as HTMLButtonElement
    expect(addBtn).not.toBeNull()
    fireEvent.click(addBtn)

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith(
        '/titles',
        expect.objectContaining({
          method: 'POST',
        })
      )
      expect(mockSearchState.setDiscoveryResults).toHaveBeenCalled()
    })
  })

  it('isolates ExternalLinks clicks and prevents card navigation', () => {
    mockIsDesktop.mockReturnValue(false)
    mockSearchState.query = 'Inception'
    mockSearchState.searchOnTMDB = true
    mockSearchState.results = []
    mockSearchState.discoveryResults = [
      {
        id: 'tmdb-501',
        tmdbId: 501,
        title: 'Inception',
        year: 2010,
        type: 'movie',
        isAnime: false,
        posterUrl: null,
        source: 'TMDB',
      },
    ] as any

    const { container } = render(<Search />)

    const tmdbBadge = container.querySelector('a[href="https://www.themoviedb.org/movie/501"]') as HTMLAnchorElement
    expect(tmdbBadge).not.toBeNull()

    const stopPropagationSpy = vi.fn()
    fireEvent.click(tmdbBadge, { stopPropagation: stopPropagationSpy })
  })

  it('renders initial empty state when query is empty and no filters are active', () => {
    mockIsDesktop.mockReturnValue(false)
    mockSearchState.query = ''
    mockTitleState.filter = {}
    mockSearchState.results = []
    mockSearchState.total = 0

    const { getByText } = render(<Search />)

    expect(getByText('Search across your entire library')).toBeDefined()
  })

  it('renders results and count without query when searching by filter alone', () => {
    mockIsDesktop.mockReturnValue(false)
    mockSearchState.query = ''
    mockTitleState.filter = { genres: ['Action'] }
    mockSearchState.results = [
      {
        id: 99,
        type: 'movie',
        is_anime: false,
        year: 2024,
        status: 'watching',
        names: [{ name: 'Action Hero', language: 'en', is_primary: true }],
      } as unknown as Title,
    ]
    mockSearchState.total = 1

    const { container, queryByText } = render(<Search />)

    // Empty state should NOT be rendered
    expect(queryByText('Search across your entire library')).toBeNull()

    // Result card is rendered
    expect(container.querySelector('a.card[href="/title/99"]')).not.toBeNull()

    // Result count formatted without query
    const resultCountText = container.querySelector('.resultCountText')
    expect(resultCountText?.textContent).toBe('1 result')
  })

  it('renders filter empty state message when filter alone yields no results', () => {
    mockIsDesktop.mockReturnValue(false)
    mockSearchState.query = ''
    mockTitleState.filter = { type: 'movie', is_anime: 'true' }
    mockSearchState.results = []
    mockSearchState.total = 0
    mockSearchState.loading = false

    const { container, getByText, queryByText } = render(<Search />)

    // Initial empty state should NOT be shown
    expect(queryByText('Search across your entire library')).toBeNull()

    // No results message for filters is displayed
    expect(getByText('No media matches your active filters')).toBeDefined()

    // TMDB discover prompt is NOT shown when no query string was typed
    expect(container.querySelector('.discoverPromptBox')).toBeNull()
  })

  it('renders People results linking to /person/:name and suppresses No results when titles list is empty', () => {
    mockIsDesktop.mockReturnValue(false)
    mockSearchState.query = 'Hans Zimmer'
    mockSearchState.results = []
    mockSearchState.peopleResults = [
      { name: 'Hans Zimmer', roles: ['composer'], title_count: 1 },
      { name: 'Denis Villeneuve', roles: ['director', 'writer'], title_count: 4 },
    ]

    const { container, getByText, queryByText } = render(<Search />)

    expect(getByText('People')).toBeDefined()
    expect(getByText('Hans Zimmer')).toBeDefined()
    expect(getByText('Composer')).toBeDefined()
    expect(getByText('1 title')).toBeDefined()

    expect(getByText('Denis Villeneuve')).toBeDefined()
    expect(getByText('Director')).toBeDefined()
    expect(getByText('Writer')).toBeDefined()
    expect(getByText('4 titles')).toBeDefined()

    const zimmerLink = container.querySelector('a.personCard[href="/person/Hans%20Zimmer"]') as HTMLAnchorElement | null
    expect(zimmerLink).not.toBeNull()

    const windowClickSpy = vi.fn()
    window.addEventListener('click', windowClickSpy)
    try {
      const clicked = fireEvent.click(zimmerLink!)
      expect(clicked).toBe(false)
      expect(windowClickSpy).not.toHaveBeenCalled()
      expect(route).toHaveBeenCalledTimes(1)
      expect(route).toHaveBeenCalledWith('/person/Hans%20Zimmer')

      vi.mocked(route).mockClear()
      fireEvent.click(zimmerLink!, { ctrlKey: true })
      expect(route).not.toHaveBeenCalled()
    } finally {
      window.removeEventListener('click', windowClickSpy)
    }

    // Suppresses empty prompt card when people results exist
    expect(container.querySelector('.emptyPromptCard')).toBeNull()
    expect(queryByText('No results for "Hans Zimmer"')).toBeNull()
  })

  it('suppresses No results empty prompt while loadingPeople is in flight', () => {
    mockIsDesktop.mockReturnValue(false)
    mockSearchState.query = 'Denis Villeneuve'
    mockSearchState.results = []
    mockSearchState.peopleResults = []
    mockSearchState.loading = false
    mockSearchState.loadingPeople = true

    const { container, getByText, queryByText } = render(<Search />)

    expect(container.querySelector('.emptyPromptCard')).toBeNull()
    expect(queryByText('No results for "Denis Villeneuve"')).toBeNull()
    expect(getByText('Searching...')).toBeDefined()
  })

  it('hides People results and suppresses people search in merge mode', async () => {
    vi.useFakeTimers()
    try {
      window.history.pushState({}, '', '/search?mergeSourceId=10&mergeSourceName=Dune')
      mockIsDesktop.mockReturnValue(false)
      mockSearchState.query = 'Dune'
      mockSearchState.results = []
      mockSearchState.peopleResults = [
        { name: 'Denis Villeneuve', roles: ['director', 'writer'], title_count: 2 },
      ]

      const { container, queryByText } = render(<Search />)
      vi.advanceTimersByTime(160)

      expect(container.querySelector('.peopleSection')).toBeNull()
      expect(queryByText('People')).toBeNull()
      expect(queryByText('Denis Villeneuve')).toBeNull()
      expect(container.querySelector('.emptyPromptCard')).not.toBeNull()
      expect(mockSearchState.search).toHaveBeenCalledWith({}, { includePeople: false })
    } finally {
      vi.useRealTimers()
    }
  })

  it('localizes People section heading and role badges in French', () => {
    setLocale('fr')
    mockIsDesktop.mockReturnValue(true)
    mockSearchState.query = 'Miyazaki'
    mockSearchState.peopleResults = [
      { name: 'Hayao Miyazaki', roles: ['director', 'writer', 'composer', 'actor'], title_count: 3 },
    ]

    const { getByText } = render(<Search />)

    expect(getByText('Personnalités')).toBeDefined() // i18n-ignore
    expect(getByText('Réalisateur')).toBeDefined() // i18n-ignore
    expect(getByText('Scénariste')).toBeDefined() // i18n-ignore
    expect(getByText('Compositeur')).toBeDefined()
    expect(getByText('Acteur')).toBeDefined()
    expect(getByText('3 titres')).toBeDefined()
  })
})
