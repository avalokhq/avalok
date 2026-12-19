import { Link } from 'react-router-dom'
import { Package } from 'lucide-react'
import ProviderIcon from '../ui/ProviderIcon'
import Tooltip from '../ui/Tooltip'
import LabelList from '../ui/LabelList'
import { formatCount, plural } from '../../lib/format'
import { kindSummary, productTitle } from '../../lib/products'
import type { Health, Product } from '../../lib/types'
import { cn } from '../../lib/cn'

const HEALTH: { key: Health; label: string; dot: string }[] = [
  { key: 'down', label: 'down', dot: 'bg-danger' },
  { key: 'degraded', label: 'degraded', dot: 'bg-warning' },
  { key: 'ok', label: 'healthy', dot: 'bg-success' },
  { key: 'unknown', label: 'unknown', dot: 'bg-fg-faint' },
]

/** Source health counts as dots, worst first: "● 2 down ● 30 healthy". */
export function HealthSummary({ health, className }: { health: Partial<Record<Health, number>> | undefined; className?: string }) {
  const parts = HEALTH.filter(h => (health?.[h.key] ?? 0) > 0)
  if (!parts.length) return null
  return (
    <span className={cn('flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-fg-muted', className)}>
      {parts.map(h => (
        <span key={h.key} className="inline-flex items-center gap-1.5 tabular-nums">
          <span aria-hidden className={cn('size-1.5 rounded-full', h.dot)} />
          {formatCount(health?.[h.key] ?? 0)} {h.label}
        </span>
      ))}
    </span>
  )
}

/** One product in the products grid: what it holds and how healthy it is. */
export default function ProductCard({ product: p }: { product: Product }) {
  const kinds = kindSummary(p.stats)
  const sources = p.stats?.sources ?? 0
  return (
    <Link
      to={`/products/${encodeURIComponent(p.id)}`}
      className="group flex flex-col gap-3 rounded-card border border-line bg-surface p-4 shadow-sm transition-[box-shadow,border-color] hover:border-line-strong hover:shadow-md focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--focus-ring)]"
    >
      <div className="flex items-start gap-3">
        <span className="flex size-9 shrink-0 items-center justify-center rounded-control border border-line bg-surface-sunken text-fg-muted">
          <Package className="size-4" />
        </span>
        <div className="min-w-0 flex-1">
          <div className="truncate text-sm font-semibold text-fg group-hover:text-accent">{productTitle(p)}</div>
          {p.display_name && <div className="truncate font-mono text-2xs text-fg-muted">{p.name}</div>}
        </div>
      </div>
      {p.description && <p className="line-clamp-2 text-xs text-fg-secondary">{p.description}</p>}
      {Object.keys(p.labels).length > 0 && <LabelList labels={p.labels} max={3} className="max-h-5 overflow-hidden" />}

      <div className="mt-auto flex flex-col gap-2 border-t border-line pt-3">
        {sources === 0 ? (
          <span className="text-xs text-fg-muted">{p.can_edit ? 'Empty: add namespaces, servers or sources to fill it.' : 'No sources you can see yet.'}</span>
        ) : (
          <>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-xs text-fg-secondary tabular-nums">
                {plural(sources, 'source')} · {plural(p.stats?.services ?? 0, 'service')}
              </span>
              <span className="flex items-center gap-2">
                {kinds.slice(0, 5).map(k => (
                  <Tooltip key={k.kind} content={`${formatCount(k.count)} × ${k.label}`}>
                    <span className="inline-flex items-center gap-1 text-2xs text-fg-muted tabular-nums">
                      <ProviderIcon provider={k.kind} className="size-3.5" />
                      {formatCount(k.count)}
                    </span>
                  </Tooltip>
                ))}
              </span>
            </div>
            <HealthSummary health={p.stats?.health} />
          </>
        )}
      </div>
    </Link>
  )
}
