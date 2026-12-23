import { Link, useNavigate } from 'react-router-dom'
import HealthBadge from '../ui/HealthBadge'
import LabelList from '../ui/LabelList'
import { ProductTailButton } from './ProductCard'
import { productHealth, productTitle } from '../../lib/products'
import { formatCount } from '../../lib/format'
import type { Product } from '../../lib/types'
import { cn } from '../../lib/cn'

const COLS = 'grid-cols-[minmax(0,2.4fr)_minmax(0,2fr)_7.5rem_5.5rem_5.5rem_5.5rem]'

/** Products as table rows, laid out like the catalog's service list. */
export default function ProductList({ items, onLabel }: { items: Product[]; onLabel: (key: string, value: string) => void }) {
  return (
    <div className="overflow-hidden rounded-card border border-line bg-surface shadow-sm" role="table" aria-label="Products" aria-rowcount={items.length}>
      <div role="row" className={cn('grid items-center gap-4 border-b border-line bg-surface-sunken px-4 py-2 text-xs font-medium text-fg-muted', COLS)}>
        <span role="columnheader">Product</span>
        <span role="columnheader">Labels</span>
        <span role="columnheader">Health</span>
        <span role="columnheader" className="text-right">Sources</span>
        <span role="columnheader" className="text-right">Services</span>
        <span role="columnheader" className="sr-only">Actions</span>
      </div>
      {items.map(p => <ProductRow key={p.id} product={p} onLabel={onLabel} />)}
    </div>
  )
}

function ProductRow({ product: p, onLabel }: { product: Product; onLabel: (key: string, value: string) => void }) {
  const navigate = useNavigate()
  const to = `/products/${encodeURIComponent(p.id)}`
  return (
    <div
      role="row"
      onClick={() => navigate(to)}
      className={cn('grid h-[60px] cursor-pointer items-center gap-4 border-b border-line px-4 transition-colors last:border-b-0 hover:bg-hover', COLS)}
    >
      <div role="cell" className="min-w-0">
        <Link to={to} onClick={e => e.stopPropagation()} className="block truncate text-sm font-medium text-fg hover:text-accent">
          {productTitle(p)}
        </Link>
        <div className="truncate text-xs text-fg-muted">
          {p.display_name ? <span className="font-mono">{p.name}</span> : null}
          {p.display_name && p.description ? ' · ' : null}
          {p.description}
        </div>
      </div>
      <div role="cell" className="min-w-0 overflow-hidden">
        <LabelList labels={p.labels} max={3} onSelect={onLabel} className="flex-nowrap" />
      </div>
      <div role="cell"><HealthBadge status={{ health: productHealth(p) }} size="sm" /></div>
      <div role="cell" className="text-right text-sm tabular-nums text-fg-secondary">{formatCount(p.stats?.sources ?? 0)}</div>
      <div role="cell" className="text-right text-sm tabular-nums text-fg-secondary">{formatCount(p.stats?.services ?? 0)}</div>
      <div role="cell" className="flex justify-end"><ProductTailButton product={p} /></div>
    </div>
  )
}
