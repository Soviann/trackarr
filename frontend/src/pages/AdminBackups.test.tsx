import { render, screen, waitFor, cleanup, fireEvent } from '@testing-library/preact'
import { vi, describe, it, expect, beforeEach, afterEach } from 'vitest'
import { AdminBackups } from './AdminBackups'
import { apiFetch } from '../api'

vi.mock('../api', () => ({
  apiFetch: vi.fn(),
}))

vi.mock('preact-router', () => ({
  route: vi.fn(),
}))

describe('AdminBackups Page', () => {
  beforeEach(() => {
    vi.resetAllMocks()
  })

  afterEach(() => {
    cleanup()
  })

  it('renders exports, import dropzone, and automated backup list', async () => {
    vi.mocked(apiFetch).mockImplementation(async (path: string) => {
      if (path === '/admin/backups') {
        return {
          backups: [
            {
              filename: 'trackarr-2026-12-22.json.gz',
              format: 'json',
              size_bytes: 2048,
              created_at: '2026-12-22T04:30:00Z',
              valid_header: true,
            },
          ],
        }
      }
      return {}
    })

    render(<AdminBackups />)

    await waitFor(() => {
      expect(screen.getByText('Backup & Data Management')).not.toBeNull()
      expect(screen.getByText('trackarr-2026-12-22.json.gz')).not.toBeNull()
    })

    expect(screen.getByText('1-Click Library Export')).not.toBeNull()
    expect(screen.getByText('Full JSON')).not.toBeNull()
    expect(screen.getByText('SQLite Database (.db)')).not.toBeNull()
    expect(screen.getByText('Spreadsheet CSV')).not.toBeNull()
    expect(screen.getByText('Trakt.tv Sync')).not.toBeNull()
    expect(screen.getByText('Import Backup Archive')).not.toBeNull()
    expect(screen.getByText('Restore or import titles from IMDb, Letterboxd, Simkl, Trakt, or Trackarr (.zip, .json, .csv).')).not.toBeNull()
    expect(screen.getByText('Drag & drop backup file or click to browse')).not.toBeNull()
    expect(screen.getByText('Automated Daily Backups')).not.toBeNull()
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
      return { backups: [] }
    })

    const { container } = render(<AdminBackups />)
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
      return { backups: [] }
    })

    const { container } = render(<AdminBackups />)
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
