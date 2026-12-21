import { render, screen, waitFor, fireEvent, cleanup } from '@testing-library/preact'
import { vi, describe, it, expect, beforeEach, afterEach } from 'vitest'
import { route } from 'preact-router'
import { Add } from './Add'
import { apiFetch, getTrendingDiscovery } from '../api'
import { setLocale } from '../i18n'
import { setPreferredMetadataLanguage } from '../utils'
import type { TMDBDiscoveryItem, Title } from '../types'

vi.mock('../api', () => ({
  apiFetch: vi.fn(),
  getTrendingDiscovery: vi.fn(),
}))

vi.mock('preact-router', () => ({
  route: vi.fn(),
}))

const mockSearchStoreState = {
  query: '',
  setQuery: vi.fn(),
  setSearchOnTMDB: vi.fn(),
}

const mockInvalidate = vi.fn().mockResolvedValue(undefined)
const mockTitleStoreState = {
  invalidate: mockInvalidate,
}

vi.mock('../store', () => ({
  useSearchStore: Object.assign(
    (selector: (s: typeof mockSearchStoreState) => unknown) => selector(mockSearchStoreState),
    {
      getState: () => mockSearchStoreState,
    }
  ),
  useTitleStore: Object.assign(
    (selector: (s: typeof mockTitleStoreState) => unknown) => selector(mockTitleStoreState),
    {
      getState: () => mockTitleStoreState,
    }
  ),
}))

const mockShowUndo = vi.fn()
vi.mock('../context/UndoContext', () => ({
  useUndo: () => ({
    showUndo: mockShowUndo,
  }),
}))

const trendingMovieUnowned: TMDBDiscoveryItem = {
  tmdb_id: 693134,
  media_type: 'movie',
  type: 'movie',
  title: 'Dune: Part Two',
  original_title: 'Dune: Part Two',
  release_date: '2024-02-27',
  year: 2024,
  cover_url: 'https://image.tmdb.org/t/p/w500/dune2.jpg',
  overview: 'Paul Atreides unites with the Fremen.',
  vote_average: 8.3,
  popularity: 420.5,
  is_anime: false,
  in_library: false,
}

const trendingSeriesOwned: TMDBDiscoveryItem = {
  tmdb_id: 1396,
  media_type: 'tv',
  type: 'series',
  title: 'Breaking Bad',
  original_title: 'Breaking Bad',
  release_date: '2008-01-20',
  year: 2008,
  cover_url: 'https://image.tmdb.org/t/p/w500/bb.jpg',
  overview: 'A chemistry teacher turns to manufacturing.',
  vote_average: 8.9,
  popularity: 380.1,
  is_anime: false,
  in_library: true,
  local_title_id: 42,
  status: 'completed',
  my_rating: 10,
  imdb_id: 'tt0903747',
}

const trendingAnimeUnowned: TMDBDiscoveryItem = {
  tmdb_id: 209867,
  media_type: 'tv',
  type: 'series',
  title: 'Frieren',
  original_title: '葬送のフリーレン',
  release_date: '2023-09-29',
  year: 2023,
  cover_url: 'https://image.tmdb.org/t/p/w500/frieren.jpg',
  overview: 'An elven mage journeys after defeating the Demon King.',
  vote_average: 8.8,
  popularity: 310.2,
  is_anime: true,
  in_library: false,
}

