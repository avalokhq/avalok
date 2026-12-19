import { useCallback, useEffect, useImperativeHandle, useLayoutEffect, useRef, useState } from 'react'
import { useVirtualizer } from '@tanstack/react-virtual'
import { ArrowDown, ChevronDown } from 'lucide-react'
import Popover from '../ui/Popover'
import { TimeSettings } from './ViewOptions'
import { SpinnerIcon } from '../ui/Spinner'
import Button from '../ui/Button'
import ResizeHandle from '../ui/ResizeHandle'
import { formatLogTime, zoneShortName } from '../../lib/format'
import { highlight, rowLevel } from '../../lib/logFilter'
import type { LineRow, MarkerRow, StreamRow } from '../../lib/useStream'
import { LOG_COLUMN_DEFAULTS, columnWidth, logTextSize, type LogColumn, type TailPrefs } from '../../lib/tailParams'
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
  /** Persists column widths after a resize. */
  onPrefsChange?: (p: Partial<TailPrefs>) => void
  /** Show the source name column (pane merges several sources). */
  multiSource: boolean
  sourceName: (id: string) => string
  filterRe?: RegExp
  termRe?: RegExp
  /** Pinned to the newest line. Off: the view holds still and new lines land below it. */
  following: boolean
  onFollowingChange: (following: boolean) => void
  waiting: boolean
  onClearFilter?: () => void
  handleRef?: React.Ref<LogViewHandle>
}

const USER_SCROLL_WINDOW_MS = 600
const LEVEL_LABEL: Record<string, string> = { error: 'ERR', warn: 'WRN', info: 'INF', debug: 'DBG' }

/**
 * Virtualized, follow-the-tail log list. Scrolling up or clicking into the lines stops following; new lines keep
 * landing below with an "N new lines" pill. Scrolling back to the bottom follows again.
 */
