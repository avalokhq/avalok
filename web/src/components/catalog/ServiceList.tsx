import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { useVirtualizer } from '@tanstack/react-virtual'
import { Radio, Layers } from 'lucide-react'
import HealthBadge from '../ui/HealthBadge'
import LabelList from '../ui/LabelList'
import ButtonLink from '../ui/ButtonLink'
import { SpinnerIcon } from '../ui/Spinner'
import Tooltip from '../ui/Tooltip'
import { formatRelative, plural } from '../../lib/format'
import type { Service } from '../../lib/types'
import { cn } from '../../lib/cn'

interface Props {
  items: Service[]
  layout: 'list' | 'grid'
  /** The scroll container the list lives in (the page body). */
  scrollRef: React.RefObject<HTMLDivElement | null>
  hasMore: boolean
  loadingMore: boolean
  loadMore: () => void
  onLabel: (key: string, value: string) => void
}

const ROW_H = 60
const CARD_H = 156
const GAP = 12
const MIN_CARD_W = 300
const TABLE_COLS = 'grid-cols-[minmax(0,2.4fr)_minmax(0,2fr)_7.5rem_5.5rem_7rem_5.5rem]'

/** Virtualized service list (table or card grid) that pages in more results as you scroll. */
export default function ServiceList({ items, layout, scrollRef, hasMore, loadingMore, loadMore, onLabel }: Props) {
  const listRef = useRef<HTMLDivElement>(null)
  const [margin, setMargin] = useState(0)
  const [width, setWidth] = useState(0)

  useLayoutEffect(() => {
    const el = listRef.current
    if (!el) return
    const measure = () => {
      setMargin(el.offsetTop)
      setWidth(el.clientWidth)
    }
    measure()
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    if (scrollRef.current?.firstElementChild) ro.observe(scrollRef.current.firstElementChild)
    return () => ro.disconnect()
  }, [scrollRef, layout])

  const cols = layout === 'grid' ? Math.max(1, Math.floor((width + GAP) / (MIN_CARD_W + GAP))) : 1
  const rowCount = Math.ceil(items.length / cols)

  const virtualizer = useVirtualizer({
    count: rowCount,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => (layout === 'grid' ? CARD_H + GAP : ROW_H),
    overscan: 8,
    scrollMargin: margin,
  })
  const virtualRows = virtualizer.getVirtualItems()
  const lastIndex = virtualRows.length ? virtualRows[virtualRows.length - 1].index : -1

  useEffect(() => {
    if (hasMore && !loadingMore && lastIndex >= rowCount - 6) loadMore()
  }, [hasMore, loadingMore, lastIndex, rowCount, loadMore])

  useEffect(() => { virtualizer.measure() }, [layout, cols, virtualizer])

  return (
    <div ref={listRef}>
      {layout === 'list' && (
        <div className="overflow-hidden rounded-card border border-line bg-surface shadow-sm" role="table" aria-label="Services" aria-rowcount={items.length}>
          <div role="row" className={cn('sticky top-0 z-10 grid items-center gap-4 border-b border-line bg-surface-sunken px-4 py-2 text-xs font-medium text-fg-muted', TABLE_COLS)}>
            <span role="columnheader">Service</span>
            <span role="columnheader">Labels</span>
            <span role="columnheader">Health</span>
            <span role="columnheader" className="text-right">Sources</span>
            <span role="columnheader">Updated</span>
            <span role="columnheader" className="sr-only">Actions</span>
          </div>
          <div style={{ height: virtualizer.getTotalSize(), position: 'relative' }}>
            {virtualRows.map(vr => {
              const s = items[vr.index]
              return (
                <div
                  key={s.id}
                  style={{ position: 'absolute', top: 0, left: 0, right: 0, height: ROW_H, transform: `translateY(${vr.start - margin}px)` }}
                >
                  <ServiceRow service={s} onLabel={onLabel} />
                </div>
              )
            })}
          </div>
        </div>
      )}

      {layout === 'grid' && (
        <div style={{ height: virtualizer.getTotalSize(), position: 'relative' }} role="list" aria-label="Services">
          {virtualRows.map(vr => (
            <div
              key={vr.key}
              className="grid gap-3"
              style={{
                position: 'absolute', top: 0, left: 0, right: 0, height: CARD_H,
                transform: `translateY(${vr.start - margin}px)`,
                gridTemplateColumns: `repeat(${cols}, minmax(0, 1fr))`,
              }}
            >
              {items.slice(vr.index * cols, vr.index * cols + cols).map(s => (
                <ServiceCard key={s.id} service={s} onLabel={onLabel} />
              ))}
            </div>
          ))}
        </div>
      )}

      {loadingMore && (
        <div className="flex items-center justify-center gap-2 py-4 text-sm text-fg-muted">
          <SpinnerIcon /> Loading more services…
        </div>
      )}
    </div>
  )
}

