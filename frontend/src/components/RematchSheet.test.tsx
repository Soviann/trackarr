import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, fireEvent, cleanup, waitFor } from '@testing-library/preact'
import { RematchSheet } from './RematchSheet'
import type { Title, Season, AniListPart, AniListSearchResult, AniListSpanPreview } from '../types'

vi.mock('../api', () => ({
  apiFetch: vi.fn(),
}))

import { apiFetch } from '../api'

const mockApiFetch = apiFetch as ReturnType<typeof vi.fn>

function makePart(external_id: string, score: number | null = null): AniListPart {
  return { external_id, score, episode_count: null, start_date: null, sort_order: null }
}

function makeSeason(id: number, anilist_parts: AniListPart[] = []): Season {
  return {
    id,
    title_id: 1,
    season_number: 1,
    total_episodes: 24,
    anilist_parts,
    episodes: [],
  }
}

function makeTitle(seasons: Season[] = []): Title {
  return {
    id: 42,
    type: 'tv',
    status: 'ongoing',
    is_anime: true,
    tmdb_id: null,
    imdb_id: null,
    anilist_id: null,
    tvdb_id: null,
    match_status: 'matched',
    match_source: 'anilist',
    names: [{ id: 1, title_id: 42, name: 'My Anime', language: 'en', is_primary: true }],
    seasons,
    match_result: null,
    genres: [],
    tags: [],
    watched_count: 0,
    episode_count: 0,
    plex_key: null,
    added_at: '2024-01-01',
    updated_at: '2024-01-01',
  } as unknown as Title
}

