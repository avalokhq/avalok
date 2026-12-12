// Small pure helpers shared by the Admin tabs.
import type { IdentityProviderKind, Policy, Role } from '../../lib/types'

export type AdminTab = 'users' | 'teams' | 'sso' | 'audit' | 'settings' | 'diagnostics'

export const ADMIN_TABS: readonly AdminTab[] = ['users', 'teams', 'sso', 'audit', 'settings', 'diagnostics']

const RANK: Record<Role, number> = { viewer: 1, operator: 2, editor: 3, admin: 4 }

/** Highest role granted by a list of policies, or undefined when there are none. */
export function highestRole(policies: Pick<Policy, 'role'>[] | undefined): Role | undefined {
  let best: Role | undefined
  for (const p of policies ?? []) if (!best || RANK[p.role] > RANK[best]) best = p.role
  return best
}

export function compareRoles(a: Role | undefined, b: Role | undefined): number {
  return (a ? RANK[a] : 0) - (b ? RANK[b] : 0)
}

export const ROLE_LABEL: Record<Role, string> = {
  viewer: 'Viewer',
  operator: 'Operator',
  editor: 'Editor',
  admin: 'Admin',
}

/** "Jane Doe" → "JD", "ops@acme.io" → "OP". */
export function initials(name: string | undefined, email?: string): string {
  const src = (name || '').trim()
  if (src) {
    const parts = src.split(/\s+/).filter(Boolean)
    const s = parts.length > 1 ? parts[0][0] + parts[parts.length - 1][0] : src.slice(0, 2)
    return s.toUpperCase()
  }
  return (email || '?').slice(0, 2).toUpperCase()
}

export const PROVIDER_KIND_LABEL: Record<IdentityProviderKind, string> = {
  local: 'Local',
  oidc: 'OIDC',
  saml: 'SAML',
}

/** "Mozilla/5.0 (Windows NT 10.0…) Chrome/131…" → "Chrome 131 on Windows". */
export function shortUserAgent(ua: string | undefined): string {
  if (!ua) return 'Unknown device'
  const os =
    /Windows/i.test(ua) ? 'Windows'
      : /iPhone|iPad|iOS/i.test(ua) ? 'iOS'
        : /Android/i.test(ua) ? 'Android'
          : /Mac OS X|Macintosh/i.test(ua) ? 'macOS'
            : /Linux/i.test(ua) ? 'Linux'
              : ''
  const browsers: [RegExp, string][] = [
    [/Edg\/(\d+)/, 'Edge'],
    [/OPR\/(\d+)/, 'Opera'],
    [/Firefox\/(\d+)/, 'Firefox'],
    [/Chrome\/(\d+)/, 'Chrome'],
    [/Version\/(\d+).*Safari/, 'Safari'],
    [/curl\/([\d.]+)/, 'curl'],
  ]
  for (const [re, name] of browsers) {
    const m = ua.match(re)
    if (m) return os ? `${name} ${m[1]} on ${os}` : `${name} ${m[1]}`
  }
  return ua.length > 40 ? ua.slice(0, 40) + '…' : ua
}

/** `datetime-local` value ("2026-03-04T14:05") → RFC 3339 in UTC, or undefined when empty/invalid. */
export function localToRFC3339(v: string): string | undefined {
  if (!v) return undefined
  const d = new Date(v)
  return isNaN(d.getTime()) ? undefined : d.toISOString()
}

export interface SsoUrls {
  redirect: string
  acs: string
  metadata: string
  /** SP entity ID: the metadata URL unless a custom one is set. */
  entity: string
}

/** The values an admin pastes into the IdP, built from the browser origin. */
export function ssoUrls(id: string, origin = window.location.origin): SsoUrls {
  const base = `${origin}/auth/sso/${encodeURIComponent(id || '<id>')}`
  return { redirect: `${base}/callback`, acs: `${base}/acs`, metadata: `${base}/metadata`, entity: `${base}/metadata` }
}

/** Provider IDs: up to 40 lowercase letters, digits and hyphens (same rule as the server). */
export const PROVIDER_ID_RE = /^[a-z0-9][a-z0-9-]{0,39}$/

export function slugify(s: string): string {
  return s.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 40).replace(/-+$/, '')
}

/** Field error from an ApiError's field_errors, accepting `key`, `config.key` or `secret.key`. */
export function fieldError(errors: Record<string, string>, key: string): string | undefined {
  return errors[key] ?? errors[`config.${key}`] ?? errors[`secret.${key}`]
}
