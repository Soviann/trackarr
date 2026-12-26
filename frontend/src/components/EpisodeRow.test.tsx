import { describe, it, expect, vi, afterEach } from 'vitest'
import { render, screen, fireEvent, cleanup, waitFor } from '@testing-library/preact'
import { EpisodeRow } from './EpisodeRow'
import type { Episode } from '../types'
import * as hapticModule from '../utils/haptic'

vi.spyOn(hapticModule, 'haptic').mockImplementation(() => {})

const mockEpisode: Episode = {
  id: 42,
  season_id: 1,
  episode: 5,
  name: 'The Great Expedition',
  watched: false,
  air_date: '2024-02-20',
  first_watched_at: null,
  last_watched_at: null,
}

describe('EpisodeRow', () => {
  afterEach(() => {
    cleanup()
    vi.clearAllMocks()
  })

  it('renders episode number, name, air date and unwatched checkbox', () => {
    const onToggle = vi.fn()
    render(<EpisodeRow episode={mockEpisode} onToggle={onToggle} />)

    expect(screen.getByText('E5')).toBeTruthy()
    expect(screen.getByText('— The Great Expedition')).toBeTruthy()
    expect(screen.getByText('2024-02-20')).toBeTruthy()
  })

  it('triggers onToggle when toggle button is clicked', () => {
    const onToggle = vi.fn()
    render(<EpisodeRow episode={mockEpisode} onToggle={onToggle} />)

    const btn = screen.getByRole('button')
    fireEvent.click(btn)

    expect(onToggle).toHaveBeenCalledWith(42)
  })

  it('triggers onToggle and haptic when touch swipe exceeds threshold', () => {
    const onToggle = vi.fn()
    const { container } = render(<EpisodeRow episode={mockEpisode} onToggle={onToggle} />)
    const swipeContainer = container.firstChild as HTMLElement

    // Pointer down with touch
    fireEvent.pointerDown(swipeContainer, {
      pointerId: 1,
      pointerType: 'touch',
      clientX: 50,
      clientY: 100,
    })

    // Pointer move past 64px threshold (e.g. delta 80px)
    fireEvent.pointerMove(swipeContainer, {
      pointerId: 1,
      pointerType: 'touch',
      clientX: 140,
      clientY: 100,
    })

    expect(hapticModule.haptic).toHaveBeenCalled()

    // Pointer up to release
    fireEvent.pointerUp(swipeContainer, {
      pointerId: 1,
      pointerType: 'touch',
    })

    expect(onToggle).toHaveBeenCalledWith(42)
  })

  it('does not trigger onToggle if swipe distance is below threshold', () => {
    const onToggle = vi.fn()
    const { container } = render(<EpisodeRow episode={mockEpisode} onToggle={onToggle} />)
    const swipeContainer = container.firstChild as HTMLElement

    // Pointer down with touch
    fireEvent.pointerDown(swipeContainer, {
      pointerId: 1,
      pointerType: 'touch',
      clientX: 50,
      clientY: 100,
    })

    // Pointer move only 20px
    fireEvent.pointerMove(swipeContainer, {
      pointerId: 1,
      pointerType: 'touch',
      clientX: 70,
      clientY: 100,
    })

    expect(hapticModule.haptic).not.toHaveBeenCalled()

    // Pointer up to release
    fireEvent.pointerUp(swipeContainer, {
      pointerId: 1,
      pointerType: 'touch',
    })

    expect(onToggle).not.toHaveBeenCalled()
  })

  it('ignores mouse dragging so desktop click/selection is preserved', () => {
    const onToggle = vi.fn()
    const { container } = render(<EpisodeRow episode={mockEpisode} onToggle={onToggle} />)
    const swipeContainer = container.firstChild as HTMLElement

    // Pointer down with mouse
    fireEvent.pointerDown(swipeContainer, {
      pointerId: 1,
      pointerType: 'mouse',
      clientX: 50,
      clientY: 100,
    })

    // Pointer move
    fireEvent.pointerMove(swipeContainer, {
      pointerId: 1,
      pointerType: 'mouse',
      clientX: 150,
      clientY: 100,
    })

    fireEvent.pointerUp(swipeContainer, {
      pointerId: 1,
      pointerType: 'mouse',
    })

    expect(hapticModule.haptic).not.toHaveBeenCalled()
    expect(onToggle).not.toHaveBeenCalled()
  })

  it('expands an overview-less row and shows Mark up to here (N) when unwatchedUpToIds is non-empty', () => {
    const onToggle = vi.fn()
    const onMarkUpToHere = vi.fn()
    render(
      <EpisodeRow
        episode={mockEpisode}
        onToggle={onToggle}
        unwatchedUpToIds={[10, 11, 42]}
        onMarkUpToHere={onMarkUpToHere}
      />
    )

    expect(screen.queryByRole('button', { name: 'Mark up to here (3)' })).toBeNull()

    fireEvent.click(screen.getByText('E5'))

    expect(screen.getByRole('button', { name: 'Mark up to here (3)' })).toBeTruthy()
  })

  it('renders overview above Mark up to here (1) when both overview and a single unwatched ID exist', () => {
    const epWithOverview: Episode = {
      ...mockEpisode,
      overview: 'A sudden storm hits the camp.',
    }
    render(
      <EpisodeRow
        episode={epWithOverview}
        onToggle={vi.fn()}
        unwatchedUpToIds={[42]}
        onMarkUpToHere={vi.fn()}
      />
    )

    fireEvent.click(screen.getByText('E5'))

    const overview = screen.getByText('A sudden storm hits the camp.')
    const markBtn = screen.getByRole('button', { name: 'Mark up to here (1)' })
    expect(overview.compareDocumentPosition(markBtn) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it('hides Mark up to here and does not expand an overview-less row when unwatchedUpToIds is empty', () => {
    const onMarkUpToHere = vi.fn()
    const { container } = render(
      <EpisodeRow
        episode={mockEpisode}
        onToggle={vi.fn()}
        unwatchedUpToIds={[]}
        onMarkUpToHere={onMarkUpToHere}
      />
    )

    fireEvent.click(screen.getByText('E5'))

    expect(screen.queryByRole('button', { name: /Mark up to here/i })).toBeNull()
    expect(container.querySelector('[class*="overviewPanel"]')).toBeNull()
  })

  it('invokes onMarkUpToHere with unwatchedUpToIds without firing onToggle and guards duplicate submits', async () => {
    let resolveMark: (() => void) | undefined
    const pending = new Promise<void>(resolve => {
      resolveMark = resolve
    })
    const onToggle = vi.fn()
    const onMarkUpToHere = vi.fn(() => pending)

    render(
      <EpisodeRow
        episode={mockEpisode}
        onToggle={onToggle}
        unwatchedUpToIds={[12, 42]}
        onMarkUpToHere={onMarkUpToHere}
      />
    )

    fireEvent.click(screen.getByText('E5'))
    const markBtn = screen.getByRole('button', { name: 'Mark up to here (2)' }) as HTMLButtonElement

    fireEvent.click(markBtn)
    expect(markBtn.disabled).toBe(true)
    fireEvent.click(markBtn)

    expect(onMarkUpToHere).toHaveBeenCalledTimes(1)
    expect(onMarkUpToHere).toHaveBeenCalledWith([12, 42])
    expect(onToggle).not.toHaveBeenCalled()

    resolveMark?.()
    await waitFor(() => {
      expect(markBtn.disabled).toBe(false)
    })
  })

  it('isolates touch pointer events on the expanded button and panel from swipe onToggle and haptic', () => {
    const onToggle = vi.fn()
    const onMarkUpToHere = vi.fn()
    const { container } = render(
      <EpisodeRow
        episode={{ ...mockEpisode, overview: 'Storm clouds gather.' }}
        onToggle={onToggle}
        unwatchedUpToIds={[42]}
        onMarkUpToHere={onMarkUpToHere}
      />
    )

    fireEvent.click(screen.getByText('E5'))
    const markBtn = screen.getByRole('button', { name: 'Mark up to here (1)' })
    const overviewPanel = container.querySelector('[class*="overviewPanel"]') as HTMLElement

    fireEvent.pointerDown(markBtn, { pointerId: 2, pointerType: 'touch', clientX: 20, clientY: 100 })
    fireEvent.pointerMove(markBtn, { pointerId: 2, pointerType: 'touch', clientX: 140, clientY: 100 })
    fireEvent.pointerUp(markBtn, { pointerId: 2, pointerType: 'touch' })

    fireEvent.pointerDown(overviewPanel, { pointerId: 3, pointerType: 'touch', clientX: 20, clientY: 100 })
    fireEvent.pointerMove(overviewPanel, { pointerId: 3, pointerType: 'touch', clientX: 140, clientY: 100 })
    fireEvent.pointerUp(overviewPanel, { pointerId: 3, pointerType: 'touch' })

    expect(hapticModule.haptic).not.toHaveBeenCalled()
    expect(onToggle).not.toHaveBeenCalled()
  })

  it('gates expansion and Mark up to here behind spoilerShield until revealed on second click', () => {
    const epWithOverview: Episode = {
      ...mockEpisode,
      overview: 'Major plot twist revealed.',
    }
    const { container } = render(
      <EpisodeRow
        episode={epWithOverview}
        onToggle={vi.fn()}
        spoilerShield
        unwatchedUpToIds={[12, 42]}
        onMarkUpToHere={vi.fn()}
      />
    )

    const titleBefore = screen.getByText('— The Great Expedition')
    expect(titleBefore.className).toContain('spoilerBlur')
    expect(container.querySelector('[class*="overviewPanel"]')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Mark up to here (2)' })).toBeNull()

    // First click reveals title without expanding panel or showing button
    fireEvent.click(screen.getByText('E5'))
    expect(screen.getByText('— The Great Expedition').className).not.toContain('spoilerBlur')
    expect(container.querySelector('[class*="overviewPanel"]')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Mark up to here (2)' })).toBeNull()

    // Second click expands panel and shows overview + button
    fireEvent.click(screen.getByText('E5'))
    expect(screen.getByText('Major plot twist revealed.')).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Mark up to here (2)' })).toBeTruthy()
  })

  it('supports keyboard focus and Enter/Space activation on .info to reach Mark up to here', () => {
    const onToggle = vi.fn()
    render(
      <EpisodeRow
        episode={mockEpisode}
        onToggle={onToggle}
        unwatchedUpToIds={[10, 42]}
        onMarkUpToHere={vi.fn()}
      />
    )

    const info = screen.getByText('E5').closest('[class*="info"]') as HTMLElement
    expect(info.getAttribute('role')).toBe('button')
    expect(info.getAttribute('tabindex')).toBe('0')
    expect(info.getAttribute('aria-expanded')).toBe('false')

    const enterEvent = new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true })
    info.dispatchEvent(enterEvent)
    expect(enterEvent.defaultPrevented).toBe(true)

    return waitFor(() => {
      expect(info.getAttribute('aria-expanded')).toBe('true')
      expect(screen.getByRole('button', { name: 'Mark up to here (2)' })).toBeTruthy()
    }).then(async () => {
      const spaceEvent = new KeyboardEvent('keydown', { key: ' ', bubbles: true, cancelable: true })
      info.dispatchEvent(spaceEvent)
      expect(spaceEvent.defaultPrevented).toBe(true)

      await waitFor(() => {
        expect(info.getAttribute('aria-expanded')).toBe('false')
        expect(screen.queryByRole('button', { name: 'Mark up to here (2)' })).toBeNull()
      })
      expect(onToggle).not.toHaveBeenCalled()
    })
  })

  it('keeps non-interactive .info unfocusable when row has no details or catch-up IDs', () => {
    const { container } = render(
      <EpisodeRow
        episode={mockEpisode}
        onToggle={vi.fn()}
        unwatchedUpToIds={[]}
        onMarkUpToHere={vi.fn()}
      />
    )

    const info = screen.getByText('E5').closest('[class*="info"]') as HTMLElement
    expect(info.getAttribute('role')).toBeNull()
    expect(info.getAttribute('tabindex')).toBeNull()
    expect(info.getAttribute('aria-expanded')).toBeNull()

    fireEvent.keyDown(info, { key: 'Enter' })
    fireEvent.keyDown(info, { key: ' ' })
    expect(container.querySelector('[class*="overviewPanel"]')).toBeNull()
  })

  it('exposes keyboard reveal before aria-expanded when spoilerShield is active', async () => {
    const { container } = render(
      <EpisodeRow
        episode={{ ...mockEpisode, overview: 'Hidden finale plot.' }}
        onToggle={vi.fn()}
        spoilerShield
        unwatchedUpToIds={[10, 42]}
        onMarkUpToHere={vi.fn()}
      />
    )

    const info = screen.getByText('E5').closest('[class*="info"]') as HTMLElement
    expect(info.getAttribute('role')).toBe('button')
    expect(info.getAttribute('tabindex')).toBe('0')
    expect(info.getAttribute('aria-expanded')).toBeNull()

    fireEvent.keyDown(info, { key: 'Enter' })
    await waitFor(() => {
      expect(screen.getByText('— The Great Expedition').className).not.toContain('spoilerBlur')
      expect(info.getAttribute('aria-expanded')).toBe('false')
    })
    expect(container.querySelector('[class*="overviewPanel"]')).toBeNull()

    fireEvent.keyDown(info, { key: ' ' })
    await waitFor(() => {
      expect(info.getAttribute('aria-expanded')).toBe('true')
      expect(screen.getByText('Hidden finale plot.')).toBeTruthy()
      expect(screen.getByRole('button', { name: 'Mark up to here (2)' })).toBeTruthy()
    })
  })
})
