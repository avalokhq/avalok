// Structured (JSON) log lines: parse once per row, flatten nested keys, discover fields per source and pick the
// columns to show. Used by the live tail (TailPane, LogView); plain-text lines pass through untouched.
import type { LineRow, StreamRow } from './useStream'

/** Flattened field name -> display text. Nested objects use dotted keys ("http.status"); arrays stay JSON. */
export type JsonFields = Record<string, string>

export interface ParsedJson {
  fields: JsonFields
  /** The human-readable message, if the record has one. */
  message?: string
  /** Field the message came from, so it isn't repeated as an "other field". */
  messageKey?: string
}

/** Keys that hold the human-readable message, in order of preference. */
export const MESSAGE_KEYS = ['msg', 'message', '@message', 'log', 'text', 'event', 'error.message']
/** Shown in the Time and Level columns already, so never auto-picked as columns. */
const TIME_KEYS = new Set(['time', 'ts', 'timestamp', '@timestamp', 't', 'date', 'datetime', 'eventtime', 'logtime'])
const LEVEL_KEYS = new Set(['level', 'lvl', 'severity', 'log_level', 'loglevel', 'levelname', 'level_name', 'severity_text', 'log.level', '@level'])
const MAX_DEPTH = 4
const MAX_FIELDS = 200

const parsed = new WeakMap<LineRow, ParsedJson | null>()

function flatten(value: unknown, prefix: string, out: JsonFields, depth: number) {
  if (Object.keys(out).length >= MAX_FIELDS) return
  if (value !== null && typeof value === 'object' && !Array.isArray(value) && depth < MAX_DEPTH) {
    const entries = Object.entries(value as Record<string, unknown>)
    if (entries.length === 0 && prefix) out[prefix] = '{}'
    for (const [k, v] of entries) flatten(v, prefix ? `${prefix}.${k}` : k, out, depth + 1)
    return
  }
  if (!prefix) return
  out[prefix] = typeof value === 'string' ? value : value === undefined ? '' : JSON.stringify(value)
}

/** The parsed record for a JSON-object line, or null for anything else. Cached per row (rows are immutable). */
export function parseJsonRow(row: LineRow): ParsedJson | null {
  let p = parsed.get(row)
  if (p !== undefined) return p
  p = null
  const s = row.m.trim()
  if (s.length > 1 && s.charCodeAt(0) === 123 /* { */ && s.charCodeAt(s.length - 1) === 125 /* } */) {
    try {
      const obj: unknown = JSON.parse(s)
      if (obj && typeof obj === 'object' && !Array.isArray(obj)) {
        const fields: JsonFields = {}
        flatten(obj, '', fields, 0)
        const messageKey = MESSAGE_KEYS.find(k => typeof fields[k] === 'string' && fields[k] !== '')
        p = { fields, messageKey, message: messageKey ? fields[messageKey] : undefined }
      }
    } catch {
      // Not JSON after all: shown as plain text.
    }
  }
  parsed.set(row, p)
  return p
}

/** Pretty-printed original record, for "Copy JSON". */
export function prettyJson(row: LineRow): string {
  try {
    return JSON.stringify(JSON.parse(row.m.trim()), null, 2)
  } catch {
    return row.m
  }
}

export interface FieldStat {
  key: string
  /** Lines (of the sampled JSON lines) that have the field. */
  count: number
  /** Most recent value seen. */
  example: string
  /** Longest value seen, capped; used for auto widths. */
  maxLen: number
  /** More than one distinct value seen (constant fields like a schema version make poor columns). */
  varied: boolean
}

export interface SourceJsonStats {
  /** Sampled lines from the source. */
  lines: number
  /** Of those, how many were JSON objects. */
  json: number
  fields: FieldStat[]
}

const SAMPLE = 500

