import { useCallback, useEffect, useImperativeHandle, useLayoutEffect, useRef, useState } from 'react'
import { useVirtualizer } from '@tanstack/react-virtual'
import { ArrowDown, ChevronDown, Columns3, Filter } from 'lucide-react'
import Popover from '../ui/Popover'
import { TimeSettings } from './ViewOptions'
import { SpinnerIcon } from '../ui/Spinner'
import Button from '../ui/Button'
import IconButton from '../ui/IconButton'
import CopyButton from '../ui/CopyButton'
import ResizeHandle from '../ui/ResizeHandle'
import { formatLogTime, zoneShortName } from '../../lib/format'
import { highlight, rowLevel } from '../../lib/logFilter'
import { FIELD_WIDTH, otherFields, parseJsonRow, prettyJson } from '../../lib/jsonLog'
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
  /** JSON field columns (union over the pane's sources), widths in ch. */
  fieldCols?: FieldCol[]
  /** Sources whose JSON lines are shown as columns, with their chosen fields. Others show raw lines. */
  fieldsBySource?: Record<string, string[]>
  /** Every source detected as JSON (column view on or off), for "Show as column" in the line details. */
  jsonSourceIds?: string[]
  onToggleField?: (src: string, key: string) => void
  /** "Filter by this value" from the line details. */
  onFilterValue?: (text: string) => void
  /** Pinned to the newest line. Off: the view holds still and new lines land below it. */
  following: boolean
  onFollowingChange: (following: boolean) => void
  waiting: boolean
  onClearFilter?: () => void
  handleRef?: React.Ref<LogViewHandle>
}

export interface FieldCol {
  key: string
  width: number
}

const USER_SCROLL_WINDOW_MS = 600
const LEVEL_LABEL: Record<string, string> = { error: 'ERR', warn: 'WRN', info: 'INF', debug: 'DBG' }

/**
 * Virtualized, follow-the-tail log list. Scrolling up or clicking into the lines stops following; new lines keep
 * landing below with an "N new lines" pill. Scrolling back to the bottom follows again.
 */
