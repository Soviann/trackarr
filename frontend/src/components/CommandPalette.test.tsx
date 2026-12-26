import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, fireEvent, cleanup, act } from '@testing-library/preact'
import { route } from 'preact-router'
import { CommandPalette } from './CommandPalette'
import type { MatchResult, Title, TitleName } from '../types'

const apiFetchMock = vi.fn()
const showUndoMock = vi.fn()

vi.mock('../api', () => ({
  apiFetch: (...args: unknown[]) => apiFetchMock(...args),
}))

vi.mock('preact-router', () => ({
  route: vi.fn(),
}))

vi.mock('../context/UndoContext', () => ({
  useUndo: () => ({ showUndo: showUndoMock }),
}))

function makeTitle(overrides: Partial<Title> = {}): Title {
  return {
    id: 42,
    type: 'series',
    is_anime: false,
    year: 2023,
    cover_url: null,
    accent_hex: null,
    imdb_id: null,
    simkl_id: null,
    simkl_slug: null,
    anilist_id: null,
    tmdb_id: 100,
    tvdb_id: null,
    my_rating: null,
    status: 'watching',
    series_status: 'returning',
    match_status: 'confirmed',
    original_title: 'Frieren',
    match_source: 'tmdb_search',
    overview: null,
    genres: null,
    runtime: null,
    total_watch_minutes: 0,
    tmdb_rating: null,
    credits: null,
    anilist_rating: null,
    release_date: '2023-09-29',
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    names: [{ id: 1, title_id: 42, name: 'Frieren', language: 'en', is_primary: true }],
    seasons: [],
    next_episode: {
      id: 77,
      season_id: 5,
      episode: 3,
      season_number: 1,
      name: 'Killing Magic',
    },
    ...overrides,
  }
}

function makeName(overrides: Partial<TitleName> = {}): TitleName {
  return {
    id: 0,
    title_id: 0,
    name: 'Frieren',
    language: 'en',
    is_primary: true,
    ...overrides,
  }
}

function makeMatchResult(overrides: Partial<MatchResult> = {}): MatchResult {
  return {
    imdb_id: 'tt22248376',
    tmdb_id: 209867,
    tvdb_id: 424536,
    anilist_id: 154587,
    match_status: 'confirmed',
    match_source: 'tmdb_search',
    names: [
      makeName({ name: 'Sousou no Frieren', language: 'ja', is_primary: false }),
      makeName({ name: 'Frieren: Beyond Journey\'s End', language: 'en', is_primary: true }),
    ],
    cover_file: null,
    type: 'series',
    is_anime: true,
    overview: null,
    genres: null,
    runtime: null,
    tmdb_rating: null,
    credits: null,
    anilist_rating: null,
    release_date: '2023-09-29',
    ...overrides,
  }
}

async function typeAndFlush(input: HTMLInputElement, value: string) {
  await act(async () => {
    fireEvent.input(input, { target: { value } })
  })
  await act(async () => {
    await vi.advanceTimersByTimeAsync(200)
  })
}

