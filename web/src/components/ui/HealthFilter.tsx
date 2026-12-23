import FilterChip from './FilterChip'
import type { Health } from '../../lib/types'
import type { Tone } from '../../lib/statusTone'

const HEALTH_FILTERS: { value: Health | ''; label: string; tone?: Tone }[] = [
  { value: '', label: 'All' },
  { value: 'ok', label: 'Healthy', tone: 'success' },
  { value: 'degraded', label: 'Degraded', tone: 'warning' },
  { value: 'down', label: 'Down', tone: 'danger' },
  { value: 'unknown', label: 'Unknown', tone: 'neutral' },
]

/** Health facet chips (All · Healthy · Degraded · Down · Unknown), optionally with counts. */
export default function HealthFilter({ value, onChange, counts }: {
  value: Health | ''
  onChange: (h: Health | '') => void
  /** Items per health ('' = all); omit when counts aren't known (server-side lists). */
  counts?: Partial<Record<Health | '', number>>
}) {
  return (
    <div className="flex flex-wrap items-center gap-1" role="group" aria-label="Health">
      {HEALTH_FILTERS.map(h => (
        <FilterChip
          key={h.value || 'all'}
          label={h.label}
          tone={h.tone}
          count={counts ? counts[h.value] ?? 0 : undefined}
          active={value === h.value}
          onToggle={() => onChange(h.value)}
        />
      ))}
    </div>
  )
}