describe('Add Page', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    setLocale('en')
    setPreferredMetadataLanguage('fr')
    window.history.pushState({}, '', '/add')
    vi.mocked(getTrendingDiscovery).mockResolvedValue([])
    mockInvalidate.mockResolvedValue(undefined)
  })

  afterEach(() => {
    cleanup()
    vi.useRealTimers()
    setLocale('en')
    window.history.pushState({}, '', '/add')
  })

  it('renders search input and fallback empty hint when trending returns empty', async () => {
    vi.mocked(getTrendingDiscovery).mockResolvedValueOnce([])

    render(<Add />)

    expect(screen.getByPlaceholderText('Title name or URL...')).not.toBeNull()
    expect(screen.getByRole('heading', { name: 'Trending this week' })).not.toBeNull()

    await waitFor(() => {
      expect(getTrendingDiscovery).toHaveBeenCalledWith('all', expect.any(AbortSignal))
      expect(screen.getByText('Add a title by name or URL')).not.toBeNull()
      expect(screen.getByText('Paste an IMDb, TVDB, or AniList link')).not.toBeNull()
    })

    // Media tabs remain available even on empty fallback
    const tablist = screen.getByRole('tablist', { name: 'Filter trending by media type' })
    expect(tablist).not.toBeNull()
    expect(screen.getByRole('tab', { name: 'All' }).getAttribute('aria-selected')).toBe('true')
    expect(screen.getByRole('tab', { name: 'Movies' }).getAttribute('aria-selected')).toBe('false')
    expect(screen.getByRole('tab', { name: 'Series' }).getAttribute('aria-selected')).toBe('false')
    expect(screen.getByRole('tab', { name: 'Anime' }).getAttribute('aria-selected')).toBe('false')
  })

  it('loads trending feed, switches All/Movies/Series/Anime tabs, and handles owned cards & hideInLibrary', async () => {
    vi.mocked(getTrendingDiscovery).mockImplementation(async (type = 'all') => {
      if (type === 'all') return [trendingMovieUnowned, trendingSeriesOwned]
      if (type === 'movie') return [trendingMovieUnowned]
      if (type === 'series') return [trendingSeriesOwned]
      if (type === 'anime') return [trendingAnimeUnowned]
      return []
    })

    render(<Add />)

    await waitFor(() => {
      expect(screen.getByText('Dune: Part Two')).not.toBeNull()
      expect(screen.getByText('Breaking Bad')).not.toBeNull()
    })

    // Owned card displays In Library ↗, StatusBadge, personal rating, ExternalLinks, and full-card link
    expect(screen.getByText('In Library ↗')).not.toBeNull()
    expect(screen.getByText('Completed')).not.toBeNull()
    expect(screen.getByText('★ 10/10')).not.toBeNull()
    expect(screen.getByLabelText('TMDB score 8.3')).not.toBeNull()

    const ownedLink = screen.getByRole('link', { name: 'Breaking Bad' })
    expect(ownedLink.getAttribute('href')).toBe('/title/42')
    fireEvent.click(ownedLink)
    expect(route).toHaveBeenCalledWith('/title/42')

    const tmdbLinks = screen.getAllByRole('link', { name: 'Open on TMDB' })
    expect(tmdbLinks).toHaveLength(2)
    expect(tmdbLinks[0].getAttribute('href')).toBe('https://www.themoviedb.org/movie/693134')
    expect(screen.getByRole('link', { name: 'Open on IMDb' }).getAttribute('href')).toBe(
      'https://www.imdb.com/title/tt0903747/'
    )

    // Hide items in library toggle filters owned card
    const hideBtn = screen.getByRole('button', { name: 'Hide items in library' })
    expect(hideBtn.getAttribute('aria-pressed')).toBe('false')
    fireEvent.click(hideBtn)
    expect(hideBtn.getAttribute('aria-pressed')).toBe('true')
    expect(screen.queryByText('Breaking Bad')).toBeNull()
    expect(screen.getByText('Dune: Part Two')).not.toBeNull()

    // Switch to Series tab while hideInLibrary=true -> all hidden notice
    const seriesTab = screen.getByRole('tab', { name: 'Series' })
    fireEvent.click(seriesTab)
    await waitFor(() => {
      expect(getTrendingDiscovery).toHaveBeenCalledWith('series', expect.any(AbortSignal))
      expect(
        screen.getByText('All trending titles in this category are already in your library')
      ).not.toBeNull()
    })
    expect(seriesTab.getAttribute('aria-selected')).toBe('true')

    // Uncheck hideInLibrary -> owned series reappears
    fireEvent.click(screen.getByRole('button', { name: 'Hide items in library' }))
    expect(screen.getByText('Breaking Bad')).not.toBeNull()

    // Switch to Movies and Anime tabs
    fireEvent.click(screen.getByRole('tab', { name: 'Movies' }))
    await waitFor(() => {
      expect(getTrendingDiscovery).toHaveBeenCalledWith('movie', expect.any(AbortSignal))
      expect(screen.getByText('Dune: Part Two')).not.toBeNull()
    })

    fireEvent.click(screen.getByRole('tab', { name: 'Anime' }))
    await waitFor(() => {
      expect(getTrendingDiscovery).toHaveBeenCalledWith('anime', expect.any(AbortSignal))
      expect(screen.getByText('Frieren')).not.toBeNull()
      expect(screen.getByText('Anime • 2023')).not.toBeNull()
    })
  })

  it('adds trending title via 1-tap + Watching and + Plan to Watch, invalidates store, and supports Undo', async () => {
    vi.mocked(getTrendingDiscovery).mockResolvedValueOnce([
      trendingMovieUnowned,
      trendingAnimeUnowned,
    ])

    const createdMovie: Title = {
      id: 901,
      type: 'movie',
      is_anime: false,
      year: 2024,
      cover_url: trendingMovieUnowned.cover_url,
      accent_hex: null,
      imdb_id: 'tt15239678',
      simkl_id: null,
      simkl_slug: null,
      anilist_id: null,
      tmdb_id: 693134,
      tvdb_id: null,
      my_rating: null,
      status: 'watching',
      series_status: null,
      match_status: 'confirmed',
      original_title: 'Dune: Part Two',
      match_source: null,
      overview: null,
      genres: null,
      runtime: null,
      total_watch_minutes: 0,
      tmdb_rating: 8.3,
      credits: null,
      anilist_rating: null,
      release_date: '2024-02-27',
      created_at: '',
      updated_at: '',
      names: [{ id: 1, title_id: 901, name: 'Dune: Part Two', language: 'fr', is_primary: true }],
      seasons: [],
    }

    vi.mocked(apiFetch).mockImplementation(async (path: string, init?: RequestInit) => {
      if (path === '/titles' && init?.method === 'POST') return createdMovie
      if (path === '/titles/901' && init?.method === 'DELETE') return undefined
      return {}
    })

    render(<Add />)

    await waitFor(() => {
      expect(screen.getByText('Dune: Part Two')).not.toBeNull()
    })

    // Click + Watching on the first trending card (Dune: Part Two)
    const watchingBtns = screen.getAllByRole('button', { name: '+ Watching' })
    fireEvent.click(watchingBtns[0])

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith(
        '/titles',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({
            type: 'movie',
            is_anime: false,
            year: 2024,
            status: 'watching',
            match_status: 'confirmed',
            names: [{ name: 'Dune: Part Two', language: 'fr', is_primary: true }],
            cover_url: 'https://image.tmdb.org/t/p/w500/dune2.jpg',
            tmdb_id: 693134,
          }),
        })
      )
    })

    expect(mockInvalidate).toHaveBeenCalled()
    expect(mockShowUndo).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Added "Dune: Part Two" to library',
        onUndo: expect.any(Function),
      })
    )

    // Card updates optimistically to owned with Watching status badge & full-card link
    await waitFor(() => {
      const ownedLink = screen.getByRole('link', { name: 'Dune: Part Two' })
      expect(ownedLink.getAttribute('href')).toBe('/title/901')
      expect(screen.getByText('In Library ↗')).not.toBeNull()
      expect(screen.getByText('Watching')).not.toBeNull()
    })

    // Execute Undo callback
    mockInvalidate.mockClear()
    const undoArg = mockShowUndo.mock.calls[0][0] as { onUndo: () => Promise<void> }
    await undoArg.onUndo()

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/titles/901', { method: 'DELETE' })
      expect(mockInvalidate).toHaveBeenCalled()
      expect(screen.queryByRole('link', { name: 'Dune: Part Two' })).toBeNull()
    })
  })

  it('surfaces trending fetch error with retry and surfaces add/undo errors cleanly', async () => {
    vi.mocked(getTrendingDiscovery)
      .mockRejectedValueOnce(new Error('TMDB unavailable'))
      .mockResolvedValueOnce([trendingMovieUnowned])

    const createdMovie: Title = {
      id: 905,
      type: 'movie',
      is_anime: false,
      year: 2024,
      cover_url: null,
      accent_hex: null,
      imdb_id: null,
      simkl_id: null,
      simkl_slug: null,
      anilist_id: null,
      tmdb_id: 693134,
      tvdb_id: null,
      my_rating: null,
      status: 'plan_to_watch',
      series_status: null,
      match_status: 'confirmed',
      original_title: 'Dune: Part Two',
      match_source: null,
      overview: null,
      genres: null,
      runtime: null,
      total_watch_minutes: 0,
      tmdb_rating: 8.3,
      credits: null,
      anilist_rating: null,
      release_date: null,
      created_at: '',
      updated_at: '',
      names: [{ id: 2, title_id: 905, name: 'Dune: Part Two', language: 'fr', is_primary: true }],
      seasons: [],
    }

    vi.mocked(apiFetch)
      .mockRejectedValueOnce(new Error('POST failed'))
      .mockResolvedValueOnce(createdMovie)
      .mockRejectedValueOnce(new Error('DELETE failed'))

    render(<Add />)

    const fetchAlert = await screen.findByRole('alert')
    expect(fetchAlert.textContent).toContain('TMDB unavailable')

    // Retry recovers and loads trending card
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    await waitFor(() => {
      expect(screen.getByText('Dune: Part Two')).not.toBeNull()
    })

    // 1-tap + Plan to Watch failure
    fireEvent.click(screen.getByRole('button', { name: '+ Plan to Watch' }))
    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain('Failed to add "Dune: Part Two"')
    })

    // 1-tap + Plan to Watch succeeds, then Undo fails
    fireEvent.click(screen.getByRole('button', { name: '+ Plan to Watch' }))
    await waitFor(() => expect(mockShowUndo).toHaveBeenCalledOnce())

    const undoArg = mockShowUndo.mock.calls[0][0] as { onUndo: () => Promise<void> }
    await undoArg.onUndo()

    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain('Failed to undo addition')
    })
    expect(screen.getByRole('link', { name: 'Dune: Part Two' })).not.toBeNull()
  })

  it('preserves URL detection banner and hides trending while searching, then restores trending on clear', async () => {
    vi.mocked(getTrendingDiscovery).mockResolvedValue([trendingMovieUnowned])

    render(<Add />)

    await waitFor(() => {
      expect(screen.getByText('Dune: Part Two')).not.toBeNull()
    })
    expect(getTrendingDiscovery).toHaveBeenCalledTimes(1)

    const input = screen.getByPlaceholderText('Title name or URL...')
    fireEvent.input(input, { target: { value: 'https://www.imdb.com/title/tt1375666/' } })

    expect(screen.getByText('IMDB URL detected')).not.toBeNull()
    expect(screen.getByRole('button', { name: 'Go' })).not.toBeNull()
    expect(screen.queryByRole('heading', { name: 'Trending this week' })).toBeNull()
    expect(screen.queryByText('Dune: Part Two')).toBeNull()

    // Clear restores trending feed
    fireEvent.click(screen.getByRole('button', { name: 'Clear' }))
    await waitFor(() => {
      expect(getTrendingDiscovery).toHaveBeenCalledTimes(2)
      expect(screen.getByRole('heading', { name: 'Trending this week' })).not.toBeNull()
    })
  })

  it('preserves share-target URL and name query params without triggering trending fetch', async () => {
    window.history.pushState(
      {},
      '',
      '/add?url=https%3A%2F%2Fwww.imdb.com%2Ftitle%2Ftt0133093%2F&title=The%20Matrix%20-%20IMDb'
    )

    render(<Add />)

    await waitFor(() => {
      expect(route).toHaveBeenCalledWith(
        '/admin/validate?q=https%3A%2F%2Fwww.imdb.com%2Ftitle%2Ftt0133093%2F&name=The%20Matrix'
      )
    })
    expect(getTrendingDiscovery).not.toHaveBeenCalled()
  })

  it('preserves share-target bare title param and runs live search without trending fetch', async () => {
    vi.useFakeTimers()
    window.history.pushState({}, '', '/add?title=The%20Matrix%20-%20IMDb')
    vi.mocked(apiFetch).mockImplementation((path: string) => {
      if (path.startsWith('/tmdb/search')) {
        return Promise.resolve([
          { id: 603, title: 'The Matrix', year: 1999, type: 'movie', poster_url: '/matrix.jpg' },
        ]) as never
      }
      if (path.startsWith('/anilist/search')) return Promise.resolve([]) as never
      if (path.startsWith('/titles?q=')) return Promise.resolve({ titles: [] }) as never
      return Promise.resolve({}) as never
    })

    render(<Add />)

    expect(mockSearchStoreState.setQuery).toHaveBeenCalledWith('The Matrix')
    expect(mockSearchStoreState.setSearchOnTMDB).toHaveBeenCalledWith(true)
    expect(getTrendingDiscovery).not.toHaveBeenCalled()

    vi.advanceTimersByTime(350)

    await waitFor(() => {
      expect(screen.getByText('The Matrix')).not.toBeNull()
    })
  })

  it('renders localized French copy for trending section and tabs', async () => {
    setLocale('fr')
    vi.mocked(getTrendingDiscovery).mockResolvedValueOnce([trendingMovieUnowned])

    render(<Add />)

    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Tendances de la semaine' })).not.toBeNull()
      expect(screen.getByRole('tab', { name: 'Tous' })).not.toBeNull()
      expect(screen.getByRole('tab', { name: 'Films' })).not.toBeNull()
      expect(screen.getByRole('tab', { name: 'Séries' })).not.toBeNull() // i18n-ignore
      expect(screen.getByRole('tab', { name: 'Animés' })).not.toBeNull() // i18n-ignore
      expect(screen.getByRole('button', { name: '+ À voir' })).not.toBeNull() // i18n-ignore
      expect(screen.getByRole('button', { name: '+ En cours' })).not.toBeNull()
    })
  })

  it('performs live debounced search across TMDB, AniList, and local titles', async () => {
    vi.useFakeTimers()
    vi.mocked(getTrendingDiscovery).mockResolvedValue([trendingMovieUnowned])
    vi.mocked(apiFetch).mockImplementation((path: string) => {
      if (path.startsWith('/tmdb/search')) {
        return Promise.resolve([
          { id: 101, title: 'Inception', year: 2010, type: 'movie', poster_url: '/inc.jpg', overview: 'Dreams' },
        ]) as never
      }
      if (path.startsWith('/anilist/search')) {
        return Promise.resolve([
          { id: 202, title: 'Attack on Titan', year: 2013, format: 'TV', poster_url: '/aot.jpg' },
        ]) as never
      }
      if (path.startsWith('/titles?q=')) {
        return Promise.resolve({
          titles: [
            { id: 55, names: [{ name: 'Inception', is_primary: true }], tmdb_id: 101, year: 2010 },
          ],
        }) as never
      }
      return Promise.resolve({}) as never
    })

    render(<Add />)

    const input = screen.getByPlaceholderText('Title name or URL...')
    fireEvent.input(input, { target: { value: 'Incep' } })

    // Trending hides immediately when typing query
    expect(screen.queryByRole('heading', { name: 'Trending this week' })).toBeNull()

    // Fast-forward debounce timer
    vi.advanceTimersByTime(350)

    await waitFor(() => {
      expect(screen.getByText('Inception')).not.toBeNull()
      expect(screen.getByText('Attack on Titan')).not.toBeNull()
    })

    // Inception has localTitleId: 55, so it should display In Library link and full card stretched link
    expect(screen.getByText('In Library ↗')).not.toBeNull()
    const inceptionCard = screen.getByText('Inception').closest('.resultCard')
    expect(inceptionCard).not.toBeNull()
    const cardLink = inceptionCard?.querySelector('a.stretchedLink')
    expect(cardLink?.getAttribute('href')).toBe('/title/55')

    // Attack on Titan is not in local library, so buttons + Plan to Watch & + Watching should appear
    expect(screen.getByText('+ Plan to Watch')).not.toBeNull()
    expect(screen.getByText('+ Watching')).not.toBeNull()

    // Filter chip should toggle hiding library items
    const hideBtn = screen.getByText('Hide items in library')
    expect(hideBtn.getAttribute('aria-pressed')).toBe('false')
    fireEvent.click(hideBtn)
    expect(hideBtn.getAttribute('aria-pressed')).toBe('true')

    expect(screen.queryByText('Inception')).toBeNull()
    expect(screen.getByText('Attack on Titan')).not.toBeNull()
  })

  it('adds search result title to library with 1-tap and triggers undo snackbar', async () => {
    vi.useFakeTimers()
    vi.mocked(getTrendingDiscovery).mockResolvedValue([])
    vi.mocked(apiFetch).mockImplementation((path: string, options?: RequestInit) => {
      if (path.startsWith('/tmdb/search')) {
        return Promise.resolve([
          { id: 999, title: 'Interstellar', year: 2014, type: 'movie', poster_url: '/inter.jpg' },
        ]) as never
      }
      if (path.startsWith('/anilist/search')) {
        return Promise.resolve([]) as never
      }
      if (path.startsWith('/titles?q=')) {
        return Promise.resolve({ titles: [] }) as never
      }
      if (path === '/titles' && options?.method === 'POST') {
        const body = JSON.parse(String(options.body))
        return Promise.resolve({
          id: 777,
          type: body.type,
          year: body.year,
          status: body.status,
          names: body.names,
        }) as never
      }
      return Promise.resolve({}) as never
    })

    render(<Add />)

    const input = screen.getByPlaceholderText('Title name or URL...')
    fireEvent.input(input, { target: { value: 'Interstellar' } })

    vi.advanceTimersByTime(350)

    await waitFor(() => {
      expect(screen.getByText('Interstellar')).not.toBeNull()
    })

    const planBtn = screen.getByText('+ Plan to Watch')
    fireEvent.click(planBtn)

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith(
        '/titles',
        expect.objectContaining({
          method: 'POST',
        })
      )
      expect(mockInvalidate).toHaveBeenCalled()
      expect(mockShowUndo).toHaveBeenCalledWith(
        expect.objectContaining({
          message: expect.stringContaining('Interstellar'),
        })
      )
      // Once added, the card shows In Library and renders stretchedLink
      expect(screen.getByText('In Library ↗')).not.toBeNull()
      const card = screen.getByText('Interstellar').closest('.resultCard')
      expect(card).not.toBeNull()
      const link = card?.querySelector('a.stretchedLink')
      expect(link?.getAttribute('href')).toBe('/title/777')
    })
  })

  it('opens and closes BatchImportSheet from the header Batch add button', async () => {
    vi.mocked(getTrendingDiscovery).mockResolvedValueOnce([])

    render(<Add />)

    const batchBtn = screen.getByRole('button', { name: 'Batch add' })
    expect(screen.queryByRole('dialog', { name: 'Batch add titles' })).toBeNull()

    fireEvent.click(batchBtn)
    expect(screen.getByRole('dialog', { name: 'Batch add titles' })).not.toBeNull()

    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(screen.queryByRole('dialog', { name: 'Batch add titles' })).toBeNull()
  })
})
