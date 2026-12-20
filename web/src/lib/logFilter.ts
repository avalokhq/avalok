// Client-side filtering, highlighting and export for the live tail view.
import { parseLevel, type LogLevel } from './parseLevel'
import { jsonLevel, parseJsonRow } from './jsonLog'
import type { LineRow, StreamRow } from './useStream'

export interface LineFilter {
  text: string
  regex: boolean
  invert: boolean
}

export interface Matcher {
  /** Undefined when the filter is empty (everything matches). */
  test?: (s: string) => boolean
  /** Regex for highlighting the matched part. */
  re?: RegExp
  error?: string
}

const escapeRe = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')

/** Text filters are case-insensitive substring matches; regex filters use JS syntax (also case-insensitive). */
export function buildMatcher(f: LineFilter): Matcher {
  if (!f.text) return {}
  let re: RegExp
  try {
    re = new RegExp(f.regex ? f.text : escapeRe(f.text), 'i')
  } catch (err) {
    return { error: err instanceof Error ? err.message.replace(/^Invalid regular expression: /, '') : 'Invalid pattern' }
  }
  const test = f.invert ? (s: string) => !re.test(s) : (s: string) => re.test(s)
  return { test, re: f.invert ? undefined : new RegExp(re.source, 'gi') }
}

/** One regex for all highlight terms (plain text, case-insensitive). */
export function buildHighlighter(terms: string[]): RegExp | undefined {
  const t = terms.map(s => s.trim()).filter(Boolean)
  if (t.length === 0) return undefined
  return new RegExp(t.map(escapeRe).join('|'), 'gi')
}

export interface Segment {
  text: string
  /** 'filter' = matched the filter, 'term' = a highlight term. */
  mark?: 'filter' | 'term'
}

/** Split a line into plain and highlighted parts. Filter matches win over terms where they overlap. */
export function highlight(text: string, filterRe?: RegExp, termRe?: RegExp): Segment[] {
  if (!filterRe && !termRe) return [{ text }]
  const marks = new Array<'filter' | 'term' | undefined>(text.length)
  let any = false
  const apply = (re: RegExp | undefined, kind: 'filter' | 'term') => {
    if (!re) return
    re.lastIndex = 0
    let m: RegExpExecArray | null
    let guard = 0
    while ((m = re.exec(text)) && guard++ < 200) {
      if (m[0].length === 0) { re.lastIndex++; continue }
      for (let i = m.index; i < m.index + m[0].length; i++) if (marks[i] !== 'filter') marks[i] = kind
      any = true
    }
  }
  apply(termRe, 'term')
  apply(filterRe, 'filter')
  if (!any) return [{ text }]
  const out: Segment[] = []
  let start = 0
  for (let i = 1; i <= text.length; i++) {
    if (i === text.length || marks[i] !== marks[start]) {
      out.push({ text: text.slice(start, i), mark: marks[start] })
      start = i
    }
  }
  return out
}

const levels = new WeakMap<LineRow, LogLevel>()

/** Parsed level, cached per row (rows are immutable). stderr without a level counts as a warning. */
export function rowLevel(row: LineRow): LogLevel {
  let l = levels.get(row)
  if (!l) {
    // JSON lines: read the level field itself (also nested ECS log.level and pino numbers), not the raw text.
    const json = parseJsonRow(row)
    const fromJson = json && jsonLevel(json)
    l = parseLevel(fromJson != null ? `"level":"${fromJson}"` : row.m) as LogLevel
    levels.set(row, l)
  }
  return l
}

export function filterRows(rows: StreamRow[], m: Matcher, hidden: Set<LogLevel>): StreamRow[] {
  if (!m.test && hidden.size === 0) return rows
  return rows.filter(r => {
    if (r.kind === 'marker') return true
    if (hidden.size && hidden.has(rowLevel(r))) return false
    return m.test ? m.test(r.m) : true
  })
}

/** Plain-text export: "time  source/instance  message". */
export function rowsToText(rows: StreamRow[], name: (src: string) => string): string {
  const out: string[] = []
  for (const r of rows) {
    if (r.kind === 'marker') out.push(`--- ${name(r.src)}: ${r.text} ---`)
    else out.push([r.t ?? '', r.i ? `${name(r.src)}/${r.i}` : name(r.src), r.m].filter(Boolean).join('  '))
  }
  return out.join('\n')
}

export function downloadText(filename: string, text: string, mime = 'text/plain') {
  const url = URL.createObjectURL(new Blob([text], { type: `${mime};charset=utf-8` }))
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  document.body.appendChild(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

/** "avalok-payments-api-2026-12-12T14-05.log" */
export function exportFileName(label: string, ext = 'log'): string {
  const stamp = new Date().toISOString().slice(0, 16).replace(/:/g, '-')
  const safe = label.replace(/[^a-z0-9._-]+/gi, '-').replace(/^-+|-+$/g, '').slice(0, 60) || 'logs'
  return `avalok-${safe}-${stamp}.${ext}`
}
