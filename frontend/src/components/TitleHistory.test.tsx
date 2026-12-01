import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, waitFor, cleanup } from '@testing-library/preact'
import { TitleHistory } from './TitleHistory'
import { BottomSheet } from './BottomSheet'
import { UndoProvider } from '../context/UndoContext'
import { UndoSnackbar } from './UndoSnackbar'
import { useApi } from '../hooks/useApi'
import { apiFetch } from '../api'
import { setLocale } from '../i18n'
import type { DeleteWatchEventResponse, EpisodeHistory, Title } from '../types'

const mockInvalidate = vi.fn().mockResolvedValue(undefined)

vi.mock('../hooks/useApi', () => ({
  useApi: vi.fn(),
}))

vi.mock('../api', () => ({
  apiFetch: vi.fn(),
}))

vi.mock('../store', () => ({
  useTitleStore: (selector?: (st: { invalidate: typeof mockInvalidate }) => unknown) => {
    const state = { invalidate: mockInvalidate }
    return selector ? selector(state) : state
  },
}))

function makeMockTitle(overrides: Partial<Title> = {}): Title {
  return {
    id: 42,
    type: 'movie',
    is_anime: false,
    year: 2024,
    cover_url: null,
    accent_hex: null,
    imdb_id: null,
    simkl_id: null,
    simkl_slug: null,
    anilist_id: null,
    tmdb_id: 99,
    tvdb_id: null,
    my_rating: null,
    status: 'completed',
    series_status: null,
    match_status: 'confirmed',
    original_title: 'Test Title',
    match_source: null,
    overview: null,
    genres: null,
    runtime: 120,
    total_watch_minutes: 240,
    watch_count: 2,
    tmdb_rating: null,
    credits: null,
    anilist_rating: null,
    release_date: null,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    names: [],
    seasons: [],
    ...overrides,
  }
}

const movieHistoryData: EpisodeHistory[] = [
  {
    episode_id: null,
    episode_name: null,
    season_number: null,
    episode_number: null,
    watch_count: 3,
    last_watched_at: '2026-10-15T12:00:00Z',
    watches: ['2026-10-15T12:00:00Z', '2026-05-01T12:00:00Z', '2025-12-20T12:00:00Z'],
    events: [
      { id: 101, source: 'manual', created_at: '2026-10-15T12:00:00Z' },
      { id: 102, source: 'plex', created_at: '2026-05-01T12:00:00Z' },
      { id: 103, source: 'backfill', created_at: '2025-12-20T12:00:00Z' },
    ],
  },
]

const seriesHistoryData: EpisodeHistory[] = [
  {
    episode_id: 501,
    episode_name: 'Pilot',
    season_number: 1,
    episode_number: 1,
    watch_count: 2,
    last_watched_at: '2026-10-20T12:00:00Z',
    watches: ['2026-10-20T12:00:00Z', '2026-09-01T12:00:00Z'],
    events: [
      { id: 201, source: 'jellyfin', created_at: '2026-10-20T12:00:00Z' },
      { id: 202, source: 'simkl', created_at: '2026-09-01T12:00:00Z' },
    ],
  },
  {
    episode_id: 502,
    episode_name: 'Second',
    season_number: 1,
    episode_number: 2,
    watch_count: 1,
    last_watched_at: '2026-10-20T12:00:00Z',
    watches: ['2026-10-20T12:00:00Z'],
    events: [
      { id: 203, source: 'emby', created_at: '2026-10-20T12:00:00Z' },
    ],
  },
]