export default function LogView({
  rows, totalRows, prefs, onPrefsChange, multiSource, sourceName, filterRe, termRe, following, onFollowingChange, waiting, onClearFilter, handleRef,
}: Props) {
  const scrollRef = useRef<HTMLDivElement>(null)
  const userScrollAt = useRef(0)
  const lastSeenId = useRef(0)
  const widest = useRef(0)
  /** First row in view, kept so a layout change doesn't lose your place. */
  const topIndex = useRef(0)
  const headerRef = useRef<HTMLDivElement>(null)
  const chRef = useRef<HTMLSpanElement>(null)
  // Column widths while dragging; committed to prefs on release.
  const [draft, setDraftState] = useState<Partial<Record<LogColumn, number>>>({})
  /** The clicked line, outlined (kubetail style). Arrow keys move it, Esc clears it. */
  const [selectedId, setSelectedId] = useState<number | null>(null)
  const draftRef = useRef(draft)
  const setDraft = (d: Partial<Record<LogColumn, number>>) => { draftRef.current = d; setDraftState(d) }
  const size = logTextSize(prefs.textSize)
  const ROW_H = size.rowH

  const showSource = multiSource || prefs.instances
  const timeW = draft.time ?? columnWidth(prefs, 'time')
  const sourceW = draft.source ?? columnWidth(prefs, 'source')
  const levelW = draft.level ?? columnWidth(prefs, 'level')

  // Row heights are cached per key, so the key carries the layout: when wrapping, widths or text size change, every
  // row is measured afresh instead of keeping heights from the old layout (which overlapped or left gaps). While
  // dragging a column the rows on screen re-measure through their ResizeObserver; the key changes on release.
  const layoutKey = prefs.wrap
    ? [prefs.textSize, prefs.lineNumbers, prefs.timestamps && columnWidth(prefs, 'time'), prefs.levels && columnWidth(prefs, 'level'), showSource && columnWidth(prefs, 'source')].join('|')
    : prefs.textSize
  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => ROW_H,
    overscan: 20,
    getItemKey: i => `${rows[i]?.id ?? i}:${layoutKey}`,
  })

  const jumpToBottom = useCallback(() => {
    onFollowingChange(true)
    const el = scrollRef.current
    if (el) el.scrollTop = el.scrollHeight
  }, [onFollowingChange])
  useImperativeHandle(handleRef, () => ({ jumpToBottom }), [jumpToBottom])

  // Stay pinned to the bottom while following, including when rows grow after they're measured.
  const lastId = rows.length ? rows[rows.length - 1].id : 0
  const totalSize = virtualizer.getTotalSize()
  useLayoutEffect(() => {
    if (!following) return
    const el = scrollRef.current
    if (el) el.scrollTop = el.scrollHeight
  }, [lastId, rows.length, following, totalSize, layoutKey])

  // Not following: keep the row you were reading at the top when the layout changes.
  const prevLayoutKey = useRef(layoutKey)
  useLayoutEffect(() => {
    if (prevLayoutKey.current === layoutKey) return
    prevLayoutKey.current = layoutKey
    if (!following) virtualizer.scrollToIndex(topIndex.current, { align: 'start' })
  }, [layoutKey, following, virtualizer])

  useEffect(() => {
    if (following) lastSeenId.current = lastId
  }, [following, lastId])

  if (rows.length === 0) widest.current = 0

  function onScroll() {
    const el = scrollRef.current
    if (!el) return
    if (headerRef.current) headerRef.current.style.transform = `translateX(${-el.scrollLeft}px)`
    const top = el.scrollTop
    topIndex.current = virtualizer.getVirtualItems().find(it => it.end > top)?.index ?? 0
    if (Date.now() - userScrollAt.current >= USER_SCROLL_WINDOW_MS) return
    const atBottom = el.scrollHeight - top - el.clientHeight < ROW_H * 1.5
    if (atBottom !== following) onFollowingChange(atBottom)
  }
  const markUser = () => { userScrollAt.current = Date.now() }
  // Clicking into the lines (to select text, say) stops following so nothing moves under the pointer.
  function onPointerDown() {
    markUser()
    if (following) onFollowingChange(false)
  }
  function onKeyDown(e: React.KeyboardEvent) {
    markUser()
    if (selectedId == null) return
    if (e.key === 'Escape') {
      setSelectedId(null)
      return
    }
    if (e.key !== 'ArrowUp' && e.key !== 'ArrowDown') return
    e.preventDefault()
    const step = e.key === 'ArrowUp' ? -1 : 1
    let i = rows.findIndex(r => r.id === selectedId)
    if (i < 0) return
    do i += step
    while (i >= 0 && i < rows.length && rows[i].kind !== 'line')
    if (i < 0 || i >= rows.length) return
    if (following) onFollowingChange(false)
    setSelectedId(rows[i].id)
    virtualizer.scrollToIndex(i, { align: 'auto' })
  }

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
  // Line number gutter fits the widest number in view (e.g. -4999 or 12345).
  let numW = 0
  if (prefs.lineNumbers) {
    numW = 2
    for (const r of [rows[0], rows[rows.length - 1]]) if (r?.kind === 'line' && r.n != null) numW = Math.max(numW, String(r.n).length)
  }
  const GAP = 2
  const prefixCh = (numW ? numW + GAP : 0) + (prefs.timestamps ? timeW + GAP : 0) + (prefs.levels ? levelW + GAP : 0) + (showSource ? sourceW + GAP : 0)
  const cols: Cols = { numW, timeW: prefs.timestamps ? timeW : 0, levelW: prefs.levels ? levelW : 0, sourceW: showSource ? sourceW : 0 }

  function resizeBy(col: LogColumn, px: number) {
    const ch = (chRef.current?.offsetWidth ?? 70) / 10 || 7
    const lim = LOG_COLUMN_DEFAULTS[col]
    const d = draftRef.current
    const cur = d[col] ?? columnWidth(prefs, col)
    setDraft({ ...d, [col]: Math.min(lim.max, Math.max(lim.min, cur + px / ch)) })
  }
  function commit(col: LogColumn) {
    const w = draftRef.current[col]
    const rest = { ...draftRef.current }
    delete rest[col]
    setDraft(rest)
    if (w != null) onPrefsChange?.({ columns: { ...prefs.columns, [col]: Math.round(w * 2) / 2 } })
  }
  function reset(col: LogColumn) {
    const rest = { ...prefs.columns }
    delete rest[col]
    onPrefsChange?.({ columns: rest })
  }
  const resizable = !!onPrefsChange

  return (
    <div className="relative flex min-h-0 flex-1 flex-col">
      <div className={cn('log-surface shrink-0 overflow-hidden border-b border-line font-mono', size.className)}>
        <span ref={chRef} aria-hidden className="invisible absolute">0000000000</span>
        <div ref={headerRef} className="flex h-7 items-center gap-3 border-l-2 border-l-transparent px-3" role="presentation">
          {cols.numW > 0 && <HeaderCell width={cols.numW} align="right">#</HeaderCell>}
          {cols.timeW > 0 && (
            <HeaderCell width={cols.timeW} handle={resizable && <ColumnHandle label="Resize time column" onResize={px => resizeBy('time', px)} onEnd={() => commit('time')} onReset={() => reset('time')} />}>
              {onPrefsChange ? <TimeHeaderMenu prefs={prefs} onChange={onPrefsChange} /> : 'Time'}
            </HeaderCell>
          )}
          {cols.levelW > 0 && (
            <HeaderCell width={cols.levelW} handle={resizable && <ColumnHandle label="Resize level column" onResize={px => resizeBy('level', px)} onEnd={() => commit('level')} onReset={() => reset('level')} />}>
              Level
            </HeaderCell>
          )}
          {cols.sourceW > 0 && (
            <HeaderCell width={cols.sourceW} handle={resizable && <ColumnHandle label={`Resize ${multiSource ? 'source' : 'instance'} column`} onResize={px => resizeBy('source', px)} onEnd={() => commit('source')} onReset={() => reset('source')} />}>
              {multiSource ? 'Source' : 'Instance'}
            </HeaderCell>
          )}
          <span className="min-w-0 flex-1"><HeaderLabel>Message</HeaderLabel></span>
        </div>
      </div>
      <div
        ref={scrollRef}
        onScroll={onScroll}
        onWheel={markUser}
        onTouchMove={markUser}
        onPointerDown={onPointerDown}
        onPointerMove={e => { if (e.buttons) markUser() }}
        onKeyDown={onKeyDown}
        tabIndex={0}
        role="log"
        aria-live="off"
        aria-label="Log lines"
        className={cn('log-surface log-scroll min-h-0 flex-1 outline-none', prefs.wrap ? 'overflow-y-auto overflow-x-hidden' : 'overflow-auto')}
      >
        <div
          style={{
            height: totalSize,
            position: 'relative',
            minWidth: prefs.wrap ? undefined : `calc(${prefixCh + widest.current}ch + 3rem)`,
          }}
          className={cn('font-mono', size.className)}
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
                  ? <MarkerLine row={r} rowH={ROW_H} name={multiSource ? sourceName(r.src) : undefined} />
                  : <Line row={r} prefs={prefs} cols={cols} rowH={ROW_H} alt={prefs.zebra && it.index % 2 === 1} selected={r.id === selectedId} onSelect={setSelectedId} multiSource={multiSource} sourceName={sourceName} filterRe={filterRe} termRe={termRe} />}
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

      {!following && rows.length > 0 && (
        <div className="pointer-events-none absolute inset-x-0 bottom-3 flex justify-center">
          <button
            type="button"
            onClick={jumpToBottom}
            className="pointer-events-auto flex cursor-pointer items-center gap-1.5 rounded-full border border-accent-line bg-surface-raised px-3 py-1.5 text-xs font-medium text-fg shadow-md transition-colors hover:bg-hover animate-scale-in"
          >
            <ArrowDown className="size-3.5 text-accent" />
            {newCount > 0 ? <><span className="tabular-nums">{newCount.toLocaleString()}</span> new {newCount === 1 ? 'line' : 'lines'}</> : 'Jump to latest'}
          </button>
        </div>
      )}
    </div>
  )
}

