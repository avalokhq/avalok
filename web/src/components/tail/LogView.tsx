import { useCallback, useEffect, useImperativeHandle, useLayoutEffect, useRef, useState } from 'react'
import { useVirtualizer } from '@tanstack/react-virtual'
import { ArrowDown, Pause, Play } from 'lucide-react'
import { SpinnerIcon } from '../ui/Spinner'
import Button from '../ui/Button'
import { formatLogTime } from '../../lib/format'
import { highlight, rowLevel } from '../../lib/logFilter'
import type { LineRow, MarkerRow, StreamRow } from '../../lib/useStream'
import type { TailPrefs } from '../../lib/tailParams'
import { SOURCE_TEXT, sourceColorIndex } from '../../lib/sourceColor'
import { toneSoft, toneText, levelTone } from '../../lib/statusTone'
import { cn } from '../../lib/cn'

export interface LogViewHandle {
  jumpToBottom: () => void
}

interface Props {
  rows: StreamRow[]
  /** Unfiltered row count, to tell "no lines" from "nothing matches". */
  totalRows: number
  prefs: TailPrefs
  /** Show the source name column (pane merges several sources). */
  multiSource: boolean
  sourceName: (id: string) => string
  filterRe?: RegExp
  termRe?: RegExp
  paused: boolean
  pendingCount: number
  onResume: () => void
  waiting: boolean
  onClearFilter?: () => void
  handleRef?: React.Ref<LogViewHandle>
}

const ROW_H = 20
const USER_SCROLL_WINDOW_MS = 600
const LEVEL_LABEL: Record<string, string> = { error: 'ERR', warn: 'WRN', info: 'INF', debug: 'DBG' }

/** Virtualized, follow-the-tail log list with an "N new lines" pill when you scroll away. */
export default function LogView({
  rows, totalRows, prefs, multiSource, sourceName, filterRe, termRe, paused, pendingCount, onResume, waiting, onClearFilter, handleRef,
}: Props) {
  const scrollRef = useRef<HTMLDivElement>(null)
  const [following, setFollowing] = useState(true)
  const userScrollAt = useRef(0)
  const lastSeenId = useRef(0)
  const widest = useRef(0)

  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => ROW_H,
    overscan: 20,
    getItemKey: i => rows[i]?.id ?? i,
  })

  const jumpToBottom = useCallback(() => {
    setFollowing(true)
    const el = scrollRef.current
    if (el) el.scrollTop = el.scrollHeight
  }, [])
  useImperativeHandle(handleRef, () => ({ jumpToBottom }), [jumpToBottom])

  const lastId = rows.length ? rows[rows.length - 1].id : 0
  useLayoutEffect(() => {
    if (!following) return
    const el = scrollRef.current
    if (el) el.scrollTop = el.scrollHeight
  }, [lastId, rows.length, following, prefs.wrap])

  useEffect(() => {
    if (following) lastSeenId.current = lastId
  }, [following, lastId])

  useEffect(() => { virtualizer.measure() }, [prefs.wrap, prefs.timestamps, prefs.instances, prefs.textSize, virtualizer])
  if (rows.length === 0) widest.current = 0

  function onScroll() {
    const el = scrollRef.current
    if (!el) return
    const atBottom = el.scrollHeight - el.scrollTop - el.clientHeight < ROW_H * 1.5
    if (atBottom) {
      if (!following) setFollowing(true)
    } else if (following && Date.now() - userScrollAt.current < USER_SCROLL_WINDOW_MS) {
      setFollowing(false)
    }
  }
  const markUser = () => { userScrollAt.current = Date.now() }

  let newCount = 0
  if (!following) {
    for (let i = rows.length - 1; i >= 0 && rows[i].id > lastSeenId.current; i--) newCount++
  }

  const items = virtualizer.getVirtualItems()
  if (!prefs.wrap) {
    for (const it of items) {
      const r = rows[it.index]
      if (r?.kind === 'line' && r.m.length > widest.current) widest.current = Math.min(r.m.length, 4000)
    }
  }
  const prefixCh = (prefs.timestamps ? 14 : 0) + 5 + (multiSource || prefs.instances ? 25 : 0)

  return (
    <div className="relative flex min-h-0 flex-1 flex-col">
      <div
        ref={scrollRef}
        onScroll={onScroll}
        onWheel={markUser}
        onTouchMove={markUser}
        onPointerDown={markUser}
        onKeyDown={markUser}
        tabIndex={0}
        role="log"
        aria-live="off"
        aria-label="Log lines"
        className={cn('log-surface log-scroll min-h-0 flex-1 outline-none', prefs.wrap ? 'overflow-y-auto overflow-x-hidden' : 'overflow-auto')}
      >
        <div
          style={{
            height: virtualizer.getTotalSize(),
            position: 'relative',
            minWidth: prefs.wrap ? undefined : `calc(${prefixCh + widest.current}ch + 3rem)`,
          }}
          className={cn('font-mono', prefs.textSize === 'sm' ? 'text-sm' : 'text-xs')}
        >
          {items.map(it => {
            const r = rows[it.index]
            if (!r) return null
            return (
              <div
                key={it.key}
                data-index={it.index}
                ref={prefs.wrap ? virtualizer.measureElement : undefined}
                style={{ position: 'absolute', top: 0, left: 0, right: 0, transform: `translateY(${it.start}px)`, height: prefs.wrap ? undefined : ROW_H }}
              >
                {r.kind === 'marker'
                  ? <MarkerLine row={r} name={multiSource ? sourceName(r.src) : undefined} />
                  : <Line row={r} prefs={prefs} alt={prefs.zebra && it.index % 2 === 1} multiSource={multiSource} sourceName={sourceName} filterRe={filterRe} termRe={termRe} />}
              </div>
            )
          })}
        </div>

        {rows.length === 0 && (
          <div className="absolute inset-0 flex items-center justify-center p-6 text-center">
            {totalRows > 0 ? (
              <div className="space-y-2">
                <p className="text-sm text-fg-secondary">No lines match the filter.</p>
                {onClearFilter && <Button size="sm" onClick={onClearFilter}>Clear filter</Button>}
              </div>
            ) : waiting ? (
              <p className="flex items-center gap-2 text-sm text-fg-muted"><SpinnerIcon /> Connecting and loading recent lines…</p>
            ) : (
              <p className="max-w-sm text-sm text-fg-muted">No lines yet. New lines appear here as soon as they're written.</p>
            )}
          </div>
        )}
      </div>

      {(paused || !following) && (
        <div className="pointer-events-none absolute inset-x-0 bottom-3 flex justify-center">
          {paused ? (
            <button
              type="button"
              onClick={onResume}
              className="pointer-events-auto flex cursor-pointer items-center gap-2 rounded-full border border-warning-line bg-surface-raised px-3 py-1.5 text-xs font-medium text-fg shadow-md transition-colors hover:bg-hover animate-scale-in"
            >
              <Pause className="size-3.5 text-warning" />
              Paused{pendingCount > 0 && <> · <span className="tabular-nums">{pendingCount.toLocaleString()}</span> new {pendingCount === 1 ? 'line' : 'lines'}</>}
              <span className="flex items-center gap-1 text-accent"><Play className="size-3.5" /> Resume</span>
            </button>
          ) : (
            <button
              type="button"
              onClick={jumpToBottom}
              className="pointer-events-auto flex cursor-pointer items-center gap-1.5 rounded-full border border-accent-line bg-surface-raised px-3 py-1.5 text-xs font-medium text-fg shadow-md transition-colors hover:bg-hover animate-scale-in"
            >
              <ArrowDown className="size-3.5 text-accent" />
              {newCount > 0 ? <><span className="tabular-nums">{newCount.toLocaleString()}</span> new {newCount === 1 ? 'line' : 'lines'}</> : 'Jump to latest'}
            </button>
          )}
        </div>
      )}
    </div>
  )
}

