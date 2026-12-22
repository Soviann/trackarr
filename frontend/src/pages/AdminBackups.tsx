import { useRef, useState } from 'preact/hooks'
import { AdminHeader } from '../components/AdminHeader'
import { ConfirmationDrawer } from '../components/ConfirmationDrawer'
import { BottomSheet } from '../components/BottomSheet'
import { useApi } from '../hooks/useApi'
import { apiFetch } from '../api'
import { routeTo } from '../routes'
import { formatBytes } from '../utils'
import { useTranslation, getLocaleTag } from '../i18n'
import type { AutomatedBackupsResponse, AutomatedBackupItem } from '../types'
import s from './AdminBackups.module.css'

interface BackupSummaryResult {
  dry_run: boolean
  created: number
  skipped: number
  errors: number
  total: number
  format?: string
  message?: string
}

export function AdminBackups({ path }: { path?: string }) {
  const { t, locale } = useTranslation()

  const fileInputRef = useRef<HTMLInputElement>(null)
  const [isDragging, setIsDragging] = useState(false)
  const [selectedFile, setSelectedFile] = useState<File | null>(null)
  const [previewResult, setPreviewResult] = useState<BackupSummaryResult | null>(null)
  const [showPreviewModal, setShowPreviewModal] = useState(false)
  const [importing, setImporting] = useState(false)
  const [importSuccessMsg, setImportSuccessMsg] = useState<string | null>(null)
  const [importErrorMsg, setImportErrorMsg] = useState<string | null>(null)

  const { data: autoBackupsData, mutate: mutateAutoBackups, setData: setAutoBackupsData } = useApi<AutomatedBackupsResponse>('/admin/backups')
  const [runningBackup, setRunningBackup] = useState(false)
  const [restoreTargetFilename, setRestoreTargetFilename] = useState<string | null>(null)
  const [deleteBackupTarget, setDeleteBackupTarget] = useState<AutomatedBackupItem | null>(null)

  const formatError = (err: unknown) => (err instanceof Error ? err.message : String(err))
  const detectedFormat = previewResult?.format?.trim() ?? ''
  const postAutomatedRestore = (filename: string, dryRun: boolean) =>
    apiFetch<BackupSummaryResult>(`/admin/backups/${encodeURIComponent(filename)}/restore`, {
      method: 'POST',
      body: JSON.stringify({ dry_run: dryRun }),
    })

  const runPreview = async (file: File) => {
    setRestoreTargetFilename(null)
    setSelectedFile(file)
    setImporting(true)
    setImportErrorMsg(null)
    setImportSuccessMsg(null)
    try {
      const formData = new FormData()
      formData.append('file', file)
      const res = await apiFetch<BackupSummaryResult>('/admin/import?dry_run=true', {
        method: 'POST',
        body: formData,
      })
      setPreviewResult(res)
      setShowPreviewModal(true)
    } catch (err: unknown) {
      setImportErrorMsg(formatError(err))
    } finally {
      setImporting(false)
    }
  }

  const handleRunAutomatedBackup = async () => {
    setRunningBackup(true)
    setImportErrorMsg(null)
    setImportSuccessMsg(null)
    try {
      const res = await apiFetch<AutomatedBackupsResponse>('/admin/backups/run', { method: 'POST' })
      setAutoBackupsData({ backups: res.backups ?? [] })
      setImportSuccessMsg(t('admin.autoBackupsRunSuccess'))
      setTimeout(() => setImportSuccessMsg(null), 5000)
    } catch (err: unknown) {
      setImportErrorMsg(formatError(err))
    } finally {
      setRunningBackup(false)
    }
  }

  const handlePreviewAutomatedRestore = async (filename: string) => {
    setSelectedFile(null)
    setRestoreTargetFilename(filename)
    setImporting(true)
    setImportErrorMsg(null)
    setImportSuccessMsg(null)
    try {
      const res = await postAutomatedRestore(filename, true)
      setPreviewResult(res)
      setShowPreviewModal(true)
    } catch (err: unknown) {
      setImportErrorMsg(formatError(err))
      setRestoreTargetFilename(null)
    } finally {
      setImporting(false)
    }
  }

  const handleDeleteAutomatedBackup = async () => {
    if (!deleteBackupTarget) return
    try {
      await apiFetch(`/admin/backups/${encodeURIComponent(deleteBackupTarget.filename)}`, {
        method: 'DELETE',
      })
      await mutateAutoBackups()
    } catch (err: unknown) {
      setImportErrorMsg(formatError(err))
    } finally {
      setDeleteBackupTarget(null)
    }
  }

  const handleExecuteImport = async () => {
    if (!selectedFile && !restoreTargetFilename) return
    setImporting(true)
    try {
      let res: BackupSummaryResult
      if (restoreTargetFilename) {
        res = await postAutomatedRestore(restoreTargetFilename, false)
      } else {
        const formData = new FormData()
        formData.append('file', selectedFile as File)
        res = await apiFetch<BackupSummaryResult>('/admin/import?dry_run=false', {
          method: 'POST',
          body: formData,
        })
      }
      setShowPreviewModal(false)
      setSelectedFile(null)
      setRestoreTargetFilename(null)
      if (fileInputRef.current) fileInputRef.current.value = ''
      setImportSuccessMsg(
        t('admin.importSuccessMsg', {
          created: String(res.created),
          skipped: String(res.skipped),
        })
      )
      setTimeout(() => setImportSuccessMsg(null), 6000)
    } catch (err: unknown) {
      setImportErrorMsg(formatError(err))
    } finally {
      setImporting(false)
    }
  }

  const handleDragOver = (e: DragEvent) => {
    e.preventDefault()
    setIsDragging(true)
  }

  const handleDragLeave = () => {
    setIsDragging(false)
  }

  const handleDrop = (e: DragEvent) => {
    e.preventDefault()
    setIsDragging(false)
    if (e.dataTransfer?.files && e.dataTransfer.files.length > 0) {
      const file = e.dataTransfer.files[0]
      runPreview(file)
    }
  }

  const handleFileSelect = (e: Event) => {
    const input = e.target as HTMLInputElement
    if (input.files && input.files.length > 0) {
      const file = input.files[0]
      runPreview(file)
    }
  }

  const backups = autoBackupsData?.backups ?? []

  return (
    <div className={s.page}>
      <AdminHeader
        title={t('admin.dataManagement')}
        backTo={routeTo.admin()}
        badge={
          backups.length > 0 ? (
            <span className={s.countBadge}>{backups.length}</span>
          ) : undefined
        }
      />

      <main className={s.content}>
        {importSuccessMsg && (
          <div className={`${s.alertBanner} ${s.alertSuccess}`}>
            <span>✅ {importSuccessMsg}</span>
          </div>
        )}

        {importErrorMsg && (
          <div className={`${s.alertBanner} ${s.alertError}`}>
            <span>⚠️ {importErrorMsg}</span>
          </div>
        )}

        <div className={s.backupBox}>
          {/* 1-Click Export */}
          <div className={s.backupHeader}>
            <span className={s.backupSubTitle}>{t('admin.exportTitle')}</span>
            <span className={s.backupSubDesc}>{t('admin.exportDesc')}</span>
          </div>

          <div className={s.exportButtonsRow}>
            <a href="/api/admin/export/json" download className={s.exportBtn}>
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
                <polyline points="14 2 14 8 20 8" />
                <line x1="12" y1="18" x2="12" y2="12" />
                <line x1="9" y1="15" x2="15" y2="15" />
              </svg>
              <span>{t('admin.exportJson')}</span>
            </a>

            <a href="/api/admin/export/sqlite" download className={s.exportBtn}>
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <ellipse cx="12" cy="5" rx="9" ry="3" />
                <path d="M21 12c0 1.66-4 3-9 3s-9-1.34-9-3" />
                <path d="M3 5v14c0 1.66 4 3 9 3s9-1.34 9-3V5" />
              </svg>
              <span>{t('admin.exportSqlite')}</span>
            </a>

            <a href="/api/admin/export/csv" download className={s.exportBtn}>
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
                <polyline points="14 2 14 8 20 8" />
                <rect x="8" y="12" width="8" height="6" />
              </svg>
              <span>{t('admin.exportCsv')}</span>
            </a>

            <a href="/api/admin/export/trakt" download className={s.exportBtn}>
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <polyline points="23 4 23 10 17 10" />
                <path d="M20.49 15a9 9 0 1 1-2.12-9.36L23 10" />
              </svg>
              <span>{t('admin.exportTrakt')}</span>
            </a>
          </div>

          <div className={s.importDivider} />

          {/* Import Dropzone */}
          <div className={s.backupHeader}>
            <span className={s.backupSubTitle}>{t('admin.importTitle')}</span>
            <span className={s.backupSubDesc}>{t('admin.importDesc')}</span>
          </div>

          <div
            className={`${s.dropzone} ${isDragging ? s.dropzoneActive : ''}`}
            onDragOver={handleDragOver}
            onDragLeave={handleDragLeave}
            onDrop={handleDrop}
            onClick={() => fileInputRef.current?.click()}
          >
            <input
              ref={fileInputRef}
              type="file"
              accept=".zip,.json,.csv"
              style={{ display: 'none' }}
              onChange={handleFileSelect}
            />
            <div className={s.dropzoneIcon}>
              <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
                <polyline points="17 8 12 3 7 8" />
                <line x1="12" y1="3" x2="12" y2="15" />
              </svg>
            </div>
            <div className={s.dropzoneText}>
              <span className={s.dropzonePrimary}>{t('admin.importDropzone')}</span>
              <span className={s.dropzoneSecondary}>{t('admin.importFormats')}</span>
            </div>
          </div>

          <div className={s.importDivider} />

          {/* Automated Daily Backups Vault */}
          <div className={s.autoBackupHeaderRow}>
            <div className={s.backupHeader}>
              <span className={s.backupSubTitle}>{t('admin.autoBackupsTitle')}</span>
              <span className={s.backupSubDesc}>{t('admin.autoBackupsDesc')}</span>
            </div>
            <button
              type="button"
              className={s.autoBackupRunBtn}
              onClick={handleRunAutomatedBackup}
              disabled={runningBackup}
            >
              {runningBackup ? t('admin.autoBackupsRunning') : t('admin.autoBackupsRunBtn')}
            </button>
          </div>

          {backups.length === 0 ? (
            <div className={s.autoBackupInfo}>{t('admin.autoBackupsEmpty')}</div>
          ) : (
            <div className={s.autoBackupList}>
              {backups.map(item => (
                <div key={item.filename} className={s.autoBackupRow}>
                  <div className={s.autoBackupMeta}>
                    <span className={s.autoBackupBadge}>{item.format}</span>
                    <span className={s.autoBackupName}>{item.filename}</span>
                    <span className={s.autoBackupInfo}>
                      {formatBytes(item.size_bytes, locale)} · {new Date(item.created_at).toLocaleString(getLocaleTag())}
                      {!item.valid_header ? ` · ⚠️ ${t('admin.autoBackupsInvalidHeader')}` : ''}
                    </span>
                  </div>
                  <div className={s.autoBackupActions}>
                    <a
                      href={`/api/admin/backups/${encodeURIComponent(item.filename)}`}
                      download
                      className={s.autoBackupActionBtn}
                    >
                      {t('admin.autoBackupsDownload')}
                    </a>
                    {item.format === 'json' && (
                      <button
                        type="button"
                        className={s.autoBackupActionBtn}
                        onClick={() => handlePreviewAutomatedRestore(item.filename)}
                        disabled={importing}
                      >
                        {t('admin.autoBackupsRestore')}
                      </button>
                    )}
                    <button
                      type="button"
                      className={s.autoBackupDeleteBtn}
                      onClick={() => setDeleteBackupTarget(item)}
                    >
                      {t('admin.autoBackupsDelete')}
                    </button>
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      </main>

      {/* DELETE AUTOMATED BACKUP CONFIRMATION */}
      <ConfirmationDrawer
        open={Boolean(deleteBackupTarget)}
        onClose={() => setDeleteBackupTarget(null)}
        onConfirm={handleDeleteAutomatedBackup}
        title={t('admin.autoBackupsDeleteTitle')}
        description={t('admin.autoBackupsDeleteDesc', { filename: deleteBackupTarget?.filename ?? '' })}
        confirmText={t('admin.autoBackupsDelete')}
        cancelText={t('common.cancel')}
      />

      {/* DRY-RUN PREVIEW BOTTOM SHEET */}
      <BottomSheet
        open={showPreviewModal}
        onClose={() => {
          if (!importing) {
            setShowPreviewModal(false)
            setSelectedFile(null)
            setRestoreTargetFilename(null)
          }
        }}
        ariaLabel={t('admin.importPreviewTitle')}
      >
        <div className={s.previewSheet}>
          <div className={s.previewTitle}>{t('admin.importPreviewTitle')}</div>
          <div className={s.previewDesc}>{t('admin.importPreviewDesc')}</div>

          {(selectedFile || restoreTargetFilename || detectedFormat) && (
            <div className={s.previewMetaRow}>
              {(selectedFile || restoreTargetFilename) && (
                <div className={s.previewFileBadge}>
                  📁 <span>{selectedFile ? selectedFile.name : restoreTargetFilename}</span>
                  {selectedFile ? ` (${formatBytes(selectedFile.size, locale)})` : ''}
                </div>
              )}
              {detectedFormat && (
                <div className={s.previewFormatBadge}>
                  {t('admin.importDetectedFormat', { format: detectedFormat })}
                </div>
              )}
            </div>
          )}

          {previewResult && (
            <div className={s.previewGrid}>
              <div className={s.previewStatCard}>
                <span className={s.previewStatNum}>{previewResult.total}</span>
                <span className={s.previewStatLabel}>{t('admin.importTotal')}</span>
              </div>
              <div className={s.previewStatCard}>
                <span className={`${s.previewStatNum} ${s.previewStatNumCreated}`}>
                  +{previewResult.created}
                </span>
                <span className={s.previewStatLabel}>{t('admin.importToCreate')}</span>
              </div>
              <div className={s.previewStatCard}>
                <span className={`${s.previewStatNum} ${s.previewStatNumSkipped}`}>
                  {previewResult.skipped}
                </span>
                <span className={s.previewStatLabel}>{t('admin.importToSkip')}</span>
              </div>
            </div>
          )}

          <div className={s.previewActions}>
            <button
              type="button"
              className={s.previewCancelBtn}
              onClick={() => {
                setShowPreviewModal(false)
                setSelectedFile(null)
                setRestoreTargetFilename(null)
              }}
              disabled={importing}
            >
              {t('common.cancel')}
            </button>
            <button
              type="button"
              className={s.previewConfirmBtn}
              onClick={handleExecuteImport}
              disabled={importing || previewResult?.created === 0}
            >
              {importing ? (
                <>
                  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" style={{ animation: 'spin 1s linear infinite' }}>
                    <line x1="12" y1="2" x2="12" y2="6" />
                    <line x1="12" y1="18" x2="12" y2="22" />
                    <line x1="4.93" y1="4.93" x2="7.76" y2="7.76" />
                    <line x1="16.24" y1="16.24" x2="19.07" y2="19.07" />
                    <line x1="2" y1="12" x2="6" y2="12" />
                    <line x1="18" y1="12" x2="22" y2="12" />
                  </svg>
                  <span>{t('admin.importRunning')}</span>
                </>
              ) : (
                <span>{t('admin.importConfirmBtn')}</span>
              )}
            </button>
          </div>
        </div>
      </BottomSheet>
    </div>
  )
}
