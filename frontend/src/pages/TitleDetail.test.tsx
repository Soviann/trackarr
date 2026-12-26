import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { useState } from 'preact/hooks'
import { render, screen, fireEvent, waitFor, cleanup, act } from '@testing-library/preact'
import { TitleDetail, applyArrDeletedToTitle } from './TitleDetail'
import { TitleDetailCastCrew } from '../components/TitleDetailCastCrew'
import { sortSeasonsRegularFirst } from '../components/TitleDetailBento'
import { useApi } from '../hooks/useApi'
import { apiFetch, getTitleRecommendations } from '../api'
import { setLocale } from '../i18n'
import { setPreferredMetadataLanguage } from '../utils'
import type { EpisodeHistory, TMDBDiscoveryItem, Title } from '../types'

const mockInvalidate = vi.fn()
const mockRoute = vi.fn()
const mockShowUndo = vi.fn()

vi.mock('preact-router', async () => {
  const actual = await vi.importActual<typeof import('preact-router')>('preact-router')
  return {
    ...actual,
    route: (...args: unknown[]) => mockRoute(...args),
  }
})

vi.mock('../hooks/useApi', () => ({
  useApi: vi.fn(),
}))

vi.mock('../api', () => ({
  apiFetch: vi.fn(),
  getTitleRecommendations: vi.fn().mockResolvedValue([]),
}))

vi.mock('../hooks/useScrollRestoration', () => ({
  useScrollRestoration: vi.fn(),
}))

vi.mock('../store', () => ({
  useTitleStore: (selector?: (st: { invalidate: typeof mockInvalidate }) => unknown) => {
    const state = { invalidate: mockInvalidate }
    return selector ? selector(state) : state
  },
}))

vi.mock('../context/UndoContext', () => ({
  useUndo: () => ({
    showUndo: mockShowUndo,
  }),
}))

vi.mock('../components/FranchiseRelationsSection', () => ({
  FranchiseRelationsSection: ({
    watchCount,
    onOpenHistory,
  }: {
    watchCount?: number | null
    onOpenHistory?: () => void
  }) =>
    onOpenHistory ? (
      <div>
        <button type="button" data-testid="open-history-btn" onClick={onOpenHistory} />
        {(watchCount ?? 0) > 1 && <span>×{watchCount}</span>}
      </div>
    ) : null,
}))

const mockNormalSeries: Title = {
  id: 10,
  type: 'series',
  is_anime: false,
  year: 2024,
  cover_url: null,
  accent_hex: null,
  imdb_id: null,
  simkl_id: null,
  simkl_slug: null,
  anilist_id: null,
  tmdb_id: null,
  tvdb_id: 123,
  sonarr_id: null,
  sonarr_deleted_at: null,
  total_watch_minutes: 0,
  my_rating: null,
  status: 'watching',
  series_status: 'returning',
  match_status: 'confirmed',
  original_title: 'Regular Series',
  match_source: null,
  overview: null,
  genres: null,
  runtime: null,
  tmdb_rating: null,
  credits: null,
  anilist_rating: null,
  release_date: null,
  created_at: '',
  updated_at: '',
  names: [{ id: 1, title_id: 10, name: 'Regular Series', language: 'en', is_primary: true }],
  seasons: [],
}

