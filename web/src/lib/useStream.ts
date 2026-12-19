// React binding for the multiplexed stream: subscribes to N sources and keeps a capped ring
// buffer of rows (lines + inline markers). Renders are throttled to one per animation frame.
import { useCallback, useEffect, useRef, useState } from 'react'
import { streamClient, type ConnectionState, type StreamEvent } from './stream'
import type { StreamMode } from './types'

export type MarkerKind = 'skipped' | 'status' | 'closed' | 'error'

export interface LineRow {
  kind: 'line'
  id: number
  /** Source id the line came from. */
  src: string
  /**
   * Line number, kubetail style: history counts up to 0 (the last history line), live lines are 1, 2, 3…
   * Undefined while history is still arriving. Stays with the line through filtering and buffer trims.
   */
  n?: number
  /** Arrived before its source finished sending history. */
  h?: boolean
  t?: string
  i?: string
  s?: string
  m: string
}

export interface MarkerRow {
  kind: 'marker'
  id: number
  src: string
  marker: MarkerKind
  text: string
  tone: 'info' | 'warning' | 'danger'
}

export type StreamRow = LineRow | MarkerRow

export interface SourceStreamState {
  name?: string
  /** Upstream state reported by the hub (status frames). */
  state: 'pending' | 'connecting' | 'live' | 'reconnecting' | 'error' | 'closed'
  message?: string
  historyDone: boolean
}

export interface UseStreamOptions {
  mode?: StreamMode
  history?: number
  path?: string
  /** Ring buffer capacity (rows). */
  cap?: number
  /** When true, incoming rows are held in a pending buffer until resumed. */
  paused?: boolean
}

export interface UseStreamResult {
  rows: StreamRow[]
  /** Rows received while paused. */
  pendingCount: number
  sources: Record<string, SourceStreamState>
  connection: ConnectionState
  /** True once every subscription finished sending history. */
  historyDone: boolean
  /** Total rows dropped from the head of the buffer because of the cap. */
  dropped: number
  clear: () => void
}

const DEFAULT_CAP = 50_000

/**
 * Why lines are missing. The server never drops lines for a slow tab; it only reports a gap when
 * the lines left its buffer (hub.buffer_lines) before this tab could get them.
 */
const SKIP_REASONS: Record<string, string> = {
  too_far_behind: 'this tab fell further behind than the server keeps. Open the source in Files to read them',
  resume_gap: 'they left the server buffer while this tab was disconnected. Open the source in Files to read them',
  slow_client: 'this tab fell behind (older server). Open the source in Files to read them',
}

function skippedText(count: number, reason: string) {
  const what = count > 0 ? `${count.toLocaleString()} ${count === 1 ? 'line' : 'lines'} missing` : 'Some lines may be missing'
  return `${what}: ${SKIP_REASONS[reason] ?? reason}`
}

const CLOSE_REASONS: Record<string, string> = {
  access_revoked: 'Your access to this source was removed.',
  source_deleted: 'This source was deleted.',
  unsubscribed: 'Stream ended.',
}

