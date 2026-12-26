import { render, screen, waitFor, cleanup, fireEvent, act } from '@testing-library/preact'
import { vi, describe, it, expect, beforeEach, afterEach } from 'vitest'
import { route } from 'preact-router'
import { Admin } from './Admin'
import { apiFetch } from '../api'

vi.mock('../api', () => ({
  apiFetch: vi.fn(),
}))

vi.mock('preact-router', () => ({
  route: vi.fn(),
}))

describe('Admin Dashboard Page', () => {
  beforeEach(() => {
    vi.resetAllMocks()
  })

  afterEach(() => {
    cleanup()
  })

  it('renders all three categories and cards with badges', async () => {
    vi.mocked(apiFetch).mockImplementation(async (path: string) => {
      if (path === '/admin/counts') {
        return {
          pending_validations: 4,
          dead_tasks: 2,
        }
      }
      if (path === '/admin/auth-settings') {
        return {
          auth_mode: 'hybrid',
          has_password: true,
          has_google: true,
        }
      }
      if (path === '/admin/system-settings') {
        return {
          app_version: 'v1.21.6',
          tmdb_configured: true,
          tvdb_configured: true,
          radarr_configured: true,
          sonarr_configured: true,
          anilist_configured: true,
          vapid_configured: true,
        }
      }
      if (path === '/admin/backups') {
        return {
          backups: [
            {
              filename: 'trackarr-2026-12-22.db.gz',
              format: 'sqlite',
              size_bytes: 1024,
              created_at: '2026-12-22T04:30:00Z',
              valid_header: true,
            },
          ],
        }
      }
      return {}
    })

    render(<Admin />)

    await waitFor(() => {
      expect(screen.getByText('Admin Dashboard')).not.toBeNull()
    })

    // Header version
    expect(screen.getByText('v1.21.6')).not.toBeNull()

    // Section 1
    expect(screen.getByText('Activity & Immediate Actions')).not.toBeNull()
    expect(screen.getByText('Match Validations')).not.toBeNull()
    expect(screen.getByText('4')).not.toBeNull()
    expect(screen.getByText('Background Tasks & Errors')).not.toBeNull()
    expect(screen.getByText('2')).not.toBeNull()
    expect(screen.getByText('Duplicate & Season Audit')).not.toBeNull()
    expect(screen.getByText('Detect and merge duplicate movies, series, and split anime seasons')).not.toBeNull()

    // Section 2
    expect(screen.getByText('Integrations & External Services')).not.toBeNull()
    expect(screen.getByText('System Settings & API Keys')).not.toBeNull()
    expect(screen.getByText('Arr Stack')).not.toBeNull()
    expect(screen.getByText('Radarr / Sonarr / Prowlarr')).not.toBeNull()
    expect(screen.getByText('AniList Synchronization')).not.toBeNull()
    expect(screen.getByText('Notifications & Channels')).not.toBeNull()

    // Section 3
    expect(screen.getByText('Security & Maintenance')).not.toBeNull()
    expect(screen.getByText('Authentication & Access')).not.toBeNull()
    expect(screen.getByText('Hybrid Mode')).not.toBeNull()
    expect(screen.getByText('Backup & Data Management')).not.toBeNull()
    expect(screen.getByText('Export, import archives, and manage automated daily backups')).not.toBeNull()
    expect(screen.getByText('Documentation & Help')).not.toBeNull()
    expect(screen.getByText('Refresh All Metadata')).not.toBeNull()

    // Clicking the Backup & Data Management card navigates to the dedicated admin page
    const backupCard = screen.getByText('Backup & Data Management').closest('button') as HTMLButtonElement
    fireEvent.click(backupCard)
    expect(route).toHaveBeenCalledWith('/admin/backups')
  })

  it('shows amber warning badge and accent on AniList card when anilist_token_invalid is true', async () => {
    vi.mocked(apiFetch).mockImplementation(async (path: string) => {
      if (path === '/admin/counts') {
        return {
          pending_validations: 0,
          dead_tasks: 0,
          anilist_token_invalid: true,
        }
      }
      if (path === '/admin/auth-settings') {
        return {
          auth_mode: 'password',
          has_password: true,
          has_google: false,
        }
      }
      if (path === '/admin/system-settings') {
        return {
          tmdb_configured: true,
          tvdb_configured: false,
          radarr_configured: false,
          sonarr_configured: false,
          anilist_configured: true,
          vapid_configured: false,
        }
      }
      return {}
    })

    render(<Admin />)

    await waitFor(() => {
      expect(screen.getByText('Token expired')).not.toBeNull()
    })

    const badge = screen.getByText('Token expired')
    expect(badge.className).toContain('warning')
    const anilistCard = badge.closest('button') as HTMLButtonElement
    expect(anilistCard).not.toBeNull()
    expect(anilistCard.style.getPropertyValue('--card-color')).toBe('var(--status-warn)')
    expect(screen.queryByText('Synced')).toBeNull()
  })

  it('shows normal synced badge on AniList card when anilist_token_invalid is false', async () => {
    vi.mocked(apiFetch).mockImplementation(async (path: string) => {
      if (path === '/admin/counts') {
        return {
          pending_validations: 0,
          dead_tasks: 0,
          anilist_token_invalid: false,
        }
      }
      if (path === '/admin/auth-settings') {
        return {
          auth_mode: 'password',
          has_password: true,
          has_google: false,
        }
      }
      if (path === '/admin/system-settings') {
        return {
          tmdb_configured: true,
          tvdb_configured: false,
          radarr_configured: false,
          sonarr_configured: false,
          anilist_configured: true,
          vapid_configured: false,
        }
      }
      return {}
    })

    render(<Admin />)

    await waitFor(() => {
      expect(screen.getByText('Synced')).not.toBeNull()
    })

    const badge = screen.getByText('Synced')
    expect(badge.className).toContain('active')
    expect(badge.className).not.toContain('warning')
    const anilistCard = badge.closest('button') as HTMLButtonElement
    expect(anilistCard.style.getPropertyValue('--card-color')).toBe('var(--brand-anilist)')
    expect(screen.queryByText('Token expired')).toBeNull()
  })

  describe('SSE refresh polling fallback and live updates', () => {
    const dispatchSSE = (type: string, data: unknown = null) => {
      window.dispatchEvent(new CustomEvent('trackarr:sse', { detail: { type, data } }))
    }

    const flush = async () => {
      await act(async () => {
        await Promise.resolve()
        await Promise.resolve()
      })
    }

    beforeEach(() => {
      vi.useFakeTimers()
    })

    afterEach(() => {
      vi.useRealTimers()
    })

    it('polls /admin/refresh-all/status every 2000 ms when sseConnected is false and pauses when true', async () => {
      let statusCalls = 0
      vi.mocked(apiFetch).mockImplementation(async (path: string) => {
        if (path === '/admin/refresh-all/status') {
          statusCalls += 1
          return {
            status: 'running',
            total_titles: 10,
            processed_titles: 3,
            current_title: 'Dune',
          }
        }
        return {}
      })

      const { rerender } = render(<Admin sseConnected={false} />)
      await flush()
      expect(statusCalls).toBe(1)

      await act(async () => {
        vi.advanceTimersByTime(2000)
        await Promise.resolve()
      })
      expect(statusCalls).toBe(2)

      await act(async () => {
        vi.advanceTimersByTime(2000)
        await Promise.resolve()
      })
      expect(statusCalls).toBe(3)

      // Connecting SSE stops polling immediately
      rerender(<Admin sseConnected={true} />)
      await act(async () => {
        vi.advanceTimersByTime(6000)
        await Promise.resolve()
      })
      expect(statusCalls).toBe(3)

      // Losing SSE while still running re-engages the 2000 ms fallback
      rerender(<Admin sseConnected={false} />)
      await act(async () => {
        vi.advanceTimersByTime(2000)
        await Promise.resolve()
      })
      expect(statusCalls).toBe(4)
    })

    it('does not poll when sseConnected is true and applies valid refresh.progress directly', async () => {
      let statusCalls = 0
      vi.mocked(apiFetch).mockImplementation(async (path: string) => {
        if (path === '/admin/refresh-all/status') {
          statusCalls += 1
          return {
            status: 'idle',
            total_titles: 0,
            processed_titles: 0,
          }
        }
        return {}
      })

      render(<Admin sseConnected={true} />)
      await flush()
      expect(statusCalls).toBe(1)

      act(() => {
        dispatchSSE('refresh.progress', {
          status: 'running',
          total_titles: 20,
          processed_titles: 10,
          current_title: 'Arrival',
        })
      })

      expect(screen.getByText(/Arrival/)).not.toBeNull()
      expect(screen.getByText(/10.*20/)).not.toBeNull()
      expect(statusCalls).toBe(1)

      // Still does not poll while SSE is connected
      await act(async () => {
        vi.advanceTimersByTime(6000)
        await Promise.resolve()
      })
      expect(statusCalls).toBe(1)
    })

    it('falls back to refetching status on malformed refresh.progress and refreshes counts on counts.changed', async () => {
      let statusCalls = 0
      let countCalls = 0
      vi.mocked(apiFetch).mockImplementation(async (path: string) => {
        if (path === '/admin/refresh-all/status') {
          statusCalls += 1
          return { status: 'idle', total_titles: 0, processed_titles: 0 }
        }
        if (path === '/admin/counts') {
          countCalls += 1
          return { pending_validations: countCalls === 1 ? 1 : 5, dead_tasks: 0 }
        }
        return {}
      })

      const { unmount } = render(<Admin sseConnected={true} />)
      await flush()
      expect(statusCalls).toBe(1)
      expect(countCalls).toBe(1)
      expect(screen.getByText('1')).not.toBeNull()

      await act(async () => {
        dispatchSSE('refresh.progress', null)
        dispatchSSE('counts.changed', { source: 'taskqueue' })
        await Promise.resolve()
        await Promise.resolve()
      })

      expect(statusCalls).toBe(2)
      expect(countCalls).toBe(2)
      expect(screen.getByText('5')).not.toBeNull()

      act(() => {
        unmount()
      })
      await act(async () => {
        dispatchSSE('refresh.progress', { status: 'idle' })
        dispatchSSE('counts.changed', {})
        await Promise.resolve()
      })
      expect(statusCalls).toBe(2)
      expect(countCalls).toBe(2)
    })
  })
})
