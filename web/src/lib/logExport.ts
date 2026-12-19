// Log download: pick a range of the pane's lines and write them as text, TSV, CSV or JSON Lines.
// Pure functions, used by tail/DownloadDialog.
import type { LineRow, StreamRow } from './useStream'
import { rowLevel } from './logFilter'

export type ExportRange =
  | { kind: 'all' }
  | { kind: 'first'; count: number }
  | { kind: 'last'; count: number }
  /** Local wall-clock bounds from <input type="datetime-local">; either may be empty. */
  | { kind: 'between'; since: string; until: string }

export type ExportFormat = 'text' | 'tsv' | 'csv' | 'jsonl'

export interface ExportOptions {
  format: ExportFormat
  /** Line number, time, level, source, instance and stream; false = the messages only. */
  metadata: boolean
  /** Remove terminal color codes (ANSI escapes) from messages. */
  stripAnsi: boolean
}

export const EXPORT_FORMATS: Record<ExportFormat, { label: string; ext: string; mime: string }> = {
  text: { label: 'Text', ext: 'log', mime: 'text/plain' },
  tsv: { label: 'TSV', ext: 'tsv', mime: 'text/tab-separated-values' },
  csv: { label: 'CSV', ext: 'csv', mime: 'text/csv' },
  jsonl: { label: 'JSON Lines', ext: 'jsonl', mime: 'application/x-ndjson' },
}

const LEVEL_LABEL: Record<string, string> = { error: 'ERROR', warn: 'WARN', info: 'INFO', debug: 'DEBUG' }

/** Lines in the range, in order. Markers (gaps, status) are kept only for the text format. */
export function selectRows(rows: StreamRow[], range: ExportRange): StreamRow[] {
  switch (range.kind) {
    case 'all':
      return rows
    case 'first':
    case 'last': {
      const n = Math.max(0, Math.floor(range.count) || 0)
      // Count lines, not markers, but keep markers that fall inside the range.
      let seen = 0
      if (range.kind === 'first') {
        let end = 0
        while (end < rows.length && seen < n) if (rows[end++].kind === 'line') seen++
        return rows.slice(0, end)
      }
      let start = rows.length
      while (start > 0 && seen < n) if (rows[--start].kind === 'line') seen++
      return rows.slice(start)
    }
    case 'between': {
      const since = range.since ? new Date(range.since).getTime() : -Infinity
      const until = range.until ? new Date(range.until).getTime() : Infinity
      // Lines without a timestamp (stack trace continuations) take the previous line's time.
      let last = NaN
      return rows.filter(r => {
        if (r.kind === 'marker') return Number.isFinite(last) && last >= since && last <= until
        const t = r.t ? Date.parse(r.t) : NaN
        if (Number.isFinite(t)) last = t
        return Number.isFinite(last) && last >= since && last <= until
      })
    }
  }
}

// ESC [ … final byte, and OSC sequences ending in BEL or ESC \.
// eslint-disable-next-line no-control-regex
const ANSI_RE = /\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)/g

export function stripAnsi(s: string): string {
  return s.replace(ANSI_RE, '')
}

interface Fields {
  line: string
  time: string
  level: string
  source: string
  instance: string
  stream: string
  message: string
}

const COLUMNS: (keyof Fields)[] = ['line', 'time', 'level', 'source', 'instance', 'stream', 'message']

function fields(r: LineRow, name: (src: string) => string, opts: ExportOptions): Fields {
  return {
    line: r.n != null ? String(r.n) : '',
    time: r.t ?? '',
    level: LEVEL_LABEL[rowLevel(r)] ?? '',
    source: name(r.src),
    instance: r.i ?? '',
    stream: r.s ?? '',
    message: opts.stripAnsi ? stripAnsi(r.m) : r.m,
  }
}

function csvCell(v: string): string {
  return /[",\r\n]/.test(v) ? `"${v.replace(/"/g, '""')}"` : v
}

/** Tabs and line breaks can't appear inside a TSV field; write them as \t, \r, \n. Backslashes stay as they are, so JSON messages read naturally in a spreadsheet. */
function tsvCell(v: string): string {
  return v.replace(/\t/g, '\\t').replace(/\r/g, '\\r').replace(/\n/g, '\\n')
}

/** The file contents for the chosen rows. */
export function formatRows(rows: StreamRow[], name: (src: string) => string, opts: ExportOptions): string {
  const out: string[] = []
  const cols = opts.metadata ? COLUMNS : (['message'] as const)
  if (opts.format === 'csv') out.push(cols.join(','))
  if (opts.format === 'tsv') out.push(cols.join('\t'))
  for (const r of rows) {
    if (r.kind === 'marker') {
      if (opts.format === 'text' && opts.metadata) out.push(`--- ${name(r.src)}: ${r.text} ---`)
      continue
    }
    const f = fields(r, name, opts)
    switch (opts.format) {
      case 'text':
        out.push(opts.metadata
          // Empty fields print as "-" so every line has the same columns.
          ? [f.line || '-', f.time || '-', f.level || '-', f.instance ? `${f.source}/${f.instance}` : f.source, f.message].join('  ')
          : f.message)
        break
      case 'csv':
        out.push(cols.map(c => csvCell(f[c])).join(','))
        break
      case 'tsv':
        out.push(cols.map(c => tsvCell(f[c])).join('\t'))
        break
      case 'jsonl': {
        const o: Record<string, string | number> = {}
        for (const c of cols) {
          if (c === 'line') { if (r.n != null) o.line = r.n }
          else if (f[c] !== '' || c === 'message') o[c] = f[c]
        }
        out.push(JSON.stringify(o))
        break
      }
    }
  }
  return out.length ? out.join('\n') + '\n' : ''
}

/** Lines (not markers) in rows. */
export function lineCount(rows: StreamRow[]): number {
  let n = 0
  for (const r of rows) if (r.kind === 'line') n++
  return n
}
