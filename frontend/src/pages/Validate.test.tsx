import { render, screen, waitFor, cleanup } from '@testing-library/preact'
import { vi, describe, it, expect, beforeEach, afterEach } from 'vitest'
import { Validate } from './Validate'
import { apiFetch } from '../api'
import { setLocale } from '../i18n'

vi.mock('../api', () => ({
  apiFetch: vi.fn(),
}))

vi.mock('preact-router', () => ({
  route: vi.fn(),
}))

const mockSearchStoreState = {
  query: '',
  setQuery: vi.fn(),
  setSearchOnTMDB: vi.fn(),
}

vi.mock('../store', () => ({
  useSearchStore: Object.assign(
    (selector: (s: typeof mockSearchStoreState) => unknown) => selector(mockSearchStoreState),
    {
      getState: () => mockSearchStoreState,
    }
  ),
}))

describe('Validate page', () => {
  beforeEach(() => {
    setLocale('en')
    vi.clearAllMocks()
  })

  afterEach(() => {
    cleanup()
    window.history.replaceState({}, '', '/')
  })

  it('does not crash when URL resolve returns null names', async () => {
    const tvdbUrl = 'https://www.thetvdb.com/series/saint-seiya-soul-of-gold'
    window.history.replaceState({}, '', `/admin/validate?q=${encodeURIComponent(tvdbUrl)}`)

    vi.mocked(apiFetch).mockResolvedValueOnce({
      type: 'series',
      is_anime: false,
      match_status: 'unconfirmed',
      match_source: 'none',
      tvdb_id: 292587,
      names: null,
      release_date: '',
      cover_file: '',
    })

    render(<Validate />)

    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Add to library' })).toBeTruthy()
    })
  })
})
