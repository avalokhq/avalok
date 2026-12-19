// Recently opened tail layouts and file sources, remembered per browser so the start screens can
// offer "pick up where you left off" instead of searching 1,000 services again.
import { useCallback, useSyncExternalStore } from 'react'
import { rememberSourceName } from './sourceNames'

export interface RecentSource {
  id: string
  name: string
}

export interface RecentTail {
  /** One entry per pane. */
  panes: RecentSource[][]
  at: number
}

export interface RecentFiles {
  source: RecentSource
  /** Last folder or file opened in it. */
  path?: string
  /** path is a file, not a folder. */
  file?: boolean
  at: number
}

const KEYS = { tail: 'avalok-recent-tail', files: 'avalok-recent-files' } as const
const MAX = 8
const listeners = new Set<() => void>()
const cache = new Map<string, unknown[]>()

function read<T>(key: string): T[] {
  if (!cache.has(key)) {
    let list: T[] = []
    try {
      const v = JSON.parse(localStorage.getItem(key) || '[]')
      if (Array.isArray(v)) list = v
    } catch { /* corrupt or blocked storage: start empty */ }
    cache.set(key, list)
  }
  return cache.get(key) as T[]
}

function write<T>(key: string, list: T[]) {
  cache.set(key, list)
  try { localStorage.setItem(key, JSON.stringify(list)) } catch { /* quota or private mode */ }
  listeners.forEach(l => l())
}

function subscribe(l: () => void) {
  listeners.add(l)
  return () => { listeners.delete(l) }
}

const paneKey = (panes: RecentSource[][]) => panes.map(p => p.map(s => s.id).sort().join(',')).join('|')

/** Records a tail layout once its source names are known. */
export function rememberTail(panes: RecentSource[][]) {
  if (!panes.length || panes.some(p => !p.length)) return
  const key = paneKey(panes)
  const rest = read<RecentTail>(KEYS.tail).filter(r => paneKey(r.panes) !== key)
  write(KEYS.tail, [{ panes, at: Date.now() }, ...rest].slice(0, MAX))
}

export function rememberFiles(source: RecentSource, path?: string, file?: boolean) {
  const rest = read<RecentFiles>(KEYS.files).filter(r => r.source.id !== source.id)
  write(KEYS.files, [{ source, path, file, at: Date.now() }, ...rest].slice(0, MAX))
}

export function forgetRecent(kind: keyof typeof KEYS, index: number) {
  const list = read<unknown>(KEYS[kind]).slice()
  list.splice(index, 1)
  write(KEYS[kind], list)
}

function useRecent<T>(kind: keyof typeof KEYS): T[] {
  const get = useCallback(() => read<T>(KEYS[kind]), [kind])
  const list = useSyncExternalStore(subscribe, get, get)
  for (const r of list as unknown as (RecentTail | RecentFiles)[]) {
    if ('panes' in r) r.panes.flat().forEach(s => rememberSourceName(s.id, s.name))
    else rememberSourceName(r.source.id, r.source.name)
  }
  return list
}

export const useRecentTails = () => useRecent<RecentTail>('tail')
export const useRecentFiles = () => useRecent<RecentFiles>('files')
