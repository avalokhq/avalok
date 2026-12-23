// Static entries for the Ctrl/Cmd+K palette: pages, tabs, settings and actions, each
// deep-linking to the exact tab or setting (never just the page).
import type { Capabilities } from './session'

export type Need = 'admin' | 'adminArea' | 'access' | 'catalog' | 'fleet' | 'local'

export interface StaticEntry {
  id: string
  title: string
  /** Where it lives, shown on the right ("Admin › Settings"). */
  section: string
  to?: string
  /** Named action handled by the dialog instead of a link. */
  action?: 'shortcuts' | 'logout'
  keywords?: string
  need?: Need
  kind: 'page' | 'setting' | 'action'
}

const setting = (key: string, title: string, keywords: string): StaticEntry => ({
  id: `setting:${key}`,
  title,
  section: 'Admin › Settings',
  to: `/admin?tab=settings&focus=${key}`,
  keywords,
  need: 'adminArea',
  kind: 'setting',
})

export const STATIC_ENTRIES: StaticEntry[] = [
  { id: 'products', title: 'Products', section: 'Pages', to: '/products', keywords: 'product project application namespace group container', kind: 'page' },
  { id: 'catalog', title: 'Catalog', section: 'Pages', to: '/', keywords: 'home services', need: 'catalog', kind: 'page' },
  { id: 'tail', title: 'Live tail', section: 'Pages', to: '/tail', keywords: 'stream follow logs', kind: 'page' },
  { id: 'files', title: 'Browse files', section: 'Pages', to: '/files', keywords: 'archive object storage s3 read download search grep', kind: 'page' },

  { id: 'fleet-connections', title: 'Connections', section: 'Fleet', to: '/fleet?tab=connections', keywords: 'kubernetes cluster s3 azure gcs ssh winrm', need: 'fleet', kind: 'page' },
  { id: 'fleet-add-connection', title: 'Add a connection', section: 'Fleet › Connections', to: '/fleet?tab=connections', keywords: 'new connect cluster bucket server', need: 'admin', kind: 'action' },
  { id: 'fleet-agents', title: 'Agents', section: 'Fleet', to: '/fleet?tab=agents', keywords: 'vm host machine', need: 'fleet', kind: 'page' },
  { id: 'fleet-enroll', title: 'Enroll agent', section: 'Fleet › Agents', to: '/fleet?tab=agents&enroll=1', keywords: 'install add vm host token', need: 'admin', kind: 'action' },
  { id: 'fleet-sources', title: 'Sources', section: 'Fleet', to: '/fleet?tab=sources', keywords: 'log source manage', need: 'fleet', kind: 'page' },

  { id: 'admin-users', title: 'Users', section: 'Admin', to: '/admin?tab=users', keywords: 'people accounts disable sessions local', need: 'adminArea', kind: 'page' },
  { id: 'admin-add-user', title: 'Add user', section: 'Admin › Users', to: '/admin?tab=users&add=1', keywords: 'invite create local account password new person onboard', need: 'admin', kind: 'action' },
  { id: 'admin-import-users', title: 'Import users', section: 'Admin › Users', to: '/admin?tab=users&add=bulk', keywords: 'bulk csv invite many onboard', need: 'admin', kind: 'action' },
  { id: 'admin-users-password-only', title: 'Users with only a password', section: 'Admin › Users', to: '/admin?tab=users&kind=password_only', keywords: 'local sign-in no sso migrate lockout', need: 'adminArea', kind: 'page' },
  { id: 'admin-users-sso-only', title: 'Users with only single sign-on', section: 'Admin › Users', to: '/admin?tab=users&kind=sso_only', keywords: 'sso oidc saml no password migrate lockout', need: 'adminArea', kind: 'page' },
  { id: 'admin-teams', title: 'Teams', section: 'Admin', to: '/admin?tab=teams', keywords: 'groups members idp', need: 'adminArea', kind: 'page' },
  { id: 'admin-access', title: 'Access grants', section: 'Admin', to: '/admin?tab=access', keywords: 'rbac permissions owner viewer grant product labels share', need: 'access', kind: 'page' },
  { id: 'admin-give-access', title: 'Give access', section: 'Admin › Access', to: '/admin?tab=access&new=1', keywords: 'grant owner viewer share product team', need: 'admin', kind: 'action' },
  { id: 'admin-roles', title: 'Built-in roles', section: 'Admin › Teams', to: '/admin?tab=teams&roles=1', keywords: 'admin auditor member guest permissions rbac account type', need: 'adminArea', kind: 'page' },
  { id: 'admin-sso', title: 'SSO settings', section: 'Admin', to: '/admin?tab=sso', keywords: 'single sign-on oidc saml okta entra azure ad google identity provider login', need: 'admin', kind: 'page' },
  { id: 'admin-audit', title: 'Audit log', section: 'Admin', to: '/admin?tab=audit', keywords: 'history events who did', need: 'adminArea', kind: 'page' },
  { id: 'admin-settings', title: 'Settings', section: 'Admin', to: '/admin?tab=settings', keywords: 'configuration preferences', need: 'admin', kind: 'page' },
  { id: 'admin-diagnostics', title: 'Diagnostics', section: 'Admin', to: '/admin?tab=diagnostics', keywords: 'health support bundle version debug', need: 'adminArea', kind: 'page' },

  setting('org_name', 'Organization name', 'company title branding'),
  setting('login_banner', 'Login banner', 'notice message legal warning sign-in'),
  setting('default_tail_lines', 'Default tail lines', 'history recent lines'),
  setting('session_ttl_hours', 'Session lifetime', 'ttl expiry hours timeout'),
  setting('idle_timeout_minutes', 'Idle timeout', 'inactivity sign out minutes'),
  setting('local_login_enabled', 'Local sign-in', 'password break glass disable local users'),
  setting('admin_registration', 'Admin registration', 'block new admins invite promote security'),
  setting('require_mfa_roles', 'Require two-factor authentication', '2fa mfa totp authenticator otp security'),
  setting('link_by_email', 'Link SSO accounts by email', 'merge identities local sso gitlab ldap'),

  { id: 'profile', title: 'Your profile', section: 'Account', to: '/profile', keywords: 'me account teams', kind: 'page' },
  { id: 'profile-tokens', title: 'API tokens', section: 'Account', to: '/profile#tokens', keywords: 'token key ci automation curl', kind: 'page' },
  { id: 'profile-password', title: 'Change password', section: 'Account', to: '/profile#password', keywords: 'local admin', need: 'local', kind: 'setting' },
  { id: 'profile-mfa', title: 'Two-factor authentication', section: 'Account', to: '/profile#security', keywords: '2fa mfa totp authenticator recovery codes', need: 'local', kind: 'setting' },
  { id: 'profile-sso-link', title: 'Linked sign-ins', section: 'Account', to: '/profile#security', keywords: 'link sso single sign-on account', kind: 'setting' },
  { id: 'shortcuts', title: 'Keyboard shortcuts', section: 'Help', action: 'shortcuts', keywords: 'keys hotkeys help', kind: 'action' },
  { id: 'logout', title: 'Sign out', section: 'Account', action: 'logout', keywords: 'log out logout', kind: 'action' },
]

