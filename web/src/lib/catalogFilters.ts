// Catalog filters live in the URL (?q=&label=k=v&health=&sort=&group=&then=) so views are shareable.
import { useCallback, useMemo } from 'react'
import { useSearchParams } from 'react-router-dom'
import type { Health } from './types'

export type CatalogSort = 'name' | 'health' | 'updated'

export interface CatalogFilters {
  q: string
  labels: string[]
  health: Health | ''
  sort: CatalogSort
  /** Label key to group services by (e.g. product), and an optional second key (e.g. env). */
  group: string
  then: string
}

const SORTS: CatalogSort[] = ['name', 'health', 'updated']
const HEALTHS: Health[] = ['ok', 'degraded', 'down', 'unknown']

export function useCatalogFilters() {
  const [params, setParams] = useSearchParams()
  const filters = useMemo<CatalogFilters>(() => {
    const sort = params.get('sort') as CatalogSort | null
    const health = params.get('health') as Health | null
    return {
      q: params.get('q') ?? '',
      labels: params.getAll('label').filter(l => l.includes('=')),
      health: health && HEALTHS.includes(health) ? health : '',
      sort: sort && SORTS.includes(sort) ? sort : 'name',
      group: params.get('group') ?? '',
      then: params.get('group') && params.get('then') !== params.get('group') ? params.get('then') ?? '' : '',
    }
  }, [params])

  const set = useCallback((patch: Partial<CatalogFilters>) => {
    setParams(prev => {
      const next = { ...readFilters(prev), ...patch }
      const p = new URLSearchParams()
      if (next.q) p.set('q', next.q)
      for (const l of next.labels) p.append('label', l)
      if (next.health) p.set('health', next.health)
      if (next.sort !== 'name') p.set('sort', next.sort)
      if (next.group) p.set('group', next.group)
      if (next.group && next.then && next.then !== next.group) p.set('then', next.then)
      return p
    }, { replace: true })
  }, [setParams])

  const active = !!(filters.q || filters.labels.length || filters.health)
  return { filters, set, active }
}

function readFilters(p: URLSearchParams): CatalogFilters {
  return {
    q: p.get('q') ?? '',
    labels: p.getAll('label'),
    health: (p.get('health') as Health | null) ?? '',
    sort: (p.get('sort') as CatalogSort | null) ?? 'name',
    group: p.get('group') ?? '',
    then: p.get('then') ?? '',
  }
}

export function toggleLabel(labels: string[], key: string, value: string): string[] {
  const l = `${key}=${value}`
  return labels.includes(l) ? labels.filter(x => x !== l) : [...labels, l]
}
