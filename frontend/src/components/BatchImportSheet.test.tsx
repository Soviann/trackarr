import { render, screen, fireEvent, waitFor, cleanup } from '@testing-library/preact'
import { vi, describe, it, expect, beforeEach, afterEach } from 'vitest'
import { route } from 'preact-router'
import {
  BatchImportSheet,
  BATCH_IMPORT_LIMIT,
  parseBatchLines,
} from './BatchImportSheet'
import { apiFetch } from '../api'
import { setLocale } from '../i18n'
import type { BatchCreateResult } from '../types'

vi.mock('../api', () => ({
  apiFetch: vi.fn(),
}))

vi.mock('preact-router', () => ({
  route: vi.fn(),
}))

const mockInvalidate = vi.fn().mockResolvedValue(undefined)
const mockTitleStoreState = {
  invalidate: mockInvalidate,
}

vi.mock('../store', () => ({
  useTitleStore: Object.assign(
    (selector: (s: typeof mockTitleStoreState) => unknown) => selector(mockTitleStoreState),
    {
      getState: () => mockTitleStoreState,
    }
  ),
}))

describe('parseBatchLines', () => {
  it('parses mixed URLs, Title (YYYY), plain titles, bare media URLs, and ignores blank lines', () => {
    const input = [
      '',
      '  https://www.imdb.com/title/tt0133093/  ',
      '   ',
      'https://www.themoviedb.org/movie/603-the-matrix',
      'https://www.themoviedb.org/tv/1396-breaking-bad',
      'https://anilist.co/anime/154587/Sousou-no-Frieren/',
      'https://thetvdb.com/series/breaking-bad',
      'imdb.com/title/tt0903747',
      'www.themoviedb.org/movie/550',
      'Dune (2021)',
      '1917 (2019)',
      'Inception',
      'http://127.0.0.1:8080/internal',
      'Old Film (1799)',
      'Future Film (2101)',
      '(2021)',
      'My imdb.com Documentary',
      '\t',
    ].join('\n')

    const { lines, items } = parseBatchLines(input, 'watching')
    expect(lines).toHaveLength(15)
    expect(items).toEqual([
      { title: '', url: 'https://www.imdb.com/title/tt0133093/', status: 'watching' },
      { title: '', url: 'https://www.themoviedb.org/movie/603-the-matrix', status: 'watching' },
      { title: '', url: 'https://www.themoviedb.org/tv/1396-breaking-bad', status: 'watching' },
      { title: '', url: 'https://anilist.co/anime/154587/Sousou-no-Frieren/', status: 'watching' },
      { title: '', url: 'https://thetvdb.com/series/breaking-bad', status: 'watching' },
      { title: '', url: 'imdb.com/title/tt0903747', status: 'watching' },
      { title: '', url: 'www.themoviedb.org/movie/550', status: 'watching' },
      { title: 'Dune', year: 2021, status: 'watching' },
      { title: '1917', year: 2019, status: 'watching' },
      { title: 'Inception', status: 'watching' },
      { title: '', url: 'http://127.0.0.1:8080/internal', status: 'watching' },
      { title: 'Old Film (1799)', status: 'watching' },
      { title: 'Future Film (2101)', status: 'watching' },
      { title: '(2021)', status: 'watching' },
      { title: 'My imdb.com Documentary', status: 'watching' },
    ])
  })
})

