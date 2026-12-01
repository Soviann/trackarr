import { render, screen, waitFor, fireEvent, cleanup } from '@testing-library/preact'
import { vi, describe, it, expect, beforeEach, afterEach } from 'vitest'
import { AdminJellyfin } from './AdminJellyfin'
import { apiFetch } from '../api'
import { setLocale } from '../i18n'

vi.mock('../api', () => ({
  apiFetch: vi.fn(),
}))

vi.mock('preact-router', () => ({
  route: vi.fn(),
}))

describe('AdminJellyfin (Media Servers) Page', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    localStorage.clear()
    setLocale('en')
    Object.assign(navigator, {
      clipboard: {
        writeText: vi.fn().mockResolvedValue(undefined),
      },
    })
  })

  afterEach(() => {
    cleanup()
  })

  const mockSettings = {
    jellyfin_configured: true,
    jellyfin_last_scrobble_at: '2026-10-01T20:15:00Z',
    plex_last_scrobble_at: '2026-10-02T22:30:00Z',
  }

  const mockSysSettings = {
    jellyfin_webhook_secret: 'jf-secret-xyz',
    jellyfin_webhook_url: 'https://trackarr.local/api/webhook/jellyfin/jf-secret-xyz',
    plex_webhook_secret: 'plex-secret-abc',
    plex_webhook_url: 'https://trackarr.local/api/webhook/plex/plex-secret-abc',
  }

  it('renders Jellyfin and Plex sections with status, secrets, and instructions', async () => {
    vi.mocked(apiFetch).mockImplementation(async (url: string) => {
      if (url === '/settings') return mockSettings
      if (url === '/admin/system-settings') return mockSysSettings
      return {}
    })

    render(<AdminJellyfin />)

    await waitFor(() => {
      expect(screen.getByText('Media Servers & Webhooks')).toBeTruthy()
    })

    expect(screen.getByRole('heading', { name: /Jellyfin/, level: 2 })).toBeTruthy()
    expect(screen.getByRole('heading', { name: /Plex/, level: 2 })).toBeTruthy()
    expect(screen.getByDisplayValue('jf-secret-xyz')).toBeTruthy()
    expect(screen.getByDisplayValue('plex-secret-abc')).toBeTruthy()
    expect(screen.getByDisplayValue('https://trackarr.local/api/webhook/jellyfin/jf-secret-xyz')).toBeTruthy()
    expect(screen.getByDisplayValue('https://trackarr.local/api/webhook/plex/plex-secret-abc')).toBeTruthy()
    expect(screen.getByText('Webhook Configuration in Jellyfin')).toBeTruthy()
    expect(
      screen.getByText(/Notification Types: Playback Start, Playback Stop, User Data Saved, Item Added/)
    ).toBeTruthy()
    expect(screen.getByText('Webhook Configuration in Plex')).toBeTruthy()
  })

  it('copies webhook URL to clipboard upon clicking Copy URL', async () => {
    vi.mocked(apiFetch).mockImplementation(async (url: string) => {
      if (url === '/settings') return mockSettings
      if (url === '/admin/system-settings') return mockSysSettings
      return {}
    })

    render(<AdminJellyfin />)

    await waitFor(() => {
      expect(screen.getAllByRole('button', { name: /Copy URL/i }).length).toBe(2)
    })

    const copyButtons = screen.getAllByRole('button', { name: /Copy URL/i })
    fireEvent.click(copyButtons[0])

    expect(navigator.clipboard.writeText).toHaveBeenCalledWith(
      'https://trackarr.local/api/webhook/jellyfin/jf-secret-xyz'
    )
  })

  it('saves updated secrets on Save Settings click', async () => {
    vi.mocked(apiFetch).mockImplementation(async (url: string) => {
      if (url === '/settings') return mockSettings
      if (url === '/admin/system-settings') return mockSysSettings
      return {}
    })

    render(<AdminJellyfin />)

    await waitFor(() => {
      expect(screen.getByDisplayValue('jf-secret-xyz')).toBeTruthy()
    })

    const jfInput = screen.getByDisplayValue('jf-secret-xyz')
    fireEvent.input(jfInput, { target: { value: 'new-jf-secret' } })

    const saveBtn = screen.getByRole('button', { name: /Save Settings/i })
    fireEvent.click(saveBtn)

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/admin/system-settings', {
        method: 'PUT',
        body: JSON.stringify({
          jellyfin_webhook_secret: 'new-jf-secret',
          jellyfin_url: '',
          jellyfin_api_key: '',
          jellyfin_user_id: '',
          plex_webhook_secret: 'plex-secret-abc',
        }),
      })
    })

    await waitFor(() => {
      expect(screen.getByText('Media server settings saved successfully!')).toBeTruthy()
    })
  })

  it('displays None recorded yet when last scrobble timestamps are null', async () => {
    vi.mocked(apiFetch).mockImplementation(async (url: string) => {
      if (url === '/settings') {
        return {
          jellyfin_configured: false,
          jellyfin_last_scrobble_at: null,
          plex_last_scrobble_at: null,
        }
      }
      if (url === '/admin/system-settings') return mockSysSettings
      return {}
    })

    render(<AdminJellyfin />)

    await waitFor(() => {
      expect(screen.getAllByText('None recorded').length).toBe(2)
    })
  })

  it('displays error banner when saving media server settings fails', async () => {
    vi.mocked(apiFetch).mockImplementation(async (url: string, opts?: { method?: string }) => {
      if (url === '/settings') return mockSettings
      if (url === '/admin/system-settings' && !opts?.method) return mockSysSettings
      if (url === '/admin/system-settings' && opts?.method === 'PUT') {
        throw new Error('Save failed: unauthorized')
      }
      return {}
    })

    render(<AdminJellyfin />)

    await waitFor(() => {
      expect(screen.getByDisplayValue('jf-secret-xyz')).toBeTruthy()
    })

    const saveBtn = screen.getByRole('button', { name: /Save Settings/i })
    fireEvent.click(saveBtn)

    await waitFor(() => {
      expect(screen.getByText('Save failed: unauthorized')).toBeTruthy()
    })
  })

  it('disables Sync Unwatched Media and Catch up Watched Media buttons when Jellyfin API is not configured', async () => {
    vi.mocked(apiFetch).mockImplementation(async (url: string) => {
      if (url === '/settings') return mockSettings
      if (url === '/admin/system-settings') {
        return { ...mockSysSettings, jellyfin_api_configured: false }
      }
      return {}
    })

    render(<AdminJellyfin />)

    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Sync Unwatched Media' })).toBeTruthy()
      expect(screen.getByRole('button', { name: 'Catch up Watched Media' })).toBeTruthy()
    })

    const syncBtn = screen.getByRole('button', { name: 'Sync Unwatched Media' }) as HTMLButtonElement
    const catchupBtn = screen.getByRole('button', { name: 'Catch up Watched Media' }) as HTMLButtonElement
    expect(syncBtn.disabled).toBe(true)
    expect(catchupBtn.disabled).toBe(true)
  })

  it('syncs unwatched media (movies and series), shows loading state, and renders localized summary', async () => {
    let resolveSync: ((value: unknown) => void) | undefined
    const pendingSync = new Promise((resolve) => {
      resolveSync = resolve
    })

    vi.mocked(apiFetch).mockImplementation((url: string, opts?: { method?: string }) => {
      if (url === '/settings') return Promise.resolve(mockSettings)
      if (url === '/admin/system-settings') {
        return Promise.resolve({ ...mockSysSettings, jellyfin_api_configured: true })
      }
      if (url === '/admin/jellyfin/sync-unwatched' && opts?.method === 'POST') {
        return pendingSync
      }
      return Promise.resolve({})
    })

    render(<AdminJellyfin />)

    await waitFor(() => {
      const btn = screen.getByRole('button', { name: 'Sync Unwatched Media' }) as HTMLButtonElement
      expect(btn.disabled).toBe(false)
    })

    const syncBtn = screen.getByRole('button', { name: 'Sync Unwatched Media' })
    fireEvent.click(syncBtn)

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/admin/jellyfin/sync-unwatched', {
        method: 'POST',
        body: JSON.stringify({ dry_run: false }),
      })
      const loadingBtn = screen.getByRole('button', { name: 'Syncing unwatched media...' }) as HTMLButtonElement
      expect(loadingBtn.disabled).toBe(true)
    })

    resolveSync?.({
      dry_run: false,
      fetched: 12,
      unwatched: 5,
      created: 3,
      skipped: 2,
      errors: 0,
    })

    await waitFor(() => {
      const statusAlert = screen.getByRole('status')
      expect(statusAlert.textContent).toBe(
        'Unwatched sync — Fetched: 12 · Unwatched: 5 · Created: 3 · Skipped: 2 · Errors: 0'
      )
      const doneBtn = screen.getByRole('button', { name: 'Sync Unwatched Media' }) as HTMLButtonElement
      expect(doneBtn.disabled).toBe(false)
    })
  })

  it('displays error banner when syncing unwatched media fails', async () => {
    vi.mocked(apiFetch).mockImplementation(async (url: string, opts?: { method?: string }) => {
      if (url === '/settings') return mockSettings
      if (url === '/admin/system-settings') {
        return { ...mockSysSettings, jellyfin_api_configured: true }
      }
      if (url === '/admin/jellyfin/sync-unwatched' && opts?.method === 'POST') {
        throw new Error('Failed to sync unwatched media from Jellyfin')
      }
      return {}
    })

    render(<AdminJellyfin />)

    await waitFor(() => {
      const btn = screen.getByRole('button', { name: 'Sync Unwatched Media' }) as HTMLButtonElement
      expect(btn.disabled).toBe(false)
    })

    const syncBtn = screen.getByRole('button', { name: 'Sync Unwatched Media' })
    fireEvent.click(syncBtn)

    await waitFor(() => {
      const alert = screen.getByRole('alert')
      expect(alert.textContent).toBe('Failed to sync unwatched media from Jellyfin')
      const btn = screen.getByRole('button', { name: 'Sync Unwatched Media' }) as HTMLButtonElement
      expect(btn.disabled).toBe(false)
    })

    expect(screen.queryByRole('status')).toBeNull()
  })

  it('requires dry-run preview before executing watched media catchup and supports cancel and confirm', async () => {
    const catchupDryRun = {
      dry_run: true,
      movies_created: 2,
      movies_updated: 1,
      movies_skipped: 4,
      series_created: 1,
      episodes_marked: 8,
      episodes_skipped: 3,
      errors: 0,
      preview_items: [
        { name: 'Inception', type: 'movie', year: 2010, action: 'create' },
        { name: 'Severance', type: 'series', year: 2022, action: 'update', episodes_count: 8 },
      ],
    }

    const catchupLive = {
      ...catchupDryRun,
      dry_run: false,
    }

    vi.mocked(apiFetch).mockImplementation(async (url: string, opts?: RequestInit) => {
      if (url === '/settings') return mockSettings
      if (url === '/admin/system-settings') {
        return { ...mockSysSettings, jellyfin_api_configured: true }
      }
      if (url === '/admin/jellyfin/catchup-watched' && opts?.method === 'POST') {
        const parsed = JSON.parse(typeof opts.body === 'string' ? opts.body : '{}') as { dry_run?: boolean }
        return parsed.dry_run ? catchupDryRun : catchupLive
      }
      return {}
    })

    render(<AdminJellyfin />)

    await waitFor(() => {
      const btn = screen.getByRole('button', { name: 'Catch up Watched Media' }) as HTMLButtonElement
      expect(btn.disabled).toBe(false)
    })

    fireEvent.click(screen.getByRole('button', { name: 'Catch up Watched Media' }))

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/admin/jellyfin/catchup-watched', {
        method: 'POST',
        body: JSON.stringify({ dry_run: true }),
      })
      expect(screen.getByRole('dialog', { name: 'Watched Media Catchup Preview (Dry-Run)' })).toBeTruthy()
    })

    // Ensure dry_run: false was NOT dispatched prior to explicit confirmation
    expect(apiFetch).not.toHaveBeenCalledWith('/admin/jellyfin/catchup-watched', {
      method: 'POST',
      body: JSON.stringify({ dry_run: false }),
    })

    // Verify breakdown and preview items are rendered
    expect(screen.getByText('Movies Created')).toBeTruthy()
    expect(screen.getByText('Movies Updated')).toBeTruthy()
    expect(screen.getByText('Movies Skipped')).toBeTruthy()
    expect(screen.getByText('Series Created')).toBeTruthy()
    expect(screen.getByText('Episodes Marked')).toBeTruthy()
    expect(screen.getByText('Episodes Skipped')).toBeTruthy()
    expect(screen.getByText('Inception')).toBeTruthy()
    expect(screen.getByText('Severance')).toBeTruthy()
    expect(screen.getByText('8 ep.')).toBeTruthy()

    // Cancel closes the preview without executing live catchup
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))

    await waitFor(() => {
      expect(screen.queryByRole('dialog')).toBeNull()
    })
    expect(apiFetch).not.toHaveBeenCalledWith('/admin/jellyfin/catchup-watched', {
      method: 'POST',
      body: JSON.stringify({ dry_run: false }),
    })

    // Re-open preview and confirm execution
    fireEvent.click(screen.getByRole('button', { name: 'Catch up Watched Media' }))
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Confirm Catchup' })).toBeTruthy()
    })

    fireEvent.click(screen.getByRole('button', { name: 'Confirm Catchup' }))

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/admin/jellyfin/catchup-watched', {
        method: 'POST',
        body: JSON.stringify({ dry_run: false }),
      })
      expect(screen.queryByRole('dialog')).toBeNull()
      const statusAlert = screen.getByRole('status')
      expect(statusAlert.textContent).toBe(
        'Watched catchup — Movies: +2 / 1 updated / 4 skipped · Series: +1 · Episodes: 8 marked / 3 skipped · Errors: 0'
      )
    })
  })

  it('disables Confirm Catchup when dry-run preview detects no changes', async () => {
    vi.mocked(apiFetch).mockImplementation(async (url: string, opts?: { method?: string }) => {
      if (url === '/settings') return mockSettings
      if (url === '/admin/system-settings') {
        return { ...mockSysSettings, jellyfin_api_configured: true }
      }
      if (url === '/admin/jellyfin/catchup-watched' && opts?.method === 'POST') {
        return {
          dry_run: true,
          movies_created: 0,
          movies_updated: 0,
          movies_skipped: 3,
          series_created: 0,
          episodes_marked: 0,
          episodes_skipped: 10,
          errors: 0,
          preview_items: [],
        }
      }
      return {}
    })

    render(<AdminJellyfin />)

    await waitFor(() => {
      const btn = screen.getByRole('button', { name: 'Catch up Watched Media' }) as HTMLButtonElement
      expect(btn.disabled).toBe(false)
    })

    fireEvent.click(screen.getByRole('button', { name: 'Catch up Watched Media' }))

    await waitFor(() => {
      expect(screen.getByText(/No new watched movies or episodes to catch up/i)).toBeTruthy()
      const confirmBtn = screen.getByRole('button', { name: 'Confirm Catchup' }) as HTMLButtonElement
      expect(confirmBtn.disabled).toBe(true)
    })
  })

  it('displays error banner when watched catchup dry-run or execution fails', async () => {
    vi.mocked(apiFetch).mockImplementation(async (url: string, opts?: RequestInit) => {
      if (url === '/settings') return mockSettings
      if (url === '/admin/system-settings') {
        return { ...mockSysSettings, jellyfin_api_configured: true }
      }
      if (url === '/admin/jellyfin/catchup-watched' && opts?.method === 'POST') {
        const parsed = JSON.parse(typeof opts.body === 'string' ? opts.body : '{}') as { dry_run?: boolean }
        if (parsed.dry_run) {
          return {
            dry_run: true,
            movies_created: 1,
            movies_updated: 0,
            movies_skipped: 0,
            series_created: 0,
            episodes_marked: 0,
            episodes_skipped: 0,
            errors: 0,
            preview_items: [{ name: 'Arrival', type: 'movie', year: 2016, action: 'create' }],
          }
        }
        throw new Error('Jellyfin catchup failed upstream')
      }
      return {}
    })

    render(<AdminJellyfin />)

    await waitFor(() => {
      const btn = screen.getByRole('button', { name: 'Catch up Watched Media' }) as HTMLButtonElement
      expect(btn.disabled).toBe(false)
    })

    fireEvent.click(screen.getByRole('button', { name: 'Catch up Watched Media' }))

    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Confirm Catchup' })).toBeTruthy()
    })

    fireEvent.click(screen.getByRole('button', { name: 'Confirm Catchup' }))

    await waitFor(() => {
      expect(screen.queryByRole('dialog')).toBeNull()
      expect(screen.getByRole('alert').textContent).toBe('Jellyfin catchup failed upstream')
    })
  })
})
