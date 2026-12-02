import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, waitFor, cleanup, within } from '@testing-library/preact'
import { PersonTitles } from './PersonTitles'
import { apiFetch } from '../api'
import { setLocale } from '../i18n'
import { setPreferredMetadataLanguage } from '../utils'
import type { PersonRadarResponse, Title } from '../types'

const mockInvalidate = vi.fn().mockResolvedValue(undefined)
const mockShowUndo = vi.fn()

vi.mock('../api', () => ({
  apiFetch: vi.fn(),
}))

vi.mock('../hooks/useScrollRestoration', () => ({
  useScrollRestoration: vi.fn(),
}))

vi.mock('../store', () => ({
  useTitleStore: (
    selector: (s: { sort: { field: string }; invalidate: typeof mockInvalidate }) => unknown
  ) => selector({ sort: { field: 'release_date' }, invalidate: mockInvalidate }),
}))

vi.mock('../context/UndoContext', () => ({
  useUndo: () => ({
    showUndo: mockShowUndo,
  }),
}))

function makeTitle(overrides: Partial<Title> = {}): Title {
  return {
    id: 1,
    type: 'movie',
    is_anime: false,
    year: 2021,
    cover_url: null,
    accent_hex: null,
    imdb_id: null,
    simkl_id: null,
    simkl_slug: null,
    anilist_id: null,
    tmdb_id: 438631,
    tvdb_id: null,
    radarr_id: null,
    sonarr_id: null,
    my_rating: 9,
    status: 'completed',
    series_status: null,
    match_status: 'confirmed',
    original_title: 'Dune',
    match_source: null,
    overview: null,
    genres: ['Sci-Fi'],
    runtime: 155,
    total_watch_minutes: 155,
    tmdb_rating: 8.0,
    credits: null,
    anilist_rating: null,
    release_date: '2021-10-22',
    created_at: '2024-01-01T00:00:00Z',
    updated_at: '2024-01-01T00:00:00Z',
    names: [{ id: 1, title_id: 1, name: 'Dune', language: 'en', is_primary: true }],
    seasons: [],
    ...overrides,
  }
}

function makeRadar(overrides: Partial<PersonRadarResponse> = {}): PersonRadarResponse {
  return {
    query: 'Denis Villeneuve',
    person: {
      tmdb_id: 137427,
      name: 'Denis Villeneuve',
      biography: 'Canadian filmmaker known for Arrival, Blade Runner 2049, and Dune.',
      birthday: '1967-10-03',
      place_of_birth: 'Trois-Rivieres, Quebec, Canada',
      known_for_department: 'Directing',
      imdb_id: 'nm0898288',
      profile_url: 'https://image.tmdb.org/t/p/w500/profile.jpg',
    },
    tmdb_configured: true,
    tmdb_available: true,
    stats: {
      total_works: 2,
      owned_count: 1,
      completed_count: 1,
      completion_pct: 50,
      rated_count: 1,
      average_rating: 9,
    },
    collection: [
      {
        title: makeTitle(),
        roles: ['director'],
        vote_average: 7.8,
        popularity: 85.4,
        release_date: '2021-10-22',
      },
    ],
    missing: [
      {
        tmdb_id: 329865,
        media_type: 'movie',
        type: 'movie',
        title: 'Arrival',
        original_title: 'Arrival',
        release_date: '2016-11-11',
        year: 2016,
        cover_url: 'https://image.tmdb.org/t/p/w500/arrival.jpg',
        overview: 'Linguist works with military.',
        vote_average: 7.6,
        popularity: 50.2,
        is_anime: false,
        roles: ['director'],
      },
    ],
    ...overrides,
  }
}

