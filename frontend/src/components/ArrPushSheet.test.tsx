import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, waitFor, fireEvent, cleanup } from '@testing-library/preact'
import { ArrPushSheet } from './ArrPushSheet'
import { apiFetch } from '../api'
import { setLocale } from '../i18n'
import type { ArrTitleDetails, Title } from '../types'

vi.mock('../api', () => ({
  apiFetch: vi.fn(),
}))

const baseTitle: Title = {
  id: 42,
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
  tvdb_id: 12345,
  total_watch_minutes: 0,
  my_rating: null,
  status: 'dropped',
  series_status: 'ended',
  match_status: 'confirmed',
  original_title: 'Dropped Series',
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
  names: [{ id: 1, title_id: 42, name: 'Dropped Series', language: 'en', is_primary: true }],
  seasons: [],
}

describe('ArrPushSheet', () => {
  beforeEach(() => {
    setLocale('en')
    vi.resetAllMocks()
    vi.mocked(apiFetch).mockImplementation(async (path: string) => {
      if (path === '/admin/arr') {
        return {
          sonarr_std_root_folder: '/tv',
          sonarr_std_quality_profile: '1',
        }
      }
      if (path.includes('/rootfolder')) {
        return [{ id: 1, path: '/tv' }]
      }
      if (path.includes('/qualityprofile')) {
        return [{ id: 1, name: 'HD - 1080p' }]
      }
      if (path.includes('/arr/title/')) {
        return { exists: false }
      }
      return {}
    })
  })

  afterEach(() => {
    setLocale('en')
    cleanup()
  })

  it('renders "Send to Sonarr" when series was never deleted from Sonarr', async () => {
    render(<ArrPushSheet open={true} onClose={vi.fn()} title={baseTitle} />)

    await waitFor(() => {
      expect(screen.getByText('Send to Sonarr')).toBeTruthy()
    })
    expect(screen.queryByText(/previously deleted and excluded/i)).toBeNull()
  })

  it('renders notice and "Re-add to Sonarr" when series has sonarr_deleted_at', async () => {
    const deletedTitle: Title = {
      ...baseTitle,
      sonarr_deleted_at: '2026-09-25T10:00:00Z',
    }

    render(<ArrPushSheet open={true} onClose={vi.fn()} title={deletedTitle} />)

    await waitFor(() => {
      expect(screen.getByText('Re-add to Sonarr')).toBeTruthy()
    })
    expect(screen.getByText(/previously deleted and excluded from Sonarr/i)).toBeTruthy()
  })

  it('renders "Send to Radarr" for movies even if sonarr_deleted_at is set', async () => {
    const movieTitle: Title = {
      ...baseTitle,
      type: 'movie',
      tmdb_id: 999,
      sonarr_deleted_at: '2026-09-25T10:00:00Z',
    }

    render(<ArrPushSheet open={true} onClose={vi.fn()} title={movieTitle} />)

    await waitFor(() => {
      expect(screen.getByText('Send to Radarr')).toBeTruthy()
    })
    expect(screen.queryByText(/previously deleted and excluded/i)).toBeNull()
  })

  it('submits push request and invokes onSuccess when Re-add is clicked', async () => {
    const deletedTitle: Title = {
      ...baseTitle,
      sonarr_deleted_at: '2026-09-25T10:00:00Z',
    }
    const onSuccess = vi.fn()
    const onClose = vi.fn()

    vi.mocked(apiFetch).mockImplementation(async (path: string) => {
      if (path === '/admin/arr') return { sonarr_std_root_folder: '/tv', sonarr_std_quality_profile: '1' }
      if (path.includes('/rootfolder')) return [{ id: 1, path: '/tv' }]
      if (path.includes('/qualityprofile')) return [{ id: 1, name: 'HD - 1080p' }]
      if (path.includes('/arr/title/')) return { exists: false }
      if (path === '/arr/push/42') return { status: 'created', arr_id: 99 }
      return {}
    })

    render(<ArrPushSheet open={true} onClose={onClose} title={deletedTitle} onSuccess={onSuccess} />)

    await waitFor(() => {
      expect(screen.getByText('Re-add to Sonarr')).toBeTruthy()
    })

    fireEvent.click(screen.getByText('Re-add to Sonarr'))

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/arr/push/42', expect.objectContaining({
        method: 'POST',
      }))
      expect(onSuccess).toHaveBeenCalledWith(99)
      expect(onClose).toHaveBeenCalledOnce()
    })
  })

  it('triggers onUnlinked and shows stale entry notice when title was linked but no longer exists in Sonarr', async () => {
    const linkedTitle: Title = {
      ...baseTitle,
      sonarr_id: 99,
    }
    const onUnlinked = vi.fn()

    vi.mocked(apiFetch).mockImplementation(async (path: string) => {
      if (path === '/admin/arr') return { sonarr_std_root_folder: '/tv', sonarr_std_quality_profile: '1' }
      if (path.includes('/rootfolder')) return [{ id: 1, path: '/tv' }]
      if (path.includes('/qualityprofile')) return [{ id: 1, name: 'HD - 1080p' }]
      if (path === '/arr/title/42') return { exists: false }
      return {}
    })

    render(<ArrPushSheet open={true} onClose={vi.fn()} title={linkedTitle} onUnlinked={onUnlinked} />)

    await waitFor(() => {
      expect(onUnlinked).toHaveBeenCalledOnce()
      expect(screen.getByText(/was not found in Sonarr/i)).toBeTruthy()
      expect(screen.getByText('Send to Sonarr')).toBeTruthy()
    })
  })

  it('renders "Update in Sonarr" and does not call onUnlinked when entry exists in Sonarr', async () => {
    const linkedTitle: Title = {
      ...baseTitle,
      sonarr_id: 99,
    }
    const onUnlinked = vi.fn()

    vi.mocked(apiFetch).mockImplementation(async (path: string) => {
      if (path === '/admin/arr') return { sonarr_std_root_folder: '/tv', sonarr_std_quality_profile: '1' }
      if (path.includes('/rootfolder')) return [{ id: 1, path: '/tv' }]
      if (path.includes('/qualityprofile')) return [{ id: 1, name: 'HD - 1080p' }]
      if (path === '/arr/title/42') {
        return {
          exists: true,
          mon: true,
          root_folder: '/tv',
          quality_profile_id: 1,
        }
      }
      return {}
    })

    render(<ArrPushSheet open={true} onClose={vi.fn()} title={linkedTitle} onUnlinked={onUnlinked} />)

    await waitFor(() => {
      expect(screen.getByText('Update in Sonarr')).toBeTruthy()
    })
    expect(onUnlinked).not.toHaveBeenCalled()
    expect(screen.queryByText(/This entry no longer exists in Sonarr/i)).toBeNull()
    expect(screen.queryByRole('button', { name: /Delete from Radarr/i })).toBeNull()
  })

  describe('Radarr deletion flow', () => {
    const radarrMovie: Title = {
      ...baseTitle,
      id: 77,
      type: 'movie',
      tmdb_id: 550,
      tvdb_id: null,
      radarr_id: 321,
      downloaded_at: '2026-01-10T12:00:00Z',
      status: 'completed',
      my_rating: 9,
      original_title: 'Fight Club',
      names: [{ id: 1, title_id: 77, name: 'Fight Club', language: 'en', is_primary: true }],
    }

    const mockMovieApis = (exists: boolean, deleteImpl?: () => Promise<unknown>) => {
      vi.mocked(apiFetch).mockImplementation(async (path: string, init?: RequestInit) => {
        if (path === '/admin/arr') {
          return { radarr_std_root_folder: '/movies', radarr_std_quality_profile: '1' }
        }
        if (path.includes('/rootfolder')) {
          return [{ id: 1, path: '/movies' }]
        }
        if (path.includes('/qualityprofile')) {
          return [{ id: 1, name: 'HD - 1080p' }]
        }
        if (path === '/arr/title/77' && (!init || !init.method || init.method === 'GET')) {
          return exists
            ? {
                app: 'radarr',
                exists: true,
                arr_id: 321,
                monitored: true,
                quality_profile_id: 1,
                root_folder_path: '/movies',
                has_file: true,
              }
            : { app: 'radarr', exists: false }
        }
        if (path === '/arr/title/77' && init?.method === 'DELETE') {
          if (deleteImpl) return deleteImpl()
          return { status: 'ok' }
        }
        return {}
      })
    }

    it('shows "Delete from Radarr" for a Radarr-linked movie and completes deletion with default exclusion', async () => {
      mockMovieApis(true)
      const onDeleted = vi.fn()
      const onUnlinked = vi.fn()
      const onClose = vi.fn()

      render(
        <ArrPushSheet
          open={true}
          onClose={onClose}
          title={radarrMovie}
          onDeleted={onDeleted}
          onUnlinked={onUnlinked}
        />
      )

      const deleteBtn = await screen.findByRole('button', { name: /Delete from Radarr/i })
      expect(deleteBtn).toBeTruthy()
      fireEvent.click(deleteBtn)

      // Confirmation view opens in the same sheet with disk/NAS warning and exclusion checked by default
      expect(screen.getByText(/permanently delete its folder and video files from disk \/ NAS/i)).toBeTruthy()
      const exclusionCheckbox = screen.getByRole('checkbox') as HTMLInputElement
      expect(exclusionCheckbox.checked).toBe(true)

      const confirmBtn = screen.getByRole('button', { name: /Confirm permanent deletion/i })
      fireEvent.click(confirmBtn)

      await waitFor(() => {
        expect(apiFetch).toHaveBeenCalledWith(
          '/arr/title/77',
          expect.objectContaining({
            method: 'DELETE',
            body: JSON.stringify({ delete_files: true, add_import_exclusion: true }),
          })
        )
        expect(onDeleted).toHaveBeenCalledOnce()
        expect(onUnlinked).not.toHaveBeenCalled()
        expect(onClose).toHaveBeenCalledOnce()
      })
    })

    it('sends add_import_exclusion: false when unchecked and falls back to onUnlinked when onDeleted is omitted', async () => {
      mockMovieApis(true)
      const onUnlinked = vi.fn()
      const onClose = vi.fn()

      render(
        <ArrPushSheet
          open={true}
          onClose={onClose}
          title={radarrMovie}
          onUnlinked={onUnlinked}
        />
      )

      const deleteBtn = await screen.findByRole('button', { name: /Delete from Radarr/i })
      fireEvent.click(deleteBtn)

      const exclusionCheckbox = screen.getByRole('checkbox') as HTMLInputElement
      fireEvent.click(exclusionCheckbox)
      expect(exclusionCheckbox.checked).toBe(false)

      fireEvent.click(screen.getByRole('button', { name: /Confirm permanent deletion/i }))

      await waitFor(() => {
        expect(apiFetch).toHaveBeenCalledWith(
          '/arr/title/77',
          expect.objectContaining({
            method: 'DELETE',
            body: JSON.stringify({ delete_files: true, add_import_exclusion: false }),
          })
        )
        expect(onUnlinked).toHaveBeenCalledOnce()
        expect(onClose).toHaveBeenCalledOnce()
      })
    })

    it('does not show "Delete from Radarr" when movie does not exist in Radarr or arrDetails fails', async () => {
      mockMovieApis(false)
      render(<ArrPushSheet open={true} onClose={vi.fn()} title={radarrMovie} />)

      await waitFor(() => {
        expect(screen.getByText('Send to Radarr')).toBeTruthy()
      })
      expect(screen.queryByRole('button', { name: /Delete from Radarr/i })).toBeNull()

      cleanup()
      vi.mocked(apiFetch).mockImplementation(async (path: string) => {
        if (path === '/admin/arr') return {}
        if (path.includes('/rootfolder')) return [{ id: 1, path: '/movies' }]
        if (path.includes('/qualityprofile')) return [{ id: 1, name: 'HD' }]
        if (path === '/arr/title/77') throw new Error('Network failure')
        return {}
      })

      render(<ArrPushSheet open={true} onClose={vi.fn()} title={radarrMovie} />)
      await waitFor(() => {
        expect(screen.getByText('Send to Radarr')).toBeTruthy()
      })
      expect(screen.queryByRole('button', { name: /Delete from Radarr/i })).toBeNull()
    })

    it('returns to Radarr options view on Cancel without deleting', async () => {
      mockMovieApis(true)
      const onDeleted = vi.fn()
      const onClose = vi.fn()

      render(<ArrPushSheet open={true} onClose={onClose} title={radarrMovie} onDeleted={onDeleted} />)

      const deleteBtn = await screen.findByRole('button', { name: /Delete from Radarr/i })
      fireEvent.click(deleteBtn)

      expect(screen.getByRole('button', { name: /Confirm permanent deletion/i })).toBeTruthy()
      fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))

      await waitFor(() => {
        expect(screen.getByText('Update in Radarr')).toBeTruthy()
      })
      expect(screen.queryByRole('button', { name: /Confirm permanent deletion/i })).toBeNull()
      expect(onDeleted).not.toHaveBeenCalled()
      expect(onClose).not.toHaveBeenCalled()
      expect(vi.mocked(apiFetch).mock.calls.some(([, opts]) => opts?.method === 'DELETE')).toBe(false)
    })

    it('disables confirm and cancel buttons while delete is in flight and surfaces errorBanner on failure', async () => {
      let rejectDelete!: (err: Error) => void
      const deletePromise = new Promise((_, reject) => {
        rejectDelete = reject
      })
      mockMovieApis(true, () => deletePromise)

      const onDeleted = vi.fn()
      const onClose = vi.fn()

      render(<ArrPushSheet open={true} onClose={onClose} title={radarrMovie} onDeleted={onDeleted} />)

      const deleteBtn = await screen.findByRole('button', { name: /Delete from Radarr/i })
      fireEvent.click(deleteBtn)

      const confirmBtn = screen.getByRole('button', { name: /Confirm permanent deletion/i }) as HTMLButtonElement
      const cancelBtn = screen.getByRole('button', { name: 'Cancel' }) as HTMLButtonElement
      fireEvent.click(confirmBtn)

      await waitFor(() => {
        expect(screen.getByRole('button', { name: /Deleting/i })).toBeTruthy()
      })
      expect((screen.getByRole('button', { name: /Deleting/i }) as HTMLButtonElement).disabled).toBe(true)
      expect(cancelBtn.disabled).toBe(true)

      rejectDelete(new Error('Radarr offline'))

      await waitFor(() => {
        const alert = screen.getByRole('alert')
        expect(alert.textContent).toContain('Radarr offline')
        expect(alert.className).toContain('errorBanner')
      })
      expect(onDeleted).not.toHaveBeenCalled()
      expect(onClose).not.toHaveBeenCalled()
      expect((screen.getByRole('button', { name: /Confirm permanent deletion/i }) as HTMLButtonElement).disabled).toBe(false)

      // Returning via Cancel clears errorBanner
      fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
      await waitFor(() => {
        expect(screen.queryByRole('alert')).toBeNull()
        expect(screen.getByText('Update in Radarr')).toBeTruthy()
      })
    })
  })

  describe('Sonarr parity controls and deletion flow', () => {
    const sonarrSeries: Title = {
      ...baseTitle,
      id: 88,
      type: 'series',
      tvdb_id: 81189,
      sonarr_id: 45,
      downloaded_at: '2026-02-01T10:00:00Z',
      status: 'watching',
      series_status: 'returning',
      my_rating: 9,
      original_title: 'Breaking Bad',
      names: [{ id: 1, title_id: 88, name: 'Breaking Bad', language: 'en', is_primary: true }],
    }

    const baseSonarrDetails: ArrTitleDetails = {
      app: 'sonarr',
      exists: true,
      arr_id: 45,
      title_slug: 'breaking-bad',
      web_url: 'http://localhost:8989/series/breaking-bad',
      status: 'continuing',
      monitored: true,
      quality_profile_id: 1,
      root_folder_path: '/tv',
      has_file: true,
      size_on_disk: Math.round(15.5 * 1024 ** 3),
      episode_file_count: 13,
      total_episode_count: 24,
      seasons: [
        { season_number: 2, monitored: false, episode_file_count: 3, total_episode_count: 12, size_on_disk: 4 * 1024 ** 3 },
        { season_number: 0, monitored: false, episode_file_count: 0, total_episode_count: 2, size_on_disk: 0 },
        { season_number: 1, monitored: true, episode_file_count: 10, total_episode_count: 10, size_on_disk: Math.round(11.5 * 1024 ** 3) },
      ],
    }

    const mockSeriesApis = (opts?: {
      details?: ArrTitleDetails
      onSeasonPut?: (seasonNumber: number, body: unknown) => Promise<ArrTitleDetails>
      onSearchPost?: () => Promise<unknown>
      onDelete?: (body: unknown) => Promise<unknown>
    }) => {
      vi.mocked(apiFetch).mockImplementation(async (path: string, init?: RequestInit) => {
        if (path === '/admin/arr') {
          return { sonarr_std_root_folder: '/tv', sonarr_std_quality_profile: '1' }
        }
        if (path.includes('/rootfolder')) {
          return [{ id: 1, path: '/tv' }]
        }
        if (path.includes('/qualityprofile')) {
          return [{ id: 1, name: 'HD - 1080p' }]
        }
        if (path === '/arr/title/88' && (!init || !init.method || init.method === 'GET')) {
          return opts?.details ?? baseSonarrDetails
        }
        if (path.startsWith('/arr/title/88/seasons/') && init?.method === 'PUT') {
          const sn = parseInt(path.split('/').pop() || '0', 10)
          const parsedBody = init.body ? JSON.parse(String(init.body)) : {}
          if (opts?.onSeasonPut) return opts.onSeasonPut(sn, parsedBody)
          return baseSonarrDetails
        }
        if (path === '/arr/title/88/search' && init?.method === 'POST') {
          if (opts?.onSearchPost) return opts.onSearchPost()
          return { status: 'ok' }
        }
        if (path === '/arr/title/88' && init?.method === 'DELETE') {
          const parsedBody = init.body ? JSON.parse(String(init.body)) : {}
          if (opts?.onDelete) return opts.onDelete(parsedBody)
          return { status: 'ok' }
        }
        return {}
      })
    }

    it('renders sorted per-season monitoring chips, Search now, and Delete from Sonarr for linked series', async () => {
      mockSeriesApis()
      render(<ArrPushSheet open={true} onClose={vi.fn()} title={sonarrSeries} />)

      const specialsBtn = await screen.findByRole('button', { name: /Specials/i })
      const s1Btn = screen.getByRole('button', { name: /S1/i })
      const s2Btn = screen.getByRole('button', { name: /S2/i })

      // Sorted ascending: Specials (0), S1 (1), S2 (2)
      const chips = [specialsBtn, s1Btn, s2Btn]
      expect(chips[0].compareDocumentPosition(chips[1]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
      expect(chips[1].compareDocumentPosition(chips[2]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()

      expect(specialsBtn.getAttribute('aria-pressed')).toBe('false')
      expect(s1Btn.getAttribute('aria-pressed')).toBe('true')
      expect(s2Btn.getAttribute('aria-pressed')).toBe('false')

      expect(screen.getByText('0/2')).toBeTruthy()
      expect(screen.getByText('10/10')).toBeTruthy()
      expect(screen.getByText('3/12')).toBeTruthy()
      expect(screen.getByText('13/24')).toBeTruthy()

      expect(screen.getByRole('button', { name: 'Search now' })).toBeTruthy()
      expect(screen.getByRole('button', { name: 'Delete from Sonarr' })).toBeTruthy()
      expect(screen.queryByRole('button', { name: /Delete from Radarr/i })).toBeNull()
    })

    it('does not render season chips or Search now for Radarr movies or unlinked series', async () => {
      vi.mocked(apiFetch).mockImplementation(async (path: string) => {
        if (path === '/admin/arr') return { radarr_std_root_folder: '/movies', radarr_std_quality_profile: '1' }
        if (path.includes('/rootfolder')) return [{ id: 1, path: '/movies' }]
        if (path.includes('/qualityprofile')) return [{ id: 1, name: 'HD' }]
        if (path === '/arr/title/77') {
          return {
            app: 'radarr',
            exists: true,
            arr_id: 321,
            monitored: true,
            quality_profile_id: 1,
            root_folder_path: '/movies',
            has_file: true,
          }
        }
        return {}
      })

      const movie: Title = { ...sonarrSeries, id: 77, type: 'movie', tmdb_id: 550, tvdb_id: null, radarr_id: 321, sonarr_id: null }
      render(<ArrPushSheet open={true} onClose={vi.fn()} title={movie} />)

      await screen.findByRole('button', { name: 'Delete from Radarr' })
      expect(screen.queryByRole('button', { name: 'Search now' })).toBeNull()
      expect(screen.queryByText('Seasons')).toBeNull()

      cleanup()
      mockSeriesApis({ details: { app: 'sonarr', exists: false, monitored: false, quality_profile_id: 0, root_folder_path: '', has_file: false } })
      render(<ArrPushSheet open={true} onClose={vi.fn()} title={{ ...sonarrSeries, sonarr_id: null }} />)

      await screen.findByText('Send to Sonarr')
      expect(screen.queryByRole('button', { name: 'Search now' })).toBeNull()
      expect(screen.queryByRole('button', { name: 'Delete from Sonarr' })).toBeNull()
      expect(screen.queryByText('Seasons')).toBeNull()
    })

    it('toggles season monitoring via PUT, disables season actions in flight, and updates from Sonarr response', async () => {
      let resolvePut!: (details: ArrTitleDetails) => void
      const putPromise = new Promise<ArrTitleDetails>((resolve) => {
        resolvePut = resolve
      })

      mockSeriesApis({
        onSeasonPut: () => putPromise,
      })

      render(<ArrPushSheet open={true} onClose={vi.fn()} title={sonarrSeries} />)

      const s2Btn = (await screen.findByRole('button', { name: /S2/i })) as HTMLButtonElement
      const s1Btn = screen.getByRole('button', { name: /S1/i }) as HTMLButtonElement
      fireEvent.click(s2Btn)

      await waitFor(() => {
        expect(s2Btn.disabled).toBe(true)
        expect(s1Btn.disabled).toBe(true)
      })

      expect(apiFetch).toHaveBeenCalledWith(
        '/arr/title/88/seasons/2',
        expect.objectContaining({
          method: 'PUT',
          body: JSON.stringify({ monitored: true }),
        })
      )

      resolvePut({
        ...baseSonarrDetails,
        seasons: [
          { season_number: 0, monitored: false, episode_file_count: 0, total_episode_count: 2, size_on_disk: 0 },
          { season_number: 1, monitored: true, episode_file_count: 10, total_episode_count: 10, size_on_disk: Math.round(11.5 * 1024 ** 3) },
          { season_number: 2, monitored: true, episode_file_count: 3, total_episode_count: 12, size_on_disk: 4 * 1024 ** 3 },
        ],
      })

      await waitFor(() => {
        expect((screen.getByRole('button', { name: /S2/i }) as HTMLButtonElement).disabled).toBe(false)
        expect(screen.getByRole('button', { name: /S2/i }).getAttribute('aria-pressed')).toBe('true')
      })
    })

    it('surfaces errorBanner and preserves previous season monitoring state when toggle fails', async () => {
      mockSeriesApis({
        onSeasonPut: () => Promise.reject(new Error('Sonarr season update failed')),
      })

      render(<ArrPushSheet open={true} onClose={vi.fn()} title={sonarrSeries} />)

      const s2Btn = await screen.findByRole('button', { name: /S2/i })
      expect(s2Btn.getAttribute('aria-pressed')).toBe('false')
      fireEvent.click(s2Btn)

      await waitFor(() => {
        const alert = screen.getByRole('alert')
        expect(alert.textContent).toContain('Sonarr season update failed')
        expect(alert.className).toContain('errorBanner')
      })

      expect(screen.getByRole('button', { name: /S2/i }).getAttribute('aria-pressed')).toBe('false')
    })

    it('triggers Search now with in-flight disabled state and inline success feedback without closing', async () => {
      let resolveSearch!: (v: unknown) => void
      const searchPromise = new Promise((resolve) => {
        resolveSearch = resolve
      })

      const onClose = vi.fn()
      mockSeriesApis({
        onSearchPost: () => searchPromise,
      })

      render(<ArrPushSheet open={true} onClose={onClose} title={sonarrSeries} />)

      const searchBtn = (await screen.findByRole('button', { name: 'Search now' })) as HTMLButtonElement
      fireEvent.click(searchBtn)

      await waitFor(() => {
        const busyBtn = screen.getByRole('button', { name: 'Searching...' }) as HTMLButtonElement
        expect(busyBtn.disabled).toBe(true)
      })

      expect(apiFetch).toHaveBeenCalledWith(
        '/arr/title/88/search',
        expect.objectContaining({ method: 'POST' })
      )

      resolveSearch({ status: 'ok' })

      await waitFor(() => {
        const statusBanner = screen.getByRole('status')
        expect(statusBanner.textContent).toContain('Search triggered in Sonarr')
        expect(statusBanner.className).toContain('successBanner')
      })
      expect(onClose).not.toHaveBeenCalled()
    })

    it('surfaces errorBanner on Search now failure without closing or showing success feedback', async () => {
      const onClose = vi.fn()
      mockSeriesApis({
        onSearchPost: () => Promise.reject(new Error('Sonarr search offline')),
      })

      render(<ArrPushSheet open={true} onClose={onClose} title={sonarrSeries} />)

      const searchBtn = await screen.findByRole('button', { name: 'Search now' })
      fireEvent.click(searchBtn)

      await waitFor(() => {
        const alert = screen.getByRole('alert')
        expect(alert.textContent).toContain('Sonarr search offline')
        expect(alert.className).toContain('errorBanner')
      })
      expect(screen.queryByRole('status')).toBeNull()
      expect(onClose).not.toHaveBeenCalled()
    })

    it('displays rich Sonarr confirmation metrics and completes deletion with addImportExclusion', async () => {
      mockSeriesApis()
      const onDeleted = vi.fn()
      const onUnlinked = vi.fn()
      const onClose = vi.fn()

      render(
        <ArrPushSheet
          open={true}
          onClose={onClose}
          title={sonarrSeries}
          onDeleted={onDeleted}
          onUnlinked={onUnlinked}
        />
      )

      const deleteBtn = await screen.findByRole('button', { name: 'Delete from Sonarr' })
      fireEvent.click(deleteBtn)

      expect(screen.getByText('Delete "Breaking Bad" from Sonarr?')).toBeTruthy()
      expect(screen.getByText(/permanently delete its folder and episode files from disk \/ NAS/i)).toBeTruthy()
      expect(screen.getByText(/watch history and status will be preserved/i)).toBeTruthy()
      expect(screen.getByText('Sonarr status')).toBeTruthy()
      expect(screen.getByText('Continuing')).toBeTruthy()
      expect(screen.getByText('Downloaded episodes')).toBeTruthy()
      expect(screen.getByText('13 / 24')).toBeTruthy()
      expect(screen.getByText('Size on disk')).toBeTruthy()
      expect(screen.getByText('15.5 GB')).toBeTruthy()

      const exclusionCheckbox = screen.getByRole('checkbox') as HTMLInputElement
      expect(exclusionCheckbox.checked).toBe(true)

      fireEvent.click(screen.getByRole('button', { name: 'Confirm permanent deletion' }))

      await waitFor(() => {
        expect(apiFetch).toHaveBeenCalledWith(
          '/arr/title/88',
          expect.objectContaining({
            method: 'DELETE',
            body: JSON.stringify({ delete_files: true, add_import_exclusion: true }),
          })
        )
        expect(onDeleted).toHaveBeenCalledWith({ addImportExclusion: true })
        expect(onUnlinked).not.toHaveBeenCalled()
        expect(onClose).toHaveBeenCalledOnce()
      })
    })

    it('passes addImportExclusion: false when unchecked and falls back to onUnlinked if onDeleted is omitted', async () => {
      mockSeriesApis()
      const onUnlinked = vi.fn()
      const onClose = vi.fn()

      render(
        <ArrPushSheet
          open={true}
          onClose={onClose}
          title={sonarrSeries}
          onUnlinked={onUnlinked}
        />
      )

      fireEvent.click(await screen.findByRole('button', { name: 'Delete from Sonarr' }))

      const exclusionCheckbox = screen.getByRole('checkbox') as HTMLInputElement
      fireEvent.click(exclusionCheckbox)
      expect(exclusionCheckbox.checked).toBe(false)

      fireEvent.click(screen.getByRole('button', { name: 'Confirm permanent deletion' }))

      await waitFor(() => {
        expect(apiFetch).toHaveBeenCalledWith(
          '/arr/title/88',
          expect.objectContaining({
            method: 'DELETE',
            body: JSON.stringify({ delete_files: true, add_import_exclusion: false }),
          })
        )
        expect(onUnlinked).toHaveBeenCalledOnce()
        expect(onClose).toHaveBeenCalledOnce()
      })
    })

    it('surfaces errorBanner and keeps state intact when Sonarr deletion fails', async () => {
      let rejectDelete!: (err: Error) => void
      const deletePromise = new Promise((_, reject) => {
        rejectDelete = reject
      })
      mockSeriesApis({ onDelete: () => deletePromise })

      const onDeleted = vi.fn()
      const onClose = vi.fn()

      render(<ArrPushSheet open={true} onClose={onClose} title={sonarrSeries} onDeleted={onDeleted} />)

      fireEvent.click(await screen.findByRole('button', { name: 'Delete from Sonarr' }))
      const cancelBtn = screen.getByRole('button', { name: 'Cancel' }) as HTMLButtonElement
      fireEvent.click(screen.getByRole('button', { name: 'Confirm permanent deletion' }))

      await waitFor(() => {
        const deletingBtn = screen.getByRole('button', { name: 'Deleting...' }) as HTMLButtonElement
        expect(deletingBtn.disabled).toBe(true)
        expect(cancelBtn.disabled).toBe(true)
      })

      rejectDelete(new Error('Sonarr unavailable'))

      await waitFor(() => {
        const alert = screen.getByRole('alert')
        expect(alert.textContent).toContain('Sonarr unavailable')
        expect(alert.className).toContain('errorBanner')
      })
      expect(onDeleted).not.toHaveBeenCalled()
      expect(onClose).not.toHaveBeenCalled()
    })

    it.each([
      ['ended', 'Ended'],
      ['upcoming', 'Upcoming'],
      ['deleted', 'Deleted'],
      ['customStatus', 'customStatus'],
      [undefined, 'Unknown'],
    ])('renders Sonarr status "%s" as "%s" in confirmation view', async (rawStatus, expectedLabel) => {
      mockSeriesApis({
        details: {
          ...baseSonarrDetails,
          status: rawStatus,
          episode_file_count: undefined,
          total_episode_count: undefined,
          size_on_disk: undefined,
          seasons: [],
        },
      })

      render(<ArrPushSheet open={true} onClose={vi.fn()} title={sonarrSeries} />)

      fireEvent.click(await screen.findByRole('button', { name: 'Delete from Sonarr' }))
      expect(screen.getByText(expectedLabel)).toBeTruthy()
      expect(screen.getByText('0 / 0')).toBeTruthy()
      expect(screen.getByText('0 B')).toBeTruthy()
    })

    it('renders French translations and Go byte formatting when locale is fr', async () => {
      setLocale('fr')
      mockSeriesApis()

      render(<ArrPushSheet open={true} onClose={vi.fn()} title={sonarrSeries} />)

      expect(await screen.findByRole('button', { name: /Spéciaux/i })).toBeTruthy() // i18n-ignore
      expect(screen.getByRole('button', { name: 'Rechercher maintenant' })).toBeTruthy() // i18n-ignore
      const deleteBtn = screen.getByRole('button', { name: 'Supprimer de Sonarr' }) // i18n-ignore
      fireEvent.click(deleteBtn)

      expect(screen.getByText('Statut Sonarr')).toBeTruthy()
      expect(screen.getByText('En cours')).toBeTruthy()
      expect(screen.getByText('Épisodes téléchargés')).toBeTruthy() // i18n-ignore
      expect(screen.getByText('13 / 24')).toBeTruthy()
      expect(screen.getByText('Taille sur disque')).toBeTruthy()
      expect(screen.getByText('15.5 Go')).toBeTruthy()
    })
  })
})