export function allowed(e: StaticEntry, caps: Capabilities, isLocal: boolean): boolean {
  if (e.need === 'admin') return caps.admin
  if (e.need === 'adminArea') return caps.adminArea
  if (e.need === 'access') return caps.canReadAccess
  if (e.need === 'catalog') return caps.canViewCatalog
  if (e.need === 'fleet') return caps.canViewFleet
  if (e.need === 'local') return isLocal
  return true
}

/**
 * Fuzzy score of `query` against `text`: 0 = no match. Whole-word and prefix matches beat
 * scattered subsequence matches, so "sso" ranks "SSO settings" above "Sessions".
 */
export function fuzzyScore(query: string, text: string): number {
  const q = query.trim().toLowerCase()
  const t = text.toLowerCase()
  if (!q) return 1
  if (t.startsWith(q)) return 100 - Math.min(t.length - q.length, 50) / 10
  const at = t.indexOf(q)
  if (at >= 0) return (/\W/.test(t[at - 1] ?? ' ') ? 80 : 60) - at / 10
  // Every query word appears somewhere.
  const words = q.split(/\s+/)
  if (words.length > 1 && words.every(w => t.includes(w))) return 50
  // Subsequence, rewarding consecutive runs.
  let ti = 0
  let run = 0
  let score = 0
  for (const ch of q) {
    if (ch === ' ') continue
    const found = t.indexOf(ch, ti)
    if (found < 0) return 0
    run = found === ti ? run + 1 : 0
    score += 1 + run
    ti = found + 1
  }
  return Math.min(40, score)
}

export function scoreEntry(query: string, e: StaticEntry): number {
  const title = fuzzyScore(query, e.title)
  // Keywords only count on word/substring hits; a scattered subsequence over them is noise.
  const kw = fuzzyScore(query, e.keywords ?? '')
  const rest = Math.max(fuzzyScore(query, `${e.section} ${e.title}`), kw >= 50 ? kw * 0.8 : 0)
  return Math.max(title, rest * 0.9)
}
