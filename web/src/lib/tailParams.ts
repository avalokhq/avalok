// Live tail state in the URL: /tail?sources=a,b&sources=c&mode=tail&history=500
// Each `sources` param is one pane (merged view of its sources), so any layout is a shareable link.
import { useCallback, useMemo, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import type { StreamMode } from './types'

export const MAX_PANES = 4
export const HISTORY_CHOICES = [100, 500, 1000, 5000] as const

export interface TailParams {
  panes: string[][]
  mode: StreamMode
  history: number
  path?: string
  /** Resolve a service to its sources (catalog "Tail" buttons). */
  service?: string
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
  }
}

export type PaneLayout = 'columns' | 'rows' | 'grid'
export type LogTextSize = 'xs' | 'sm'

export interface TailPrefs {
  wrap: boolean
  timestamps: boolean
  instances: boolean
  /** How several panes are arranged. */
  layout: PaneLayout
  /** Log text: small (12px) or medium (13px); rows stay 20px. */
  textSize: LogTextSize
  /** Alternate row shading. */
  zebra: boolean
}

const PREFS_KEY = 'avalok-tail-prefs'
const DEFAULT_PREFS: TailPrefs = { wrap: false, timestamps: true, instances: true, layout: 'columns', textSize: 'xs', zebra: false }

/** Display preferences shared by every pane, remembered per browser. */
export function useTailPrefs() {
  const [prefs, setPrefs] = useState<TailPrefs>(() => {
    try {
      return { ...DEFAULT_PREFS, ...JSON.parse(localStorage.getItem(PREFS_KEY) || '{}') }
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