interface Cols {
  /** Widths in ch; 0 = hidden. */
  numW: number
  timeW: number
  levelW: number
  sourceW: number
}

function HeaderCell({ width, align, handle, children }: { width: number; align?: 'right' | 'center'; handle?: React.ReactNode; children: React.ReactNode }) {
  return (
    <span className="relative flex h-full shrink-0 items-center" style={{ width: `${width}ch` }}>
      <span className={cn('min-w-0 flex-1 truncate', align === 'right' && 'text-right', align === 'center' && 'text-center')}>
        <HeaderLabel>{children}</HeaderLabel>
      </span>
      {handle}
    </span>
  )
}

/** Column titles use the UI font; the cell around them is sized in log-font ch so it lines up with the rows. */
/** The Time column title doubles as a menu to change the time zone and format, right where you read the times. */
function TimeHeaderMenu({ prefs, onChange }: { prefs: TailPrefs; onChange: (p: Partial<TailPrefs>) => void }) {
  const zone = zoneShortName(prefs.timeZone)
  return (
    <Popover
      label="Time zone and format"
      width={280}
      align="start"
      // The negative margin sits on Popover's wrapper, not the button: on the button it made the
      // fit-content wrapper 8px narrower than the button, and max-w-full then cut "Time" to "T…".
      className="-mx-1 max-w-full"
      trigger={({ open, toggle }) => (
        <button
          type="button"
          onClick={toggle}
          aria-expanded={open}
          title="Change time zone and format"
          className={cn(
            'inline-flex max-w-full cursor-pointer items-center gap-1 rounded-control px-1 hover:bg-hover hover:text-fg',
            'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--focus-ring)]',
            open && 'bg-hover text-fg',
          )}
        >
          <span className="truncate">Time{zone && <span className="text-fg-faint"> · {zone}</span>}</span>
          <ChevronDown className="size-3 shrink-0" />
        </button>
      )}
    >
      {() => (
        <div className="space-y-2 p-3">
          <div className="text-xs font-medium text-fg-secondary">Show times in</div>
          <TimeSettings prefs={prefs} onChange={onChange} />
        </div>
      )}
    </Popover>
  )
}

