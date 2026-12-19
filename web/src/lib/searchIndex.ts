// Static entries for the Ctrl/Cmd+K palette: pages, tabs, settings and actions, each
// deep-linking to the exact tab or setting (never just the page).
import type { Capabilities } from './session'

export type Need = 'admin' | 'fleet' | 'local'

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
  need: 'admin',
  kind: 'setting',
})

export const STATIC_ENTRIES: StaticEntry[] = [
  { id: 'products', title: 'Products', section: 'Pages', to: '/products', keywords: 'product project application namespace group container', kind: 'page' },
  { id: 'catalog', title: 'Catalog', section: 'Pages', to: '/', keywords: 'home services', kind: 'page' },
  { id: 'tail', title: 'Live tail', section: 'Pages', to: '/tail', keywords: 'stream follow logs', kind: 'page' },
  { id: 'files', title: 'Browse files', section: 'Pages', to: '/files', keywords: 'archive object storage s3 read download search grep', kind: 'page' },

  { id: 'fleet-connections', title: 'Connections', section: 'Fleet', to: '/fleet?tab=connections', keywords: 'kubernetes cluster s3 azure gcs ssh winrm', need: 'fleet', kind: 'page' },
  { id: 'fleet-add-connection', title: 'Add a connection', section: 'Fleet › Connections', to: '/fleet?tab=connections', keywords: 'new connect cluster bucket server', need: 'fleet', kind: 'action' },
  { id: 'fleet-agents', title: 'Agents', section: 'Fleet', to: '/fleet?tab=agents', keywords: 'vm host machine', need: 'fleet', kind: 'page' },
  { id: 'fleet-enroll', title: 'Enroll agent', section: 'Fleet › Agents', to: '/fleet?tab=agents&enroll=1', keywords: 'install add vm host token', need: 'admin', kind: 'action' },
  { id: 'fleet-sources', title: 'Sources', section: 'Fleet', to: '/fleet?tab=sources', keywords: 'log source manage', need: 'fleet', kind: 'page' },

  { id: 'admin-users', title: 'Users', section: 'Admin', to: '/admin?tab=users', keywords: 'people accounts disable sessions', need: 'admin', kind: 'page' },
  { id: 'admin-teams', title: 'Teams', section: 'Admin', to: '/admin?tab=teams', keywords: 'rbac roles groups policies access', need: 'admin', kind: 'page' },
  { id: 'admin-sso', title: 'SSO settings', section: 'Admin', to: '/admin?tab=sso', keywords: 'single sign-on oidc saml okta entra azure ad google identity provider login', need: 'admin', kind: 'page' },
  { id: 'admin-audit', title: 'Audit log', section: 'Admin', to: '/admin?tab=audit', keywords: 'history events who did', need: 'admin', kind: 'page' },
  { id: 'admin-settings', title: 'Settings', section: 'Admin', to: '/admin?tab=settings', keywords: 'configuration preferences', need: 'admin', kind: 'page' },
  { id: 'admin-diagnostics', title: 'Diagnostics', section: 'Admin', to: '/admin?tab=diagnostics', keywords: 'health support bundle version debug', need: 'admin', kind: 'page' },

  setting('org_name', 'Organization name', 'company title branding'),
  setting('login_banner', 'Login banner', 'notice message legal warning sign-in'),
  setting('default_tail_lines', 'Default tail lines', 'history recent lines'),
  setting('session_ttl_hours', 'Session lifetime', 'ttl expiry hours timeout'),
  setting('idle_timeout_minutes', 'Idle timeout', 'inactivity sign out minutes'),
  setting('local_login_enabled', 'Local admin login', 'password break glass disable'),

  { id: 'profile', title: 'Your profile', section: 'Account', to: '/profile', keywords: 'me account teams', kind: 'page' },
  { id: 'profile-tokens', title: 'API tokens', section: 'Account', to: '/profile#tokens', keywords: 'token key ci automation curl', kind: 'page' },
  { id: 'profile-password', title: 'Change password', section: 'Account', to: '/profile#password', keywords: 'local admin', need: 'local', kind: 'setting' },
  { id: 'shortcuts', title: 'Keyboard shortcuts', section: 'Help', action: 'shortcuts', keywords: 'keys hotkeys help', kind: 'action' },
  { id: 'logout', title: 'Sign out', section: 'Account', action: 'logout', keywords: 'log out logout', kind: 'action' },
]

export function allowed(e: StaticEntry, caps: Capabilities, isLocal: boolean): boolean {
  if (e.need === 'admin') return caps.admin
  if (e.need === 'fleet') return caps.canManageFleet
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