describe('RematchSheet — season mode (multi-link AniList manager)', () => {
  beforeEach(() => {
    mockApiFetch.mockResolvedValue([])
  })

  afterEach(() => {
    cleanup()
    vi.clearAllMocks()
  })

  it('automatically searches AniList on open with title name', async () => {
    const season = makeSeason(10, [])
    const title = makeTitle([season])

    render(
      <RematchSheet open={true} onClose={vi.fn()} title={title} seasonID={10} onDone={vi.fn()} />,
    )

    await waitFor(() => {
      expect(mockApiFetch).toHaveBeenCalledWith('/anilist/search?query=My%20Anime')
    })
  })

  it('prefers romaji or English title over French when searching AniList on open', async () => {
    const season = makeSeason(10, [])
    const title = makeTitle([season])
    title.names = [
      { id: 1, title_id: 42, name: "L'Attaque des Titans", language: 'fr', is_primary: true },
      { id: 2, title_id: 42, name: 'Attack on Titan', language: 'en', is_primary: false },
      { id: 3, title_id: 42, name: 'Shingeki no Kyojin', language: 'x-romaji', is_primary: false },
    ] as unknown as Title['names']

    const { getByRole } = render(
      <RematchSheet open={true} onClose={vi.fn()} title={title} seasonID={10} onDone={vi.fn()} />,
    )

    await waitFor(() => {
      expect(mockApiFetch).toHaveBeenCalledWith('/anilist/search?query=Shingeki%20no%20Kyojin')
    })
    const link = getByRole('link', { name: /anilist\.co/i })
    expect(link.getAttribute('href')).toBe('https://anilist.co/search/anime?search=Shingeki%20no%20Kyojin')
  })

  it('falls back to English then French when romaji title is absent', async () => {
    const season = makeSeason(10, [])
    const title = makeTitle([season])
    title.names = [
      { id: 1, title_id: 42, name: 'Frieren', language: 'fr', is_primary: true },
      { id: 2, title_id: 42, name: "Frieren: Beyond Journey's End", language: 'en', is_primary: false },
    ] as unknown as Title['names']

    render(
      <RematchSheet open={true} onClose={vi.fn()} title={title} seasonID={10} onDone={vi.fn()} />,
    )

    await waitFor(() => {
      expect(mockApiFetch).toHaveBeenCalledWith("/anilist/search?query=Frieren%3A%20Beyond%20Journey's%20End")
    })
  })

  it('renders search results and links anime on click', async () => {
    mockApiFetch.mockImplementation(async (url: string) => {
      if (url.startsWith('/anilist/search')) {
        return [
          {
            id: 154587,
            romaji_title: 'Sousou no Frieren',
            english_title: "Frieren: Beyond Journey's End",
            title: "Frieren: Beyond Journey's End",
            year: 2023,
            format: 'TV',
            episodes: 28,
            poster_url: 'https://example.com/poster.jpg',
          },
        ]
      }
      return undefined
    })

    const season = makeSeason(10, [])
    const title = makeTitle([season])
    const onDone = vi.fn()
    const onClose = vi.fn()

    const { getByText } = render(
      <RematchSheet open={true} onClose={onClose} title={title} seasonID={10} onDone={onDone} />,
    )

    await waitFor(() => {
      expect(getByText("Frieren: Beyond Journey's End")).toBeTruthy()
      expect(getByText("Sousou no Frieren")).toBeTruthy()
      expect(getByText("#154587")).toBeTruthy()
    })

    fireEvent.click(getByText("Frieren: Beyond Journey's End"))

    await waitFor(() => {
      expect(mockApiFetch).toHaveBeenCalledWith(
        '/titles/42/seasons/10/anilist',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({ anilist_id: '154587' }),
        }),
      )
      expect(onDone).toHaveBeenCalled()
      expect(onClose).toHaveBeenCalled()
    })
  })

  it('renders the external AniList search link with prefilled query', () => {
    const season = makeSeason(10, [])
    const title = makeTitle([season])

    const { getByText } = render(
      <RematchSheet open={true} onClose={vi.fn()} title={title} seasonID={10} onDone={vi.fn()} />,
    )

    const link = getByText(/Search on AniList\.co/i).closest('a')
    expect(link).toBeTruthy()
    expect(link?.getAttribute('href')).toBe('https://anilist.co/search/anime?search=My%20Anime')
    expect(link?.getAttribute('target')).toBe('_blank')
  })

  it('lists both parts with Remove buttons when season has two anilist_parts', () => {
    const parts = [makePart('145064', 78), makePart('145065', null)]
    const season = makeSeason(10, parts)
    const title = makeTitle([season])

    const { getByText, getAllByText } = render(
      <RematchSheet open={true} onClose={vi.fn()} title={title} seasonID={10} onDone={vi.fn()} />,
    )

    expect(getByText(/Part 1:/)).toBeTruthy()
    expect(getByText(/145064/)).toBeTruthy()
    expect(getByText(/78%/)).toBeTruthy()
    expect(getByText(/Part 2:/)).toBeTruthy()
    expect(getByText(/145065/)).toBeTruthy()
    const removeButtons = getAllByText('Remove')
    expect(removeButtons).toHaveLength(2)
  })

  it('calls POST /titles/{id}/seasons/{seasonID}/anilist with anilist_id when Add is clicked', async () => {
    const season = makeSeason(10, [])
    const title = makeTitle([season])
    const onDone = vi.fn()

    const { getByText, getByPlaceholderText } = render(
      <RematchSheet open={true} onClose={vi.fn()} title={title} seasonID={10} onDone={onDone} />,
    )

    // Expand manual section
    fireEvent.click(getByText(/Manual AniList ID/i))

    const input = getByPlaceholderText('e.g. 26 or https://anilist.co/anime/26')
    fireEvent.input(input, { target: { value: '145064' } })

    const addBtn = getByText('Add')
    fireEvent.click(addBtn)

    await waitFor(() => {
      expect(mockApiFetch).toHaveBeenCalledWith(
        '/titles/42/seasons/10/anilist',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({ anilist_id: '145064' }),
        }),
      )
      expect(onDone).toHaveBeenCalled()
    })
  })

  it('extracts numeric AniList ID from full URL when Add is clicked', async () => {
    const season = makeSeason(10, [])
    const title = makeTitle([season])
    const onDone = vi.fn()
    const onClose = vi.fn()

    const { getByText, getByPlaceholderText } = render(
      <RematchSheet open={true} onClose={onClose} title={title} seasonID={10} onDone={onDone} />,
    )

    fireEvent.click(getByText(/Manual AniList ID/i))

    const input = getByPlaceholderText('e.g. 26 or https://anilist.co/anime/26')
    fireEvent.input(input, { target: { value: 'https://anilist.co/anime/26' } })

    const addBtn = getByText('Add')
    fireEvent.click(addBtn)

    await waitFor(() => {
      expect(mockApiFetch).toHaveBeenCalledWith(
        '/titles/42/seasons/10/anilist',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({ anilist_id: '26' }),
        }),
      )
      expect(onDone).toHaveBeenCalled()
      expect(onClose).toHaveBeenCalled()
    })
  })

  it('supports seasonID=0 for linking season 1 when no seasons exist yet', async () => {
    mockApiFetch.mockImplementation(async (url: string) => {
      if (url.startsWith('/anilist/search')) {
        return [
          {
            id: 216624,
            title: 'SSS-Class Revival Hunter',
            year: 2027,
            format: 'TV',
          },
        ]
      }
      return undefined
    })

    const title = makeTitle([])
    const onDone = vi.fn()
    const onClose = vi.fn()

    const { getByText } = render(
      <RematchSheet open={true} onClose={onClose} title={title} seasonID={0} onDone={onDone} />,
    )

    expect(getByText('AniList for S1')).toBeDefined()

    await waitFor(() => {
      expect(getByText('SSS-Class Revival Hunter')).toBeDefined()
    })

    fireEvent.click(getByText('SSS-Class Revival Hunter'))

    await waitFor(() => {
      expect(mockApiFetch).toHaveBeenCalledWith(
        '/titles/42/seasons/0/anilist',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({ anilist_id: '216624' }),
        }),
      )
      expect(onDone).toHaveBeenCalled()
      expect(onClose).toHaveBeenCalled()
    })
  })
})