describe('BatchImportSheet', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    setLocale('en')
    mockInvalidate.mockResolvedValue(undefined)
  })

  afterEach(() => {
    cleanup()
    setLocale('en')
  })

  it('submits mixed lines with selected default status and renders clickable summary', async () => {
    const mockResult: BatchCreateResult = {
      total: 6,
      created: 2,
      existing: 1,
      failed: 3,
      items: [
        { index: 0, title_id: 101, title: 'The Matrix', status: 'created' },
        { index: 1, title_id: 102, title: 'Fight Club', status: 'created' },
        { index: 2, title_id: 205, title: 'Breaking Bad', status: 'existing' },
        { index: 3, title: '', status: 'error', error: 'url points to a private or disallowed address' },
        { index: 4, title: 'Frieren', status: 'error', error: 'lookup failed' },
        { index: 5, title: 'Dune', status: 'error', error: 'duplicate conflict' },
      ],
    }
    vi.mocked(apiFetch).mockResolvedValueOnce(mockResult)

    const onClose = vi.fn()
    render(<BatchImportSheet open={true} onClose={onClose} />)

    const textarea = screen.getByLabelText('Titles or URLs') as HTMLTextAreaElement
    const statusSelect = screen.getByLabelText('Default status') as HTMLSelectElement
    const submitBtn = screen.getByRole('button', { name: 'Add batch' }) as HTMLButtonElement

    expect(statusSelect.value).toBe('plan_to_watch')
    expect(submitBtn.disabled).toBe(true)
    expect(screen.getByText('0 / 100')).not.toBeNull()

    fireEvent.change(statusSelect, { target: { value: 'completed' } })
    fireEvent.input(textarea, {
      target: {
        value: [
          'https://www.imdb.com/title/tt0133093/',
          'https://www.themoviedb.org/movie/550',
          'https://www.themoviedb.org/tv/1396',
          'http://localhost:8080/secret',
          'https://anilist.co/anime/154587',
          'Dune (2021)',
          '   ',
        ].join('\n'),
      },
    })

    expect(screen.getByText('6 / 100')).not.toBeNull()
    expect(submitBtn.disabled).toBe(false)

    fireEvent.click(submitBtn)

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/titles/batch', {
        method: 'POST',
        body: JSON.stringify({
          items: [
            { title: '', url: 'https://www.imdb.com/title/tt0133093/', status: 'completed' },
            { title: '', url: 'https://www.themoviedb.org/movie/550', status: 'completed' },
            { title: '', url: 'https://www.themoviedb.org/tv/1396', status: 'completed' },
            { title: '', url: 'http://localhost:8080/secret', status: 'completed' },
            { title: '', url: 'https://anilist.co/anime/154587', status: 'completed' },
            { title: 'Dune', year: 2021, status: 'completed' },
          ],
        }),
      })
    })

    expect(mockInvalidate).toHaveBeenCalledTimes(1)

    // Summary counters rendered
    expect(screen.getByText('6')).not.toBeNull()
    expect(screen.getByText('2')).not.toBeNull()
    expect(screen.getByText('1')).not.toBeNull()
    expect(screen.getByText('3')).not.toBeNull()

    // Clickable links for created/existing items
    const matrixLink = screen.getByRole('link', { name: 'The Matrix' })
    expect(matrixLink.getAttribute('href')).toBe('/title/101')
    expect(screen.getByRole('link', { name: 'Fight Club' }).getAttribute('href')).toBe('/title/102')
    expect(screen.getByRole('link', { name: 'Breaking Bad' }).getAttribute('href')).toBe('/title/205')

    // Error item without title falls back to raw input and never renders raw URL as href
    const ssrfText = screen.getByText('http://localhost:8080/secret')
    expect(ssrfText.tagName.toLowerCase()).toBe('span')
    expect(screen.getByText('url points to a private or disallowed address')).not.toBeNull()
    expect(screen.getByText('lookup failed')).not.toBeNull()

    // Ctrl-click keeps sheet open and lets browser open a new tab
    fireEvent.click(matrixLink, { ctrlKey: true })
    expect(route).not.toHaveBeenCalled()
    expect(onClose).not.toHaveBeenCalled()

    // Primary click navigates before closing
    fireEvent.click(matrixLink)
    expect(route).toHaveBeenCalledWith('/title/101')
    expect(onClose).toHaveBeenCalledTimes(1)
  })

  it('does not invalidate store when created is 0', async () => {
    const mockResult: BatchCreateResult = {
      total: 1,
      created: 0,
      existing: 1,
      failed: 0,
      items: [{ index: 0, title_id: 42, title: 'Inception', status: 'existing' }],
    }
    vi.mocked(apiFetch).mockResolvedValueOnce(mockResult)

    render(<BatchImportSheet open={true} onClose={vi.fn()} />)

    fireEvent.input(screen.getByLabelText('Titles or URLs'), {
      target: { value: 'Inception' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Add batch' }))

    await waitFor(() => {
      expect(screen.getByRole('link', { name: 'Inception' }).getAttribute('href')).toBe('/title/42')
    })

    expect(mockInvalidate).not.toHaveBeenCalled()
  })

  it('enforces the 100-item boundary via live counter and disabled submit', async () => {
    vi.mocked(apiFetch).mockResolvedValueOnce({
      total: BATCH_IMPORT_LIMIT,
      created: BATCH_IMPORT_LIMIT,
      existing: 0,
      failed: 0,
      items: [],
    })

    render(<BatchImportSheet open={true} onClose={vi.fn()} />)

    const textarea = screen.getByLabelText('Titles or URLs') as HTMLTextAreaElement
    const submitBtn = screen.getByRole('button', { name: 'Add batch' }) as HTMLButtonElement

    // 0 lines -> disabled
    expect(submitBtn.disabled).toBe(true)
    expect(screen.getByText('0 / 100')).not.toBeNull()

    // 101 lines -> flagged and disabled
    const lines101 = Array.from({ length: BATCH_IMPORT_LIMIT + 1 }, (_, i) => `Movie ${i + 1}`).join('\n')
    fireEvent.input(textarea, { target: { value: lines101 } })
    expect(screen.getByText('101 / 100')).not.toBeNull()
    expect(textarea.getAttribute('aria-invalid')).toBe('true')
    expect(screen.getByRole('alert').textContent).toContain('maximum 100 items')
    expect(submitBtn.disabled).toBe(true)

    // 100 lines -> allowed
    const lines100 = Array.from({ length: BATCH_IMPORT_LIMIT }, (_, i) => `Movie ${i + 1}`).join('\n')
    fireEvent.input(textarea, { target: { value: lines100 } })
    expect(screen.getByText('100 / 100')).not.toBeNull()
    expect(textarea.getAttribute('aria-invalid')).toBeNull()
    expect(submitBtn.disabled).toBe(false)

    fireEvent.click(submitBtn)
    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledTimes(1)
    })
  })

  it('shows dismissible ErrorBanner on API failure without losing textarea input', async () => {
    vi.mocked(apiFetch).mockRejectedValueOnce(new Error('Network unavailable'))

    render(<BatchImportSheet open={true} onClose={vi.fn()} />)

    const textarea = screen.getByLabelText('Titles or URLs') as HTMLTextAreaElement
    fireEvent.input(textarea, { target: { value: 'Dune (2021)\nInception' } })
    fireEvent.click(screen.getByRole('button', { name: 'Add batch' }))

    const alert = await screen.findByRole('alert')
    expect(alert.textContent).toContain('Network unavailable')
    expect(textarea.value).toBe('Dune (2021)\nInception')
    expect(mockInvalidate).not.toHaveBeenCalled()

    fireEvent.click(screen.getByRole('button', { name: '✕' }))
    expect(screen.queryByRole('alert')).toBeNull()
    expect(textarea.value).toBe('Dune (2021)\nInception')
  })

  it('resets form when clicking New batch and supports French localization', async () => {
    setLocale('fr')
    vi.mocked(apiFetch).mockResolvedValueOnce({
      total: 1,
      created: 1,
      existing: 0,
      failed: 0,
      items: [{ index: 0, title_id: 77, title: 'Dune', status: 'created' }],
    })

    render(<BatchImportSheet open={true} onClose={vi.fn()} />)

    expect(screen.getByRole('heading', { name: 'Ajouter des titres par lot' })).not.toBeNull() // i18n-ignore
    fireEvent.input(screen.getByLabelText('Titres ou URL'), { target: { value: 'Dune (2021)' } })
    fireEvent.click(screen.getByRole('button', { name: 'Ajouter le lot' })) // i18n-ignore

    await waitFor(() => {
      expect(screen.getByRole('link', { name: 'Dune' })).not.toBeNull()
    })

    fireEvent.click(screen.getByRole('button', { name: 'Nouveau lot' }))

    const textarea = screen.getByLabelText('Titres ou URL') as HTMLTextAreaElement
    expect(textarea.value).toBe('')
    expect(screen.getByText('0 / 100')).not.toBeNull()
  })
})
