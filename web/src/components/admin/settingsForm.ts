// Settings tab form state: numbers are edited as strings so a half-typed value doesn't jump.
import type { SecuritySettings, Settings } from '../../lib/types'

export interface SettingsDraft {
  org_name: string
  login_banner: string
  default_tail_lines: string
  session_ttl_hours: string
  idle_timeout_minutes: string
  local_login_enabled: boolean
}

/** Anchor ids for `?tab=settings&focus=<id>` deep links (search shortcuts use these). */
export const SETTING_IDS = {
  org_name: 'org-name',
  login_banner: 'login-banner',
  default_tail_lines: 'default-tail-lines',
  session_ttl_hours: 'session-ttl',
  idle_timeout_minutes: 'idle-timeout',
  local_login_enabled: 'local-login',
} as const satisfies Record<keyof Settings, string>

/** Row ids of the Security section (saved through /settings/security). */
export const SECURITY_SETTING_IDS = {
  admin_registration: 'admin-registration',
  require_mfa_roles: 'require-mfa',
  link_by_email: 'link-by-email',
} as const satisfies Record<keyof SecuritySettings, string>

export function sameSecurity(a: SecuritySettings, b: SecuritySettings): boolean {
  return a.admin_registration === b.admin_registration
    && a.link_by_email === b.link_by_email
    && [...a.require_mfa_roles].sort().join() === [...b.require_mfa_roles].sort().join()
}

export const NUMBER_LIMITS = {
  default_tail_lines: { min: 1, max: 5000 },
  session_ttl_hours: { min: 1, max: 720 },
  idle_timeout_minutes: { min: 5, max: 10080 },
} as const

type NumberKey = keyof typeof NUMBER_LIMITS

export function settingsToDraft(s: Settings): SettingsDraft {
  return {
    org_name: s.org_name ?? '',
    login_banner: s.login_banner ?? '',
    default_tail_lines: String(s.default_tail_lines ?? ''),
    session_ttl_hours: String(s.session_ttl_hours ?? ''),
    idle_timeout_minutes: String(s.idle_timeout_minutes ?? ''),
    local_login_enabled: !!s.local_login_enabled,
  }
}

export function draftToSettings(d: SettingsDraft): Settings {
  return {
    org_name: d.org_name.trim(),
    login_banner: d.login_banner.trim(),
    default_tail_lines: Number(d.default_tail_lines),
    session_ttl_hours: Number(d.session_ttl_hours),
    idle_timeout_minutes: Number(d.idle_timeout_minutes),
    local_login_enabled: d.local_login_enabled,
  }
}

export function sameDraft(a: SettingsDraft, b: SettingsDraft): boolean {
  return (Object.keys(a) as (keyof SettingsDraft)[]).every(k => a[k] === b[k])
}

export function validateSettings(d: SettingsDraft): Partial<Record<keyof Settings, string>> {
  const e: Partial<Record<keyof Settings, string>> = {}
  if (d.org_name.trim().length > 100) e.org_name = 'Keep it under 100 characters.'
  if (d.login_banner.length > 2000) e.login_banner = 'Keep it under 2,000 characters.'
  for (const k of Object.keys(NUMBER_LIMITS) as NumberKey[]) {
    const { min, max } = NUMBER_LIMITS[k]
    const raw = d[k].trim()
    const n = Number(raw)
    if (!raw || !Number.isInteger(n) || n < min || n > max) e[k] = `Enter a whole number from ${min.toLocaleString()} to ${max.toLocaleString()}.`
  }
  return e
}

/** Maps legacy/alias deep-link ids onto the anchors above. */
export function resolveSettingId(raw: string | null): string | null {
  if (!raw) return null
  const all: Record<string, string> = { ...SETTING_IDS, ...SECURITY_SETTING_IDS }
  if (Object.values(all).includes(raw)) return raw
  const byKey = all[raw]
  return byKey ?? null
}
