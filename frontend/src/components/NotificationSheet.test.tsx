import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, cleanup } from '@testing-library/preact'
import { route } from 'preact-router'
import { NotificationSheet, isSafeInternalURL } from './NotificationSheet'
import { NotificationBell } from './NotificationBell'
import { setLocale } from '../i18n'
import type { NotificationLogItem } from '../types'

vi.mock('preact-router', () => ({
  route: vi.fn(),
}))

const baseItem = (overrides: Partial<NotificationLogItem> = {}): NotificationLogItem => ({
  id: 1,
  event: 'media_downloaded',
  title: 'Dune Ready',
  body: 'Now available in library',
  url: '/title/42',
  status: 'sent',
  deferred: false,
  read_at: null,
  created_at: '2026-12-26T10:15:00Z',
  ...overrides,
})

describe('isSafeInternalURL', () => {
  it('accepts safe relative paths and rejects unsafe schemes, protocol-relative, and control characters', () => {
    expect(isSafeInternalURL('/')).toBe(true)
    expect(isSafeInternalURL('/title/42')).toBe(true)
    expect(isSafeInternalURL('/admin/tasks?tab=dead')).toBe(true)

    expect(isSafeInternalURL('')).toBe(false)
    expect(isSafeInternalURL(null)).toBe(false)
    expect(isSafeInternalURL('javascript:alert(1)')).toBe(false)
    expect(isSafeInternalURL('data:text/html,<script>alert(1)</script>')).toBe(false)
    expect(isSafeInternalURL('//evil.com/phish')).toBe(false)
    expect(isSafeInternalURL('/\\evil.com')).toBe(false)
    expect(isSafeInternalURL('https://evil.com')).toBe(false)
    expect(isSafeInternalURL('/title/42\r\nX-Injected: 1')).toBe(false)
    expect(isSafeInternalURL('/title/42\tfoo')).toBe(false)
  })
})

describe('NotificationBell', () => {
  beforeEach(() => {
    setLocale('en')
  })

  afterEach(() => {
    cleanup()
  })

  it('hides badge at zero, displays exact count, caps at 99+, and includes count in aria-label', () => {
    const onClick = vi.fn()
    const { rerender } = render(<NotificationBell variant="header" unreadCount={0} onClick={onClick} />)
    expect(screen.getByRole('button', { name: 'Notifications (0 unread)' })).toBeTruthy()
    expect(screen.queryByText('0')).toBeNull()

    rerender(<NotificationBell variant="header" unreadCount={5} onClick={onClick} />)
    expect(screen.getByRole('button', { name: 'Notifications (5 unread)' })).toBeTruthy()
    expect(screen.getByText('5')).toBeTruthy()

    rerender(<NotificationBell variant="sidebar" unreadCount={120} collapsed={true} onClick={onClick} />)
    expect(screen.getByRole('button', { name: 'Notifications (120 unread)' })).toBeTruthy()
    expect(screen.getByText('99+')).toBeTruthy()

    fireEvent.click(screen.getByRole('button', { name: 'Notifications (120 unread)' }))
    expect(onClick).toHaveBeenCalledTimes(1)
  })

  it('shows label when sidebar bell is expanded', () => {
    render(<NotificationBell variant="sidebar" unreadCount={3} collapsed={false} onClick={vi.fn()} />)
    expect(screen.getByText('Notifications')).toBeTruthy()
    expect(screen.getByText('3')).toBeTruthy()
  })
})

