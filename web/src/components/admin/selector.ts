// Label selector helpers: readable text, emptiness, and the editable draft used by SelectorBuilder.
import type { Requirement, Selector } from '../../lib/types'

export type Operator = Requirement['operator']

export const OPERATORS: { value: Operator; label: string; help: string }[] = [
  { value: 'In', label: 'is one of', help: 'The label value is one of the listed values.' },
  { value: 'NotIn', label: 'is not one of', help: 'The label is missing, or its value is not listed.' },
  { value: 'Glob', label: 'matches pattern', help: 'Use * as a wildcard, e.g. payments-*.' },
  { value: 'Exists', label: 'exists', help: 'The source has this label, with any value.' },
  { value: 'DoesNotExist', label: 'does not exist', help: 'The source does not have this label.' },
]

export const needsValues = (op: Operator) => op !== 'Exists' && op !== 'DoesNotExist'

export function requirementText(r: Requirement): string {
  const vals = (r.values ?? []).join(', ')
  switch (r.operator) {
    case 'In': return (r.values?.length ?? 0) === 1 ? `${r.key} = ${vals}` : `${r.key} in (${vals})`
    case 'NotIn': return `${r.key} not in (${vals})`
    case 'Glob': return `${r.key} ~ ${vals}`
    case 'Exists': return `has ${r.key}`
    case 'DoesNotExist': return `no ${r.key}`
  }
}

/** One readable clause per condition, e.g. ["env = prod", "team in (a, b)"]. */
export function selectorClauses(sel: Selector | undefined): string[] {
  if (!sel) return []
  const labels = Object.entries(sel.match_labels ?? {}).map(([k, v]) => `${k} = ${v}`)
  const exprs = (sel.match_expressions ?? []).map(requirementText)
  return [...labels, ...exprs]
}

/** "env = prod and team in (a, b)", or "every source" for an empty selector. */
export function selectorText(sel: Selector | undefined): string {
  const c = selectorClauses(sel)
  return c.length ? c.join(' and ') : 'every source'
}

export function isSelectorEmpty(sel: Selector | undefined): boolean {
  return selectorClauses(sel).length === 0
}

// ── Editable draft ─────────────────────────────────────────

export interface LabelRow { uid: string; key: string; value: string }
export interface ExprRow { uid: string; key: string; operator: Operator; values: string[] }
export interface SelectorDraft { labels: LabelRow[]; exprs: ExprRow[] }

let seq = 0
export const uid = () => `r${++seq}`

export function toDraft(sel: Selector | undefined): SelectorDraft {
  return {
    labels: Object.entries(sel?.match_labels ?? {}).map(([key, value]) => ({ uid: uid(), key, value })),
    exprs: (sel?.match_expressions ?? []).map(r => ({ uid: uid(), key: r.key, operator: r.operator, values: r.values ?? [] })),
  }
}

/** Draft → wire selector. Rows without a key are dropped; value lists are dropped for Exists/DoesNotExist. */
export function fromDraft(d: SelectorDraft): Selector {
  const match_labels: Record<string, string> = {}
  for (const r of d.labels) {
    const k = r.key.trim()
    if (k) match_labels[k] = r.value.trim()
  }
  const match_expressions: Requirement[] = d.exprs
    .filter(r => r.key.trim())
    .map(r => needsValues(r.operator)
      ? { key: r.key.trim(), operator: r.operator, values: r.values }
      : { key: r.key.trim(), operator: r.operator })
  const out: Selector = {}
  if (Object.keys(match_labels).length) out.match_labels = match_labels
  if (match_expressions.length) out.match_expressions = match_expressions
  return out
}

/** Client-side problems worth flagging before save (server still validates). */
export function draftProblems(d: SelectorDraft): string[] {
  const out: string[] = []
  const seen = new Set<string>()
  for (const r of d.labels) {
    const k = r.key.trim()
    if (!k && r.value.trim()) out.push('A label row has a value but no key.')
    if (k && seen.has(k)) out.push(`Label "${k}" is listed twice; only the last value is used.`)
    if (k) seen.add(k)
  }
  for (const r of d.exprs) {
    if (r.key.trim() && needsValues(r.operator) && r.values.length === 0) out.push(`"${r.key}" needs at least one value.`)
  }
  return out
}
