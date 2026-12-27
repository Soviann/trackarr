import { useEffect, useState } from 'preact/hooks'

export interface TrackarrSSEDetail {
  type: string
  data: unknown
}

const SSE_EVENT_TYPES = [
  'playback.changed',
  'title.mutated',
  'refresh.progress',
  'counts.changed',
  'notification.created',
  'notification.read',
] as const
const MAX_CONSECUTIVE_ERRORS = 3

function dispatchSSE(type: string, data: unknown) {
  if (typeof window === 'undefined') return
  window.dispatchEvent(new CustomEvent<TrackarrSSEDetail>('trackarr:sse', { detail: { type, data } }))
}

export function useEventStream(enabled = true): { connected: boolean } {
  const [connected, setConnected] = useState(false)

  useEffect(() => {
    if (!enabled || typeof window === 'undefined' || typeof EventSource === 'undefined') {
      setConnected(false)
      return
    }

    let es: EventSource | null = null
    let consecutiveErrors = 0
    let stopped = false
    let stoppedOnErrors = false
    const bc = typeof BroadcastChannel !== 'undefined' ? new BroadcastChannel('trackarr-events') : null

    if (bc) {
      bc.onmessage = (ev: MessageEvent) => {
        if (ev.data && typeof ev.data.type === 'string') {
          dispatchSSE(ev.data.type, ev.data.data)
        }
      }
    }

    const closeES = () => {
      if (es) {
        es.close()
        es = null
      }
      setConnected(false)
    }

    const connect = () => {
      if (stopped || es || document.visibilityState === 'hidden') return
      const source = new EventSource('/api/events', { withCredentials: true })
      es = source

      source.onopen = () => {
        consecutiveErrors = 0
        stoppedOnErrors = false
        setConnected(true)
      }

      for (const evtType of SSE_EVENT_TYPES) {
        source.addEventListener(evtType, (ev: MessageEvent) => {
          let parsed: unknown = null
          try {
            parsed = ev.data ? JSON.parse(ev.data) : null
          } catch {
            parsed = ev.data
          }
          dispatchSSE(evtType, parsed)
          if (bc) {
            try {
              bc.postMessage({ type: evtType, data: parsed })
            } catch {
              // ignore BroadcastChannel errors
            }
          }
        })
      }

      source.onerror = () => {
        consecutiveErrors += 1
        setConnected(false)
        if (consecutiveErrors >= MAX_CONSECUTIVE_ERRORS) {
          stoppedOnErrors = true
          closeES()
        }
      }
    }

    const onVisibility = () => {
      if (document.visibilityState === 'hidden') {
        closeES()
      } else if (!stoppedOnErrors) {
        connect()
      }
    }

    document.addEventListener('visibilitychange', onVisibility)
    connect()

    return () => {
      stopped = true
      document.removeEventListener('visibilitychange', onVisibility)
      closeES()
      if (bc) {
        bc.close()
      }
    }
  }, [enabled])

  return { connected }
}
