import { useEffect, useRef, useState } from 'react'
import { Columns2, Grid2x2, History, Keyboard, Plus, Radio, Rows2, X } from 'lucide-react'
import SegmentedControl from '../components/ui/SegmentedControl'
import { Select } from '../components/ui/Input'
import Button from '../components/ui/Button'
import IconButton from '../components/ui/IconButton'
import Alert from '../components/ui/Alert'
import Card from '../components/ui/Card'
import SourceDot from '../components/ui/SourceDot'
import Spinner from '../components/ui/Spinner'
import ButtonLink from '../components/ui/ButtonLink'
import { ErrorAlert } from '../components/forms/QueryState'
import TailPane from '../components/tail/TailPane'
import SourcePickerDialog from '../components/tail/SourcePicker'
import SourceFinder from '../components/sources/SourceFinder'
import { api } from '../lib/api'
import { roleAtLeast } from '../lib/session'
import { knownSourceName, rememberSourceName } from '../lib/sourceNames'
import { forgetRecent, rememberTail, useRecentTails, type RecentTail } from '../lib/recentViews'
import { formatRelative, plural } from '../lib/format'
import { HISTORY_CHOICES, MAX_PANES, useTailParams, useTailPrefs, type PaneLayout } from '../lib/tailParams'
import { streamClient, type ConnectionState } from '../lib/stream'
import type { StreamMode } from '../lib/types'
import { cn } from '../lib/cn'

type Picker = { kind: 'add'; pane: number } | { kind: 'split' }

const LAYOUT_CLASS: Record<PaneLayout, string> = {
  columns: 'flex flex-row overflow-x-auto',
  rows: 'flex flex-col overflow-y-auto',
  grid: 'grid grid-cols-1 auto-rows-fr overflow-auto lg:grid-cols-2',
}