describe('CommandPalette', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.clearAllMocks()
  })

  afterEach(() => {
    cleanup()
    vi.useRealTimers()
  })

  it('toggles the next episode via PATCH /titles/:id/episodes/:epId with no body and wires identical undo', async () => {
    const onClose = vi.fn()
    const title = makeTitle({ id: 42, next_episode: { id: 77, season_id: 5, episode: 3, season_number: 1, name: 'Killing Magic' } })
    apiFetchMock.mockImplementation(async (url: string) => {
      if (url.startsWith('/titles?search=')) return { titles: [title], total: 1, has_more: false }
      if (url.startsWith('/people?search=')) return { results: [] }
      if (url === '/titles/42/episodes/77') return title
      return {}
    })

    const { getByRole, getByText } = render(<CommandPalette open={true} onClose={onClose} />)
    const input = getByRole('combobox') as HTMLInputElement

    await typeAndFlush(input, 'Frieren')
    fireEvent.keyDown(getByRole('dialog'), { key: 'Tab' })

    const nextEpBtn = getByText('+1 Next episode (S1E3)')
    await act(async () => {
      fireEvent.click(nextEpBtn)
    })

    expect(apiFetchMock).toHaveBeenCalledWith('/titles/42/episodes/77', { method: 'PATCH' })
    const toggleCall = apiFetchMock.mock.calls.find(([url]) => url === '/titles/42/episodes/77')
    expect(toggleCall?.[1]).not.toHaveProperty('body')
    expect(onClose).toHaveBeenCalledTimes(1)
    expect(showUndoMock).toHaveBeenCalledTimes(1)

    const undoArg = showUndoMock.mock.calls[0][0] as { message: string; onUndo: () => Promise<void> }
    expect(undoArg.message).toBe('Marked S1E3 watched')

    apiFetchMock.mockClear()
    await act(async () => {
      await undoArg.onUndo()
    })
    expect(apiFetchMock).toHaveBeenCalledTimes(1)
    expect(apiFetchMock).toHaveBeenCalledWith('/titles/42/episodes/77', { method: 'PATCH' })
    expect(apiFetchMock.mock.calls[0][1]).not.toHaveProperty('body')
  })

  it('displays an error banner and stays open when toggling an episode fails', async () => {
    const onClose = vi.fn()
    const title = makeTitle({ id: 10, next_episode: { id: 20, season_id: 1, episode: 1, season_number: 1 } })
    apiFetchMock.mockImplementation(async (url: string) => {
      if (url.startsWith('/titles?search=')) return { titles: [title], total: 1, has_more: false }
      if (url.startsWith('/people?search=')) return { results: [] }
      if (url === '/titles/10/episodes/20') throw new Error('Toggle failed')
      return {}
    })

    const { getByRole, getByText } = render(<CommandPalette open={true} onClose={onClose} />)
    await typeAndFlush(getByRole('combobox') as HTMLInputElement, 'Frieren')
    fireEvent.keyDown(getByRole('dialog'), { key: 'Tab' })

    await act(async () => {
      fireEvent.click(getByText('+1 Next episode (S1E1)'))
      await vi.advanceTimersByTimeAsync(0)
    })

    expect(apiFetchMock).toHaveBeenCalledWith('/titles/10/episodes/20', { method: 'PATCH' })
    expect(getByText(/Toggle failed/)).toBeDefined()
    expect(onClose).not.toHaveBeenCalled()
    expect(showUndoMock).not.toHaveBeenCalled()
  })

  it('resolves URLs via GET /titles/resolve?q=... preferring primary name and creates via POST /titles with names[]', async () => {
    const onClose = vi.fn()
    const resolved = makeMatchResult()
    const createdTitle = makeTitle({ id: 999 })
    const rawUrl = 'https://www.themoviedb.org/tv/209867-frieren?language=en-US'

    apiFetchMock.mockImplementation(async (url: string, opts?: RequestInit) => {
      if (url.startsWith('/titles/resolve?q=')) return resolved
      if (url === '/titles' && opts?.method === 'POST') return createdTitle
      throw new Error(`Unexpected apiFetch: ${url}`)
    })

    const { getByRole, getByText } = render(<CommandPalette open={true} onClose={onClose} />)
    await typeAndFlush(getByRole('combobox') as HTMLInputElement, rawUrl)

    const resolveCall = apiFetchMock.mock.calls.find(([url]) => (url as string).startsWith('/titles/resolve'))
    expect(resolveCall).toBeDefined()
    expect(resolveCall?.[0]).toBe(`/titles/resolve?q=${encodeURIComponent(rawUrl)}`)
    const resolveOpts = resolveCall?.[1] as RequestInit
    expect(resolveOpts.method).toBeUndefined()
    expect(resolveOpts.body).toBeUndefined()
    expect(resolveOpts.signal).toBeInstanceOf(AbortSignal)

    expect(getByText(`Add "Frieren: Beyond Journey's End" to Plan to Watch`)).toBeDefined()
    expect(getByText('2023')).toBeDefined()

    await act(async () => {
      fireEvent.click(getByText(`Add "Frieren: Beyond Journey's End" to Plan to Watch`))
    })

    const createCall = apiFetchMock.mock.calls.find(([url, opts]) => url === '/titles' && (opts as RequestInit)?.method === 'POST')
    expect(createCall).toBeDefined()
    const sentBody = JSON.parse((createCall?.[1] as RequestInit).body as string) as Record<string, unknown>
    expect(sentBody).not.toHaveProperty('title')
    expect(sentBody).toEqual({
      names: resolved.names,
      type: 'series',
      is_anime: true,
      year: 2023,
      status: 'plan_to_watch',
      match_status: 'confirmed',
      tmdb_id: 209867,
      imdb_id: 'tt22248376',
      anilist_id: 154587,
      tvdb_id: 424536,
    })
    expect(onClose).toHaveBeenCalledTimes(1)
    expect(route).toHaveBeenCalledWith('/title/999')
  })

  it('falls back to first non-empty name, defaults malformed year to 0, and omits empty/zero external IDs', async () => {
    const onClose = vi.fn()
    const resolved = makeMatchResult({
      names: [
        makeName({ name: '   ', is_primary: true }),
        makeName({ name: '  Arcane  ', language: 'en', is_primary: false }),
      ],
      release_date: '23-09-2023',
      type: 'movie',
      is_anime: false,
      match_status: 'pending_review',
      tmdb_id: 0,
      imdb_id: '',
      anilist_id: null,
      tvdb_id: 0,
    })
    apiFetchMock.mockImplementation(async (url: string, opts?: RequestInit) => {
      if (url.startsWith('/titles/resolve?q=')) return resolved
      if (url === '/titles' && opts?.method === 'POST') return makeTitle({ id: 501 })
      throw new Error(`Unexpected apiFetch: ${url}`)
    })

    const { getByRole, getByText, queryByText } = render(<CommandPalette open={true} onClose={onClose} />)
    await typeAndFlush(getByRole('combobox') as HTMLInputElement, 'https://www.imdb.com/title/tt11126994/')

    expect(getByText('Add "Arcane" to Plan to Watch')).toBeDefined()
    expect(queryByText('2023')).toBeNull()

    await act(async () => {
      fireEvent.click(getByText('Add "Arcane" to Plan to Watch'))
    })

    const createCall = apiFetchMock.mock.calls.find(([url, opts]) => url === '/titles' && (opts as RequestInit)?.method === 'POST')
    const sentBody = JSON.parse((createCall?.[1] as RequestInit).body as string) as Record<string, unknown>
    expect(sentBody).toEqual({
      names: [makeName({ name: '  Arcane  ', language: 'en', is_primary: false })],
      type: 'movie',
      is_anime: false,
      year: 0,
      status: 'plan_to_watch',
      match_status: 'pending_review',
    })
    expect(sentBody).not.toHaveProperty('title')
    expect(sentBody).not.toHaveProperty('tmdb_id')
    expect(sentBody).not.toHaveProperty('imdb_id')
    expect(sentBody).not.toHaveProperty('anilist_id')
    expect(sentBody).not.toHaveProperty('tvdb_id')
  })

  it.each([
    ['null names', { names: null as unknown as TitleName[] }],
    ['empty names', { names: [] }],
    ['whitespace-only names', { names: [makeName({ name: '   ', is_primary: true })] }],
  ])('omits the add option when resolved URL has %s', async (_label, patch) => {
    apiFetchMock.mockResolvedValue(makeMatchResult(patch))
    const { getByRole, queryByRole } = render(<CommandPalette open={true} onClose={vi.fn()} />)
    const url = 'https://anilist.co/anime/154587'
    await typeAndFlush(getByRole('combobox') as HTMLInputElement, url)

    expect(apiFetchMock).toHaveBeenCalledWith(`/titles/resolve?q=${encodeURIComponent(url)}`, expect.objectContaining({ signal: expect.any(AbortSignal) }))
    expect(queryByRole('option', { name: /Plan to Watch/ })).toBeNull()
  })

  it('hides the add option when GET /titles/resolve fails and shows error when POST /titles fails', async () => {
    apiFetchMock.mockRejectedValueOnce(new Error('Resolve unavailable'))
    const { getByRole, queryByRole, getByText } = render(<CommandPalette open={true} onClose={vi.fn()} />)
    const input = getByRole('combobox') as HTMLInputElement

    await typeAndFlush(input, 'https://www.themoviedb.org/movie/550')
    expect(apiFetchMock).toHaveBeenCalledWith(`/titles/resolve?q=${encodeURIComponent('https://www.themoviedb.org/movie/550')}`, expect.objectContaining({ signal: expect.any(AbortSignal) }))
    expect(queryByRole('option', { name: /Plan to Watch/ })).toBeNull()

    apiFetchMock.mockImplementation(async (url: string, opts?: RequestInit) => {
      if (url.startsWith('/titles/resolve?q=')) {
        return makeMatchResult({ names: [makeName({ name: 'Fight Club' })], release_date: '1999-10-15', type: 'movie', is_anime: false })
      }
      if (url === '/titles' && opts?.method === 'POST') {
        throw new Error('Create failed')
      }
      return {}
    })

    await typeAndFlush(input, 'https://www.themoviedb.org/movie/550-fight-club')
    await act(async () => {
      fireEvent.click(getByText('Add "Fight Club" to Plan to Watch'))
      await vi.advanceTimersByTimeAsync(0)
    })

    expect(getByText(/Create failed/)).toBeDefined()
    expect(route).not.toHaveBeenCalled()
  })
})
