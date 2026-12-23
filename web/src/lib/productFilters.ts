// Products filters live in the URL (?q=&label=k=v&health=&access=&sort=) like the catalog's, so
// views are shareable. Products are few, so they're filtered in the browser.
import { useCallback, useMemo } from 'react'
import { useSearchParams } from 'react-router-dom'
import type { AccessLevel, Health, Product } from './types'
import { productHealth, productTitle } from './products'

export type ProductSort = 'name' | 'health' | 'sources'

export interface ProductFilters {
  q: string
  labels: string[]
  health: Health | ''
  /** Your level on the product (members and guests). */
  access: AccessLevel | ''
  sort: ProductSort
}

const SORTS: ProductSort[] = ['name', 'health', 'sources']
const HEALTHS: Health[] = ['ok', 'degraded', 'down', 'unknown']
const LEVELS: AccessLevel[] = ['owner', 'viewer']

function read(p: URLSearchParams): ProductFilters {
  const sort = p.get('sort') as ProductSort | null
  const health = p.get('health') as Health | null
  const access = p.get('access') as AccessLevel | null
  return {
    q: p.get('q') ?? '',
    labels: p.getAll('label').filter(l => l.includes('=')),
    health: health && HEALTHS.includes(health) ? health : '',
    access: access && LEVELS.includes(access) ? access : '',
    sort: sort && SORTS.includes(sort) ? sort : 'name',
  }
}

export function useProductFilters() {
  const [params, setParams] = useSearchParams()
  const filters = useMemo(() => read(params), [params])

  const set = useCallback((patch: Partial<ProductFilters>) => {
    setParams(prev => {
      const next = { ...read(prev), ...patch }
      const p = new URLSearchParams()
      if (next.q) p.set('q', next.q)
      for (const l of next.labels) p.append('label', l)
      if (next.health) p.set('health', next.health)
      if (next.access) p.set('access', next.access)
      if (next.sort !== 'name') p.set('sort', next.sort)
      return p
    }, { replace: true })
  }, [setParams])

  const active = !!(filters.q || filters.labels.length || filters.health || filters.access)
  return { filters, set, active }
}

const HEALTH_RANK: Record<Health, number> = { down: 0, degraded: 1, unknown: 2, ok: 3 }

/** Products matching every filter except health (health counts are computed on these). */
export function matchProducts(items: Product[], f: ProductFilters): Product[] {
  const needle = f.q.trim().toLowerCase()
  return items.filter(p => {
    if (needle) {
      const hay = [p.name, p.display_name, p.description, ...Object.entries(p.labels).map(([k, v]) => `${k}=${v}`)]
      if (!hay.some(v => v?.toLowerCase().includes(needle))) return false
    }
    if (f.access && p.access !== f.access) return false
    return f.labels.every(l => {
      const i = l.indexOf('=')
      return p.labels[l.slice(0, i)] === l.slice(i + 1)
    })
  })
}

/** Health filter and sort, applied after matchProducts. */
export function finishProducts(items: Product[], f: ProductFilters): Product[] {
  const out = f.health ? items.filter(p => productHealth(p) === f.health) : items.slice()
  const byName = (a: Product, b: Product) => productTitle(a).localeCompare(productTitle(b))
  switch (f.sort) {
    case 'health':
      return out.sort((a, b) => HEALTH_RANK[productHealth(a)] - HEALTH_RANK[productHealth(b)] || byName(a, b))
    case 'sources':
      return out.sort((a, b) => (b.stats?.sources ?? 0) - (a.stats?.sources ?? 0) || byName(a, b))
    default:
      return out.sort(byName)
  }
}

/** Label keys and values over a set of products, for the label filter. */
export function productLabelKeys(items: Product[]): Record<string, string[]> {
  const out: Record<string, Set<string>> = {}
  for (const p of items) for (const [k, v] of Object.entries(p.labels)) (out[k] ??= new Set()).add(v)
  return Object.fromEntries(Object.entries(out).map(([k, v]) => [k, [...v]]))
}
