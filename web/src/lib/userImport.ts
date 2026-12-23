// Parse "email,name,role,teams,products,expires" rows for bulk user import. Teams and products
// are names separated by ";" or "|"; expires is a date (YYYY-MM-DD), required for guests.
// A header row is optional; a header may reorder the columns.
import type { GlobalRole, NewUserInput } from './types'

export interface ImportRow {
  line: number
  input: Omit<NewUserInput, 'mode'>
  /** Problem found before sending (the server checks the rest). */
  error?: string
}

const ROLE_ALIASES: Record<string, GlobalRole> = {
  admin: 'admin',
  administrator: 'admin',
  auditor: 'auditor',
  member: 'member',
  user: 'member',
  guest: 'guest',
  '': 'member',
}

const COLUMNS = ['email', 'name', 'role', 'teams', 'products', 'expires'] as const
type Column = (typeof COLUMNS)[number]

/** Splits one CSV line, honouring double quotes ("a, b" and "" escapes). */
export function splitCSVLine(line: string): string[] {
  const out: string[] = []
  let cur = ''
  let quoted = false
  for (let i = 0; i < line.length; i++) {
    const c = line[i]
    if (quoted) {
      if (c === '"' && line[i + 1] === '"') { cur += '"'; i++ }
      else if (c === '"') quoted = false
      else cur += c
    } else if (c === '"') quoted = true
    else if (c === ',' || c === '\t') { out.push(cur.trim()); cur = '' }
    else cur += c
  }
  out.push(cur.trim())
  return out
}

const list = (v: string | undefined) => (v ?? '').split(/[;|]/).map(s => s.trim()).filter(Boolean)

export function parseUserImport(text: string): ImportRow[] {
  const lines = text.split(/\r?\n/)
  let order: Column[] = [...COLUMNS]
  const rows: ImportRow[] = []
  lines.forEach((raw, idx) => {
    if (!raw.trim() || raw.trim().startsWith('#')) return
    const cells = splitCSVLine(raw)
    if (rows.length === 0 && cells[0]?.toLowerCase() === 'email') {
      const header = cells.map(c => c.toLowerCase().replace(/\s+/g, '_')) as Column[]
      if (header.every(h => (COLUMNS as readonly string[]).includes(h))) order = header
      return
    }
    const get = (col: Column) => cells[order.indexOf(col)] ?? ''
    const email = get('email').toLowerCase()
    const roleRaw = get('role').toLowerCase().trim()
    const role = ROLE_ALIASES[roleRaw] ?? ROLE_ALIASES[roleRaw.replace(/[-_ ]/g, '')]
    const row: ImportRow = {
      line: idx + 1,
      input: { email, name: get('name'), role: role ?? 'member', teams: list(get('teams')), products: list(get('products')) },
    }
    const expires = get('expires').trim()
    const at = expires ? new Date(/^\d{4}-\d{2}-\d{2}$/.test(expires) ? `${expires}T23:59:59` : expires) : null
    if (at && !Number.isNaN(at.getTime())) row.input.expires_at = at.toISOString()
    if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email)) row.error = 'Not a valid email address.'
    else if (!role) row.error = `Unknown role "${get('role')}". Use admin, auditor, member or guest.`
    else if (expires && !row.input.expires_at) row.error = `"${expires}" is not a date. Use YYYY-MM-DD.`
    else if (row.input.expires_at && new Date(row.input.expires_at) <= new Date()) row.error = 'The expiry date has already passed.'
    else if (role === 'guest' && !row.input.expires_at) row.error = 'Guests need an expiry date (YYYY-MM-DD).'
    rows.push(row)
  })
  const seen = new Set<string>()
  for (const r of rows) {
    if (r.error) continue
    if (seen.has(r.input.email)) r.error = 'This email appears more than once.'
    seen.add(r.input.email)
  }
  return rows
}

/** CSV of import results (email, link or password, error) to hand out links in bulk. */
export function resultsCSV(rows: { email: string; invite_url?: string; password?: string; expires_at?: string; error?: string }[]): string {
  const q = (v: string | undefined) => `"${(v ?? '').replace(/"/g, '""')}"`
  const head = 'email,invite_link,temporary_password,expires_at,error'
  return [head, ...rows.map(r => [r.email, r.invite_url, r.password, r.expires_at, r.error].map(q).join(','))].join('\n')
}

export const IMPORT_EXAMPLE = `email,name,role,teams,products,expires
jo@example.com,Jo Smith,member,payments,,
sam@example.com,Sam Lee,guest,,checkout;billing,2027-03-31
ana@example.com,Ana Ruiz,auditor,,,`
