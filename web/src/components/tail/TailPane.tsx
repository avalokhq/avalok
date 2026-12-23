import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  ArrowDownToLine, Braces, Copy, Download, Eraser, Filter, Highlighter, Maximize2, Minimize2, MoreHorizontal, Pause, Play, Plus, Regex,
  SplitSquareHorizontal, X,
} from 'lucide-react'
import IconButton from '../ui/IconButton'
import Button from '../ui/Button'
import Dropdown from '../ui/Dropdown'
import Popover from '../ui/Popover'
import ChipInput from '../ui/ChipInput'
import FilterChip from '../ui/FilterChip'
import SourceDot from '../ui/SourceDot'
import Tooltip from '../ui/Tooltip'
import Kbd from '../ui/Kbd'
import { InputGroup } from '../ui/Input'
import { useToast } from '../ui/feedbackContext'
import LogView, { type LogViewHandle } from './LogView'
import DownloadDialog from './DownloadDialog'
import { useCapabilities } from '../../lib/session'
import { LogViewOptions } from './ViewOptions'
import JsonColumnsButton, { type JsonSourceView } from './JsonColumns'
import { autoFieldWidth, autoFields, isJsonSource, jsonStats } from '../../lib/jsonLog'
import { useStream, type SourceStreamState } from '../../lib/useStream'
import { buildHighlighter, buildMatcher, filterRows, rowsToText, type LineFilter } from '../../lib/logFilter'
import { lineCount } from '../../lib/logExport'
import { LOG_LEVELS, type LogLevel } from '../../lib/parseLevel'
import type { StreamMode } from '../../lib/types'
import type { TailPrefs } from '../../lib/tailParams'
import { knownSourceName, rememberSourceName } from '../../lib/sourceNames'
import { levelTone, statusTone, toneText } from '../../lib/statusTone'
import { cn } from '../../lib/cn'

interface Props {
  sourceIds: string[]
  mode: StreamMode
  history: number
  path?: string
  prefs: TailPrefs
  onPrefsChange: (p: Partial<TailPrefs>) => void
  active: boolean
  onActivate: () => void
  canSplit: boolean
  onSplit: () => void
  onAddSource: () => void
  onRemoveSource: (id: string) => void
  onClose?: () => void
  /** Shown alone, filling the page. */
  maximized?: boolean
  /** Omitted when there is only one pane. */
  onToggleMaximize?: () => void
  /** Called once the stream knows every source's name. */
  onNamesKnown?: (names: Record<string, string>) => void
}

const LEVEL_SHORT: Record<LogLevel, string> = { error: 'Errors', warn: 'Warnings', info: 'Info', debug: 'Debug' }
const STATE_TEXT: Record<SourceStreamState['state'], string> = {
  pending: 'Starting',
  connecting: 'Connecting',
  live: 'Live',
  reconnecting: 'Reconnecting',
  error: 'Error',
  closed: 'Closed',
}

