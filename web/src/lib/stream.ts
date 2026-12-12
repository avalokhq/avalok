// One multiplexed live-tail WebSocket per browser tab (GET /api/v1/stream).
//
// Every pane subscribes through `streamClient.subscribe(...)`; the client owns the socket,
// numbers subscriptions, tracks the last `seq` per subscription, and on reconnect re-subscribes
// each one with `resume_from` so no lines are lost (or a `skipped` marker explains the gap).
// It handles server `reconnect` frames (hub draining), exponential backoff with jitter and
// keepalive pings. Components use the `useStream` hook in lib/useStream.ts.
import type { ServerFrame, SourceKind, StreamMode, WireLine } from './types'

export type ConnectionState = 'idle' | 'connecting' | 'open' | 'reconnecting'

export interface SubscribeOptions {
  sourceId: string
  mode: StreamMode
  history?: number
  /** Browsable sources: tail one specific file/object. */
  path?: string
}

/** Events delivered to a subscriber. `lines` carry `seq` of the first line. */
export type StreamEvent =
  | { type: 'subscribed'; source: { id: string; name: string; kind: SourceKind } }
  | { type: 'lines'; seq: number; lines: WireLine[] }
  | { type: 'history_end' }
  | { type: 'skipped'; count: number; reason: string }
  | { type: 'status'; state: string; message?: string }
  | { type: 'error'; code: string; message?: string }
  | { type: 'closed'; reason: string }
  /** Synthesized by the client while the socket is down or resuming. */
  | { type: 'connection'; state: ConnectionState }

type Listener = (ev: StreamEvent) => void

interface Sub {
  id: string
  opts: SubscribeOptions
  listener: Listener
  /** Last seq received; resume_from = lastSeq + 1 after a reconnect. */
  lastSeq: number | null
}

const PING_MS = 20_000
const IDLE_CLOSE_MS = 5_000
const BACKOFF_BASE_MS = 500
const BACKOFF_MAX_MS = 30_000

export class StreamClient {
  private ws: WebSocket | null = null
  private subs = new Map<string, Sub>()
  private nextId = 1
  private attempt = 0
  private state: ConnectionState = 'idle'
  private stateListeners = new Set<(s: ConnectionState) => void>()
  private reconnectTimer: ReturnType<typeof setTimeout> | undefined
  private pingTimer: ReturnType<typeof setInterval> | undefined
  private idleTimer: ReturnType<typeof setTimeout> | undefined
  private url: () => string

  constructor(url?: () => string) {
    this.url = url ?? (() => {
      const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
      return `${proto}//${window.location.host}/api/v1/stream`
    })
    if (typeof window !== 'undefined') {
      window.addEventListener('online', () => { if (this.state === 'reconnecting') this.reconnectNow() })
    }
  }

  getState() {
    return this.state
  }

  onState(fn: (s: ConnectionState) => void): () => void {
    this.stateListeners.add(fn)
    return () => { this.stateListeners.delete(fn) }
  }

  /** Subscribes to one source. Returns the unsubscribe function. */
  subscribe(opts: SubscribeOptions, listener: Listener): () => void {
    const id = `s${this.nextId++}`
    const sub: Sub = { id, opts, listener, lastSeq: null }
    this.subs.set(id, sub)
    clearTimeout(this.idleTimer)
    if (this.ws?.readyState === WebSocket.OPEN) this.sendSubscribe(sub)
    else this.ensureConnected()
    listener({ type: 'connection', state: this.state })
    return () => this.unsubscribe(id)
  }

  private unsubscribe(id: string) {
    if (!this.subs.delete(id)) return
    this.send({ op: 'unsubscribe', sub: id })
    if (this.subs.size === 0) {
      clearTimeout(this.idleTimer)
      // Grace period so navigating between panes doesn't churn the socket.
      this.idleTimer = setTimeout(() => { if (this.subs.size === 0) this.shutdown() }, IDLE_CLOSE_MS)
    }
  }

  private setState(s: ConnectionState) {
    if (this.state === s) return
    this.state = s
    this.stateListeners.forEach(fn => fn(s))
    this.subs.forEach(sub => sub.listener({ type: 'connection', state: s }))
  }

