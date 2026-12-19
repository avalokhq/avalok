import { useState } from 'react'
import { ChevronRight, FolderTree } from 'lucide-react'
import { api } from '../../lib/api'
import { useInfiniteList, useQuery } from '../../lib/query'
import { formatCount, plural } from '../../lib/format'
import type { CatalogFilters } from '../../lib/catalogFilters'
import type { ServiceGroup } from '../../lib/types'
import { cn } from '../../lib/cn'
import Skeleton from '../ui/Skeleton'
import EmptyState from '../ui/EmptyState'
import { ErrorAlert } from '../forms/QueryState'
import ServiceList from './ServiceList'
import { GROUP_BY_PRODUCT, groupKeyLabel } from '../../lib/products'

const PAGE_SIZE = 50
/** Open every first-level group when there are only a few. */
const AUTO_OPEN = 3

interface Props {
  filters: CatalogFilters
  layout: 'list' | 'grid'
  scrollRef: React.RefObject<HTMLDivElement | null>
  onLabel: (key: string, value: string) => void
}

/**
 * The catalog grouped by one or two labels, e.g. product → env → services. Counts come from the
 * server; each group loads its own services when opened, so it scales to large catalogs.
 */
export default function GroupedCatalog({ filters, layout, scrollRef, onLabel }: Props) {
  const base = {
    q: filters.q || undefined,
    label: filters.labels.length ? filters.labels : undefined,
    health: filters.health || undefined,
  }
  const groups = useQuery(
    ['services', 'groups', filters.group, filters.then, base],
    () => api.serviceGroups({ ...base, by: filters.group, then: filters.then || undefined }),
    { staleMs: 30_000 },
  )

  if (groups.error && !groups.data) {
    return <ErrorAlert error={groups.error} onRetry={groups.refetch} title="Couldn't group services" />
  }
  if (groups.loading && !groups.data) {
    return (
      <div aria-hidden className="flex flex-col gap-2">
        {Array.from({ length: 5 }, (_, i) => <Skeleton key={i} className="h-11 rounded-card" />)}
      </div>
    )
  }
  const list = groups.data?.groups ?? []
  if (list.length === 0) {
    return <EmptyState icon={<FolderTree />} tone="neutral" title="No services to group" description="No services match these filters." />
  }

  return (
    <div className="flex flex-col gap-2">
      <div className="text-xs text-fg-muted" aria-live="polite">
        {plural(list.length, 'group')} by <span className={filters.group === GROUP_BY_PRODUCT ? undefined : 'font-mono'}>{groupKeyLabel(filters.group)}</span>{filters.then && <> › <span className="font-mono">{filters.then}</span></>}
      </div>
      {list.map(g => (
        <GroupSection
          key={g.value}
          label={groupKeyLabel(filters.group)}
          group={g}
          defaultOpen={list.length <= AUTO_OPEN}
          path={[`${filters.group}=${g.value}`]}
          then={filters.then}
          filters={filters}
          layout={layout}
          scrollRef={scrollRef}
          onLabel={onLabel}
        />
      ))}
    </div>
  )
}

interface SectionProps extends Omit<Props, 'filters'> {
  filters: CatalogFilters
  label: string
  group: ServiceGroup
  defaultOpen: boolean
  /** group=key=value filters leading to this section. */
  path: string[]
  then?: string
  nested?: boolean
}

function GroupSection({ label, group, defaultOpen, path, then, nested, filters, layout, scrollRef, onLabel }: SectionProps) {
  const [open, setOpen] = useState(defaultOpen)
  const children = then ? group.children ?? [] : []
  const title = group.value || `No ${label}`

  return (
    <section className={cn('rounded-card border border-line', nested ? 'bg-surface' : 'bg-surface-sunken')}>
      <h3>
        <button
          type="button"
          aria-expanded={open}
          onClick={() => setOpen(o => !o)}
          className="flex w-full cursor-pointer items-center gap-2 rounded-card px-3 py-2.5 text-left transition-colors hover:bg-hover"
        >
          <ChevronRight aria-hidden className={cn('size-4 shrink-0 text-fg-muted transition-transform', open && 'rotate-90')} />
          <span className="font-mono text-2xs text-fg-muted">{label}</span>
          <span className={cn('min-w-0 truncate text-sm font-semibold', group.value ? 'text-fg' : 'text-fg-muted italic')}>{title}</span>
          <span className="ml-auto shrink-0 text-xs tabular-nums text-fg-muted">
            {plural(group.count, 'service')}
            {children.length > 0 && ` · ${formatCount(children.length)} ${then}`}
          </span>
        </button>
      </h3>
      {open && (
        <div className="flex flex-col gap-2 px-3 pb-3">
          {children.length > 0 ? (
            children.map(c => (
              <GroupSection
                key={c.value}
                label={then!}
                group={c}
                defaultOpen={children.length === 1}
                path={[...path, `${then}=${c.value}`]}
                nested
                filters={filters}
                layout={layout}
                scrollRef={scrollRef}
                onLabel={onLabel}
              />
            ))
          ) : (
            <GroupServices path={path} filters={filters} layout={layout} scrollRef={scrollRef} onLabel={onLabel} />
          )}
        </div>
      )}
    </section>
  )
}

function GroupServices({ path, filters, layout, scrollRef, onLabel }: { path: string[] } & Props) {
  const list = useInfiniteList(
    ['services', filters, path],
    cursor => api.listServices({
      q: filters.q || undefined,
      label: filters.labels.length ? filters.labels : undefined,
      health: filters.health || undefined,
      sort: filters.sort,
      group: path,
      limit: PAGE_SIZE,
      cursor,
    }),
  )
  if (list.error != null && list.items.length === 0) {
    return <ErrorAlert error={list.error} onRetry={list.refetch} title="Couldn't load services" />
  }
  if (list.loading) {
    return <div aria-hidden className="flex flex-col gap-2">{Array.from({ length: 3 }, (_, i) => <Skeleton.Line key={i} />)}</div>
  }
  if (list.items.length === 0) {
    return <p className="px-1 py-2 text-sm text-fg-muted">No services here any more.</p>
  }
  return (
    <>
      <ServiceList
        items={list.items}
        layout={layout}
        scrollRef={scrollRef}
        hasMore={list.hasMore && !list.error}
        loadingMore={list.loadingMore}
        loadMore={list.loadMore}
        onLabel={onLabel}
      />
      {list.error != null && <ErrorAlert error={list.error} onRetry={list.loadMore} title="Couldn't load more services" />}
    </>
  )
}
