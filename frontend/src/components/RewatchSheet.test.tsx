import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, waitFor, cleanup } from '@testing-library/preact'
import { RewatchSheet } from './RewatchSheet'
import { apiFetch } from '../api'
import { setLocale } from '../i18n'
import type { Title } from '../types'

const mockInvalidate = vi.fn().mockResolvedValue(undefined)

vi.mock('../api', () => ({
  apiFetch: vi.fn(),
}))

vi.mock('../store', () => ({
  useTitleStore: (selector?: (st: { invalidate: typeof mockInvalidate }) => unknown) => {
    const state = { invalidate: mockInvalidate }
    return selector ? selector(state) : state
  },
}))

function getTodayDateString(): string {
  const now = new Date()
  const y = now.getFullYear()
  const m = String(now.getMonth() + 1).padStart(2, '0')
  const d = String(now.getDate()).padStart(2, '0')
  return `${y}-${m}-${d}`
}

function makeMovie(overrides: Partial<Title> = {}): Title {
  return {
    id: 11,
    type: 'movie',
    is_anime: false,
    year: 2024,
    cover_url: null,
    accent_hex: null,
    imdb_id: null,
    simkl_id: null,
    simkl_slug: null,
    anilist_id: null,
    tmdb_id: 603,
    tvdb_id: null,
    my_rating: 9,
    status: 'completed',
    series_status: null,
    match_status: 'confirmed',
    original_title: 'Inception',
    match_source: null,
    overview: null,
    genres: null,
    runtime: 148,
    total_watch_minutes: 148,
    watch_count: 1,
    tmdb_rating: null,
    credits: null,
    anilist_rating: null,
    release_date: null,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    names: [{ id: 1, title_id: 11, name: 'Inception', language: 'en', is_primary: true }],
    seasons: [],
    ...overrides,
  }
}

function makeSeries(overrides: Partial<Title> = {}): Title {
  return {
    ...makeMovie(),
    id: 22,
    type: 'series',
    is_anime: true,
    series_status: 'ended',
    runtime: 24,
    total_watch_minutes: 96,
    original_title: 'Frieren',
    names: [{ id: 2, title_id: 22, name: 'Frieren', language: 'en', is_primary: true }],
    seasons: [
      {
        id: 100,
        title_id: 22,
        season_number: 0,
        total_episodes: 1,
        episodes: [
          {
            id: 1001,
            season_id: 100,
            episode: 1,
            name: 'Special',
            air_date: '2023-09-29',
            watched: false,
            first_watched_at: null,
            last_watched_at: null,
          },
        ],
      },
      {
        id: 101,
        title_id: 22,
        season_number: 1,
        total_episodes: 2,
        episodes: [
          {
            id: 1011,
            season_id: 101,
            episode: 1,
            name: 'The Journey Begins',
            air_date: '2023-09-29',
            watched: true,
            first_watched_at: '2024-01-01T12:00:00Z',
            last_watched_at: '2024-01-01T12:00:00Z',
          },
          {
            id: 1012,
            season_id: 101,
            episode: 2,
            name: 'It Did Not Have to Be Magic',
            air_date: '2023-10-06',
            watched: true,
            first_watched_at: '2024-01-02T12:00:00Z',
            last_watched_at: '2024-01-02T12:00:00Z',
          },
        ],
      },
      {
        id: 102,
        title_id: 22,
        season_number: 2,
        total_episodes: 1,
        episodes: [
          {
            id: 1021,
            season_id: 102,
            episode: 1,
            name: 'Northward',
            air_date: '2025-01-10',
            watched: true,
            first_watched_at: '2025-02-01T12:00:00Z',
            last_watched_at: '2025-02-01T12:00:00Z',
          },
        ],
      },
    ],
    ...overrides,
  }
}

