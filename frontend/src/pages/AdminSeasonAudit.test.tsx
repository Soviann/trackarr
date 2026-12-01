import { render, screen, waitFor, fireEvent, cleanup } from '@testing-library/preact'
import { vi, describe, it, expect, beforeEach, afterEach } from 'vitest'
import { AdminSeasonAudit } from './AdminSeasonAudit'
import { apiFetch } from '../api'
import { setLocale } from '../i18n'

vi.mock('../api', () => ({
  apiFetch: vi.fn(),
}))

vi.mock('../components/CoverImage', () => ({
  CoverImage: ({ alt, type }: { alt?: string; type?: string }) => (
    <div data-testid="cover-image" data-type={type} aria-label={alt} />
  ),
}))

describe('AdminSeasonAudit Page', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    setLocale('en')
  })

  afterEach(() => {
    cleanup()
  })

  it('renders empty state when there are no proposals', async () => {
    vi.mocked(apiFetch).mockResolvedValueOnce({ proposals: [] })

    render(<AdminSeasonAudit />)

    await waitFor(() => {
      expect(screen.getByText('No duplicates or season conflicts found 🎉')).not.toBeNull()
    })
  })

  it('renders proposals with face-to-face cards, badges, and disabled Merge All when split season is ambiguous', async () => {
    vi.mocked(apiFetch).mockResolvedValueOnce({
      proposals: [
        {
          source_title_id: 1,
          source_name: 'Frieren Season 2',
          source_year: 2026,
          source_cover_url: '/covers/frieren2.jpg',
          source_seasons_count: 1,
          source_match_status: 'confirmed',
          target_title_id: 2,
          target_name: 'Sousou no Frieren',
          target_year: 2023,
          target_cover_url: '/covers/frieren.jpg',
          target_seasons_count: 1,
          target_match_status: 'confirmed',
          title_type: 'series',
          merge_mode: 'season',
          season_number: 2,
          shared_id: 'anilist:12345',
        },
        {
          source_title_id: 3,
          source_name: 'Attack on Titan Final Part 3',
          source_year: 2023,
          source_cover_url: null,
          source_seasons_count: 1,
          source_match_status: 'confirmed',
          target_title_id: 4,
          target_name: 'Shingeki no Kyojin',
          target_year: 2013,
          target_cover_url: null,
          target_seasons_count: 4,
          target_match_status: 'confirmed',
          title_type: 'series',
          merge_mode: 'season',
          season_number: 0,
          shared_id: 'imdb:tt2560140',
        },
      ],
    })

    render(<AdminSeasonAudit />)

    await waitFor(() => {
      expect(screen.getByText('Frieren Season 2')).not.toBeNull()
      expect(screen.getByText('Sousou no Frieren')).not.toBeNull()
    })

    // Badges
    expect(screen.getByText('Season 2 suggested')).not.toBeNull()
    expect(screen.getByText('Season to define')).not.toBeNull()
    expect(screen.getByText('anilist:12345')).not.toBeNull()
    expect(screen.getByText('imdb:tt2560140')).not.toBeNull()
    expect(screen.getAllByText('Series').length).toBe(4)
    expect(screen.getAllByText('Confirmed').length).toBe(4)

    // Merge all button should be disabled because proposal 2 is a split-season proposal with season_number === 0
    const mergeAllBtn = screen.getByRole('button', { name: /Merge all/i })
    expect((mergeAllBtn as HTMLButtonElement).disabled).toBe(true)
    expect(screen.getByText(/Disabled: some proposals require manual season assignment/i)).not.toBeNull()
  })

  it('renders movie and unconfirmed duplicate badges without 0 seasons and submits direct merge with no drawer', async () => {
    vi.mocked(apiFetch).mockResolvedValueOnce({
      proposals: [
        {
          source_title_id: 10,
          source_name: 'Inception (Unconfirmed)',
          source_year: 2010,
          source_cover_url: null,
          source_seasons_count: 0,
          source_match_status: 'unconfirmed',
          target_title_id: 11,
          target_name: 'Inception',
          target_year: 2010,
          target_cover_url: '/covers/inception.jpg',
          target_seasons_count: 0,
          target_match_status: 'confirmed',
          title_type: 'movie',
          merge_mode: 'direct',
          season_number: 0,
          shared_id: 'name:inception (2010)',
        },
      ],
    })

    render(<AdminSeasonAudit />)

    await waitFor(() => {
      expect(screen.getByText('Inception (Unconfirmed)')).not.toBeNull()
      expect(screen.getByText('Inception')).not.toBeNull()
    })

    // Media type & match status badges + direct merge badge
    expect(screen.getAllByText('Movie').length).toBe(2)
    expect(screen.getByText('Unconfirmed')).not.toBeNull()
    expect(screen.getByText('Confirmed')).not.toBeNull()
    expect(screen.getByText('Direct merge')).not.toBeNull()
    expect(screen.queryByText('Season to define')).toBeNull()

    // CoverImage receives type="movie"
    const covers = screen.getAllByTestId('cover-image')
    expect(covers[0].getAttribute('data-type')).toBe('movie')
    expect(covers[1].getAttribute('data-type')).toBe('movie')

    // Movies never render "0 seasons"
    expect(screen.queryByText(/0 season/i)).toBeNull()
    expect(screen.getAllByText('2010').length).toBe(2)

    vi.mocked(apiFetch)
      .mockResolvedValueOnce({ status: 'ok' })
      .mockResolvedValueOnce({ proposals: [] })

    const mergeBtn = screen.getByRole('button', { name: 'Merge' })
    fireEvent.click(mergeBtn)

    // Must not open the season-number drawer
    expect(screen.queryByRole('dialog')).toBeNull()

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/admin/season-audit/accept', {
        method: 'POST',
        body: JSON.stringify({
          source_title_id: 10,
          target_title_id: 11,
          season_number: 0,
        }),
      })
    })
  })

  it('supports Merge All when direct-merge duplicates have season_number 0 and split seasons are assigned', async () => {
    vi.mocked(apiFetch).mockResolvedValueOnce({
      proposals: [
        {
          source_title_id: 20,
          source_name: 'Dark (Pending)',
          source_year: 2017,
          source_cover_url: null,
          source_seasons_count: 1,
          source_match_status: 'pending_review',
          target_title_id: 21,
          target_name: 'Dark',
          target_year: 2017,
          target_cover_url: null,
          target_seasons_count: 3,
          target_match_status: 'confirmed',
          title_type: 'series',
          merge_mode: 'direct',
          season_number: 0,
          shared_id: 'tmdb:70523',
        },
        {
          source_title_id: 22,
          source_name: 'Frieren Season 2',
          source_year: 2026,
          source_cover_url: null,
          source_seasons_count: 1,
          source_match_status: 'confirmed',
          target_title_id: 23,
          target_name: 'Sousou no Frieren',
          target_year: 2023,
          target_cover_url: null,
          target_seasons_count: 1,
          target_match_status: 'confirmed',
          title_type: 'series',
          merge_mode: 'season',
          season_number: 2,
          shared_id: 'anilist:182255',
        },
      ],
    })

    render(<AdminSeasonAudit />)

    await waitFor(() => {
      expect(screen.getByText('Pending review')).not.toBeNull()
    })

    const mergeAllBtn = screen.getByRole('button', { name: 'Merge all (2)' }) as HTMLButtonElement
    expect(mergeAllBtn.disabled).toBe(false)

    fireEvent.click(mergeAllBtn)
    await waitFor(() => {
      expect(screen.getByText('Merge all duplicates & seasons?')).not.toBeNull()
    })

    vi.mocked(apiFetch)
      .mockResolvedValueOnce({ status: 'ok' })
      .mockResolvedValueOnce({ status: 'ok' })
      .mockResolvedValueOnce({ proposals: [] })

    const confirmButtons = screen.getAllByRole('button', { name: 'Merge all (2)' })
    fireEvent.click(confirmButtons[confirmButtons.length - 1])

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/admin/season-audit/accept', {
        method: 'POST',
        body: JSON.stringify({
          source_title_id: 20,
          target_title_id: 21,
          season_number: 0,
        }),
      })
      expect(apiFetch).toHaveBeenCalledWith('/admin/season-audit/accept', {
        method: 'POST',
        body: JSON.stringify({
          source_title_id: 22,
          target_title_id: 23,
          season_number: 2,
        }),
      })
    })
  })

  it('opens BottomSheet drawer, allows changing season number and confirms split-season merge', async () => {
    vi.mocked(apiFetch).mockResolvedValueOnce({
      proposals: [
        {
          source_title_id: 3,
          source_name: 'Solo Leveling Season 2',
          source_year: 2025,
          source_cover_url: null,
          source_seasons_count: 1,
          source_match_status: 'confirmed',
          target_title_id: 4,
          target_name: 'Solo Leveling',
          target_year: 2024,
          target_cover_url: null,
          target_seasons_count: 1,
          target_match_status: 'confirmed',
          title_type: 'series',
          merge_mode: 'season',
          season_number: 0,
          shared_id: 'tvdb:414532',
        },
      ],
    })

    render(<AdminSeasonAudit />)

    await waitFor(() => {
      expect(screen.getByText('Solo Leveling Season 2')).not.toBeNull()
    })

    const mergeBtn = screen.getByRole('button', { name: 'Merge...' })
    fireEvent.click(mergeBtn)

    // Drawer should appear
    expect(screen.getByText('Merge season into series')).not.toBeNull()
    const seasonInput = screen.getByLabelText(/Integrate as season number/i) as HTMLInputElement
    // Should be prefilled with target_seasons_count + 1 = 2
    expect(seasonInput.value).toBe('2')

    // Change season to 3
    fireEvent.input(seasonInput, { target: { value: '3' } })
    expect(seasonInput.value).toBe('3')

    vi.mocked(apiFetch).mockResolvedValueOnce({ status: 'ok' })

    const confirmBtn = screen.getByRole('button', { name: 'Confirm merge' })
    fireEvent.click(confirmBtn)

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/admin/season-audit/accept', {
        method: 'POST',
        body: JSON.stringify({
          source_title_id: 3,
          target_title_id: 4,
          season_number: 3,
        }),
      })
    })
  })

  it('displays error banner when direct merge fails', async () => {
    vi.mocked(apiFetch).mockResolvedValueOnce({
      proposals: [
        {
          source_title_id: 30,
          source_name: 'Dune',
          source_year: 2021,
          source_cover_url: null,
          source_seasons_count: 0,
          source_match_status: 'unconfirmed',
          target_title_id: 31,
          target_name: 'Dune',
          target_year: 2021,
          target_cover_url: null,
          target_seasons_count: 0,
          target_match_status: 'confirmed',
          title_type: 'movie',
          merge_mode: 'direct',
          season_number: 0,
          shared_id: 'tmdb:438631',
        },
      ],
    })

    render(<AdminSeasonAudit />)

    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Merge' })).not.toBeNull()
    })

    vi.mocked(apiFetch).mockRejectedValueOnce(new Error('Cannot merge titles of different types'))

    fireEvent.click(screen.getByRole('button', { name: 'Merge' }))

    await waitFor(() => {
      expect(screen.getByText('Cannot merge titles of different types')).not.toBeNull()
    })
  })

  it('calls dismiss endpoint when clicking Dismiss', async () => {
    vi.mocked(apiFetch).mockResolvedValueOnce({
      proposals: [
        {
          source_title_id: 1,
          source_name: 'Source Show',
          source_year: 2024,
          source_cover_url: null,
          source_seasons_count: 1,
          source_match_status: 'confirmed',
          target_title_id: 2,
          target_name: 'Target Show',
          target_year: 2023,
          target_cover_url: null,
          target_seasons_count: 1,
          target_match_status: 'confirmed',
          title_type: 'series',
          merge_mode: 'season',
          season_number: 2,
          shared_id: 'imdb:tt1111111',
        },
      ],
    })

    render(<AdminSeasonAudit />)

    await waitFor(() => {
      expect(screen.getByText('Source Show')).not.toBeNull()
    })

    vi.mocked(apiFetch).mockResolvedValueOnce({ status: 'ok' })

    const dismissBtn = screen.getByRole('button', { name: 'Dismiss' })
    fireEvent.click(dismissBtn)

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/admin/season-audit/dismiss', {
        method: 'POST',
        body: JSON.stringify({
          source_title_id: 1,
          target_title_id: 2,
        }),
      })
    })
  })
})