describe('NotificationSheet', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    setLocale('en')
  })

  afterEach(() => {
    cleanup()
  })

  it('renders loading state when loading with no items', () => {
    render(
      <NotificationSheet
        open={true}
        onClose={vi.fn()}
        items={[]}
        unreadCount={0}
        loading={true}
        error={null}
        markingAll={false}
        onRefresh={vi.fn()}
        onMarkRead={vi.fn()}
        onMarkAllRead={vi.fn()}
      />
    )
    expect(screen.getByRole('status').textContent).toContain('Loading')
  })

  it('renders error banner with retry action', () => {
    const onRefresh = vi.fn()
    render(
      <NotificationSheet
        open={true}
        onClose={vi.fn()}
        items={[]}
        unreadCount={0}
        loading={false}
        error="Database unavailable"
        markingAll={false}
        onRefresh={onRefresh}
        onMarkRead={vi.fn()}
        onMarkAllRead={vi.fn()}
      />
    )
    expect(screen.getByRole('alert').textContent).toContain('Database unavailable')
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(onRefresh).toHaveBeenCalledTimes(1)
  })

  it('renders empty state and disables Mark all read when unreadCount is 0', () => {
    const onMarkAllRead = vi.fn()
    render(
      <NotificationSheet
        open={true}
        onClose={vi.fn()}
        items={[]}
        unreadCount={0}
        loading={false}
        error={null}
        markingAll={false}
        onRefresh={vi.fn()}
        onMarkRead={vi.fn()}
        onMarkAllRead={onMarkAllRead}
      />
    )
    expect(screen.getByText('All caught up')).toBeTruthy()
    const markAllBtn = screen.getByRole('button', { name: 'Mark all read' }) as HTMLButtonElement
    expect(markAllBtn.disabled).toBe(true)
    fireEvent.click(markAllBtn)
    expect(onMarkAllRead).not.toHaveBeenCalled()
  })

  it('marks safe item read, closes sheet, navigates with route(), and renders status badges', () => {
    const onClose = vi.fn()
    const onMarkRead = vi.fn()
    const onMarkAllRead = vi.fn()

    render(
      <NotificationSheet
        open={true}
        onClose={onClose}
        items={[
          baseItem({ id: 10, url: '/title/42', status: 'sent', deferred: false, read_at: null }),
          baseItem({ id: 11, title: 'Overnight alert', url: '/title/99', status: 'deferred', deferred: true, read_at: '2026-12-26T10:20:00Z' }),
          baseItem({ id: 12, title: 'Failed push', url: '', status: 'failed', deferred: false, read_at: '2026-12-26T10:25:00Z' }),
          baseItem({ id: 13, title: 'No channel', url: '', status: 'skipped', deferred: false, read_at: '2026-12-26T10:30:00Z' }),
        ]}
        unreadCount={1}
        loading={false}
        error={null}
        markingAll={false}
        onRefresh={vi.fn()}
        onMarkRead={onMarkRead}
        onMarkAllRead={onMarkAllRead}
      />
    )

    expect(screen.getByText('1 unread')).toBeTruthy()
    expect(screen.getByText('Sent')).toBeTruthy()
    expect(screen.getByText('Deferred')).toBeTruthy()
    expect(screen.getByText('Failed')).toBeTruthy()
    expect(screen.getByText('Skipped')).toBeTruthy()

    const markAllBtn = screen.getByRole('button', { name: 'Mark all read' }) as HTMLButtonElement
    expect(markAllBtn.disabled).toBe(false)
    fireEvent.click(markAllBtn)
    expect(onMarkAllRead).toHaveBeenCalledTimes(1)

    fireEvent.click(screen.getByText('Dune Ready'))
    expect(onMarkRead).toHaveBeenCalledWith(10)
    expect(onClose).toHaveBeenCalledTimes(1)
    expect(route).toHaveBeenCalledWith('/title/42')
  })

  it('never navigates or renders anchors for unsafe URLs and escapes HTML content', () => {
    const onClose = vi.fn()
    const onMarkRead = vi.fn()

    const { container } = render(
      <NotificationSheet
        open={true}
        onClose={onClose}
        items={[
          baseItem({ id: 20, title: '<script>xss()</script>', url: 'javascript:alert(1)', read_at: null }),
          baseItem({ id: 21, title: 'Protocol relative', url: '//evil.com', read_at: '2026-12-26T10:00:00Z' }),
        ]}
        unreadCount={1}
        loading={false}
        error={null}
        markingAll={false}
        onRefresh={vi.fn()}
        onMarkRead={onMarkRead}
        onMarkAllRead={vi.fn()}
      />
    )

    expect(container.querySelector('a')).toBeNull()
    expect(container.querySelector('script')).toBeNull()
    expect(screen.getByText('<script>xss()</script>')).toBeTruthy()

    fireEvent.click(screen.getByText('<script>xss()</script>'))
    expect(onMarkRead).toHaveBeenCalledWith(20)
    expect(onClose).not.toHaveBeenCalled()
    expect(route).not.toHaveBeenCalled()

    // Already-read unsafe item is non-interactive (not a button or link)
    expect(screen.getByText('Protocol relative').closest('button')).toBeNull()
  })

  it('disables Mark all read while markingAll is in flight', () => {
    render(
      <NotificationSheet
        open={true}
        onClose={vi.fn()}
        items={[baseItem()]}
        unreadCount={1}
        loading={false}
        error={null}
        markingAll={true}
        onRefresh={vi.fn()}
        onMarkRead={vi.fn()}
        onMarkAllRead={vi.fn()}
      />
    )
    const markAllBtn = screen.getByRole('button', { name: 'Mark all read' }) as HTMLButtonElement
    expect(markAllBtn.disabled).toBe(true)
  })
})
