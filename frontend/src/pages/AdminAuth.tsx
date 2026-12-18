import type { JSX } from 'preact'
import { useEffect, useState } from 'preact/hooks'
import { apiFetch } from '../api'
import { AdminHeader } from '../components/AdminHeader'
import { useTranslation, getLocaleTag } from '../i18n'
import { isWebAuthnSupported, registerPasskey } from '../utils/webauthn'
import type { APIKey, APIKeyScope, CreateAPIKeyResponse } from '../types'
import s from './AdminAuth.module.css'

interface AuthSettingsResponse {
  auth_mode: 'google' | 'password' | 'hybrid'
  has_password: boolean
  has_google: boolean
  google_email?: string
  username: string
  proxy_auth_enabled?: boolean
  proxy_logout_url?: string
}

export function AdminAuth({ path }: { path?: string }): JSX.Element {
  const { t } = useTranslation()
  const [settings, setSettings] = useState<AuthSettingsResponse | null>(null)
  const [loading, setLoading] = useState(true)

  // Auth Mode Form
  const [authMode, setAuthMode] = useState<'google' | 'password' | 'hybrid'>('hybrid')
  const [username, setUsername] = useState('admin')
  const [modeSuccess, setModeSuccess] = useState('')
  const [modeError, setModeError] = useState('')
  const [savingMode, setSavingMode] = useState(false)

  // Password Change Form
  const [currentPassword, setCurrentPassword] = useState('')
  const [newPassword, setNewPassword] = useState('')
  const [confirmPassword, setConfirmPassword] = useState('')
  const [passwordSuccess, setPasswordSuccess] = useState('')
  const [passwordError, setPasswordError] = useState('')
  const [savingPassword, setSavingPassword] = useState(false)
  const [newKeyAfterPasswordChange, setNewKeyAfterPasswordChange] = useState<string | null>(null)

  // Recovery Key Regeneration
  const [newRegeneratedKey, setNewRegeneratedKey] = useState<string | null>(null)
  const [regeneratingKey, setRegeneratingKey] = useState(false)
  const [keyError, setKeyError] = useState('')

  // API Keys Management
  const [apiKeys, setApiKeys] = useState<APIKey[]>([])
  const [loadingKeys, setLoadingKeys] = useState(true)
  const [showCreateKey, setShowCreateKey] = useState(false)
  const [keyName, setKeyName] = useState('')
  const [selectedScopes, setSelectedScopes] = useState<APIKeyScope[]>([
    'library:read',
    'library:write',
  ])
  const [creatingKey, setCreatingKey] = useState(false)
  const [keyFormError, setKeyFormError] = useState('')
  const [newCreatedToken, setNewCreatedToken] = useState<string | null>(null)
  const [copiedToken, setCopiedToken] = useState(false)

  // Session revocation & Passkeys
  const [revokingAll, setRevokingAll] = useState(false)
  const [revokeAllSuccess, setRevokeAllSuccess] = useState('')
  const [revokeAllError, setRevokeAllError] = useState('')
  const [passkeys, setPasskeys] = useState<{ id: number; label: string; created_at: string; last_used_at?: string }[]>([])
  const [passkeyLabel, setPasskeyLabel] = useState('')
  const [registeringPasskey, setRegisteringPasskey] = useState(false)
  const [passkeySuccess, setPasskeySuccess] = useState('')
  const [passkeyError, setPasskeyError] = useState('')

  const fetchSettings = async () => {
    try {
      const data = await apiFetch<AuthSettingsResponse>('/admin/auth-settings')
      setSettings(data)
      setAuthMode(data.auth_mode)
      setUsername(data.username || 'admin')
      if (!data.proxy_auth_enabled) {
        fetchPasskeys()
      }
    } catch (err) {
      console.error('Failed to load auth settings:', err)
    } finally {
      setLoading(false)
    }
  }

  const fetchApiKeys = async () => {
    try {
      const data = await apiFetch<APIKey[]>('/admin/api-keys')
      setApiKeys(data || [])
    } catch (err) {
      console.error('Failed to load api keys:', err)
    } finally {
      setLoadingKeys(false)
    }
  }

  const fetchPasskeys = async () => {
    try {
      const data = await apiFetch<{ passkeys: { id: number; label: string; created_at: string; last_used_at?: string }[] }>('/auth/passkeys')
      setPasskeys(data.passkeys || [])
    } catch {
      // Ignored when proxy auth is active
    }
  }

  useEffect(() => {
    fetchSettings()
    fetchApiKeys()
  }, [])

  const handleRevokeAllSessions = async () => {
    setRevokingAll(true)
    setRevokeAllSuccess('')
    setRevokeAllError('')
    try {
      await apiFetch('/auth/sessions/revoke-all', { method: 'POST' })
      setRevokeAllSuccess(t('adminAuth.revokeAllSuccess'))
    } catch (err: unknown) {
      setRevokeAllError(err instanceof Error ? err.message : t('common.error'))
    } finally {
      setRevokingAll(false)
    }
  }

  const handleRegisterPasskey = async (e: Event) => {
    e.preventDefault()
    if (!passkeyLabel.trim()) return
    setRegisteringPasskey(true)
    setPasskeySuccess('')
    setPasskeyError('')
    try {
      await registerPasskey(passkeyLabel.trim())
      setPasskeyLabel('')
      setPasskeySuccess(t('adminAuth.passkeyAddedSuccess'))
      await fetchPasskeys()
    } catch (err: unknown) {
      setPasskeyError(err instanceof Error ? err.message : t('common.error'))
    } finally {
      setRegisteringPasskey(false)
    }
  }

  const handleDeletePasskey = async (id: number) => {
    setPasskeyError('')
    try {
      await apiFetch(`/auth/passkeys/${id}`, { method: 'DELETE' })
      await fetchPasskeys()
    } catch (err: unknown) {
      setPasskeyError(err instanceof Error ? err.message : t('common.error'))
    }
  }

  const handleToggleScope = (scope: APIKeyScope) => {
    setSelectedScopes((prev) =>
      prev.includes(scope) ? prev.filter((s) => s !== scope) : [...prev, scope],
    )
  }

  const handleCreateKey = async (e: Event) => {
    e.preventDefault()
    setKeyFormError('')
    if (!keyName.trim()) {
      setKeyFormError(t('adminAuth.keyNameLabel'))
      return
    }
    if (selectedScopes.length === 0) {
      setKeyFormError(t('adminAuth.scopesLabel'))
      return
    }

    setCreatingKey(true)
    try {
      const res = await apiFetch<CreateAPIKeyResponse>('/admin/api-keys', {
        method: 'POST',
        body: JSON.stringify({
          name: keyName.trim(),
          scopes: selectedScopes,
        }),
      })
      setNewCreatedToken(res.token)
      setCopiedToken(false)
      setKeyName('')
      setSelectedScopes(['library:read', 'library:write'])
      setShowCreateKey(false)
      fetchApiKeys()
    } catch (err: unknown) {
      setKeyFormError(err instanceof Error ? err.message : t('adminAuth.createApiKeyFailed'))
    } finally {
      setCreatingKey(false)
    }
  }

  const handleRevokeKey = async (id: number) => {
    if (!confirm(t('adminAuth.revokeConfirm'))) return
    try {
      await apiFetch(`/admin/api-keys/${id}/revoke`, { method: 'POST' })
      fetchApiKeys()
    } catch (err) {
      console.error('Failed to revoke API key:', err)
    }
  }

  const handleDeleteKey = async (id: number) => {
    if (!confirm(t('adminAuth.deleteConfirm'))) return
    try {
      await apiFetch(`/admin/api-keys/${id}`, { method: 'DELETE' })
      fetchApiKeys()
    } catch (err) {
      console.error('Failed to delete API key:', err)
    }
  }

  const handleSaveMode = async (e: Event) => {
    e.preventDefault()
    setModeSuccess('')
    setModeError('')
    setSavingMode(true)
    try {
      await apiFetch('/admin/auth-settings', {
        method: 'PUT',
        body: JSON.stringify({
          auth_mode: authMode,
          username: username.trim() || 'admin',
        }),
      })
      setModeSuccess(t('adminAuth.modeSuccess'))
      fetchSettings()
    } catch (err: unknown) {
      setModeError(err instanceof Error ? err.message : t('adminAuth.modeError'))
    } finally {
      setSavingMode(false)
    }
  }

  const handleChangePassword = async (e: Event) => {
    e.preventDefault()
    setPasswordSuccess('')
    setPasswordError('')
    setNewKeyAfterPasswordChange(null)

    if (newPassword.length < 8) {
      setPasswordError(t('adminAuth.passwordMinLength'))
      return
    }
    if (newPassword !== confirmPassword) {
      setPasswordError(t('adminAuth.passwordMismatch'))
      return
    }

    setSavingPassword(true)
    try {
      const res = await apiFetch<{ new_recovery_key: string }>('/auth/change-password', {
        method: 'POST',
        body: JSON.stringify({
          current_password: currentPassword,
          new_password: newPassword,
        }),
      })
      setPasswordSuccess(t('adminAuth.passwordSuccess'))
      setNewKeyAfterPasswordChange(res.new_recovery_key)
      setCurrentPassword('')
      setNewPassword('')
      setConfirmPassword('')
      fetchSettings()
    } catch (err: unknown) {
      setPasswordError(err instanceof Error ? err.message : t('adminAuth.passwordError'))
    } finally {
      setSavingPassword(false)
    }
  }

  const handleRegenerateKey = async () => {
    if (!confirm(t('adminAuth.regenerateConfirm'))) {
      return
    }
    setKeyError('')
    setNewRegeneratedKey(null)
    setRegeneratingKey(true)
    try {
      const res = await apiFetch<{ new_recovery_key: string }>('/auth/recovery-key/regenerate', {
        method: 'POST',
      })
      setNewRegeneratedKey(res.new_recovery_key)
    } catch (err: unknown) {
      setKeyError(err instanceof Error ? err.message : t('adminAuth.keyError'))
    } finally {
      setRegeneratingKey(false)
    }
  }

  return (
    <div className={s.page}>
      <AdminHeader title={t('adminAuth.title')} />

      {loading && <div>{t('common.loading')}</div>}

      {settings && (
        <>
          {settings.proxy_auth_enabled ? (
            <div className={s.section}>
              <h2 className={s.sectionTitle}>{t('adminAuth.proxyAuthTitle')}</h2>
              <div className={s.sectionDesc}>{t('adminAuth.proxyAuthDesc')}</div>
              <div className={s.alertSuccess}>{t('adminAuth.proxyAuthActiveBadge')}</div>
            </div>
          ) : (
            <>
          {/* SECTION 1: AUTH MODE */}
          <div className={s.section}>
            <h2 className={s.sectionTitle}>{t('adminAuth.accessModeTitle')}</h2>
            <div className={s.sectionDesc}>
              {t('adminAuth.accessModeDesc')}
            </div>

            {modeSuccess && <div className={s.alertSuccess}>{modeSuccess}</div>}
            {modeError && <div className={s.alertError}>{modeError}</div>}

            <form onSubmit={handleSaveMode} className={s.form}>
              <div className={s.inputGroup}>
                <label htmlFor="auth-mode" className={s.label}>{t('adminAuth.activeModeLabel')}</label>
                <select
                  id="auth-mode"
                  value={authMode}
                  onChange={(e) => setAuthMode((e.target as HTMLSelectElement).value as AuthSettingsResponse['auth_mode'])}
                  className={s.input}
                >
                  <option value="hybrid">{t('adminAuth.modeHybrid')}</option>
                  <option value="password" disabled={!settings.has_password}>
                    {t('adminAuth.modePasswordOnly')} {!settings.has_password && t('adminAuth.modePasswordRequired')}
                  </option>
                  <option value="google" disabled={!settings.has_google}>
                    {t('adminAuth.modeGoogleOnly')} {!settings.has_google && t('adminAuth.modeGoogleNotConfigured')}
                  </option>
                </select>
              </div>

              <div className={s.inputGroup}>
                <label htmlFor="admin-user" className={s.label}>{t('adminAuth.usernameLabel')}</label>
                <input
                  id="admin-user"
                  type="text"
                  value={username}
                  onInput={(e) => setUsername((e.target as HTMLInputElement).value)}
                  className={s.input}
                  required
                />
              </div>

              <button type="submit" disabled={savingMode} className={s.btnPrimary}>
                {savingMode ? t('adminAuth.savingMode') : t('adminAuth.saveMode')}
              </button>
            </form>
          </div>

          {/* SECTION 2: PASSWORD CHANGE */}
          <div className={s.section}>
            <h2 className={s.sectionTitle}>
              {settings.has_password ? t('adminAuth.changePasswordTitle') : t('adminAuth.setPasswordTitle')}
            </h2>
            <div className={s.sectionDesc}>
              {t('adminAuth.passwordDesc')}
            </div>

            {passwordSuccess && <div className={s.alertSuccess}>{passwordSuccess}</div>}
            {passwordError && <div className={s.alertError}>{passwordError}</div>}

            {newKeyAfterPasswordChange && (
              <div className={s.keyAlert}>
                <div className={s.keyTitle}>{t('adminAuth.newKeyTitle')}</div>
                <div className={s.sectionDesc}>
                  {t('adminAuth.newKeyDesc')}
                </div>
                <div className={s.keyBox}>{newKeyAfterPasswordChange}</div>
                <button
                  type="button"
                  onClick={() => void navigator.clipboard.writeText(newKeyAfterPasswordChange)}
                  className={s.btnSecondary}
                >
                  {t('adminAuth.copyKey')}
                </button>
              </div>
            )}

            <form onSubmit={handleChangePassword} className={s.form}>
              {settings.has_password && (
                <div className={s.inputGroup}>
                  <label htmlFor="curr-pass" className={s.label}>{t('adminAuth.currentPasswordLabel')}</label>
                  <input
                    id="curr-pass"
                    type="password"
                    autocomplete="current-password"
                    value={currentPassword}
                    onInput={(e) => setCurrentPassword((e.target as HTMLInputElement).value)}
                    className={s.input}
                    required
                  />
                </div>
              )}

              <div className={s.inputGroup}>
                <label htmlFor="new-pass" className={s.label}>{t('adminAuth.newPasswordLabel')}</label>
                <input
                  id="new-pass"
                  type="password"
                  autocomplete="new-password"
                  value={newPassword}
                  onInput={(e) => setNewPassword((e.target as HTMLInputElement).value)}
                  className={s.input}
                  required
                />
              </div>

              <div className={s.inputGroup}>
                <label htmlFor="confirm-pass" className={s.label}>{t('adminAuth.confirmPasswordLabel')}</label>
                <input
                  id="confirm-pass"
                  type="password"
                  autocomplete="new-password"
                  value={confirmPassword}
                  onInput={(e) => setConfirmPassword((e.target as HTMLInputElement).value)}
                  className={s.input}
                  required
                />
              </div>

              <button type="submit" disabled={savingPassword} className={s.btnPrimary}>
                {savingPassword ? t('adminAuth.updatingPassword') : t('adminAuth.updatePassword')}
              </button>
            </form>
          </div>

          {/* SECTION 3: EMERGENCY RECOVERY KEY */}
          <div className={s.section}>
            <h2 className={s.sectionTitle}>{t('adminAuth.recoveryKeyTitle')}</h2>
            <div className={s.sectionDesc}>
              {t('adminAuth.recoveryKeyDesc')}
            </div>

            {keyError && <div className={s.alertError}>{keyError}</div>}

            {newRegeneratedKey && (
              <div className={s.keyAlert}>
                <div className={s.keyTitle}>{t('adminAuth.regeneratedKeyTitle')}</div>
                <div className={s.keyBox}>{newRegeneratedKey}</div>
                <button
                  type="button"
                  onClick={() => void navigator.clipboard.writeText(newRegeneratedKey)}
                  className={s.btnSecondary}
                >
                  {t('adminAuth.copyKey')}
                </button>
              </div>
            )}

            <button
              type="button"
              onClick={handleRegenerateKey}
              disabled={regeneratingKey}
              className={s.btnSecondary}
            >
              {regeneratingKey ? t('adminAuth.generatingKey') : t('adminAuth.generateKey')}
            </button>
          </div>

          {/* SECTION 3B: ACTIVE SESSIONS */}
          <div className={s.section}>
            <h2 className={s.sectionTitle}>{t('adminAuth.revokeSessionsTitle')}</h2>
            <div className={s.sectionDesc}>{t('adminAuth.revokeSessionsDesc')}</div>
            {revokeAllSuccess && <div className={s.alertSuccess}>{revokeAllSuccess}</div>}
            {revokeAllError && <div className={s.alertError}>{revokeAllError}</div>}
            <button
              type="button"
              onClick={handleRevokeAllSessions}
              disabled={revokingAll}
              className={s.btnSecondary}
            >
              {revokingAll ? t('adminAuth.revokingAll') : t('adminAuth.revokeAllBtn')}
            </button>
          </div>

          {/* SECTION 3C: PASSKEYS (WEBAUTHN) */}
          <div className={s.section}>
            <h2 className={s.sectionTitle}>{t('adminAuth.passkeysTitle')}</h2>
            <div className={s.sectionDesc}>{t('adminAuth.passkeysDesc')}</div>
            {typeof window !== 'undefined' && window.location.protocol !== 'https:' && window.location.hostname !== 'localhost' && window.location.hostname !== '127.0.0.1' && (
              <div className={s.alertError}>{t('adminAuth.passkeyHttpsWarning')}</div>
            )}
            {passkeySuccess && <div className={s.alertSuccess}>{passkeySuccess}</div>}
            {passkeyError && <div className={s.alertError}>{passkeyError}</div>}

            {isWebAuthnSupported() && (
              <form onSubmit={handleRegisterPasskey} className={s.form}>
                <div className={s.inputGroup}>
                  <input
                    type="text"
                    value={passkeyLabel}
                    onInput={(e) => setPasskeyLabel((e.target as HTMLInputElement).value)}
                    placeholder={t('adminAuth.passkeyLabelPlaceholder')}
                    className={s.input}
                    required
                  />
                </div>
                <button type="submit" disabled={registeringPasskey || !passkeyLabel.trim()} className={s.btnPrimary}>
                  {registeringPasskey ? t('adminAuth.passkeyRegistering') : t('adminAuth.passkeyRegisterBtn')}
                </button>
              </form>
            )}

            {passkeys.length === 0 ? (
              <div className={s.sectionDesc}>{t('adminAuth.passkeyEmpty')}</div>
            ) : (
              <div className={s.keysList}>
                {passkeys.map((pk) => (
                  <div key={pk.id} className={s.keyRow}>
                    <div className={s.keyMeta}>
                      <span className={s.keyName}>{pk.label}</span>
                      <span className={s.keyDates}>
                        {new Date(pk.created_at).toLocaleDateString(getLocaleTag())}
                      </span>
                    </div>
                    <button
                      type="button"
                      onClick={() => handleDeletePasskey(pk.id)}
                      className={s.btnDangerSmall}
                    >
                      {t('adminAuth.passkeyDeleteBtn')}
                    </button>
                  </div>
                ))}
              </div>
            )}
          </div>
            </>
          )}

          {/* SECTION 4: API KEYS & INTEGRATIONS */}
          <div className={s.section}>
            <div className={s.sectionHeader}>
              <div className={s.sectionHeaderCol}>
                <h2 className={s.sectionTitle}>{t('adminAuth.apiKeysTitle')}</h2>
                <div className={s.sectionDesc}>{t('adminAuth.apiKeysDesc')}</div>
              </div>
              <button
                type="button"
                onClick={() => setShowCreateKey((v) => !v)}
                className={s.btnPrimary}
              >
                {showCreateKey ? t('adminAuth.cancelKeyBtn') : t('adminAuth.createKeyBtn')}
              </button>
            </div>

            {newCreatedToken && (
              <div className={s.keyAlert}>
                <div className={s.keyTitle}>{t('adminAuth.keyCreatedTitle')}</div>
                <div className={s.sectionDesc}>{t('adminAuth.keyCreatedWarning')}</div>
                <div className={s.keyBox}>{newCreatedToken}</div>
                <button
                  type="button"
                  onClick={() => {
                    void navigator.clipboard.writeText(newCreatedToken)
                    setCopiedToken(true)
                  }}
                  className={s.btnSecondary}
                >
                  {copiedToken ? t('common.copied') : t('adminAuth.copyKey')}
                </button>
              </div>
            )}

            {showCreateKey && (
              <form onSubmit={handleCreateKey} className={s.cardForm}>
                {keyFormError && <div className={s.alertError}>{keyFormError}</div>}

                <div className={s.inputGroup}>
                  <label htmlFor="key-name" className={s.label}>{t('adminAuth.keyNameLabel')}</label>
                  <input
                    id="key-name"
                    type="text"
                    value={keyName}
                    placeholder={t('adminAuth.keyNamePlaceholder')}
                    onInput={(e) => setKeyName((e.target as HTMLInputElement).value)}
                    className={s.input}
                    required
                  />
                </div>

                <div className={s.inputGroup}>
                  <span className={s.label}>{t('adminAuth.scopesLabel')}</span>
                  <div className={s.scopesList}>
                    <label className={s.scopeItem}>
                      <input
                        type="checkbox"
                        checked={selectedScopes.includes('library:read')}
                        onChange={() => handleToggleScope('library:read')}
                      />
                      <span>{t('adminAuth.scopeLibraryRead')}</span>
                    </label>
                    <label className={s.scopeItem}>
                      <input
                        type="checkbox"
                        checked={selectedScopes.includes('library:write')}
                        onChange={() => handleToggleScope('library:write')}
                      />
                      <span>{t('adminAuth.scopeLibraryWrite')}</span>
                    </label>
                    <label className={s.scopeItem}>
                      <input
                        type="checkbox"
                        checked={selectedScopes.includes('library:delete')}
                        onChange={() => handleToggleScope('library:delete')}
                      />
                      <span>{t('adminAuth.scopeLibraryDelete')}</span>
                    </label>
                    <label className={s.scopeItem}>
                      <input
                        type="checkbox"
                        checked={selectedScopes.includes('arr:read')}
                        onChange={() => handleToggleScope('arr:read')}
                      />
                      <span>{t('adminAuth.scopeArrRead')}</span>
                    </label>
                    <label className={s.scopeItem}>
                      <input
                        type="checkbox"
                        checked={selectedScopes.includes('arr:write')}
                        onChange={() => handleToggleScope('arr:write')}
                      />
                      <span>{t('adminAuth.scopeArrWrite')}</span>
                    </label>
                  </div>
                </div>

                <div className={s.btnRow}>
                  <button type="submit" disabled={creatingKey} className={s.btnPrimary}>
                    {creatingKey ? t('adminAuth.creatingKey') : t('adminAuth.createKeySubmit')}
                  </button>
                  <button type="button" onClick={() => setShowCreateKey(false)} className={s.btnSecondary}>
                    {t('adminAuth.cancelKeyBtn')}
                  </button>
                </div>
              </form>
            )}

            <div className={s.tableWrapper}>
              {loadingKeys ? (
                <div>{t('common.loading')}</div>
              ) : apiKeys.length === 0 ? (
                <div className={s.sectionDesc}>{t('adminAuth.noKeysYet')}</div>
              ) : (
                <table className={s.keysTable}>
                  <thead>
                    <tr>
                      <th>{t('adminAuth.keyName')}</th>
                      <th>{t('adminAuth.keyPrefix')}</th>
                      <th>{t('adminAuth.keyScopes')}</th>
                      <th>{t('adminAuth.keyCreated')}</th>
                      <th>{t('adminAuth.keyLastUsed')}</th>
                      <th></th>
                    </tr>
                  </thead>
                  <tbody>
                    {apiKeys.map((k) => (
                      <tr key={k.id}>
                        <td><strong>{k.name}</strong></td>
                        <td><span className={s.prefixCode}>{k.key_prefix}…</span></td>
                        <td>
                          <div className={s.scopeBadges}>
                            {k.scopes.map((scope) => (
                              <span key={scope} className={s.scopeBadge}>{scope}</span>
                            ))}
                          </div>
                        </td>
                        <td>{new Date(k.created_at).toLocaleDateString(getLocaleTag())}</td>
                        <td>
                          {k.last_used_at
                            ? new Date(k.last_used_at).toLocaleDateString(getLocaleTag())
                            : t('adminAuth.neverUsed')}
                        </td>
                        <td>
                          <div style={{ display: 'flex', gap: '6px', justifyContent: 'flex-end' }}>
                            {k.revoked_at ? (
                              <>
                                <span className={s.revokedBadge}>{t('adminAuth.revokedBadge')}</span>
                                <button
                                  type="button"
                                  onClick={() => handleDeleteKey(k.id)}
                                  className={s.dangerBtn}
                                  title={t('adminAuth.deleteKey')}
                                >
                                  {t('adminAuth.deleteKey')}
                                </button>
                              </>
                            ) : (
                              <button
                                type="button"
                                onClick={() => handleRevokeKey(k.id)}
                                className={s.dangerBtn}
                              >
                                {t('adminAuth.revokeKey')}
                              </button>
                            )}
                          </div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}
            </div>
          </div>
        </>
      )}
    </div>
  )
}
