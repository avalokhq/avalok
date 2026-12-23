import { useId, useState } from 'react'
import { ListPlus, ScrollText, ShieldOff, Trash2 } from 'lucide-react'
import { api, ApiError, errorMessage } from '../../lib/api'
import { invalidate } from '../../lib/query'
import { formatDateTime, formatRelative } from '../../lib/format'
import type { Agent } from '../../lib/types'
import Drawer from '../ui/Drawer'
import Button from '../ui/Button'
import ButtonLink from '../ui/ButtonLink'
import Badge from '../ui/Badge'
import Alert from '../ui/Alert'
import FormField from '../ui/FormField'
import Input from '../ui/Input'
import LabelEditor from '../ui/LabelEditor'
import LabelList from '../ui/LabelList'
import StatusDot from '../ui/StatusDot'
import HealthBadge from '../ui/HealthBadge'
import { useConfirm, useToast } from '../ui/feedbackContext'
import { agentDot, compareVersions, platformOf } from './fleetData'
import AddSourcesWizard from './AddSourcesWizard'

interface AgentDrawerProps {
  agent: Agent
  /** Newest version seen across agents, for the "update available" hint. */
  newest?: string
  canManage: boolean
  onClose: () => void
  onChanged: (agent: Agent) => void
  onRemoved: (id: string) => void
}

function sameLabels(a: Record<string, string>, b: Record<string, string>) {
  const ka = Object.keys(a)
  return ka.length === Object.keys(b).length && ka.every(k => a[k] === b[k])
}

