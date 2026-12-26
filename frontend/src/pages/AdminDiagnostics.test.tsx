import { render, screen, waitFor, cleanup, fireEvent, within } from '@testing-library/preact'
import { vi, describe, it, expect, beforeEach, afterEach } from 'vitest'
import { AdminDiagnostics } from './AdminDiagnostics'
import { ApiError, apiFetch } from '../api'

vi.mock('../api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api')>()
  return {
    ...actual,
    apiFetch: vi.fn(),
  }
})

vi.mock('preact-router', () => ({
  route: vi.fn(),
}))

const RUNNABLE_JOBS = [
  'covers_fetch',
  'extended_credits',
  'jellyfin_unwatched',
  'maintenance',
  'metadata_refresh',
]

function makeDiagnostics(overrides: Record<string, unknown> = {}) {
  return {
    database: {
      db_size_bytes: 1048576,
      wal_size_bytes: 65536,
      page_count: 256,
      freelist_count: 4,
      page_size: 4096,
    },
    covers: { count: 42, total_bytes: 2097152 },
    backups: {
      count: 1,
      total_bytes: 524288,
      files: [{ name: 'trackarr-2026-12-11.db', size_bytes: 524288, modified_at: new Date().toISOString() }],
    },
    cache: {
      entries: 10,
      max_entries: 256,
      hits: 80,
      misses: 20,
      evictions: 1,
      invalidations: 3,
      hit_rate: 0.8,
    },
    scheduler: [
      { job: 'maintenance', last_run_at: new Date().toISOString(), duration_ms: 15, status: 'ok', summary: 'purged=0' },
    ],
    client_errors: [
      { timestamp: new Date().toISOString(), message: 'Sample UI error' },
    ],
    generated_at: new Date().toISOString(),
    ...overrides,
  }
}

function makeArrActivity(overrides: Record<string, unknown> = {}) {
  return {
    radarr: { configured: true, reachable: true, health: [] },
    sonarr: {
      configured: true,
      reachable: false,
      error: 'timeout',
      health: [{ source: 'Indexer', type: 'warning', message: 'Indexer slow' }],
    },
    queue: [
      {
        app: 'radarr',
        id: 42,
        title_id: 7,
        title: 'Inception',
        status: 'downloading',
        progress_percent: 62.5,
        size_bytes: 1000000,
        size_left_bytes: 375000,
        time_left: '00:02:10',
        download_client: 'qBittorrent',
      },
    ],
    disk_space: [],
    fetched_at: new Date().toISOString(),
    ...overrides,
  }
}