  private ensureConnected() {
    if (this.ws && (this.ws.readyState === WebSocket.OPEN || this.ws.readyState === WebSocket.CONNECTING)) return
    if (this.reconnectTimer) return
    this.open()
  }

  private open() {
    this.reconnectTimer = undefined
    this.setState(this.attempt === 0 ? 'connecting' : 'reconnecting')
    let ws: WebSocket
    try {
      ws = new WebSocket(this.url())
    } catch {
      this.scheduleReconnect()
      return
    }
    this.ws = ws
    ws.onopen = () => {
      if (this.ws !== ws) return
      this.attempt = 0
      this.setState('open')
      this.subs.forEach(sub => this.sendSubscribe(sub))
      clearInterval(this.pingTimer)
      this.pingTimer = setInterval(() => this.send({ op: 'ping' }), PING_MS)
    }
    ws.onmessage = ev => {
      if (this.ws !== ws) return
      let frame: ServerFrame
      try { frame = JSON.parse(String(ev.data)) } catch { return }
      this.handle(frame)
    }
    ws.onclose = () => {
      if (this.ws !== ws) return
      this.ws = null
      clearInterval(this.pingTimer)
      if (this.subs.size > 0) this.scheduleReconnect()
      else this.setState('idle')
    }
    ws.onerror = () => { /* onclose follows */ }
  }

  private handle(frame: ServerFrame) {
    switch (frame.type) {
      case 'pong':
        return
      case 'reconnect':
        // The hub is draining: drop this socket and come back after the hinted delay.
        this.dropSocket()
        this.scheduleReconnect(frame.after_ms)
        return
    }
    const sub = this.subs.get(frame.sub)
    if (!sub) return
    switch (frame.type) {
      case 'lines':
        if (frame.lines.length > 0) sub.lastSeq = frame.seq + frame.lines.length - 1
        sub.listener({ type: 'lines', seq: frame.seq, lines: frame.lines })
        break
      case 'subscribed':
        sub.listener({ type: 'subscribed', source: frame.source })
        break
      case 'history_end':
        sub.listener({ type: 'history_end' })
        break
      case 'skipped':
        sub.listener({ type: 'skipped', count: frame.count, reason: frame.reason })
        break
      case 'status':
        sub.listener({ type: 'status', state: frame.state, message: frame.message })
        break
      case 'error':
        sub.listener({ type: 'error', code: frame.code, message: frame.message })
        break
      case 'closed':
        // The server ended this subscription for good (access revoked, source deleted).
        this.subs.delete(sub.id)
        sub.listener({ type: 'closed', reason: frame.reason })
        break
    }
  }

  private sendSubscribe(sub: Sub) {
    const resuming = sub.lastSeq !== null
    this.send({
      op: 'subscribe',
      sub: sub.id,
      source_id: sub.opts.sourceId,
      mode: sub.opts.mode,
      history: resuming ? 0 : sub.opts.history,
      path: sub.opts.path || undefined,
      resume_from: resuming ? (sub.lastSeq as number) + 1 : undefined,
    })
  }

  private send(msg: Record<string, unknown>) {
    if (this.ws?.readyState === WebSocket.OPEN) this.ws.send(JSON.stringify(msg))
  }

  private scheduleReconnect(afterMs?: number) {
    clearTimeout(this.reconnectTimer)
    const delay = afterMs ?? Math.min(BACKOFF_MAX_MS, BACKOFF_BASE_MS * 2 ** this.attempt) * (0.75 + Math.random() * 0.5)
    this.attempt++
    this.setState('reconnecting')
    this.reconnectTimer = setTimeout(() => this.open(), delay)
  }

  private reconnectNow() {
    clearTimeout(this.reconnectTimer)
    this.reconnectTimer = undefined
    this.open()
  }

  private dropSocket() {
    const ws = this.ws
    this.ws = null
    clearInterval(this.pingTimer)
    if (ws) {
      ws.onclose = null
      try { ws.close() } catch { /* already closed */ }
    }
  }

  private shutdown() {
    clearTimeout(this.reconnectTimer)
    this.reconnectTimer = undefined
    this.attempt = 0
    this.dropSocket()
    this.setState('idle')
  }
}

/** The tab-wide client. */
export const streamClient = new StreamClient()
