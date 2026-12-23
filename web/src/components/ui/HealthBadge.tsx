import type { Status } from '../../lib/types'
import { formatRelative } from '../../lib/format'
import Badge from './Badge'
import type { Tone } from '../../lib/statusTone'

const HEALTH: Record<string, { tone: Tone; label: string }> = {
  ok: { tone: 'success', label: 'Healthy' },
  degraded: { tone: 'warning', label: 'Degraded' },
  down: { tone: 'danger', label: 'Down' },
  unknown: { tone: 'neutral', label: 'Unknown' },
}

/** Health of a connection, service, source or agent. The message and check time go in the tooltip. */
export default function HealthBadge({ status, size = 'md', className }: { status: Status | undefined; size?: 'sm' | 'md'; className?: string }) {
  const h = HEALTH[status?.health ?? 'unknown'] ?? HEALTH.unknown
  const title = [
    status?.message,
    status?.missing_since && `Missing since ${formatRelative(status.missing_since)}, removed automatically unless it comes back`,
    status?.checked_at &&`Checked ${formatRelative(status.checked_at)}`].filter(Boolean).join(' · ')
  return (
    <Badge tone={h.tone} dot size={size} className={className} title={title || undefined}>
      {h.label}
    </Badge>
  )
}
