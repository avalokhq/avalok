// Signed-in user context. The provider lives in components/Layout/SessionGate.tsx.
import { createContext, useContext } from 'react'
import type { GlobalRole, Me, Permission, Role } from './types'

export interface SessionValue {
  me: Me
  /** Re-fetch /me (after changing teams, password, ...). */
  refresh: () => Promise<void>
  logout: () => Promise<void>
}

export const SessionContext = createContext<SessionValue | null>(null)

export function useSession(): SessionValue {
  const s = useContext(SessionContext)
  if (!s) throw new Error('useSession must be used inside <SessionGate>')
  return s
}

const RANK: Record<Role, number> = { read: 1, full: 2, admin: 3 }

/** True when `have` is at least `need` (read < full < admin). */
export function roleAtLeast(have: Role | '' | undefined, need: Role): boolean {
  if (!have) return false
  return RANK[have] >= RANK[need]
}

export interface Capabilities {
  admin: boolean
  role: GlobalRole
  /** The caller's global role includes p (admins have every permission). */
  can: (p: Permission) => boolean
  /** Can open the Admin area (read at least one part of it). */
  adminArea: boolean
  /** Signed in, but no access grant covers them yet: nothing to see. */
  noAccess: boolean
  /** Owns at least one product: manages viewer access to it. */
  ownsProducts: boolean
  canDownload: boolean
  canViewFleet: boolean
  canManageFleet: boolean
  canViewCatalog: boolean
  canManageCatalog: boolean
  /** May see every access grant (admins and auditors). */
  canReadAccess: boolean
}

export function capabilities(me: Me): Capabilities {
  const p = me.permissions
  const perms = new Set<Permission>(p.perms ?? [])
  const can = (x: Permission) => p.admin || perms.has(x)
  return {
    admin: p.admin,
    role: p.role ?? (p.admin ? 'admin' : 'member'),
    can,
    adminArea: p.admin || can('users.read') || can('teams.read') || can('audit.read'),
    noAccess: !p.admin && !p.has_access,
    ownsProducts: p.admin || p.owns_products,
    canDownload: p.admin || p.can_download,
    canViewFleet: p.admin || p.can_view_fleet,
    canManageFleet: p.admin || p.can_manage_fleet,
    canViewCatalog: p.admin || p.can_view_catalog,
    canManageCatalog: p.admin || p.can_manage_catalog,
    canReadAccess: p.admin || can('access.read'),
  }
}

export function useCapabilities(): Capabilities {
  return capabilities(useSession().me)
}

/** Current location for `?return_to=` after re-login. */
export function currentReturnTo(): string {
  const { pathname, search, hash } = window.location
  return pathname.startsWith('/login') ? '/' : pathname + search + hash
}

/** Only allow same-origin relative paths as a post-login destination. */
export function safeReturnTo(v: string | null | undefined): string {
  // Browsers drop tabs and line breaks from URLs ("/\t/evil.com" becomes "//evil.com") and
  // treat "\\" like "/", so any of them could turn this into a link to another site.
  // eslint-disable-next-line no-control-regex
  if (!v || !v.startsWith('/') || v.startsWith('//') || /[\\\u0000-\u001f\u007f]/.test(v)) return '/'
  return v
}
