import { useCallback, useRef } from 'react'
import { Boxes, Plus, SearchX } from 'lucide-react'
import PageHeader from '../components/ui/PageHeader'
import EmptyState from '../components/ui/EmptyState'
import ButtonLink from '../components/ui/ButtonLink'
import Button from '../components/ui/Button'
import Skeleton from '../components/ui/Skeleton'
import { ErrorAlert } from '../components/forms/QueryState'
import CatalogToolbar from '../components/catalog/CatalogToolbar'
import ServiceList from '../components/catalog/ServiceList'
import GettingStarted from '../components/catalog/GettingStarted'
import GroupedCatalog from '../components/catalog/GroupedCatalog'
import { api } from '../lib/api'
import { useInfiniteList } from '../lib/query'
import { useCatalogFilters, toggleLabel } from '../lib/catalogFilters'
import { useLayoutToggle } from '../lib/useLayoutToggle'
import { useCapabilities } from '../lib/session'
import { formatCount } from '../lib/format'

const PAGE_SIZE = 100

/** Service catalog: everything the signed-in user can see, searchable and filterable on the server. */
export default function CatalogPage() {
  const caps = useCapabilities()
  const { filters, set, active } = useCatalogFilters()
  const { layout, changeLayout } = useLayoutToggle('avalok-catalog-layout')
  const scrollRef = useRef<HTMLDivElement>(null)

  const grouped = !!filters.group
  // The grouped view loads its own lists per group.
  const list = useInfiniteList(
    grouped ? null : ['services', filters],
    cursor => api.listServices({
      q: filters.q || undefined,
      label: filters.labels.length ? filters.labels : undefined,
      health: filters.health || undefined,
      sort: filters.sort,
      limit: PAGE_SIZE,
      cursor,
    }),
  )

  const onLabel = useCallback(
    (k: string, v: string) => set({ labels: toggleLabel(filters.labels, k, v) }),
    [set, filters.labels],
  )
  const clearAll = () => set({ q: '', labels: [], health: '' })

  const emptyCatalog = !grouped && !list.loading && !list.error && list.items.length === 0 && !active

  return (
    <div ref={scrollRef} className="relative flex-1 overflow-auto">
      <div className="px-6 py-8 lg:px-10">
        <PageHeader
          eyebrow="Catalog"
          title="Services"
          description="Every service you have access to, with its log sources. Open one to tail it live or browse its files."
          actions={caps.canCreateServices && caps.admin ? (
            <ButtonLink to="/fleet?tab=connections" leftIcon={<Plus />}>Add connection</ButtonLink>
          ) : undefined}
        />

        <GettingStarted />

        {!emptyCatalog && (
          <div className="mb-4">
            <CatalogToolbar filters={filters} onChange={set} layout={layout} onLayoutChange={changeLayout} />
          </div>
        )}

        {grouped && <GroupedCatalog filters={filters} layout={layout} scrollRef={scrollRef} onLabel={onLabel} />}

        {!grouped && !emptyCatalog && !list.loading && !list.error && (
          <div className="mb-2 text-xs text-fg-muted" aria-live="polite">
            {formatCount(list.total)} {list.total === 1 ? 'service' : 'services'}
            {active && ' match these filters'}
          </div>
        )}

        {list.error != null && list.items.length === 0 && (
          <ErrorAlert error={list.error} onRetry={list.refetch} title="Couldn't load services" />
        )}

        {list.loading && <CatalogSkeleton layout={layout} />}

        {emptyCatalog && (
          caps.admin ? (
            <EmptyState
              icon={<Boxes />}
              title="Your catalog is empty"
              description="Services appear here once Avalok can see something: connect a Kubernetes cluster or a storage account, or enroll agents on your servers."
              action={
                <div className="flex flex-wrap justify-center gap-2">
                  <ButtonLink to="/fleet?tab=connections" variant="primary" leftIcon={<Plus />}>Add a connection</ButtonLink>
                  <ButtonLink to="/fleet?tab=agents&enroll=1">Enroll agents</ButtonLink>
                </div>
              }
            />
          ) : (
            <EmptyState
              icon={<Boxes />}
              title="Nothing to show yet"
              description="Your teams don't match any services yet. Ask an Avalok admin to check your team's access policies."
              action={<ButtonLink to="/profile">See your teams</ButtonLink>}
            />
          )
        )}

        {!grouped && !list.loading && !list.error && list.items.length === 0 && active && (
          <EmptyState
            icon={<SearchX />}
            tone="neutral"
            title="No services match"
            description="Try a shorter search, or remove a label or health filter."
            action={<Button onClick={clearAll}>Clear filters</Button>}
          />
        )}

        {list.items.length > 0 && (
          <ServiceList
            items={list.items}
            layout={layout}
            scrollRef={scrollRef}
            hasMore={list.hasMore && !list.error}
            loadingMore={list.loadingMore}
            loadMore={list.loadMore}
            onLabel={onLabel}
          />
        )}

        {list.error != null && list.items.length > 0 && (
          <ErrorAlert error={list.error} onRetry={list.loadMore} title="Couldn't load more services" className="mt-3" />
        )}
      </div>
    </div>
  )
}

function CatalogSkeleton({ layout }: { layout: 'list' | 'grid' }) {
  if (layout === 'grid') {
    return (
      <div className="grid grid-cols-[repeat(auto-fill,minmax(300px,1fr))] gap-3">
        {Array.from({ length: 9 }, (_, i) => <Skeleton.Card key={i} />)}
      </div>
    )
  }
  return (
    <div className="overflow-hidden rounded-card border border-line bg-surface shadow-sm">
      {Array.from({ length: 10 }, (_, i) => (
        <div key={i} className="flex h-15 items-center gap-6 border-b border-line px-4">
          <div className="flex-1 space-y-2"><Skeleton.Line width="w-1/3" /><Skeleton.Line width="w-1/2" className="h-2.5" /></div>
          <Skeleton.Line width="w-40" />
          <Skeleton.Line width="w-16" />
          <Skeleton.Line width="w-10" />
        </div>
      ))}
    </div>
  )
}
