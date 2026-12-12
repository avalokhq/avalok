import { useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { Bot, Plus, SearchX } from 'lucide-react'
import { api, errorMessage } from '../../lib/api'
import { useInfiniteList } from '../../lib/query'
import { useCapabilities } from '../../lib/session'
import { useDebouncedValue } from '../../lib/useDebouncedValue'
import { formatDateTime, formatRelative } from '../../lib/format'
import type { Agent } from '../../lib/types'
import Button from '../ui/Button'
import Badge from '../ui/Badge'
import DataTable, { type Column } from '../ui/DataTable'
import EmptyState from '../ui/EmptyState'
import LabelList from '../ui/LabelList'
import SegmentedControl from '../ui/SegmentedControl'
import StatusDot from '../ui/StatusDot'
import Tooltip from '../ui/Tooltip'
import { SearchInput } from '../ui/Input'
import AgentDrawer from './AgentDrawer'
import EnrollDialog from './EnrollDialog'
import EnrollmentTokens from './EnrollmentTokens'
import LoadMore from './LoadMore'
import Restricted from './Restricted'
import { agentDot, compareVersions, newestVersion, platformOf } from './fleetData'

type ConnectedFilter = 'all' | 'connected' | 'disconnected'

/** VM and cluster agents: filterable list, detail drawer, enrollment dialog and tokens. */
export default function AgentsTab() {
  const { admin } = useCapabilities()
  const [params, setParams] = useSearchParams()
  const [q, setQ] = useState('')
  const [connected, setConnected] = useState<ConnectedFilter>('all')
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const query = useDebouncedValue(q.trim(), 250)
  const connectedParam = connected === 'all' ? undefined : connected === 'connected'

  const list = useInfiniteList<Agent>(
    ['agents', 'list', { q: query, connected: connectedParam }],
    cursor => api.listAgents({ q: query || undefined, connected: connectedParam, cursor, limit: 100 }),
  )
  const newest = newestVersion(list.items)
  const selected = selectedId ? list.items.find(a => a.id === selectedId) : undefined
  const filtered = !!query || connected !== 'all'

  // ?enroll=1 opens the dialog (deep link from global search); closing removes the param.
  const enrollOpen = admin && params.get('enroll') === '1'
  const setEnroll = (open: boolean) => setParams(p => {
    const next = new URLSearchParams(p)
    next.set('tab', 'agents')
    if (open) next.set('enroll', '1')
    else next.delete('enroll')
    return next
  }, { replace: true })

  const enrollButton = (
    <Restricted allowed={admin} reason="Only Avalok admins can enroll agents.">
      {disabled => <Button leftIcon={<Plus />} disabled={disabled} onClick={() => setEnroll(true)}>Enroll agents</Button>}
    </Restricted>
  )

  const columns: Column<Agent>[] = [
    {
      key: 'status',
      header: 'Status',
      sortValue: a => (a.revoked ? 2 : a.connected ? 0 : 1),
      render: a => {
        const d = agentDot(a)
        return a.revoked ? <Badge tone="danger" size="sm">Revoked</Badge> : <StatusDot status={d.status} label={d.label} />
      },
    },
    {
      key: 'name',
      header: 'Name',
      sortValue: a => a.name.toLowerCase(),
      render: a => (
        <div className="min-w-0">
          <div className="truncate font-medium text-fg">{a.name}</div>
          <div className="truncate font-mono text-2xs text-fg-muted">{a.hostname}</div>
        </div>
      ),
    },
    { key: 'platform', header: 'OS / arch', sortValue: a => platformOf(a), render: a => <span className="text-fg-secondary">{platformOf(a)}</span> },
    {
      key: 'version',
      header: 'Version',
      sortValue: a => a.version,
      render: a => (
        <span className="inline-flex items-center gap-2">
          <span className="font-mono text-xs text-fg-secondary">{a.version || '—'}</span>
          {newest && a.version && compareVersions(a.version, newest) < 0 && (
            <Tooltip content={`A newer agent (${newest}) is running elsewhere in your fleet. Re-run the install command to update.`}>
              <span tabIndex={0} className="inline-flex rounded-control"><Badge tone="warning" size="sm">Update available</Badge></span>
            </Tooltip>
          )}
        </span>
      ),
    },
    { key: 'labels', header: 'Labels', render: a => <LabelList labels={a.labels} max={3} /> },
    {
      key: 'mode',
      header: 'Mode',
      sortValue: a => a.mode,
      render: a => <Badge size="sm">{a.mode === 'cluster' ? 'Cluster' : 'VM'}</Badge>,
    },
    {
      key: 'seen',
      header: 'Last seen',
      sortValue: a => (a.connected ? '9999' : a.last_seen_at ?? ''),
      render: a => a.connected
        ? <span className="text-success">Now</span>
        : <span className="text-fg-secondary tabular-nums" title={a.last_seen_at ? formatDateTime(a.last_seen_at) : undefined}>{formatRelative(a.last_seen_at)}</span>,
    },
  ]

  const empty = filtered ? (
    <EmptyState compact tone="neutral" icon={<SearchX />} title="No agents match these filters"
      action={<Button variant="secondary" onClick={() => { setQ(''); setConnected('all') }}>Clear filters</Button>} />
  ) : (
    <EmptyState
      icon={<Bot />}
      title="No agents yet"
      description="Install the Avalok agent on your VMs and servers to read their log files, journald, Docker, IIS and Windows Event Logs. It takes one command per machine."
      action={admin ? enrollButton : undefined}
    />
  )

  return (
    <div className="flex flex-col gap-8">
      <div className="flex flex-col gap-4">
        <div className="flex flex-wrap items-center gap-3">
          <SearchInput value={q} onChange={setQ} placeholder="Search name, hostname or label…" aria-label="Search agents" wrapperClassName="w-full max-w-xs" />
          <SegmentedControl<ConnectedFilter>
            label="Connection state"
            value={connected}
            onChange={setConnected}
            options={[
              { value: 'all', label: 'All' },
              { value: 'connected', label: 'Connected' },
              { value: 'disconnected', label: 'Disconnected' },
            ]}
          />
          <div className="ml-auto">{enrollButton}</div>
        </div>

        <DataTable
          columns={columns}
          data={list.items}
          keyFn={a => a.id}
          loading={list.loading}
          error={list.error ? errorMessage(list.error) : null}
          onRetry={list.refetch}
          onRowClick={a => setSelectedId(a.id)}
          rowLabel={a => `Open agent ${a.name}`}
          isRowSelected={a => a.id === selectedId}
          empty={empty}
        />
        {!list.error && (
          <LoadMore shown={list.items.length} total={list.total} hasMore={list.hasMore} loading={list.loadingMore} onLoadMore={list.loadMore} noun="agents" />
        )}
      </div>

      {admin && <EnrollmentTokens onEnroll={() => setEnroll(true)} />}

      {selected && (
        <AgentDrawer
          key={selected.id}
          agent={selected}
          newest={newest}
          canManage={admin}
          onClose={() => setSelectedId(null)}
          onChanged={a => list.update(items => items.map(x => (x.id === a.id ? a : x)))}
          onRemoved={id => {
            setSelectedId(null)
            list.update(items => items.filter(x => x.id !== id))
          }}
        />
      )}
      {enrollOpen && <EnrollDialog onClose={() => setEnroll(false)} />}
    </div>
  )
}
