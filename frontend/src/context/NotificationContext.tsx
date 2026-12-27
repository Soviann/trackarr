import { createContext } from 'preact'
import { useContext } from 'preact/hooks'
import type { ComponentChildren } from 'preact'

export interface NotificationBellContextValue {
  unreadCount: number
  open: () => void
}

const defaultNotificationBellContext: NotificationBellContextValue = {
  unreadCount: 0,
  open: () => {},
}

const NotificationBellContext = createContext<NotificationBellContextValue>(defaultNotificationBellContext)

export function NotificationBellProvider({
  unreadCount,
  open,
  children,
}: NotificationBellContextValue & { children: ComponentChildren }) {
  return (
    <NotificationBellContext.Provider value={{ unreadCount, open }}>
      {children}
    </NotificationBellContext.Provider>
  )
}

export function useNotificationBell(): NotificationBellContextValue {
  return useContext(NotificationBellContext)
}
