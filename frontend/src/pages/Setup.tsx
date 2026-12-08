import { useEffect, useState } from 'preact/hooks'
import { route } from 'preact-router'
import { apiFetch } from '../api'
import { routeTo } from '../routes'
import { useTranslation } from '../i18n'
import { setProxyAuthConfig, triggerGuardedProxyReload } from '../utils/proxyAuth'
import s from './Login.module.css'

export function Setup({ path }: { path?: string }) {
  const { t } = useTranslation()
  const [username, setUsername] = useState('admin')
  const [password, setPassword] = useState('')
  const [confirmPassword, setConfirmPassword] = useState('')
  const [authMode, setAuthMode] = useState<'hybrid' | 'password' | 'google'>('hybrid')
  const [hasGoogle, setHasGoogle] = useState(false)
  const [proxyManaged, setProxyManaged] = useState(false)
  const [forbidden, setForbidden] = useState(false)
  const [error, setError] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [recoveryKey, setRecoveryKey] = useState<string | null>(null)
  const [keySaved, setKeySaved] = useState(false)
  const [copiedKey, setCopiedKey] = useState(false)

  useEffect(() => {
    fetch('/api/config')
      .then(async (r) => {
        if (r.status === 403) {
          setForbidden(true)
          return null
        }
        if (r.status === 401) {
          triggerGuardedProxyReload()
          return null
        }
        if (r.ok === false) return null
        return r.json()
      })
      .then((cfg) => {
        if (!cfg) return
        if (cfg.proxy_auth_enabled) {
          setProxyAuthConfig(true, cfg.proxy_logout_url ?? '')
          setProxyManaged(true)
          route(routeTo.home())
          return
        }
        if (!cfg.setup_required) {
          route(routeTo.login())
        }
        if (cfg.google_client_id) {
          setHasGoogle(true)
        }
      })
      .catch((err) => console.error('Failed to load setup config:', err))
  }, [])

  const handleSubmit = async (e: Event) => {
    e.preventDefault()
    setError('')
    if (password.length < 8) {
      setError(t('adminAuth.passwordMinLength'))
      return
    }
    if (password !== confirmPassword) {
      setError(t('adminAuth.passwordMismatch'))
      return
    }

    setSubmitting(true)
    try {
      const res = await apiFetch<{ recovery_key: string }>('/auth/setup', {
        method: 'POST',
        body: JSON.stringify({
          username: username.trim() || 'admin',
          password,
          auth_mode: authMode,
        }),
      })
      setRecoveryKey(res.recovery_key)
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t('auth.setupFailed'))
    } finally {
      setSubmitting(false)
    }
  }

  const handleCopyKey = () => {
    if (recoveryKey) {
      navigator.clipboard.writeText(recoveryKey)
      setCopiedKey(true)
      setKeySaved(true)
      setTimeout(() => setCopiedKey(false), 3000)
    }
  }

  if (forbidden) {
    return (
      <div className={s.page}>
        <div className={s.card} role="alert">
          <div className={s.header}>
            <img src="/favicon.svg" alt="Trackarr" className={s.logo} />
            <div className={s.title}>{t('auth.proxyForbiddenTitle')}</div>
            <div className={s.subtitle}>{t('auth.proxyForbiddenDesc')}</div>
          </div>
        </div>
      </div>
    )
  }

  if (proxyManaged) {
    return (
      <div className={s.page}>
        <div className={s.card}>
          <div className={s.header}>
            <img src="/favicon.svg" alt="Trackarr" className={s.logo} />
            <div className={s.title}>{t('auth.proxyManagedTitle')}</div>
            <div className={s.subtitle}>{t('auth.proxyManagedDesc')}</div>
          </div>
        </div>
      </div>
    )
  }

  return (
    <div className={s.page}>
      <div className={s.card}>
        <div className={s.header}>
          <img src="/favicon.svg" alt="Trackarr" className={s.logo} />
          <div className={s.title}>{t('auth.welcomeTitle')}</div>
          <div className={s.subtitle}>{t('auth.setupSubtitle')}</div>
        </div>

        {recoveryKey ? (
          <div className={s.keyAlert}>
            <div className={s.keyHeader}>🔑 {t('auth.saveKeyTitle')}</div>
            <div className={s.keyDescription}>
              {t('auth.recoveryKeyDescPrefix')} <strong>{t('auth.recoveryKeyDescStrong1')}</strong> {t('auth.recoveryKeyDescMid1')} <code>trackarr reset-password</code>{t('auth.recoveryKeyDescMid2')} <strong>{t('auth.recoveryKeyDescStrong2')}</strong>{t('auth.recoveryKeyDescMid3')} <strong>{t('auth.recoveryKeyDescStrong3')}</strong>.
            </div>
            <div className={s.keyCodeBox}>{recoveryKey}</div>

            <button type="button" onClick={handleCopyKey} className={s.secondaryBtn}>
              {copiedKey ? `✅ ${t('auth.copiedRecoveryKey')}` : t('auth.copyRecoveryKey')}
            </button>

            <label style={{ display: 'flex', alignItems: 'center', gap: '8px', fontSize: 'var(--font-size-xs)', cursor: 'pointer', marginTop: '8px' }}>
              <input
                type="checkbox"
                checked={keySaved}
                onChange={(e) => setKeySaved((e.target as HTMLInputElement).checked)}
              />
              <span>{t('auth.keySavedAck')}</span>
            </label>

            <button
              type="button"
              disabled={!keySaved}
              onClick={() => route(routeTo.home())}
              className={s.primaryBtn}
              style={{ marginTop: '8px' }}
            >
              {t('auth.completeSetup')}
            </button>
          </div>
        ) : (
          <form onSubmit={handleSubmit} className={s.form}>
            {error && <div className={s.errorAlert}>{error}</div>}

            <div className={s.inputGroup}>
              <label htmlFor="setup-user" className={s.label}>{t('auth.adminUsername')}</label>
              <input
                id="setup-user"
                type="text"
                value={username}
                onInput={(e) => setUsername((e.target as HTMLInputElement).value)}
                className={s.input}
                required
              />
            </div>

            <div className={s.inputGroup}>
              <label htmlFor="setup-pass" className={s.label}>{t('auth.passwordMin')}</label>
              <input
                id="setup-pass"
                type="password"
                value={password}
                onInput={(e) => setPassword((e.target as HTMLInputElement).value)}
                className={s.input}
                required
              />
            </div>

            <div className={s.inputGroup}>
              <label htmlFor="setup-confirm-pass" className={s.label}>{t('auth.confirmPassword')}</label>
              <input
                id="setup-confirm-pass"
                type="password"
                value={confirmPassword}
                onInput={(e) => setConfirmPassword((e.target as HTMLInputElement).value)}
                className={s.input}
                required
              />
            </div>

            {hasGoogle && (
              <div className={s.inputGroup}>
                <label htmlFor="setup-mode" className={s.label}>{t('auth.authMode')}</label>
                <select
                  id="setup-mode"
                  value={authMode}
                  onChange={(e) => setAuthMode((e.target as HTMLSelectElement).value as any)}
                  className={s.input}
                >
                  <option value="hybrid">{t('auth.modeHybrid')}</option>
                  <option value="password">{t('auth.modePassword')}</option>
                  <option value="google">{t('auth.modeGoogle')}</option>
                </select>
              </div>
            )}

            <button type="submit" disabled={submitting} className={s.primaryBtn} style={{ marginTop: '12px' }}>
              {submitting ? t('auth.settingUp') : t('auth.createAccount')}
            </button>
          </form>
        )}
      </div>
    </div>
  )
}