/** Per source: how much of it is JSON, and which fields its recent lines carry (most common first). */
export function jsonStats(rows: StreamRow[]): Record<string, SourceJsonStats> {
  const acc: Record<string, { lines: number; json: number; fields: Map<string, FieldStat> }> = {}
  let seen = 0
  for (let i = rows.length - 1; i >= 0 && seen < SAMPLE; i--) {
    const r = rows[i]
    if (r.kind !== 'line') continue
    seen++
    const a = (acc[r.src] ??= { lines: 0, json: 0, fields: new Map() })
    a.lines++
    const p = parseJsonRow(r)
    if (!p) continue
    a.json++
    for (const [k, v] of Object.entries(p.fields)) {
      let f = a.fields.get(k)
      if (!f) a.fields.set(k, (f = { key: k, count: 0, example: v, maxLen: 0, varied: false }))
      else if (!f.varied && f.example !== v) f.varied = true
      f.count++
      f.maxLen = Math.max(f.maxLen, Math.min(v.length, 200))
    }
  }
  const out: Record<string, SourceJsonStats> = {}
  for (const [src, a] of Object.entries(acc)) {
    out[src] = { lines: a.lines, json: a.json, fields: [...a.fields.values()].sort((x, y) => y.count - x.count || x.key.localeCompare(y.key)) }
  }
  return out
}

/** A source counts as JSON when most of its recent lines are JSON objects. */
export function isJsonSource(s: SourceJsonStats | undefined): boolean {
  return !!s && s.json >= 3 && s.json / s.lines >= 0.5
}

/**
 * Columns picked when a JSON source has no saved choice: up to 3 short, varying fields. Well-known request fields
 * (status, method, path, duration…) win even when only some lines carry them, since only request lines do; other
 * fields need to be on most lines. Time, level and message are left out: they have their own columns.
 */
export function autoFields(s: SourceJsonStats): string[] {
  const rank = (key: string) => {
    const i = PREFERRED.indexOf(key.toLowerCase().split('.').pop()!)
    return i < 0 ? PREFERRED.length : i
  }
  return s.fields
    .filter(f => {
      const k = f.key.toLowerCase()
      if (TIME_KEYS.has(k) || LEVEL_KEYS.has(k) || MESSAGE_KEYS.includes(k) || !f.varied) return false
      const known = rank(f.key) < PREFERRED.length
      return known ? f.count / s.json >= 0.2 && f.maxLen <= 48 : f.count / s.json >= 0.6 && f.maxLen <= 24
    })
    .sort((x, y) => rank(x.key) - rank(y.key) || y.count - x.count || x.maxLen - y.maxLen)
    .slice(0, 3)
    .map(f => f.key)
}

/** Fields worth a column when they're there (matched on the last part of the key, so "http.status" counts). */
const PREFERRED = [
  'status', 'status_code', 'statuscode', 'code', 'method', 'path', 'route', 'url', 'uri',
  'duration', 'duration_ms', 'latency', 'latency_ms', 'elapsed', 'took', 'responsetime', 'response_time', 'component', 'module', 'logger', 'caller',
]

const LEVEL_NUM: [number, string][] = [[50, 'error'], [40, 'warn'], [30, 'info'], [0, 'debug']]

/** The record's level from a level-like field (string, or pino/bunyan number), or undefined. */
export function jsonLevel(p: ParsedJson): string | undefined {
  for (const k of ['level', 'log.level', 'severity', 'lvl', 'levelname', 'log_level', 'loglevel', 'severity_text', '@level']) {
    const v = p.fields[k]
    if (v == null || v === '') continue
    const n = Number(v)
    if (Number.isFinite(n) && /^\d+$/.test(v)) return LEVEL_NUM.find(([min]) => n >= min)![1]
    return v
  }
  return undefined
}

/** Column width in ch for a field: fits the name and most values, within limits. */
export const FIELD_WIDTH = { min: 4, max: 60, auto: 32 }
export function autoFieldWidth(key: string, stats: Record<string, SourceJsonStats>): number {
  let longest = 0
  for (const s of Object.values(stats)) {
    const f = s.fields.find(x => x.key === key)
    if (f) longest = Math.max(longest, f.maxLen)
  }
  return Math.max(FIELD_WIDTH.min, Math.min(FIELD_WIDTH.auto, Math.max(key.length, longest)))
}

/** The fields not shown as columns or as the message, as "key=value" text. */
export function otherFields(p: ParsedJson, columns: string[]): string {
  const skip = new Set(columns)
  if (p.messageKey) skip.add(p.messageKey)
  const parts: string[] = []
  for (const [k, v] of Object.entries(p.fields)) {
    if (skip.has(k)) continue
    const lk = k.toLowerCase()
    if (TIME_KEYS.has(lk) || LEVEL_KEYS.has(lk)) continue
    parts.push(`${k}=${/\s/.test(v) || v === '' ? JSON.stringify(v) : v}`)
  }
  return parts.join(' ')
}
