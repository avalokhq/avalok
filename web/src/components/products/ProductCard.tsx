import { Link, useNavigate } from 'react-router-dom'
import { Package, Radio } from 'lucide-react'
import ButtonLink from '../ui/ButtonLink'
import HealthBadge from '../ui/HealthBadge'
import ProviderIcon from '../ui/ProviderIcon'
import Tooltip from '../ui/Tooltip'
import LabelList from '../ui/LabelList'
import { formatCount, plural } from '../../lib/format'
import { kindSummary, productHealth, productTitle } from '../../lib/products'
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

/** Live tail of every source in the product you can read; always visible, disabled when empty. */
export function ProductTailButton({ product: p }: { product: Product }) {
  const disabled = (p.stats?.sources ?? 0) === 0
  const btn = (
    <ButtonLink
      to={`/tail?product=${encodeURIComponent(p.id)}`}
      size="sm"
      variant="subtle"
      leftIcon={<Radio />}
      disabled={disabled}
      onClick={e => e.stopPropagation()}
      aria-label={`Live tail ${productTitle(p)}`}
    >
      Tail
    </ButtonLink>
  )
  return disabled ? <Tooltip content="No sources you can see in this product yet">{btn}</Tooltip> : btn
}

/** One product in the products grid: what it holds and how healthy it is. */
export default function ProductCard({ product: p, onLabel }: { product: Product; onLabel?: (key: string, value: string) => void }) {
  const navigate = useNavigate()
  const kinds = kindSummary(p.stats)
  const sources = p.stats?.sources ?? 0
  const to = `/products/${encodeURIComponent(p.id)}`
  return (
    <div
      role="listitem"
      onClick={() => navigate(to)}
      className="flex min-w-0 cursor-pointer flex-col gap-3 rounded-card border border-line bg-surface p-4 shadow-sm transition-[box-shadow,border-color] hover:border-line-strong hover:shadow-md"
    >
      <div className="flex items-start gap-3">
        <span className="flex size-9 shrink-0 items-center justify-center rounded-control border border-line bg-surface-sunken text-fg-muted">
          <Package className="size-4" />
        </span>
        <div className="min-w-0 flex-1">
          <Link to={to} onClick={e => e.stopPropagation()} className="block truncate text-sm font-semibold text-fg hover:text-accent">
            {productTitle(p)}
          </Link>
          {p.display_name && <div className="truncate font-mono text-2xs text-fg-muted">{p.name}</div>}
        </div>
        <HealthBadge status={{ health: productHealth(p) }} size="sm" />
      </div>
      {p.description && <p className="line-clamp-2 text-xs text-fg-secondary">{p.description}</p>}
      {Object.keys(p.labels).length > 0 && <LabelList labels={p.labels} max={3} onSelect={onLabel} className="max-h-5 overflow-hidden" />}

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
          </>
        )}
        <div className="flex items-center justify-between gap-2">
          <HealthSummary health={p.stats?.health} />
          <span className="ml-auto"><ProductTailButton product={p} /></span>
        </div>
      </div>
    </div>
  )
}