describe('RematchSheet — title mode and Arr unlinking', () => {
  beforeEach(() => {
    mockApiFetch.mockImplementation(async (url: string) => {
      if (url.startsWith('/tmdb/search')) {
        return [
          {
            id: 101,
            title: 'Correct Show',
            year: 2024,
            poster_url: 'https://example.com/p.jpg',
            overview: 'Overview',
          },
        ]
      }
      return undefined
    })
  })

  afterEach(() => {
    cleanup()
    vi.clearAllMocks()
  })

  it('rematches directly when title is not linked to Arr', async () => {
    const title = { ...makeTitle(), sonarr_id: null, radarr_id: null }
    const onDone = vi.fn()
    const onClose = vi.fn()

    const { getByText, getByLabelText } = render(
      <RematchSheet open={true} onClose={onClose} title={title} onDone={onDone} />,
    )

    fireEvent.click(getByLabelText('Search'))

    await waitFor(() => {
      expect(getByText('Correct Show')).toBeDefined()
    })

    fireEvent.click(getByText('Correct Show'))

    await waitFor(() => {
      expect(mockApiFetch).toHaveBeenCalledWith(
        '/titles/42/rematch',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({
            tmdb_id: 101,
            type: 'series',
            delete_from_arr: false,
          }),
        }),
      )
      expect(onDone).toHaveBeenCalled()
      expect(onClose).toHaveBeenCalled()
    })
  })

  it('shows ArrUnlinkDrawer and sends delete_from_arr: true when user selects Delete from Sonarr', async () => {
    const title = { ...makeTitle(), type: 'series' as const, sonarr_id: 123, radarr_id: null }
    const onDone = vi.fn()
    const onClose = vi.fn()

    const { getByText, getByLabelText } = render(
      <RematchSheet open={true} onClose={onClose} title={title} onDone={onDone} />,
    )

    fireEvent.click(getByLabelText('Search'))

    await waitFor(() => {
      expect(getByText('Correct Show')).toBeDefined()
    })

    // Click result: drawer should appear because sonarr_id is set
    fireEvent.click(getByText('Correct Show'))

    await waitFor(() => {
      expect(getByText('Delete from Sonarr & Rematch')).toBeDefined()
    })

    // Confirm with Delete
    fireEvent.click(getByText('Delete from Sonarr & Rematch'))

    await waitFor(() => {
      expect(mockApiFetch).toHaveBeenCalledWith(
        '/titles/42/rematch',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({
            tmdb_id: 101,
            type: 'series',
            delete_from_arr: true,
          }),
        }),
      )
      expect(onDone).toHaveBeenCalled()
      expect(onClose).toHaveBeenCalled()
    })
  })

  it('shows ArrUnlinkDrawer and sends delete_from_arr: false when user selects Unlink only', async () => {
    const title = { ...makeTitle(), type: 'movie' as const, sonarr_id: null, radarr_id: 456 }
    const onDone = vi.fn()
    const onClose = vi.fn()

    const { getByText, getByLabelText } = render(
      <RematchSheet open={true} onClose={onClose} title={title} onDone={onDone} />,
    )

    fireEvent.click(getByLabelText('Search'))

    await waitFor(() => {
      expect(getByText('Correct Show')).toBeDefined()
    })

    fireEvent.click(getByText('Correct Show'))

    await waitFor(() => {
      expect(getByText('Unlink only & Rematch')).toBeDefined()
    })

    fireEvent.click(getByText('Unlink only & Rematch'))

    await waitFor(() => {
      expect(mockApiFetch).toHaveBeenCalledWith(
        '/titles/42/rematch',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({
            tmdb_id: 101,
            type: 'movie',
            delete_from_arr: false,
          }),
        }),
      )
      expect(onDone).toHaveBeenCalled()
      expect(onClose).toHaveBeenCalled()
    })
  })
})

