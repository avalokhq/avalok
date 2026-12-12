// Tiny query cache: enough for this app without pulling in a data-fetching library.
//
//   const { data, error, loading, refetch } = useQuery(['services', id], () => api.getService(id))
//   const list = useInfiniteList(['sources', params], cursor => api.listSources({ ...params, cursor }))
//   invalidate('services')   // refetches every mounted query whose key starts with "services"
//
// Keys are arrays serialized to JSON; `invalidate(prefix)` matches on the first element.
import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react'
import type { Page } from './types'

export type QueryKey = readonly unknown[]

interface Entry {
  data?: unknown
  error?: unknown
  promise?: Promise<void>
  updatedAt: number
  fetcher?: () => Promise<unknown>
  listeners: Set<() => void>
  version: number
}

const cache = new Map<string, Entry>()
const DEFAULT_STALE_MS = 30_000

const hash = (key: QueryKey) => JSON.stringify(key)

function entryFor(k: string): Entry {
  let e = cache.get(k)
  if (!e) {
    e = { updatedAt: 0, listeners: new Set(), version: 0 }
    cache.set(k, e)
  }
  return e
}

function notify(e: Entry) {
  e.version++
  e.listeners.forEach(l => l())
}

function run(k: string, force = false) {
  const e = entryFor(k)
  if (!e.fetcher || (e.promise && !force)) return
  const p = e.fetcher()
    .then(d => { if (e.promise === p) { e.data = d; e.error = undefined } })
    .catch(err => { if (e.promise === p) e.error = err })
    .finally(() => {
      if (e.promise === p) {
        e.promise = undefined
        e.updatedAt = Date.now()
        notify(e)
      }
    })
  e.promise = p
  notify(e)
}

// Invalidation listeners for infinite lists (which keep their own state).
const listListeners = new Set<{ key: QueryKey; reload: () => void }>()

function matches(key: QueryKey, prefix: string | QueryKey) {
  if (typeof prefix === 'string') return key[0] === prefix
  return prefix.every((p, i) => JSON.stringify(key[i]) === JSON.stringify(p))
}

/** Refetch mounted queries (and drop unmounted ones) whose key starts with `prefix`. */
export function invalidate(...prefixes: (string | QueryKey)[]) {
  for (const [k, e] of cache) {
    const key = JSON.parse(k) as QueryKey
    if (!prefixes.some(p => matches(key, p))) continue
    if (e.listeners.size > 0) run(k, true)
    else cache.delete(k)
  }
  for (const l of listListeners) if (prefixes.some(p => matches(l.key, p))) l.reload()
}

/** Overwrite cached data (optimistic updates). */
export function setQueryData<T>(key: QueryKey, updater: (prev: T | undefined) => T) {
  const e = entryFor(hash(key))
  e.data = updater(e.data as T | undefined)
  notify(e)
}

export interface QueryResult<T> {
  data: T | undefined
  error: unknown
  /** First load (no data yet). */
  loading: boolean
  /** Any request in flight, including background refreshes. */
  fetching: boolean
  refetch: () => void
}

interface QueryOptions {
  staleMs?: number
  /** Skip fetching (e.g. until a dependency is known). */
  enabled?: boolean
  /** Poll every N ms while mounted. */
  refreshMs?: number
}

export function useQuery<T>(key: QueryKey | null, fetcher: () => Promise<T>, opts: QueryOptions = {}): QueryResult<T> {
  const { staleMs = DEFAULT_STALE_MS, enabled = true, refreshMs } = opts
  const k = key && enabled ? hash(key) : null
  const fetcherRef = useRef(fetcher)
  useEffect(() => { fetcherRef.current = fetcher })

  const subscribe = useCallback((cb: () => void) => {
    if (!k) return () => {}
    const e = entryFor(k)
    e.listeners.add(cb)
    return () => { e.listeners.delete(cb) }
  }, [k])
  useSyncExternalStore(subscribe, () => (k ? entryFor(k).version : -1))

  useEffect(() => {
    if (!k) return
    const e = entryFor(k)
    e.fetcher = () => fetcherRef.current()
    if (e.data === undefined || Date.now() - e.updatedAt > staleMs) run(k)
  }, [k, staleMs])

  useEffect(() => {
    if (!k || !refreshMs) return
    const t = setInterval(() => { if (document.visibilityState === 'visible') run(k, true) }, refreshMs)
    return () => clearInterval(t)
  }, [k, refreshMs])

  const e = k ? cache.get(k) : undefined
  const refetch = useCallback(() => { if (k) run(k, true) }, [k])
  return {
    data: e?.data as T | undefined,
    error: e?.error,
    loading: !!k && e?.data === undefined && !e?.error,
    fetching: !!e?.promise,
    refetch,
  }
}

