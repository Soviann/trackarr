import { useState, useMemo } from 'preact/hooks'
import { route } from 'preact-router'
import type { PersonRole } from '../types'
import { routeTo } from '../routes'
import { useTranslation, type TranslationKey } from '../i18n'
import s from '../pages/TitleDetail.module.css'

interface CreditItem {
  name: string
  role: string
}

function parseJSON<T>(json: string | null): T | null {
  if (!json) return null
  try {
    return JSON.parse(json)
  } catch {
    return null
  }
}

const CREW_ROLE_MAP: Record<string, { filter: PersonRole; labelKey: TranslationKey }> = {
  Director: { filter: 'director', labelKey: 'stats.director' },
  Writer: { filter: 'writer', labelKey: 'stats.writer' },
  Composer: { filter: 'composer', labelKey: 'stats.composer' },
}

function getCrewRoleMeta(role: string): { filter: PersonRole; labelKey: TranslationKey } | undefined {
  return Object.prototype.hasOwnProperty.call(CREW_ROLE_MAP, role) ? CREW_ROLE_MAP[role] : undefined
}

const DEFAULT_ACTORS_LIMIT = 10

export interface TitleDetailCastCrewProps {
  credits: string | null
}

export function TitleDetailCastCrew({ credits: rawCredits }: TitleDetailCastCrewProps) {
  const { t } = useTranslation()
  const [castExpanded, setCastExpanded] = useState(false)

  const credits = useMemo(() => {
    const raw = parseJSON<CreditItem[]>(rawCredits)
    return Array.isArray(raw) ? raw : null
  }, [rawCredits])

  const crew = useMemo(
    () =>
      credits?.flatMap((credit) => {
        const roleMeta = getCrewRoleMeta(credit.role)
        return roleMeta ? [{ credit, roleMeta }] : []
      }) ?? [],
    [credits]
  )

  const actors = useMemo(
    () => credits?.filter((c) => getCrewRoleMeta(c.role) === undefined) ?? [],
    [credits]
  )

  if (!credits || credits.length === 0) return null

  const handlePersonClick = (e: MouseEvent, href: string) => {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button === 1) return
    e.preventDefault()
    e.stopPropagation()
    route(href)
  }

  return (
    <div className={s.card}>
      <div className={s.cardLabel}>{t('details.castCrew')}</div>

      {/* Crew (Director, Writer, Composer) */}
      {crew.length > 0 && (
        <div className={s.castList}>
          {crew.map(({ credit, roleMeta }) => {
            const href = routeTo.person(credit.name, roleMeta.filter)
            return (
              <div key={`crew-${credit.name}-${credit.role}`} className={s.castEntry}>
                <a
                  href={href}
                  className={s.castPerson}
                  onClick={(e) => handlePersonClick(e, href)}
                >
                  {credit.name}
                </a>
                <span className={s.castRole}>{t(roleMeta.labelKey)}</span>
              </div>
            )
          })}
        </div>
      )}

      {/* Actors */}
      {actors.length > 0 && (
        <div className={crew.length > 0 ? s.castSection : undefined}>
          {crew.length > 0 && <div className={s.castSubLabel}>{t('details.actors')}</div>}
          <div className={s.castList}>
            {(castExpanded ? actors : actors.slice(0, DEFAULT_ACTORS_LIMIT)).map((c) => {
              const href = routeTo.person(c.name, 'actor')
              const roleLabel = !c.role || c.role === 'Actor' ? t('stats.actor') : c.role
              return (
                <div key={`actor-${c.name}-${c.role}`} className={s.castEntry}>
                  <a
                    href={href}
                    className={s.castPerson}
                    onClick={(e) => handlePersonClick(e, href)}
                  >
                    {c.name}
                  </a>
                  <span className={s.castRole}>{roleLabel}</span>
                </div>
              )
            })}
          </div>
          {actors.length > DEFAULT_ACTORS_LIMIT && (
            <button
              type="button"
              className={s.castToggle}
              onClick={() => setCastExpanded(!castExpanded)}
            >
              {castExpanded ? t('details.showLess') : t('details.showMore')}
            </button>
          )}
        </div>
      )}
    </div>
  )
}
