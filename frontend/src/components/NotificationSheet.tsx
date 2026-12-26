import { route } from 'preact-router'
import clsx from 'clsx'
import { BottomSheet } from './BottomSheet'
import { ErrorBanner } from './ErrorBanner'
import { getLocaleTag, useTranslation } from '../i18n'
import type { NotificationLogItem } from '../types'
import s from './NotificationSheet.module.css'

export function isSafeInternalURL(url: string | null | undefined): boolean {
  if (!url) return false
  if (!url.startsWith('/') || url.startsWith('//') || url.startsWith('/\\')) return false
  return !/[\u0000-\u001f\u007f]/.test(url)
}

export interface NotificationSheetProps {
  open: boolean
  onClose: () => void
  items: NotificationLogItem[]
  unreadCount: number
  loading: boolean
  error: string | null
  markingAll: boolean
  onRefresh: () => void | Promise<void>
  onMarkRead: (id: number) => void | Promise<void>
  onMarkAllRead: () => void | Promise<void>
}

export function NotificationSheet({
  open,
  onClose,
  items,
  unreadCount,
  loading,
  error,
  markingAll,
  onRefresh,
  onMarkRead,
  onMarkAllRead,
}: NotificationSheetProps) {
  const { t, locale } = useTranslation()

  const formatTimestamp = (raw: string): string => {
    const parsed = new Date(raw)
    if (Number.isNaN(parsed.getTime())) return ''
    try {
      return new Intl.DateTimeFormat(getLocaleTag(locale), {
        dateStyle: 'short',
        timeStyle: 'short',
      }).format(parsed)
    } catch {
      return parsed.toLocaleString()
    }
  }

  const getStatusMeta = (item: NotificationLogItem): { label: string; className: string } => {
    if (item.deferred || item.status === 'deferred') {
      return { label: t('notificationsCenter.statusDeferred'), className: s.statusDeferred }
    }
    if (item.status === 'failed') {
      return { label: t('notificationsCenter.statusFailed'), className: s.statusFailed }
    }
    if (item.status === 'skipped') {
      return { label: t('notificationsCenter.statusSkipped'), className: s.statusSkipped }
    }
    return { label: t('notificationsCenter.statusSent'), className: s.statusSent }
  }

  const handleItemClick = (item: NotificationLogItem) => {
    if (!item.read_at) {
      void onMarkRead(item.id)
    }
    if (isSafeInternalURL(item.url)) {
      onClose()
      route(item.url)
    }
  }

  return (
    <BottomSheet open={open} onClose={onClose} ariaLabel={t('notificationsCenter.title')}>
      <div className={s.container}>
        <div className={s.header}>
          <div className={s.titleGroup}>
            <h2 className={s.title}>{t('notificationsCenter.title')}</h2>
            {unreadCount > 0 && (
              <span className={s.unreadPill}>
                {t('notificationsCenter.unreadCountLabel', { count: unreadCount })}
              </span>
            )}
          </div>
          <div className={s.headerActions}>
            <button
              type="button"
              className={s.markAllBtn}
              disabled={unreadCount === 0 || markingAll}
              onClick={() => {
                if (unreadCount === 0 || markingAll) return
                void onMarkAllRead()
              }}
            >
              {t('notificationsCenter.markAllRead')}
            </button>
            <button
              type="button"
              className={s.closeBtn}
              onClick={onClose}
              aria-label={t('common.close')}
            >
              <svg
                width="18"
                height="18"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="2"
                stroke-linecap="round"
                stroke-linejoin="round"
                aria-hidden="true"
              >
                <line x1="18" y1="6" x2="6" y2="18" />
                <line x1="6" y1="6" x2="18" y2="18" />
              </svg>
            </button>
          </div>
        </div>

        {error && (
          <div className={s.errorWrap}>
            <ErrorBanner message={error} onRetry={() => void onRefresh()} />
          </div>
        )}

        <div className={s.body}>
          {loading && items.length === 0 ? (
            <div className={s.stateBox} role="status">
              {t('common.loading')}
            </div>
          ) : !error && items.length === 0 ? (
            <div className={s.stateBox}>
              <div className={s.emptyTitle}>{t('notificationsCenter.emptyTitle')}</div>
              <p className={s.emptyDesc}>{t('notificationsCenter.emptyDesc')}</p>
            </div>
          ) : (
            <ul className={s.list}>
              {items.map((item) => {
                const isUnread = !item.read_at
                const safeLink = isSafeInternalURL(item.url)
                const isInteractive = safeLink || isUnread
                const statusMeta = getStatusMeta(item)
                const timestamp = formatTimestamp(item.created_at)

                const content = (
                  <>
                    <div className={s.rowTop}>
                      <div className={s.rowTitleWrap}>
                        {isUnread && (
                          <span
                            className={s.unreadDot}
                            role="img"
                            aria-label={t('notificationsCenter.unreadDotLabel')}
                          />
                        )}
                        <span className={s.rowTitle}>{item.title}</span>
                      </div>
                      <span className={clsx(s.statusBadge, statusMeta.className)}>
                        {statusMeta.label}
                      </span>
                    </div>
                    {item.body && <p className={s.rowBody}>{item.body}</p>}
                    <div className={s.rowFooter}>
                      <span className={s.timestamp}>{timestamp}</span>
                      {safeLink && (
                        <span className={s.openHint}>
                          {t('notificationsCenter.openLinkHint')}
                          <span aria-hidden="true"> ›</span>
                        </span>
                      )}
                    </div>
                  </>
                )

                return (
                  <li key={item.id} className={s.listItem}>
                    {isInteractive ? (
                      <button
                        type="button"
                        className={clsx(s.row, s.rowInteractive, isUnread && s.rowUnread)}
                        onClick={() => handleItemClick(item)}
                      >
                        {content}
                      </button>
                    ) : (
                      <div className={clsx(s.row, isUnread && s.rowUnread)}>
                        {content}
                      </div>
                    )}
                  </li>
                )
              })}
            </ul>
          )}
        </div>
      </div>
    </BottomSheet>
  )
}