describe('AdminDiagnostics Page', () => {
  beforeEach(() => {
    vi.resetAllMocks()
  })

  afterEach(() => {
    cleanup()
  })

  it('renders system diagnostics and live arr queue', async () => {
    vi.mocked(apiFetch).mockImplementation(async (path: string) => {
      if (path === '/admin/diagnostics') return makeDiagnostics()
      if (path === '/arr/activity') return makeArrActivity()
      return {}
    })

    render(<AdminDiagnostics />)

    await waitFor(() => {
      expect(screen.getByText('Diagnostics Center')).not.toBeNull()
    })

    expect(screen.getByText('Inception')).not.toBeNull()
    expect(screen.getByText('62.5%')).not.toBeNull()
    expect(screen.getByText('80%')).not.toBeNull()
    expect(screen.getByText('maintenance')).not.toBeNull()
    expect(screen.getByText('trackarr-2026-12-11.db')).not.toBeNull()
    expect(screen.getByText('Sample UI error')).not.toBeNull()
    expect(screen.getByText('Indexer slow')).not.toBeNull()
    expect(screen.getByText('No disk space information reported by Radarr or Sonarr.')).not.toBeNull()
  })

  it('handles null array fields in API payloads and shows the 5 runnable jobs as Never run', async () => {
    vi.mocked(apiFetch).mockImplementation(async (path: string) => {
      if (path === '/admin/diagnostics') {
        return makeDiagnostics({
          backups: { count: 0, total_bytes: 0, files: null },
          scheduler: null,
          client_errors: null,
        })
      }
      if (path === '/arr/activity') {
        return {
          radarr: { configured: false, reachable: false, health: null },
          sonarr: { configured: false, reachable: false, health: null },
          queue: null,
          disk_space: null,
          fetched_at: new Date().toISOString(),
        }
      }
      return {}
    })

    render(<AdminDiagnostics />)

    await waitFor(() => {
      expect(screen.getByText('No active downloads in Radarr or Sonarr.')).not.toBeNull()
    })
    expect(screen.getByText('No disk space information reported by Radarr or Sonarr.')).not.toBeNull()
    expect(screen.getByText('No automated backups found.')).not.toBeNull()
    expect(screen.getByText('No browser errors recorded.')).not.toBeNull()

    for (const job of RUNNABLE_JOBS) {
      expect(screen.getByText(job)).not.toBeNull()
    }
    expect(screen.getAllByText('Never run')).toHaveLength(5)
    expect(screen.getAllByRole('button', { name: 'Run' })).toHaveLength(5)
  })

  it('renders NAS disk space gauges with exact normal, warning, and critical thresholds', async () => {
    vi.mocked(apiFetch).mockImplementation(async (path: string) => {
      if (path === '/admin/diagnostics') return makeDiagnostics()
      if (path === '/arr/activity') {
        return makeArrActivity({
          disk_space: [
            {
              path: '/volume1/media',
              label: 'Media Pool',
              free_bytes: 150000000000,
              total_bytes: 1000000000000,
              free_pct: 15.0,
              sources: ['radarr', 'sonarr'],
            },
            {
              path: '/volume1/downloads',
              free_bytes: 149000000000,
              total_bytes: 1000000000000,
              free_pct: 14.9,
              sources: ['radarr'],
            },
            {
              path: '/volume1/archive',
              free_bytes: 50000000000,
              total_bytes: 1000000000000,
              free_pct: 5.0,
              sources: ['sonarr'],
            },
            {
              path: '/volume1/urgent',
              free_bytes: 49000000000,
              total_bytes: 1000000000000,
              free_pct: 4.9,
              sources: ['radarr'],
            },
          ],
        })
      }
      return {}
    })

    render(<AdminDiagnostics />)

    await waitFor(() => {
      expect(screen.getByText('Media Pool')).not.toBeNull()
    })

    const mediaGauge = screen.getByRole('progressbar', { name: 'Free disk space on /volume1/media: 15.0%' })
    expect(mediaGauge.getAttribute('aria-valuenow')).toBe('15')
    expect(mediaGauge.getAttribute('aria-valuemin')).toBe('0')
    expect(mediaGauge.getAttribute('aria-valuemax')).toBe('100')
    expect((mediaGauge.firstElementChild as HTMLElement).className).toMatch(/diskFillNormal/)

    const downloadsGauge = screen.getByRole('progressbar', { name: 'Free disk space on /volume1/downloads: 14.9%' })
    expect((downloadsGauge.firstElementChild as HTMLElement).className).toMatch(/diskFillWarn/)

    const archiveGauge = screen.getByRole('progressbar', { name: 'Free disk space on /volume1/archive: 5.0%' })
    expect((archiveGauge.firstElementChild as HTMLElement).className).toMatch(/diskFillWarn/)

    const urgentGauge = screen.getByRole('progressbar', { name: 'Free disk space on /volume1/urgent: 4.9%' })
    expect((urgentGauge.firstElementChild as HTMLElement).className).toMatch(/diskFillCrit/)

    expect(screen.getAllByText('Low disk space')).toHaveLength(2)
    expect(screen.getAllByText('Critical disk space')).toHaveLength(1)
  })

  it('opens queue removal drawer with defaults, sends toggled payload, and refreshes arr activity', async () => {
    let arrFetches = 0
    vi.mocked(apiFetch).mockImplementation(async (path: string, options?: RequestInit) => {
      if (path === '/admin/diagnostics') return makeDiagnostics()
      if (path === '/arr/activity') {
        arrFetches += 1
        return makeArrActivity()
      }
      if (path === '/arr/queue/radarr/42' && options?.method === 'DELETE') {
        return { status: 'ok' }
      }
      return {}
    })

    render(<AdminDiagnostics />)

    await waitFor(() => {
      expect(screen.getByText('Inception')).not.toBeNull()
    })
    expect(arrFetches).toBe(1)

    fireEvent.click(screen.getByRole('button', { name: 'Remove' }))

    const dialog = screen.getByRole('dialog', { name: 'Remove queue item?' })
    const removeFromClientBox = within(dialog).getByLabelText('Also remove from download client') as HTMLInputElement
    const blocklistBox = within(dialog).getByLabelText('Blocklist release to prevent re-download') as HTMLInputElement
    expect(removeFromClientBox.checked).toBe(true)
    expect(blocklistBox.checked).toBe(false)

    // Toggle both checkboxes before confirming
    fireEvent.click(removeFromClientBox)
    fireEvent.click(blocklistBox)
    expect(removeFromClientBox.checked).toBe(false)
    expect(blocklistBox.checked).toBe(true)

    fireEvent.click(within(dialog).getByRole('button', { name: 'Remove item' }))

    await waitFor(() => {
      expect(vi.mocked(apiFetch)).toHaveBeenCalledWith('/arr/queue/radarr/42', {
        method: 'DELETE',
        body: JSON.stringify({ remove_from_client: false, blocklist: true }),
      })
    })
    await waitFor(() => {
      expect(arrFetches).toBe(2)
    })
    await waitFor(() => {
      expect(screen.queryByRole('dialog', { name: 'Remove queue item?' })).toBeNull()
    })
  })

  it('keeps queue removal drawer open with inline error on failure and resets toggles when reopened', async () => {
    vi.mocked(apiFetch).mockImplementation(async (path: string, options?: RequestInit) => {
      if (path === '/admin/diagnostics') return makeDiagnostics()
      if (path === '/arr/activity') return makeArrActivity()
      if (path === '/arr/queue/radarr/42' && options?.method === 'DELETE') {
        throw new ApiError(500, 'Failed to remove queue item')
      }
      return {}
    })

    render(<AdminDiagnostics />)

    await waitFor(() => {
      expect(screen.getByText('Inception')).not.toBeNull()
    })

    fireEvent.click(screen.getByRole('button', { name: 'Remove' }))
    const dialog = screen.getByRole('dialog', { name: 'Remove queue item?' })
    const removeFromClientBox = within(dialog).getByLabelText('Also remove from download client') as HTMLInputElement
    const blocklistBox = within(dialog).getByLabelText('Blocklist release to prevent re-download') as HTMLInputElement
    fireEvent.click(removeFromClientBox)
    fireEvent.click(blocklistBox)

    fireEvent.click(within(dialog).getByRole('button', { name: 'Remove item' }))

    await waitFor(() => {
      expect(within(dialog).getByRole('alert').textContent).toBe('Failed to remove item from queue.')
    })
    expect(screen.getByRole('dialog', { name: 'Remove queue item?' })).not.toBeNull()

    // Cancel and reopen: toggles and inline error should reset
    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => {
      expect(screen.queryByRole('dialog', { name: 'Remove queue item?' })).toBeNull()
    })

    fireEvent.click(screen.getByRole('button', { name: 'Remove' }))
    const reopened = screen.getByRole('dialog', { name: 'Remove queue item?' })
    expect((within(reopened).getByLabelText('Also remove from download client') as HTMLInputElement).checked).toBe(true)
    expect((within(reopened).getByLabelText('Blocklist release to prevent re-download') as HTMLInputElement).checked).toBe(false)
    expect(within(reopened).queryByRole('alert')).toBeNull()
  })

  it('triggers runnable scheduler jobs, handles 409 conflict, and keeps covers_cleanup read-only', async () => {
    let diagFetches = 0
    vi.mocked(apiFetch).mockImplementation(async (path: string, options?: RequestInit) => {
      if (path === '/admin/diagnostics') {
        diagFetches += 1
        return makeDiagnostics({
          scheduler: [
            { job: 'covers_cleanup', last_run_at: new Date().toISOString(), duration_ms: 8, status: 'ok', summary: 'removed=1' },
            { job: 'maintenance', last_run_at: new Date().toISOString(), duration_ms: 15, status: 'ok', summary: 'purged=0' },
          ],
        })
      }
      if (path === '/arr/activity') return makeArrActivity()
      if (path === '/admin/scheduler/maintenance/run' && options?.method === 'POST') {
        return undefined
      }
      if (path === '/admin/scheduler/covers_fetch/run' && options?.method === 'POST') {
        throw new ApiError(409, 'Scheduler job is already running')
      }
      if (path === '/admin/scheduler/metadata_refresh/run' && options?.method === 'POST') {
        throw new ApiError(500, 'boom')
      }
      return {}
    })

    render(<AdminDiagnostics />)

    await waitFor(() => {
      expect(screen.getByText('covers_cleanup')).not.toBeNull()
    })
    expect(diagFetches).toBe(1)

    // covers_cleanup is not in the 5-job allowlist and must have no Run button
    const cleanupRow = screen.getByText('covers_cleanup').closest('div')!.parentElement!
    expect(within(cleanupRow).queryByRole('button', { name: 'Run' })).toBeNull()

    // Trigger maintenance -> 202 success + refresh
    const maintenanceRow = screen.getByText('maintenance').closest('div')!.parentElement!
    fireEvent.click(within(maintenanceRow).getByRole('button', { name: 'Run' }))
    await waitFor(() => {
      expect(vi.mocked(apiFetch)).toHaveBeenCalledWith('/admin/scheduler/maintenance/run', { method: 'POST' })
    })
    await waitFor(() => {
      expect(screen.getByRole('status').textContent).toBe('Triggered maintenance.')
      expect(diagFetches).toBe(2)
    })

    // Trigger covers_fetch -> 409 conflict alert
    const coversFetchRow = screen.getByText('covers_fetch').closest('div')!.parentElement!
    fireEvent.click(within(coversFetchRow).getByRole('button', { name: 'Run' }))
    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toBe('covers_fetch is already running.')
    })

    // Trigger metadata_refresh -> generic error alert
    const metadataRow = screen.getByText('metadata_refresh').closest('div')!.parentElement!
    fireEvent.click(within(metadataRow).getByRole('button', { name: 'Run' }))
    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toBe('Failed to trigger metadata_refresh.')
    })
  })

  it('shows pending state on a runnable job button while POST is in flight', async () => {
    let resolveRun!: () => void
    const runPromise = new Promise<undefined>(resolve => {
      resolveRun = () => resolve(undefined)
    })

    vi.mocked(apiFetch).mockImplementation(async (path: string, options?: RequestInit) => {
      if (path === '/admin/diagnostics') return makeDiagnostics()
      if (path === '/arr/activity') return makeArrActivity()
      if (path === '/admin/scheduler/maintenance/run' && options?.method === 'POST') {
        return runPromise
      }
      return {}
    })

    render(<AdminDiagnostics />)

    await waitFor(() => {
      expect(screen.getByText('maintenance')).not.toBeNull()
    })

    const maintenanceRow = screen.getByText('maintenance').closest('div')!.parentElement!
    fireEvent.click(within(maintenanceRow).getByRole('button', { name: 'Run' }))

    await waitFor(() => {
      const runningBtn = within(maintenanceRow).getByRole('button', { name: 'Running...' }) as HTMLButtonElement
      expect(runningBtn.disabled).toBe(true)
    })

    resolveRun()

    await waitFor(() => {
      const runBtn = within(maintenanceRow).getByRole('button', { name: 'Run' }) as HTMLButtonElement
      expect(runBtn.disabled).toBe(false)
    })
  })
})