describe('PersonTitles (Filmography Radar)', () => {
  beforeEach(() => {
    setLocale('en')
    setPreferredMetadataLanguage('fr')
    vi.resetAllMocks()
    mockInvalidate.mockResolvedValue(undefined)
    window.history.replaceState({}, '', '/person/Denis%20Villeneuve')
  })

  afterEach(() => {
    setLocale('en')
    setPreferredMetadataLanguage('fr')
    vi.restoreAllMocks()
    cleanup()
  })

  it('fetches /person/{name} and renders hero profile, gauge, avg rating, collection and missing works', async () => {
    vi.mocked(apiFetch).mockResolvedValue(makeRadar())

    render(<PersonTitles name="Denis Villeneuve" />)

    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Denis Villeneuve' })).toBeTruthy()
    })

    expect(apiFetch).toHaveBeenCalledWith(
      '/person/Denis%20Villeneuve',
      expect.objectContaining({ signal: expect.any(AbortSignal) })
    )

    // Portrait & metadata
    const portrait = screen.getByAltText('Denis Villeneuve portrait') as HTMLImageElement
    expect(portrait.src).toContain('/profile.jpg')
    expect(screen.getByText('Known for: Directing')).toBeTruthy()
    expect(screen.getByText(/Trois-Rivieres/)).toBeTruthy()

    // External profile links
    const tmdbProfile = screen.getByRole('link', { name: 'TMDB ↗' })
    expect(tmdbProfile.getAttribute('href')).toBe('https://www.themoviedb.org/person/137427')
    expect(tmdbProfile.getAttribute('target')).toBe('_blank')
    expect(tmdbProfile.getAttribute('rel')).toBe('noopener noreferrer')

    const imdbProfile = screen.getByRole('link', { name: 'IMDb ↗' })
    expect(imdbProfile.getAttribute('href')).toBe('https://www.imdb.com/name/nm0898288/')
    expect(imdbProfile.getAttribute('target')).toBe('_blank')

    // Biography toggle
    const bioBtn = screen.getByRole('button', { name: 'Read biography' })
    expect(bioBtn.getAttribute('aria-expanded')).toBe('false')
    fireEvent.click(bioBtn)
    expect(screen.getByText(/Canadian filmmaker/)).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Hide biography' }).getAttribute('aria-expanded')).toBe('true')

    // Completion gauge & average rating
    const progress = screen.getByRole('progressbar')
    expect(progress.getAttribute('aria-valuenow')).toBe('50')
    expect(screen.getByText('50%')).toBeTruthy()
    expect(screen.getByText('1 / 2 seen')).toBeTruthy()
    expect(screen.getByText('1 in collection')).toBeTruthy()
    expect(screen.getAllByText('★ 9/10').length).toBeGreaterThanOrEqual(2)
    expect(screen.getByText('1 rated title')).toBeTruthy()

    // Section 1: In My Collection
    const collectionSection = screen.getByRole('region', { name: 'In My Collection' })
    expect(within(collectionSection).getByText('Dune')).toBeTruthy()
    expect(within(collectionSection).getByText('★ 9/10')).toBeTruthy()

    // Section 2: Missing to Discover
    const missingSection = screen.getByRole('region', { name: 'Missing to Discover' })
    expect(within(missingSection).getByText('Arrival')).toBeTruthy()
    expect(within(missingSection).getByText('2016')).toBeTruthy()
    expect(within(missingSection).getByText('★ 7.6')).toBeTruthy()
    expect(within(missingSection).getByRole('button', { name: '+ Plan to Watch' })).toBeTruthy()
    expect(within(missingSection).getByRole('button', { name: 'Add and send "Arrival" to Radarr' })).toBeTruthy()

    const arrivalTmdb = within(missingSection).getByRole('link', { name: 'Open on TMDB' })
    expect(arrivalTmdb.getAttribute('href')).toBe('https://www.themoviedb.org/movie/329865')
    expect(arrivalTmdb.getAttribute('target')).toBe('_blank')
    expect(arrivalTmdb.getAttribute('rel')).toBe('noopener noreferrer')
  })

  it('handles portrait onError fallback and null profile_url / null average_rating cleanly', async () => {
    const radar = makeRadar({
      person: {
        tmdb_id: 1,
        name: 'Indie Artist',
        profile_url: 'https://image.tmdb.org/t/p/w500/broken.jpg',
      },
      stats: {
        total_works: 1,
        owned_count: 1,
        completed_count: 0,
        completion_pct: 0,
        rated_count: 0,
        average_rating: null,
      },
      collection: [{ title: makeTitle({ my_rating: null, status: 'plan_to_watch' }), roles: ['actor'] }],
      missing: [],
    })
    vi.mocked(apiFetch).mockResolvedValue(radar)

    render(<PersonTitles name="Indie Artist" />)

    const img = await screen.findByAltText('Indie Artist portrait')
    fireEvent.error(img)

    await waitFor(() => {
      expect(screen.queryByAltText('Indie Artist portrait')).toBeNull()
    })
    expect(screen.getByText('—')).toBeTruthy()
    expect(screen.getByText('0 rated titles')).toBeTruthy()
  })

  it('initializes role from url / window.location.search, handles dynamic Crew pill, and syncs via replaceState', async () => {
    const radar = makeRadar({
      collection: [
        {
          title: makeTitle({ id: 1, names: [{ id: 1, title_id: 1, name: 'Dune', language: 'en', is_primary: true }] }),
          roles: ['director', 'writer'],
        },
      ],
      missing: [
        {
          tmdb_id: 500,
          media_type: 'movie',
          type: 'movie',
          title: 'Prisoners',
          year: 2013,
          cover_url: null,
          vote_average: 8.1,
          popularity: 30,
          is_anime: false,
          roles: ['crew'],
          jobs: ['Executive Producer'],
        },
      ],
    })
    vi.mocked(apiFetch).mockResolvedValue(radar)

    window.history.replaceState({}, '', '/person/Denis%20Villeneuve?role=CREW')
    const replaceSpy = vi.spyOn(window.history, 'replaceState')
    const pushSpy = vi.spyOn(window.history, 'pushState')

    render(<PersonTitles name="Denis Villeneuve" />)

    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Crew' }).getAttribute('aria-pressed')).toBe('true')
    })

    // Only Crew missing item is shown when ?role=crew is active
    const collectionSection = screen.getByRole('region', { name: 'In My Collection' })
    expect(within(collectionSection).getByText('No titles in your collection for this role.')).toBeTruthy()
    const missingSection = screen.getByRole('region', { name: 'Missing to Discover' })
    expect(within(missingSection).getByText('Prisoners')).toBeTruthy()
    expect(within(missingSection).getByText('Executive Producer')).toBeTruthy()

    // Switch to Writer via pill click -> replaceState without pushState
    fireEvent.click(screen.getByRole('button', { name: 'Writer' }))
    expect(replaceSpy).toHaveBeenCalledWith(window.history.state, '', '/person/Denis%20Villeneuve?role=writer')
    expect(pushSpy).not.toHaveBeenCalled()
    expect(within(collectionSection).getByText('Dune')).toBeTruthy()
    expect(within(missingSection).getByText('No missing works for this role.')).toBeTruthy()

    // Switch back to All -> omits ?role=
    fireEvent.click(screen.getByRole('button', { name: 'All' }))
    expect(replaceSpy).toHaveBeenLastCalledWith(window.history.state, '', '/person/Denis%20Villeneuve')

    // Invalid URL role falls back to All, and Crew pill is omitted when no crew credits exist
    cleanup()
    vi.mocked(apiFetch).mockResolvedValue(makeRadar())
    render(
      <PersonTitles name="Denis Villeneuve" url="/person/Denis%20Villeneuve?role=invalid" />
    )
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'All' }).getAttribute('aria-pressed')).toBe('true')
    })
    expect(screen.queryByRole('button', { name: 'Crew' })).toBeNull()
  })

  it('sorts both sections across all 5 sort modes while keeping undated works last', async () => {
    const radar = makeRadar({
      collection: [
        {
          title: makeTitle({
            id: 1,
            year: 2010,
            release_date: '2010-09-03',
            tmdb_rating: 8.3,
            names: [{ id: 1, title_id: 1, name: 'Incendies', language: 'en', is_primary: true }],
          }),
          roles: ['director'],
          vote_average: 8.3,
          popularity: 20,
          release_date: '2010-09-03',
        },
        {
          title: makeTitle({
            id: 2,
            year: 0,
            release_date: null,
            tmdb_rating: 0,
            names: [{ id: 2, title_id: 2, name: 'Alpha Undated', language: 'en', is_primary: true }],
          }),
          roles: ['director'],
          vote_average: 0,
          popularity: 5,
        },
        {
          title: makeTitle({
            id: 3,
            year: 2024,
            release_date: '2024-03-01',
            tmdb_rating: 8.2,
            names: [{ id: 3, title_id: 3, name: 'Dune: Part Two', language: 'en', is_primary: true }],
          }),
          roles: ['director'],
          vote_average: 8.2,
          popularity: 120,
          release_date: '2024-03-01',
        },
      ],
      missing: [
        {
          tmdb_id: 101,
          media_type: 'movie',
          type: 'movie',
          title: 'Zebra Future',
          year: 0,
          cover_url: null,
          vote_average: 0,
          popularity: 1,
          is_anime: false,
          roles: ['director'],
        },
        {
          tmdb_id: 102,
          media_type: 'movie',
          type: 'movie',
          title: 'Polytechnique',
          year: 2009,
          release_date: '2009-02-06',
          cover_url: null,
          vote_average: 7.2,
          popularity: 15,
          is_anime: false,
          roles: ['director'],
        },
        {
          tmdb_id: 103,
          media_type: 'movie',
          type: 'movie',
          title: 'Blade Runner 2049',
          year: 2017,
          release_date: '2017-10-06',
          cover_url: null,
          vote_average: 7.6,
          popularity: 95,
          is_anime: false,
          roles: ['director'],
        },
      ],
    })
    vi.mocked(apiFetch).mockResolvedValue(radar)

    render(<PersonTitles name="Denis Villeneuve" />)

    await waitFor(() => {
      expect(screen.getByLabelText('Sort filmography')).toBeTruthy()
    })

    const getCollectionOrder = () =>
      Array.from(
        screen.getByRole('region', { name: 'In My Collection' }).querySelectorAll('a[href^="/title/"]')
      ).map((el) => el.getAttribute('href'))

    const getMissingOrder = () =>
      Array.from(
        screen.getByRole('region', { name: 'Missing to Discover' }).querySelectorAll('h3')
      ).map((el) => el.textContent)

    // Default: year_desc (undated last)
    expect(getCollectionOrder()).toEqual(['/title/3', '/title/1', '/title/2'])
    expect(getMissingOrder()).toEqual(['Blade Runner 2049', 'Polytechnique', 'Zebra Future'])

    const sortSelect = screen.getByLabelText('Sort filmography') as HTMLSelectElement

    // year_asc (undated still last!)
    fireEvent.change(sortSelect, { target: { value: 'year_asc' } })
    expect(getCollectionOrder()).toEqual(['/title/1', '/title/3', '/title/2'])
    expect(getMissingOrder()).toEqual(['Polytechnique', 'Blade Runner 2049', 'Zebra Future'])

    // rating_desc
    fireEvent.change(sortSelect, { target: { value: 'rating_desc' } })
    expect(getCollectionOrder()).toEqual(['/title/1', '/title/3', '/title/2'])
    expect(getMissingOrder()).toEqual(['Blade Runner 2049', 'Polytechnique', 'Zebra Future'])

    // popularity_desc
    fireEvent.change(sortSelect, { target: { value: 'popularity_desc' } })
    expect(getCollectionOrder()).toEqual(['/title/3', '/title/1', '/title/2'])
    expect(getMissingOrder()).toEqual(['Blade Runner 2049', 'Polytechnique', 'Zebra Future'])

    // title_asc
    fireEvent.change(sortSelect, { target: { value: 'title_asc' } })
    expect(getCollectionOrder()).toEqual(['/title/2', '/title/3', '/title/1'])
    expect(getMissingOrder()).toEqual(['Blade Runner 2049', 'Polytechnique', 'Zebra Future'])
  })

  it('adds missing work with + Plan to Watch, updates gauge/sections, and supports Undo deletion', async () => {
    const initialRadar = makeRadar()
    const createdArrival = makeTitle({
      id: 99,
      tmdb_id: 329865,
      year: 2016,
      status: 'plan_to_watch',
      my_rating: null,
      release_date: '2016-11-11',
      names: [{ id: 2, title_id: 99, name: 'Arrival', language: 'fr', is_primary: true }],
    })
    const afterAddRadar = makeRadar({
      stats: {
        total_works: 2,
        owned_count: 2,
        completed_count: 1,
        completion_pct: 50,
        rated_count: 1,
        average_rating: 9,
      },
      collection: [
        initialRadar.collection[0],
        {
          title: createdArrival,
          roles: ['director'],
          vote_average: 7.6,
          popularity: 50.2,
          release_date: '2016-11-11',
        },
      ],
      missing: [],
    })

    let currentRadar = initialRadar
    vi.mocked(apiFetch).mockImplementation(async (path: string, init?: RequestInit) => {
      if (path === '/person/Denis%20Villeneuve') {
        return currentRadar
      }
      if (path === '/titles' && init?.method === 'POST') {
        currentRadar = afterAddRadar
        return createdArrival
      }
      if (path === '/titles/99' && init?.method === 'DELETE') {
        currentRadar = initialRadar
        return undefined
      }
      return {}
    })

    render(<PersonTitles name="Denis Villeneuve" />)

    const planBtn = await screen.findByRole('button', { name: '+ Plan to Watch' })
    fireEvent.click(planBtn)

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith(
        '/titles',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({
            type: 'movie',
            is_anime: false,
            year: 2016,
            status: 'plan_to_watch',
            match_status: 'confirmed',
            tmdb_id: 329865,
            cover_url: 'https://image.tmdb.org/t/p/w500/arrival.jpg',
            names: [{ name: 'Arrival', language: 'fr', is_primary: true }],
          }),
        })
      )
    })

    expect(mockInvalidate).toHaveBeenCalled()
    expect(mockShowUndo).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Added "Arrival" to Plan to Watch',
        onUndo: expect.any(Function),
      })
    )

    await waitFor(() => {
      const collectionSection = screen.getByRole('region', { name: 'In My Collection' })
      expect(within(collectionSection).getByText('Arrival')).toBeTruthy()
      expect(screen.getByText('2 in collection')).toBeTruthy()
      expect(screen.getByText('All discovered works are already in your collection!')).toBeTruthy()
    })

    // Trigger Undo callback
    const undoArg = mockShowUndo.mock.calls[0][0] as { onUndo: () => Promise<void> }
    await undoArg.onUndo()

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/titles/99', { method: 'DELETE' })
      const missingSection = screen.getByRole('region', { name: 'Missing to Discover' })
      expect(within(missingSection).getByText('Arrival')).toBeTruthy()
      expect(screen.getByText('1 in collection')).toBeTruthy()
    })
  })

  it('creates series with resolve_external_ids=true on Sonarr click and opens ArrPushSheet with tvdb_id', async () => {
    const tvMissing = {
      tmdb_id: 8001,
      media_type: 'tv' as const,
      type: 'series' as const,
      title: 'Mini Series',
      year: 2023,
      cover_url: null,
      vote_average: 7.9,
      popularity: 40,
      is_anime: false,
      roles: ['director' as const],
      episode_count: 6,
    }
    const createdSeries = makeTitle({
      id: 250,
      type: 'series',
      year: 2023,
      status: 'plan_to_watch',
      my_rating: null,
      tmdb_id: 8001,
      tvdb_id: 405060,
      names: [{ id: 10, title_id: 250, name: 'Mini Series', language: 'fr', is_primary: true }],
    })

    let radarState = makeRadar({
      stats: {
        total_works: 2,
        owned_count: 1,
        completed_count: 1,
        completion_pct: 50,
        rated_count: 1,
        average_rating: 9,
      },
      missing: [tvMissing],
    })

    vi.mocked(apiFetch).mockImplementation(async (path: string, init?: RequestInit) => {
      if (path === '/person/Denis%20Villeneuve') {
        return radarState
      }
      if (path === '/titles' && init?.method === 'POST') {
        radarState = makeRadar({
          stats: {
            total_works: 2,
            owned_count: 2,
            completed_count: 1,
            completion_pct: 50,
            rated_count: 1,
            average_rating: 9,
          },
          collection: [
            ...radarState.collection,
            { title: createdSeries, roles: ['director'], vote_average: 7.9, popularity: 40 },
          ],
          missing: [],
        })
        return createdSeries
      }
      if (path === '/admin/arr') {
        return { sonarr_std_root_folder: '/tv', sonarr_std_quality_profile: '1' }
      }
      if (path === '/arr/sonarr/rootfolder') {
        return [{ id: 1, path: '/tv' }]
      }
      if (path === '/arr/sonarr/qualityprofile') {
        return [{ id: 1, name: 'HD-1080p' }]
      }
      if (path === '/arr/title/250') {
        return { app: 'sonarr', exists: false }
      }
      if (path === '/arr/push/250') {
        return { status: 'created', arr_id: 777 }
      }
      return {}
    })

    render(<PersonTitles name="Denis Villeneuve" />)

    const missingSection = await screen.findByRole('region', { name: 'Missing to Discover' })
    expect(within(missingSection).getByText('6 ep.')).toBeTruthy()

    const sonarrBtn = within(missingSection).getByRole('button', {
      name: 'Add and send "Mini Series" to Sonarr',
    })
    fireEvent.click(sonarrBtn)

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith(
        '/titles',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({
            type: 'series',
            is_anime: false,
            year: 2023,
            status: 'plan_to_watch',
            match_status: 'confirmed',
            tmdb_id: 8001,
            cover_url: null,
            names: [{ name: 'Mini Series', language: 'fr', is_primary: true }],
            resolve_external_ids: true,
          }),
        })
      )
    })

    // ArrPushSheet opens ready to push to Sonarr without missing TVDB ID warning
    await waitFor(() => {
      const btn = screen.getByRole('button', { name: 'Send to Sonarr' }) as HTMLButtonElement
      expect(btn.disabled).toBe(false)
    })
    expect(screen.queryByText(/Missing TVDB ID/i)).toBeNull()

    fireEvent.click(screen.getByRole('button', { name: 'Send to Sonarr' }))
    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith(
        '/arr/push/250',
        expect.objectContaining({ method: 'POST' })
      )
    })
  })

  it('surfaces error banner when + Plan to Watch or Undo fails, and retries initial GET error', async () => {
    const radar = makeRadar()
    const mutateSpy = vi.fn()
    let failFirstGet = true

    vi.mocked(apiFetch).mockImplementation(async (path: string, init?: RequestInit) => {
      if (path === '/person/Denis%20Villeneuve') {
        mutateSpy()
        if (failFirstGet) {
          failFirstGet = false
          throw new Error('Network failure')
        }
        return radar
      }
      if (path === '/titles' && init?.method === 'POST') {
        throw new Error('Create failed')
      }
      return {}
    })

    render(<PersonTitles name="Denis Villeneuve" />)

    const alert = await screen.findByRole('alert')
    expect(alert.textContent).toContain('Network failure')

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))

    const planBtn = await screen.findByRole('button', { name: '+ Plan to Watch' })
    fireEvent.click(planBtn)

    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain('Failed to add "Arrival"')
    })
    // Item remains in Missing to Discover on failure
    const missingSection = screen.getByRole('region', { name: 'Missing to Discover' })
    expect(within(missingSection).getByText('Arrival')).toBeTruthy()

    // Now test Undo failure banner
    const created = makeTitle({ id: 77, tmdb_id: 329865, status: 'plan_to_watch' })
    vi.mocked(apiFetch).mockImplementation(async (path: string, init?: RequestInit) => {
      if (path === '/person/Denis%20Villeneuve') return radar
      if (path === '/titles' && init?.method === 'POST') return created
      if (path === '/titles/77' && init?.method === 'DELETE') throw new Error('Delete failed')
      return {}
    })

    fireEvent.click(screen.getByRole('button', { name: '+ Plan to Watch' }))
    await waitFor(() => expect(mockShowUndo).toHaveBeenCalled())
    const undoArg = mockShowUndo.mock.calls[0][0] as { onUndo: () => Promise<void> }
    await undoArg.onUndo()

    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain('Failed to undo addition')
    })
  })

  it('degrades gracefully when TMDB is unconfigured, unavailable, or person not found', async () => {
    // 1. TMDB unconfigured
    vi.mocked(apiFetch).mockResolvedValueOnce(
      makeRadar({
        person: null,
        tmdb_configured: false,
        tmdb_available: false,
        missing: [],
        stats: {
          total_works: 1,
          owned_count: 1,
          completed_count: 1,
          completion_pct: 100,
          rated_count: 1,
          average_rating: 9,
        },
      })
    )

    render(<PersonTitles name="Denis Villeneuve" />)

    await waitFor(() => {
      expect(
        screen.getByText('TMDB is not configured — showing titles from your local collection only.')
      ).toBeTruthy()
    })
    expect(screen.getByText('Dune')).toBeTruthy()
    expect(
      screen.getByText('Configure TMDB in Settings to discover missing works from this filmography.')
    ).toBeTruthy()

    // 2. TMDB unavailable
    cleanup()
    vi.mocked(apiFetch).mockResolvedValueOnce(
      makeRadar({
        person: null,
        tmdb_configured: true,
        tmdb_available: false,
        missing: [],
      })
    )
    render(<PersonTitles name="Denis Villeneuve" />)
    await waitFor(() => {
      expect(
        screen.getByText('TMDB is temporarily unavailable — showing titles from your local collection only.')
      ).toBeTruthy()
    })
    expect(screen.getByText('Dune')).toBeTruthy()

    // 3. TMDB person not found
    cleanup()
    vi.mocked(apiFetch).mockResolvedValueOnce(
      makeRadar({
        person: null,
        tmdb_configured: true,
        tmdb_available: true,
        missing: [],
      })
    )
    render(<PersonTitles name="Unknown Artist" />)
    await waitFor(() => {
      expect(
        screen.getByText('No matching profile found on TMDB — showing titles from your local collection only.')
      ).toBeTruthy()
    })
    expect(screen.queryByText('All discovered works are already in your collection!')).toBeNull()
  })

  it('localizes radar UI, role filters, sections, and actions in French', async () => {
    setLocale('fr')
    vi.mocked(apiFetch).mockResolvedValue(
      makeRadar({
        missing: [
          {
            tmdb_id: 329865,
            media_type: 'movie',
            type: 'movie',
            title: 'Premier Contact',
            year: 2016,
            cover_url: null,
            vote_average: 7.6,
            popularity: 50,
            is_anime: false,
            roles: ['director', 'crew'],
            jobs: ['Producer'],
          },
        ],
      })
    )

    render(<PersonTitles name="Denis Villeneuve" url="/person/Denis%20Villeneuve?role=writer" />)

    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Denis Villeneuve' })).toBeTruthy()
    })

    expect(screen.getByText('Connu(e) pour : Réalisation')).toBeTruthy() // i18n-ignore
    expect(screen.getByText('Complétion')).toBeTruthy() // i18n-ignore
    expect(screen.getByText('1 / 2 vus')).toBeTruthy()
    expect(screen.getByText('1 en collection')).toBeTruthy()

    expect(screen.getByRole('button', { name: 'Tous' })).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Acteur' })).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Réalisateur' })).toBeTruthy() // i18n-ignore
    expect(screen.getByRole('button', { name: 'Scénariste' }).getAttribute('aria-pressed')).toBe('true') // i18n-ignore
    expect(screen.getByRole('button', { name: 'Compositeur' })).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Équipe' })).toBeTruthy() // i18n-ignore
    expect(screen.getByText('Aucun titre trouvé pour ce rôle.')).toBeTruthy() // i18n-ignore

    fireEvent.click(screen.getByRole('button', { name: 'Tous' }))
    expect(screen.getByText('Ma collection')).toBeTruthy()
    expect(screen.getByText('Manquants à découvrir')).toBeTruthy() // i18n-ignore
    expect(screen.getByRole('button', { name: '+ À voir' })).toBeTruthy() // i18n-ignore
  })

  it('pushes movie to Radarr via ArrPushSheet and renders character credits + empty states', async () => {
    const createdMovie = makeTitle({
      id: 310,
      type: 'movie',
      tmdb_id: 329865,
      year: 2016,
      status: 'plan_to_watch',
      my_rating: null,
      names: [{ id: 20, title_id: 310, name: 'Arrival', language: 'fr', is_primary: true }],
    })
    let currentRadar = makeRadar({
      collection: [
        {
          title: makeTitle({ id: 1, my_rating: 9 }),
          roles: ['actor'],
          characters: ['Paul Atreides'],
          vote_average: 7.8,
          popularity: 85.4,
        },
      ],
      missing: [
        {
          tmdb_id: 329865,
          media_type: 'movie',
          type: 'movie',
          title: 'Arrival',
          year: 2016,
          cover_url: null,
          vote_average: 7.6,
          popularity: 50,
          is_anime: false,
          roles: ['actor'],
          characters: ['Louise Banks'],
        },
      ],
    })

    vi.mocked(apiFetch).mockImplementation(async (path: string, init?: RequestInit) => {
      if (path === '/person/Denis%20Villeneuve') return currentRadar
      if (path === '/titles' && init?.method === 'POST') {
        currentRadar = {
          ...currentRadar,
          collection: [
            ...currentRadar.collection,
            { title: createdMovie, roles: ['actor'], characters: ['Louise Banks'] },
          ],
          missing: [],
        }
        return createdMovie
      }
      if (path === '/admin/arr') {
        return { radarr_std_root_folder: '/movies', radarr_std_quality_profile: '1' }
      }
      if (path === '/arr/radarr/rootfolder') {
        return [{ id: 1, path: '/movies' }]
      }
      if (path === '/arr/radarr/qualityprofile') {
        return [{ id: 1, name: 'HD' }]
      }
      if (path === '/arr/title/310') {
        return { app: 'radarr', exists: false }
      }
      if (path === '/arr/push/310') {
        return { status: 'created', arr_id: 901 }
      }
      return {}
    })

    render(<PersonTitles name="Denis Villeneuve" />)

    await waitFor(() => {
      expect(screen.getByText('as Paul Atreides')).toBeTruthy()
      expect(screen.getByText('as Louise Banks')).toBeTruthy()
    })

    fireEvent.click(screen.getByRole('button', { name: 'Add and send "Arrival" to Radarr' }))

    await waitFor(() => {
      const btn = screen.getByRole('button', { name: 'Send to Radarr' }) as HTMLButtonElement
      expect(btn.disabled).toBe(false)
    })
    fireEvent.click(screen.getByRole('button', { name: 'Send to Radarr' }))

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith(
        '/arr/push/310',
        expect.objectContaining({ method: 'POST' })
      )
      expect(screen.queryByRole('button', { name: 'Send to Radarr' })).toBeNull()
    })

    // Complete empty state (no collection, no missing) and blank name boundary
    cleanup()
    vi.mocked(apiFetch).mockResolvedValueOnce(
      makeRadar({
        collection: [],
        missing: [],
        stats: {
          total_works: 0,
          owned_count: 0,
          completed_count: 0,
          completion_pct: 0,
          rated_count: 0,
          average_rating: null,
        },
      })
    )
    render(<PersonTitles name="Empty Artist" />)
    await waitFor(() => {
      expect(screen.getByText('No works found for this person.')).toBeTruthy()
    })

    cleanup()
    vi.mocked(apiFetch).mockClear()
    render(<PersonTitles name="   " />)
    expect(apiFetch).not.toHaveBeenCalled()
    expect(screen.getByText('No works found for this person.')).toBeTruthy()
  })
})
