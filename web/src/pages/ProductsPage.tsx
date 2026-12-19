import { useMemo, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { Package, Plus, SearchX } from 'lucide-react'
import Page from '../components/Layout/Page'
import PageHeader from '../components/ui/PageHeader'
import Button from '../components/ui/Button'
import EmptyState from '../components/ui/EmptyState'
import Skeleton from '../components/ui/Skeleton'
import { SearchInput } from '../components/ui/Input'
import { ErrorAlert } from '../components/forms/QueryState'
import ProductCard from '../components/products/ProductCard'
import NewProductDialog from '../components/products/NewProductDialog'
import { api } from '../lib/api'
import { useQuery } from '../lib/query'
import { useCapabilities } from '../lib/session'
import { plural } from '../lib/format'

/** Products: named containers of sources from any cluster, server, storage or Windows host. */
export default function ProductsPage() {
  const caps = useCapabilities()
  const navigate = useNavigate()
  const [q, setQ] = useState('')
  const [creating, setCreating] = useState(false)
  const list = useQuery(['products'], () => api.listProducts())

  const items = useMemo(() => {
    const needle = q.trim().toLowerCase()
    const all = list.data?.items ?? []
    if (!needle) return all
    return all.filter(p => [p.name, p.display_name, p.description].some(v => v?.toLowerCase().includes(needle)))
  }, [list.data, q])

  const total = list.data?.items.length ?? 0

  return (
    <Page>
      <PageHeader
        title="Products"
        description="Everything one product runs on, in one place: namespaces from any cluster, servers, storage and Windows hosts. A shared piece, like an auth gateway, can be in several products."
        actions={caps.admin && <Button leftIcon={<Plus />} onClick={() => setCreating(true)}>New product</Button>}
      />

      {total > 6 && (
        <div className="mb-4 flex items-center gap-3">
          <SearchInput value={q} onChange={setQ} placeholder="Search products…" wrapperClassName="w-full max-w-md" aria-label="Search products" />
          <span className="text-xs text-fg-muted">{plural(items.length, 'product')}</span>
        </div>
      )}

      {list.error != null && !list.data && <ErrorAlert error={list.error} onRetry={list.refetch} title="Couldn't load products" />}

      {list.loading && (
        <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4" aria-hidden>
          {Array.from({ length: 6 }, (_, i) => <Skeleton key={i} className="h-44 w-full !rounded-card" />)}
        </div>
      )}

      {list.data && total === 0 && (
        <EmptyState
          icon={<Package />}
          title={caps.admin ? 'No products yet' : 'No products for you yet'}
          description={caps.admin
            ? 'Create a product, then add what it runs on: a namespace, a whole cluster or server, a service or single sources. One piece can be in several products.'
            : "Products appear here once one contains sources you can see. Ask an administrator to create one or add your team as an owner."}
          action={caps.admin ? <Button leftIcon={<Plus />} onClick={() => setCreating(true)}>New product</Button> : undefined}
        />
      )}

      {list.data && total > 0 && items.length === 0 && (
        <EmptyState compact icon={<SearchX />} tone="neutral" title="No products match" description={`Nothing matches "${q.trim()}".`}
          action={<Button variant="secondary" size="sm" onClick={() => setQ('')}>Clear search</Button>} />
      )}

      {items.length > 0 && (
        <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
          {items.map(p => <ProductCard key={p.id} product={p} />)}
        </div>
      )}

      {creating && (
        <NewProductDialog
          onClose={() => setCreating(false)}
          onCreated={p => { setCreating(false); navigate(`/products/${encodeURIComponent(p.id)}?tab=contents`) }}
        />
      )}
    </Page>
  )
}
