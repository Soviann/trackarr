import type { PersonRoleFilter } from './types'

/**
 * Single source of truth for SPA routes.
 *
 * - `ROUTE_PATHS`: literal patterns with `:param` placeholders, used by
 *   `<Route path="...">` declarations in `app.tsx`.
 * - `routeTo`: builders that produce concrete URLs for navigation
 *   (`route(routeTo.title(id))`, `<a href={routeTo.title(id)}>`).
 *
 * Why these exist: typo bugs (e.g. `/titles/:id` instead of `/title/:id`)
 * have already shipped to prod. Centralizing kills the bug class.
 */

export const ROUTE_PATHS = {
  home: '/',
  calendar: '/calendar',
  comingUp: '/coming-up',
  continueWatching: '/continue-watching',
  releases: '/releases',
  search: '/search',
  add: '/add',
  stats: '/stats',
  wrapped: '/wrapped',
  wrappedYear: '/wrapped/:year',
  login: '/login',
  setup: '/setup',
  matchReview: '/match-review',
  title: '/title/:id',
  person: '/person/:name',
  publicShare: '/s/:token',
  admin: '/admin',
  adminShares: '/admin/shares',
  adminBackups: '/admin/backups',
  adminSettings: '/admin/settings',
  adminAuth: '/admin/auth',
  adminValidate: '/admin/validate',
  adminTasks: '/admin/tasks',
  adminSeasonAudit: '/admin/season-audit',
  adminDiagnostics: '/admin/diagnostics',
  adminNotifications: '/admin/notifications',
  adminJellyfin: '/admin/jellyfin',
  adminAniList: '/admin/anilist',
  adminArr: '/admin/arr',
  adminHelp: '/admin/help',
  anilistCallback: '/anilist/callback',
} as const

export const routeTo = {
  home: () => '/',
  calendar: () => '/calendar',
  comingUp: () => '/coming-up',
  continueWatching: () => '/continue-watching',
  releases: () => '/releases',
  search: () => '/search',
  add: () => '/add',
  stats: () => '/stats',
  wrapped: (year?: number) => year ? `/wrapped/${year}` : '/wrapped',
  login: () => '/login',
  setup: () => '/setup',
  matchReview: () => '/match-review',
  title: (id: number | string) => `/title/${id}`,
  person: (name: string, role?: PersonRoleFilter): string => {
    const base = `/person/${encodeURIComponent(name.trim())}`
    if (role && role !== 'all') {
      return `${base}?role=${encodeURIComponent(role)}`
    }
    return base
  },
  admin: () => '/admin',
  adminShares: () => '/admin/shares',
  adminBackups: () => '/admin/backups',
  publicShare: (token: string) => `/s/${token}`,
  adminSettings: () => '/admin/settings',
  adminAuth: () => '/admin/auth',
  adminValidate: () => '/admin/validate',
  adminTasks: () => '/admin/tasks',
  adminSeasonAudit: () => '/admin/season-audit',
  adminDiagnostics: () => '/admin/diagnostics',
  adminNotifications: () => '/admin/notifications',
  adminJellyfin: () => '/admin/jellyfin',
  adminAniList: () => '/admin/anilist',
  adminArr: () => '/admin/arr',
  adminHelp: () => '/admin/help',
  anilistCallback: () => '/anilist/callback',
} as const