/** Live tail: one or more panes, each merging any number of sources. All state lives in the URL. */
export default function TailPage() {
  const [params, setParams] = useTailParams()
  const [prefs, setPrefs] = useTailPrefs()
  const [activePane, setActivePane] = useState(0)
  const [maximized, setMaximized] = useState<number | null>(null)
  const [picker, setPicker] = useState<Picker | null>(null)
  const { panes } = params

  const resolveKey = params.product ? `product:${params.product}` : params.service ? `service:${params.service}` : undefined
  const resolving = useResolveSources(resolveKey, ids => setParams({ service: undefined, product: undefined, panes: [ids] }))
  const resolvingWhat = params.product ? 'product' : 'service'

  function updatePane(i: number, ids: string[]) {
    const next = panes.map((p, j) => (j === i ? ids : p)).filter(p => p.length > 0)
    setParams({ panes: next })
    setActivePane(a => Math.min(a, Math.max(0, next.length - 1)))
    setMaximized(null)
  }

  function onPicked(ids: string[]) {
    if (!picker) return
    if (picker.kind === 'add') updatePane(picker.pane, [...new Set([...panes[picker.pane], ...ids])])
    else {
      setParams({ panes: [...panes, ids].slice(0, MAX_PANES) })
      setActivePane(Math.min(panes.length, MAX_PANES - 1))
      setMaximized(null)
    }
    setPicker(null)
  }

  // Remember the layout for "Recent" once every pane knows its source names.
  const named = useRef<Record<string, string>>({})
  const layoutKey = panes.map(p => p.join(',')).join('|')
  function onNamesKnown(names: Record<string, string>) {
    Object.assign(named.current, names)
    if (panes.flat().every(id => named.current[id])) {
      rememberTail(panes.map(p => p.map(id => ({ id, name: named.current[id] }))))
    }
  }
  useEffect(() => { named.current = {} }, [layoutKey])

  const shown = maximized != null && maximized < panes.length ? [maximized] : panes.map((_, i) => i)

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex flex-wrap items-center gap-3 border-b border-line bg-surface px-4 py-2.5">
        <h1 className="flex items-center gap-2 text-base font-semibold text-fg">
          <Radio className="size-4 text-accent" /> Live tail
        </h1>
        <ConnectionBadge />
        {panes.length > 0 && (
          <>
            <span className="text-xs text-fg-muted tabular-nums">
              {plural(new Set(panes.flat()).size, 'source')}{panes.length > 1 && ` in ${panes.length} panes`}
            </span>
            <Button size="sm" variant="ghost" leftIcon={<Plus />} disabled={panes.length >= MAX_PANES} onClick={() => setPicker({ kind: 'split' })}>
              New pane
            </Button>
            <Button size="sm" variant="ghost" leftIcon={<X />} onClick={() => { setParams({ panes: [] }); setMaximized(null) }}>
              Close all
            </Button>
          </>
        )}
        <div className="ml-auto flex flex-wrap items-center gap-2">
          {panes.length > 1 && maximized == null && (
            <SegmentedControl<PaneLayout>
              label="Pane layout"
              size="sm"
              value={prefs.layout}
              onChange={layout => setPrefs({ layout })}
              options={[
                { value: 'columns', icon: <Columns2 className="size-3.5" />, title: 'Side by side' },
                { value: 'rows', icon: <Rows2 className="size-3.5" />, title: 'Stacked' },
                { value: 'grid', icon: <Grid2x2 className="size-3.5" />, title: 'Grid' },
              ]}
            />
          )}
          <SegmentedControl<StreamMode>
            label="Start from"
            size="sm"
            value={params.mode}
            onChange={mode => setParams({ mode })}
            options={[
              { value: 'tail', label: 'Recent + live', title: 'Load recent lines first, then follow new ones' },
              { value: 'live', label: 'Live only', title: 'Only lines written from now on' },
            ]}
          />
          {params.mode === 'tail' && (
            <Select
              aria-label="Recent lines to load"
              value={String(params.history)}
              onChange={e => setParams({ history: Number(e.target.value) })}
              className="h-7 w-auto text-xs"
            >
              {HISTORY_CHOICES.map(h => <option key={h} value={h}>Last {h.toLocaleString()} lines</option>)}
            </Select>
          )}
          <IconButton label="Keyboard shortcuts" onClick={() => window.dispatchEvent(new Event('avalok:shortcuts'))}>
            <Keyboard className="size-4" />
          </IconButton>
        </div>
      </div>

      {resolving.loading && <Spinner label={`Finding the ${resolvingWhat}'s sources…`} />}
      {resolving.error != null && (
        <div className="p-6"><ErrorAlert error={resolving.error} onRetry={resolving.retry} title={`Couldn't load the ${resolvingWhat}'s sources`} /></div>
      )}
      {resolving.empty && (
        <div className="p-6">
          <Alert tone="warning" title="Nothing to tail">
            This {resolvingWhat} has no sources you can read.{' '}
            <ButtonLink to={params.product ? `/products/${encodeURIComponent(params.product)}` : '/'} variant="link">
              {params.product ? 'Back to the product' : 'Back to the catalog'}
            </ButtonLink>
          </Alert>
        </div>
      )}

      {!resolveKey && panes.length === 0 && (
        <div className="flex min-h-0 flex-1 flex-col gap-5 px-6 py-6 lg:px-10">
          <div>
            <h2 className="text-xl font-semibold tracking-tight text-fg">What do you want to tail?</h2>
            <p className="mt-1 text-sm text-fg-secondary">
              Narrow down by service, environment or team, tick the sources (or a whole service), and tail them together or side by side.
            </p>
          </div>
          <RecentTails onOpen={r => setParams({ panes: r.panes.map(p => p.map(s => s.id)) })} />
          <SourceFinder
            mode="multi"
            autoFocus
            actions={selected => {
              const ids = selected.map(s => s.id)
              const split = selected.length >= 2 && selected.length <= MAX_PANES
              return (
                <>
                  <Button
                    variant="secondary"
                    leftIcon={<Columns2 />}
                    disabled={!split}
                    onClick={() => setParams({ panes: ids.map(id => [id]) })}
                  >
                    Side by side{selected.length > MAX_PANES && ` (max ${MAX_PANES})`}
                  </Button>
                  <Button leftIcon={<Radio />} disabled={ids.length === 0} onClick={() => setParams({ panes: [ids] })}>
                    {ids.length > 1 ? 'Tail together' : 'Start tailing'}
                  </Button>
                </>
              )
            }}
          />
        </div>
      )}

      {!resolveKey && panes.length > 0 && (
        <div className={cn('min-h-0 flex-1 gap-2 p-2', maximized != null ? 'flex' : LAYOUT_CLASS[prefs.layout])}>
          {shown.map(i => {
            const ids = panes[i]
            return (
              <TailPane
                key={`${i}:${ids.join(',')}`}
                sourceIds={ids}
                mode={params.mode}
                history={params.history}
                path={params.path}
                prefs={prefs}
                onPrefsChange={setPrefs}
                active={i === activePane}
                onActivate={() => { if (activePane !== i) setActivePane(i) }}
                canSplit={panes.length < MAX_PANES}
                onSplit={() => setPicker({ kind: 'split' })}
                onAddSource={() => setPicker({ kind: 'add', pane: i })}
                onRemoveSource={id => updatePane(i, ids.filter(x => x !== id))}
                onClose={panes.length > 1 ? () => updatePane(i, []) : () => setParams({ panes: [] })}
                maximized={maximized === i}
                onToggleMaximize={panes.length > 1 ? () => setMaximized(m => (m === i ? null : i)) : undefined}
                onNamesKnown={onNamesKnown}
              />
            )
          })}
        </div>
      )}

      {picker && (
        <SourcePickerDialog
          title={picker.kind === 'add' ? 'Add sources to this pane' : 'Open another pane'}
          description={picker.kind === 'add' ? 'Their lines are merged into the pane in time order.' : 'The new pane opens next to the current ones.'}
          confirmLabel={picker.kind === 'add' ? 'Add to pane' : 'Open pane'}
          exclude={picker.kind === 'add' ? panes[picker.pane] : []}
          onConfirm={onPicked}
          onCancel={() => setPicker(null)}
        />
      )}
    </div>
  )
}

