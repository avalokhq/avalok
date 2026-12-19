import { useId, useMemo, useState } from 'react'
import Modal from '../ui/Modal'
import Button from '../ui/Button'
import FormField from '../ui/FormField'
import Input, { Select } from '../ui/Input'
import { SpinnerIcon } from '../ui/Spinner'
import ServicePicker from '../fleet/ServicePicker'
import SourceFinder from '../sources/SourceFinder'
import SelectorBuilder from '../admin/SelectorBuilder'
import { draftProblems, fromDraft, toDraft, type SelectorDraft } from '../admin/selector'
import { ErrorAlert } from '../forms/QueryState'
import { api } from '../../lib/api'
import { useQuery } from '../../lib/query'
import { connectionKindName } from '../../lib/providers'
import { formatCount, plural } from '../../lib/format'
import type { ProductRule, ProductRuleKind, Service } from '../../lib/types'
import { useProductPreview } from './useProductPreview'

const NAMESPACE = 'avalok.io/namespace'

const RULE_KIND_TEXT: Record<ProductRuleKind, { title: string; help: string }> = {
  namespace: { title: 'Add a namespace', help: 'Every workload in one namespace of a cluster, including ones deployed later.' },
  connection: { title: 'Add a whole connection', help: 'Everything from one cluster, server, storage account or Windows host connection.' },
  agent: { title: 'Add a whole agent', help: 'Everything an agent on a VM or in a cluster reports.' },
  service: { title: 'Add a service', help: 'Every source of one service, wherever it runs.' },
  source: { title: 'Add sources', help: 'Pick single sources from anywhere.' },
  labels: { title: 'Add a label rule', help: 'Every source whose labels match, now and later. Administrators only.' },
}

interface Props {
  kind: ProductRuleKind
  onClose: () => void
  /** Saves the new rules; rejects with the API error. */
  onAdd: (rules: ProductRule[]) => Promise<void>
}

/** Pick what to add to a product: one dialog per rule kind, with a live "matches N sources" preview. */
export default function AddRuleDialog({ kind, onClose, onAdd }: Props) {
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const text = RULE_KIND_TEXT[kind]

  async function add(rules: ProductRule[]) {
    setSaving(true)
    setError(null)
    try {
      await onAdd(rules)
    } catch (err) {
      setError(err)
      setSaving(false)
    }
  }

  if (kind === 'source') {
    return (
      <Modal title={text.title} description={text.help} onClose={onClose} size="xl">
        {error != null && <div className="mb-3"><ErrorAlert error={error} title="Couldn't add these sources" /></div>}
        <SourceFinder
          mode="multi"
          variant="dialog"
          autoFocus
          actions={selected => (
            <Button
              loading={saving}
              disabled={selected.length === 0}
              onClick={() => void add(selected.map(s => ({ kind: 'source', source_id: s.id })))}
            >
              {selected.length ? `Add ${plural(selected.length, 'source')}` : 'Add sources'}
            </Button>
          )}
        />
      </Modal>
    )
  }
  return <SingleRuleDialog kind={kind} saving={saving} error={error} onClose={onClose} onAdd={rule => void add([rule])} />
}

