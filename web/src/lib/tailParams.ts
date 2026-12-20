// Live tail state in the URL: /tail?sources=a,b&sources=c&mode=tail&history=500
// Each `sources` param is one pane (merged view of its sources), so any layout is a shareable link.
import { useCallback, useMemo, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import type { StreamMode } from './types'
import { isTimeZone, type LogTimeFormat } from './format'

export const MAX_PANES = 4
export const HISTORY_CHOICES = [100, 500, 1000, 5000] as const

export interface TailParams {
  panes: string[][]
  mode: StreamMode
  history: number
  path?: string
  /** Resolve a service to its sources (catalog "Tail" buttons). */
  service?: string
  /** Resolve a product to its sources (product "Tail" button). */
  product?: string
}

export function useTailParams() {
  const [params, setParams] = useSearchParams()
  const value = useMemo<TailParams>(() => {
    const panes = params.getAll('sources')
      .map(p => p.split(',').map(s => s.trim()).filter(Boolean))
      .filter(p => p.length > 0)
      .slice(0, MAX_PANES)
    const h = Number(params.get('history'))
    return {
      panes,
      mode: params.get('mode') === 'live' ? 'live' : 'tail',
      history: Number.isFinite(h) && h > 0 ? Math.min(h, 5000) : 500,
      path: params.get('path') || undefined,
      service: params.get('service') || undefined,
      product: params.get('product') || undefined,
    }
  }, [params])

  const set = useCallback((patch: Partial<TailParams>) => {
    setParams(prev => {
      const cur = readParams(prev)
      const next = { ...cur, ...patch }
      const p = new URLSearchParams()
      for (const pane of next.panes) if (pane.length) p.append('sources', pane.join(','))
      if (next.mode !== 'tail') p.set('mode', next.mode)
      if (next.history !== 500) p.set('history', String(next.history))
      if (next.path) p.set('path', next.path)
      if (next.service) p.set('service', next.service)
      if (next.product) p.set('product', next.product)
      return p
    }, { replace: true })
  }, [setParams])

  return [value, set] as const
}

function readParams(p: URLSearchParams): TailParams {
  const h = Number(p.get('history'))
  return {
    panes: p.getAll('sources').map(s => s.split(',').filter(Boolean)).filter(s => s.length > 0),
    mode: p.get('mode') === 'live' ? 'live' : 'tail',
    history: Number.isFinite(h) && h > 0 ? h : 500,
    path: p.get('path') || undefined,
    service: p.get('service') || undefined,
    product: p.get('product') || undefined,
  }
}

export type PaneLayout = 'columns' | 'rows' | 'grid'
export type LogTextSize = '2xs' | 'xs' | 'sm' | 'base'

/** Text size steps for log views: the class and the matching fixed row height (px). */
export const LOG_TEXT_SIZES: Record<LogTextSize, { label: string; title: string; className: string; rowH: number }> = {
  '2xs': { label: 'S', title: 'Small (11px)', className: 'text-2xs', rowH: 18 },
  xs: { label: 'M', title: 'Medium (12px)', className: 'text-xs', rowH: 20 },
  sm: { label: 'L', title: 'Large (13px)', className: 'text-sm', rowH: 20 },
  base: { label: 'XL', title: 'Extra large (14px)', className: 'text-base', rowH: 22 },
}

export function logTextSize(size: string | undefined) {
  return LOG_TEXT_SIZES[size as LogTextSize] ?? LOG_TEXT_SIZES.xs
}

/** Resizable log columns; widths are in ch so they follow the text size. */
export type LogColumn = 'time' | 'level' | 'source'
export const LOG_COLUMN_DEFAULTS: Record<LogColumn, { width: number; min: number; max: number }> = {
  time: { width: 13, min: 6, max: 40 },
  level: { width: 6, min: 4, max: 16 },
  source: { width: 24, min: 6, max: 80 },
}

/** Time formats, with the time column width (ch) that fits each. */
export const LOG_TIME_FORMATS: Record<LogTimeFormat, { label: string; width: number }> = {
  time: { label: 'Time', width: 13 },
  datetime: { label: 'Date and time', width: 24 },
  iso: { label: 'ISO 8601', width: 30 },
}

export interface TailPrefs {
  wrap: boolean
  /** Line number column. */
  lineNumbers: boolean
  timestamps: boolean
  levels: boolean
  instances: boolean
  /** Column widths in ch; missing = default. */
  columns: Partial<Record<LogColumn, number>>
  /** How several panes are arranged. */
  layout: PaneLayout
  textSize: LogTextSize
  /** Alternate row shading. */
  zebra: boolean
  /** "local", "UTC" or an IANA zone such as "Europe/Berlin". */
  timeZone: string
  timeFormat: LogTimeFormat
  /**
   * Column view for JSON sources, by source id. Missing = on, with columns picked automatically.
   * `fields` undefined = automatic; an empty list = message only.
   */
  json: Record<string, JsonSourcePrefs>
  /** JSON rows: show the fields that aren't columns as dim key=value text after the message. */
  jsonOther: boolean
  /** JSON field column widths in ch, by field name; missing = fit the values. */
  fieldWidths: Record<string, number>
}

export interface JsonSourcePrefs {
  on: boolean
  fields?: string[]
}

const PREFS_KEY = 'avalok-tail-prefs'
const DEFAULT_PREFS: TailPrefs = {
  wrap: false, lineNumbers: true, timestamps: true, levels: true, instances: true, columns: {}, layout: 'columns', textSize: 'xs', zebra: false,
  timeZone: 'local', timeFormat: 'time', json: {}, jsonOther: false, fieldWidths: {},
}

export function columnWidth(prefs: TailPrefs, col: LogColumn) {
  if (col === 'time' && prefs.columns.time == null) return LOG_TIME_FORMATS[prefs.timeFormat]?.width ?? LOG_COLUMN_DEFAULTS.time.width
  return prefs.columns[col] ?? LOG_COLUMN_DEFAULTS[col].width
}

/** Display preferences shared by every pane, remembered per browser. */
export function useTailPrefs() {
  const [prefs, setPrefs] = useState<TailPrefs>(() => {
    try {
      const saved = { ...DEFAULT_PREFS, ...JSON.parse(localStorage.getItem(PREFS_KEY) || '{}') }
      if (!(saved.textSize in LOG_TEXT_SIZES)) saved.textSize = DEFAULT_PREFS.textSize
      if (!saved.columns || typeof saved.columns !== 'object') saved.columns = {}
      if (!saved.json || typeof saved.json !== 'object') saved.json = {}
      if (!saved.fieldWidths || typeof saved.fieldWidths !== 'object') saved.fieldWidths = {}
      if (!(saved.timeFormat in LOG_TIME_FORMATS)) saved.timeFormat = DEFAULT_PREFS.timeFormat
      if (typeof saved.timeZone !== 'string' || !isTimeZone(saved.timeZone)) saved.timeZone = DEFAULT_PREFS.timeZone
      return saved
    } catch {
      return DEFAULT_PREFS
    }
  })
  const update = useCallback((patch: Partial<TailPrefs>) => {
    setPrefs(p => {
      const next = { ...p, ...patch }
      localStorage.setItem(PREFS_KEY, JSON.stringify(next))
      return next
    })
  }, [])
  return [prefs, update] as const
}