function ServiceRow({ service: s, onLabel }: { service: Service; onLabel: Props['onLabel'] }) {
  const navigate = useNavigate()
  return (
    <div
      role="row"
      onClick={() => navigate(`/services/${s.id}`)}
      className={cn('grid h-full cursor-pointer items-center gap-4 border-b border-line px-4 transition-colors hover:bg-hover', TABLE_COLS)}
    >
      <div role="cell" className="min-w-0">
        <Link
          to={`/services/${s.id}`}
          onClick={e => e.stopPropagation()}
          className="block truncate text-sm font-medium text-fg hover:text-accent"
        >
          {s.display_name || s.name}
        </Link>
        <div className="truncate text-xs text-fg-muted">
          {s.display_name ? <span className="font-mono">{s.name}</span> : null}
          {s.display_name && s.description ? ' · ' : null}
          {s.description}
        </div>
      </div>
      <div role="cell" className="min-w-0 overflow-hidden">
        <LabelList labels={s.labels} max={3} onSelect={onLabel} className="flex-nowrap" />
      </div>
      <div role="cell"><HealthBadge status={s.status} size="sm" /></div>
      <div role="cell" className="text-right text-sm tabular-nums text-fg-secondary">{s.source_count.toLocaleString()}</div>
      <div role="cell" className="truncate text-xs text-fg-muted" title={s.updated_at}>{formatRelative(s.updated_at)}</div>
      <div role="cell" className="flex justify-end">
        <TailButton service={s} />
      </div>
    </div>
  )
}

function ServiceCard({ service: s, onLabel }: { service: Service; onLabel: Props['onLabel'] }) {
  const navigate = useNavigate()
  return (
    <div
      role="listitem"
      onClick={() => navigate(`/services/${s.id}`)}
      className="flex min-w-0 cursor-pointer flex-col rounded-card border border-line bg-surface p-4 shadow-sm transition-[box-shadow,border-color] duration-150 hover:border-line-strong hover:shadow-md"
    >
      <div className="flex items-start gap-2">
        <div className="min-w-0 flex-1">
          <Link
            to={`/services/${s.id}`}
            onClick={e => e.stopPropagation()}
            className="block truncate text-sm font-semibold text-fg hover:text-accent"
          >
            {s.display_name || s.name}
          </Link>
          <p className="mt-0.5 line-clamp-2 text-xs text-fg-muted">{s.description || <span className="font-mono">{s.name}</span>}</p>
        </div>
        <HealthBadge status={s.status} size="sm" />
      </div>
      <div className="mt-auto space-y-3 pt-3">
        <LabelList labels={s.labels} max={3} onSelect={onLabel} className="max-h-5 overflow-hidden" />
        <div className="flex items-center justify-between gap-2">
          <span className="flex items-center gap-1.5 text-xs text-fg-muted">
            <Layers className="size-3.5" /> {plural(s.source_count, 'source')}
          </span>
          <TailButton service={s} />
        </div>
      </div>
    </div>
  )
}

function TailButton({ service: s }: { service: Service }) {
  const disabled = s.source_count === 0
  const btn = (
    <ButtonLink
      to={`/tail?service=${encodeURIComponent(s.id)}`}
      size="sm"
      variant="subtle"
      leftIcon={<Radio />}
      disabled={disabled}
      onClick={e => e.stopPropagation()}
      aria-label={`Live tail ${s.display_name || s.name}`}
    >
      Tail
    </ButtonLink>
  )
  return disabled ? <Tooltip content="This service has no log sources yet">{btn}</Tooltip> : btn
}