describe('TitleHistory', () => {
  const mockMutate = vi.fn()
  const mockSetData = vi.fn()

  beforeEach(() => {
    setLocale('en')
    vi.clearAllMocks()
    vi.mocked(useApi).mockReturnValue({
      data: movieHistoryData,
      loading: false,
      error: null,
      mutate: mockMutate,
      setData: mockSetData,
    })
  })

  afterEach(() => {
    setLocale('en')
    cleanup()
  })

  it('renders localized Movie/Film label and rewatch badge in English and French', () => {
    const { rerender } = render(<TitleHistory titleId={42} onClose={vi.fn()} />)
    expect(screen.getByText('Movie')).toBeTruthy()
    expect(screen.getByText('×3')).toBeTruthy()

    setLocale('fr')
    rerender(<TitleHistory titleId={42} onClose={vi.fn()} />)
    expect(screen.getByText('Film')).toBeTruthy()
  })

  it('renders localized Season header and mixed rewatch range badge', () => {
    vi.mocked(useApi).mockReturnValue({
      data: seriesHistoryData,
      loading: false,
      error: null,
      mutate: mockMutate,
      setData: mockSetData,
    })

    const { rerender } = render(<TitleHistory titleId={42} onClose={vi.fn()} />)
    expect(screen.getByText('Season 1')).toBeTruthy()
    expect(screen.getByText('S1 E1-2')).toBeTruthy()
    expect(screen.getByText('×1–2')).toBeTruthy()

    setLocale('fr')
    rerender(<TitleHistory titleId={42} onClose={vi.fn()} />)
    expect(screen.getByText('Saison 1')).toBeTruthy() // i18n-ignore
  })

  it('renders uniform rewatch badge on grouped range when all episodes share watch_count > 1', () => {
    const uniformData: EpisodeHistory[] = [
      { ...seriesHistoryData[0], watch_count: 2 },
      { ...seriesHistoryData[1], watch_count: 2 },
    ]
    vi.mocked(useApi).mockReturnValue({
      data: uniformData,
      loading: false,
      error: null,
      mutate: mockMutate,
      setData: mockSetData,
    })

    render(<TitleHistory titleId={42} onClose={vi.fn()} />)
    expect(screen.getByText('S1 E1-2')).toBeTruthy()
    expect(screen.getByText('×2')).toBeTruthy()
  })

  it('renders empty state when no watches are recorded and error banner on fetch failure', () => {
    vi.mocked(useApi).mockReturnValue({
      data: [],
      loading: false,
      error: null,
      mutate: mockMutate,
      setData: mockSetData,
    })

    const { rerender } = render(<TitleHistory titleId={42} onClose={vi.fn()} />)
    expect(screen.getByText('No watches recorded.')).toBeTruthy()

    vi.mocked(useApi).mockReturnValue({
      data: null,
      loading: false,
      error: 'Failed to load history',
      mutate: mockMutate,
      setData: mockSetData,
    })
    rerender(<TitleHistory titleId={42} onClose={vi.fn()} />)
    expect(screen.getByText('Failed to load history')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(mockMutate).toHaveBeenCalledOnce()
  })

  it('expands a row to reveal individual events with localized source badges', () => {
    const { rerender } = render(<TitleHistory titleId={42} onClose={vi.fn()} />)
    const trigger = screen.getByRole('button', { expanded: false })
    fireEvent.click(trigger)

    expect(trigger.getAttribute('aria-expanded')).toBe('true')
    expect(screen.getByText('Manual')).toBeTruthy()
    expect(screen.getByText('Plex')).toBeTruthy()
    expect(screen.getByText('Backfill')).toBeTruthy()

    setLocale('fr')
    rerender(<TitleHistory titleId={42} onClose={vi.fn()} />)
    expect(screen.getByText('Manuel')).toBeTruthy()
    expect(screen.getByText('Rattrapage')).toBeTruthy()
  })

  it('expands a multi-episode range showing per-episode subheaders and all source badges', () => {
    vi.mocked(useApi).mockReturnValue({
      data: seriesHistoryData,
      loading: false,
      error: null,
      mutate: mockMutate,
      setData: mockSetData,
    })

    render(<TitleHistory titleId={42} onClose={vi.fn()} />)
    fireEvent.click(screen.getByRole('button', { expanded: false }))

    expect(screen.getByText('S1 E1 — Pilot')).toBeTruthy()
    expect(screen.getByText('S1 E2 — Second')).toBeTruthy()
    expect(screen.getByText('×2')).toBeTruthy()
    expect(screen.getByText('Jellyfin')).toBeTruthy()
    expect(screen.getByText('Simkl')).toBeTruthy()
    expect(screen.getByText('Emby')).toBeTruthy()
  })

  it('edits an event date inline, validates empty input, and notifies onMutate + invalidate', async () => {
    const updatedTitle = makeMockTitle({ last_watched_at: '2026-09-15T12:00:00Z' })
    vi.mocked(apiFetch).mockResolvedValueOnce(updatedTitle)
    const onMutate = vi.fn()

    render(<TitleHistory titleId={42} onClose={vi.fn()} onMutate={onMutate} />)
    fireEvent.click(screen.getByRole('button', { expanded: false }))

    const editButtons = screen.getAllByRole('button', { name: 'Edit date' })
    fireEvent.click(editButtons[0])

    const dateInput = screen.getByLabelText('Watch date') as HTMLInputElement
    expect(dateInput.value).toBe('2026-10-15')

    // Boundary: invalid empty date triggers inline error without calling API
    fireEvent.input(dateInput, { target: { value: '' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    expect(screen.getByText('Please select a valid date')).toBeTruthy()
    expect(apiFetch).not.toHaveBeenCalled()

    // Cancel closes form
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(screen.queryByLabelText('Watch date')).toBeNull()

    // Re-open, enter valid date, save
    fireEvent.click(screen.getAllByRole('button', { name: 'Edit date' })[0])
    const reopenedInput = screen.getByLabelText('Watch date') as HTMLInputElement
    fireEvent.input(reopenedInput, { target: { value: '2026-09-15' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/titles/42/history/101', {
        method: 'PATCH',
        body: JSON.stringify({ created_at: '2026-09-15' }),
      })
    })
    expect(mockMutate).toHaveBeenCalledOnce()
    expect(onMutate).toHaveBeenCalledWith(updatedTitle)
    expect(mockInvalidate).toHaveBeenCalledOnce()
  })

  it('shows an error banner when updating event date fails', async () => {
    vi.mocked(apiFetch).mockRejectedValueOnce(new Error('Invalid timestamp'))

    render(<TitleHistory titleId={42} onClose={vi.fn()} />)
    fireEvent.click(screen.getByRole('button', { expanded: false }))
    fireEvent.click(screen.getAllByRole('button', { name: 'Edit date' })[0])
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => {
      expect(screen.getByText('Invalid timestamp')).toBeTruthy()
    })
    expect(mockMutate).not.toHaveBeenCalled()
  })

  it('deletes an event, triggers UndoSnackbar, and restores via POST /history/restore even after closing', async () => {
    const afterDeleteTitle = makeMockTitle({ total_watch_minutes: 120, watch_count: 2 })
    const restoredTitle = makeMockTitle({ total_watch_minutes: 240, watch_count: 3 })
    const deleteResp: DeleteWatchEventResponse = {
      title: afterDeleteTitle,
      deleted_event: {
        id: 101,
        title_id: 42,
        episode_id: null,
        source: 'manual',
        raw_payload: null,
        created_at: '2026-10-15T12:00:00Z',
      },
      previous_status: 'completed',
    }

    vi.mocked(apiFetch)
      .mockResolvedValueOnce(deleteResp)
      .mockResolvedValueOnce(restoredTitle)

    const onMutate = vi.fn()
    const { rerender } = render(
      <UndoProvider>
        <TitleHistory titleId={42} onClose={vi.fn()} onMutate={onMutate} />
        <UndoSnackbar />
      </UndoProvider>
    )

    fireEvent.click(screen.getByRole('button', { expanded: false }))
    fireEvent.click(screen.getAllByRole('button', { name: 'Delete watch event' })[0])

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/titles/42/history/101', {
        method: 'DELETE',
      })
    })
    expect(mockMutate).toHaveBeenCalledTimes(1)
    expect(onMutate).toHaveBeenCalledWith(afterDeleteTitle)
    expect(mockInvalidate).toHaveBeenCalledTimes(1)
    expect(screen.getByText('Removed watch event (Movie)')).toBeTruthy()

    // Simulate closing the history drawer before clicking Undo
    rerender(
      <UndoProvider>
        <UndoSnackbar />
      </UndoProvider>
    )

    fireEvent.click(screen.getByRole('button', { name: 'Undo' }))

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/titles/42/history/restore', {
        method: 'POST',
        body: JSON.stringify({
          episode_id: null,
          source: 'manual',
          created_at: '2026-10-15T12:00:00Z',
          raw_payload: null,
          previous_status: 'completed',
        }),
      })
    })
    // Unmounted TitleHistory should not trigger a stale refetch, but still notifies TitleDetail + store
    expect(mockMutate).toHaveBeenCalledTimes(1)
    expect(onMutate).toHaveBeenCalledWith(restoredTitle)
    expect(mockInvalidate).toHaveBeenCalledTimes(2)
  })

  it('restores deleted watch event via UndoSnackbar while TitleHistory remains open inside BottomSheet', async () => {
    const afterDeleteTitle = makeMockTitle({ total_watch_minutes: 120, watch_count: 2 })
    const restoredTitle = makeMockTitle({ total_watch_minutes: 240, watch_count: 3 })
    const deleteResp: DeleteWatchEventResponse = {
      title: afterDeleteTitle,
      deleted_event: {
        id: 101,
        title_id: 42,
        episode_id: null,
        source: 'manual',
        raw_payload: null,
        created_at: '2026-10-15T12:00:00Z',
      },
      previous_status: 'completed',
    }

    vi.mocked(apiFetch)
      .mockResolvedValueOnce(deleteResp)
      .mockResolvedValueOnce(restoredTitle)

    const onClose = vi.fn()
    const onMutate = vi.fn()
    render(
      <UndoProvider>
        <BottomSheet open onClose={onClose} ariaLabel="Watch History">
          <TitleHistory titleId={42} onClose={onClose} onMutate={onMutate} />
        </BottomSheet>
        <UndoSnackbar />
      </UndoProvider>
    )

    fireEvent.click(screen.getByRole('button', { expanded: false }))
    fireEvent.click(screen.getAllByRole('button', { name: 'Delete watch event' })[0])

    await waitFor(() => {
      expect(screen.getByText('Removed watch event (Movie)')).toBeTruthy()
    })
    expect(onClose).not.toHaveBeenCalled()

    fireEvent.click(screen.getByRole('button', { name: 'Undo' }))

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/titles/42/history/restore', {
        method: 'POST',
        body: JSON.stringify({
          episode_id: null,
          source: 'manual',
          created_at: '2026-10-15T12:00:00Z',
          raw_payload: null,
          previous_status: 'completed',
        }),
      })
    })
    expect(onClose).not.toHaveBeenCalled()
    expect(mockMutate).toHaveBeenCalledTimes(2)
    expect(onMutate).toHaveBeenCalledWith(restoredTitle)
    expect(mockInvalidate).toHaveBeenCalledTimes(2)
  })

  it('shows error banner and does not display UndoSnackbar when delete fails', async () => {
    vi.mocked(apiFetch).mockRejectedValueOnce(new Error('Delete rejected'))

    render(
      <UndoProvider>
        <TitleHistory titleId={42} onClose={vi.fn()} />
        <UndoSnackbar />
      </UndoProvider>
    )

    fireEvent.click(screen.getByRole('button', { expanded: false }))
    fireEvent.click(screen.getAllByRole('button', { name: 'Delete watch event' })[0])

    await waitFor(() => {
      expect(screen.getByText('Delete rejected')).toBeTruthy()
    })
    expect(screen.queryByRole('status')).toBeNull()
  })
})
