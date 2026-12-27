import clsx from 'clsx'
import { useTranslation } from '../i18n'
import s from './NotificationBell.module.css'

export interface NotificationBellProps {
  variant: 'header' | 'sidebar'
  unreadCount: number
  collapsed?: boolean
  onClick: () => void
}

function formatBadgeCount(count: number): string {
  return count > 99 ? '99+' : String(count)
}

export function NotificationBell({
  variant,
  unreadCount,
  collapsed = false,
  onClick,
}: NotificationBellProps) {
  const { t } = useTranslation()
  const safeCount = Number.isFinite(unreadCount) && unreadCount > 0 ? Math.floor(unreadCount) : 0
  const hasUnread = safeCount > 0
  const badgeLabel = hasUnread ? formatBadgeCount(safeCount) : ''
  const ariaLabel = t('notificationsCenter.bellAria', { count: safeCount })
  const label = t('notificationsCenter.bellLabel')

  const bellIcon = (
    <svg
      width="20"
      height="20"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="2"
      stroke-linecap="round"
      stroke-linejoin="round"
      aria-hidden="true"
    >
      <path d="M18 8A6 6 0 0 0 6 8c0 7-3 9-3 9h18s-3-2-3-9" />
      <path d="M13.73 21a2 2 0 0 1-3.46 0" />
    </svg>
  )

  if (variant === 'sidebar') {
    return (
      <button
        type="button"
        onClick={onClick}
        className={clsx(s.sidebarBtn, collapsed && s.sidebarBtnCollapsed)}
        aria-label={ariaLabel}
        title={collapsed ? ariaLabel : undefined}
      >
        <span className={s.sidebarIconWrapper}>
          {bellIcon}
          {collapsed && hasUnread && (
            <span className={s.sidebarBadgeCompact} aria-hidden="true">
              {badgeLabel}
            </span>
          )}
        </span>
        {!collapsed && <span className={s.sidebarLabel}>{label}</span>}
        {!collapsed && hasUnread && (
          <span className={s.sidebarBadge} aria-hidden="true">
            {badgeLabel}
          </span>
        )}
      </button>
    )
  }

  return (
    <button
      type="button"
      onClick={onClick}
      className={s.headerBtn}
      aria-label={ariaLabel}
    >
      {bellIcon}
      {hasUnread && (
        <span className={s.headerBadge} aria-hidden="true">
          {badgeLabel}
        </span>
      )}
    </button>
  )
}