function HeaderLabel({ children }: { children: React.ReactNode }) {
  return <span className="font-sans text-2xs font-medium text-fg-muted">{children}</span>
}

function ColumnHandle({ label, onResize, onEnd, onReset }: { label: string; onResize: (px: number) => void; onEnd: () => void; onReset: () => void }) {
  return (
    <ResizeHandle
      label={`${label} (double-click to reset)`}
      onResize={onResize}
      onResizeEnd={onEnd}
      onReset={onReset}
      step={8}
      className="absolute inset-y-0 -right-3 mx-0 w-3"
    />
  )
}

function Line({ row, prefs, cols, rowH, alt, selected, onSelect, multiSource, sourceName, filterRe, termRe }: {
  row: LineRow; prefs: TailPrefs; cols: Cols; rowH: number; alt?: boolean; selected: boolean; onSelect: (id: number) => void; multiSource: boolean; sourceName: (id: string) => string; filterRe?: RegExp; termRe?: RegExp
}) {
  const level = rowLevel(row)
  const tone = levelTone(level)
  const tag = multiSource ? (prefs.instances && row.i ? `${sourceName(row.src)}/${row.i}` : sourceName(row.src)) : prefs.instances ? row.i : undefined
  const colorKey = row.i ? `${row.src}/${row.i}` : row.src
  return (
    <div
      className={cn(
        'log-row flex items-start gap-3 border-l-2 px-3 hover:bg-hover',
        alt && 'log-row-alt',
        row.s === 'stderr' ? 'border-l-danger-line' : 'border-l-transparent',
      )}
      onClick={() => onSelect(row.id)}
      style={{ lineHeight: `${rowH}px`, height: prefs.wrap ? undefined : rowH, minHeight: rowH }}
    >
      {cols.numW > 0 && (
        <span className="shrink-0 select-none text-right text-fg-muted tabular-nums" style={{ width: `${cols.numW}ch` }}>{row.n ?? ''}</span>
      )}
      {cols.timeW > 0 && (
        <span className="shrink-0 select-none overflow-hidden whitespace-nowrap text-fg-muted" style={{ width: `${cols.timeW}ch` }} title={row.t}>{row.t ? formatLogTime(row.t, prefs.timeFormat, prefs.timeZone) : ''}</span>
      )}
      {cols.levelW > 0 && (
        <span className="flex shrink-0 select-none overflow-hidden" style={{ width: `${cols.levelW}ch`, height: rowH }}>
          <span
            className={cn('flex h-4 w-[4ch] shrink-0 items-center justify-center rounded-sm text-2xs font-semibold', level === 'info' ? 'text-fg-faint' : cn(toneSoft[tone], toneText[tone]))}
            style={{ marginTop: (rowH - 16) / 2 }}
          >
            {LEVEL_LABEL[level] ?? 'INF'}
          </span>
        </span>
      )}
      {cols.sourceW > 0 && (
        <span className={cn('shrink-0 select-none truncate', tag ? SOURCE_TEXT[sourceColorIndex(colorKey)] : '')} style={{ width: `${cols.sourceW}ch` }} title={tag}>
          {tag}
        </span>
      )}
      {/* -mx-1 px-1 gives the selection outline room around the text without shifting the column. */}
      <span className={cn('-mx-1 min-w-0 flex-1 px-1 text-fg', level === 'debug' && 'text-fg-muted', prefs.wrap ? 'whitespace-pre-wrap break-all' : 'whitespace-pre', selected && 'outline -outline-offset-1 outline-accent-solid')}>
        {highlight(row.m, filterRe, termRe).map((s, i) =>
          s.mark ? (
            <mark key={i} className={cn('rounded-sm', s.mark === 'filter' ? 'bg-mark text-mark-fg' : 'bg-info-soft text-fg ring-1 ring-info-line')}>{s.text}</mark>
          ) : (
            <span key={i}>{s.text}</span>
          ),
        )}
      </span>
    </div>
  )
}

function MarkerLine({ row, rowH, name }: { row: MarkerRow; rowH: number; name?: string }) {
  return (
    <div className={cn('flex items-center gap-2 px-3 font-sans text-xs', toneText[row.tone === 'info' ? 'info' : row.tone])} style={{ height: rowH }}>
      <span className="h-px flex-1 bg-line" aria-hidden />
      <span className={cn('truncate rounded-full px-2', toneSoft[row.tone])}>
        {name && <span className="font-medium">{name}: </span>}
        {row.text}
      </span>
      <span className="h-px flex-1 bg-line" aria-hidden />
    </div>
  )
}
