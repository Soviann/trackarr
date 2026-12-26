import type { JSX } from 'preact'
import { useState, useEffect } from 'preact/hooks'
import { useApi } from '../hooks/useApi'
import { apiFetch } from '../api'
import { PullToRefresh } from '../components/PullToRefresh'
import { AdminHeader } from '../components/AdminHeader'
import { useTranslation } from '../i18n'
import s from './AdminNotifications.module.css'

interface NotifPrefs {
  notif_rating_prompt: boolean
  notif_dead_task: boolean
  notif_series_ended: boolean
  notif_series_cancelled: boolean
  notif_media_downloaded: boolean
}

interface SystemNotifSettingsResponse {
  vapid_public_key: string
  vapid_subject: string
  vapid_configured: boolean
  notif_public_url?: string
  notif_ntfy_enabled?: boolean
  notif_ntfy_url?: string
  notif_ntfy_topic?: string
  notif_ntfy_token?: string
  notif_ntfy_configured?: boolean
  notif_webhook_enabled?: boolean
  notif_webhook_url?: string
  notif_webhook_secret?: string
  notif_webhook_configured?: boolean
  notif_discord_enabled?: boolean
  notif_discord_webhook_url?: string
  notif_discord_configured?: boolean
  notif_gotify_enabled?: boolean
  notif_gotify_url?: string
  notif_gotify_token?: string
  notif_gotify_configured?: boolean
  notif_telegram_enabled?: boolean
  notif_telegram_bot_token?: string
  notif_telegram_chat_id?: string
  notif_telegram_configured?: boolean
  notif_quiet_enabled?: boolean
  notif_quiet_start?: string
  notif_quiet_end?: string
  notif_morning_digest?: boolean
}

interface QuietHoursState {
  notif_quiet_enabled: boolean
  notif_quiet_start: string
  notif_quiet_end: string
  notif_morning_digest: boolean
}

const DEFAULT_QUIET_STATE: QuietHoursState = {
  notif_quiet_enabled: false,
  notif_quiet_start: '23:00',
  notif_quiet_end: '08:00',
  notif_morning_digest: true,
}

interface ExternalChannelState {
  notif_public_url: string
  notif_ntfy_enabled: boolean
  notif_ntfy_url: string
  notif_ntfy_topic: string
  notif_ntfy_token: string
  notif_webhook_enabled: boolean
  notif_webhook_url: string
  notif_webhook_secret: string
  notif_discord_enabled: boolean
  notif_discord_webhook_url: string
  notif_gotify_enabled: boolean
  notif_gotify_url: string
  notif_gotify_token: string
  notif_telegram_enabled: boolean
  notif_telegram_bot_token: string
  notif_telegram_chat_id: string
}

type ChannelId = 'webpush' | 'ntfy' | 'webhook' | 'discord' | 'gotify' | 'telegram'

interface ChannelTestResult {
  loading: boolean
  ok?: boolean
  message?: string
}

const DEFAULT_EXTERNAL_STATE: ExternalChannelState = {
  notif_public_url: '',
  notif_ntfy_enabled: false,
  notif_ntfy_url: '',
  notif_ntfy_topic: '',
  notif_ntfy_token: '',
  notif_webhook_enabled: false,
  notif_webhook_url: '',
  notif_webhook_secret: '',
  notif_discord_enabled: false,
  notif_discord_webhook_url: '',
  notif_gotify_enabled: false,
  notif_gotify_url: '',
  notif_gotify_token: '',
  notif_telegram_enabled: false,
  notif_telegram_bot_token: '',
  notif_telegram_chat_id: '',
}