function Line({ row, prefs, alt, multiSource, sourceName, filterRe, termRe }: {
  row: LineRow; prefs: TailPrefs; alt?: boolean; multiSource: boolean; sourceName: (id: string) => string; filterRe?: RegExp; termRe?: RegExp
}) {
  const level = rowLevel(row)
  const tone = levelTone(level)
  const tag = multiSource ? (prefs.instances && row.i ? `${sourceName(row.src)}/${row.i}` : sourceName(row.src)) : prefs.instances ? row.i : undefined
  const colorKey = row.i ? `${row.src}/${row.i}` : row.src
  return (
    <div
      className={cn(
        'log-row flex items-start gap-3 border-l-2 px-3 leading-5 hover:bg-hover',
        alt && 'log-row-alt',
        row.s === 'stderr' ? 'border-l-danger-line' : 'border-l-transparent',
        prefs.wrap ? 'min-h-5' : 'h-5',
      )}
    >
      {prefs.timestamps && (
        <span className="w-[13ch] shrink-0 select-none text-fg-faint" title={row.t}>{row.t ? formatLogTime(row.t) : ''}</span>
      )}
      <span
        className={cn('mt-0.5 flex h-4 w-[4ch] shrink-0 select-none items-center justify-center rounded-sm text-2xs font-semibold', level === 'info' ? 'text-fg-faint' : cn(toneSoft[tone], toneText[tone]))}
      >
        {LEVEL_LABEL[level] ?? 'INF'}
      </span>
      {(multiSource || prefs.instances) && (
        <span className={cn('w-[24ch] shrink-0 truncate', tag ? SOURCE_TEXT[sourceColorIndex(colorKey)] : '')} title={tag}>
          {tag}
        </span>
      )}
      <span className={cn('min-w-0 flex-1 text-fg', level === 'debug' && 'text-fg-muted', prefs.wrap ? 'whitespace-pre-wrap break-all' : 'whitespace-pre')}>
        {highlight(row.m, filterRe, termRe).map((s, i) =>
          s.mark ? (
            <mark key={i} className={cn('rounded-sm text-fg', s.mark === 'filter' ? 'bg-accent-soft ring-1 ring-accent-line' : 'bg-warning-soft')}>{s.text}</mark>
          ) : (
            <span key={i}>{s.text}</span>
          ),
        )}
      </span>
    </div>
  )
}

function MarkerLine({ row, name }: { row: MarkerRow; name?: string }) {
  return (
    <div className={cn('flex h-5 items-center gap-2 px-3 font-sans text-xs', toneText[row.tone === 'info' ? 'info' : row.tone])}>
      <span className="h-px flex-1 bg-line" aria-hidden />
      <span className={cn('truncate rounded-full px-2', toneSoft[row.tone])}>
        {name && <span className="font-medium">{name}: </span>}
        {row.text}
      </span>
      <span className="h-px flex-1 bg-line" aria-hidden />
    </div>
  )
}