describe('TitleDetail - Sonarr Re-add Flow', () => {
  beforeEach(() => {
    setLocale('en')
    vi.resetAllMocks()
    vi.mocked(getTitleRecommendations).mockResolvedValue([])
  })

  afterEach(() => {
    setLocale('en')
    cleanup()
  })

  it('renders standard "Send to Sonarr" button when series has not been deleted', () => {
    vi.mocked(useApi).mockReturnValue({
      data: mockNormalSeries,
      loading: false,
      error: null,
      mutate: vi.fn(),
      setData: vi.fn(),
    })

    render(<TitleDetail id="10" />)

    expect(screen.getAllByText('Send to Sonarr').length).toBeGreaterThanOrEqual(1)
    expect(screen.queryByText('Deleted')).toBeNull()
    expect(screen.queryByText('Re-add to Sonarr')).toBeNull()
  })

  it('renders "Deleted" badge and "Re-add to Sonarr" when series has sonarr_deleted_at', () => {
    const deletedSeries: Title = {
      ...mockNormalSeries,
      status: 'dropped',
      sonarr_deleted_at: '2026-09-26T12:00:00Z',
    }

    vi.mocked(useApi).mockReturnValue({
      data: deletedSeries,
      loading: false,
      error: null,
      mutate: vi.fn(),
      setData: vi.fn(),
    })

    render(<TitleDetail id="10" />)

    expect(screen.getByText('Deleted')).toBeTruthy()
    expect(screen.getAllByText('Re-add to Sonarr').length).toBeGreaterThanOrEqual(1)
    expect(screen.queryByText('Send to Sonarr')).toBeNull()
  })

  it('opens confirmation drawer when "Re-add to Sonarr" is clicked, and confirms intention', () => {
    const deletedSeries: Title = {
      ...mockNormalSeries,
      status: 'dropped',
      sonarr_deleted_at: '2026-09-26T12:00:00Z',
    }

    vi.mocked(useApi).mockReturnValue({
      data: deletedSeries,
      loading: false,
      error: null,
      mutate: vi.fn(),
      setData: vi.fn(),
    })

    render(<TitleDetail id="10" />)

    const readdButtons = screen.getAllByText('Re-add to Sonarr')
    fireEvent.click(readdButtons[0])

    // Confirmation drawer is opened
    expect(screen.getByText('Re-add to Sonarr?')).toBeTruthy()
    expect(screen.getByText(/This series was previously deleted and excluded from Sonarr/i)).toBeTruthy()
  })

  it('renders rating card and next episode hero together in the action row without duplicate history buttons in sidebar', () => {
    vi.mocked(useApi).mockReturnValue({
      data: mockNormalSeries,
      loading: false,
      error: null,
      mutate: vi.fn(),
      setData: vi.fn(),
    })

    const { container } = render(<TitleDetail id="10" />)

    // Rate strip exists
    expect(screen.getByText('RATE THIS TITLE:')).toBeTruthy()

    // History is only present in the hub / quick links, not duplicated in the desktop toolbar
    const desktopToolbar = container.querySelector('.desktopActionToolbar')
    if (desktopToolbar) {
      expect(desktopToolbar.textContent).not.toContain('Watch History')
    }
  })

  it('renders SeasonAniListStrip and empty episodes message for anime series without seasons', () => {
    const emptyAnimeSeries: Title = {
      ...mockNormalSeries,
      is_anime: true,
      seasons: [],
    }

    vi.mocked(useApi).mockReturnValue({
      data: emptyAnimeSeries,
      loading: false,
      error: null,
      mutate: vi.fn(),
      setData: vi.fn(),
    })

    render(<TitleDetail id="10" />)

    // SeasonAniListStrip is rendered with link button
    expect(screen.getByText('ANILIST')).toBeTruthy()
    expect(screen.getByText('Link entry')).toBeTruthy()

    // Empty episodes state is rendered
    expect(screen.getByText('No episodes announced yet')).toBeTruthy()
  })

  it('renders empty episodes message without SeasonAniListStrip for non-anime series without seasons', () => {
    const emptyNonAnimeSeries: Title = {
      ...mockNormalSeries,
      is_anime: false,
      seasons: [],
    }

    vi.mocked(useApi).mockReturnValue({
      data: emptyNonAnimeSeries,
      loading: false,
      error: null,
      mutate: vi.fn(),
      setData: vi.fn(),
    })

    render(<TitleDetail id="10" />)

    expect(screen.queryByText('ANILIST')).toBeNull()
    expect(screen.getByText('No episodes announced yet')).toBeTruthy()
  })

  it('renders empty episodes message when season exists but has 0 episodes', () => {
    const seriesWithEmptySeason: Title = {
      ...mockNormalSeries,
      seasons: [
        {
          id: 101,
          title_id: 10,
          season_number: 1,
          total_episodes: null,
          episode_count: 0,
          watched_count: 0,
          episodes: [],
        },
      ],
    }

    vi.mocked(useApi).mockReturnValue({
      data: seriesWithEmptySeason,
      loading: false,
      error: null,
      mutate: vi.fn(),
      setData: vi.fn(),
    })

    render(<TitleDetail id="10" />)

    expect(screen.getByText('No episodes announced yet')).toBeTruthy()
  })

  describe('Studio Bento & Keyboard Shortcuts', () => {
    const multiSeasonSeries: Title = {
      ...mockNormalSeries,
      seasons: [
        {
          id: 1,
          title_id: 10,
          season_number: 1,
          total_episodes: 2,
          episode_count: 2,
          watched_count: 1,
          episodes: [
            { id: 101, season_id: 1, episode: 1, name: 'Pilot', watched: true, air_date: null, first_watched_at: null, last_watched_at: null },
            { id: 102, season_id: 1, episode: 2, name: 'Second', watched: false, air_date: null, first_watched_at: null, last_watched_at: null },
          ],
        },
        {
          id: 2,
          title_id: 10,
          season_number: 2,
          total_episodes: 2,
          episode_count: 2,
          watched_count: 0,
          episodes: [
            { id: 201, season_id: 2, episode: 1, name: 'S2 Premiere', watched: false, air_date: null, first_watched_at: null, last_watched_at: null },
            { id: 202, season_id: 2, episode: 2, name: 'S2 Finale', watched: false, air_date: null, first_watched_at: null, last_watched_at: null },
          ],
        },
      ],
      next_episode: {
        id: 102,
        season_id: 1,
        season_number: 1,
        episode: 2,
        name: 'Second',
        air_date: '2024-01-08',
        is_tba: false,
      },
    }

    it('renders Bento Studio with season items and episodes', () => {
      vi.mocked(useApi).mockReturnValue({
        data: multiSeasonSeries,
        loading: false,
        error: null,
        mutate: vi.fn(),
        setData: vi.fn(),
      })

      render(<TitleDetail id="10" />)

      // Season items in Bento rail
      expect(screen.getByRole('button', { name: /S1 ·/ })).toBeTruthy()
      expect(screen.getByRole('button', { name: /S2 ·/ })).toBeTruthy()

      // Current season episodes
      expect(screen.getByText('— Pilot')).toBeTruthy()
      expect(screen.getByText('— Second')).toBeTruthy()
    })

    it('triggers next episode toggle when W key is pressed', () => {
      vi.mocked(apiFetch).mockClear()
      vi.mocked(useApi).mockReturnValue({
        data: multiSeasonSeries,
        loading: false,
        error: null,
        mutate: vi.fn(),
        setData: vi.fn(),
      })

      render(<TitleDetail id="10" />)

      fireEvent.keyDown(window, { key: 'w' })
      expect(apiFetch).toHaveBeenCalledWith('/titles/10/episodes/102', { method: 'PATCH' })
    })

    it('switches active season when number key 2 is pressed', () => {
      vi.mocked(useApi).mockReturnValue({
        data: multiSeasonSeries,
        loading: false,
        error: null,
        mutate: vi.fn(),
        setData: vi.fn(),
      })

      render(<TitleDetail id="10" />)

      // Initially on Season 1
      expect(screen.getByText('— Pilot')).toBeTruthy()

      // Press '2'
      fireEvent.keyDown(window, { key: '2' })

      // Now showing Season 2 episodes
      expect(screen.getByText('— S2 Premiere')).toBeTruthy()
      expect(screen.getByText('— S2 Finale')).toBeTruthy()
    })

    it('ignores shortcuts when user is focused inside an input element', () => {
      vi.mocked(useApi).mockReturnValue({
        data: multiSeasonSeries,
        loading: false,
        error: null,
        mutate: vi.fn(),
        setData: vi.fn(),
      })

      render(<TitleDetail id="10" />)
      vi.mocked(apiFetch).mockClear()

      const input = document.createElement('input')
      document.body.appendChild(input)
      input.focus()

      fireEvent.keyDown(input, { key: 'w' })
      expect(apiFetch).not.toHaveBeenCalled()

      document.body.removeChild(input)
    })
  })

  describe('Ambient Glow Mesh & Dynamic Styling', () => {
    it('sets --cover-accent, --cover-accent-wash, --cover-accent-glow and renders ambientMesh layer when accent_hex is present', () => {
      const accentedSeries: Title = {
        ...mockNormalSeries,
        accent_hex: '#10b981',
      }
      vi.mocked(useApi).mockReturnValue({
        data: accentedSeries,
        loading: false,
        error: null,
        mutate: vi.fn(),
        setData: vi.fn(),
      })

      const { container } = render(<TitleDetail id="10" />)

      const pageEl = container.querySelector('[class*="page"]') as HTMLElement
      expect(pageEl).toBeTruthy()
      expect(pageEl.style.getPropertyValue('--cover-accent')).toBe('#10b981')
      expect(pageEl.style.getPropertyValue('--cover-accent-wash')).toBe('rgba(16, 185, 129, 0.12)')
      expect(pageEl.style.getPropertyValue('--cover-accent-glow')).toBe('rgba(16, 185, 129, 0.24)')

      const ambientMesh = container.querySelector('[class*="ambientMesh"]')
      expect(ambientMesh).toBeTruthy()
    })
  })

  describe('Radarr deletion wiring', () => {
    it('clears radarr_id and downloaded_at, preserves status and rating, and calls invalidate on delete', async () => {
      const initialMovie: Title = {
        ...mockNormalSeries,
        id: 55,
        type: 'movie',
        tmdb_id: 603,
        tvdb_id: null,
        radarr_id: 777,
        downloaded_at: '2026-01-15T10:00:00Z',
        status: 'watching',
        my_rating: 9,
        series_status: null,
        original_title: 'The Matrix',
        names: [{ id: 1, title_id: 55, name: 'The Matrix', language: 'en', is_primary: true }],
      }

      vi.mocked(apiFetch).mockImplementation(async (path: string, init?: RequestInit) => {
        if (path === '/settings') return {}
        if (path === '/admin/arr') return { radarr_std_root_folder: '/movies', radarr_std_quality_profile: '1' }
        if (path.includes('/rootfolder')) return [{ id: 1, path: '/movies' }]
        if (path.includes('/qualityprofile')) return [{ id: 1, name: 'HD' }]
        if (path === '/arr/title/55' && (!init || !init.method || init.method === 'GET')) {
          return {
            app: 'radarr',
            exists: true,
            arr_id: 777,
            monitored: true,
            quality_profile_id: 1,
            root_folder_path: '/movies',
            has_file: true,
          }
        }
        if (path === '/arr/title/55' && init?.method === 'DELETE') {
          return { status: 'ok' }
        }
        return {}
      })

      function StatefulTitleDetail() {
        const [movie, setMovie] = useState<Title | null>(initialMovie)
        vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
          if (endpoint === '/settings') {
            return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
          }
          if (endpoint?.endsWith('/history')) {
            return { data: [], loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
          }
          return {
            data: movie,
            loading: false,
            error: null,
            mutate: vi.fn(),
            setData: (updater: unknown) => {
              setMovie((prev) => (typeof updater === 'function' ? (updater as (p: Title | null) => Title | null)(prev) : (updater as Title | null)))
            },
          }
        })
        return <TitleDetail id="55" />
      }

      render(<StatefulTitleDetail />)

      expect(screen.getAllByText('Manage in Radarr').length).toBeGreaterThanOrEqual(1)
      expect(screen.getByText(/Available/)).toBeTruthy()
      expect(screen.getByText('Watching')).toBeTruthy()
      expect(screen.getByText('9')).toBeTruthy()

      fireEvent.click(screen.getAllByText('Manage in Radarr')[0])

      const deleteBtn = await screen.findByRole('button', { name: /Delete from Radarr/i })
      fireEvent.click(deleteBtn)
      fireEvent.click(screen.getByRole('button', { name: /Confirm permanent deletion/i }))

      await waitFor(() => {
        expect(mockInvalidate).toHaveBeenCalledOnce()
        expect(screen.getAllByText('Send to Radarr').length).toBeGreaterThanOrEqual(1)
      })
      expect(screen.queryByText('Manage in Radarr')).toBeNull()
      expect(screen.queryByText(/Available/)).toBeNull()
      expect(screen.getByText('Watching')).toBeTruthy()
      expect(screen.getByText('9')).toBeTruthy()
    })

    it('keeps movie state intact and does not call invalidate when Radarr deletion fails', async () => {
      const initialMovie: Title = {
        ...mockNormalSeries,
        id: 56,
        type: 'movie',
        tmdb_id: 604,
        tvdb_id: null,
        radarr_id: 778,
        downloaded_at: '2026-01-15T10:00:00Z',
        status: 'watching',
        my_rating: 8,
        series_status: null,
        original_title: 'The Matrix Reloaded',
        names: [{ id: 1, title_id: 56, name: 'The Matrix Reloaded', language: 'en', is_primary: true }],
      }

      const setDataMock = vi.fn()
      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: initialMovie, loading: false, error: null, mutate: vi.fn(), setData: setDataMock }
      })

      vi.mocked(apiFetch).mockImplementation(async (path: string, init?: RequestInit) => {
        if (path === '/admin/arr') return { radarr_std_root_folder: '/movies', radarr_std_quality_profile: '1' }
        if (path.includes('/rootfolder')) return [{ id: 1, path: '/movies' }]
        if (path.includes('/qualityprofile')) return [{ id: 1, name: 'HD' }]
        if (path === '/arr/title/56' && (!init || !init.method || init.method === 'GET')) {
          return {
            app: 'radarr',
            exists: true,
            arr_id: 778,
            monitored: true,
            quality_profile_id: 1,
            root_folder_path: '/movies',
            has_file: true,
          }
        }
        if (path === '/arr/title/56' && init?.method === 'DELETE') {
          throw new Error('Radarr error 500')
        }
        return {}
      })

      render(<TitleDetail id="56" />)
      fireEvent.click(screen.getAllByText('Manage in Radarr')[0])

      const deleteBtn = await screen.findByRole('button', { name: /Delete from Radarr/i })
      fireEvent.click(deleteBtn)
      fireEvent.click(screen.getByRole('button', { name: /Confirm permanent deletion/i }))

      await waitFor(() => {
        expect(screen.getByRole('alert').textContent).toContain('Radarr error 500')
      })
      expect(setDataMock).not.toHaveBeenCalled()
      expect(mockInvalidate).not.toHaveBeenCalled()
    })
  })

  describe('Sonarr deletion wiring', () => {
    function buildLinkedSeries(overrides: Partial<Title> = {}): Title {
      return {
        ...mockNormalSeries,
        id: 65,
        type: 'series',
        tvdb_id: 81189,
        sonarr_id: 42,
        sonarr_deleted_at: null,
        downloaded_at: '2026-01-15T10:00:00Z',
        status: 'watching',
        my_rating: 9,
        personal_notes: 'Keep watching season one',
        watch_count: 2,
        first_watched_at: '2025-11-01T10:00:00Z',
        last_watched_at: '2026-01-10T10:00:00Z',
        total_watch_minutes: 90,
        original_title: 'Breaking Bad',
        names: [{ id: 1, title_id: 65, name: 'Breaking Bad', language: 'en', is_primary: true }],
        seasons: [
          {
            id: 651,
            title_id: 65,
            season_number: 1,
            total_episodes: 2,
            episode_count: 2,
            watched_count: 1,
            episodes: [
              {
                id: 6501,
                season_id: 651,
                episode: 1,
                name: 'Pilot',
                air_date: '2008-01-20',
                watched: true,
                first_watched_at: '2025-11-01T10:00:00Z',
                last_watched_at: '2025-11-01T10:00:00Z',
                downloaded_at: '2026-01-15T10:00:00Z',
              },
              {
                id: 6502,
                season_id: 651,
                episode: 2,
                name: "Cat's in the Bag...",
                air_date: '2008-01-27',
                watched: false,
                first_watched_at: null,
                last_watched_at: null,
                downloaded_at: '2026-01-15T10:00:00Z',
              },
            ],
          },
          {
            id: 652,
            title_id: 65,
            season_number: 2,
            total_episodes: 1,
            episode_count: 1,
            watched_count: 0,
            episodes: [
              {
                id: 6503,
                season_id: 652,
                episode: 1,
                name: 'Seven Thirty-Seven',
                air_date: '2009-03-08',
                watched: false,
                first_watched_at: null,
                last_watched_at: null,
                downloaded_at: '2026-01-16T10:00:00Z',
              },
            ],
          },
        ],
        next_episode: {
          id: 6502,
          season_id: 651,
          episode: 2,
          season_number: 1,
          name: "Cat's in the Bag...",
          air_date: '2008-01-27',
          downloaded_at: '2026-01-15T10:00:00Z',
          is_tba: false,
        },
        ...overrides,
      }
    }

    function mockSonarrApis(opts?: { deleteError?: Error }) {
      vi.mocked(apiFetch).mockImplementation(async (path: string, init?: RequestInit) => {
        if (path === '/settings') return {}
        if (path === '/admin/arr') return { sonarr_std_root_folder: '/tv', sonarr_std_quality_profile: '1' }
        if (path.includes('/rootfolder')) return [{ id: 1, path: '/tv' }]
        if (path.includes('/qualityprofile')) return [{ id: 1, name: 'HD-1080p' }]
        if (path === '/arr/title/65' && (!init || !init.method || init.method === 'GET')) {
          return {
            app: 'sonarr',
            exists: true,
            arr_id: 42,
            status: 'continuing',
            monitored: true,
            quality_profile_id: 1,
            root_folder_path: '/tv',
            has_file: true,
            episode_file_count: 3,
            total_episode_count: 3,
            size_on_disk: 4 * 1024 ** 3,
            seasons: [
              { season_number: 1, monitored: true, episode_file_count: 2, total_episode_count: 2, size_on_disk: 2 * 1024 ** 3 },
              { season_number: 2, monitored: true, episode_file_count: 1, total_episode_count: 1, size_on_disk: 2 * 1024 ** 3 },
            ],
          }
        }
        if (path === '/arr/title/65' && init?.method === 'DELETE') {
          if (opts?.deleteError) throw opts.deleteError
          return { status: 'ok' }
        }
        return {}
      })
    }

    it('clears sonarr_id and all downloaded_at fields, sets sonarr_deleted_at when exclusion is checked, preserves metadata, and invalidates store', async () => {
      const initialSeries = buildLinkedSeries()
      mockSonarrApis()

      let latestSeries: Title | null = initialSeries
      function StatefulSeriesDetail() {
        const [series, setSeries] = useState<Title | null>(initialSeries)
        latestSeries = series
        vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
          if (endpoint === '/settings') {
            return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
          }
          return {
            data: series,
            loading: false,
            error: null,
            mutate: vi.fn(),
            setData: (updater: unknown) => {
              setSeries((prev) =>
                typeof updater === 'function' ? (updater as (p: Title | null) => Title | null)(prev) : (updater as Title | null)
              )
            },
          }
        })
        return <TitleDetail id="65" />
      }

      render(<StatefulSeriesDetail />)

      expect(screen.getAllByText('Manage in Sonarr').length).toBeGreaterThanOrEqual(1)
      expect(screen.getByText(/✓ Available/)).toBeTruthy()
      expect(screen.getAllByLabelText('Available').length).toBe(2)
      expect(screen.getByText('Watching')).toBeTruthy()
      expect(screen.getByText('9')).toBeTruthy()
      expect(screen.getByText('×2')).toBeTruthy()
      expect((screen.getByLabelText('Personal Notes') as HTMLTextAreaElement).value).toBe('Keep watching season one')

      fireEvent.click(screen.getAllByText('Manage in Sonarr')[0])
      fireEvent.click(await screen.findByRole('button', { name: 'Delete from Sonarr' }))
      fireEvent.click(screen.getByRole('button', { name: 'Confirm permanent deletion' }))

      await waitFor(() => {
        expect(mockInvalidate).toHaveBeenCalledOnce()
        expect(screen.getAllByText('Re-add to Sonarr').length).toBeGreaterThanOrEqual(1)
      })

      expect(apiFetch).toHaveBeenCalledWith(
        '/arr/title/65',
        expect.objectContaining({
          method: 'DELETE',
          body: JSON.stringify({ delete_files: true, add_import_exclusion: true }),
        })
      )
      expect(screen.getByText('Deleted')).toBeTruthy()
      expect(screen.queryByText('Manage in Sonarr')).toBeNull()
      expect(screen.queryByText('Send to Sonarr')).toBeNull()
      expect(screen.queryByText(/Available/)).toBeNull()
      expect(screen.queryAllByLabelText('Available')).toEqual([])

      expect(screen.getByText('Watching')).toBeTruthy()
      expect(screen.getByText('9')).toBeTruthy()
      expect(screen.getByText('×2')).toBeTruthy()
      expect((screen.getByLabelText('Personal Notes') as HTMLTextAreaElement).value).toBe('Keep watching season one')

      expect(latestSeries?.sonarr_id).toBeNull()
      expect(latestSeries?.downloaded_at).toBeNull()
      expect(latestSeries?.sonarr_deleted_at).toBeTruthy()
      expect(Number.isNaN(Date.parse(latestSeries?.sonarr_deleted_at ?? ''))).toBe(false)
      expect(latestSeries?.next_episode?.downloaded_at).toBeNull()
      expect(latestSeries?.seasons.flatMap((ss) => ss.episodes).every((ep) => ep.downloaded_at === null)).toBe(true)
      expect(latestSeries?.watch_count).toBe(2)
      expect(latestSeries?.last_watched_at).toBe('2026-01-10T10:00:00Z')
    })

    it('clears sonarr_deleted_at and transitions to "Send to Sonarr" when add_import_exclusion is unchecked', async () => {
      const initialSeries = buildLinkedSeries({ sonarr_deleted_at: '2025-12-01T00:00:00Z' })
      mockSonarrApis()

      let latestSeries: Title | null = initialSeries
      function StatefulSeriesDetail() {
        const [series, setSeries] = useState<Title | null>(initialSeries)
        latestSeries = series
        vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
          if (endpoint === '/settings') {
            return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
          }
          return {
            data: series,
            loading: false,
            error: null,
            mutate: vi.fn(),
            setData: (updater: unknown) => {
              setSeries((prev) =>
                typeof updater === 'function' ? (updater as (p: Title | null) => Title | null)(prev) : (updater as Title | null)
              )
            },
          }
        })
        return <TitleDetail id="65" />
      }

      render(<StatefulSeriesDetail />)

      fireEvent.click(screen.getAllByText('Manage in Sonarr')[0])
      fireEvent.click(await screen.findByRole('button', { name: 'Delete from Sonarr' }))

      const exclusionCheckbox = screen.getByRole('checkbox') as HTMLInputElement
      expect(exclusionCheckbox.checked).toBe(true)
      fireEvent.click(exclusionCheckbox)
      expect(exclusionCheckbox.checked).toBe(false)

      fireEvent.click(screen.getByRole('button', { name: 'Confirm permanent deletion' }))

      await waitFor(() => {
        expect(mockInvalidate).toHaveBeenCalledOnce()
        expect(screen.getAllByText('Send to Sonarr').length).toBeGreaterThanOrEqual(1)
      })

      expect(apiFetch).toHaveBeenCalledWith(
        '/arr/title/65',
        expect.objectContaining({
          method: 'DELETE',
          body: JSON.stringify({ delete_files: true, add_import_exclusion: false }),
        })
      )
      expect(screen.queryByText('Re-add to Sonarr')).toBeNull()
      expect(screen.queryByText('Deleted')).toBeNull()
      expect(screen.queryByText(/Available/)).toBeNull()
      expect(screen.queryAllByLabelText('Available')).toEqual([])

      expect(latestSeries?.sonarr_id).toBeNull()
      expect(latestSeries?.sonarr_deleted_at).toBeNull()
      expect(latestSeries?.downloaded_at).toBeNull()
      expect(latestSeries?.next_episode?.downloaded_at).toBeNull()
      expect(latestSeries?.seasons.flatMap((ss) => ss.episodes).every((ep) => ep.downloaded_at === null)).toBe(true)
    })

    it('keeps series state intact and does not call invalidate when Sonarr deletion fails', async () => {
      const initialSeries = buildLinkedSeries()
      const setDataMock = vi.fn()
      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: initialSeries, loading: false, error: null, mutate: vi.fn(), setData: setDataMock }
      })
      mockSonarrApis({ deleteError: new Error('Sonarr error 500') })

      render(<TitleDetail id="65" />)
      fireEvent.click(screen.getAllByText('Manage in Sonarr')[0])
      fireEvent.click(await screen.findByRole('button', { name: 'Delete from Sonarr' }))
      fireEvent.click(screen.getByRole('button', { name: 'Confirm permanent deletion' }))

      await waitFor(() => {
        expect(screen.getByRole('alert').textContent).toContain('Sonarr error 500')
      })
      expect(setDataMock).not.toHaveBeenCalled()
      expect(mockInvalidate).not.toHaveBeenCalled()
      expect(screen.getAllByLabelText('Available').length).toBe(2)
    })

    it('handles boundary series payloads without next_episode or episodes in applyArrDeletedToTitle', () => {
      const bareSeries: Title = {
        ...mockNormalSeries,
        id: 66,
        sonarr_id: 99,
        downloaded_at: '2026-01-15T10:00:00Z',
        seasons: [
          {
            id: 1,
            title_id: 66,
            season_number: 1,
            total_episodes: 0,
            episodes: undefined as unknown as Title['seasons'][number]['episodes'],
          },
        ],
      }

      const cleared = applyArrDeletedToTitle(bareSeries, false)
      expect(cleared.sonarr_id).toBeNull()
      expect(cleared.sonarr_deleted_at).toBeNull()
      expect(cleared.downloaded_at).toBeNull()
      expect(cleared.seasons[0].episodes).toEqual([])
      expect('next_episode' in cleared).toBe(false)
    })
  })

  describe('auto_open_imdb_on_rate setting', () => {
    const unratedMovie: Title = {
      ...mockNormalSeries,
      id: 77,
      type: 'movie',
      imdb_id: 'tt1375666',
      tmdb_id: 27205,
      tvdb_id: null,
      my_rating: null,
      series_status: null,
      original_title: 'Inception',
      names: [{ id: 1, title_id: 77, name: 'Inception', language: 'en', is_primary: true }],
    }

    it('opens IMDb automatically on inline rate when auto_open_imdb_on_rate is true', async () => {
      const openSpy = vi.spyOn(window, 'open').mockImplementation(() => null)
      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: { auto_open_imdb_on_rate: true }, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: unratedMovie, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
      })
      vi.mocked(apiFetch).mockResolvedValue({ ...unratedMovie, my_rating: 9 })

      render(<TitleDetail id="77" />)
      expect(screen.getByTestId('rate-strip-imdb-badge')).not.toBeNull()
      fireEvent.click(screen.getByRole('button', { name: 'Rate 9/10' }))

      await waitFor(() => {
        expect(apiFetch).toHaveBeenCalledWith('/titles/77', expect.objectContaining({
          method: 'PATCH',
          body: JSON.stringify({ my_rating: 9 }),
        }))
      })
      expect(openSpy).toHaveBeenCalledTimes(1)
      expect(openSpy).toHaveBeenCalledWith('https://www.imdb.com/title/tt1375666/', '_blank', 'noopener,noreferrer')
      openSpy.mockRestore()
    })

    it('does not open IMDb on inline rate when auto_open_imdb_on_rate is false', async () => {
      const openSpy = vi.spyOn(window, 'open').mockImplementation(() => null)
      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: { auto_open_imdb_on_rate: false }, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: unratedMovie, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
      })
      vi.mocked(apiFetch).mockResolvedValue({ ...unratedMovie, my_rating: 9 })

      render(<TitleDetail id="77" />)
      expect(screen.queryByTestId('rate-strip-imdb-badge')).toBeNull()
      fireEvent.click(screen.getByRole('button', { name: 'Rate 9/10' }))

      await waitFor(() => {
        expect(apiFetch).toHaveBeenCalledWith('/titles/77', expect.objectContaining({
          method: 'PATCH',
          body: JSON.stringify({ my_rating: 9 }),
        }))
      })
      expect(openSpy).not.toHaveBeenCalled()
      openSpy.mockRestore()
    })

    it('keeps Save & rate working in Edit rating drawer when auto_open_imdb_on_rate is false', async () => {
      const openSpy = vi.spyOn(window, 'open').mockImplementation(() => null)
      const ratedMovie: Title = { ...unratedMovie, my_rating: 8 }
      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: { auto_open_imdb_on_rate: false }, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: ratedMovie, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
      })
      vi.mocked(apiFetch).mockResolvedValue({ ...ratedMovie, my_rating: 9 })

      const { container } = render(<TitleDetail id="77" />)
      const editRatingBtn = container.querySelector('button.btnEditRating')
      expect(editRatingBtn).not.toBeNull()
      fireEvent.click(editRatingBtn!)
      expect(await screen.findByText('Save rating')).not.toBeNull()
      fireEvent.click(await screen.findByRole('button', { name: 'Rate 9/10' }))
      fireEvent.click(screen.getByText('Save & rate'))

      await waitFor(() => {
        expect(apiFetch).toHaveBeenCalledWith('/titles/77', expect.objectContaining({
          method: 'PATCH',
          body: JSON.stringify({ my_rating: 9 }),
        }))
      })
      expect(openSpy).toHaveBeenCalledTimes(1)
      expect(openSpy).toHaveBeenCalledWith('https://www.imdb.com/title/tt1375666/', '_blank', 'noopener,noreferrer')
      openSpy.mockRestore()
    })

    it('hides Save rating button in Edit rating drawer when auto_open_imdb_on_rate is true and title has IMDb ID', async () => {
      const ratedMovie: Title = { ...unratedMovie, my_rating: 8 }
      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: { auto_open_imdb_on_rate: true }, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: ratedMovie, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
      })

      const { container } = render(<TitleDetail id="77" />)
      const editRatingBtn = container.querySelector('button.btnEditRating')
      expect(editRatingBtn).not.toBeNull()
      fireEvent.click(editRatingBtn!)

      expect(await screen.findByText('Save & rate')).not.toBeNull()
      expect(screen.queryByText('Save rating')).toBeNull()
    })

    it('separates crew and actors with Actors header, clamps actors to 10 by default and expands on toggle click', () => {
      const credits = Array.from({ length: 15 }, (_, i) => ({
        name: `Person ${i + 1}`,
        role: i === 0 ? 'Director' : i === 1 ? 'Writer' : 'Actor',
      }))
      const movieWithManyCredits: Title = {
        ...unratedMovie,
        credits: JSON.stringify(credits),
      }
      vi.mocked(useApi).mockReturnValue({
        data: movieWithManyCredits,
        loading: false,
        error: null,
        mutate: vi.fn(),
        setData: vi.fn(),
      })

      render(<TitleDetail id="88" />)

      // Crew entries and Actors section header are present
      expect(screen.getByText('Person 1')).not.toBeNull()
      expect(screen.getByText('Director')).not.toBeNull()
      expect(screen.getByText('Person 2')).not.toBeNull()
      expect(screen.getByText('Writer')).not.toBeNull()
      expect(screen.getByText('Actors')).not.toBeNull()

      // First 10 actors (Person 3 to Person 12) are rendered
      expect(screen.getByText('Person 3')).not.toBeNull()
      expect(screen.getByText('Person 12')).not.toBeNull()
      // 11th actor (Person 13) is clamped
      expect(screen.queryByText('Person 13')).toBeNull()

      const toggleBtn = screen.getByText('Show more')
      fireEvent.click(toggleBtn)

      expect(screen.getByText('Person 13')).not.toBeNull()
      expect(screen.getByText('Person 15')).not.toBeNull()
      expect(screen.getByText('Show less')).not.toBeNull()

      fireEvent.click(screen.getByText('Show less'))
      expect(screen.queryByText('Person 13')).toBeNull()
      expect(screen.getByText('Show more')).not.toBeNull()
    })

    it('renders only actors directly without redundant Actors header when no crew exists', () => {
      const credits = [
        { name: 'Actor One', role: 'Character 1' },
        { name: 'Actor Two', role: 'Character 2' },
      ]
      vi.mocked(useApi).mockReturnValue({
        data: { ...unratedMovie, credits: JSON.stringify(credits) },
        loading: false,
        error: null,
        mutate: vi.fn(),
        setData: vi.fn(),
      })

      render(<TitleDetail id="89" />)

      expect(screen.getByText('Actor One')).not.toBeNull()
      expect(screen.getByText('Character 1')).not.toBeNull()
      expect(screen.getByText('Actor Two')).not.toBeNull()
      // "Actors" sub-header is not rendered when there is no crew to distinguish from
      expect(screen.queryByText('Actors')).toBeNull()
    })

    it('renders only crew without Actors section when no actors exist', () => {
      const credits = [
        { name: 'Directing Legend', role: 'Director' },
        { name: 'Music Maestro', role: 'Composer' },
      ]
      vi.mocked(useApi).mockReturnValue({
        data: { ...unratedMovie, credits: JSON.stringify(credits) },
        loading: false,
        error: null,
        mutate: vi.fn(),
        setData: vi.fn(),
      })

      render(<TitleDetail id="90" />)

      expect(screen.getByText('Directing Legend')).not.toBeNull()
      expect(screen.getByText('Director')).not.toBeNull()
      expect(screen.getByText('Music Maestro')).not.toBeNull()
      expect(screen.getByText('Composer')).not.toBeNull()
      expect(screen.queryByText('Actors')).toBeNull()
    })

    it('localizes crew and generic Actor role labels and links each credit with matching ?role= filter', () => {
      const credits = [
        { name: 'Denis Villeneuve', role: 'Director' },
        { name: 'Jon Spaihts', role: 'Writer' },
        { name: 'Hans Zimmer', role: 'Composer' },
        { name: 'Timothée Chalamet', role: 'Paul Atreides' }, // i18n-ignore
        { name: 'Background Extra', role: 'Actor' },
      ]
      vi.mocked(useApi).mockReturnValue({
        data: { ...unratedMovie, credits: JSON.stringify(credits) },
        loading: false,
        error: null,
        mutate: vi.fn(),
        setData: vi.fn(),
      })

      render(<TitleDetail id="91" />)

      const directorLink = screen.getByRole('link', { name: 'Denis Villeneuve' })
      expect(directorLink.getAttribute('href')).toBe('/person/Denis%20Villeneuve?role=director')
      fireEvent.click(directorLink)
      expect(mockRoute).toHaveBeenCalledWith('/person/Denis%20Villeneuve?role=director')

      const writerLink = screen.getByRole('link', { name: 'Jon Spaihts' })
      expect(writerLink.getAttribute('href')).toBe('/person/Jon%20Spaihts?role=writer')

      const composerLink = screen.getByRole('link', { name: 'Hans Zimmer' })
      expect(composerLink.getAttribute('href')).toBe('/person/Hans%20Zimmer?role=composer')

      const actorLink = screen.getByRole('link', { name: 'Timothée Chalamet' }) // i18n-ignore
      expect(actorLink.getAttribute('href')).toBe('/person/Timoth%C3%A9e%20Chalamet?role=actor')
      expect(screen.getByText('Paul Atreides')).not.toBeNull()

      cleanup()
      setLocale('fr')
      render(<TitleDetail id="91" />)

      expect(screen.getByText('Réalisateur')).not.toBeNull() // i18n-ignore
      expect(screen.getByText('Scénariste')).not.toBeNull() // i18n-ignore
      expect(screen.getByText('Compositeur')).not.toBeNull()
      expect(screen.getByText('Acteur')).not.toBeNull()
      expect(screen.getByText('Paul Atreides')).not.toBeNull()
    })
  })

  describe('Rewatch & Watch History Integration', () => {
    const completedMovie: Title = {
      ...mockNormalSeries,
      id: 20,
      type: 'movie',
      tmdb_id: 27205,
      tvdb_id: null,
      status: 'completed',
      series_status: null,
      runtime: 120,
      total_watch_minutes: 240,
      watch_count: 2,
      last_watched_at: '2026-10-01T12:00:00Z',
      original_title: 'Interstellar',
      names: [{ id: 1, title_id: 20, name: 'Interstellar', language: 'en', is_primary: true }],
    }

    it('renders ×N badge only when watch_count > 1 and + Rewatch only when completed (EN & FR)', () => {
      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        if (endpoint?.endsWith('/history')) {
          return { data: [], loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: completedMovie, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
      })

      render(<TitleDetail id="20" />)
      expect(screen.getByText('×2')).toBeTruthy()
      expect(screen.queryByText('+ Rewatch')).toBeNull()
      fireEvent.click(screen.getByTestId('open-history-btn'))
      expect(screen.getByText('+ Rewatch')).toBeTruthy()

      cleanup()
      setLocale('fr')
      render(<TitleDetail id="20" />)
      fireEvent.click(screen.getByTestId('open-history-btn'))
      expect(screen.getByText('+ Revisionnage')).toBeTruthy()

      cleanup()
      setLocale('en')
      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        if (endpoint?.endsWith('/history')) {
          return { data: [], loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return {
          data: { ...completedMovie, status: 'watching', watch_count: 1 },
          loading: false,
          error: null,
          mutate: vi.fn(),
          setData: vi.fn(),
        }
      })
      render(<TitleDetail id="20" />)
      expect(screen.queryByText('×1')).toBeNull()
      fireEvent.click(screen.getByTestId('open-history-btn'))
      expect(screen.queryByText('+ Rewatch')).toBeNull()
    })

    it('opens RewatchSheet, records rewatch, and updates watch_count and total_watch_minutes', async () => {
      const updatedMovie: Title = {
        ...completedMovie,
        watch_count: 3,
        total_watch_minutes: 360,
        last_watched_at: '2026-11-15T12:00:00Z',
      }
      vi.mocked(apiFetch).mockResolvedValueOnce(updatedMovie)

      function StatefulMovieDetail() {
        const [movie, setMovie] = useState<Title | null>(completedMovie)
        vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
          if (endpoint === '/settings') {
            return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
          }
          if (endpoint?.endsWith('/history')) {
            return { data: [], loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
          }
          return {
            data: movie,
            loading: false,
            error: null,
            mutate: vi.fn(),
            setData: (updater: unknown) => {
              setMovie((prev) =>
                typeof updater === 'function'
                  ? (updater as (p: Title | null) => Title | null)(prev)
                  : (updater as Title | null)
              )
            },
          }
        })
        return <TitleDetail id="20" />
      }

      render(<StatefulMovieDetail />)
      expect(screen.getByText('×2')).toBeTruthy()
      expect(screen.getByText('4h')).toBeTruthy()

      fireEvent.click(screen.getByTestId('open-history-btn'))
      fireEvent.click(screen.getByRole('button', { name: '+ Rewatch' }))
      const dateInput = await screen.findByLabelText('Watch date')
      fireEvent.input(dateInput, { target: { value: '2026-11-15' } })
      fireEvent.click(screen.getByRole('button', { name: 'Save rewatch' }))

      await waitFor(() => {
        expect(apiFetch).toHaveBeenCalledWith('/titles/20/rewatch', {
          method: 'POST',
          body: JSON.stringify({ scope: 'movie', watched_at: '2026-11-15' }),
        })
      })
      await waitFor(() => {
        expect(screen.getByText('×3')).toBeTruthy()
        expect(screen.getByText('6h')).toBeTruthy()
      })
      expect(screen.queryByRole('dialog', { name: 'Log rewatch' })).toBeNull()
      expect(mockInvalidate).toHaveBeenCalledOnce()
    })

    it('updates TitleDetail when TitleHistory deletes and undo-restores an episode event', async () => {
      const completedSeries: Title = {
        ...mockNormalSeries,
        id: 30,
        status: 'completed',
        series_status: 'ended',
        runtime: 45,
        total_watch_minutes: 45,
        watch_count: 1,
        last_watched_at: '2026-10-01T12:00:00Z',
        seasons: [
          {
            id: 301,
            title_id: 30,
            season_number: 1,
            total_episodes: 1,
            episodes: [
              {
                id: 3001,
                season_id: 301,
                episode: 1,
                name: 'Pilot',
                air_date: '2024-01-01',
                watched: true,
                first_watched_at: '2026-10-01T12:00:00Z',
                last_watched_at: '2026-10-01T12:00:00Z',
              },
            ],
          },
        ],
      }

      const historyPayload: EpisodeHistory[] = [
        {
          episode_id: 3001,
          episode_name: 'Pilot',
          season_number: 1,
          episode_number: 1,
          watch_count: 1,
          last_watched_at: '2026-10-01T12:00:00Z',
          watches: ['2026-10-01T12:00:00Z'],
          events: [{ id: 901, source: 'manual', created_at: '2026-10-01T12:00:00Z' }],
        },
      ]

      const revertedSeries: Title = {
        ...completedSeries,
        status: 'watching',
        total_watch_minutes: 0,
        watch_count: 0,
        last_watched_at: undefined,
        seasons: [
          {
            ...completedSeries.seasons[0],
            episodes: [{ ...completedSeries.seasons[0].episodes[0], watched: false }],
          },
        ],
      }

      vi.mocked(apiFetch)
        .mockResolvedValueOnce({
          title: revertedSeries,
          deleted_event: {
            id: 901,
            title_id: 30,
            episode_id: 3001,
            source: 'manual',
            raw_payload: null,
            created_at: '2026-10-01T12:00:00Z',
          },
          previous_status: 'completed',
        })
        .mockResolvedValueOnce(completedSeries)

      function StatefulSeriesDetail() {
        const [series, setSeries] = useState<Title | null>(completedSeries)
        vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
          if (endpoint === '/settings') {
            return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
          }
          if (endpoint === '/titles/30/history') {
            return { data: historyPayload, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
          }
          return {
            data: series,
            loading: false,
            error: null,
            mutate: vi.fn(),
            setData: (updater: unknown) => {
              setSeries((prev) =>
                typeof updater === 'function'
                  ? (updater as (p: Title | null) => Title | null)(prev)
                  : (updater as Title | null)
              )
            },
          }
        })
        return <TitleDetail id="30" />
      }

      render(<StatefulSeriesDetail />)
      expect(screen.getByText('Completed')).toBeTruthy()
      expect(screen.queryByRole('button', { name: '+ Rewatch' })).toBeNull()

      fireEvent.click(screen.getByTestId('open-history-btn'))
      expect(screen.getByRole('button', { name: '+ Rewatch' })).toBeTruthy()
      fireEvent.click(screen.getByRole('button', { name: /S1 E1 — Pilot/, expanded: false }))
      fireEvent.click(screen.getByRole('button', { name: 'Delete watch event' }))

      await waitFor(() => {
        expect(screen.getByText('Watching')).toBeTruthy()
      })
      expect(screen.queryByRole('button', { name: '+ Rewatch' })).toBeNull()
      expect(mockShowUndo).toHaveBeenCalledOnce()

      await mockShowUndo.mock.calls[0][0].onUndo()
      await waitFor(() => {
        expect(screen.getByText('Completed')).toBeTruthy()
      })
      expect(screen.getByRole('button', { name: '+ Rewatch' })).toBeTruthy()
    })

    it('suppresses season and episode keyboard shortcuts while RewatchSheet is open', async () => {
      const completedTwoSeasonSeries: Title = {
        ...mockNormalSeries,
        id: 31,
        status: 'completed',
        series_status: 'ended',
        seasons: [
          {
            id: 401,
            title_id: 31,
            season_number: 1,
            total_episodes: 1,
            episodes: [
              { id: 4001, season_id: 401, episode: 1, name: 'S1 First', air_date: '2024-01-01', watched: true, first_watched_at: null, last_watched_at: null },
            ],
          },
          {
            id: 402,
            title_id: 31,
            season_number: 2,
            total_episodes: 1,
            episodes: [
              { id: 4002, season_id: 402, episode: 1, name: 'S2 First', air_date: '2024-02-01', watched: true, first_watched_at: null, last_watched_at: null },
            ],
          },
        ],
      }

      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        if (endpoint?.endsWith('/history')) {
          return { data: [], loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: completedTwoSeasonSeries, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
      })

      render(<TitleDetail id="31" />)
      expect(screen.getByText('— S2 First')).toBeTruthy()

      fireEvent.click(screen.getByTestId('open-history-btn'))
      fireEvent.click(screen.getByRole('button', { name: '+ Rewatch' }))
      await screen.findByRole('dialog', { name: 'Log rewatch' })

      fireEvent.keyDown(window, { key: '1' })
      expect(screen.queryByText('— S1 First')).toBeNull()
      expect(screen.getByText('— S2 First')).toBeTruthy()
    })
  })

  describe('RecommendationsCarousel integration', () => {
    const movieWithTmdb: Title = {
      ...mockNormalSeries,
      id: 100,
      type: 'movie',
      tmdb_id: 27205,
      tvdb_id: null,
      series_status: null,
      original_title: 'Inception',
      names: [{ id: 1, title_id: 100, name: 'Inception', language: 'en', is_primary: true }],
    }

    const recUnownedMovie: TMDBDiscoveryItem = {
      tmdb_id: 157336,
      media_type: 'movie',
      type: 'movie',
      title: 'Interstellar',
      year: 2014,
      cover_url: 'https://image.tmdb.org/t/p/w500/interstellar.jpg',
      vote_average: 8.4,
      popularity: 110,
      is_anime: false,
      in_library: false,
    }

    const recOwnedAnimeSeries: TMDBDiscoveryItem = {
      tmdb_id: 37854,
      media_type: 'tv',
      type: 'series',
      title: 'Steins;Gate',
      year: 2011,
      cover_url: 'https://image.tmdb.org/t/p/w500/sg.jpg',
      vote_average: 8.9,
      popularity: 95,
      is_anime: true,
      in_library: true,
      local_title_id: 42,
      status: 'completed',
      my_rating: 10,
      imdb_id: 'tt1910272',
    }

    const recUnownedSeries: TMDBDiscoveryItem = {
      tmdb_id: 1396,
      media_type: 'tv',
      type: 'series',
      title: 'Breaking Bad',
      year: 2008,
      cover_url: null,
      vote_average: 8.9,
      popularity: 140,
      is_anime: false,
      in_library: false,
    }

    let originalMatchMedia: typeof window.matchMedia
    let originalIntersectionObserver: typeof window.IntersectionObserver

    const stubMatchMedia = (matches: boolean) => {
      window.matchMedia = vi.fn().mockImplementation((query: string) => ({
        matches,
        media: query,
        onchange: null,
        addListener: vi.fn(),
        removeListener: vi.fn(),
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
        dispatchEvent: vi.fn(),
      }))
    }

    const installMockIntersectionObserver = () => {
      let callback: IntersectionObserverCallback | null = null
      const observe = vi.fn()
      const disconnect = vi.fn()
      class MockIntersectionObserver implements IntersectionObserver {
        readonly root: Element | Document | null = null
        readonly rootMargin: string = ''
        readonly scrollMargin: string = ''
        readonly thresholds: ReadonlyArray<number> = []
        constructor(cb: IntersectionObserverCallback) {
          callback = cb
        }
        observe = observe
        unobserve = vi.fn()
        disconnect = disconnect
        takeRecords = () => []
      }
      vi.stubGlobal('IntersectionObserver', MockIntersectionObserver)
      return {
        observe,
        disconnect,
        trigger: (isIntersecting: boolean) => {
          callback?.(
            [{ isIntersecting } as IntersectionObserverEntry],
            {} as IntersectionObserver
          )
        },
      }
    }

    beforeEach(() => {
      originalMatchMedia = window.matchMedia
      originalIntersectionObserver = window.IntersectionObserver
      setPreferredMetadataLanguage('fr')
      mockInvalidate.mockResolvedValue(undefined)
    })

    afterEach(() => {
      window.matchMedia = originalMatchMedia
      if (originalIntersectionObserver === undefined) {
        // @ts-expect-error restoring undefined IntersectionObserver in jsdom
        delete window.IntersectionObserver
      } else {
        window.IntersectionObserver = originalIntersectionObserver
      }
      setPreferredMetadataLanguage('fr')
    })

    it('omits RecommendationsCarousel when tmdb_id is null or 0', () => {
      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: { ...movieWithTmdb, tmdb_id: null }, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
      })

      render(<TitleDetail id="100" />)
      expect(screen.queryByText('Similar recommendations')).toBeNull()
      expect(getTitleRecommendations).not.toHaveBeenCalled()

      cleanup()
      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: { ...movieWithTmdb, tmdb_id: 0 }, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
      })

      render(<TitleDetail id="100" />)
      expect(screen.queryByText('Similar recommendations')).toBeNull()
      expect(getTitleRecommendations).not.toHaveBeenCalled()
    })

    it('safely handles undefined IntersectionObserver without crashing and supports manual expand', async () => {
      // @ts-expect-error simulating environment without IntersectionObserver
      delete window.IntersectionObserver
      stubMatchMedia(true)
      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: movieWithTmdb, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
      })
      vi.mocked(getTitleRecommendations).mockResolvedValueOnce([recUnownedMovie])

      render(<TitleDetail id="100" />)

      const toggleBtn = screen.getByRole('button', { name: /Similar recommendations/i })
      expect(toggleBtn.getAttribute('aria-expanded')).toBe('false')
      expect(getTitleRecommendations).not.toHaveBeenCalled()

      fireEvent.click(toggleBtn)

      await waitFor(() => {
        expect(getTitleRecommendations).toHaveBeenCalledWith(100, expect.any(AbortSignal))
        expect(screen.getByText('Interstellar')).toBeTruthy()
      })
      expect(toggleBtn.getAttribute('aria-expanded')).toBe('true')
    })

    it('lazy-loads via IntersectionObserver on desktop/tablet, renders cards/badges/links, and supports Hide in library', async () => {
      stubMatchMedia(true)
      const io = installMockIntersectionObserver()
      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: movieWithTmdb, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
      })
      vi.mocked(getTitleRecommendations).mockResolvedValueOnce([
        recUnownedMovie,
        recOwnedAnimeSeries,
      ])

      render(<TitleDetail id="100" />)

      expect(io.observe).toHaveBeenCalledOnce()
      expect(getTitleRecommendations).not.toHaveBeenCalled()

      io.trigger(true)

      await waitFor(() => {
        expect(getTitleRecommendations).toHaveBeenCalledWith(100, expect.any(AbortSignal))
        expect(screen.getByText('Interstellar')).toBeTruthy()
        expect(screen.getByText('Steins;Gate')).toBeTruthy()
      })

      expect(io.disconnect).toHaveBeenCalled()
      expect(screen.getByText('2014')).toBeTruthy()
      expect(screen.getByText('★ 8.4')).toBeTruthy()
      expect(screen.getByText('Anime')).toBeTruthy()
      expect(screen.getByText('Completed')).toBeTruthy()
      expect(screen.getByText('★ 10/10')).toBeTruthy()

      // Owned card links to /title/42 and routes on click
      const ownedLink = screen.getByRole('link', { name: 'Steins;Gate' })
      expect(ownedLink.getAttribute('href')).toBe('/title/42')
      fireEvent.click(ownedLink)
      expect(mockRoute).toHaveBeenCalledWith('/title/42')

      // External links exist for TMDB and IMDb
      const externalTmdbLinks = screen.getAllByRole('link', { name: 'Open on TMDB' })
      expect(externalTmdbLinks.length).toBe(2)
      expect(externalTmdbLinks[0].getAttribute('href')).toBe('https://www.themoviedb.org/movie/157336')
      const imdbLink = screen.getByRole('link', { name: 'Open on IMDb' })
      expect(imdbLink.getAttribute('href')).toBe('https://www.imdb.com/title/tt1910272/')

      // Hide in library toggle filters owned card
      const hideChip = screen.getByRole('button', { name: 'Hide in library' })
      expect(hideChip.getAttribute('aria-pressed')).toBe('false')
      fireEvent.click(hideChip)
      expect(hideChip.getAttribute('aria-pressed')).toBe('true')
      expect(screen.queryByText('Steins;Gate')).toBeNull()
      expect(screen.getByText('Interstellar')).toBeTruthy()
    })

    it('hides section silently when IntersectionObserver auto-loads empty array', async () => {
      stubMatchMedia(true)
      const io = installMockIntersectionObserver()
      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: movieWithTmdb, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
      })
      vi.mocked(getTitleRecommendations).mockResolvedValueOnce([])

      render(<TitleDetail id="100" />)
      expect(screen.getByText('Similar recommendations')).toBeTruthy()

      io.trigger(true)

      await waitFor(() => {
        expect(getTitleRecommendations).toHaveBeenCalledWith(100, expect.any(AbortSignal))
        expect(screen.queryByText('Similar recommendations')).toBeNull()
      })
    })

    it('does not auto-observe on mobile (< 640px) and shows inline empty notice on manual expand empty', async () => {
      stubMatchMedia(false)
      const io = installMockIntersectionObserver()
      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: movieWithTmdb, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
      })
      vi.mocked(getTitleRecommendations).mockResolvedValueOnce([])

      render(<TitleDetail id="100" />)

      expect(io.observe).not.toHaveBeenCalled()
      expect(getTitleRecommendations).not.toHaveBeenCalled()

      const toggleBtn = screen.getByRole('button', { name: /Similar recommendations/i })
      expect(toggleBtn.getAttribute('aria-expanded')).toBe('false')

      fireEvent.click(toggleBtn)

      await waitFor(() => {
        expect(getTitleRecommendations).toHaveBeenCalledWith(100, expect.any(AbortSignal))
        expect(screen.getByText('No recommendations available for this title.')).toBeTruthy()
      })
      expect(toggleBtn.getAttribute('aria-expanded')).toBe('true')
    })

    it('adds unowned item via + Plan to Watch, updates card to owned, invalidates store, and supports Undo', async () => {
      stubMatchMedia(true)
      const io = installMockIntersectionObserver()
      const createdMovie: Title = {
        ...movieWithTmdb,
        id: 501,
        tmdb_id: 157336,
        year: 2014,
        status: 'plan_to_watch',
        my_rating: null,
        names: [{ id: 2, title_id: 501, name: 'Interstellar', language: 'fr', is_primary: true }],
      }

      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: movieWithTmdb, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
      })
      vi.mocked(getTitleRecommendations).mockResolvedValueOnce([recUnownedMovie])
      vi.mocked(apiFetch).mockImplementation(async (path: string, init?: RequestInit) => {
        if (path === '/titles' && init?.method === 'POST') return createdMovie
        if (path === '/titles/501' && init?.method === 'DELETE') return undefined
        return {}
      })

      render(<TitleDetail id="100" />)
      io.trigger(true)

      const planBtn = await screen.findByRole('button', { name: '+ Plan to Watch' })
      expect(screen.queryByRole('button', { name: 'Hide in library' })).toBeNull()

      fireEvent.click(planBtn)

      await waitFor(() => {
        expect(apiFetch).toHaveBeenCalledWith(
          '/titles',
          expect.objectContaining({
            method: 'POST',
            body: JSON.stringify({
              type: 'movie',
              is_anime: false,
              year: 2014,
              status: 'plan_to_watch',
              match_status: 'confirmed',
              tmdb_id: 157336,
              cover_url: 'https://image.tmdb.org/t/p/w500/interstellar.jpg',
              names: [{ name: 'Interstellar', language: 'fr', is_primary: true }],
            }),
          })
        )
      })

      expect(mockInvalidate).toHaveBeenCalled()
      expect(mockShowUndo).toHaveBeenCalledWith(
        expect.objectContaining({
          message: 'Added "Interstellar" to Plan to Watch',
          onUndo: expect.any(Function),
        })
      )

      // Card transitions to owned state and Hide in library chip appears
      await waitFor(() => {
        const ownedCardLink = screen.getByRole('link', { name: 'Interstellar' })
        expect(ownedCardLink.getAttribute('href')).toBe('/title/501')
        expect(screen.getByText('Plan to Watch')).toBeTruthy()
      })
      const hideChip = screen.getByRole('button', { name: 'Hide in library' })
      fireEvent.click(hideChip)
      expect(screen.getByText('All recommended titles are already in your library.')).toBeTruthy()
      fireEvent.click(hideChip)

      // Trigger Undo callback
      const undoArg = mockShowUndo.mock.calls[0][0] as { onUndo: () => Promise<void> }
      await undoArg.onUndo()

      await waitFor(() => {
        expect(apiFetch).toHaveBeenCalledWith('/titles/501', { method: 'DELETE' })
        expect(screen.getByRole('button', { name: '+ Plan to Watch' })).toBeTruthy()
      })
      expect(screen.queryByRole('link', { name: 'Interstellar' })).toBeNull()
    })

    it('creates series with resolve_external_ids=true on Sonarr click and opens ArrPushSheet', async () => {
      stubMatchMedia(true)
      const io = installMockIntersectionObserver()
      const createdSeries: Title = {
        ...mockNormalSeries,
        id: 601,
        type: 'series',
        tmdb_id: 1396,
        tvdb_id: 81189,
        year: 2008,
        status: 'plan_to_watch',
        names: [{ id: 3, title_id: 601, name: 'Breaking Bad', language: 'fr', is_primary: true }],
      }

      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: movieWithTmdb, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
      })
      vi.mocked(getTitleRecommendations).mockResolvedValueOnce([recUnownedSeries])
      vi.mocked(apiFetch).mockImplementation(async (path: string, init?: RequestInit) => {
        if (path === '/titles' && init?.method === 'POST') return createdSeries
        if (path === '/admin/arr') return { sonarr_std_root_folder: '/tv', sonarr_std_quality_profile: '1' }
        if (path === '/arr/sonarr/rootfolder') return [{ id: 1, path: '/tv' }]
        if (path === '/arr/sonarr/qualityprofile') return [{ id: 1, name: 'HD' }]
        if (path === '/arr/title/601') return { app: 'sonarr', exists: false }
        return {}
      })

      render(<TitleDetail id="100" />)
      io.trigger(true)

      const sonarrBtn = await screen.findByRole('button', {
        name: 'Add and send "Breaking Bad" to Sonarr',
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
              year: 2008,
              status: 'plan_to_watch',
              match_status: 'confirmed',
              tmdb_id: 1396,
              cover_url: null,
              names: [{ name: 'Breaking Bad', language: 'fr', is_primary: true }],
              resolve_external_ids: true,
            }),
          })
        )
      })
      expect(mockInvalidate).toHaveBeenCalled()

      await waitFor(() => {
        const sendBtn = screen.getByRole('button', { name: 'Send to Sonarr' }) as HTMLButtonElement
        expect(sendBtn.disabled).toBe(false)
      })
      expect(screen.queryByText(/Missing TVDB ID/i)).toBeNull()
    })

    it('resets state cleanly when title.id changes and surfaces fetch errors with retry + French locale', async () => {
      stubMatchMedia(true)
      const io = installMockIntersectionObserver()
      const secondMovie: Title = {
        ...movieWithTmdb,
        id: 200,
        tmdb_id: 603,
        original_title: 'The Matrix',
        names: [{ id: 4, title_id: 200, name: 'The Matrix', language: 'en', is_primary: true }],
      }

      let currentTitle = movieWithTmdb
      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: currentTitle, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
      })

      vi.mocked(getTitleRecommendations)
        .mockRejectedValueOnce(new Error('Gateway timeout'))
        .mockResolvedValueOnce([recUnownedMovie])
        .mockResolvedValueOnce([recUnownedSeries])

      const { rerender } = render(<TitleDetail id="100" />)
      io.trigger(true)

      const alert = await screen.findByRole('alert')
      expect(alert.textContent).toContain('Gateway timeout')

      fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
      await waitFor(() => {
        expect(screen.getByText('Interstellar')).toBeTruthy()
      })

      // Switch to title 200 -> old items clear and observer re-arms for 200
      currentTitle = secondMovie
      setLocale('fr')
      rerender(<TitleDetail id="200" />)

      await waitFor(() => {
        expect(screen.queryByText('Interstellar')).toBeNull()
        expect(screen.getByText('Recommandations similaires')).toBeTruthy()
      })

      io.trigger(true)
      await waitFor(() => {
        expect(getTitleRecommendations).toHaveBeenLastCalledWith(200, expect.any(AbortSignal))
        expect(screen.getByText('Breaking Bad')).toBeTruthy()
      })
    })

    it('surfaces error banner when + Plan to Watch or Undo fails and preserves toggle state without refetching', async () => {
      stubMatchMedia(true)
      const io = installMockIntersectionObserver()
      const createdMovie: Title = {
        ...movieWithTmdb,
        id: 701,
        tmdb_id: 157336,
        year: 2014,
        status: 'plan_to_watch',
        names: [{ id: 5, title_id: 701, name: 'Interstellar', language: 'fr', is_primary: true }],
      }

      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: movieWithTmdb, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
      })
      vi.mocked(getTitleRecommendations).mockResolvedValueOnce([recUnownedMovie])
      vi.mocked(apiFetch)
        .mockRejectedValueOnce(new Error('POST failed'))
        .mockResolvedValueOnce(createdMovie)
        .mockRejectedValueOnce(new Error('DELETE failed'))

      render(<TitleDetail id="100" />)
      io.trigger(true)

      const planBtn = await screen.findByRole('button', { name: '+ Plan to Watch' })

      // Collapse & re-expand should not trigger a second getTitleRecommendations call
      const toggleBtn = screen.getByRole('button', { name: /Similar recommendations/i })
      fireEvent.click(toggleBtn)
      expect(toggleBtn.getAttribute('aria-expanded')).toBe('false')
      expect(screen.queryByText('Interstellar')).toBeNull()
      fireEvent.click(toggleBtn)
      expect(toggleBtn.getAttribute('aria-expanded')).toBe('true')
      expect(screen.getByText('Interstellar')).toBeTruthy()
      expect(getTitleRecommendations).toHaveBeenCalledTimes(1)

      // 1. + Plan to Watch failure
      fireEvent.click(screen.getByRole('button', { name: '+ Plan to Watch' }))
      await waitFor(() => {
        expect(screen.getByRole('alert').textContent).toContain('Failed to add "Interstellar"')
      })
      expect(screen.getByRole('button', { name: '+ Plan to Watch' })).toBeTruthy()

      // 2. + Plan to Watch succeeds, then Undo fails
      fireEvent.click(screen.getByRole('button', { name: '+ Plan to Watch' }))
      await waitFor(() => expect(mockShowUndo).toHaveBeenCalledOnce())

      const undoArg = mockShowUndo.mock.calls[0][0] as { onUndo: () => Promise<void> }
      await undoArg.onUndo()

      await waitFor(() => {
        expect(screen.getByRole('alert').textContent).toContain('Failed to undo addition')
      })
      expect(screen.getByRole('link', { name: 'Interstellar' })).toBeTruthy()
    })
  })

  describe('Extracted sub-components integration & boundaries', () => {
    beforeEach(() => {
      setLocale('en')
      vi.resetAllMocks()
      vi.mocked(getTitleRecommendations).mockResolvedValue([])
    })

    afterEach(() => {
      setLocale('en')
      cleanup()
    })

    it('wires TitleDetailTopBar back navigation and active vs inactive share states', async () => {
      const backSpy = vi.spyOn(window.history, 'back').mockImplementation(() => {})
      const clipboardSpy = vi.fn().mockResolvedValue(undefined)
      Object.defineProperty(navigator, 'clipboard', {
        value: { writeText: clipboardSpy },
        configurable: true,
      })

      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        if (endpoint === '/titles/10/share') {
          return { data: undefined, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: mockNormalSeries, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
      })
      vi.mocked(apiFetch).mockResolvedValueOnce({ share_url: '/s/abc123' })

      render(<TitleDetail id="10" />)

      fireEvent.click(screen.getByRole('button', { name: 'Back' }))
      expect(backSpy).toHaveBeenCalledOnce()

      const shareButtons = screen.getAllByRole('button', { name: 'Share' })
      expect(shareButtons[0].className).toContain('shareHeaderBtn')
      expect(shareButtons[0].querySelector('[class*="shareActiveDot"]')).toBeNull()
      fireEvent.click(shareButtons[0])
      await waitFor(() => {
        expect(apiFetch).toHaveBeenCalledWith('/titles/10/share', { method: 'POST' })
      })

      cleanup()
      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        if (endpoint === '/titles/10/share') {
          return { data: { share_url: '/s/abc123' }, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: mockNormalSeries, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
      })

      render(<TitleDetail id="10" />)
      const activeShareButtons = screen.getAllByRole('button', { name: 'Public link active' })
      expect(activeShareButtons[0].className).toContain('shareHeaderBtnActive')
      expect(activeShareButtons[0].querySelector('[class*="shareActiveDot"]')).toBeTruthy()
      fireEvent.click(activeShareButtons[0])
      expect(screen.getAllByRole('button', { name: 'Copy link' }).length).toBeGreaterThanOrEqual(1)
      expect(screen.getAllByRole('button', { name: 'Revoke link' }).length).toBeGreaterThanOrEqual(1)

      backSpy.mockRestore()
    })

    it('renders TitleDetailHero metadata, trailer trigger, and Prowlarr button conditions', async () => {
      const heroSeries: Title = {
        ...mockNormalSeries,
        status: 'plan_to_watch',
        runtime: 125,
        series_status: 'in_production',
        trailer_key: 'dQw4w9WgXcQ',
        downloaded_at: null,
        genres: ['Drama', 'Sci-Fi'],
      }

      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: { prowlarr_configured: true }, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        if (endpoint === '/titles/10/share') {
          return { data: undefined, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: heroSeries, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
      })

      render(<TitleDetail id="10" />)

      expect(screen.getByText('Series · 2024 · 2h 05m · In production')).toBeTruthy()
      expect(screen.getByText('Drama')).toBeTruthy()
      expect(screen.getByText('Sci-Fi')).toBeTruthy()

      fireEvent.click(screen.getAllByRole('button', { name: /Check Prowlarr/ })[0])
      expect(mockRoute).toHaveBeenCalledWith('/releases?q=Regular%20Series')

      fireEvent.click(screen.getByRole('button', { name: /Trailer/ }))
      expect(await screen.findByText(/Official Trailer — Regular Series/)).toBeTruthy()

      // Boundary: downloaded_at hides Check Prowlarr even when prowlarr_configured is true
      cleanup()
      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: { prowlarr_configured: true }, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        if (endpoint === '/titles/10/share') {
          return { data: undefined, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return {
          data: { ...heroSeries, downloaded_at: '2026-01-01T00:00:00Z', trailer_key: null },
          loading: false,
          error: null,
          mutate: vi.fn(),
          setData: vi.fn(),
        }
      })

      render(<TitleDetail id="10" />)
      expect(screen.queryByRole('button', { name: /Check Prowlarr/ })).toBeNull()
      expect(screen.queryByRole('button', { name: /Trailer/ })).toBeNull()
    })

    it('handles TitleDetailBento season batch toggle (success & error) and spoiler shield toggle', async () => {
      const seasonSeries: Title = {
        ...mockNormalSeries,
        seasons: [
          {
            id: 1,
            title_id: 10,
            season_number: 1,
            total_episodes: 2,
            episodes: [
              { id: 101, season_id: 1, episode: 1, name: 'Ep 1', watched: false, air_date: null, first_watched_at: null, last_watched_at: null },
              { id: 102, season_id: 1, episode: 2, name: 'Ep 2', watched: false, air_date: null, first_watched_at: null, last_watched_at: null },
            ],
          },
        ],
      }

      const setSettingsMock = vi.fn()
      const mutateMock = vi.fn()
      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: { spoiler_shield: false }, loading: false, error: null, mutate: vi.fn(), setData: setSettingsMock }
        }
        if (endpoint === '/titles/10/share') {
          return { data: undefined, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: seasonSeries, loading: false, error: null, mutate: mutateMock, setData: vi.fn() }
      })
      vi.mocked(apiFetch)
        .mockResolvedValueOnce({})
        .mockResolvedValueOnce({ ...seasonSeries })
        .mockRejectedValueOnce(new Error('network fail'))

      render(<TitleDetail id="10" />)

      // Toggle spoiler shield
      const shieldBtn = screen.getByTitle('Spoiler shield off (click to enable)')
      expect(shieldBtn.getAttribute('aria-pressed')).toBe('false')
      fireEvent.click(shieldBtn)
      expect(setSettingsMock).toHaveBeenCalledOnce()
      expect(apiFetch).toHaveBeenCalledWith('/admin/system-settings', {
        method: 'PUT',
        body: JSON.stringify({ spoiler_shield: 'true' }),
      })

      // Season batch mark watched (nominal)
      fireEvent.click(screen.getByRole('button', { name: '✓ Mark Season Watched' }))
      await waitFor(() => {
        expect(apiFetch).toHaveBeenCalledWith('/titles/10/episodes/batch-watch', {
          method: 'POST',
          body: JSON.stringify({ episode_ids: [101, 102], watched: true }),
        })
        expect(mockShowUndo).toHaveBeenCalledOnce()
      })

      // Season batch mark watched (error surfaces ErrorBanner)
      fireEvent.click(screen.getByRole('button', { name: '✓ Mark Season Watched' }))
      await waitFor(() => {
        expect(screen.getByRole('alert').textContent).toContain('Failed to update season')
      })
      expect(mutateMock).toHaveBeenCalled()
    })

    it('renders nothing in TitleDetailCastCrew for null, empty, non-array, or malformed credits', () => {
      for (const raw of [null, '[]', '{"name":"NotArray"}', 'not-json{']) {
        const { container, unmount } = render(<TitleDetailCastCrew credits={raw} />)
        expect(container.firstChild).toBeNull()
        unmount()
      }
    })
  })

  describe('SSE title.mutated debounce and filtering', () => {
    const dispatchSSE = (type: string, data: unknown = null) => {
      window.dispatchEvent(new CustomEvent('trackarr:sse', { detail: { type, data } }))
    }

    let mutateMock: ReturnType<typeof vi.fn<() => void>>

    beforeEach(() => {
      vi.useFakeTimers()
      mutateMock = vi.fn<() => void>()
      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        if (endpoint === '/titles/10/share') {
          return { data: undefined, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: mockNormalSeries, loading: false, error: null, mutate: mutateMock, setData: vi.fn() }
      })
    })

    afterEach(() => {
      vi.useRealTimers()
    })

    it('debounces matching title_id events and ignores unrelated single title_id events', () => {
      render(<TitleDetail id="10" />)

      act(() => {
        dispatchSSE('title.mutated', { title_id: 99 })
        vi.advanceTimersByTime(600)
      })
      expect(mutateMock).not.toHaveBeenCalled()

      act(() => {
        dispatchSSE('title.mutated', { title_id: 10 })
        vi.advanceTimersByTime(300)
        // Unrelated event must neither trigger nor delay the pending refresh
        dispatchSSE('title.mutated', { title_id: 99 })
        vi.advanceTimersByTime(200)
      })
      expect(mutateMock).toHaveBeenCalledTimes(1)

      mutateMock.mockClear()
      act(() => {
        dispatchSSE('title.mutated', { title_id: '10' })
        vi.advanceTimersByTime(250)
        dispatchSSE('title.mutated', { title_id: 10 })
        vi.advanceTimersByTime(499)
      })
      expect(mutateMock).not.toHaveBeenCalled()

      act(() => {
        vi.advanceTimersByTime(1)
      })
      expect(mutateMock).toHaveBeenCalledTimes(1)
    })

    it('refreshes on bulk, null, and empty object payloads and ignores non-matching objects', () => {
      render(<TitleDetail id="10" />)

      for (const payload of [{ bulk: true, count: 4 }, null, {}]) {
        mutateMock.mockClear()
        act(() => {
          dispatchSSE('title.mutated', payload)
          vi.advanceTimersByTime(500)
        })
        expect(mutateMock).toHaveBeenCalledTimes(1)
      }

      mutateMock.mockClear()
      act(() => {
        dispatchSSE('title.mutated', { source: 'library' })
        dispatchSSE('counts.changed', { bulk: true })
        vi.advanceTimersByTime(600)
      })
      expect(mutateMock).not.toHaveBeenCalled()
    })

    it('preserves hook order when transitioning from loading to loaded and clears timer on unmount', () => {
      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        if (endpoint === '/titles/10/share') {
          return { data: undefined, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: null, loading: true, error: null, mutate: mutateMock, setData: vi.fn() }
      })

      const { rerender, unmount } = render(<TitleDetail id="10" />)

      // Transition from early loading return to full title render must not violate hook order
      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        if (endpoint === '/titles/10/share') {
          return { data: undefined, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: mockNormalSeries, loading: false, error: null, mutate: mutateMock, setData: vi.fn() }
      })
      rerender(<TitleDetail id="10" />)

      act(() => {
        dispatchSSE('title.mutated', { title_id: 10 })
        vi.advanceTimersByTime(250)
      })
      act(() => {
        unmount()
      })

      act(() => {
        vi.advanceTimersByTime(1000)
        dispatchSSE('title.mutated', { title_id: 10 })
        vi.advanceTimersByTime(1000)
      })
      expect(mutateMock).not.toHaveBeenCalled()
    })
  })

  describe('Mark up to here catch-up & Specials (S0) ordering', () => {
    const buildMixedSeasonSeries = (): Title => ({
      ...mockNormalSeries,
      seasons: [
        {
          id: 1,
          title_id: 10,
          season_number: 1,
          total_episodes: 4,
          episode_count: 4,
          watched_count: 2,
          episodes: [
            { id: 104, season_id: 1, episode: 4, name: 'Fourth', watched: false, air_date: null, first_watched_at: null, last_watched_at: null },
            { id: 101, season_id: 1, episode: 1, name: 'First', watched: true, air_date: null, first_watched_at: '2026-01-01T00:00:00Z', last_watched_at: '2026-01-01T00:00:00Z' },
            { id: 103, season_id: 1, episode: 3, name: 'Third', watched: true, air_date: null, first_watched_at: '2026-01-03T00:00:00Z', last_watched_at: '2026-01-03T00:00:00Z' },
            { id: 102, season_id: 1, episode: 2, name: 'Second', watched: false, air_date: null, first_watched_at: null, last_watched_at: null },
          ],
        },
        {
          id: 2,
          title_id: 10,
          season_number: 2,
          total_episodes: 1,
          episode_count: 1,
          watched_count: 0,
          episodes: [
            { id: 201, season_id: 2, episode: 1, name: 'S2 Ep1', watched: false, air_date: null, first_watched_at: null, last_watched_at: null },
          ],
        },
      ],
    })

    it('computes unwatchedUpToIds in ascending order, submits only unwatched IDs, and undoes with the exact slice', async () => {
      const series = buildMixedSeasonSeries()
      const mutateMock = vi.fn().mockResolvedValue(undefined)
      const setDataMock = vi.fn()
      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        if (endpoint === '/titles/10/share') {
          return { data: undefined, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: series, loading: false, error: null, mutate: mutateMock, setData: setDataMock }
      })
      vi.mocked(apiFetch)
        .mockResolvedValueOnce({ ...series })
        .mockResolvedValueOnce({})

      render(<TitleDetail id="10" />)

      // Expanding E1 (already watched, no prior unwatched) keeps row collapsed without button
      fireEvent.click(screen.getByText('— First'))
      expect(screen.queryByRole('button', { name: /Mark up to here/ })).toBeNull()

      // Expanding E4 shows count 2 (only E2=102 and E4=104, excluding watched E1=101 and E3=103)
      fireEvent.click(screen.getByText('— Fourth'))
      const catchUpBtn = screen.getByRole('button', { name: 'Mark up to here (2)' })
      fireEvent.click(catchUpBtn)

      await waitFor(() => {
        expect(apiFetch).toHaveBeenCalledWith('/titles/10/episodes/batch-watch', {
          method: 'POST',
          body: JSON.stringify({ episode_ids: [102, 104], watched: true }),
        })
        expect(mockShowUndo).toHaveBeenCalledOnce()
      })

      // Optimistic updater marks only [102, 104] in season 1
      const optimisticUpdater = setDataMock.mock.calls[0][0] as (prev: Title) => Title
      const optimisticState = optimisticUpdater(series)
      const s1Eps = optimisticState.seasons.find((ss) => ss.id === 1)!.episodes
      expect(s1Eps.every((e) => e.watched)).toBe(true)
      expect(optimisticState.seasons.find((ss) => ss.id === 2)!.episodes[0].watched).toBe(false)

      // Trigger undo callback: restores prevTitle, sends watched: false for exact [102, 104], refreshes
      const undoCall = mockShowUndo.mock.calls[0][0] as { message: string; onUndo: () => Promise<void> }
      expect(undoCall.message).toBe('Marked 2 episodes as watched (S1)')
      await act(async () => {
        await undoCall.onUndo()
      })

      expect(setDataMock).toHaveBeenCalledWith(series)
      expect(apiFetch).toHaveBeenCalledWith('/titles/10/episodes/batch-watch', {
        method: 'POST',
        body: JSON.stringify({ episode_ids: [102, 104], watched: false }),
      })
      expect(mutateMock).toHaveBeenCalledTimes(1)
    })

    it('uses singular undo message for 1 unwatched episode and surfaces ErrorBanner on forward or undo failure', async () => {
      const series = buildMixedSeasonSeries()
      const mutateMock = vi.fn().mockResolvedValue(undefined)
      const setDataMock = vi.fn()
      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        if (endpoint === '/titles/10/share') {
          return { data: undefined, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: series, loading: false, error: null, mutate: mutateMock, setData: setDataMock }
      })

      vi.mocked(apiFetch)
        .mockResolvedValueOnce({ ...series })
        .mockRejectedValueOnce(new Error('undo failed'))
        .mockRejectedValueOnce(new Error('forward failed'))

      render(<TitleDetail id="10" />)

      // E2 only has [102]
      fireEvent.click(screen.getByText('— Second'))
      fireEvent.click(screen.getByRole('button', { name: 'Mark up to here (1)' }))

      await waitFor(() => {
        expect(mockShowUndo).toHaveBeenCalledOnce()
      })
      const undoCall = mockShowUndo.mock.calls[0][0] as { message: string; onUndo: () => Promise<void> }
      expect(undoCall.message).toBe('Marked 1 episode as watched (S1)')

      // Undo failure surfaces ErrorBanner and calls mutate()
      await act(async () => {
        await undoCall.onUndo()
      })
      await waitFor(() => {
        expect(screen.getByRole('alert').textContent).toContain('Failed to update season')
      })
      expect(mutateMock).toHaveBeenCalledTimes(1)

      // Dismiss banner, then verify forward failure surfaces ErrorBanner and calls mutate()
      fireEvent.click(screen.getByText('Retry'))
      fireEvent.click(screen.getByRole('button', { name: 'Mark up to here (1)' }))
      await waitFor(() => {
        expect(screen.getByRole('alert').textContent).toContain('Failed to update season')
      })
      expect(mutateMock).toHaveBeenCalledTimes(2)
    })

    it('orders Specials (S0) last without mutating input, prefers regular unwatched seasons, and excludes S0 from keyboard shortcuts', async () => {
      const specialsFirst: Title['seasons'] = [
        {
          id: 90,
          title_id: 10,
          season_number: 0,
          total_episodes: 1,
          episode_count: 1,
          watched_count: 0,
          episodes: [
            { id: 901, season_id: 90, episode: 1, name: 'OVA Special', watched: false, air_date: null, first_watched_at: null, last_watched_at: null },
          ],
        },
        {
          id: 2,
          title_id: 10,
          season_number: 2,
          total_episodes: 1,
          episode_count: 1,
          watched_count: 0,
          episodes: [
            { id: 201, season_id: 2, episode: 1, name: 'S2 Premiere', watched: false, air_date: null, first_watched_at: null, last_watched_at: null },
          ],
        },
        {
          id: 1,
          title_id: 10,
          season_number: 1,
          total_episodes: 1,
          episode_count: 1,
          watched_count: 1,
          episodes: [
            { id: 101, season_id: 1, episode: 1, name: 'S1 Pilot', watched: true, air_date: null, first_watched_at: null, last_watched_at: null },
          ],
        },
      ]

      // Pure helper returns shallow copy sorted regular-first with Specials last
      const sorted = sortSeasonsRegularFirst(specialsFirst)
      expect(sorted.map((ss) => ss.season_number)).toEqual([1, 2, 0])
      expect(specialsFirst.map((ss) => ss.season_number)).toEqual([0, 2, 1])

      const seriesWithSpecials: Title = {
        ...mockNormalSeries,
        seasons: specialsFirst,
      }

      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        if (endpoint === '/titles/10/share') {
          return { data: undefined, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: seriesWithSpecials, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
      })
      vi.mocked(apiFetch).mockResolvedValue({ ...seriesWithSpecials })

      render(<TitleDetail id="10" />)

      // Rail order is S1, S2, Specials
      const railButtons = [
        screen.getByRole('button', { name: /S1 ·/ }),
        screen.getByRole('button', { name: /S2 ·/ }),
        screen.getByRole('button', { name: /Specials · 0 of 1 episodes watched/ }),
      ]
      expect(railButtons[0].compareDocumentPosition(railButtons[1]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
      expect(railButtons[1].compareDocumentPosition(railButtons[2]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()

      // Default active season skips watched S1 and picks regular unwatched S2 over Specials S0
      expect(screen.getByText('— S2 Premiere')).toBeTruthy()
      expect(screen.queryByText('— OVA Special')).toBeNull()

      // 'w' fallback prefers regular unwatched S2 episode (201) over Specials (901)
      fireEvent.keyDown(window, { key: 'w' })
      expect(apiFetch).toHaveBeenCalledWith('/titles/10/episodes/201', { method: 'PATCH' })

      // '0' and '3' must never switch to Specials
      fireEvent.keyDown(window, { key: '0' })
      expect(screen.getByText('— S2 Premiere')).toBeTruthy()
      fireEvent.keyDown(window, { key: '3' })
      expect(screen.getByText('— S2 Premiere')).toBeTruthy()

      // Clicking Specials rail button selects it, showing localized header & progress label
      fireEvent.click(railButtons[2])
      expect(screen.getByText('Episodes — Specials')).toBeTruthy()
      expect(screen.getByText('Specials · 0 of 1 episodes watched')).toBeTruthy()
      expect(screen.getByText('— OVA Special')).toBeTruthy()

      // Mark up to here on Specials uses localized Specials in undo message
      mockShowUndo.mockClear()
      fireEvent.click(screen.getByText('— OVA Special'))
      fireEvent.click(screen.getByRole('button', { name: 'Mark up to here (1)' }))
      await waitFor(() => {
        expect(mockShowUndo).toHaveBeenCalledWith(
          expect.objectContaining({ message: 'Marked 1 episode as watched (Specials)' })
        )
      })

      // Whole-season toggle on Specials keeps S0 for undo.seasonMarked grammar compatibility
      mockShowUndo.mockClear()
      fireEvent.click(screen.getByRole('button', { name: '✓ Mark Season Watched' }))
      await waitFor(() => {
        expect(mockShowUndo).toHaveBeenCalledWith(
          expect.objectContaining({ message: 'Marked S0 as watched' })
        )
      })
    })

    it('keeps Specials selectable by click when it is the only season while still excluding keys 0 and 1..9', () => {
      const specialsOnly: Title = {
        ...mockNormalSeries,
        seasons: [
          {
            id: 90,
            title_id: 10,
            season_number: 0,
            total_episodes: 1,
            episode_count: 1,
            watched_count: 0,
            episodes: [
              { id: 901, season_id: 90, episode: 1, name: 'Solo OVA', watched: false, air_date: null, first_watched_at: null, last_watched_at: null },
            ],
          },
        ],
      }

      vi.mocked(useApi).mockImplementation((endpoint: string | null) => {
        if (endpoint === '/settings') {
          return { data: {}, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        if (endpoint === '/titles/10/share') {
          return { data: undefined, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
        }
        return { data: specialsOnly, loading: false, error: null, mutate: vi.fn(), setData: vi.fn() }
      })

      render(<TitleDetail id="10" />)

      expect(screen.getByText('Episodes — Specials')).toBeTruthy()
      expect(screen.getByText('— Solo OVA')).toBeTruthy()

      const preventDefaultZero = vi.fn()
      const zeroEv = new KeyboardEvent('keydown', { key: '0', cancelable: true })
      Object.defineProperty(zeroEv, 'preventDefault', { value: preventDefaultZero })
      window.dispatchEvent(zeroEv)
      expect(preventDefaultZero).not.toHaveBeenCalled()

      const preventDefaultOne = vi.fn()
      const oneEv = new KeyboardEvent('keydown', { key: '1', cancelable: true })
      Object.defineProperty(oneEv, 'preventDefault', { value: preventDefaultOne })
      window.dispatchEvent(oneEv)
      expect(preventDefaultOne).not.toHaveBeenCalled()
    })
  })
})

