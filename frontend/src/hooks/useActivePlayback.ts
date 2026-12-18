import { useState, useEffect, useCallback } from 'preact/hooks'
import { apiFetch } from '../api'
import type { ActivePlaybackSession } from '../types'
import type { TrackarrSSEDetail } from './useEventStream'

const POLL_INTERVAL_MS = 15000

export function useActivePlayback(enabled = true, sseConnected = false) {
  const [session, setSession] = useState<ActivePlaybackSession | null>(null)
  const [dismissedKey, setDismissedKey] = useState<string | null>(null)

  const fetchSession = useCallback(async () => {
    if (!enabled) return
    if (typeof document !== 'undefined' && document.visibilityState !== 'visible') {
      return
    }
    try {
      const data = await apiFetch<ActivePlaybackSession | undefined>('/playback/active')
      if (data && data.title_id) {
        setSession(data)
      } else {
        setSession(null)
      }
    } catch {
      // transient network or server error, keep quiet
    }
  }, [])

  useEffect(() => {
    if (!enabled) {
      setSession(null)
      return
    }
    fetchSession()

    const onVisibilityChange = () => {
      if (document.visibilityState === 'visible') {
        fetchSession()
      }
    }

    const onSSE = (ev: Event) => {
      const detail = (ev as CustomEvent<TrackarrSSEDetail>).detail
      if (!detail || detail.type !== 'playback.changed') return
      const next = detail.data as ActivePlaybackSession | null
      if (next && next.title_id) {
        setSession(next)
      } else {
        setSession(null)
      }
    }

    document.addEventListener('visibilitychange', onVisibilityChange)
    window.addEventListener('trackarr:sse', onSSE)
    const interval = sseConnected ? null : window.setInterval(fetchSession, POLL_INTERVAL_MS)

    return () => {
      document.removeEventListener('visibilitychange', onVisibilityChange)
      window.removeEventListener('trackarr:sse', onSSE)
      if (interval !== null) {
        window.clearInterval(interval)
      }
    }
  }, [enabled, sseConnected, fetchSession])

  const sessionKey = session ? `${session.source}:${session.player || ''}:${session.title_id}` : null
  const isDismissed = sessionKey !== null && dismissedKey === sessionKey

  const dismiss = useCallback(() => {
    if (sessionKey) {
      setDismissedKey(sessionKey)
    }
  }, [sessionKey])

  return {
    session: isDismissed ? null : session,
    rawSession: session,
    dismiss,
    refresh: fetchSession,
  }
}