export function useStream(sourceIds: string[], opts: UseStreamOptions = {}): UseStreamResult {
  const { mode = 'tail', history = 500, path, cap = DEFAULT_CAP, paused = false } = opts
  const key = sourceIds.join(',')

  const rowsRef = useRef<StreamRow[]>([])
  const pendingRef = useRef<StreamRow[]>([])
  const droppedRef = useRef(0)
  const nextId = useRef(1)
  /** Next live line number. */
  const liveNo = useRef(1)
  const pausedRef = useRef(paused)
  const [, setVersion] = useState(0)
  const [sources, setSources] = useState<Record<string, SourceStreamState>>({})
  const [connection, setConnection] = useState<ConnectionState>(streamClient.getState())
  const frame = useRef<number | null>(null)

  const bump = useCallback(() => {
    if (frame.current !== null) return
    frame.current = requestAnimationFrame(() => {
      frame.current = null
      setVersion(v => v + 1)
    })
  }, [])

  const trim = useCallback((buf: StreamRow[]) => {
    if (buf.length > cap) {
      const over = buf.length - cap
      buf.splice(0, over)
      droppedRef.current += over
    }
  }, [cap])

  const push = useCallback((items: StreamRow[]) => {
    const target = pausedRef.current ? pendingRef.current : rowsRef.current
    for (const r of items) target.push(r)
    trim(target)
    bump()
  }, [bump, trim])

  // Flush the pending buffer when un-paused.
  useEffect(() => {
    pausedRef.current = paused
    if (!paused && pendingRef.current.length > 0) {
      for (const r of pendingRef.current) rowsRef.current.push(r)
      pendingRef.current = []
      trim(rowsRef.current)
      bump()
    }
  }, [paused, bump, trim])

  useEffect(() => {
    rowsRef.current = []
    pendingRef.current = []
    droppedRef.current = 0
    liveNo.current = 1
    const ids = key ? key.split(',') : []
    const initial: Record<string, SourceStreamState> = {}
    for (const id of ids) initial[id] = { state: 'pending', historyDone: false }
    setSources(initial)
    setVersion(v => v + 1)
    if (ids.length === 0) return

    // In live mode nothing is history; otherwise a source's lines are history until its history_end.
    const done = new Set<string>(mode === 'live' ? ids : [])
    // Called once per source when its history ends (or it fails before that).
    const finishHistory = (id: string) => {
      if (done.has(id)) return
      done.add(id)
      if (done.size < ids.length) return
      // Merge history from several sources into time order once all of it arrived.
      if (ids.length > 1) sortByTime(rowsRef.current)
      numberHistory(rowsRef.current, pendingRef.current)
      bump()
    }
    const patch = (id: string, p: Partial<SourceStreamState>) =>
      setSources(s => ({ ...s, [id]: { ...(s[id] ?? { state: 'pending', historyDone: false }), ...p } }))

    const marker = (src: string, marker: MarkerKind, text: string, tone: MarkerRow['tone']): MarkerRow =>
      ({ kind: 'marker', id: nextId.current++, src, marker, text, tone })

    const unsubs = ids.map(id => streamClient.subscribe({ sourceId: id, mode, history, path }, (ev: StreamEvent) => {
      switch (ev.type) {
        case 'connection':
          setConnection(ev.state)
          break
        case 'subscribed':
          patch(id, { name: ev.source.name, state: 'connecting' })
          break
        case 'lines': {
          const out: LineRow[] = new Array(ev.lines.length)
          for (let j = 0; j < ev.lines.length; j++) {
            const l = ev.lines[j]
            out[j] = done.has(id)
              ? { kind: 'line', id: nextId.current++, src: id, n: liveNo.current++, t: l.t, i: l.i, s: l.s, m: l.m }
              : { kind: 'line', id: nextId.current++, src: id, h: true, t: l.t, i: l.i, s: l.s, m: l.m }
          }
          push(out)
          break
        }
        case 'history_end':
          patch(id, { historyDone: true })
          finishHistory(id)
          break
        case 'skipped':
          push([marker(id, 'skipped', skippedText(ev.count, ev.reason), 'warning')])
          break
        case 'status':
          patch(id, { state: ev.state === 'live' || ev.state === 'connecting' || ev.state === 'reconnecting' || ev.state === 'error' ? ev.state : 'live', message: ev.message })
          if (ev.message || ev.state === 'reconnecting' || ev.state === 'error') {
            push([marker(id, 'status', ev.message ?? statusText(ev.state), ev.state === 'error' ? 'danger' : 'info')])
          }
          break
        case 'error':
          patch(id, { state: 'error', message: ev.message ?? ev.code })
          finishHistory(id)
          push([marker(id, 'error', ev.message ?? errorText(ev.code), 'danger')])
          break
        case 'closed':
          patch(id, { state: 'closed', message: CLOSE_REASONS[ev.reason] ?? ev.reason })
          finishHistory(id)
          push([marker(id, 'closed', CLOSE_REASONS[ev.reason] ?? `Stream closed: ${ev.reason}`, ev.reason === 'unsubscribed' ? 'info' : 'danger')])
          break
      }
    }))
    return () => unsubs.forEach(u => u())
  }, [key, mode, history, path, push, bump])

  useEffect(() => () => { if (frame.current !== null) cancelAnimationFrame(frame.current) }, [])

  const clear = useCallback(() => {
    rowsRef.current = []
    pendingRef.current = []
    droppedRef.current = 0
    setVersion(v => v + 1)
  }, [])

  const states = Object.values(sources)
  return {
    // A fresh array identity each render so memoized consumers recompute.
    rows: rowsRef.current.slice(),
    pendingCount: pendingRef.current.length,
    sources,
    connection,
    historyDone: states.length > 0 && states.every(s => s.historyDone || s.state === 'error' || s.state === 'closed'),
    dropped: droppedRef.current,
    clear,
  }
}

/** Numbers history lines so the last one is 0 and earlier ones count down (-1, -2, …). */
function numberHistory(...bufs: StreamRow[][]) {
  let count = 0
  for (const buf of bufs) for (const r of buf) if (r.kind === 'line' && r.h) count++
  let n = 1 - count
  for (const buf of bufs) for (const r of buf) if (r.kind === 'line' && r.h) r.n = n++
}

function sortByTime(rows: StreamRow[]) {
  // Stable sort; rows without a timestamp keep their relative position by inheriting the previous one.
  let last = ''
  const keyed = rows.map((r, idx) => {
    const t = r.kind === 'line' && r.t ? r.t : last
    last = t
    return { r, t, idx }
  })
  keyed.sort((a, b) => (a.t < b.t ? -1 : a.t > b.t ? 1 : a.idx - b.idx))
  for (let j = 0; j < keyed.length; j++) rows[j] = keyed[j].r
}

function statusText(state: string) {
  switch (state) {
    case 'reconnecting': return 'Upstream connection lost, reconnecting…'
    case 'error': return 'Upstream error'
    case 'live': return 'Live'
    default: return state
  }
}

function errorText(code: string) {
  switch (code) {
    case 'forbidden': return "You don't have access to this source."
    case 'not_found': return 'This source no longer exists.'
    case 'limit': return 'Too many open streams. Close a pane and try again.'
    case 'upstream_error': return 'Could not read from the source.'
    default: return code
  }
}