/** One live tail pane: its own stream, filter, highlights, pause and export. */
export default function TailPane(p: Props) {
  const { sourceIds, prefs, active } = p
  const toast = useToast()
  // Pause = stop following: the view holds still and new lines keep landing below it (kubetail style).
  const [following, setFollowing] = useState(true)
  const paused = !following
  const [filter, setFilter] = useState<LineFilter>({ text: '', regex: false, invert: false })
  const [hidden, setHidden] = useState<Set<LogLevel>>(new Set())
  const [terms, setTerms] = useState<string[]>([])
  const filterInput = useRef<HTMLInputElement>(null)
  const view = useRef<LogViewHandle>(null)
  const togglePause = useCallback(() => { if (following) setFollowing(false); else view.current?.jumpToBottom() }, [following])

  const stream = useStream(sourceIds, { mode: p.mode, history: p.history, path: p.path })
  const matcher = useMemo(() => buildMatcher(filter), [filter])
  const termRe = useMemo(() => buildHighlighter(terms), [terms])
  const visible = useMemo(() => filterRows(stream.rows, matcher, hidden), [stream.rows, matcher, hidden])
  const matchCount = useMemo(() => lineCount(visible), [visible])
  const totalCount = useMemo(() => lineCount(stream.rows), [stream.rows])

  const name = (id: string) => stream.sources[id]?.name ?? knownSourceName(id) ?? id.slice(0, 8)

  // JSON sources: detect them, then work out each one's columns. Automatic picks and widths are frozen once there
  // are enough lines, so columns don't jump around while lines stream in.
  const stats = useMemo(() => jsonStats(stream.rows), [stream.rows])
  const autoPicked = useRef<Record<string, string[]>>({})
  const autoWidths = useRef<Record<string, number>>({})
  const jsonSources: JsonSourceView[] = []
  for (const id of sourceIds) {
    const st = stats[id]
    if (!isJsonSource(st)) continue
    if (!autoPicked.current[id] && (st.json >= 50 || stream.sources[id]?.historyDone)) autoPicked.current[id] = autoFields(st)
    const saved = prefs.json[id]
    jsonSources.push({
      id, name: name(id), stats: st,
      on: saved?.on ?? true,
      fields: saved?.fields ?? autoPicked.current[id] ?? [],
      auto: saved?.fields == null,
    })
  }
  const fieldsBySource: Record<string, string[]> = {}
  for (const s of jsonSources) if (s.on) fieldsBySource[s.id] = s.fields
  const fieldKeys = [...new Set(jsonSources.filter(s => s.on).flatMap(s => s.fields))]
  const fieldCols = fieldKeys.map(key => {
    const w = prefs.fieldWidths[key] ?? (autoWidths.current[key] ??= autoFieldWidth(key, stats))
    return { key, width: w }
  })
  const setJson = (src: string, patch: Partial<{ on: boolean; fields: string[] | undefined }>) => {
    const cur = jsonSources.find(s => s.id === src)
    const next = { on: cur?.on ?? true, fields: cur?.auto ? undefined : cur?.fields, ...patch }
    p.onPrefsChange({ json: { ...prefs.json, [src]: next } })
  }
  const toggleField = (src: string, key: string) => {
    const cur = jsonSources.find(s => s.id === src)
    if (!cur) return
    setJson(src, { on: true, fields: cur.fields.includes(key) ? cur.fields.filter(k => k !== key) : [...cur.fields, key] })
  }

  const allNamed = sourceIds.every(id => !!stream.sources[id]?.name)
  const onNamesKnown = useRef(p.onNamesKnown)
  useEffect(() => { onNamesKnown.current = p.onNamesKnown })
  useEffect(() => {
    if (!allNamed) return
    const names: Record<string, string> = {}
    for (const id of sourceIds) {
      names[id] = stream.sources[id]!.name!
      rememberSourceName(id, names[id])
    }
    onNamesKnown.current?.(names)
    // eslint-disable-next-line react-hooks/exhaustive-deps -- once per set of sources
  }, [allNamed, sourceIds.join(',')])
  const multi = sourceIds.length > 1

  // Shortcuts for the focused pane.
  useEffect(() => {
    if (!active) return
    function onKey(e: KeyboardEvent) {
      const t = e.target as HTMLElement | null
      const typing = !!t && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName))
      if (document.querySelector('[role="dialog"][aria-modal="true"]')) return
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'f') {
        e.preventDefault()
        filterInput.current?.focus()
        filterInput.current?.select()
        return
      }
      if (typing || e.ctrlKey || e.metaKey || e.altKey) return
      if (e.key === '/') {
        e.preventDefault()
        filterInput.current?.focus()
      } else if (e.key === ' ') {
        if (t?.tagName === 'BUTTON') return
        e.preventDefault()
        togglePause()
      } else if (e.key === 'End') {
        e.preventDefault()
        view.current?.jumpToBottom()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [active, togglePause])

  async function copyVisible() {
    const text = rowsToText(visible, name)
    try {
      await navigator.clipboard.writeText(text)
      toast.success(`Copied ${visible.length.toLocaleString()} lines`)
    } catch {
      toast.error("Couldn't copy", 'Your browser blocked clipboard access.')
    }
  }

  // Guests tail, read and search, without downloads.
  const canDownload = useCapabilities().canDownload
  const [downloading, setDownloading] = useState(false)

  const filtering = !!filter.text || hidden.size > 0
  const toggleLevel = (l: LogLevel) => setHidden(h => {
    const n = new Set(h)
    if (n.has(l)) n.delete(l)
    else n.add(l)
    return n
  })

  return (
    <section
      onMouseDownCapture={p.onActivate}
      onFocusCapture={p.onActivate}
      aria-label={`Tail of ${sourceIds.map(name).join(', ')}`}
      className={cn(
        'flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden rounded-card border bg-surface shadow-sm',
        active ? 'border-line-strong' : 'border-line',
      )}
    >
      {/* Sources in this pane */}
      <div className="flex flex-wrap items-center gap-1.5 border-b border-line px-2 py-1.5">
        {sourceIds.map(id => {
          const st = stream.sources[id]
          return (
            <span key={id} className="inline-flex h-7 max-w-64 items-center gap-1.5 rounded-control border border-line bg-surface-sunken pl-2 pr-0.5 text-xs">
              <SourceDot name={id} />
              <span className="truncate font-medium text-fg" title={name(id)}>{name(id)}</span>
              {(() => {
                const js = jsonSources.find(s => s.id === id)
                return js && (
                  <IconButton
                    size="xs"
                    label={js.on ? 'JSON shown as columns. Click to show raw JSON' : 'Raw JSON. Click to show as columns'}
                    active={js.on}
                    aria-pressed={js.on}
                    onClick={() => setJson(id, { on: !js.on })}
                  >
                    <Braces className="size-3" />
                  </IconButton>
                )
              })()}
              <Tooltip content={st?.message ?? STATE_TEXT[st?.state ?? 'pending']}>
                <span className={cn('flex items-center gap-1 text-2xs', toneText[statusTone(st?.state)])}>
                  <StateDot state={st?.state ?? 'pending'} />
                  {STATE_TEXT[st?.state ?? 'pending']}
                </span>
              </Tooltip>
              {sourceIds.length > 1 ? (
                <IconButton label={`Remove ${name(id)} from this pane`} size="xs" onClick={() => p.onRemoveSource(id)}>
                  <X className="size-3" />
                </IconButton>
              ) : <span className="w-1" />}
            </span>
          )
        })}
        <Button size="sm" variant="ghost" leftIcon={<Plus />} onClick={p.onAddSource}>Add source</Button>
        <div className="ml-auto flex items-center gap-0.5">
          {p.onToggleMaximize && (
            <IconButton label={p.maximized ? 'Show all panes' : 'Maximize this pane'} active={p.maximized} onClick={p.onToggleMaximize}>
              {p.maximized ? <Minimize2 className="size-4" /> : <Maximize2 className="size-4" />}
            </IconButton>
          )}
          {p.canSplit && (
            <IconButton label="Split: open another pane" onClick={p.onSplit}>
              <SplitSquareHorizontal className="size-4" />
            </IconButton>
          )}
          {p.onClose && (
            <IconButton label="Close pane" onClick={p.onClose}>
              <X className="size-4" />
            </IconButton>
          )}
        </div>
      </div>

      {/* Toolbar */}
      <div className="flex flex-wrap items-center gap-1.5 border-b border-line px-2 py-1.5">
        <Tooltip content={paused ? 'Resume (Space)' : 'Pause (Space)'}>
          <Button
            size="sm"
            variant={paused ? 'primary' : 'secondary'}
            leftIcon={paused ? <Play /> : <Pause />}
            onClick={togglePause}
            aria-keyshortcuts="Space"
          >
            {paused ? 'Resume' : 'Pause'}
          </Button>
        </Tooltip>

        <div className="flex items-center gap-1" role="group" aria-label="Levels">
          {LOG_LEVELS.map(l => (
            <FilterChip key={l} label={LEVEL_SHORT[l]} tone={levelTone(l)} active={!hidden.has(l)} onToggle={() => toggleLevel(l)} />
          ))}
        </div>

        <div className="ml-auto flex items-center gap-0.5">
          <IconButton label="Jump to latest (End)" onClick={() => view.current?.jumpToBottom()}>
            <ArrowDownToLine className="size-4" />
          </IconButton>
          {canDownload && (
            <IconButton label="Download logs" onClick={() => setDownloading(true)} disabled={stream.rows.length === 0}>
              <Download className="size-4" />
            </IconButton>
          )}
          <LogViewOptions prefs={prefs} onChange={p.onPrefsChange} multiSource={multi} />
          <Dropdown
            width={230}
            trigger={<IconButton label="More"><MoreHorizontal className="size-4" /></IconButton>}
            items={[
              { label: 'Copy visible lines', icon: <Copy />, onClick: () => void copyVisible(), disabled: visible.length === 0 },
              ...(canDownload ? [{ label: 'Download…', icon: <Download />, onClick: () => setDownloading(true), disabled: stream.rows.length === 0 }] : []),
              { label: 'Clear', icon: <Eraser />, onClick: stream.clear },
            ]}
          />
        </div>
      </div>

      {/* Filter: its own full-width row, since it is how people find things in a busy stream. */}
      <div className="border-b border-line bg-surface px-2 py-2">
        <div className="flex items-center gap-2">
          <InputGroup
            ref={filterInput}
            value={filter.text}
            onChange={e => setFilter(f => ({ ...f, text: e.target.value }))}
            onKeyDown={e => { if (e.key === 'Escape') { setFilter(f => ({ ...f, text: '' })); (e.target as HTMLInputElement).blur() } }}
            placeholder={filter.regex ? 'Filter with a regular expression, e.g. status=5\\d\\d' : 'Filter lines, e.g. timeout, trace_id or a pod name'}
            aria-label="Filter lines"
            aria-keyshortcuts="/ Control+F"
            invalid={!!matcher.error}
            wrapperClassName="min-w-0 flex-1"
            className="h-9 font-mono text-sm"
            leading={<Filter className="size-4" />}
            trailing={
              <span className="flex items-center gap-1">
                {filter.text && !matcher.error && (
                  <span className="mr-1 whitespace-nowrap font-sans text-xs text-fg-muted tabular-nums" aria-live="polite">
                    {matchCount.toLocaleString()} of {totalCount.toLocaleString()}
                  </span>
                )}
                {!filter.text && <Kbd className="mr-1">/</Kbd>}
                <IconButton size="sm" label="Use regular expression" active={filter.regex} onClick={() => setFilter(f => ({ ...f, regex: !f.regex }))}>
                  <Regex className="size-4" />
                </IconButton>
                <IconButton
                  size="sm"
                  label={filter.invert ? 'Showing lines that do NOT match' : 'Invert: hide matching lines'}
                  active={filter.invert}
                  onClick={() => setFilter(f => ({ ...f, invert: !f.invert }))}
                >
                  <span className="font-mono text-sm font-semibold">!</span>
                </IconButton>
              </span>
            }
          />
          {jsonSources.length > 0 && (
            <JsonColumnsButton
              sources={jsonSources}
              prefs={prefs}
              onPrefsChange={p.onPrefsChange}
              onSetOn={(src, on) => setJson(src, { on })}
              onSetFields={(src, fields) => setJson(src, { on: true, fields })}
            />
          )}
          <Popover
            label="Highlight terms"
            width={300}
            align="end"
            trigger={({ open, toggle }) => (
              <Button
                variant={open || terms.length > 0 ? 'secondary' : 'ghost'}
                leftIcon={<Highlighter />}
                onClick={toggle}
                aria-expanded={open}
                className="h-9"
              >
                Highlight{terms.length > 0 && <span className="tabular-nums text-fg-muted"> {terms.length}</span>}
              </Button>
            )}
          >
            {() => (
              <div className="space-y-2 p-3">
                <div className="text-xs font-medium text-fg-secondary">Highlight terms</div>
                <ChipInput values={terms} onChange={setTerms} placeholder="e.g. timeout, 502" aria-label="Highlight terms" />
                <p className="text-2xs text-fg-muted">Marks these words in every line without hiding anything.</p>
              </div>
            )}
          </Popover>
        </div>
        {matcher.error && <p className="mt-1.5 px-1 text-xs text-danger" role="alert">{matcher.error}</p>}
      </div>

      {stream.connection === 'reconnecting' && (
        <div className="border-b border-warning-line bg-warning-soft px-3 py-1.5 text-xs text-warning" role="status">
          Connection to the server lost. Reconnecting; missed lines will be filled in.
        </div>
      )}

      <LogView
        handleRef={view}
        rows={visible}
        totalRows={stream.rows.length}
        prefs={prefs}
        onPrefsChange={p.onPrefsChange}
        multiSource={multi}
        sourceName={name}
        filterRe={matcher.re}
        termRe={termRe}
        fieldCols={fieldCols}
        fieldsBySource={fieldsBySource}
        jsonSourceIds={jsonSources.map(s => s.id)}
        onToggleField={toggleField}
        // The raw line holds the value JSON-escaped (quotes, backslashes, unicode), so filter on that form.
        onFilterValue={v => setFilter({ text: JSON.stringify(v).slice(1, -1), regex: false, invert: false })}
        following={following}
        onFollowingChange={setFollowing}
        waiting={!stream.historyDone && p.mode === 'tail'}
        onClearFilter={filtering ? () => { setFilter(f => ({ ...f, text: '' })); setHidden(new Set()) } : undefined}
      />

      <div className="flex items-center gap-3 border-t border-line px-3 py-1 text-2xs text-fg-muted">
        <span className="tabular-nums">
          {filtering
            ? `${visible.length.toLocaleString()} of ${stream.rows.length.toLocaleString()} lines`
            : `${stream.rows.length.toLocaleString()} lines`}
        </span>
        {stream.dropped > 0 && (
          <Tooltip content="Only the most recent 50,000 lines are kept in the browser.">
            <span className="tabular-nums">{stream.dropped.toLocaleString()} older lines dropped</span>
          </Tooltip>
        )}
        <span className="ml-auto">{p.mode === 'live' ? 'New lines only' : `Last ${p.history.toLocaleString()} lines, then live`}</span>
      </div>

      {downloading && canDownload && (
        <DownloadDialog
          rows={stream.rows}
          visible={visible}
          filtering={filtering}
          label={sourceIds.length === 1 ? name(sourceIds[0]) : `${sourceIds.length}-sources`}
          sourceName={name}
          onClose={() => setDownloading(false)}
        />
      )}
    </section>
  )
}

function StateDot({ state }: { state: SourceStreamState['state'] }) {
  const cls = state === 'live' ? 'bg-success status-pulse' : state === 'error' || state === 'closed' ? 'bg-danger' : state === 'reconnecting' ? 'bg-warning' : 'bg-fg-faint'
  return <span aria-hidden className={cn('size-1.5 rounded-full', cls)} />
}
