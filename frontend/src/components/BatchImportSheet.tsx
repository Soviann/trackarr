import { useEffect, useMemo, useRef, useState } from 'preact/hooks'
import { route } from 'preact-router'
import clsx from 'clsx'
import { apiFetch } from '../api'
import { useTranslation, type TranslationKey } from '../i18n'
import { routeTo } from '../routes'
import { useTitleStore } from '../store'
import type {
  BatchCreateItem,
  BatchCreateResult,
  BatchCreateResultStatus,
  TitleStatus,
} from '../types'
import { BottomSheet } from './BottomSheet'
import { ErrorBanner } from './ErrorBanner'
import s from './BatchImportSheet.module.css'

export const BATCH_IMPORT_LIMIT = 100

const FULL_URL_RE = /^https?:\/\/\S+$/i
const BARE_MEDIA_URL_RE =
  /^(?:[a-z0-9-]+\.)?(?:imdb\.com|themoviedb\.org|thetvdb\.com|anilist\.co)\/\S+$/i
const TITLE_YEAR_RE = /^(.*?)\s*\((\d{4})\)$/

const STATUS_OPTIONS: ReadonlyArray<{ value: TitleStatus; labelKey: TranslationKey }> = [
  { value: 'plan_to_watch', labelKey: 'status.planToWatch' },
  { value: 'watching', labelKey: 'status.watching' },
  { value: 'completed', labelKey: 'status.completed' },
  { value: 'dropped', labelKey: 'status.dropped' },
]

const RESULT_STATUS_LABELS: Record<BatchCreateResultStatus, TranslationKey> = {
  created: 'batchImport.statusCreated',
  existing: 'batchImport.statusExisting',
  error: 'batchImport.statusError',
}

export function extractBatchLines(rawText: string): string[] {
  return rawText
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line.length > 0)
}

export function parseBatchLine(line: string, status: TitleStatus): BatchCreateItem {
  const trimmed = line.trim()
  if (FULL_URL_RE.test(trimmed) || BARE_MEDIA_URL_RE.test(trimmed)) {
    return { title: '', url: trimmed, status }
  }

  const yearMatch = trimmed.match(TITLE_YEAR_RE)
  if (yearMatch) {
    const parsedTitle = yearMatch[1].trim()
    const parsedYear = Number.parseInt(yearMatch[2], 10)
    if (parsedTitle.length > 0 && parsedYear >= 1800 && parsedYear <= 2100) {
      return { title: parsedTitle, year: parsedYear, status }
    }
  }

  return { title: trimmed, status }
}

export function parseBatchLines(
  rawText: string,
  status: TitleStatus
): { lines: string[]; items: BatchCreateItem[] } {
  const lines = extractBatchLines(rawText)
  const items = lines.map((line) => parseBatchLine(line, status))
  return { lines, items }
}

export interface BatchImportSheetProps {
  open: boolean
  onClose: () => void
}