/** Agent details: facts, browse and add its logs, rename, labels, revoke and delete. */
export default function AgentDrawer({ agent, newest, canManage, onClose, onChanged, onRemoved }: AgentDrawerProps) {
  const confirm = useConfirm()
  const toast = useToast()
  const nameId = useId()
  const [name, setName] = useState(agent.name)
  const [labels, setLabels] = useState<Record<string, string>>(agent.labels ?? {})
  const [saving, setSaving] = useState(false)
  const [saveError, setSaveError] = useState<unknown>(null)
  const [busy, setBusy] = useState<'revoke' | 'delete' | null>(null)
  const [adding, setAdding] = useState(false)
  const dot = agentDot(agent)
  const outdated = !!newest && !!agent.version && compareVersions(agent.version, newest) < 0
  const dirty = name.trim() !== agent.name || !sameLabels(labels, agent.labels ?? {})

  async function save() {
    if (!name.trim()) { setSaveError(new Error('Name is required.')); return }
    setSaving(true)
    setSaveError(null)
    try {
      const updated = await api.updateAgent(agent.id, { name: name.trim(), labels })
      onChanged(updated)
      invalidate('agents', 'sources')
      toast.success('Agent saved', updated.name)
    } catch (err) {
      setSaveError(err)
    } finally {
      setSaving(false)
    }
  }

  async function revoke() {
    const ok = await confirm({
      title: `Revoke ${agent.name}?`,
      description: "The agent is disconnected immediately and its key stops working. Its sources stop receiving logs. It can't enroll itself again with the same token: to bring it back, delete the agent and enroll it again. If the machine may be compromised, also revoke the enrollment token it used.",
      confirmLabel: 'Revoke agent',
      danger: true,
    })
    if (!ok) return
    setBusy('revoke')
    try {
      await api.revokeAgent(agent.id)
      onChanged({ ...agent, revoked: true, connected: false })
      invalidate('agents')
      toast.success('Agent revoked', agent.name)
    } catch (err) {
      toast.error("Couldn't revoke the agent", errorMessage(err))
    } finally {
      setBusy(null)
    }
  }

  async function remove() {
    const ok = await confirm({
      title: `Delete ${agent.name}?`,
      description: agent.revoked
        ? 'The agent and its sources are removed from Avalok.'
        : 'The agent is disconnected and removed from Avalok, together with its sources. If the machine still runs the agent, it must be re-enrolled to come back.',
      confirmLabel: 'Delete agent',
      danger: true,
    })
    if (!ok) return
    setBusy('delete')
    try {
      await api.deleteAgent(agent.id)
      invalidate('agents', 'sources')
      toast.success('Agent deleted', agent.name)
      onRemoved(agent.id)
    } catch (err) {
      toast.error("Couldn't delete the agent", errorMessage(err))
      setBusy(null)
    }
  }

  const facts = Object.entries(agent.facts ?? {}).sort(([a], [b]) => a.localeCompare(b))
  const overview: [string, React.ReactNode][] = [
    ['Status', <StatusDot key="s" status={dot.status} label={dot.label} />],
    ['Health', <HealthBadge key="h" status={agent.status} />],
    ['Hostname', <span key="hn" className="font-mono text-xs">{agent.hostname || '—'}</span>],
    ['Platform', platformOf(agent)],
    ['Mode', agent.mode === 'cluster' ? 'Cluster (Kubernetes)' : 'VM / server'],
    ['Version', (
      <span key="v" className="inline-flex items-center gap-2">
        <span className="font-mono text-xs">{agent.version || '—'}</span>
        {outdated && <Badge tone="warning" size="sm">Update to {newest}</Badge>}
      </span>
    )],
    ['Last seen', agent.connected ? 'Now' : <span key="ls" title={agent.last_seen_at ? formatDateTime(agent.last_seen_at) : undefined}>{formatRelative(agent.last_seen_at)}</span>],
    ['Enrolled', <span key="e" title={formatDateTime(agent.enrolled_at)}>{formatRelative(agent.enrolled_at)}</span>],
    ['Agent ID', <span key="id" className="font-mono text-xs break-all">{agent.id}</span>],
  ]
  if (agent.hub_id) overview.push(['Hub', <span key="hub" className="font-mono text-xs">{agent.hub_id}</span>])

  return (
    <Drawer
      title={agent.name}
      description={agent.hostname}
      onClose={onClose}
      actions={agent.revoked ? <Badge tone="danger">Revoked</Badge> : undefined}
      footer={canManage ? (
        <>
          <Button variant="danger" className="mr-auto" leftIcon={<Trash2 />} loading={busy === 'delete'} disabled={!!busy || saving} onClick={() => void remove()}>Delete</Button>
          {!agent.revoked && (
            <Button variant="danger" leftIcon={<ShieldOff />} loading={busy === 'revoke'} disabled={!!busy || saving} onClick={() => void revoke()}>Revoke</Button>
          )}
          <Button loading={saving} disabled={!dirty || !!busy} onClick={() => void save()}>Save changes</Button>
        </>
      ) : undefined}
    >
      <div className="flex flex-col gap-6">
        {agent.revoked && (
          <Alert tone="warning" title="This agent is revoked">It can't connect anymore. Re-enroll the machine with a new token to bring it back.</Alert>
        )}
        {agent.status?.message && !agent.revoked && agent.status.health !== 'ok' && (
          <Alert tone={agent.status.health === 'down' ? 'danger' : 'warning'}>{agent.status.message}</Alert>
        )}

        <div className="flex flex-col gap-2">
          <div className="flex flex-wrap gap-2">
            <Button size="sm" leftIcon={<ListPlus />} disabled={!agent.connected || agent.revoked} onClick={() => setAdding(true)}>
              Browse &amp; add logs
            </Button>
            <ButtonLink to={`/fleet?tab=sources&agent_id=${encodeURIComponent(agent.id)}`} variant="secondary" size="sm" leftIcon={<ScrollText />} onClick={onClose}>
              View this agent's sources
            </ButtonLink>
          </div>
          {!agent.connected && !agent.revoked && (
            <p className="text-xs text-fg-muted">The agent must be online to browse its logs.</p>
          )}
        </div>

        <section aria-labelledby={`${nameId}-overview`}>
          <h3 id={`${nameId}-overview`} className="mb-2 text-2xs font-semibold uppercase tracking-wider text-fg-muted">Overview</h3>
          <KeyValues rows={overview} />
        </section>

        {facts.length > 0 && (
          <section aria-labelledby={`${nameId}-facts`}>
            <h3 id={`${nameId}-facts`} className="mb-1 text-2xs font-semibold uppercase tracking-wider text-fg-muted">Facts</h3>
            <p className="mb-2 text-xs text-fg-muted">Reported by the agent from the machine and its cloud metadata (instance ID, region, …).</p>
            <KeyValues rows={facts.map(([k, v]) => [k, <span key={k} className="font-mono text-xs break-all">{v}</span>])} mono />
          </section>
        )}

        {(agent.allowed?.length ?? 0) > 0 && (
          <section>
            <h3 className="mb-2 text-2xs font-semibold uppercase tracking-wider text-fg-muted">Allowed paths</h3>
            <ul className="flex flex-col gap-1">
              {(agent.allowed ?? []).map(p => <li key={p} className="font-mono text-xs text-fg-secondary">{p}</li>)}
            </ul>
          </section>
        )}

        <section aria-labelledby={`${nameId}-settings`} className="flex flex-col gap-4">
          <h3 id={`${nameId}-settings`} className="text-2xs font-semibold uppercase tracking-wider text-fg-muted">Settings</h3>
          {canManage ? (
            <>
              {saveError != null && (
                <Alert tone="danger" title="Couldn't save">
                  {errorMessage(saveError)}
                  {saveError instanceof ApiError && saveError.hint && <div className="mt-1 text-fg-muted">{saveError.hint}</div>}
                </Alert>
              )}
              <FormField label="Name" required htmlFor={nameId} help="Shown in Avalok only; it doesn't change the machine's hostname.">
                <Input id={nameId} value={name} onChange={e => setName(e.target.value)} />
              </FormField>
              <FormField label="Labels" help="Copied to this agent's sources. Team access rules can match them, e.g. env=prod.">
                <LabelEditor value={labels} onChange={setLabels} />
              </FormField>
            </>
          ) : (
            <div className="text-sm text-fg-secondary">
              {Object.keys(agent.labels ?? {}).length ? <LabelList labels={agent.labels} /> : <span className="text-fg-muted">No labels.</span>}
              <p className="mt-2 text-xs text-fg-muted">Only Avalok admins can rename, relabel, revoke or delete agents.</p>
            </div>
          )}
        </section>
      </div>
      {adding && <AddSourcesWizard origin={{ type: 'agent', agent }} onClose={() => setAdding(false)} />}
    </Drawer>
  )
}

function KeyValues({ rows, mono }: { rows: [string, React.ReactNode][]; mono?: boolean }) {
  return (
    <dl className="grid grid-cols-[minmax(7rem,auto)_1fr] gap-x-4 gap-y-2 rounded-card border border-line bg-surface-sunken px-4 py-3 text-sm">
      {rows.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className={mono ? 'font-mono text-xs text-fg-muted' : 'text-fg-muted'}>{k}</dt>
          <dd className="min-w-0 text-fg">{v}</dd>
        </div>
      ))}
    </dl>
  )
}
