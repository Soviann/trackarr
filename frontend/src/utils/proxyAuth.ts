import { useEffect, useState } from 'preact/hooks'

export interface ProxyAuthConfig {
  enabled: boolean
  logoutUrl: string
}

let currentConfig: ProxyAuthConfig = { enabled: false, logoutUrl: '' }
const listeners = new Set<(cfg: ProxyAuthConfig) => void>()

export const PROXY_FORBIDDEN_EVENT = 'trackarr:proxy-forbidden'
const RELOAD_TS_KEY = 'trackarr_proxy_auth_reload_ts'
const RELOAD_COOLDOWN_MS = 10_000

export function setProxyAuthConfig(enabled: boolean, logoutUrl = ''): void {
  currentConfig = { enabled, logoutUrl: enabled ? logoutUrl : '' }
  listeners.forEach((fn) => fn(currentConfig))
}

export function getProxyAuthConfig(): ProxyAuthConfig {
  return currentConfig
}

export function useProxyAuthConfig(): ProxyAuthConfig {
  const [cfg, setCfg] = useState<ProxyAuthConfig>(currentConfig)
  useEffect(() => {
    setCfg(currentConfig)
    listeners.add(setCfg)
    return () => {
      listeners.delete(setCfg)
    }
  }, [])
  return cfg
}

export const browserNav = {
  reload: () => window.location.reload(),
  assign: (url: string) => window.location.assign(url),
}

export function triggerGuardedProxyReload(): boolean {
  try {
    const lastRaw = sessionStorage.getItem(RELOAD_TS_KEY)
    const lastTs = lastRaw ? Number(lastRaw) : 0
    if (lastTs > 0 && Date.now() - lastTs < RELOAD_COOLDOWN_MS) {
      return false
    }
    sessionStorage.setItem(RELOAD_TS_KEY, String(Date.now()))
  } catch {
    // sessionStorage unavailable: proceed with reload once
  }
  browserNav.reload()
  return true
}

export function notifyProxyForbidden(message?: string): void {
  window.dispatchEvent(new CustomEvent(PROXY_FORBIDDEN_EVENT, { detail: message }))
}