describe('RewatchSheet', () => {
  beforeEach(() => {
    setLocale('en')
    vi.clearAllMocks()
  })

  afterEach(() => {
    setLocale('en')
    cleanup()
  })

  it('renders date input defaulting to today for movies and submits movie rewatch', async () => {
    const movie = makeMovie()
    const updatedMovie = { ...movie, watch_count: 2, total_watch_minutes: 296 }
    vi.mocked(apiFetch).mockResolvedValueOnce(updatedMovie)

    const onClose = vi.fn()
    const onSuccess = vi.fn()

    render(<RewatchSheet open onClose={onClose} title={movie} onSuccess={onSuccess} />)

    expect(screen.queryByRole('radiogroup')).toBeNull()
    const dateInput = screen.getByLabelText('Watch date') as HTMLInputElement
    expect(dateInput.value).toBe(getTodayDateString())

    fireEvent.input(dateInput, { target: { value: '2026-11-10' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save rewatch' }))

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/titles/11/rewatch', {
        method: 'POST',
        body: JSON.stringify({ scope: 'movie', watched_at: '2026-11-10' }),
      })
    })
    expect(onSuccess).toHaveBeenCalledWith(updatedMovie)
    expect(mockInvalidate).toHaveBeenCalledOnce()
    expect(onClose).toHaveBeenCalledOnce()
  })

  it('supports full series, specific season, and single episode rewatch scopes', async () => {
    const series = makeSeries()
    const updatedSeries = { ...series, watch_count: 2 }
    vi.mocked(apiFetch).mockResolvedValue(updatedSeries)

    const onClose = vi.fn()
    const onSuccess = vi.fn()

    const { rerender } = render(
      <RewatchSheet open onClose={onClose} title={series} onSuccess={onSuccess} />
    )

    // Default: full series
    const fullSeriesRadio = screen.getByRole('radio', { name: 'Full series' })
    expect(fullSeriesRadio.getAttribute('aria-checked')).toBe('true')
    fireEvent.click(screen.getByRole('button', { name: 'Save rewatch' }))

    await waitFor(() => {
      expect(apiFetch).toHaveBeenLastCalledWith('/titles/22/rewatch', {
        method: 'POST',
        body: JSON.stringify({ scope: 'series', watched_at: getTodayDateString() }),
      })
    })

    // Reopen and pick Specific season (defaults to regular Season 1, skipping Season 0)
    rerender(<RewatchSheet open={false} onClose={onClose} title={series} onSuccess={onSuccess} />)
    rerender(<RewatchSheet open onClose={onClose} title={series} onSuccess={onSuccess} />)

    fireEvent.click(screen.getByRole('radio', { name: 'Specific season' }))
    const seasonSelect = screen.getByLabelText('Season') as HTMLSelectElement
    expect(seasonSelect.value).toBe('101')
    fireEvent.change(seasonSelect, { target: { value: '102' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save rewatch' }))

    await waitFor(() => {
      expect(apiFetch).toHaveBeenLastCalledWith('/titles/22/rewatch', {
        method: 'POST',
        body: JSON.stringify({ scope: 'season', season_id: 102, watched_at: getTodayDateString() }),
      })
    })

    // Switch to Single episode, change season, and pick episode
    fireEvent.click(screen.getByRole('radio', { name: 'Single episode' }))
    const epSelect = screen.getByLabelText('Episode') as HTMLSelectElement
    expect(epSelect.value).toBe('1021')

    fireEvent.change(screen.getByLabelText('Season'), { target: { value: '101' } })
    expect((screen.getByLabelText('Episode') as HTMLSelectElement).value).toBe('1011')
    fireEvent.change(screen.getByLabelText('Episode'), { target: { value: '1012' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save rewatch' }))

    await waitFor(() => {
      expect(apiFetch).toHaveBeenLastCalledWith('/titles/22/rewatch', {
        method: 'POST',
        body: JSON.stringify({ scope: 'episode', episode_id: 1012, watched_at: getTodayDateString() }),
      })
    })
  })

  it('renders French translations when locale is fr', () => {
    setLocale('fr')
    const series = makeSeries()
    render(<RewatchSheet open onClose={vi.fn()} title={series} />)

    expect(screen.getByText('Enregistrer un revisionnage')).toBeTruthy() // i18n-ignore
    expect(screen.getByRole('radio', { name: 'Série complète' })).toBeTruthy() // i18n-ignore
    expect(screen.getByRole('radio', { name: 'Saison spécifique' })).toBeTruthy() // i18n-ignore
    expect(screen.getByRole('radio', { name: 'Épisode unique' })).toBeTruthy() // i18n-ignore

    fireEvent.click(screen.getByRole('radio', { name: 'Épisode unique' })) // i18n-ignore
    expect(screen.getByText('Saison 1')).toBeTruthy() // i18n-ignore
    expect(screen.getByText('E1 — The Journey Begins')).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Enregistrer le revisionnage' })).toBeTruthy() // i18n-ignore
  })

  it('validates invalid empty date locally and handles series without episodes', () => {
    const emptySeries = makeSeries({ seasons: [] })
    const { rerender } = render(<RewatchSheet open onClose={vi.fn()} title={emptySeries} />)

    expect(screen.getByText('No eligible episodes available to rewatch.')).toBeTruthy()
    const submitBtn = screen.getByRole('button', { name: 'Save rewatch' }) as HTMLButtonElement
    expect(submitBtn.disabled).toBe(true)

    const movie = makeMovie()
    rerender(<RewatchSheet open onClose={vi.fn()} title={movie} />)

    const dateInput = screen.getByLabelText('Watch date') as HTMLInputElement
    fireEvent.input(dateInput, { target: { value: '' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save rewatch' }))

    expect(screen.getByText('Please select a valid date')).toBeTruthy()
    expect(apiFetch).not.toHaveBeenCalled()
  })

  it('shows ErrorBanner and keeps sheet open when API request fails', async () => {
    vi.mocked(apiFetch).mockRejectedValueOnce(new Error('only completed titles can be rewatched'))
    const movie = makeMovie()
    const onClose = vi.fn()
    const onSuccess = vi.fn()

    render(<RewatchSheet open onClose={onClose} title={movie} onSuccess={onSuccess} />)
    fireEvent.click(screen.getByRole('button', { name: 'Save rewatch' }))

    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain('only completed titles can be rewatched')
    })
    expect(onClose).not.toHaveBeenCalled()
    expect(onSuccess).not.toHaveBeenCalled()
    expect(mockInvalidate).not.toHaveBeenCalled()
  })

  it('supports arrow, Home, and End keys for radiogroup scope navigation', () => {
    const series = makeSeries()
    render(<RewatchSheet open onClose={vi.fn()} title={series} />)

    const fullRadio = screen.getByRole('radio', { name: 'Full series' })
    const seasonRadio = screen.getByRole('radio', { name: 'Specific season' })
    const episodeRadio = screen.getByRole('radio', { name: 'Single episode' })

    fullRadio.focus()
    expect(fullRadio.getAttribute('aria-checked')).toBe('true')

    fireEvent.keyDown(fullRadio, { key: 'ArrowRight' })
    expect(seasonRadio.getAttribute('aria-checked')).toBe('true')
    expect(document.activeElement).toBe(seasonRadio)

    fireEvent.keyDown(seasonRadio, { key: 'ArrowDown' })
    expect(episodeRadio.getAttribute('aria-checked')).toBe('true')
    expect(document.activeElement).toBe(episodeRadio)

    fireEvent.keyDown(episodeRadio, { key: 'ArrowRight' })
    expect(fullRadio.getAttribute('aria-checked')).toBe('true')
    expect(document.activeElement).toBe(fullRadio)

    fireEvent.keyDown(fullRadio, { key: 'ArrowLeft' })
    expect(episodeRadio.getAttribute('aria-checked')).toBe('true')
    expect(document.activeElement).toBe(episodeRadio)

    fireEvent.keyDown(episodeRadio, { key: 'Home' })
    expect(fullRadio.getAttribute('aria-checked')).toBe('true')
    expect(document.activeElement).toBe(fullRadio)

    fireEvent.keyDown(fullRadio, { key: 'End' })
    expect(episodeRadio.getAttribute('aria-checked')).toBe('true')
    expect(document.activeElement).toBe(episodeRadio)
  })
})
