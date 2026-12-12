import type { AuditEvent } from '../../lib/types'
import Badge from '../ui/Badge'

const OUTCOME: Record<AuditEvent['outcome'], { tone: 'success' | 'warning' | 'danger'; label: string }> = {
  success: { tone: 'success', label: 'Success' },
  denied: { tone: 'warning', label: 'Denied' },
  error: { tone: 'danger', label: 'Error' },
}

export function OutcomeBadge({ outcome }: { outcome: AuditEvent['outcome'] }) {
  const o = OUTCOME[outcome] ?? { tone: 'neutral' as const, label: outcome }
  return <Badge tone={o.tone} dot>{o.label}</Badge>
}
