import { useEffect, useRef, useState } from 'react'
import { Keyboard, Radio } from 'lucide-react'
import SegmentedControl from '../components/ui/SegmentedControl'
import { Select } from '../components/ui/Input'
import IconButton from '../components/ui/IconButton'
import Alert from '../components/ui/Alert'
import Spinner from '../components/ui/Spinner'
import ButtonLink from '../components/ui/ButtonLink'
import { ErrorAlert } from '../components/forms/QueryState'
import TailPane from '../components/tail/TailPane'
import SourcePickerDialog, { SourcePickerPanel } from '../components/tail/SourcePicker'
import { api } from '../lib/api'
import { roleAtLeast } from '../lib/session'
import { rememberSourceName } from '../lib/sourceNames'
import { HISTORY_CHOICES, MAX_PANES, useTailParams, useTailPrefs } from '../lib/tailParams'
import { streamClient, type ConnectionState } from '../lib/stream'
import type { StreamMode } from '../lib/types'

type Picker = { kind: 'add'; pane: number } | { kind: 'split' }

/** Live tail: one or more panes, each merging any number of sources. All state lives in the URL. */
export default function TailPage() {
  const [params, setParams] = useTailParams()
  const [prefs, setPrefs] = useTailPrefs()
  const [activePane, setActivePane] = useState(0)
  const [picker, setPicker] = useState<Picker | null>(null)
  const { panes } = params

  const resolving = useResolveService(params.service, ids => setParams({ service: undefined, panes: [ids] }))

  function updatePane(i: number, ids: string[]) {
    const next = panes.map((p, j) => (j === i ? ids : p)).filter(p => p.length > 0)
    setParams({ panes: next })
    setActivePane(a => Math.min(a, Math.max(0, next.length - 1)))
  }

  function onPicked(ids: string[]) {
    if (!picker) return
    if (picker.kind === 'add') updatePane(picker.pane, [...new Set([...panes[picker.pane], ...ids])])
    else {
      setParams({ panes: [...panes, ids].slice(0, MAX_PANES) })
      setActivePane(Math.min(panes.length, MAX_PANES - 1))
    }
    setPicker(null)
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex flex-wrap items-center gap-3 border-b border-line bg-surface px-4 py-2.5">
        <h1 className="flex items-center gap-2 text-base font-semibold text-fg">
          <Radio className="size-4 text-accent" /> Live tail
        </h1>
        <ConnectionBadge />
        <div className="ml-auto flex flex-wrap items-center gap-2">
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

      {resolving.loading && <Spinner label="Finding the service's sources…" />}
      {resolving.error != null && (
        <div className="p-6"><ErrorAlert error={resolving.error} onRetry={resolving.retry} title="Couldn't load the service's sources" /></div>
      )}
      {resolving.empty && (
        <div className="p-6">
          <Alert tone="warning" title="Nothing to tail">
            This service has no sources you can read. <ButtonLink to="/" variant="link">Back to the catalog</ButtonLink>
          </Alert>
        </div>
      )}

      {!params.service && panes.length === 0 && (
        <div className="flex-1 overflow-auto px-6 py-8 lg:px-10">
          <div className="max-w-2xl">
            <h2 className="text-xl font-semibold tracking-tight text-fg">What do you want to tail?</h2>
            <p className="mt-1 mb-5 text-sm text-fg-secondary">
              Pick one or more sources. Their lines are merged into one view; you can split into side-by-side panes later.
            </p>
            <div className="rounded-card border border-line bg-surface p-4 shadow-sm">
              <SourcePickerPanel confirmLabel="Start tailing" onConfirm={ids => setParams({ panes: [ids] })} autoFocus />
            </div>
          </div>
        </div>
      )}

      {!params.service && panes.length > 0 && (
        <div className="flex min-h-0 flex-1 gap-2 overflow-x-auto p-2">
          {panes.map((ids, i) => (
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
            />
          ))}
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

/** `/tail?service=<id>` → look up the service's readable sources and open them in one pane. */
function useResolveService(serviceId: string | undefined, onResolved: (ids: string[]) => void) {
  const [state, setState] = useState<{ key?: string; error?: unknown; empty?: boolean }>({})
  const [attempt, setAttempt] = useState(0)
  const resolved = useRef(onResolved)
  useEffect(() => { resolved.current = onResolved })
  useEffect(() => {
    if (!serviceId) return
    let alive = true
    api.listSources({ service_id: serviceId, limit: 500 })
      .then(page => {
        if (!alive) return
        const readable = page.items.filter(s => roleAtLeast(s.access, 'viewer'))
        readable.forEach(s => rememberSourceName(s.id, s.name))
        if (readable.length === 0) setState({ key: serviceId, empty: true })
        else resolved.current(readable.map(s => s.id))
      })
      .catch(error => { if (alive) setState({ key: serviceId, error }) })
    return () => { alive = false }
  }, [serviceId, attempt])
  const settled = state.key === serviceId
  return {
    loading: !!serviceId && !settled,
    error: settled ? state.error : undefined,
    empty: settled && !!state.empty,
    retry: () => { setState({}); setAttempt(a => a + 1) },
  }
}