export function AdminNotifications({ path: _path }: { path?: string }): JSX.Element {
  const { t } = useTranslation()
  const { data: fetchedPrefs, mutate: refetchPrefs } = useApi<NotifPrefs>('/admin/notifications')
  const { data: fetchedSys, mutate: refetchSys } = useApi<SystemNotifSettingsResponse>('/admin/system-settings')

  const [prefs, setPrefs] = useState<NotifPrefs | null>(null)
  const [vapidPublicKey, setVapidPublicKey] = useState('')
  const [vapidSubject, setVapidSubject] = useState('')
  const [vapidConfigured, setVapidConfigured] = useState(false)

  const [external, setExternal] = useState<ExternalChannelState>(DEFAULT_EXTERNAL_STATE)
  const [externalDirty, setExternalDirty] = useState(false)
  const [externalOpen, setExternalOpen] = useState(false)
  const [quiet, setQuiet] = useState<QuietHoursState>(DEFAULT_QUIET_STATE)
  const [quietDirty, setQuietDirty] = useState(false)
  const [testResults, setTestResults] = useState<Partial<Record<ChannelId, ChannelTestResult>>>({})

  const [saving, setSaving] = useState(false)
  const [generating, setGenerating] = useState(false)
  const [copiedKey, setCopiedKey] = useState(false)
  const [successMsg, setSuccessMsg] = useState<string | null>(null)
  const [errorMsg, setErrorMsg] = useState<string | null>(null)

  useEffect(() => {
    if (fetchedPrefs) {
      setPrefs(fetchedPrefs)
    }
  }, [fetchedPrefs])

  useEffect(() => {
    if (fetchedSys) {
      setVapidPublicKey(fetchedSys.vapid_public_key || '')
      setVapidSubject(fetchedSys.vapid_subject || '')
      setVapidConfigured(Boolean(fetchedSys.vapid_configured))
      setExternal({
        notif_public_url: fetchedSys.notif_public_url || '',
        notif_ntfy_enabled: Boolean(fetchedSys.notif_ntfy_enabled),
        notif_ntfy_url: fetchedSys.notif_ntfy_url || '',
        notif_ntfy_topic: fetchedSys.notif_ntfy_topic || '',
        notif_ntfy_token: fetchedSys.notif_ntfy_token || '',
        notif_webhook_enabled: Boolean(fetchedSys.notif_webhook_enabled),
        notif_webhook_url: fetchedSys.notif_webhook_url || '',
        notif_webhook_secret: fetchedSys.notif_webhook_secret || '',
        notif_discord_enabled: Boolean(fetchedSys.notif_discord_enabled),
        notif_discord_webhook_url: fetchedSys.notif_discord_webhook_url || '',
        notif_gotify_enabled: Boolean(fetchedSys.notif_gotify_enabled),
        notif_gotify_url: fetchedSys.notif_gotify_url || '',
        notif_gotify_token: fetchedSys.notif_gotify_token || '',
        notif_telegram_enabled: Boolean(fetchedSys.notif_telegram_enabled),
        notif_telegram_bot_token: fetchedSys.notif_telegram_bot_token || '',
        notif_telegram_chat_id: fetchedSys.notif_telegram_chat_id || '',
      })
      setExternalDirty(false)
      setQuiet({
        notif_quiet_enabled: Boolean(fetchedSys.notif_quiet_enabled),
        notif_quiet_start: fetchedSys.notif_quiet_start || DEFAULT_QUIET_STATE.notif_quiet_start,
        notif_quiet_end: fetchedSys.notif_quiet_end || DEFAULT_QUIET_STATE.notif_quiet_end,
        notif_morning_digest: fetchedSys.notif_morning_digest !== false,
      })
      setQuietDirty(false)
    }
  }, [fetchedSys])

  const handleRefresh = async () => {
    await Promise.all([refetchPrefs(), refetchSys()])
  }

  const toggle = async (key: keyof NotifPrefs) => {
    if (!prefs || saving) return
    const updated = { ...prefs, [key]: !prefs[key] }
    setPrefs(updated)
    setSaving(true)
    setErrorMsg(null)
    try {
      await apiFetch('/admin/notifications', {
        method: 'PUT',
        body: JSON.stringify({ [key]: updated[key] }),
      })
    } catch (err: unknown) {
      setErrorMsg(err instanceof Error ? err.message : String(err))
      setPrefs(prefs)
    } finally {
      setSaving(false)
    }
  }

  const updateExternalField = <K extends keyof ExternalChannelState>(key: K, value: ExternalChannelState[K]) => {
    setExternal((prev) => ({ ...prev, [key]: value }))
    setExternalDirty(true)
  }

  const updateQuietField = <K extends keyof QuietHoursState>(key: K, value: QuietHoursState[K]) => {
    setQuiet((prev) => ({ ...prev, [key]: value }))
    setQuietDirty(true)
  }

  const toggleQuietSetting = async (key: 'notif_quiet_enabled' | 'notif_morning_digest') => {
    if (saving) return
    const prevVal = quiet[key]
    const nextVal = !prevVal
    setQuiet((prev) => ({ ...prev, [key]: nextVal }))
    setSaving(true)
    setErrorMsg(null)
    try {
      await apiFetch('/admin/system-settings', {
        method: 'PUT',
        body: JSON.stringify({ [key]: nextVal ? 'true' : 'false' }),
      })
    } catch (err: unknown) {
      setErrorMsg(err instanceof Error ? err.message : String(err))
      setQuiet((prev) => ({ ...prev, [key]: prevVal }))
    } finally {
      setSaving(false)
    }
  }

  const toggleExternalChannel = async (
    key: 'notif_ntfy_enabled' | 'notif_webhook_enabled' | 'notif_discord_enabled' | 'notif_gotify_enabled' | 'notif_telegram_enabled'
  ) => {
    if (saving) return
    const prevVal = external[key]
    const nextVal = !prevVal
    setExternal((prev) => ({ ...prev, [key]: nextVal }))
    setSaving(true)
    setErrorMsg(null)
    try {
      await apiFetch('/admin/system-settings', {
        method: 'PUT',
        body: JSON.stringify({ [key]: nextVal ? 'true' : 'false' }),
      })
    } catch (err: unknown) {
      setErrorMsg(err instanceof Error ? err.message : String(err))
      setExternal((prev) => ({ ...prev, [key]: prevVal }))
    } finally {
      setSaving(false)
    }
  }

  const handleSave = async (e?: Event) => {
    if (e) e.preventDefault()
    setSaving(true)
    setSuccessMsg(null)
    setErrorMsg(null)
    try {
      const payload: Record<string, string> = {
        vapid_public_key: vapidPublicKey,
        vapid_subject: vapidSubject,
      }
      if (externalDirty) {
        payload.notif_public_url = external.notif_public_url
        payload.notif_ntfy_enabled = external.notif_ntfy_enabled ? 'true' : 'false'
        payload.notif_ntfy_url = external.notif_ntfy_url
        payload.notif_ntfy_topic = external.notif_ntfy_topic
        payload.notif_ntfy_token = external.notif_ntfy_token
        payload.notif_webhook_enabled = external.notif_webhook_enabled ? 'true' : 'false'
        payload.notif_webhook_url = external.notif_webhook_url
        payload.notif_webhook_secret = external.notif_webhook_secret
        payload.notif_discord_enabled = external.notif_discord_enabled ? 'true' : 'false'
        payload.notif_discord_webhook_url = external.notif_discord_webhook_url
        payload.notif_gotify_enabled = external.notif_gotify_enabled ? 'true' : 'false'
        payload.notif_gotify_url = external.notif_gotify_url
        payload.notif_gotify_token = external.notif_gotify_token
        payload.notif_telegram_enabled = external.notif_telegram_enabled ? 'true' : 'false'
        payload.notif_telegram_bot_token = external.notif_telegram_bot_token
        payload.notif_telegram_chat_id = external.notif_telegram_chat_id
      }
      if (quietDirty) {
        payload.notif_quiet_enabled = quiet.notif_quiet_enabled ? 'true' : 'false'
        payload.notif_quiet_start = quiet.notif_quiet_start
        payload.notif_quiet_end = quiet.notif_quiet_end
        payload.notif_morning_digest = quiet.notif_morning_digest ? 'true' : 'false'
      }

      await apiFetch('/admin/system-settings', {
        method: 'PUT',
        body: JSON.stringify(payload),
      })
      if (prefs) {
        await apiFetch('/admin/notifications', {
          method: 'PUT',
          body: JSON.stringify(prefs),
        })
      }
      setSuccessMsg(t('notificationsSettings.savedSuccess'))
      await handleRefresh()
      setTimeout(() => setSuccessMsg(null), 4000)
    } catch (err: unknown) {
      setErrorMsg(err instanceof Error ? err.message : String(err))
    } finally {
      setSaving(false)
    }
  }

  const handleGenerateVAPID = async () => {
    setGenerating(true)
    setErrorMsg(null)
    try {
      const res = await apiFetch<{ ok: boolean; message?: string; vapid_public_key?: string; vapid_subject?: string }>(
        '/admin/system-settings/vapid/generate',
        {
          method: 'POST',
          body: JSON.stringify({ subject: vapidSubject }),
        }
      )
      if (res.vapid_public_key) {
        setVapidPublicKey(res.vapid_public_key)
        setVapidConfigured(true)
      }
      if (res.vapid_subject) {
        setVapidSubject(res.vapid_subject)
      }
      setSuccessMsg(res.message || t('notificationsSettings.regenerateSuccess'))
      await handleRefresh()
      setTimeout(() => setSuccessMsg(null), 4000)
    } catch (err: unknown) {
      setErrorMsg(err instanceof Error ? err.message : String(err))
    } finally {
      setGenerating(false)
    }
  }

  const handleTestChannel = async (channel: ChannelId) => {
    setTestResults((prev) => ({ ...prev, [channel]: { loading: true } }))
    try {
      const body: Record<string, string> = {
        channel,
        notif_public_url: external.notif_public_url,
      }
      if (channel === 'ntfy') {
        body.notif_ntfy_url = external.notif_ntfy_url
        body.notif_ntfy_topic = external.notif_ntfy_topic
        body.notif_ntfy_token = external.notif_ntfy_token
      } else if (channel === 'webhook') {
        body.notif_webhook_url = external.notif_webhook_url
        body.notif_webhook_secret = external.notif_webhook_secret
      } else if (channel === 'discord') {
        body.notif_discord_webhook_url = external.notif_discord_webhook_url
      } else if (channel === 'gotify') {
        body.notif_gotify_url = external.notif_gotify_url
        body.notif_gotify_token = external.notif_gotify_token
      } else if (channel === 'telegram') {
        body.notif_telegram_bot_token = external.notif_telegram_bot_token
        body.notif_telegram_chat_id = external.notif_telegram_chat_id
      }

      const res = await apiFetch<{ ok: boolean; message?: string; error?: string }>('/admin/notifications/test', {
        method: 'POST',
        body: JSON.stringify(body),
      })

      if (res.ok) {
        setTestResults((prev) => ({
          ...prev,
          [channel]: { loading: false, ok: true, message: res.message || t('notificationsSettings.testSuccess') },
        }))
      } else {
        setTestResults((prev) => ({
          ...prev,
          [channel]: { loading: false, ok: false, message: res.error || t('notificationsSettings.testFailed') },
        }))
      }
    } catch (err: unknown) {
      setTestResults((prev) => ({
        ...prev,
        [channel]: {
          loading: false,
          ok: false,
          message: err instanceof Error ? err.message : t('notificationsSettings.testFailed'),
        },
      }))
    }
  }

  const handleCopyKey = () => {
    if (!vapidPublicKey || !navigator.clipboard) return
    navigator.clipboard
      .writeText(vapidPublicKey)
      .then(() => {
        setCopiedKey(true)
        setTimeout(() => setCopiedKey(false), 3000)
      })
      .catch(() => {})
  }

  const notifItems = [
    {
      key: 'notif_rating_prompt' as const,
      label: t('notificationsSettings.ratingReminderLabel'),
      description: t('notificationsSettings.ratingReminderDesc'),
    },
    {
      key: 'notif_dead_task' as const,
      label: t('notificationsSettings.failedTaskLabel'),
      description: t('notificationsSettings.failedTaskDesc'),
    },
    {
      key: 'notif_series_ended' as const,
      label: t('notificationsSettings.seriesEndedLabel'),
      description: t('notificationsSettings.seriesEndedDesc'),
    },
    {
      key: 'notif_series_cancelled' as const,
      label: t('notificationsSettings.seriesCancelledLabel'),
      description: t('notificationsSettings.seriesCancelledDesc'),
    },
    {
      key: 'notif_media_downloaded' as const,
      label: t('notificationsSettings.mediaDownloadedLabel'),
      description: t('notificationsSettings.mediaDownloadedDesc'),
    },
  ]

  const activeExternalCount = [
    external.notif_ntfy_enabled,
    external.notif_webhook_enabled,
    external.notif_discord_enabled,
    external.notif_gotify_enabled,
    external.notif_telegram_enabled,
  ].filter(Boolean).length

  const isNtfyActive = external.notif_ntfy_enabled && Boolean(external.notif_ntfy_url.trim() && external.notif_ntfy_topic.trim())
  const isWebhookActive = external.notif_webhook_enabled && Boolean(external.notif_webhook_url.trim())
  const isDiscordActive = external.notif_discord_enabled && Boolean(external.notif_discord_webhook_url.trim())
  const isGotifyActive = external.notif_gotify_enabled && Boolean(external.notif_gotify_url.trim() && external.notif_gotify_token.trim())
  const isTelegramActive = external.notif_telegram_enabled && Boolean(external.notif_telegram_bot_token.trim() && external.notif_telegram_chat_id.trim())

  const isLoading = !prefs && !fetchedSys

  const renderTestFeedback = (channel: ChannelId) => {
    const res = testResults[channel]
    if (!res || res.loading || !res.message) return null
    return (
      <div className={res.ok ? s.testResultOk : s.testResultErr} role="status">
        {res.ok ? `✅ ${res.message}` : `❌ ${res.message}`}
      </div>
    )
  }

  return (
    <PullToRefresh onRefresh={handleRefresh}>
      <div className={s.page}>
        <AdminHeader title={t('notificationsSettings.title')}>
          <button
            type="button"
            className={s.saveBtn}
            onClick={() => void handleSave()}
            disabled={saving}
          >
            {saving ? t('notificationsSettings.saving') : t('notificationsSettings.saveSettings')}
          </button>
        </AdminHeader>

        {successMsg && (
          <div className={s.alertSuccess} role="status">
            {successMsg}
          </div>
        )}
        {errorMsg && (
          <div className={s.alertError} role="alert">
            {errorMsg}
          </div>
        )}

        {isLoading ? (
          <div className={s.loading}>{t('common.loading')}</div>
        ) : (
          <>
            {/* 1. VAPID CONFIGURATION */}
            <div className={s.section}>
              <div className={s.sectionHeader}>
                <div className={s.sectionHeaderContent}>
                  <div className={s.sectionTitleRow}>
                    <h2 className={s.sectionTitle}>
                      <span>🔔 {t('notificationsSettings.vapidTitle')}</span>
                    </h2>
                    <span
                      className={`${s.statusBadge} ${
                        vapidConfigured ? s.statusOk : s.statusMissing
                      }`}
                    >
                      {vapidConfigured
                        ? t('notificationsSettings.autoConfigured')
                        : t('notificationsSettings.notConfigured')}
                    </span>
                  </div>
                  <p className={s.sectionDesc}>{t('notificationsSettings.vapidDesc')}</p>
                </div>
                <div className={s.headerActions}>
                  <button
                    type="button"
                    disabled={testResults.webpush?.loading}
                    onClick={() => void handleTestChannel('webpush')}
                    className={s.actionBtn}
                    aria-label={`${t('notificationsSettings.sendTest')} Web Push`}
                  >
                    {testResults.webpush?.loading
                      ? t('notificationsSettings.sendingTest')
                      : t('notificationsSettings.testWebPush')}
                  </button>
                  <button
                    type="button"
                    disabled={generating}
                    onClick={() => void handleGenerateVAPID()}
                    className={s.actionBtn}
                  >
                    {generating
                      ? t('notificationsSettings.regenerating')
                      : t('notificationsSettings.regenerateKeys')}
                  </button>
                </div>
              </div>

              <div className={s.cardBody}>
                {renderTestFeedback('webpush')}
                <div className={s.fieldGroup}>
                  <label htmlFor="vapid_public_key" className={s.label}>
                    <span>{t('notificationsSettings.publicKeyLabel')}</span>
                  </label>
                  <div className={s.fieldRow}>
                    <input
                      id="vapid_public_key"
                      name="vapid_public_key"
                      type="text"
                      autoComplete="off"
                      value={vapidPublicKey}
                      onInput={(e) => setVapidPublicKey((e.target as HTMLInputElement).value)}
                      placeholder={t('notificationsSettings.publicKeyPlaceholder')}
                      className={`${s.input} ${s.inputCode}`}
                    />
                    {vapidPublicKey && (
                      <button
                        type="button"
                        onClick={handleCopyKey}
                        className={s.actionBtn}
                        aria-label={copiedKey ? t('mediaServers.copied') : t('mediaServers.copyUrl')}
                      >
                        {copiedKey ? '✅' : t('mediaServers.copyUrl')}
                      </button>
                    )}
                  </div>
                </div>

                <div className={s.fieldGroup}>
                  <label htmlFor="vapid_subject" className={s.label}>
                    <span>{t('notificationsSettings.subjectLabel')}</span>
                  </label>
                  <input
                    id="vapid_subject"
                    name="vapid_subject"
                    type="text"
                    autoComplete="off"
                    value={vapidSubject}
                    onInput={(e) => setVapidSubject((e.target as HTMLInputElement).value)}
                    placeholder={t('notificationsSettings.subjectPlaceholder')}
                    className={s.input}
                  />
                </div>
              </div>
            </div>

            {/* 2. NOTIFICATION TRIGGERS */}
            {prefs && (
              <div className={s.section}>
                <div className={s.sectionHeader}>
                  <div className={s.sectionHeaderContent}>
                    <h2 className={s.sectionTitle}>
                      <span>⚡ {t('notificationsSettings.triggersTitle')}</span>
                    </h2>
                    <p className={s.sectionDesc}>{t('notificationsSettings.triggersDesc')}</p>
                  </div>
                </div>

                <div className={s.triggersList}>
                  {notifItems.map((notif) => (
                    <div key={notif.key} className={s.triggerItem}>
                      <div className={s.triggerInfo}>
                        <div className={s.triggerLabel}>{notif.label}</div>
                        <div className={s.triggerDesc}>{notif.description}</div>
                      </div>
                      <button
                        type="button"
                        role="switch"
                        aria-checked={Boolean(prefs[notif.key])}
                        className={prefs[notif.key] ? s.toggleOn : s.toggleOff}
                        onClick={() => void toggle(notif.key)}
                        disabled={saving}
                        aria-label={notif.label}
                      >
                        <span className={s.toggleKnob} />
                      </button>
                    </div>
                  ))}
                </div>
              </div>
            )}

            {/* 3. QUIET HOURS */}
            <div className={s.section}>
              <div className={s.sectionHeader}>
                <div className={s.sectionHeaderContent}>
                  <h2 className={s.sectionTitle}>
                    <span>{t('notificationsSettings.quietTitle')}</span>
                  </h2>
                  <p className={s.sectionDesc}>{t('notificationsSettings.quietDesc')}</p>
                </div>
              </div>

              <div className={s.triggersList}>
                <div className={s.triggerItem}>
                  <div className={s.triggerInfo}>
                    <div className={s.triggerLabel}>{t('notificationsSettings.quietEnableLabel')}</div>
                    <div className={s.triggerDesc}>{t('notificationsSettings.quietEnableDesc')}</div>
                  </div>
                  <button
                    type="button"
                    role="switch"
                    aria-checked={quiet.notif_quiet_enabled}
                    className={quiet.notif_quiet_enabled ? s.toggleOn : s.toggleOff}
                    onClick={() => void toggleQuietSetting('notif_quiet_enabled')}
                    disabled={saving}
                    aria-label={t('notificationsSettings.quietEnableLabel')}
                  >
                    <span className={s.toggleKnob} />
                  </button>
                </div>

                <div className={s.triggerItem}>
                  <div className={s.triggerInfo}>
                    <div className={s.triggerLabel}>{t('notificationsSettings.quietMorningDigestLabel')}</div>
                    <div className={s.triggerDesc}>{t('notificationsSettings.quietMorningDigestDesc')}</div>
                  </div>
                  <button
                    type="button"
                    role="switch"
                    aria-checked={quiet.notif_morning_digest}
                    className={quiet.notif_morning_digest ? s.toggleOn : s.toggleOff}
                    onClick={() => void toggleQuietSetting('notif_morning_digest')}
                    disabled={saving}
                    aria-label={t('notificationsSettings.quietMorningDigestLabel')}
                  >
                    <span className={s.toggleKnob} />
                  </button>
                </div>
              </div>

              <div className={s.cardBody}>
                <div className={s.quietTimesGrid}>
                  <div className={s.fieldGroup}>
                    <label htmlFor="notif_quiet_start" className={s.label}>
                      <span>{t('notificationsSettings.quietStartLabel')}</span>
                    </label>
                    <input
                      id="notif_quiet_start"
                      name="notif_quiet_start"
                      type="time"
                      value={quiet.notif_quiet_start}
                      onInput={(e) => updateQuietField('notif_quiet_start', (e.target as HTMLInputElement).value)}
                      className={`${s.input} ${s.inputCode}`}
                    />
                  </div>
                  <div className={s.fieldGroup}>
                    <label htmlFor="notif_quiet_end" className={s.label}>
                      <span>{t('notificationsSettings.quietEndLabel')}</span>
                    </label>
                    <input
                      id="notif_quiet_end"
                      name="notif_quiet_end"
                      type="time"
                      value={quiet.notif_quiet_end}
                      onInput={(e) => updateQuietField('notif_quiet_end', (e.target as HTMLInputElement).value)}
                      className={`${s.input} ${s.inputCode}`}
                    />
                  </div>
                </div>
                <p className={s.quietNote}>{t('notificationsSettings.quietTimezoneNote')}</p>
              </div>
            </div>

            {/* 4. EXTERNAL CHANNELS (COLLAPSIBLE) */}
            <div className={s.section}>
              <button
                type="button"
                className={`${s.collapseTrigger} ${externalOpen ? s.collapseTriggerOpen : ''}`}
                onClick={() => setExternalOpen((prev) => !prev)}
                aria-expanded={externalOpen}
              >
                <div className={s.sectionHeaderContent}>
                  <div className={s.sectionTitleRow}>
                    <h2 className={s.sectionTitle}>
                      <span>📡 {t('notificationsSettings.externalChannelsTitle')}</span>
                    </h2>
                    {activeExternalCount > 0 && (
                      <span className={`${s.statusBadge} ${s.statusOk}`}>
                        {t('notificationsSettings.activeCountBadge', { count: String(activeExternalCount) })}
                      </span>
                    )}
                  </div>
                  <p className={s.sectionDesc}>{t('notificationsSettings.externalChannelsDesc')}</p>
                </div>
                <span className={`${s.chevron} ${externalOpen ? s.chevronOpen : ''}`} aria-hidden="true">
                  ›
                </span>
              </button>

              {externalOpen && (
                <div className={s.cardBody}>
                  <div className={s.fieldGroup}>
                    <label htmlFor="notif_public_url" className={s.label}>
                      <span>{t('notificationsSettings.publicUrlLabel')}</span>
                    </label>
                    <input
                      id="notif_public_url"
                      name="notif_public_url"
                      type="url"
                      autoComplete="off"
                      value={external.notif_public_url}
                      onInput={(e) => updateExternalField('notif_public_url', (e.target as HTMLInputElement).value)}
                      placeholder={t('notificationsSettings.publicUrlPlaceholder')}
                      className={s.input}
                    />
                    <span className={s.fieldHint}>{t('notificationsSettings.publicUrlHint')}</span>
                  </div>

                  <div className={s.channelsStack}>
                    {/* 1. ntfy (Primary) */}
                    <div className={`${s.channelCard} ${s.channelCardPrimary}`}>
                      <div className={s.channelHeader}>
                        <div className={s.channelTitleGroup}>
                          <div className={s.channelTitleRow}>
                            <h3 className={s.channelTitle}>{t('notificationsSettings.ntfyTitle')}</h3>
                            <span className={s.primaryBadge}>{t('notificationsSettings.ntfyPrimaryBadge')}</span>
                            {isNtfyActive && (
                              <span className={`${s.statusBadge} ${s.statusOk}`}>
                                {t('notificationsSettings.channelConfigured')}
                              </span>
                            )}
                          </div>
                        </div>
                        <div className={s.channelControls}>
                          <button
                            type="button"
                            className={s.actionBtn}
                            disabled={testResults.ntfy?.loading}
                            onClick={() => void handleTestChannel('ntfy')}
                            aria-label={`${t('notificationsSettings.sendTest')} ${t('notificationsSettings.ntfyTitle')}`}
                          >
                            {testResults.ntfy?.loading
                              ? t('notificationsSettings.sendingTest')
                              : t('notificationsSettings.sendTest')}
                          </button>
                          <button
                            type="button"
                            role="switch"
                            aria-checked={external.notif_ntfy_enabled}
                            className={external.notif_ntfy_enabled ? s.toggleOn : s.toggleOff}
                            onClick={() => void toggleExternalChannel('notif_ntfy_enabled')}
                            disabled={saving}
                            aria-label={t('notificationsSettings.ntfyTitle')}
                          >
                            <span className={s.toggleKnob} />
                          </button>
                        </div>
                      </div>
                      <div className={s.channelFields}>
                        <div className={s.channelFieldsGrid}>
                          <div className={s.fieldGroup}>
                            <label htmlFor="notif_ntfy_url" className={s.label}>
                              <span>{t('notificationsSettings.ntfyUrlLabel')}</span>
                            </label>
                            <input
                              id="notif_ntfy_url"
                              type="url"
                              autoComplete="off"
                              value={external.notif_ntfy_url}
                              onInput={(e) => updateExternalField('notif_ntfy_url', (e.target as HTMLInputElement).value)}
                              placeholder={t('notificationsSettings.ntfyUrlPlaceholder')}
                              className={s.input}
                            />
                          </div>
                          <div className={s.fieldGroup}>
                            <label htmlFor="notif_ntfy_topic" className={s.label}>
                              <span>{t('notificationsSettings.ntfyTopicLabel')}</span>
                            </label>
                            <input
                              id="notif_ntfy_topic"
                              type="text"
                              autoComplete="off"
                              value={external.notif_ntfy_topic}
                              onInput={(e) => updateExternalField('notif_ntfy_topic', (e.target as HTMLInputElement).value)}
                              placeholder={t('notificationsSettings.ntfyTopicPlaceholder')}
                              className={s.input}
                            />
                          </div>
                        </div>
                        <div className={s.fieldGroup}>
                          <label htmlFor="notif_ntfy_token" className={s.label}>
                            <span>{t('notificationsSettings.ntfyTokenLabel')}</span>
                          </label>
                          <input
                            id="notif_ntfy_token"
                            type="text"
                            autoComplete="off"
                            value={external.notif_ntfy_token}
                            onInput={(e) => updateExternalField('notif_ntfy_token', (e.target as HTMLInputElement).value)}
                            placeholder={t('notificationsSettings.ntfyTokenPlaceholder')}
                            className={`${s.input} ${s.inputCode}`}
                          />
                        </div>
                        {renderTestFeedback('ntfy')}
                      </div>
                    </div>

                    {/* 2. Generic JSON Webhook */}
                    <div className={s.channelCard}>
                      <div className={s.channelHeader}>
                        <div className={s.channelTitleGroup}>
                          <div className={s.channelTitleRow}>
                            <h3 className={s.channelTitle}>{t('notificationsSettings.webhookTitle')}</h3>
                            {isWebhookActive && (
                              <span className={`${s.statusBadge} ${s.statusOk}`}>
                                {t('notificationsSettings.channelConfigured')}
                              </span>
                            )}
                          </div>
                          <p className={s.sectionDesc}>{t('notificationsSettings.webhookDesc')}</p>
                        </div>
                        <div className={s.channelControls}>
                          <button
                            type="button"
                            className={s.actionBtn}
                            disabled={testResults.webhook?.loading}
                            onClick={() => void handleTestChannel('webhook')}
                            aria-label={`${t('notificationsSettings.sendTest')} ${t('notificationsSettings.webhookTitle')}`}
                          >
                            {testResults.webhook?.loading
                              ? t('notificationsSettings.sendingTest')
                              : t('notificationsSettings.sendTest')}
                          </button>
                          <button
                            type="button"
                            role="switch"
                            aria-checked={external.notif_webhook_enabled}
                            className={external.notif_webhook_enabled ? s.toggleOn : s.toggleOff}
                            onClick={() => void toggleExternalChannel('notif_webhook_enabled')}
                            disabled={saving}
                            aria-label={t('notificationsSettings.webhookTitle')}
                          >
                            <span className={s.toggleKnob} />
                          </button>
                        </div>
                      </div>
                      <div className={s.channelFields}>
                        <div className={s.fieldGroup}>
                          <label htmlFor="notif_webhook_url" className={s.label}>
                            <span>{t('notificationsSettings.webhookUrlLabel')}</span>
                          </label>
                          <input
                            id="notif_webhook_url"
                            type="url"
                            autoComplete="off"
                            value={external.notif_webhook_url}
                            onInput={(e) => updateExternalField('notif_webhook_url', (e.target as HTMLInputElement).value)}
                            placeholder={t('notificationsSettings.webhookUrlPlaceholder')}
                            className={s.input}
                          />
                        </div>
                        <div className={s.fieldGroup}>
                          <label htmlFor="notif_webhook_secret" className={s.label}>
                            <span>{t('notificationsSettings.webhookSecretLabel')}</span>
                          </label>
                          <input
                            id="notif_webhook_secret"
                            type="text"
                            autoComplete="off"
                            value={external.notif_webhook_secret}
                            onInput={(e) => updateExternalField('notif_webhook_secret', (e.target as HTMLInputElement).value)}
                            placeholder={t('notificationsSettings.webhookSecretPlaceholder')}
                            className={`${s.input} ${s.inputCode}`}
                          />
                        </div>
                        {renderTestFeedback('webhook')}
                      </div>
                    </div>

                    {/* 3. Discord */}
                    <div className={s.channelCard}>
                      <div className={s.channelHeader}>
                        <div className={s.channelTitleGroup}>
                          <div className={s.channelTitleRow}>
                            <h3 className={s.channelTitle}>{t('notificationsSettings.discordTitle')}</h3>
                            {isDiscordActive && (
                              <span className={`${s.statusBadge} ${s.statusOk}`}>
                                {t('notificationsSettings.channelConfigured')}
                              </span>
                            )}
                          </div>
                        </div>
                        <div className={s.channelControls}>
                          <button
                            type="button"
                            className={s.actionBtn}
                            disabled={testResults.discord?.loading}
                            onClick={() => void handleTestChannel('discord')}
                            aria-label={`${t('notificationsSettings.sendTest')} ${t('notificationsSettings.discordTitle')}`}
                          >
                            {testResults.discord?.loading
                              ? t('notificationsSettings.sendingTest')
                              : t('notificationsSettings.sendTest')}
                          </button>
                          <button
                            type="button"
                            role="switch"
                            aria-checked={external.notif_discord_enabled}
                            className={external.notif_discord_enabled ? s.toggleOn : s.toggleOff}
                            onClick={() => void toggleExternalChannel('notif_discord_enabled')}
                            disabled={saving}
                            aria-label={t('notificationsSettings.discordTitle')}
                          >
                            <span className={s.toggleKnob} />
                          </button>
                        </div>
                      </div>
                      <div className={s.channelFields}>
                        <div className={s.fieldGroup}>
                          <label htmlFor="notif_discord_webhook_url" className={s.label}>
                            <span>{t('notificationsSettings.discordUrlLabel')}</span>
                          </label>
                          <input
                            id="notif_discord_webhook_url"
                            type="text"
                            autoComplete="off"
                            value={external.notif_discord_webhook_url}
                            onInput={(e) => updateExternalField('notif_discord_webhook_url', (e.target as HTMLInputElement).value)}
                            placeholder={t('notificationsSettings.discordUrlPlaceholder')}
                            className={`${s.input} ${s.inputCode}`}
                          />
                        </div>
                        {renderTestFeedback('discord')}
                      </div>
                    </div>

                    {/* 4. Gotify */}
                    <div className={s.channelCard}>
                      <div className={s.channelHeader}>
                        <div className={s.channelTitleGroup}>
                          <div className={s.channelTitleRow}>
                            <h3 className={s.channelTitle}>{t('notificationsSettings.gotifyTitle')}</h3>
                            {isGotifyActive && (
                              <span className={`${s.statusBadge} ${s.statusOk}`}>
                                {t('notificationsSettings.channelConfigured')}
                              </span>
                            )}
                          </div>
                        </div>
                        <div className={s.channelControls}>
                          <button
                            type="button"
                            className={s.actionBtn}
                            disabled={testResults.gotify?.loading}
                            onClick={() => void handleTestChannel('gotify')}
                            aria-label={`${t('notificationsSettings.sendTest')} ${t('notificationsSettings.gotifyTitle')}`}
                          >
                            {testResults.gotify?.loading
                              ? t('notificationsSettings.sendingTest')
                              : t('notificationsSettings.sendTest')}
                          </button>
                          <button
                            type="button"
                            role="switch"
                            aria-checked={external.notif_gotify_enabled}
                            className={external.notif_gotify_enabled ? s.toggleOn : s.toggleOff}
                            onClick={() => void toggleExternalChannel('notif_gotify_enabled')}
                            disabled={saving}
                            aria-label={t('notificationsSettings.gotifyTitle')}
                          >
                            <span className={s.toggleKnob} />
                          </button>
                        </div>
                      </div>
                      <div className={s.channelFields}>
                        <div className={s.channelFieldsGrid}>
                          <div className={s.fieldGroup}>
                            <label htmlFor="notif_gotify_url" className={s.label}>
                              <span>{t('notificationsSettings.gotifyUrlLabel')}</span>
                            </label>
                            <input
                              id="notif_gotify_url"
                              type="url"
                              autoComplete="off"
                              value={external.notif_gotify_url}
                              onInput={(e) => updateExternalField('notif_gotify_url', (e.target as HTMLInputElement).value)}
                              placeholder={t('notificationsSettings.gotifyUrlPlaceholder')}
                              className={s.input}
                            />
                          </div>
                          <div className={s.fieldGroup}>
                            <label htmlFor="notif_gotify_token" className={s.label}>
                              <span>{t('notificationsSettings.gotifyTokenLabel')}</span>
                            </label>
                            <input
                              id="notif_gotify_token"
                              type="text"
                              autoComplete="off"
                              value={external.notif_gotify_token}
                              onInput={(e) => updateExternalField('notif_gotify_token', (e.target as HTMLInputElement).value)}
                              placeholder={t('notificationsSettings.gotifyTokenPlaceholder')}
                              className={`${s.input} ${s.inputCode}`}
                            />
                          </div>
                        </div>
                        {renderTestFeedback('gotify')}
                      </div>
                    </div>

                    {/* 5. Telegram */}
                    <div className={s.channelCard}>
                      <div className={s.channelHeader}>
                        <div className={s.channelTitleGroup}>
                          <div className={s.channelTitleRow}>
                            <h3 className={s.channelTitle}>{t('notificationsSettings.telegramTitle')}</h3>
                            {isTelegramActive && (
                              <span className={`${s.statusBadge} ${s.statusOk}`}>
                                {t('notificationsSettings.channelConfigured')}
                              </span>
                            )}
                          </div>
                        </div>
                        <div className={s.channelControls}>
                          <button
                            type="button"
                            className={s.actionBtn}
                            disabled={testResults.telegram?.loading}
                            onClick={() => void handleTestChannel('telegram')}
                            aria-label={`${t('notificationsSettings.sendTest')} ${t('notificationsSettings.telegramTitle')}`}
                          >
                            {testResults.telegram?.loading
                              ? t('notificationsSettings.sendingTest')
                              : t('notificationsSettings.sendTest')}
                          </button>
                          <button
                            type="button"
                            role="switch"
                            aria-checked={external.notif_telegram_enabled}
                            className={external.notif_telegram_enabled ? s.toggleOn : s.toggleOff}
                            onClick={() => void toggleExternalChannel('notif_telegram_enabled')}
                            disabled={saving}
                            aria-label={t('notificationsSettings.telegramTitle')}
                          >
                            <span className={s.toggleKnob} />
                          </button>
                        </div>
                      </div>
                      <div className={s.channelFields}>
                        <div className={s.channelFieldsGrid}>
                          <div className={s.fieldGroup}>
                            <label htmlFor="notif_telegram_bot_token" className={s.label}>
                              <span>{t('notificationsSettings.telegramBotTokenLabel')}</span>
                            </label>
                            <input
                              id="notif_telegram_bot_token"
                              type="text"
                              autoComplete="off"
                              value={external.notif_telegram_bot_token}
                              onInput={(e) => updateExternalField('notif_telegram_bot_token', (e.target as HTMLInputElement).value)}
                              placeholder={t('notificationsSettings.telegramBotTokenPlaceholder')}
                              className={`${s.input} ${s.inputCode}`}
                            />
                          </div>
                          <div className={s.fieldGroup}>
                            <label htmlFor="notif_telegram_chat_id" className={s.label}>
                              <span>{t('notificationsSettings.telegramChatIdLabel')}</span>
                            </label>
                            <input
                              id="notif_telegram_chat_id"
                              type="text"
                              autoComplete="off"
                              value={external.notif_telegram_chat_id}
                              onInput={(e) => updateExternalField('notif_telegram_chat_id', (e.target as HTMLInputElement).value)}
                              placeholder={t('notificationsSettings.telegramChatIdPlaceholder')}
                              className={`${s.input} ${s.inputCode}`}
                            />
                          </div>
                        </div>
                        {renderTestFeedback('telegram')}
                      </div>
                    </div>
                  </div>
                </div>
              )}
            </div>
          </>
        )}
      </div>
    </PullToRefresh>
  )
}
