import { render, screen, waitFor, fireEvent, cleanup } from '@testing-library/preact'
import { vi, describe, it, expect, beforeEach, afterEach } from 'vitest'
import { AdminNotifications } from './AdminNotifications'
import { apiFetch } from '../api'
import { setLocale } from '../i18n'

vi.mock('../api', () => ({
  apiFetch: vi.fn(),
}))

vi.mock('preact-router', () => ({
  route: vi.fn(),
}))

describe('AdminNotifications Page', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    localStorage.clear()
    setLocale('en')
  })

  afterEach(() => {
    cleanup()
  })

  const mockNotifPrefs = {
    notif_rating_prompt: true,
    notif_dead_task: false,
    notif_series_ended: true,
    notif_series_cancelled: true,
  }

  const mockSysSettings = {
    vapid_public_key: 'BMockPublicKey1234567890abcdef',
    vapid_subject: 'mailto:admin@trackarr.local',
    vapid_configured: true,
  }

  it('renders VAPID settings and notification triggers on nominal load', async () => {
    vi.mocked(apiFetch).mockImplementation(async (url: string) => {
      if (url === '/admin/notifications') return mockNotifPrefs
      if (url === '/admin/system-settings') return mockSysSettings
      return {}
    })

    render(<AdminNotifications />)

    await waitFor(() => {
      expect(screen.getByText('Notifications')).toBeTruthy()
    })

    expect(screen.getByText(/Web Push Notifications \(VAPID\)/)).toBeTruthy()
    expect(screen.getByText('Auto-configured')).toBeTruthy()
    expect(screen.getByDisplayValue('BMockPublicKey1234567890abcdef')).toBeTruthy()
    expect(screen.getByDisplayValue('mailto:admin@trackarr.local')).toBeTruthy()
    expect(screen.getByText(/Notification Triggers/)).toBeTruthy()
    expect(screen.getByText('Rating reminder')).toBeTruthy()
    expect(screen.getByText('Failed task')).toBeTruthy()
    expect(screen.getByText('Series ended')).toBeTruthy()
    expect(screen.getByText('Series cancelled')).toBeTruthy()
  })

  it('toggles a notification preference and calls PUT /admin/notifications', async () => {
    vi.mocked(apiFetch).mockImplementation(async (url: string) => {
      if (url === '/admin/notifications') return mockNotifPrefs
      if (url === '/admin/system-settings') return mockSysSettings
      return {}
    })

    render(<AdminNotifications />)

    await waitFor(() => {
      expect(screen.getByText('Failed task')).toBeTruthy()
    })

    const switchBtn = screen.getByRole('switch', { name: /Failed task/i })
    expect(switchBtn.getAttribute('aria-checked')).toBe('false')

    fireEvent.click(switchBtn)

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/admin/notifications', {
        method: 'PUT',
        body: JSON.stringify({ notif_dead_task: true }),
      })
    })
  })

  it('regenerates VAPID keys upon clicking Regenerate Keys', async () => {
    vi.mocked(apiFetch).mockImplementation(async (url: string) => {
      if (url === '/admin/notifications') return mockNotifPrefs
      if (url === '/admin/system-settings') return mockSysSettings
      if (url === '/admin/system-settings/vapid/generate') {
        return {
          ok: true,
          vapid_public_key: 'BNewGeneratedKey999999',
          vapid_subject: 'mailto:admin@trackarr.local',
          message: 'New keys generated',
        }
      }
      return {}
    })

    render(<AdminNotifications />)

    await waitFor(() => {
      expect(screen.getByText('⚡ Regenerate Keys')).toBeTruthy()
    })

    const regenBtn = screen.getByText('⚡ Regenerate Keys')
    fireEvent.click(regenBtn)

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/admin/system-settings/vapid/generate', expect.any(Object))
    })

    await waitFor(() => {
      expect(screen.getByDisplayValue('BNewGeneratedKey999999')).toBeTruthy()
      expect(screen.getByText('New keys generated')).toBeTruthy()
    })
  })

  it('saves VAPID subject and settings on Save Settings click', async () => {
    vi.mocked(apiFetch).mockImplementation(async (url: string) => {
      if (url === '/admin/notifications') return mockNotifPrefs
      if (url === '/admin/system-settings') return mockSysSettings
      return {}
    })

    render(<AdminNotifications />)

    await waitFor(() => {
      expect(screen.getByDisplayValue('mailto:admin@trackarr.local')).toBeTruthy()
    })

    const subjectInput = screen.getByDisplayValue('mailto:admin@trackarr.local')
    fireEvent.input(subjectInput, { target: { value: 'mailto:newcontact@example.com' } })

    const saveBtn = screen.getByRole('button', { name: /Save Settings/i })
    fireEvent.click(saveBtn)

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/admin/system-settings', {
        method: 'PUT',
        body: JSON.stringify({
          vapid_public_key: 'BMockPublicKey1234567890abcdef',
          vapid_subject: 'mailto:newcontact@example.com',
        }),
      })
    })

    await waitFor(() => {
      expect(screen.getByText('Notification settings saved successfully!')).toBeTruthy()
    })
  })

  it('displays error message when saving VAPID settings fails', async () => {
    vi.mocked(apiFetch).mockImplementation(async (url: string, opts?: { method?: string }) => {
      if (url === '/admin/notifications') return mockNotifPrefs
      if (url === '/admin/system-settings' && !opts?.method) return mockSysSettings
      if (url === '/admin/system-settings' && opts?.method === 'PUT') {
        throw new Error('Network connection failed')
      }
      return {}
    })

    render(<AdminNotifications />)

    await waitFor(() => {
      expect(screen.getByDisplayValue('mailto:admin@trackarr.local')).toBeTruthy()
    })

    const saveBtn = screen.getByRole('button', { name: /Save Settings/i })
    fireEvent.click(saveBtn)

    await waitFor(() => {
      expect(screen.getByText('Network connection failed')).toBeTruthy()
    })
  })

  it('expands External Channels in priority order, toggles ntfy, and sends per-channel test', async () => {
    vi.mocked(apiFetch).mockImplementation(async (url: string, opts?: RequestInit) => {
      if (url === '/admin/notifications') return mockNotifPrefs
      if (url === '/admin/system-settings' && !opts?.method) {
        return {
          ...mockSysSettings,
          notif_ntfy_enabled: false,
          notif_ntfy_url: 'http://192.168.1.50:8085',
          notif_ntfy_topic: 'trackarr',
          notif_ntfy_token: '••••••••9999',
        }
      }
      if (url === '/admin/notifications/test') {
        return { ok: true, message: 'Test notification (ntfy) succeeded!' }
      }
      return {}
    })

    render(<AdminNotifications />)

    const collapseBtn = await screen.findByRole('button', { name: /External Channels/i })
    expect(collapseBtn.getAttribute('aria-expanded')).toBe('false')
    fireEvent.click(collapseBtn)
    expect(collapseBtn.getAttribute('aria-expanded')).toBe('true')

    // Priority order: ntfy first (with Primary badge), then Generic JSON Webhook, Discord, Gotify, Telegram
    const headings = screen.getAllByRole('heading', { level: 3 }).map((h) => h.textContent)
    expect(headings).toEqual(['ntfy', 'Generic JSON Webhook', 'Discord', 'Gotify', 'Telegram'])
    expect(screen.getByText('Primary')).toBeTruthy()

    // Toggle ntfy switch
    const ntfySwitch = screen.getByRole('switch', { name: 'ntfy' })
    fireEvent.click(ntfySwitch)
    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/admin/system-settings', {
        method: 'PUT',
        body: JSON.stringify({ notif_ntfy_enabled: 'true' }),
      })
    })

    // Click Send Test on ntfy
    const ntfyTestBtn = screen.getByRole('button', { name: 'Send Test ntfy' })
    fireEvent.click(ntfyTestBtn)
    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/admin/notifications/test', expect.objectContaining({
        method: 'POST',
      }))
      expect(screen.getByText(/Test notification \(ntfy\) succeeded!/)).toBeTruthy()
    })
  })

  it('persists modified external channel fields on Save Settings and displays test error feedback', async () => {
    vi.mocked(apiFetch).mockImplementation(async (url: string, opts?: RequestInit) => {
      if (url === '/admin/notifications') return mockNotifPrefs
      if (url === '/admin/system-settings' && !opts?.method) {
        return {
          ...mockSysSettings,
          notif_ntfy_enabled: true,
          notif_ntfy_url: 'http://192.168.1.50:8085',
          notif_ntfy_topic: 'trackarr',
          notif_ntfy_token: '••••••••9999',
        }
      }
      if (url === '/admin/notifications/test') {
        const body = JSON.parse(String(opts?.body || '{}')) as { channel?: string }
        if (body.channel === 'webpush') {
          return { ok: true, message: 'Test notification (Web Push) succeeded!' }
        }
        return { ok: false, error: 'ntfy: HTTP 403' }
      }
      return {}
    })

    render(<AdminNotifications />)

    // Test Web Push Send Test
    const webpushTestBtn = await screen.findByRole('button', { name: 'Send Test Web Push' })
    fireEvent.click(webpushTestBtn)
    await waitFor(() => {
      expect(screen.getByText(/Test notification \(Web Push\) succeeded!/)).toBeTruthy()
    })

    // Expand External Channels and check failure feedback on ntfy test
    fireEvent.click(screen.getByRole('button', { name: /External Channels/i }))
    fireEvent.click(screen.getByRole('button', { name: 'Send Test ntfy' }))
    await waitFor(() => {
      expect(screen.getByText(/ntfy: HTTP 403/)).toBeTruthy()
    })

    // Modify ntfy topic and save settings -> payload must include external channel fields
    const topicInput = screen.getByDisplayValue('trackarr')
    fireEvent.input(topicInput, { target: { value: 'movies-alerts' } })
    fireEvent.click(screen.getByRole('button', { name: /Save Settings/i }))

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/admin/system-settings', {
        method: 'PUT',
        body: expect.stringContaining('"notif_ntfy_topic":"movies-alerts"'),
      })
    })
  })

  it('renders Quiet Hours defaults, toggles switches, and saves Quiet Hours window', async () => {
    vi.mocked(apiFetch).mockImplementation(async (url: string, opts?: RequestInit) => {
      if (url === '/admin/notifications') return mockNotifPrefs
      if (url === '/admin/system-settings' && !opts?.method) return mockSysSettings
      return {}
    })

    render(<AdminNotifications />)

    expect(await screen.findByText('Quiet Hours')).toBeTruthy()
    expect(screen.getByText(/server local timezone/i)).toBeTruthy()

    const quietSwitch = screen.getByRole('switch', { name: 'Enable Quiet Hours' })
    const digestSwitch = screen.getByRole('switch', { name: 'Send morning digest' })
    const startInput = screen.getByLabelText('Start time') as HTMLInputElement
    const endInput = screen.getByLabelText('End time') as HTMLInputElement

    expect(quietSwitch.getAttribute('aria-checked')).toBe('false')
    expect(digestSwitch.getAttribute('aria-checked')).toBe('true')
    expect(startInput.value).toBe('23:00')
    expect(endInput.value).toBe('08:00')

    fireEvent.click(quietSwitch)
    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/admin/system-settings', {
        method: 'PUT',
        body: JSON.stringify({ notif_quiet_enabled: 'true' }),
      })
    })
    expect(quietSwitch.getAttribute('aria-checked')).toBe('true')

    fireEvent.click(digestSwitch)
    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/admin/system-settings', {
        method: 'PUT',
        body: JSON.stringify({ notif_morning_digest: 'false' }),
      })
    })
    expect(digestSwitch.getAttribute('aria-checked')).toBe('false')

    fireEvent.input(startInput, { target: { value: '22:30' } })
    fireEvent.input(endInput, { target: { value: '07:15' } })
    fireEvent.click(screen.getByRole('button', { name: /Save Settings/i }))

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith('/admin/system-settings', {
        method: 'PUT',
        body: JSON.stringify({
          vapid_public_key: 'BMockPublicKey1234567890abcdef',
          vapid_subject: 'mailto:admin@trackarr.local',
          notif_quiet_enabled: 'true',
          notif_quiet_start: '22:30',
          notif_quiet_end: '07:15',
          notif_morning_digest: 'false',
        }),
      })
    })
  })

  it('reverts Quiet Hours toggle and shows error banner on failed update', async () => {
    vi.mocked(apiFetch).mockImplementation(async (url: string, opts?: RequestInit) => {
      if (url === '/admin/notifications') return mockNotifPrefs
      if (url === '/admin/system-settings' && !opts?.method) {
        return {
          ...mockSysSettings,
          notif_quiet_enabled: true,
          notif_quiet_start: '22:00',
          notif_quiet_end: '07:00',
          notif_morning_digest: false,
        }
      }
      if (url === '/admin/system-settings' && opts?.method === 'PUT') {
        throw new Error('Invalid quiet hours time')
      }
      return {}
    })

    render(<AdminNotifications />)

    const quietSwitch = await screen.findByRole('switch', { name: 'Enable Quiet Hours' })
    expect(quietSwitch.getAttribute('aria-checked')).toBe('true')
    expect((screen.getByRole('switch', { name: 'Send morning digest' })).getAttribute('aria-checked')).toBe('false')
    expect((screen.getByLabelText('Start time') as HTMLInputElement).value).toBe('22:00')
    expect((screen.getByLabelText('End time') as HTMLInputElement).value).toBe('07:00')

    fireEvent.click(quietSwitch)
    await waitFor(() => {
      expect(screen.getByText('Invalid quiet hours time')).toBeTruthy()
    })
    expect(quietSwitch.getAttribute('aria-checked')).toBe('true')
  })
})