function SingleRuleDialog({ kind, saving, error, onClose, onAdd }: {
  kind: Exclude<ProductRuleKind, 'source'>
  saving: boolean
  error: unknown
  onClose: () => void
  onAdd: (rule: ProductRule) => void
}) {
  const text = RULE_KIND_TEXT[kind]
  const [owner, setOwner] = useState('') // "c:<id>" or "a:<id>" for namespaces
  const [namespace, setNamespace] = useState('')
  const [connectionId, setConnectionId] = useState('')
  const [agentId, setAgentId] = useState('')
  const [service, setService] = useState<Service | null>(null)
  const [selector, setSelector] = useState<SelectorDraft>(() => toDraft(undefined))
  const [note, setNote] = useState('')
  const nsList = useId()

  const needsConnections = kind === 'namespace' || kind === 'connection'
  const needsAgents = kind === 'namespace' || kind === 'agent'
  const connections = useQuery(needsConnections ? ['connections', 'rule-pick'] : null, () => api.listConnections({ limit: 500 }))
  const agents = useQuery(needsAgents ? ['agents', 'rule-pick'] : null, () => api.listAgents({ limit: 500 }))
  const labels = useQuery(kind === 'namespace' || kind === 'labels' ? ['labels'] : null, api.labels, { staleMs: 60_000 })

  const clusters = useMemo(() => [
    ...(connections.data?.items ?? []).filter(c => c.kind === 'kubernetes').map(c => ({ value: `c:${c.id}`, label: c.name })),
    ...(agents.data?.items ?? []).filter(a => a.mode === 'cluster').map(a => ({ value: `a:${a.id}`, label: `${a.name} (in-cluster agent)` })),
  ], [connections.data, agents.data])

  const rule: ProductRule | null = (() => {
    const n = note.trim() || undefined
    switch (kind) {
      case 'namespace': {
        if (!owner || !namespace.trim()) return null
        const id = owner.slice(2)
        return owner.startsWith('c:')
          ? { kind, connection_id: id, namespace: namespace.trim(), note: n }
          : { kind, agent_id: id, namespace: namespace.trim(), note: n }
      }
      case 'connection': return connectionId ? { kind, connection_id: connectionId, note: n } : null
      case 'agent': return agentId ? { kind, agent_id: agentId, note: n } : null
      case 'service': return service ? { kind, service_id: service.id, note: n } : null
      case 'labels': {
        const sel = fromDraft(selector)
        const empty = !Object.keys(sel.match_labels ?? {}).length && !(sel.match_expressions ?? []).length
        return empty || draftProblems(selector).length ? null : { kind, selector: sel, note: n }
      }
    }
  })()
  const preview = useProductPreview(rule ? [rule] : [], !!rule && kind !== 'labels')
  const pickerError = connections.error ?? agents.error

  return (
    <Modal
      title={text.title}
      description={text.help}
      onClose={onClose}
      size={kind === 'labels' ? 'lg' : 'md'}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>Cancel</Button>
          <Button loading={saving} disabled={!rule} onClick={() => rule && onAdd(rule)}>Add to product</Button>
        </>
      }
    >
      <div className="space-y-4">
        {pickerError != null && <ErrorAlert error={pickerError} onRetry={() => { connections.refetch(); agents.refetch() }} title="Couldn't load the list" />}

        {kind === 'namespace' && (
          <>
            <FormField label="Cluster" required>
              <Select value={owner} onChange={e => setOwner(e.target.value)} aria-label="Cluster" disabled={connections.loading || agents.loading}>
                <option value="">{connections.loading || agents.loading ? 'Loading…' : clusters.length ? 'Pick a cluster' : 'No clusters connected'}</option>
                {clusters.map(c => <option key={c.value} value={c.value}>{c.label}</option>)}
              </Select>
            </FormField>
            <FormField label="Namespace" required hint="e.g. oauth-nonprod">
              <Input value={namespace} onChange={e => setNamespace(e.target.value.trim())} list={nsList} placeholder="namespace" className="font-mono" />
              <datalist id={nsList}>{(labels.data?.keys[NAMESPACE] ?? []).map(n => <option key={n} value={n} />)}</datalist>
            </FormField>
          </>
        )}

        {kind === 'connection' && (
          <FormField label="Connection" required>
            <Select value={connectionId} onChange={e => setConnectionId(e.target.value)} aria-label="Connection" disabled={connections.loading}>
              <option value="">{connections.loading ? 'Loading…' : 'Pick a connection'}</option>
              {(connections.data?.items ?? []).map(c => <option key={c.id} value={c.id}>{c.name} · {connectionKindName(c.kind)}</option>)}
            </Select>
          </FormField>
        )}

        {kind === 'agent' && (
          <FormField label="Agent" required>
            <Select value={agentId} onChange={e => setAgentId(e.target.value)} aria-label="Agent" disabled={agents.loading}>
              <option value="">{agents.loading ? 'Loading…' : 'Pick an agent'}</option>
              {(agents.data?.items ?? []).map(a => (
                <option key={a.id} value={a.id}>{a.name} · {a.mode === 'cluster' ? 'in-cluster' : a.os || 'VM'}{a.hostname && a.hostname !== a.name ? ` · ${a.hostname}` : ''}</option>
              ))}
            </Select>
          </FormField>
        )}

        {kind === 'service' && <ServicePicker value={service} onChange={setService} label="Service" />}

        {kind === 'labels' && (
          <SelectorBuilder value={selector} onChange={setSelector} labelKeys={labels.data?.keys ?? {}} name="Label rule" />
        )}

        <FormField label="Note" hint="optional">
          <Input value={note} onChange={e => setNote(e.target.value)} placeholder="e.g. shared OAuth gateway" maxLength={200} />
        </FormField>

        {kind !== 'labels' && rule && <PreviewLine preview={preview} />}
        {error != null && <ErrorAlert error={error} title="Couldn't add this" />}
      </div>
    </Modal>
  )
}

/** "Matches 12 sources you can see: a, b, c…" */
export function PreviewLine({ preview }: { preview: ReturnType<typeof useProductPreview> }) {
  if (preview.error != null) return <p className="text-xs text-danger">Couldn't preview what this adds.</p>
  if (!preview.data) {
    return <p className="flex items-center gap-2 text-xs text-fg-muted"><SpinnerIcon /> Checking what this adds…</p>
  }
  const { count, sample } = preview.data
  return (
    <div className={preview.loading ? 'opacity-60' : undefined} aria-live="polite">
      <p className="text-xs text-fg-secondary">
        {count === 0
          ? 'Matches no sources you can see right now. Sources that appear later still join.'
          : <>Adds <b className="font-medium text-fg tabular-nums">{formatCount(count)}</b> {count === 1 ? 'source' : 'sources'} you can see{sample.length ? ':' : '.'}</>}
      </p>
      {sample.length > 0 && (
        <p className="mt-1 truncate text-2xs text-fg-muted">
          {sample.slice(0, 6).map(s => s.name).join(', ')}{count > 6 && `, and ${formatCount(count - 6)} more`}
        </p>
      )}
    </div>
  )
}
