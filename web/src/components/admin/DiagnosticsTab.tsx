import { useMemo } from 'react'
import { Boxes, CheckCircle2, Cpu, Download, FileDown, Layers, Network, RefreshCw, ScrollText, Server, Users, XCircle } from 'lucide-react'
import { useCapabilities } from '../../lib/session'
import { api } from '../../lib/api'
import { formatCount, formatDateTime, formatDuration, formatRelative } from '../../lib/format'
import { useQuery } from '../../lib/query'
import type { DiagnosticCheck, HubInfo } from '../../lib/types'
import { ErrorAlert } from '../forms/QueryState'
import Badge from '../ui/Badge'
import Button from '../ui/Button'
import ButtonLink from '../ui/ButtonLink'
import Card from '../ui/Card'
import DataTable, { type Column } from '../ui/DataTable'
import EmptyState from '../ui/EmptyState'
import Section from '../ui/Section'
import Skeleton from '../ui/Skeleton'
import StatsGrid from '../ui/StatsGrid'

const hubColumns: Column<HubInfo>[] = [
  { key: 'id', header: 'Hub', render: h => <span className="font-mono text-xs text-fg">{h.id}</span>, sortValue: h => h.id },
  { key: 'addr', header: 'Address', render: h => <span className="font-mono text-xs text-fg-secondary">{h.addr || '—'}</span> },
  { key: 'upstreams', header: 'Upstreams', numeric: true, render: h => formatCount(h.upstreams), sortValue: h => h.upstreams },
  { key: 'subscribers', header: 'Viewers', numeric: true, render: h => formatCount(h.subscribers), sortValue: h => h.subscribers },
  { key: 'agents', header: 'Agents', numeric: true, render: h => formatCount(h.agents), sortValue: h => h.agents },
  {
    key: 'heartbeat',
    header: 'Last heartbeat',
    sortValue: h => h.last_heartbeat,
    render: h => <span className="tabular-nums text-fg-secondary" title={formatDateTime(h.last_heartbeat)}>{formatRelative(h.last_heartbeat)}</span>,
  },
]

function CheckRow({ c }: { c: DiagnosticCheck }) {
  return (
    <li className="flex items-start gap-3 border-b border-line px-5 py-3 last:border-b-0">
      {c.ok
        ? <CheckCircle2 className="mt-0.5 size-4 shrink-0 text-success" aria-label="Passing" />
        : <XCircle className="mt-0.5 size-4 shrink-0 text-danger" aria-label="Failing" />}
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-baseline gap-x-3 gap-y-0.5">
          <span className="text-sm font-medium text-fg">{c.name}</span>
          <span className="text-sm text-fg-secondary">{c.message}</span>
        </div>
        {c.hint && <p className={c.ok ? 'mt-1 text-xs text-fg-muted' : 'mt-1 text-xs text-danger'}>{c.hint}</p>}
      </div>
    </li>
  )
}

export default function DiagnosticsTab() {
  const { data, error, loading, fetching, refetch } = useQuery(['diagnostics'], api.diagnostics, { refreshMs: 30_000 })
  const checks = useMemo(() => [...(data?.checks ?? [])].sort((a, b) => Number(a.ok) - Number(b.ok)), [data])
  const failing = checks.filter(c => !c.ok).length
  const isAdmin = useCapabilities().admin

  const actions = (
    <>
      <Button variant="secondary" size="sm" leftIcon={<RefreshCw className="size-4" />} loading={fetching && !loading} onClick={refetch}>Refresh</Button>
      {isAdmin && (
        <>
          <ButtonLink size="sm" href={api.exportURL()} download leftIcon={<FileDown className="size-4" />}>Export configuration</ButtonLink>
          <ButtonLink size="sm" variant="primary" href={api.supportBundleURL()} download leftIcon={<Download className="size-4" />}>Download support bundle</ButtonLink>
        </>
      )}
    </>
  )

  return (
    <div className="flex flex-col gap-8">
      <Card padding="lg">
        <div className="flex flex-wrap items-start justify-between gap-4">
          {loading ? (
            <div className="flex w-64 flex-col gap-2"><Skeleton.Line /><Skeleton.Line /></div>
          ) : data ? (
            <dl className="flex flex-wrap gap-x-8 gap-y-2">
              <div><dt className="text-xs text-fg-muted">Version</dt><dd className="font-mono text-sm text-fg">{data.version}</dd></div>
              <div><dt className="text-xs text-fg-muted">Role</dt><dd className="text-sm text-fg"><Badge tone="neutral">{data.role}</Badge></dd></div>
              <div><dt className="text-xs text-fg-muted">Uptime</dt><dd className="text-sm tabular-nums text-fg">{formatDuration(data.uptime_seconds)}</dd></div>
              <div>
                <dt className="text-xs text-fg-muted">Health</dt>
                <dd className="text-sm">
                  {failing === 0 ? <Badge tone="success" dot>All checks pass</Badge> : <Badge tone="danger" dot>{failing === 1 ? '1 check failing' : `${failing} checks failing`}</Badge>}
                </dd>
              </div>
            </dl>
          ) : <span />}
          <div className="flex flex-wrap items-center gap-2">{actions}</div>
        </div>
        {isAdmin && <p className="mt-4 text-xs text-fg-muted">
          The support bundle contains redacted configuration, these checks, recent server logs and hub statistics. Secrets are removed, and each download is recorded in the audit log.
        </p>}
      </Card>

      {error ? (
        <ErrorAlert error={error} onRetry={refetch} title="Couldn't load diagnostics" />
      ) : loading || !data ? (
        <div className="flex flex-col gap-4" aria-busy>
          <Skeleton.Card />
          <Skeleton.Card />
        </div>
      ) : (
        <>
          <StatsGrid
            className="mb-0 lg:grid-cols-5"
            items={[
              { label: 'Users', value: formatCount(data.stats.users), icon: <Users /> },
              { label: 'Services', value: formatCount(data.stats.services), icon: <Boxes /> },
              { label: 'Sources', value: formatCount(data.stats.sources), icon: <ScrollText /> },
              { label: 'Agents', value: formatCount(data.stats.agents), icon: <Cpu /> },
              { label: 'Connections', value: formatCount(data.stats.connections), icon: <Network /> },
            ]}
          />

          <Section title="Checks" description="Failing checks are listed first, with what to do about them.">
            <Card padding="none">
              {checks.length === 0
                ? <EmptyState compact icon={<Layers />} title="No checks reported" description="This server didn't report any health checks." />
                : <ul>{checks.map(c => <CheckRow key={c.name} c={c} />)}</ul>}
            </Card>
          </Section>

          <Section title="Hubs" description="Server replicas that fan out live tails. Each one heartbeats every few seconds.">
            <DataTable
              columns={hubColumns}
              data={data.hubs}
              keyFn={h => h.id}
              initialSort={{ key: 'id', dir: 'asc' }}
              empty={<EmptyState compact icon={<Server />} title="No hubs reporting" description="Live tail runs inside this server process until hub replicas start heartbeating." />}
            />
          </Section>
        </>
      )}
    </div>
  )
}
