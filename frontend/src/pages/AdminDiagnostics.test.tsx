import { render, screen, waitFor, cleanup } from '@testing-library/preact'
import { vi, describe, it, expect, beforeEach, afterEach } from 'vitest'
import { AdminDiagnostics } from './AdminDiagnostics'
import { apiFetch } from '../api'

vi.mock('../api', () => ({
  apiFetch: vi.fn(),
}))

vi.mock('preact-router', () => ({
  route: vi.fn(),
}))

describe('AdminDiagnostics Page', () => {
  beforeEach(() => {
    vi.resetAllMocks()
  })

  afterEach(() => {
    cleanup()
  })

  it('renders system diagnostics and live arr queue', async () => {
    vi.mocked(apiFetch).mockImplementation(async (path: string) => {
      if (path === '/admin/diagnostics') {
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
        }
      }
      if (path === '/arr/activity') {
        return {
          radarr: { configured: true, reachable: true, health: [] },
          sonarr: { configured: true, reachable: false, error: 'timeout', health: [{ source: 'Indexer', type: 'warning', message: 'Indexer slow' }] },
          queue: [
            {
              app: 'radarr',
              id: 1,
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
          fetched_at: new Date().toISOString(),
        }
      }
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
  })

  it('handles null array fields in API payloads without crashing', async () => {
    vi.mocked(apiFetch).mockImplementation(async (path: string) => {
      if (path === '/admin/diagnostics') {
        return {
          database: { db_size_bytes: 0, wal_size_bytes: 0, page_count: 0, freelist_count: 0, page_size: 4096 },
          covers: { count: 0, total_bytes: 0 },
          backups: { count: 0, total_bytes: 0, files: null },
          cache: { entries: 0, max_entries: 256, hits: 0, misses: 0, evictions: 0, invalidations: 0, hit_rate: 0 },
          scheduler: null,
          client_errors: null,
          generated_at: new Date().toISOString(),
        }
      }
      if (path === '/arr/activity') {
        return {
          radarr: { configured: false, reachable: false, health: null },
          sonarr: { configured: false, reachable: false, health: null },
          queue: null,
          fetched_at: new Date().toISOString(),
        }
      }
      return {}
    })

    render(<AdminDiagnostics />)

    await waitFor(() => {
      expect(screen.getByText('No active downloads in Radarr or Sonarr.')).not.toBeNull()
    })
    expect(screen.getByText('No scheduled jobs have run since server start yet.')).not.toBeNull()
    expect(screen.getByText('No automated backups found.')).not.toBeNull()
    expect(screen.getByText('No browser errors recorded.')).not.toBeNull()
  })
})
