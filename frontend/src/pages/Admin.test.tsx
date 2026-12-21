import { render, screen, waitFor, cleanup, fireEvent } from '@testing-library/preact'
import { vi, describe, it, expect, beforeEach, afterEach } from 'vitest'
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
    expect(screen.getByText('Documentation & Help')).not.toBeNull()
    expect(screen.getByText('Refresh All Metadata')).not.toBeNull()

    // Section 4: Data Management & Backups
    expect(screen.getByText('Backup & Data Management')).not.toBeNull()
    expect(screen.getByText('1-Click Library Export')).not.toBeNull()
    expect(screen.getByText('Full JSON')).not.toBeNull()
    expect(screen.getByText('Spreadsheet CSV')).not.toBeNull()
    expect(screen.getByText('Trakt.tv Sync')).not.toBeNull()
    expect(screen.getByText('Import Backup Archive')).not.toBeNull()
    expect(screen.getByText('Restore or import titles from IMDb, Letterboxd, Simkl, Trakt, or Trackarr (.zip, .json, .csv).')).not.toBeNull()
    expect(screen.getByText('Drag & drop backup file or click to browse')).not.toBeNull()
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

  it('displays detected format label in dry-run preview BottomSheet when returned by backend', async () => {
    vi.mocked(apiFetch).mockImplementation(async (path: string) => {
      if (path === '/admin/import?dry_run=true') {
        return {
          dry_run: true,
          total: 12,
          created: 9,
          skipped: 3,
          errors: 0,
          format: 'IMDb CSV',
        }
      }
      return {}
    })

    const { container } = render(<Admin />)
    const fileInput = container.querySelector('input[type="file"]') as HTMLInputElement
    expect(fileInput).not.toBeNull()

    const file = new File(['Const,Title Type,Your Rating,Date Rated\n'], 'ratings.csv', { type: 'text/csv' })
    fireEvent.change(fileInput, { target: { files: [file] } })

    await waitFor(() => {
      expect(screen.getByRole('dialog', { name: 'Import Preview (Dry-Run)' })).not.toBeNull()
    })

    expect(apiFetch).toHaveBeenCalledWith(
      '/admin/import?dry_run=true',
      expect.objectContaining({ method: 'POST', body: expect.any(FormData) }),
    )
    expect(screen.getByText('ratings.csv')).not.toBeNull()
    expect(screen.getByText('Detected format: IMDb CSV')).not.toBeNull()
    expect(screen.getByText('12')).not.toBeNull()
    expect(screen.getByText('+9')).not.toBeNull()
    expect(screen.getByText('3')).not.toBeNull()
  })

  it.each([
    ['absent', undefined],
    ['empty', ''],
    ['whitespace-only', '   '],
  ])('omits detected format label in dry-run preview when format is %s', async (_label, format) => {
    vi.mocked(apiFetch).mockImplementation(async (path: string) => {
      if (path === '/admin/import?dry_run=true') {
        return {
          dry_run: true,
          total: 4,
          created: 2,
          skipped: 2,
          errors: 0,
          ...(format !== undefined ? { format } : {}),
        }
      }
      return {}
    })

    const { container } = render(<Admin />)
    const fileInput = container.querySelector('input[type="file"]') as HTMLInputElement
    const file = new File(['{}'], 'backup.json', { type: 'application/json' })
    fireEvent.change(fileInput, { target: { files: [file] } })

    await waitFor(() => {
      expect(screen.getByRole('dialog', { name: 'Import Preview (Dry-Run)' })).not.toBeNull()
    })

    expect(screen.getByText('backup.json')).not.toBeNull()
    expect(screen.queryByText(/Detected format:/)).toBeNull()
  })
})
