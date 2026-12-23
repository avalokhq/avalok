import { useCallback, useMemo, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { Package, Plus, SearchX } from 'lucide-react'
import Page from '../components/Layout/Page'
import PageHeader from '../components/ui/PageHeader'
import Button from '../components/ui/Button'
import EmptyState from '../components/ui/EmptyState'
import Skeleton from '../components/ui/Skeleton'
import { ErrorAlert } from '../components/forms/QueryState'
import ProductCard from '../components/products/ProductCard'
import ProductList from '../components/products/ProductList'
import ProductsToolbar from '../components/products/ProductsToolbar'
import NewProductDialog from '../components/products/NewProductDialog'
import { api } from '../lib/api'
import { useQuery } from '../lib/query'
import { useCapabilities } from '../lib/session'
import { useLayoutToggle } from '../lib/useLayoutToggle'
import { toggleLabel } from '../lib/catalogFilters'
import { finishProducts, matchProducts, productLabelKeys, useProductFilters } from '../lib/productFilters'
import { productHealth } from '../lib/products'
import { plural } from '../lib/format'
import type { AccessLevel, Health } from '../lib/types'

/** Products: named containers of sources from any cluster, server, storage or Windows host. */
export default function ProductsPage() {
  const caps = useCapabilities()
  const navigate = useNavigate()
  const [creating, setCreating] = useState(false)
  const { filters, set, active } = useProductFilters()
  const { layout, changeLayout } = useLayoutToggle('avalok-products-layout', 'grid')
  const list = useQuery(['products'], () => api.listProducts())

  const all = useMemo(() => list.data?.items ?? [], [list.data])
  const view = useMemo(() => {
    const matched = matchProducts(all, filters)
    const healthCounts: Partial<Record<Health | '', number>> = { '': matched.length }
    for (const p of matched) {
      const h = productHealth(p)
      healthCounts[h] = (healthCounts[h] ?? 0) + 1
    }
    // Members and guests have a level per product; admins and auditors see every product.
    let accessCounts: Partial<Record<AccessLevel | '', number>> | undefined
    if (all.some(p => p.access)) {
      const any = finishProducts(matchProducts(all, { ...filters, access: '' }), filters)
      accessCounts = { '': any.length }
      for (const p of any) if (p.access) accessCounts[p.access] = (accessCounts[p.access] ?? 0) + 1
    }
    return { items: finishProducts(matched, filters), healthCounts, accessCounts }
  }, [all, filters])
  const labelKeys = useMemo(() => productLabelKeys(all), [all])

  const onLabel = useCallback((k: string, v: string) => set({ labels: toggleLabel(filters.labels, k, v) }), [set, filters.labels])
  const clearAll = () => set({ q: '', labels: [], health: '', access: '' })

  const total = all.length
  const items = view.items

  return (
    <Page>
      <PageHeader
        title="Products"
        description="Everything one product runs on, in one place: namespaces from any cluster, servers, storage and Windows hosts. A shared piece, like an auth gateway, can be in several products."
        actions={caps.admin && <Button leftIcon={<Plus />} onClick={() => setCreating(true)}>New product</Button>}
      />

      {list.error != null && !list.data && <ErrorAlert error={list.error} onRetry={list.refetch} title="Couldn't load products" />}

      {list.loading && (
        <div aria-hidden>
          <Skeleton className="mb-4 h-8 w-full max-w-xl" />
          <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
            {Array.from({ length: 6 }, (_, i) => <Skeleton key={i} className="h-44 w-full !rounded-card" />)}
          </div>
        </div>
      )}

      {list.data && total === 0 && (
        <EmptyState
          icon={<Package />}
          title={caps.admin ? 'No products yet' : 'No products for you yet'}
          description={caps.admin
            ? 'Create a product, then add what it runs on: a namespace, a whole cluster or server, a service or single sources. One piece can be in several products.'
            : "Products appear here once you have access to one. Ask your administrator or a product owner."}
          action={caps.admin ? <Button leftIcon={<Plus />} onClick={() => setCreating(true)}>New product</Button> : undefined}
        />
      )}

      {list.data && total > 0 && (
        <>
          <div className="mb-4">
            <ProductsToolbar
              filters={filters}
              onChange={set}
              layout={layout}
              onLayoutChange={changeLayout}
              labelKeys={labelKeys}
              healthCounts={view.healthCounts}
              accessCounts={view.accessCounts}
            />
          </div>
          <div className="mb-2 text-xs text-fg-muted" aria-live="polite">
            {plural(items.length, 'product')}{active && ' match these filters'}
          </div>
        </>
      )}

      {list.data && total > 0 && items.length === 0 && (
        <EmptyState compact icon={<SearchX />} tone="neutral" title="No products match" description="Try other filters, or clear them."
          action={<Button variant="secondary" size="sm" onClick={clearAll}>Clear filters</Button>} />
      )}

      {items.length > 0 && layout === 'grid' && (
        <div role="list" aria-label="Products" className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
          {items.map(p => <ProductCard key={p.id} product={p} onLabel={onLabel} />)}
        </div>
      )}
      {items.length > 0 && layout === 'list' && <ProductList items={items} onLabel={onLabel} />}

      {creating && (
        <NewProductDialog
          onClose={() => setCreating(false)}
          onCreated={p => { setCreating(false); navigate(`/products/${encodeURIComponent(p.id)}?tab=contents`) }}
        />
      )}
    </Page>
  )
}