describe('RematchSheet — AniList multi-season span confirmation', () => {
  const makeNumberedSeason = (
    id: number,
    season_number: number,
    total_episodes: number | null = 24,
    anilist_parts: AniListPart[] = [],
  ): Season => ({
    id,
    title_id: 42,
    season_number,
    total_episodes,
    anilist_parts,
    episodes: [],
  })

  const longAnime: AniListSearchResult = {
    id: 269,
    romaji_title: 'Long Anime',
    english_title: 'Long Anime',
    title: 'Long Anime',
    year: 2020,
    format: 'TV',
    episodes: 72,
    poster_url: null,
  }

  const exactSpanPreview: AniListSpanPreview = {
    should_span: true,
    anilist_id: 269,
    anilist_episodes: 72,
    cumulative_episodes: 72,
    exact_match: true,
    stopped_reason: 'matched',
    proposed_seasons: [
      { id: 10, season_number: 1, total_episodes: 24, already_linked: true },
      { id: 11, season_number: 2, total_episodes: 24, already_linked: false },
      { id: 12, season_number: 3, total_episodes: 24, already_linked: false },
    ],
  }

  const setupMocks = (
    searchResults: AniListSearchResult[],
    previewHandler: () => Promise<AniListSpanPreview>,
    postHandler?: (body: string) => Promise<unknown>,
  ) => {
    mockApiFetch.mockImplementation(async (url: string, init?: RequestInit) => {
      if (url.startsWith('/anilist/search')) return searchResults
      if (url.includes('/anilist/span-preview')) return previewHandler()
      if (init?.method === 'POST' && url.endsWith('/anilist')) {
        if (postHandler) return postHandler(String(init.body ?? ''))
        return undefined
      }
      return undefined
    })
  }

  afterEach(() => {
    cleanup()
    vi.clearAllMocks()
  })

  it('opens inline 3-action confirmation view inside single BottomSheet and links all proposed seasons', async () => {
    setupMocks([longAnime], async () => exactSpanPreview)
    const title = makeTitle([
      makeNumberedSeason(10, 1, 24),
      makeNumberedSeason(11, 2, 24),
      makeNumberedSeason(12, 3, 24),
    ])
    const onDone = vi.fn()
    const onClose = vi.fn()

    const { getByText, getAllByRole } = render(
      <RematchSheet open={true} onClose={onClose} title={title} seasonID={10} onDone={onDone} />,
    )

    await waitFor(() => {
      expect(getByText('Long Anime')).toBeTruthy()
    })

    fireEvent.click(getByText('Long Anime'))

    await waitFor(() => {
      expect(mockApiFetch).toHaveBeenCalledWith(
        '/titles/42/seasons/10/anilist/span-preview?anilist_id=269',
      )
      expect(getByText('Link across multiple seasons?')).toBeTruthy()
    })

    expect(getAllByRole('dialog')).toHaveLength(1)
    expect(getByText('S1–S3 · 72 / 72 eps')).toBeTruthy()
    expect(getByText('Already linked (1): S1')).toBeTruthy()
    expect(getByText('Exact match: 72 / 72 eps across S1–S3.')).toBeTruthy()
    expect(getByText('Link S1–S3')).toBeTruthy()
    expect(getByText('Link S1 only')).toBeTruthy()
    expect(getByText('Cancel')).toBeTruthy()

    fireEvent.click(getByText('Link S1–S3'))

    await waitFor(() => {
      expect(mockApiFetch).toHaveBeenCalledWith(
        '/titles/42/seasons/10/anilist',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({ anilist_id: '269', season_ids: [10, 11, 12] }),
        }),
      )
      expect(onDone).toHaveBeenCalledTimes(1)
      expect(onClose).toHaveBeenCalledTimes(1)
    })
  })

  it('links only the target season without season_ids when clicking Link S{n} only', async () => {
    setupMocks([longAnime], async () => exactSpanPreview)
    const title = makeTitle([
      makeNumberedSeason(10, 1, 24),
      makeNumberedSeason(11, 2, 24),
      makeNumberedSeason(12, 3, 24),
    ])
    const onDone = vi.fn()
    const onClose = vi.fn()

    const { getByText } = render(
      <RematchSheet open={true} onClose={onClose} title={title} seasonID={10} onDone={onDone} />,
    )

    await waitFor(() => expect(getByText('Long Anime')).toBeTruthy())
    fireEvent.click(getByText('Long Anime'))
    await waitFor(() => expect(getByText('Link S1 only')).toBeTruthy())

    fireEvent.click(getByText('Link S1 only'))

    await waitFor(() => {
      const postCall = mockApiFetch.mock.calls.find(
        (call) => typeof call[0] === 'string' && call[0] === '/titles/42/seasons/10/anilist',
      )
      expect(postCall).toBeTruthy()
      const parsedBody = JSON.parse(String(postCall?.[1]?.body))
      expect(parsedBody).toEqual({ anilist_id: '269' })
      expect('season_ids' in parsedBody).toBe(false)
      expect(onDone).toHaveBeenCalledTimes(1)
      expect(onClose).toHaveBeenCalledTimes(1)
    })
  })

  it.each([
    {
      name: 'matched non-exact',
      preview: {
        ...exactSpanPreview,
        anilist_episodes: 60,
        cumulative_episodes: 72,
        exact_match: false,
        stopped_reason: 'matched' as const,
      },
      expected: 'Covers all 60 eps (72 eps across S1–S3).',
    },
    {
      name: 'incomplete_seasons',
      preview: {
        ...exactSpanPreview,
        cumulative_episodes: 48,
        exact_match: false,
        stopped_reason: 'incomplete_seasons' as const,
        proposed_seasons: exactSpanPreview.proposed_seasons.slice(0, 2),
      },
      expected: 'Stopped before an unsynced season with 0 episodes (48 / 72 eps covered).',
    },
    {
      name: 'already_mapped',
      preview: {
        ...exactSpanPreview,
        cumulative_episodes: 48,
        exact_match: false,
        stopped_reason: 'already_mapped' as const,
        proposed_seasons: exactSpanPreview.proposed_seasons.slice(0, 2),
      },
      expected: 'Stopped before a season linked to another AniList entry (48 / 72 eps covered).',
    },
    {
      name: 'end_of_seasons non-exact',
      preview: {
        ...exactSpanPreview,
        cumulative_episodes: 48,
        exact_match: false,
        stopped_reason: 'end_of_seasons' as const,
        proposed_seasons: exactSpanPreview.proposed_seasons.slice(0, 2),
      },
      expected: 'Reached the last available season (48 / 72 eps covered).',
    },
    {
      name: 'end_of_seasons exact',
      preview: {
        ...exactSpanPreview,
        exact_match: true,
        stopped_reason: 'end_of_seasons' as const,
      },
      expected: 'Exact match: 72 / 72 eps across S1–S3.',
    },
  ])('renders localized stopped reason copy for $name', async ({ preview, expected }) => {
    setupMocks([longAnime], async () => preview)
    const title = makeTitle([
      makeNumberedSeason(10, 1, 24),
      makeNumberedSeason(11, 2, 24),
      makeNumberedSeason(12, 3, 24),
    ])

    const { getByText } = render(
      <RematchSheet open={true} onClose={vi.fn()} title={title} seasonID={10} onDone={vi.fn()} />,
    )

    await waitFor(() => expect(getByText('Long Anime')).toBeTruthy())
    fireEvent.click(getByText('Long Anime'))
    await waitFor(() => expect(getByText(expected)).toBeTruthy())
  })

  it.each(['cancel', 'escape', 'backdrop', 'popstate'] as const)(
    'cancels confirmation on %s with zero POST calls and keeps RematchSheet open',
    async (trigger) => {
      setupMocks([longAnime], async () => exactSpanPreview)
      const title = makeTitle([
        makeNumberedSeason(10, 1, 24),
        makeNumberedSeason(11, 2, 24),
        makeNumberedSeason(12, 3, 24),
      ])
      const onClose = vi.fn()
      const onDone = vi.fn()

      const { getByText, queryByText, getByRole } = render(
        <RematchSheet open={true} onClose={onClose} title={title} seasonID={10} onDone={onDone} />,
      )

      await waitFor(() => expect(getByText('Long Anime')).toBeTruthy())
      fireEvent.click(getByText('Long Anime'))
      await waitFor(() => expect(getByText('Link across multiple seasons?')).toBeTruthy())

      if (trigger === 'cancel') {
        fireEvent.click(getByText('Cancel'))
      } else if (trigger === 'escape') {
        fireEvent.keyDown(document, { key: 'Escape' })
      } else if (trigger === 'backdrop') {
        const overlay = getByRole('dialog').parentElement
        expect(overlay).toBeTruthy()
        fireEvent.click(overlay!)
      } else {
        window.dispatchEvent(new PopStateEvent('popstate'))
      }

      await waitFor(() => {
        expect(queryByText('Link across multiple seasons?')).toBeNull()
        expect(getByText('Long Anime')).toBeTruthy()
      })

      expect(onClose).not.toHaveBeenCalled()
      expect(onDone).not.toHaveBeenCalled()
      const postCalls = mockApiFetch.mock.calls.filter((call) => call[1]?.method === 'POST')
      expect(postCalls).toHaveLength(0)

      if (trigger === 'escape') {
        fireEvent.keyDown(document, { key: 'Escape' })
        expect(onClose).toHaveBeenCalledTimes(1)
      }
    },
  )

  it.each([
    {
      name: 'res.episodes is null',
      seasons: [makeNumberedSeason(10, 1, 24), makeNumberedSeason(11, 2, 24)],
      targetSeasonID: 10,
      result: { ...longAnime, episodes: null },
    },
    {
      name: 'res.episodes <= season.total_episodes',
      seasons: [makeNumberedSeason(10, 1, 24), makeNumberedSeason(11, 2, 24)],
      targetSeasonID: 10,
      result: { ...longAnime, episodes: 24 },
    },
    {
      name: 'season.total_episodes is 0',
      seasons: [makeNumberedSeason(10, 1, 0), makeNumberedSeason(11, 2, 24)],
      targetSeasonID: 10,
      result: longAnime,
    },
    {
      name: 'season.total_episodes is null',
      seasons: [makeNumberedSeason(10, 1, null), makeNumberedSeason(11, 2, 24)],
      targetSeasonID: 10,
      result: longAnime,
    },
    {
      name: 'target season is S0',
      seasons: [makeNumberedSeason(9, 0, 12), makeNumberedSeason(10, 1, 24)],
      targetSeasonID: 9,
      result: longAnime,
    },
    {
      name: 'no subsequent non-S0 season exists',
      seasons: [makeNumberedSeason(9, 0, 12), makeNumberedSeason(10, 1, 24)],
      targetSeasonID: 10,
      result: longAnime,
    },
  ])('skips span-preview and posts directly when $name', async ({ seasons, targetSeasonID, result }) => {
    setupMocks([result], async () => exactSpanPreview)
    const title = makeTitle(seasons)
    const onDone = vi.fn()
    const onClose = vi.fn()

    const { getByText } = render(
      <RematchSheet open={true} onClose={onClose} title={title} seasonID={targetSeasonID} onDone={onDone} />,
    )

    await waitFor(() => expect(getByText('Long Anime')).toBeTruthy())
    fireEvent.click(getByText('Long Anime'))

    await waitFor(() => {
      expect(mockApiFetch).toHaveBeenCalledWith(
        `/titles/42/seasons/${targetSeasonID}/anilist`,
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({ anilist_id: '269' }),
        }),
      )
      expect(onDone).toHaveBeenCalledTimes(1)
      expect(onClose).toHaveBeenCalledTimes(1)
    })

    const previewCalls = mockApiFetch.mock.calls.filter(
      (call) => typeof call[0] === 'string' && call[0].includes('/span-preview'),
    )
    expect(previewCalls).toHaveLength(0)
  })

  it.each([
    {
      name: 'preview request fails',
      previewHandler: async () => {
        throw new Error('upstream unavailable')
      },
    },
    {
      name: 'should_span is false',
      previewHandler: async () => ({ ...exactSpanPreview, should_span: false }),
    },
    {
      name: 'proposed_seasons has fewer than 2 items',
      previewHandler: async () => ({
        ...exactSpanPreview,
        proposed_seasons: exactSpanPreview.proposed_seasons.slice(0, 1),
      }),
    },
  ])('falls back to single-season POST when $name', async ({ previewHandler }) => {
    const warnSpy = vi.spyOn(console, 'warn').mockImplementation(() => {})
    setupMocks([longAnime], previewHandler)
    const title = makeTitle([
      makeNumberedSeason(10, 1, 24),
      makeNumberedSeason(11, 2, 24),
    ])
    const onDone = vi.fn()
    const onClose = vi.fn()

    const { getByText, queryByText } = render(
      <RematchSheet open={true} onClose={onClose} title={title} seasonID={10} onDone={onDone} />,
    )

    await waitFor(() => expect(getByText('Long Anime')).toBeTruthy())
    fireEvent.click(getByText('Long Anime'))

    await waitFor(() => {
      expect(mockApiFetch).toHaveBeenCalledWith(
        '/titles/42/seasons/10/anilist',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({ anilist_id: '269' }),
        }),
      )
      expect(onDone).toHaveBeenCalledTimes(1)
      expect(onClose).toHaveBeenCalledTimes(1)
    })
    expect(queryByText('Link across multiple seasons?')).toBeNull()
    warnSpy.mockRestore()
  })

  it('shows ErrorBanner and keeps confirmation view open on POST error', async () => {
    setupMocks(
      [longAnime],
      async () => exactSpanPreview,
      async () => {
        throw new Error('Season does not belong to title')
      },
    )
    const title = makeTitle([
      makeNumberedSeason(10, 1, 24),
      makeNumberedSeason(11, 2, 24),
      makeNumberedSeason(12, 3, 24),
    ])
    const onDone = vi.fn()
    const onClose = vi.fn()

    const { getByText, getByRole } = render(
      <RematchSheet open={true} onClose={onClose} title={title} seasonID={10} onDone={onDone} />,
    )

    await waitFor(() => expect(getByText('Long Anime')).toBeTruthy())
    fireEvent.click(getByText('Long Anime'))
    await waitFor(() => expect(getByText('Link S1–S3')).toBeTruthy())

    fireEvent.click(getByText('Link S1–S3'))

    await waitFor(() => {
      const alert = getByRole('alert')
      expect(alert.textContent).toContain('Season does not belong to title')
    })

    expect(getByText('Link across multiple seasons?')).toBeTruthy()
    expect(onDone).not.toHaveBeenCalled()
    expect(onClose).not.toHaveBeenCalled()
  })

  it('resets pendingSpan and spanError when sheet closes or seasonID changes', async () => {
    setupMocks(
      [longAnime],
      async () => exactSpanPreview,
      async () => {
        throw new Error('boom')
      },
    )
    const title = makeTitle([
      makeNumberedSeason(10, 1, 24),
      makeNumberedSeason(11, 2, 24),
      makeNumberedSeason(12, 3, 24),
    ])

    const { getByText, queryByText, queryByRole, rerender } = render(
      <RematchSheet open={true} onClose={vi.fn()} title={title} seasonID={10} onDone={vi.fn()} />,
    )

    await waitFor(() => expect(getByText('Long Anime')).toBeTruthy())
    fireEvent.click(getByText('Long Anime'))
    await waitFor(() => expect(getByText('Link S1–S3')).toBeTruthy())
    fireEvent.click(getByText('Link S1–S3'))
    await waitFor(() => expect(queryByRole('alert')).toBeTruthy())

    // Closing resets pendingSpan and spanError
    rerender(<RematchSheet open={false} onClose={vi.fn()} title={title} seasonID={10} onDone={vi.fn()} />)
    rerender(<RematchSheet open={true} onClose={vi.fn()} title={title} seasonID={10} onDone={vi.fn()} />)

    await waitFor(() => {
      expect(queryByText('Link across multiple seasons?')).toBeNull()
      expect(queryByRole('alert')).toBeNull()
    })

    // Changing seasonID also resets pendingSpan and spanError
    fireEvent.click(getByText('Long Anime'))
    await waitFor(() => expect(getByText('Link S1–S3')).toBeTruthy())
    fireEvent.click(getByText('Link S1–S3'))
    await waitFor(() => expect(queryByRole('alert')).toBeTruthy())

    rerender(<RematchSheet open={true} onClose={vi.fn()} title={title} seasonID={11} onDone={vi.fn()} />)

    await waitFor(() => {
      expect(queryByText('Link across multiple seasons?')).toBeNull()
      expect(queryByRole('alert')).toBeNull()
    })
  })
})
