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

const RANK: Record<Role, number> = { viewer: 1, operator: 2, editor: 3, admin: 4 }

/** True when `have` is at least `need` (viewer < operator < editor < admin). */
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
  /** Signed in but not in any team and not an admin: nothing to see yet. */
  noAccess: boolean
  canManageFleet: boolean
  canCreateServices: boolean
  canCreateSources: boolean
}

export function capabilities(me: Me): Capabilities {
  const p = me.permissions
  const perms = new Set<Permission>(p.perms ?? [])
  const can = (x: Permission) => p.admin || perms.has(x)
  return {
    admin: p.admin,
    role: p.role ?? (p.admin ? 'admin' : 'observer'),
    can,
    adminArea: p.admin || can('users.read') || can('teams.read') || can('audit.read'),
    noAccess: !p.admin && !p.max_role,
    canManageFleet: p.admin || p.can_create_sources,
    canCreateServices: p.admin || p.can_create_services,
    canCreateSources: p.admin || p.can_create_sources,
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
  if (!v || !v.startsWith('/') || v.startsWith('//')) return '/'
  return v
}