export interface InfiniteListResult<T> {
  items: T[]
  total: number
  loading: boolean
  loadingMore: boolean
  error: unknown
  hasMore: boolean
  loadMore: () => void
  refetch: () => void
  /** Replace one item in place (after an edit) without reloading the list. */
  update: (fn: (items: T[]) => T[]) => void
}

/** Cursor-paginated list with "load more" (infinite scroll). Resets when the key changes. */
export function useInfiniteList<T>(key: QueryKey | null, fetchPage: (cursor?: string) => Promise<Page<T>>): InfiniteListResult<T> {
  const k = key ? hash(key) : null
  const [state, setState] = useState<{ k: string | null; items: T[]; next?: string; total: number; error: unknown; loading: boolean; loadingMore: boolean }>(
    { k: null, items: [], total: 0, error: undefined, loading: !!k, loadingMore: false },
  )
  const fetchRef = useRef(fetchPage)
  useEffect(() => { fetchRef.current = fetchPage })
  const reqId = useRef(0)
  const stateRef = useRef(state)
  useEffect(() => { stateRef.current = state })

  const load = useCallback((cursor?: string) => {
    if (!k) return
    const id = ++reqId.current
    setState(s => cursor
      ? { ...s, loadingMore: true, error: undefined }
      : { k, items: s.k === k ? s.items : [], total: s.k === k ? s.total : 0, error: undefined, loading: true, loadingMore: false })
    fetchRef.current(cursor)
      .then(page => {
        if (id !== reqId.current) return
        setState(s => ({
          k,
          items: cursor ? [...s.items, ...(page.items ?? [])] : page.items ?? [],
          next: page.next_cursor || undefined,
          total: page.total ?? 0,
          error: undefined,
          loading: false,
          loadingMore: false,
        }))
      })
      .catch(err => {
        if (id !== reqId.current) return
        setState(s => ({ ...s, error: err, loading: false, loadingMore: false }))
      })
  }, [k])

  useEffect(() => { load() }, [load])

  useEffect(() => {
    if (!key) return
    const l = { key, reload: () => load() }
    listListeners.add(l)
    return () => { listListeners.delete(l) }
  // key identity changes every render; k is its stable form.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [k, load])

  const loadMore = useCallback(() => {
    const s = stateRef.current
    if (s.next && !s.loadingMore && !s.loading) load(s.next)
  }, [load])

  const update = useCallback((fn: (items: T[]) => T[]) => setState(s => ({ ...s, items: fn(s.items) })), [])

  const stale = state.k !== k
  return {
    items: stale ? [] : state.items,
    total: stale ? 0 : state.total,
    loading: stale ? !!k : state.loading,
    loadingMore: state.loadingMore,
    error: stale ? undefined : state.error,
    hasMore: !stale && !!state.next,
    loadMore,
    refetch: () => load(),
    update,
  }
}

/** Shallow helper for mutations: tracks pending state and returns the result or throws. */
export function useMutation<A extends unknown[], R>(fn: (...args: A) => Promise<R>) {
  const [pending, setPending] = useState(false)
  const fnRef = useRef(fn)
  useEffect(() => { fnRef.current = fn })
  const mutate = useCallback(async (...args: A) => {
    setPending(true)
    try {
      return await fnRef.current(...args)
    } finally {
      setPending(false)
    }
  }, [])
  return { mutate, pending }
}
