import { useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import { Activity, FolderOpen, Plus, RefreshCw, ScrollText, SearchX, Terminal, Trash2 } from 'lucide-react'
import { api, errorMessage } from '../../lib/api'
import { useInfiniteList } from '../../lib/query'
import { useCapabilities } from '../../lib/session'
import { useDebouncedValue } from '../../lib/useDebouncedValue'
import { isBrowsable, sourceKindName } from '../../lib/providers'
import type { Origin, Source } from '../../lib/types'
import Button from '../ui/Button'
import Badge from '../ui/Badge'
import DataTable, { type Column } from '../ui/DataTable'
import EmptyState from '../ui/EmptyState'
import HealthBadge from '../ui/HealthBadge'
import IconButton from '../ui/IconButton'
import LabelList from '../ui/LabelList'
import ProviderIcon from '../ui/ProviderIcon'
import { SearchInput, Select } from '../ui/Input'
import { ActionMenu, type MenuItem } from '../ui/Dropdown'
import { useConfirm, useToast } from '../ui/feedbackContext'
import LoadMore from './LoadMore'
import Restricted from './Restricted'
import SourceForm from './SourceForm'
import { allSourceSchemas, useAllAgents, useAllConnections, useConnectionKinds, useServiceNames } from './fleetData'

const ORIGIN_LABELS: Record<Origin, string> = {
  manual: 'Manual',
  discovered: 'Discovered',
  crd: 'Kubernetes CRD',
  imported: 'Imported',
}

/** Every source across connections and agents, with filters and row actions. */
export default function SourcesTab() {
  const caps = useCapabilities()
  const canCreate = caps.admin || caps.canCreateSources
  const confirm = useConfirm()
  const toast = useToast()
  const navigate = useNavigate()
  const [params] = useSearchParams()
  const [q, setQ] = useState('')
  const [kind, setKind] = useState('')
  const [connectionId, setConnectionId] = useState(() => params.get('connection_id') ?? '')
  const [agentId, setAgentId] = useState(() => params.get('agent_id') ?? '')
  const [adding, setAdding] = useState(false)
  const [busy, setBusy] = useState<string | null>(null)
  const query = useDebouncedValue(q.trim(), 250)

  const kinds = useConnectionKinds()
  const connections = useAllConnections()
  const agents = useAllAgents()
  const serviceNames = useServiceNames()
  const connectionById = new Map((connections.data?.items ?? []).map(c => [c.id, c]))
  const agentById = new Map((agents.data?.items ?? []).map(a => [a.id, a]))
  const sourceKinds = allSourceSchemas(kinds.data ?? [])

  const filters = { q: query, kind, connection_id: connectionId, agent_id: agentId }
  const list = useInfiniteList<Source>(
    ['sources', 'fleet', filters],
    cursor => api.listSources({
      q: query || undefined,
      kind: kind || undefined,
      connection_id: connectionId || undefined,
      agent_id: agentId || undefined,
      cursor,
      limit: 100,
    }),
  )
  const filtered = !!(query || kind || connectionId || agentId)

  function clearFilters() {
    setQ('')
    setKind('')
    setConnectionId('')
    setAgentId('')
  }

  async function check(s: Source) {
    setBusy(s.id)
    try {
      const status = await api.checkSource(s.id)
      list.update(items => items.map(x => (x.id === s.id ? { ...x, status } : x)))
      if (status.health === 'ok') toast.success('Source is healthy', s.name)
      else toast.warning(`Source is ${status.health}`, status.message || s.name)
    } catch (err) {
      toast.error("Couldn't check the source", errorMessage(err))
    } finally {
      setBusy(null)
    }
  }

  async function remove(s: Source) {
    const ok = await confirm({
      title: `Delete ${s.name}?`,
      description: s.origin === 'discovered'
        ? 'Avalok stops reading this log. Discovered sources come back on the next discovery run unless the workload loses its annotation.'
        : 'Avalok stops reading this log and removes it from its service. The log itself is not touched.',
      confirmLabel: 'Delete source',
      danger: true,
    })
    if (!ok) return
    setBusy(s.id)
    try {
      await api.deleteSource(s.id)
      list.update(items => items.filter(x => x.id !== s.id))
      toast.success('Source deleted', s.name)
    } catch (err) {
      toast.error("Couldn't delete the source", errorMessage(err))
    } finally {
      setBusy(null)
    }
  }

  function menu(s: Source): MenuItem[] {
    const items: MenuItem[] = [
      { label: 'Live tail', icon: <Terminal className="size-4" />, onClick: () => navigate(`/tail?sources=${encodeURIComponent(s.id)}`) },
    ]
    if (isBrowsable(s.kind)) items.push({ label: 'Browse files', icon: <FolderOpen className="size-4" />, onClick: () => navigate(`/files?source=${encodeURIComponent(s.id)}`) })
    items.push({ label: 'Check now', icon: <RefreshCw className="size-4" />, onClick: () => void check(s), disabled: busy === s.id })
    if (caps.admin) {
      items.push({ separator: true }, { label: 'Delete', icon: <Trash2 className="size-4" />, danger: true, onClick: () => void remove(s), disabled: busy === s.id })
    }
    return items
  }

  const columns: Column<Source>[] = [
    {
      key: 'name',
      header: 'Source',
      sortValue: s => s.name.toLowerCase(),
      render: s => (
        <div className="flex min-w-0 items-center gap-2.5">
          <ProviderIcon provider={s.kind} />
          <span className="truncate font-medium text-fg" title={s.name}>{s.name}</span>
        </div>
      ),
    },
    { key: 'kind', header: 'Kind', sortValue: s => sourceKindName(s.kind), render: s => <span className="whitespace-nowrap text-fg-secondary">{sourceKindName(s.kind)}</span> },
    {
      key: 'service',
      header: 'Service',
      sortValue: s => (s.service_id ? serviceNames.get(s.service_id) ?? s.service_id : null),
      render: s => s.service_id ? (
        <Link to={`/services/${encodeURIComponent(s.service_id)}`} className="rounded-control text-accent underline-offset-4 hover:underline">
          {serviceNames.get(s.service_id) ?? 'View service'}
        </Link>
      ) : <span className="text-fg-muted">—</span>,
    },
    { key: 'origin', header: 'Origin', sortValue: s => s.origin, render: s => <Badge size="sm">{ORIGIN_LABELS[s.origin] ?? s.origin}</Badge> },
    {
      key: 'from',
      header: 'From',
      render: s => {
        const c = s.connection_id ? connectionById.get(s.connection_id) : undefined
        const a = s.agent_id ? agentById.get(s.agent_id) : undefined
        if (c) return <span className="inline-flex items-center gap-1.5 text-fg-secondary"><ProviderIcon provider={c.kind} className="size-3.5" /><span className="truncate">{c.name}</span></span>
        if (a) return <span className="inline-flex items-center gap-1.5 text-fg-secondary"><ProviderIcon provider="agent" className="size-3.5" /><span className="truncate">{a.name}</span></span>
        if (s.connection_id || s.agent_id) return <span className="font-mono text-2xs text-fg-muted">{s.connection_id ?? s.agent_id}</span>
        return <span className="text-fg-muted">—</span>
      },
    },
    { key: 'health', header: 'Health', sortValue: s => s.status?.health, render: s => <HealthBadge status={s.status} size="sm" /> },
    { key: 'labels', header: 'Labels', render: s => <LabelList labels={s.labels} max={2} /> },
    {
      key: 'actions',
      header: <span className="sr-only">Actions</span>,
      align: 'right',
      render: s => (
        <div className="inline-flex items-center gap-0.5">
          <IconButton label={`Live tail ${s.name}`} variant="accent" onClick={() => navigate(`/tail?sources=${encodeURIComponent(s.id)}`)}>
            <Activity className="size-4" />
          </IconButton>
          <ActionMenu items={menu(s)} label={`Actions for ${s.name}`} />
        </div>
      ),
    },
  ]

  const addButton = (
    <Restricted allowed={canCreate} reason="You need an editor role to add sources.">
      {disabled => <Button leftIcon={<Plus />} disabled={disabled} onClick={() => setAdding(true)}>Add source</Button>}
    </Restricted>
  )

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-3">
        <SearchInput value={q} onChange={setQ} placeholder="Search sources…" aria-label="Search sources" wrapperClassName="w-full max-w-xs" />
        <Select aria-label="Filter by kind" value={kind} onChange={e => setKind(e.target.value)} className="w-auto min-w-40">
          <option value="">All kinds</option>
          {sourceKinds.map(s => <option key={s.kind} value={s.kind}>{s.display_name}</option>)}
        </Select>
        <Select aria-label="Filter by connection" value={connectionId} onChange={e => { setConnectionId(e.target.value); if (e.target.value) setAgentId('') }} className="w-auto min-w-40">
          <option value="">All connections</option>
          {(connections.data?.items ?? []).map(c => <option key={c.id} value={c.id}>{c.name}</option>)}
          {connectionId && !connectionById.has(connectionId) && <option value={connectionId}>{connectionId}</option>}
        </Select>
        <Select aria-label="Filter by agent" value={agentId} onChange={e => { setAgentId(e.target.value); if (e.target.value) setConnectionId('') }} className="w-auto min-w-40">
          <option value="">All agents</option>
          {(agents.data?.items ?? []).map(a => <option key={a.id} value={a.id}>{a.name}</option>)}
          {agentId && !agentById.has(agentId) && <option value={agentId}>{agentId}</option>}
        </Select>
        {filtered && <Button variant="ghost" size="sm" onClick={clearFilters}>Clear filters</Button>}
        <div className="ml-auto">{addButton}</div>
      </div>

      <DataTable
        columns={columns}
        data={list.items}
        keyFn={s => s.id}
        loading={list.loading}
        error={list.error ? errorMessage(list.error) : null}
        onRetry={list.refetch}
        density="compact"
        empty={filtered ? (
          <EmptyState compact tone="neutral" icon={<SearchX />} title="No sources match these filters"
            action={<Button variant="secondary" onClick={clearFilters}>Clear filters</Button>} />
        ) : (
          <EmptyState
            icon={<ScrollText />}
            title="No sources yet"
            description="Sources are the individual logs Avalok reads. Add them from a connection (Connections tab → Add sources), let agents report them, or add one by hand."
            action={canCreate ? addButton : undefined}
          />
        )}
      />
      {!list.error && (
        <LoadMore shown={list.items.length} total={list.total} hasMore={list.hasMore} loading={list.loadingMore} onLoadMore={list.loadMore} noun="sources" />
      )}

      {adding && (
        <SourceForm
          initialConnectionId={connectionId || undefined}
          initialAgentId={agentId || undefined}
          onClose={() => setAdding(false)}
          onCreated={() => setAdding(false)}
        />
      )}
    </div>
  )
}
