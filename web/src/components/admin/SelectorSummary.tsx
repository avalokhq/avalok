import type { Selector } from '../../lib/types'
import Badge from '../ui/Badge'
import { selectorClauses } from './selector'

/** Read-only selector: one mono chip per condition joined by "and"; empty shows a warning badge. */
export default function SelectorSummary({ selector, empty = 'Every source' }: { selector: Selector | undefined; empty?: string }) {
  const clauses = selectorClauses(selector)
  if (clauses.length === 0) return <Badge tone="warning">{empty}</Badge>
  return (
    <div className="flex flex-wrap items-center gap-1">
      {clauses.map((c, i) => (
        <span key={i} className="inline-flex items-center gap-1">
          {i > 0 && <span className="text-2xs text-fg-muted">and</span>}
          <code className="rounded-control border border-line bg-surface-sunken px-1.5 py-0.5 font-mono text-2xs text-fg-secondary">{c}</code>
        </span>
      ))}
    </div>
  )
}