/** Recently opened tail layouts, one click to reopen. */
function RecentTails({ onOpen }: { onOpen: (r: RecentTail) => void }) {
  const recent = useRecentTails()
  if (!recent.length) return null
  return (
    <section aria-labelledby="recent-tails">
      <h3 id="recent-tails" className="mb-2 flex items-center gap-1.5 text-2xs font-semibold uppercase tracking-wider text-fg-muted">
        <History className="size-3.5" /> Recent
      </h3>
      <div className="grid grid-cols-[repeat(auto-fill,minmax(240px,1fr))] gap-3">
        {recent.slice(0, 4).map((r, i) => {
          const all = r.panes.flat()
          return (
            <Card key={r.at} padding="sm" onClick={() => onOpen(r)} aria-label={`Reopen ${all.map(s => s.name).join(', ')}`}>
              <div className="flex items-start gap-2">
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                    {all.slice(0, 3).map(s => (
                      <span key={s.id} className="inline-flex min-w-0 max-w-full items-center gap-1.5 text-sm text-fg">
                        <SourceDot name={s.id} />
                        <span className="truncate">{knownSourceName(s.id) ?? s.name}</span>
                      </span>
                    ))}
                  </div>
                  <div className="mt-1 text-xs text-fg-muted">
                    {all.length > 3 && `+${all.length - 3} more · `}
                    {r.panes.length > 1 ? `${r.panes.length} panes · ` : ''}
                    {formatRelative(new Date(r.at).toISOString())}
                  </div>
                </div>
                <IconButton
                  size="xs"
                  label="Remove from recent"
                  onClick={e => { e.stopPropagation(); forgetRecent('tail', i) }}
                >
                  <X className="size-3.5" />
                </IconButton>
              </div>
            </Card>
          )
        })}
      </div>
    </section>
  )
}

function ConnectionBadge() {
  const [state, setState] = useState<ConnectionState>(streamClient.getState())
  useEffect(() => streamClient.onState(setState), [])
  if (state === 'idle' || state === 'open') return null
  return (
    <span className="flex items-center gap-1.5 text-xs text-warning" role="status">
      <span className="size-1.5 rounded-full bg-warning status-pulse" aria-hidden />
      {state === 'connecting' ? 'Connecting…' : 'Reconnecting…'}
    </span>
  )
}

/**
 * `/tail?service=<id>` or `/tail?product=<id>` → look up the readable sources and open them in one
 * pane. key is `service:<id>` or `product:<id>`.
 */
function useResolveSources(key: string | undefined, onResolved: (ids: string[]) => void) {
  const [state, setState] = useState<{ key?: string; error?: unknown; empty?: boolean }>({})
  const [attempt, setAttempt] = useState(0)
  const resolved = useRef(onResolved)
  useEffect(() => { resolved.current = onResolved })
  useEffect(() => {
    if (!key) return
    let alive = true
    const colon = key.indexOf(':')
    const what = key.slice(0, colon)
    const id = key.slice(colon + 1)
    api.listSources(what === 'product' ? { product: id, limit: 500 } : { service_id: id, limit: 500 })
      .then(page => {
        if (!alive) return
        const readable = page.items.filter(s => roleAtLeast(s.access, 'viewer'))
        readable.forEach(s => rememberSourceName(s.id, s.name))
        if (readable.length === 0) setState({ key: key, empty: true })
        else resolved.current(readable.map(s => s.id))
      })
      .catch(error => { if (alive) setState({ key: key, error }) })
    return () => { alive = false }
  }, [key, attempt])
  const settled = state.key === key
  return {
    loading: !!key && !settled,
    error: settled ? state.error : undefined,
    empty: settled && !!state.empty,
    retry: () => { setState({}); setAttempt(a => a + 1) },
  }
}
