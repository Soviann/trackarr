import { useState } from 'preact/hooks'
import { AdminHeader } from '../components/AdminHeader'
import { CoverImage } from '../components/CoverImage'
import { TypeBadge } from '../components/TypeBadge'
import { ErrorBanner } from '../components/ErrorBanner'
import { useApi } from '../hooks/useApi'
import { apiFetch } from '../api'
import { routeTo } from '../routes'
import { useTranslation, getLocaleTag } from '../i18n'
import type { TitleShareWithTitle } from '../types'
import s from './AdminShares.module.css'

export function AdminShares({ path }: { path?: string }) {
  const { t, locale } = useTranslation()
  const { data: shares, loading, error, mutate } = useApi<TitleShareWithTitle[]>('/admin/shares')
  const [copiedId, setCopiedId] = useState<number | null>(null)
  const [revokingId, setRevokingId] = useState<number | null>(null)
  const [toast, setToast] = useState<string | null>(null)
  const [actionError, setActionError] = useState<string | null>(null)

  const items = shares ?? []

  const formatDate = (iso: string) => {
    try {
      return new Date(iso).toLocaleDateString(getLocaleTag(locale), {
        year: 'numeric',
        month: 'short',
        day: 'numeric',
      })
    } catch {
      return iso
    }
  }

  const handleCopy = async (item: TitleShareWithTitle) => {
    const url = `${window.location.origin}${item.share_url}`
    try {
      await navigator.clipboard.writeText(url)
      setCopiedId(item.id)
      setTimeout(() => setCopiedId(prev => (prev === item.id ? null : prev)), 2000)
    } catch {
      setActionError(t('share.shareError'))
    }
  }

  const handleRevoke = async (item: TitleShareWithTitle) => {
    setRevokingId(item.id)
    setActionError(null)
    try {
      await apiFetch(`/admin/shares/${item.id}`, { method: 'DELETE' })
      mutate()
      setToast(t('share.revokedToast'))
      setTimeout(() => setToast(null), 2500)
    } catch (err) {
      setActionError(err instanceof Error ? err.message : t('common.error'))
    } finally {
      setRevokingId(null)
    }
  }

  return (
    <div className={s.page}>
      <AdminHeader
        title={t('share.adminTitle')}
        backTo={routeTo.admin()}
        badge={
          items.length > 0 ? (
            <span className={s.countBadge}>
              {t('share.activeCount', { count: items.length })}
            </span>
          ) : undefined
        }
      />

      <main className={s.content}>
        <p className={s.subtitle}>{t('share.adminSubtitle')}</p>

        {error && <ErrorBanner message={error} />}
        {actionError && <ErrorBanner message={actionError} onDismiss={() => setActionError(null)} />}

        {!loading && items.length === 0 && (
          <div className={s.emptyCard}>
            <h2 className={s.emptyTitle}>{t('share.adminEmpty')}</h2>
            <p className={s.emptyHint}>{t('share.adminEmptyHint')}</p>
          </div>
        )}

        {items.length > 0 && (
          <div className={s.list}>
            {items.map(item => (
              <div key={item.id} className={s.rowCard}>
                <a href={routeTo.title(item.title_id)} className={s.thumbLink}>
                  <CoverImage
                    coverUrl={item.cover_url}
                    alt={item.title_name}
                    type={item.title_type}
                    is_anime={item.is_anime}
                  />
                </a>
                <div className={s.info}>
                  <a href={routeTo.title(item.title_id)} className={s.titleLink}>
                    {item.title_name}
                  </a>
                  <div className={s.meta}>
                    <TypeBadge type={item.title_type} />
                    {item.year > 0 && <span>{item.year}</span>}
                    <span>{t('share.sharedOn', { date: formatDate(item.created_at) })}</span>
                    <span className={s.prefixChip}>{item.token_prefix}…</span>
                  </div>
                </div>
                <div className={s.actions}>
                  {item.share_url && (
                    <button
                      type="button"
                      className={s.actionBtn}
                      onClick={() => handleCopy(item)}
                    >
                      {copiedId === item.id ? t('share.copied') : t('share.copyLink')}
                    </button>
                  )}
                  <button
                    type="button"
                    className={`${s.actionBtn} ${s.revokeBtn}`}
                    disabled={revokingId === item.id}
                    onClick={() => handleRevoke(item)}
                  >
                    {t('share.revoke')}
                  </button>
                </div>
              </div>
            ))}
          </div>
        )}
      </main>

      {toast && <div className={s.toast}>{toast}</div>}
    </div>
  )
}
