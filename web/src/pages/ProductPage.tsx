import { Link, useParams } from 'react-router-dom'
import { Package, FolderOpen, Info, KeyRound, Layers, ListTree, Radio } from 'lucide-react'
import Page from '../components/Layout/Page'
import PageHeader from '../components/ui/PageHeader'
import Tabs from '../components/ui/Tabs'
import ButtonLink from '../components/ui/ButtonLink'
import LabelList from '../components/ui/LabelList'
import Skeleton from '../components/ui/Skeleton'
import { ErrorAlert } from '../components/forms/QueryState'
import SourcesTab from '../components/service/SourcesTab'
import RulesPanel from '../components/products/RulesPanel'
import AboutPanel from '../components/products/AboutPanel'
import AccessPanel from '../components/products/AccessPanel'
import { HealthSummary } from '../components/products/ProductCard'
import NotFoundPage from './NotFoundPage'
import { api, ApiError } from '../lib/api'
import { invalidate, setQueryData, useInfiniteList, useQuery } from '../lib/query'
import { useTabParam } from '../lib/useTabParam'
import { isBrowsable } from '../lib/providers'
import { roleAtLeast, useCapabilities } from '../lib/session'
import { plural } from '../lib/format'
import { productTitle, ruleInput } from '../lib/products'
import type { Product, ProductInput, ProductRule } from '../lib/types'

const TABS = ['sources', 'contents', 'access', 'about'] as const

/** One product: its sources from everywhere, what's in it (rules), and its details. */
export default function ProductPage() {
  const { id = '' } = useParams()
  const caps = useCapabilities()
  const [tab, setTab] = useTabParam(TABS)
  const product = useQuery(['product', id], () => api.getProduct(id))
  const sources = useInfiniteList(['sources', { product: id }], cursor => api.listSources({ product: id, sort: 'service', limit: 200, cursor }))

  if (product.error instanceof ApiError && product.error.status === 404) return <NotFoundPage />

  const p = product.data
  const showAccess = !!p && (p.can_manage_access || caps.can('access.read'))
  const readable = sources.items.filter(x => roleAtLeast(x.access, 'read'))
  const firstBrowsable = readable.find(x => isBrowsable(x.kind))

  async function save(body: ProductInput) {
    const updated = await api.updateProduct(id, body)
    setQueryData<Product>(['product', id], () => updated)
    invalidate('products', 'sources', 'services')
  }
  const saveRules = (rules: ProductRule[]) => save({ rules: rules.map(ruleInput) })

  return (
    <Page>
      {product.error != null && !p && <ErrorAlert error={product.error} onRetry={product.refetch} title="Couldn't load this product" />}
      {!p && product.loading && (
        <div className="mb-8 space-y-3">
          <Skeleton.Line width="w-24" />
          <Skeleton className="h-8 w-72 !rounded-control" />
          <Skeleton.Line width="w-96" />
        </div>
      )}
      {p && (
        <PageHeader
          eyebrow={<Link to="/products" className="hover:underline">Products</Link>}
          title={
            <span className="flex flex-wrap items-center gap-3">
              <Package className="size-5 text-fg-muted" aria-hidden />
              {productTitle(p)}
            </span>
          }
          description={
            <span className="flex flex-col gap-1.5">
              {p.description && <span>{p.description}</span>}
              <span className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-fg-muted">
                <span className="tabular-nums">{plural(p.stats?.sources ?? 0, 'source')} · {plural(p.stats?.services ?? 0, 'service')}</span>
                <HealthSummary health={p.stats?.health} />
              </span>
            </span>
          }
          className="!mb-4"
          actions={
            <>
              {firstBrowsable && (
                <ButtonLink to={`/files?source=${encodeURIComponent(firstBrowsable.id)}`} leftIcon={<FolderOpen />}>
                  Browse files
                </ButtonLink>
              )}
              <ButtonLink
                to={`/tail?product=${encodeURIComponent(p.id)}`}
                variant="primary"
                leftIcon={<Radio />}
                disabled={(p.stats?.sources ?? 0) === 0}
              >
                Tail product
              </ButtonLink>
            </>
          }
        />
      )}
      {p && Object.keys(p.labels).length > 0 && <LabelList labels={p.labels} className="mb-6" />}
      {p && (
        <Tabs
          className="mb-6"
          active={tab}
          onChange={t => setTab(t as (typeof TABS)[number])}
          tabs={[
            { id: 'sources', label: 'Sources', icon: Layers, count: sources.loading ? undefined : sources.total },
            { id: 'contents', label: "What's in it", icon: ListTree, count: p.rules.length },
            ...(showAccess ? [{ id: 'access', label: 'Access', icon: KeyRound }] : []),
            { id: 'about', label: 'About', icon: Info },
          ]}
        />
      )}
      {p && tab === 'sources' && (
        <SourcesTab
          owner={p}
          list={sources}
          showService
          emptyDescription={p.rules.length
            ? "None of this product's sources are visible to you."
            : "This product is empty. Open \"What's in it\" to add namespaces, servers, storage or single sources."}
        />
      )}
      {p && tab === 'contents' && <RulesPanel product={p} saveRules={saveRules} />}
      {p && tab === 'access' && showAccess && <AccessPanel product={p} canManage={p.can_manage_access} />}
      {p && tab === 'about' && <AboutPanel product={p} save={save} />}
    </Page>
  )
}
