import { formatDateTime, formatRelative } from '../../lib/format'
import type { AuditEvent } from '../../lib/types'
import CopyButton from '../ui/CopyButton'
import Drawer from '../ui/Drawer'
import { OutcomeBadge } from './AuditBits'

function Row({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="grid grid-cols-[8rem_minmax(0,1fr)] gap-3 border-b border-line py-2.5 text-sm last:border-b-0">
      <dt className="text-fg-muted">{label}</dt>
      <dd className="min-w-0 break-words text-fg">{children}</dd>
    </div>
  )
}

/** Full record of one audit event, with its details as copyable JSON. */
export default function AuditDrawer({ event, onClose }: { event: AuditEvent; onClose: () => void }) {
  const json = JSON.stringify(event.details ?? {}, null, 2)
  const full = JSON.stringify(event, null, 2)
  const target = [event.target_type, event.target_name || event.target_id].filter(Boolean).join(' · ')
  return (
    <Drawer
      size="lg"
      onClose={onClose}
      title={<span className="font-mono">{event.action}</span>}
      description={`${formatDateTime(event.at)} · ${formatRelative(event.at)}`}
      actions={<><OutcomeBadge outcome={event.outcome} /><CopyButton value={full} label="Copy event as JSON" size="sm" /></>}
    >
      <dl className="mb-6">
        <Row label="Time"><span className="tabular-nums">{formatDateTime(event.at)}</span></Row>
        <Row label="Actor">
          {event.actor_email || event.actor_id || <span className="text-fg-muted">System</span>}
          {event.actor_email && event.actor_id && <div className="font-mono text-xs text-fg-muted">{event.actor_id}</div>}
        </Row>
        <Row label="Action"><code className="font-mono text-sm">{event.action}</code></Row>
        <Row label="Target">
          {target || <span className="text-fg-muted">—</span>}
          {event.target_id && event.target_name && <div className="font-mono text-xs text-fg-muted">{event.target_id}</div>}
        </Row>
        <Row label="Outcome"><OutcomeBadge outcome={event.outcome} /></Row>
        <Row label="IP address"><span className="font-mono">{event.ip || '—'}</span></Row>
        <Row label="Event ID"><span className="font-mono tabular-nums">{event.id}</span></Row>
      </dl>
      <div className="mb-2 flex items-center justify-between gap-2">
        <h3 className="text-sm font-semibold text-fg">Details</h3>
        <CopyButton value={json} label="Copy details" size="xs" />
      </div>
      {event.details && Object.keys(event.details).length > 0 ? (
        <pre className="max-h-96 overflow-auto rounded-control border border-line bg-surface-sunken p-3 font-mono text-xs text-fg">{json}</pre>
      ) : (
        <p className="text-sm text-fg-muted">No extra details were recorded for this event.</p>
      )}
    </Drawer>
  )
}
