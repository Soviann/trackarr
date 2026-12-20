import { render, screen, waitFor, fireEvent, cleanup } from '@testing-library/preact'
import { vi, describe, it, expect, beforeEach, afterEach } from 'vitest'
import { AdminAniList } from './AdminAniList'
import { ApiError, apiFetch } from '../api'
import { setLocale } from '../i18n'
import type { AniListCoverage, AniListInboundSummary, Settings } from '../types'

vi.mock('../api', async () => {
  const actual = await vi.importActual<typeof import('../api')>('../api')
  return {
    ...actual,
    apiFetch: vi.fn(),
  }
})

vi.mock('preact-router', () => ({
  route: vi.fn(),
}))

describe('AdminAniList Page', () => {
  const connectedSettings: Settings = {
    anilist_connected: true,
    anilist_token_invalid: false,
    push_subscribed: false,
    tvdb_connected: false,
    jellyfin_configured: false,
  }

  const sampleCoverage: AniListCoverage = {
    mapped_anime_count: 14,
    missing_seasons_count: 3,
    missing_movies_count: 2,
    missing_seasons: [
      {
        title_id: 42,
        title_name: 'Frieren',
        year: 2023,
        season_id: 102,
        season_number: 2,
      },
    ],
    missing_movies: [
      {
        title_id: 99,
        title_name: 'Your Name',
        year: 2016,
      },
    ],
  }

  const emptyCoverage: AniListCoverage = {
    mapped_anime_count: 10,
    missing_seasons_count: 0,
    missing_movies_count: 0,
    missing_seasons: [],
    missing_movies: [],
  }

  beforeEach(() => {
    vi.resetAllMocks()
    localStorage.clear()
    setLocale('en')
  })

  afterEach(() => {
    cleanup()
  })

  it('renders mapping coverage counts, /title/:id links, and truncation hints', async () => {
    vi.mocked(apiFetch).mockImplementation(async (url: string) => {
      if (url === '/settings') return connectedSettings
      if (url === '/admin/anilist/coverage') return sampleCoverage
      return {}
    })

    render(<AdminAniList />)

    await waitFor(() => {
      expect(screen.getByText('Mapping Coverage')).toBeTruthy()
      expect(screen.getByText('14')).toBeTruthy()
    })

    expect(screen.getByText('Mapped anime')).toBeTruthy()
    expect(screen.getByText('Seasons missing ID')).toBeTruthy()
    expect(screen.getByText('Movies missing ID')).toBeTruthy()

    const seasonLink = screen.getByRole('link', { name: /Frieren/i })
    expect(seasonLink.getAttribute('href')).toBe('/title/42')
    expect(seasonLink.textContent).toContain('S2')
    expect(seasonLink.textContent).toContain('(2023)')

    const movieLink = screen.getByRole('link', { name: /Your Name/i })
    expect(movieLink.getAttribute('href')).toBe('/title/99')
    expect(movieLink.textContent).toContain('(2016)')

    expect(screen.getByText('Showing the first 1 of 3.')).toBeTruthy()
    expect(screen.getByText('Showing the first 1 of 2.')).toBeTruthy()
  })

  it('renders positive empty state when every anime season and movie is mapped', async () => {
    vi.mocked(apiFetch).mockImplementation(async (url: string) => {
      if (url === '/settings') return connectedSettings
      if (url === '/admin/anilist/coverage') return emptyCoverage
      return {}
    })

    render(<AdminAniList />)

    await waitFor(() => {
      expect(
        screen.getByText('Every anime season and movie in your library is mapped to AniList.')
      ).toBeTruthy()
    })
  })

  it('disables manual sync buttons when disconnected or token is invalid', async () => {
    vi.mocked(apiFetch).mockImplementation(async (url: string) => {
      if (url === '/settings') {
        return { ...connectedSettings, anilist_connected: false, anilist_token_invalid: true }
      }
      if (url === '/admin/anilist/coverage') return emptyCoverage
      return {}
    })

    render(<AdminAniList />)

    await waitFor(() => {
      expect(screen.getByText('AniList connection expired.')).toBeTruthy()
    })

    const pushBtn = screen.getByRole('button', { name: 'Resync all to AniList' }) as HTMLButtonElement
    const inboundBtn = screen.getByRole('button', {
      name: 'Import / Catch up from AniList',
    }) as HTMLButtonElement
    expect(pushBtn.disabled).toBe(true)
    expect(inboundBtn.disabled).toBe(true)
  })

  it('queues resync all to AniList and displays queued/skipped summary', async () => {
    let resolvePush: ((value: unknown) => void) | undefined
    const pendingPush = new Promise((resolve) => {
      resolvePush = resolve
    })

    vi.mocked(apiFetch).mockImplementation((url: string, opts?: RequestInit) => {
      if (url === '/settings') return Promise.resolve(connectedSettings)
      if (url === '/admin/anilist/coverage') return Promise.resolve(emptyCoverage)
      if (url === '/admin/anilist/push-all' && opts?.method === 'POST') return pendingPush
      return Promise.resolve({})
    })

    render(<AdminAniList />)

    await waitFor(() => {
      const btn = screen.getByRole('button', { name: 'Resync all to AniList' }) as HTMLButtonElement
      expect(btn.disabled).toBe(false)
    })

    fireEvent.click(screen.getByRole('button', { name: 'Resync all to AniList' }))

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/admin/anilist/push-all', { method: 'POST' })
      const busyBtn = screen.getByRole('button', { name: 'Queueing resync...' }) as HTMLButtonElement
      expect(busyBtn.disabled).toBe(true)
    })

    resolvePush?.({
      seasons_queued: 5,
      seasons_skipped: 2,
      movies_queued: 3,
      movies_skipped: 1,
      total_queued: 8,
      total_skipped: 3,
    })

    await waitFor(() => {
      expect(screen.getByRole('status').textContent).toBe(
        'Resync queued — 8 added (seasons: 5, movies: 3) · 3 already queued (seasons: 2, movies: 1).'
      )
    })
  })

  it('requires dry-run preview before inbound import and refreshes settings and coverage on confirm', async () => {
    const dryRunSummary: AniListInboundSummary = {
      dry_run: true,
      fetched: 12,
      movies_created: 1,
      movies_updated: 1,
      movies_skipped: 2,
      series_created: 1,
      episodes_marked: 6,
      episodes_skipped: 4,
      ratings_added: 2,
      errors: 1,
      preview_items: [
        {
          anilist_id: 10,
          name: '<img src=x onerror=alert(1)> Akira',
          type: 'movie',
          year: 1988,
          action: 'create',
          rating_to_add: 9,
        },
        {
          anilist_id: 20,
          title_id: 42,
          name: 'Frieren',
          type: 'series',
          year: 2023,
          action: 'update',
          episodes_count: 6,
          rating_to_add: 10,
          status_change: 'plan_to_watch -> completed',
        },
      ],
    }

    const appliedSummary: AniListInboundSummary = {
      ...dryRunSummary,
      dry_run: false,
    }

    let settingsCalls = 0
    let coverageCalls = 0

    vi.mocked(apiFetch).mockImplementation(async (url: string, opts?: RequestInit) => {
      if (url === '/settings') {
        settingsCalls++
        return connectedSettings
      }
      if (url === '/admin/anilist/coverage') {
        coverageCalls++
        return coverageCalls > 1 ? emptyCoverage : sampleCoverage
      }
      if (url === '/admin/anilist/sync-inbound' && opts?.method === 'POST') {
        const body = JSON.parse(typeof opts.body === 'string' ? opts.body : '{}') as {
          dry_run?: boolean
        }
        return body.dry_run ? dryRunSummary : appliedSummary
      }
      return {}
    })

    render(<AdminAniList />)

    await waitFor(() => {
      const btn = screen.getByRole('button', {
        name: 'Import / Catch up from AniList',
      }) as HTMLButtonElement
      expect(btn.disabled).toBe(false)
    })

    fireEvent.click(screen.getByRole('button', { name: 'Import / Catch up from AniList' }))

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/admin/anilist/sync-inbound', {
        method: 'POST',
        body: JSON.stringify({ dry_run: true }),
      })
      expect(screen.getByRole('dialog', { name: 'AniList Import Preview (Dry-Run)' })).toBeTruthy()
    })

    expect(apiFetch).not.toHaveBeenCalledWith('/admin/anilist/sync-inbound', {
      method: 'POST',
      body: JSON.stringify({ dry_run: false }),
    })

    expect(screen.getByText('Fetched')).toBeTruthy()
    expect(screen.getByText('Movies created')).toBeTruthy()
    expect(screen.getByText('Ratings added')).toBeTruthy()
    expect(screen.getByText('1 error(s) encountered while scanning your AniList list.')).toBeTruthy()
    expect(screen.getByText('<img src=x onerror=alert(1)> Akira')).toBeTruthy()
    expect(document.querySelector('img')).toBeNull()
    expect(screen.getByText('6 ep.')).toBeTruthy()
    expect(screen.getByText('9/10')).toBeTruthy()
    expect(screen.getByText('10/10')).toBeTruthy()
    expect(screen.getByText('Plan to Watch → Completed')).toBeTruthy()

    // Cancel closes sheet without executing dry_run: false
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).toBeNull()
    })
    expect(apiFetch).not.toHaveBeenCalledWith('/admin/anilist/sync-inbound', {
      method: 'POST',
      body: JSON.stringify({ dry_run: false }),
    })

    // Re-open and confirm
    fireEvent.click(screen.getByRole('button', { name: 'Import / Catch up from AniList' }))
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Confirm Import' })).toBeTruthy()
    })

    const settingsBefore = settingsCalls
    const coverageBefore = coverageCalls
    fireEvent.click(screen.getByRole('button', { name: 'Confirm Import' }))

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/admin/anilist/sync-inbound', {
        method: 'POST',
        body: JSON.stringify({ dry_run: false }),
      })
      expect(screen.queryByRole('dialog')).toBeNull()
      expect(screen.getByRole('status').textContent).toBe(
        'Import complete — Movies: +1 / 1 updated / 2 skipped · Series: +1 · Episodes: 6 marked / 4 skipped · Ratings: +2 · Errors: 1.'
      )
    })

    expect(settingsCalls).toBeGreaterThan(settingsBefore)
    expect(coverageCalls).toBeGreaterThan(coverageBefore)
  })

  it('disables Confirm Import when dry-run preview has no actionable changes', async () => {
    vi.mocked(apiFetch).mockImplementation(async (url: string, opts?: RequestInit) => {
      if (url === '/settings') return connectedSettings
      if (url === '/admin/anilist/coverage') return emptyCoverage
      if (url === '/admin/anilist/sync-inbound' && opts?.method === 'POST') {
        return {
          dry_run: true,
          fetched: 5,
          movies_created: 0,
          movies_updated: 0,
          movies_skipped: 3,
          series_created: 0,
          episodes_marked: 0,
          episodes_skipped: 2,
          ratings_added: 0,
          errors: 0,
          preview_items: [],
        }
      }
      return {}
    })

    render(<AdminAniList />)

    await waitFor(() => {
      const btn = screen.getByRole('button', {
        name: 'Import / Catch up from AniList',
      }) as HTMLButtonElement
      expect(btn.disabled).toBe(false)
    })

    fireEvent.click(screen.getByRole('button', { name: 'Import / Catch up from AniList' }))

    await waitFor(() => {
      expect(
        screen.getByText(
          'No new anime, episodes, or ratings to import — your library already matches AniList.'
        )
      ).toBeTruthy()
      const confirmBtn = screen.getByRole('button', { name: 'Confirm Import' }) as HTMLButtonElement
      expect(confirmBtn.disabled).toBe(true)
    })
  })

  it('enables Confirm Import for rating-only updates', async () => {
    vi.mocked(apiFetch).mockImplementation(async (url: string, opts?: RequestInit) => {
      if (url === '/settings') return connectedSettings
      if (url === '/admin/anilist/coverage') return emptyCoverage
      if (url === '/admin/anilist/sync-inbound' && opts?.method === 'POST') {
        return {
          dry_run: true,
          fetched: 1,
          movies_created: 0,
          movies_updated: 0,
          movies_skipped: 0,
          series_created: 0,
          episodes_marked: 0,
          episodes_skipped: 0,
          ratings_added: 1,
          errors: 0,
          preview_items: [
            {
              anilist_id: 55,
              title_id: 12,
              name: 'Cowboy Bebop',
              type: 'series',
              action: 'update',
              rating_to_add: 10,
            },
          ],
        }
      }
      return {}
    })

    render(<AdminAniList />)

    await waitFor(() => {
      expect(
        (screen.getByRole('button', { name: 'Import / Catch up from AniList' }) as HTMLButtonElement)
          .disabled
      ).toBe(false)
    })

    fireEvent.click(screen.getByRole('button', { name: 'Import / Catch up from AniList' }))

    await waitFor(() => {
      const confirmBtn = screen.getByRole('button', { name: 'Confirm Import' }) as HTMLButtonElement
      expect(confirmBtn.disabled).toBe(false)
    })
  })

  it('enables Confirm Import for status-only series updates', async () => {
    vi.mocked(apiFetch).mockImplementation(async (url: string, opts?: RequestInit) => {
      if (url === '/settings') return connectedSettings
      if (url === '/admin/anilist/coverage') return emptyCoverage
      if (url === '/admin/anilist/sync-inbound' && opts?.method === 'POST') {
        return {
          dry_run: true,
          fetched: 1,
          movies_created: 0,
          movies_updated: 0,
          movies_skipped: 0,
          series_created: 0,
          episodes_marked: 0,
          episodes_skipped: 12,
          ratings_added: 0,
          errors: 0,
          preview_items: [
            {
              anilist_id: 77,
              title_id: 19,
              name: 'Mob Psycho 100',
              type: 'series',
              action: 'update',
              status_change: 'watching -> completed',
            },
          ],
        }
      }
      return {}
    })

    render(<AdminAniList />)

    await waitFor(() => {
      expect(
        (screen.getByRole('button', { name: 'Import / Catch up from AniList' }) as HTMLButtonElement)
          .disabled
      ).toBe(false)
    })

    fireEvent.click(screen.getByRole('button', { name: 'Import / Catch up from AniList' }))

    await waitFor(() => {
      expect(screen.getByText('Watching → Completed')).toBeTruthy()
      const confirmBtn = screen.getByRole('button', { name: 'Confirm Import' }) as HTMLButtonElement
      expect(confirmBtn.disabled).toBe(false)
    })
  })

  it('refreshes /settings on HTTP 409 so the expired banner renders immediately', async () => {
    let tokenInvalid = false
    vi.mocked(apiFetch).mockImplementation(async (url: string, opts?: RequestInit) => {
      if (url === '/settings') {
        return { ...connectedSettings, anilist_token_invalid: tokenInvalid }
      }
      if (url === '/admin/anilist/coverage') return emptyCoverage
      if (url === '/admin/anilist/sync-inbound' && opts?.method === 'POST') {
        tokenInvalid = true
        throw new ApiError(409, 'AniList access token is invalid or expired')
      }
      return {}
    })

    render(<AdminAniList />)

    await waitFor(() => {
      expect(screen.queryByText('AniList connection expired.')).toBeNull()
      expect(
        (screen.getByRole('button', { name: 'Import / Catch up from AniList' }) as HTMLButtonElement)
          .disabled
      ).toBe(false)
    })

    fireEvent.click(screen.getByRole('button', { name: 'Import / Catch up from AniList' }))

    await waitFor(() => {
      expect(screen.getByText('AniList access token is invalid or expired')).toBeTruthy()
      expect(screen.getByText('AniList connection expired.')).toBeTruthy()
    })
  })

  it('closes preview sheet and refreshes /settings on HTTP 409 during confirm', async () => {
    let tokenInvalid = false
    vi.mocked(apiFetch).mockImplementation(async (url: string, opts?: RequestInit) => {
      if (url === '/settings') {
        return { ...connectedSettings, anilist_token_invalid: tokenInvalid }
      }
      if (url === '/admin/anilist/coverage') return emptyCoverage
      if (url === '/admin/anilist/sync-inbound' && opts?.method === 'POST') {
        const body = JSON.parse(typeof opts.body === 'string' ? opts.body : '{}') as {
          dry_run?: boolean
        }
        if (body.dry_run) {
          return {
            dry_run: true,
            fetched: 1,
            movies_created: 1,
            movies_updated: 0,
            movies_skipped: 0,
            series_created: 0,
            episodes_marked: 0,
            episodes_skipped: 0,
            ratings_added: 0,
            errors: 0,
            preview_items: [
              { anilist_id: 1, name: 'Spirited Away', type: 'movie', year: 2001, action: 'create' },
            ],
          }
        }
        tokenInvalid = true
        throw new ApiError(409, 'AniList access token is invalid or expired')
      }
      return {}
    })

    render(<AdminAniList />)

    await waitFor(() => {
      expect(
        (screen.getByRole('button', { name: 'Import / Catch up from AniList' }) as HTMLButtonElement)
          .disabled
      ).toBe(false)
    })

    fireEvent.click(screen.getByRole('button', { name: 'Import / Catch up from AniList' }))

    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Confirm Import' })).toBeTruthy()
    })

    fireEvent.click(screen.getByRole('button', { name: 'Confirm Import' }))

    await waitFor(() => {
      expect(screen.queryByRole('dialog')).toBeNull()
      expect(screen.getByText('AniList connection expired.')).toBeTruthy()
      expect(screen.getByText('AniList access token is invalid or expired')).toBeTruthy()
    })
  })

  it('refreshes /settings on HTTP 409 during push-all', async () => {
    let tokenInvalid = false
    vi.mocked(apiFetch).mockImplementation(async (url: string, opts?: RequestInit) => {
      if (url === '/settings') {
        return { ...connectedSettings, anilist_token_invalid: tokenInvalid }
      }
      if (url === '/admin/anilist/coverage') return emptyCoverage
      if (url === '/admin/anilist/push-all' && opts?.method === 'POST') {
        tokenInvalid = true
        throw new ApiError(409, 'AniList access token is invalid or expired')
      }
      return {}
    })

    render(<AdminAniList />)

    await waitFor(() => {
      expect(
        (screen.getByRole('button', { name: 'Resync all to AniList' }) as HTMLButtonElement).disabled
      ).toBe(false)
    })

    fireEvent.click(screen.getByRole('button', { name: 'Resync all to AniList' }))

    await waitFor(() => {
      expect(screen.getByText('AniList connection expired.')).toBeTruthy()
      expect(screen.getByText('AniList access token is invalid or expired')).toBeTruthy()
    })
  })

  it('renders coverage error alert when /admin/anilist/coverage fails', async () => {
    vi.mocked(apiFetch).mockImplementation(async (url: string) => {
      if (url === '/settings') return connectedSettings
      if (url === '/admin/anilist/coverage') throw new Error('network error')
      return {}
    })

    render(<AdminAniList />)

    await waitFor(() => {
      expect(screen.getByText('Could not load AniList mapping coverage.')).toBeTruthy()
    })
  })
})
