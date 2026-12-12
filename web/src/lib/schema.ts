// Helpers for forms rendered from connector schemas (GET /connection-kinds).
import type { Field } from './types'

export const isSecretField = (f: Field) => !!f.secret || f.type === 'password'

/** Initial config values from field defaults, merged with an existing config. */
export function initialValues(fields: Field[], existing?: Record<string, unknown>): Record<string, unknown> {
  const out: Record<string, unknown> = {}
  for (const f of fields) {
    if (isSecretField(f)) continue
    if (existing && f.key in existing) out[f.key] = existing[f.key]
    else if (f.default !== undefined) out[f.key] = f.default
    else if (f.type === 'bool') out[f.key] = false
    else if (f.type === 'list') out[f.key] = []
  }
  // Keep unknown keys from an existing config so editing never drops data.
  if (existing) for (const [k, v] of Object.entries(existing)) if (!(k in out)) out[k] = v
  return out
}

/** show_if: every listed key must currently hold one of the listed values. */
export function isVisible(f: Field, values: Record<string, unknown>): boolean {
  if (!f.show_if) return true
  return Object.entries(f.show_if).every(([k, allowed]) => allowed.includes(String(values[k] ?? '')))
}

/** Strip hidden fields and empty optional values before sending. */
export function cleanValues(fields: Field[], values: Record<string, unknown>): Record<string, unknown> {
  const out: Record<string, unknown> = { ...values }
  for (const f of fields) {
    if (isSecretField(f)) { delete out[f.key]; continue }
    if (!isVisible(f, values)) { delete out[f.key]; continue }
    const v = out[f.key]
    if (v === '' || v === undefined || v === null) delete out[f.key]
    else if (f.type === 'number' && typeof v === 'string') out[f.key] = Number(v)
  }
  return out
}

/** Only secrets the user actually typed (blank = keep the stored value). */
export function cleanSecrets(fields: Field[], secrets: Record<string, string>, values: Record<string, unknown>): Record<string, string> | undefined {
  const out: Record<string, string> = {}
  for (const f of fields) {
    if (!isSecretField(f) || !isVisible(f, values)) continue
    const v = secrets[f.key]
    if (v) out[f.key] = v
  }
  return Object.keys(out).length ? out : undefined
}

/** Client-side required check; returns field errors keyed by field key. */
export function validateRequired(fields: Field[], values: Record<string, unknown>, secrets: Record<string, string>, storedSecrets: string[] = []): Record<string, string> {
  const errs: Record<string, string> = {}
  for (const f of fields) {
    if (!f.required || !isVisible(f, values)) continue
    if (isSecretField(f)) {
      if (!secrets[f.key] && !storedSecrets.includes(f.key)) errs[f.key] = `${f.label} is required.`
      continue
    }
    const v = values[f.key]
    if (v === undefined || v === null || v === '' || (Array.isArray(v) && v.length === 0)) errs[f.key] = `${f.label} is required.`
  }
  return errs
}

/**
 * Server field_errors may be keyed `config.region`, `secret.password` or plain `region`.
 * Normalizes them to plain field keys (top-level keys such as `name` pass through).
 */
export function normalizeFieldErrors(errs: Record<string, string> | undefined): Record<string, string> {
  const out: Record<string, string> = {}
  for (const [k, v] of Object.entries(errs ?? {})) out[k.replace(/^(config|secret)\./, '')] = v
  return out
}