export function BatchImportSheet({ open, onClose }: BatchImportSheetProps) {
  const { t } = useTranslation()
  const invalidateTitleStore = useTitleStore((st) => st.invalidate)
  const [rawText, setRawText] = useState('')
  const [defaultStatus, setDefaultStatus] = useState<TitleStatus>('plan_to_watch')
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [result, setResult] = useState<BatchCreateResult | null>(null)
  const [submittedLines, setSubmittedLines] = useState<string[]>([])

  const isMountedRef = useRef(true)
  const textareaRef = useRef<HTMLTextAreaElement>(null)

  useEffect(() => {
    isMountedRef.current = true
    return () => {
      isMountedRef.current = false
    }
  }, [])

  useEffect(() => {
    if (!open) return
    setError(null)
    setSubmitting(false)
  }, [open])

  const parsedLines = useMemo(() => extractBatchLines(rawText), [rawText])
  const parsedCount = parsedLines.length
  const isOverLimit = parsedCount > BATCH_IMPORT_LIMIT
  const canSubmit = parsedCount > 0 && !isOverLimit && !submitting

  const resetBatch = () => {
    setRawText('')
    setError(null)
    setResult(null)
    setSubmittedLines([])
  }

  const handleClose = () => {
    if (submitting) return
    if (result !== null) {
      resetBatch()
    }
    onClose()
  }

  const handleNewBatch = () => {
    resetBatch()
    setTimeout(() => textareaRef.current?.focus(), 0)
  }

  const handleSubmit = async () => {
    if (!canSubmit) return

    const { lines, items } = parseBatchLines(rawText, defaultStatus)
    if (items.length === 0 || items.length > BATCH_IMPORT_LIMIT) return

    setSubmitting(true)
    setError(null)

    try {
      const response = await apiFetch<BatchCreateResult>('/titles/batch', {
        method: 'POST',
        body: JSON.stringify({ items }),
      })

      if (response.created > 0) {
        void invalidateTitleStore()
      }

      if (!isMountedRef.current) return
      setSubmittedLines(lines)
      setResult(response)
    } catch (err) {
      if (isMountedRef.current) {
        setError(err instanceof Error && err.message ? err.message : t('batchImport.submitFailed'))
      }
    } finally {
      if (isMountedRef.current) {
        setSubmitting(false)
      }
    }
  }

  const handleResultLinkClick = (e: MouseEvent, titleId: number) => {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button === 1) return
    e.preventDefault()
    // Navigate before closing so BottomSheet sees the new history entry and skips history.back().
    route(routeTo.title(titleId))
    resetBatch()
    onClose()
  }

  return (
    <BottomSheet open={open} onClose={handleClose} ariaLabel={t('batchImport.title')}>
      <div className={s.sheet}>
        <div className={s.header}>
          <h2 className={s.heading}>{t('batchImport.title')}</h2>
          <p className={s.subtitle}>
            {t('batchImport.subtitle', { max: BATCH_IMPORT_LIMIT })}
          </p>
        </div>

        {error && <ErrorBanner message={error} onDismiss={() => setError(null)} />}

        {result === null ? (
          <form
            className={s.form}
            onSubmit={(e) => {
              e.preventDefault()
              void handleSubmit()
            }}
          >
            <div className={s.field}>
              <div className={s.labelRow}>
                <label className={s.label} htmlFor="batch-import-input">
                  {t('batchImport.inputLabel')}
                </label>
                <span
                  id="batch-import-counter"
                  className={clsx(s.counter, isOverLimit && s.counterOver)}
                  aria-live="polite"
                >
                  {t('batchImport.counter', { count: parsedCount, max: BATCH_IMPORT_LIMIT })}
                </span>
              </div>
              <textarea
                ref={textareaRef}
                id="batch-import-input"
                className={clsx(s.textarea, isOverLimit && s.textareaError)}
                value={rawText}
                onInput={(e) => setRawText((e.target as HTMLTextAreaElement).value)}
                placeholder={t('batchImport.inputPlaceholder')}
                rows={7}
                disabled={submitting}
                aria-invalid={isOverLimit || undefined}
                aria-describedby={
                  isOverLimit
                    ? 'batch-import-hint batch-import-counter batch-import-limit-error'
                    : 'batch-import-hint batch-import-counter'
                }
              />
              <p id="batch-import-hint" className={s.hint}>
                {t('batchImport.inputHint')}
              </p>
              {isOverLimit && (
                <p id="batch-import-limit-error" className={s.limitError} role="alert">
                  {t('batchImport.limitExceeded', { max: BATCH_IMPORT_LIMIT })}
                </p>
              )}
            </div>

            <div className={s.field}>
              <label className={s.label} htmlFor="batch-import-status">
                {t('batchImport.statusLabel')}
              </label>
              <select
                id="batch-import-status"
                className={s.select}
                value={defaultStatus}
                disabled={submitting}
                onChange={(e) =>
                  setDefaultStatus((e.target as HTMLSelectElement).value as TitleStatus)
                }
              >
                {STATUS_OPTIONS.map((opt) => (
                  <option key={opt.value} value={opt.value}>
                    {t(opt.labelKey)}
                  </option>
                ))}
              </select>
            </div>

            <div className={s.actions}>
              <button
                type="button"
                className={s.cancelBtn}
                disabled={submitting}
                onClick={handleClose}
              >
                {t('common.cancel')}
              </button>
              <button type="submit" className={s.submitBtn} disabled={!canSubmit}>
                {submitting ? t('batchImport.submitting') : t('batchImport.submit')}
              </button>
            </div>
          </form>
        ) : (
          <div className={s.resultsSection}>
            <div className={s.summaryGrid}>
              <div className={s.summaryCard}>
                <span className={s.summaryValue}>{result.total}</span>
                <span className={s.summaryLabel}>{t('batchImport.summaryTotal')}</span>
              </div>
              <div className={s.summaryCard}>
                <span className={clsx(s.summaryValue, s.valueCreated)}>{result.created}</span>
                <span className={s.summaryLabel}>{t('batchImport.summaryCreated')}</span>
              </div>
              <div className={s.summaryCard}>
                <span className={clsx(s.summaryValue, s.valueExisting)}>{result.existing}</span>
                <span className={s.summaryLabel}>{t('batchImport.summaryExisting')}</span>
              </div>
              <div className={s.summaryCard}>
                <span className={clsx(s.summaryValue, result.failed > 0 && s.valueFailed)}>
                  {result.failed}
                </span>
                <span className={s.summaryLabel}>{t('batchImport.summaryFailed')}</span>
              </div>
            </div>

            <ul className={s.resultList} aria-label={t('batchImport.resultsAria')}>
              {result.items.map((item) => {
                const rawFallback = submittedLines[item.index] ?? ''
                const displayLabel = item.title?.trim() || rawFallback || t('common.untitled')
                const hasLink = typeof item.title_id === 'number' && item.title_id > 0

                return (
                  <li key={`${item.index}-${item.status}`} className={s.resultRow}>
                    <div className={s.resultHeader}>
                      <span
                        className={clsx(
                          s.statusBadge,
                          item.status === 'created' && s.badgeCreated,
                          item.status === 'existing' && s.badgeExisting,
                          item.status === 'error' && s.badgeError
                        )}
                      >
                        {t(RESULT_STATUS_LABELS[item.status])}
                      </span>
                      {hasLink ? (
                        <a
                          href={routeTo.title(item.title_id!)}
                          className={s.resultLink}
                          onClick={(e) => handleResultLinkClick(e, item.title_id!)}
                        >
                          {displayLabel}
                        </a>
                      ) : (
                        <span className={s.resultTitle}>{displayLabel}</span>
                      )}
                    </div>
                    {item.status === 'error' && item.error && (
                      <div className={s.resultError}>{item.error}</div>
                    )}
                  </li>
                )
              })}
            </ul>

            <div className={s.actions}>
              <button type="button" className={s.cancelBtn} onClick={handleNewBatch}>
                {t('batchImport.newBatch')}
              </button>
              <button type="button" className={s.submitBtn} onClick={handleClose}>
                {t('common.close')}
              </button>
            </div>
          </div>
        )}
      </div>
    </BottomSheet>
  )
}
