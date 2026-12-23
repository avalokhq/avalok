// Product helpers shared by the products pages, the rule editor and the source finder.
import type { Health, Product, ProductRule, ProductStats, SourceKind } from './types'
import { sourceKindName } from './providers'
import { selectorText } from '../components/admin/selector'

/** Pseudo label key that groups the catalog by product (`/services/groups?by=…`). */
export const GROUP_BY_PRODUCT = 'avalok.io/product'

export const productTitle = (p: Pick<Product, 'name' | 'display_name'>) => p.display_name || p.name

/** How a label key reads in the UI ("avalok.io/product" → "product"). */
export const groupKeyLabel = (key: string) => (key === GROUP_BY_PRODUCT ? 'product' : key)

/** One-line description of what a rule adds. `hidden` when you can't see its target. */
export function describeRule(r: ProductRule): { kind: string; title: string; detail?: string; mono?: boolean; hidden?: boolean } {
  const name = r.target_name || ''
  switch (r.kind) {
    case 'namespace':
      return { kind: 'Namespace', title: r.namespace ?? '', detail: name ? `in ${name}` : undefined, mono: true }
    case 'connection':
      return { kind: 'Whole connection', title: name || 'A connection', hidden: !name }
    case 'agent':
      return { kind: 'Whole agent', title: name || 'An agent', hidden: !name }
    case 'service':
      return { kind: 'Service', title: name || "A service you can't see", hidden: !name }
    case 'source':
      return { kind: 'Source', title: name || "A source you can't see", hidden: !name }
    case 'labels':
      return { kind: 'Label rule', title: selectorText(r.selector), mono: true }
  }
}

/** The fields the API needs to store a rule (drops read-only ones). */
export function ruleInput(r: ProductRule): ProductRule {
  const { id, kind, connection_id, agent_id, service_id, source_id, namespace, selector, note } = r
  return { id, kind, connection_id, agent_id, service_id, source_id, namespace, selector, note }
}

/** "12 Kubernetes workloads · 2 Object storage" ordered by count. */
export function kindSummary(stats: ProductStats | undefined): { kind: SourceKind; count: number; label: string }[] {
  if (!stats) return []
  return (Object.entries(stats.kinds) as [SourceKind, number][])
    .filter(([, n]) => n > 0)
    .sort((a, b) => b[1] - a[1])
    .map(([kind, count]) => ({ kind, count, label: sourceKindName(kind) }))
}

/**
 * A product's overall health from its sources, rolled up like a service's: down when every
 * source is down, degraded when some are down or degraded, healthy when all are healthy.
 */
export function productHealth(p: Pick<Product, 'stats'>): Health {
  const total = p.stats?.sources ?? 0
  const h = p.stats?.health ?? {}
  const down = h.down ?? 0
  if (total === 0) return 'unknown'
  if (down === total) return 'down'
  if (down + (h.degraded ?? 0) > 0) return 'degraded'
  if ((h.ok ?? 0) === total) return 'ok'
  return 'unknown'
}