export default function LogView({
  rows, totalRows, prefs, onPrefsChange, multiSource, sourceName, filterRe, termRe, following, onFollowingChange, waiting, onClearFilter, handleRef,
  fieldCols = NO_FIELDS, fieldsBySource, jsonSourceIds, onToggleField, onFilterValue,
}: Props) {
  const scrollRef = useRef<HTMLDivElement>(null)
  const userScrollAt = useRef(0)
  const lastSeenId = useRef(0)
  const widest = useRef(0)
  /** First row in view, kept so a layout change doesn't lose your place. */
  const topIndex = useRef(0)
  const headerRef = useRef<HTMLDivElement>(null)
  const chRef = useRef<HTMLSpanElement>(null)
  // Column widths while dragging; committed to prefs on release. Keys: time, level, source, or "f:<field>".
  const [draft, setDraftState] = useState<Record<string, number>>({})
  /** The clicked line, outlined (kubetail style). Arrow keys move it, Esc clears it. */
  const [selectedId, setSelectedId] = useState<number | null>(null)
  const draftRef = useRef(draft)
  const setDraft = (d: Record<string, number>) => { draftRef.current = d; setDraftState(d) }
  /** JSON line opened to show all its fields. */
  const [expandedId, setExpandedId] = useState<number | null>(null)
  const toggleExpanded = useCallback((id: number) => setExpandedId(e => (e === id ? null : id)), [])
  const fields = fieldCols.map(f => ({ key: f.key, width: draft[`f:${f.key}`] ?? f.width }))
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
    ? [prefs.textSize, prefs.lineNumbers, prefs.timestamps && columnWidth(prefs, 'time'), prefs.levels && columnWidth(prefs, 'level'), showSource && columnWidth(prefs, 'source'), prefs.jsonOther, ...fieldCols.map(f => `${f.key}:${f.width}`)].join('|')
    : `${prefs.textSize}`
  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => ROW_H,
    overscan: 20,
    // The open line gets its own key too, so it's measured when opened and its old height dropped when closed.
    getItemKey: i => `${rows[i]?.id ?? i}:${layoutKey}${rows[i]?.id === expandedId ? ':open' : ''}`,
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
      if (expandedId != null) setExpandedId(null)
      else setSelectedId(null)
      return
    }
    if (e.key === 'Enter') {
      const r = rows.find(x => x.id === selectedId)
      if (r?.kind === 'line' && parseJsonRow(r)) {
        e.preventDefault()
        toggleExpanded(r.id)
      }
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
      if (r?.kind !== 'line') continue
      const len = shownLength(r, fieldsBySource?.[r.src], fieldCols, prefs.jsonOther)
      if (len > widest.current) widest.current = Math.min(len, 4000)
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
  const fieldsCh = fields.reduce((n, f) => n + f.width + GAP, 0)
  const cols: Cols = { numW, timeW: prefs.timestamps ? timeW : 0, levelW: prefs.levels ? levelW : 0, sourceW: showSource ? sourceW : 0, fields, prefixCh }

  function resizeBy(col: string, px: number) {
    const ch = (chRef.current?.offsetWidth ?? 70) / 10 || 7
    const field = col.startsWith('f:') ? col.slice(2) : undefined
    const lim = field ? { min: FIELD_WIDTH.min, max: FIELD_WIDTH.max } : LOG_COLUMN_DEFAULTS[col as LogColumn]
    const d = draftRef.current
    const cur = d[col] ?? (field ? fieldCols.find(f => f.key === field)?.width ?? FIELD_WIDTH.min : columnWidth(prefs, col as LogColumn))
    setDraft({ ...d, [col]: Math.min(lim.max, Math.max(lim.min, cur + px / ch)) })
  }
  function commit(col: string) {
    const w = draftRef.current[col]
    const rest = { ...draftRef.current }
    delete rest[col]
    setDraft(rest)
    if (w == null) return
    const rounded = Math.round(w * 2) / 2
    if (col.startsWith('f:')) onPrefsChange?.({ fieldWidths: { ...prefs.fieldWidths, [col.slice(2)]: rounded } })
    else onPrefsChange?.({ columns: { ...prefs.columns, [col]: rounded } })
  }
  function reset(col: string) {
    if (col.startsWith('f:')) {
      const rest = { ...prefs.fieldWidths }
      delete rest[col.slice(2)]
      onPrefsChange?.({ fieldWidths: rest })
      return
    }
    const rest = { ...prefs.columns }
    delete rest[col as LogColumn]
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
          {fields.map(f => (
            <HeaderCell key={f.key} width={f.width} title={f.key} handle={resizable && <ColumnHandle label={`Resize ${f.key} column`} onResize={px => resizeBy(`f:${f.key}`, px)} onEnd={() => commit(`f:${f.key}`)} onReset={() => reset(`f:${f.key}`)} />}>
              <span className="font-mono">{f.key}</span>
            </HeaderCell>
          ))}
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
            minWidth: prefs.wrap ? undefined : `calc(${prefixCh + fieldsCh + widest.current}ch + 3rem)`,
          }}
          className={cn('font-mono', size.className)}
        >
          {items.map(it => {
            const r = rows[it.index]
            if (!r) return null
            const open = r.id === expandedId
            const free = prefs.wrap || open
            return (
              <div
                key={it.key}
                data-index={it.index}
                ref={free ? virtualizer.measureElement : undefined}
                style={{ position: 'absolute', top: 0, left: 0, right: 0, transform: `translateY(${it.start}px)`, height: free ? undefined : ROW_H }}
              >
                {r.kind === 'marker'
                  ? <MarkerLine row={r} rowH={ROW_H} name={multiSource ? sourceName(r.src) : undefined} />
                  : (
                    <Line
                      row={r} prefs={prefs} cols={cols} rowH={ROW_H} alt={prefs.zebra && it.index % 2 === 1}
                      selected={r.id === selectedId} onSelect={setSelectedId} open={open} onToggleOpen={toggleExpanded}
                      multiSource={multiSource} sourceName={sourceName} filterRe={filterRe} termRe={termRe}
                      fieldsBySource={fieldsBySource} jsonSourceIds={jsonSourceIds} onToggleField={onToggleField} onFilterValue={onFilterValue}
                    />
                  )}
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
  /** JSON field columns with their current widths. */
  fields: FieldCol[]
  /** Width of #, time, level and source together (ch), where the field columns start. */
  prefixCh: number
}

const NO_FIELDS: FieldCol[] = []

function HeaderCell({ width, align, handle, title, children }: { width: number; align?: 'right' | 'center'; handle?: React.ReactNode; title?: string; children: React.ReactNode }) {
  return (
    <span className="relative flex h-full shrink-0 items-center" style={{ width: `${width}ch` }} title={title}>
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

interface LineProps {
  row: LineRow; prefs: TailPrefs; cols: Cols; rowH: number; alt?: boolean
  selected: boolean; onSelect: (id: number) => void
  open: boolean; onToggleOpen: (id: number) => void
  multiSource: boolean; sourceName: (id: string) => string; filterRe?: RegExp; termRe?: RegExp
  fieldsBySource?: Record<string, string[]>; jsonSourceIds?: string[]
  onToggleField?: (src: string, key: string) => void; onFilterValue?: (text: string) => void
}

function Line({ row, prefs, cols, rowH, alt, selected, onSelect, open, onToggleOpen, multiSource, sourceName, filterRe, termRe, fieldsBySource, jsonSourceIds, onToggleField, onFilterValue }: LineProps) {
  const level = rowLevel(row)
  const tone = levelTone(level)
  const tag = multiSource ? (prefs.instances && row.i ? `${sourceName(row.src)}/${row.i}` : sourceName(row.src)) : prefs.instances ? row.i : undefined
  const colorKey = row.i ? `${row.src}/${row.i}` : row.src
  const json = parseJsonRow(row)
  // Column view: this source's JSON lines fill the field cells; anything else (plain lines, raw JSON) spans them.
  const chosen = json ? fieldsBySource?.[row.src] : undefined
  const asColumns = !!chosen && cols.fields.length > 0
  const asMessage = !!chosen
  const mark = (text: string) => <Marked text={text} filterRe={filterRe} termRe={termRe} />

  let message: React.ReactNode
  if (json && asMessage) {
    const shown = cols.fields.map(f => f.key)
    const rest = prefs.jsonOther || !json.message ? otherFields(json, shown) : ''
    message = (
      <>
        {json.message != null && mark(json.message)}
        {rest && <span className="text-fg-muted">{json.message != null && '  '}{mark(rest)}</span>}
      </>
    )
  } else {
    message = mark(row.m)
  }

  return (
    <div
      className={cn('log-row border-l-2 hover:bg-hover', alt && 'log-row-alt', row.s === 'stderr' ? 'border-l-danger-line' : 'border-l-transparent')}
      style={{ height: prefs.wrap || open ? undefined : rowH, minHeight: rowH }}
    >
      <div
        className={cn('flex items-start gap-3 px-3', json && 'cursor-pointer')}
        onClick={() => {
          onSelect(row.id)
          // Dragging to select text ends in a click too; don't open the line then.
          if (json && !window.getSelection()?.toString()) onToggleOpen(row.id)
        }}
        style={{ lineHeight: `${rowH}px` }}
        aria-expanded={json ? open : undefined}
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
        {asColumns && cols.fields.map(f => {
          const v = json!.fields[f.key]
          return (
            <span key={f.key} className="shrink-0 truncate whitespace-pre text-fg-secondary" style={{ width: `${f.width}ch` }} title={v ? `${f.key}: ${v}` : undefined}>
              {v != null ? mark(v) : ''}
            </span>
          )
        })}
        {/* -mx-1 px-1 gives the selection outline room around the text without shifting the column. */}
        <span className={cn('-mx-1 min-w-0 flex-1 px-1 text-fg', level === 'debug' && 'text-fg-muted', prefs.wrap ? 'whitespace-pre-wrap break-all' : 'whitespace-pre', selected && 'outline -outline-offset-1 outline-accent-solid')}>
          {message}
        </span>
      </div>
      {open && json && (
        <JsonDetail
          row={row}
          fields={json.fields}
          indentCh={cols.prefixCh}
          columns={jsonSourceIds?.includes(row.src) ? fieldsBySource?.[row.src] ?? [] : undefined}
          onToggleField={onToggleField ? key => onToggleField(row.src, key) : undefined}
          onFilterValue={onFilterValue}
          onClose={() => onToggleOpen(row.id)}
        />
      )}
    </div>
  )
}

/** Characters in the message cell, for the horizontal scroll width: JSON in column view shows less than the raw line. */
function shownLength(r: LineRow, chosen: string[] | undefined, fieldCols: FieldCol[], other: boolean): number {
  const json = chosen ? parseJsonRow(r) : null
  if (!json) return r.m.length
  const rest = other || !json.message ? otherFields(json, fieldCols.map(f => f.key)).length : 0
  return (json.message?.length ?? 0) + (rest ? rest + 2 : 0)
}

function Marked({ text, filterRe, termRe }: { text: string; filterRe?: RegExp; termRe?: RegExp }) {
  return (
    <>
      {highlight(text, filterRe, termRe).map((s, i) =>
        s.mark ? (
          <mark key={i} className={cn('rounded-sm', s.mark === 'filter' ? 'bg-mark text-mark-fg' : 'bg-term text-term-fg')}>{s.text}</mark>
        ) : (
          <span key={i}>{s.text}</span>
        ),
      )}
    </>
  )
}

/** Every field of an opened JSON line, with "Show as column" and "Filter by value" for each. */
function JsonDetail({ row, fields, indentCh, columns, onToggleField, onFilterValue, onClose }: {
  row: LineRow
  fields: Record<string, string>
  indentCh: number
  /** This source's column fields; undefined when the source isn't a JSON source (no column actions). */
  columns?: string[]
  onToggleField?: (key: string) => void
  onFilterValue?: (text: string) => void
  onClose: () => void
}) {
  const entries = Object.entries(fields)
  return (
    <div className="pb-2 pr-3" style={{ paddingLeft: `calc(${indentCh}ch + 0.75rem)` }} onClick={e => e.stopPropagation()}>
      <div className="overflow-hidden rounded-control border border-line bg-surface shadow-sm">
        <div className="flex items-center gap-2 border-b border-line px-2 py-1 font-sans">
          <span className="text-2xs font-medium text-fg-muted tabular-nums">{entries.length} {entries.length === 1 ? 'field' : 'fields'}</span>
          <span className="ml-auto flex items-center gap-0.5">
            <CopyButton value={prettyJson(row)} label="Copy JSON" size="xs" />
            <Button size="sm" variant="ghost" onClick={onClose}>Close</Button>
          </span>
        </div>
        <table className="w-full border-collapse">
          <tbody>
            {entries.map(([k, v]) => {
              const isCol = columns?.includes(k)
              return (
                <tr key={k} className="group border-b border-line last:border-b-0 hover:bg-hover">
                  <td className="w-px whitespace-nowrap py-0.5 pl-2 pr-4 align-top text-fg-muted">{k}</td>
                  <td className="whitespace-pre-wrap break-all py-0.5 align-top text-fg">{v}</td>
                  <td className="w-px whitespace-nowrap py-0.5 pl-2 pr-1 align-top">
                    <span className="flex items-center gap-0.5">
                      {columns && onToggleField && (
                        <IconButton size="xs" label={isCol ? `Remove the ${k} column` : `Show ${k} as a column`} active={isCol} aria-pressed={isCol} onClick={() => onToggleField(k)}>
                          <Columns3 className="size-3" />
                        </IconButton>
                      )}
                      {onFilterValue && v !== '' && (
                        <IconButton size="xs" label="Filter by this value" onClick={() => onFilterValue(v)}>
                          <Filter className="size-3" />
                        </IconButton>
                      )}
                    </span>
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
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
