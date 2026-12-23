// Access grants on the client: the same matching rules as the server (internal/authz), used for
// previews such as "who gains or loses access if these product labels change". The server
// stays the authority; nothing here grants anything.
import type { AccessGrant, AccessGrantView, Labels, Product, Selector } from './types'

function globMatch(pattern: string, s: string): boolean {
  const re = pattern.replace(/[.+^${}()|[\]\\]/g, '\\$&').replace(/\*/g, '.*').replace(/\?/g, '.')
  return new RegExp(`^${re}$`, 's').test(s)
}

/** True when labels satisfy every condition of the selector (authz.Match). */
export function selectorMatches(sel: Selector, labels: Labels): boolean {
  for (const [k, v] of Object.entries(sel.match_labels ?? {})) {
    if (labels[k] !== v) return false
  }
  for (const r of sel.match_expressions ?? []) {
    const has = Object.prototype.hasOwnProperty.call(labels, r.key)
    const v = labels[r.key]
    const values = r.values ?? []
    switch (r.operator) {
      case 'In': if (!has || !values.includes(v)) return false; break
      case 'NotIn': if (has && values.includes(v)) return false; break
      case 'Exists': if (!has) return false; break
      case 'DoesNotExist': if (has) return false; break
      case 'Glob': if (!has || !values.some(p => globMatch(p, v))) return false; break
      default: return false
    }
  }
  return true
}

export function selectorEmpty(sel: Selector | undefined): boolean {
  return !sel || (Object.keys(sel.match_labels ?? {}).length === 0 && (sel.match_expressions ?? []).length === 0)
}

/** True when the grant covers a product with this id and these labels (authz.GrantMatches). */
export function grantMatches(g: Pick<AccessGrant, 'scope' | 'selector' | 'product_ids'>, product: { id: string; labels: Labels }): boolean {
  switch (g.scope) {
    case 'all': return true
    case 'products': return (g.product_ids ?? []).includes(product.id)
    case 'selector': return !selectorEmpty(g.selector) && selectorMatches(g.selector!, product.labels)
    default: return false
  }
}

export function grantExpired(g: Pick<AccessGrant, 'expires_at'>, now = Date.now()): boolean {
  return !!g.expires_at && new Date(g.expires_at).getTime() <= now
}

/** Grants that start or stop covering a product when its labels change. */
export function labelChangeEffect(grants: AccessGrantView[], product: Pick<Product, 'id' | 'labels'>, next: Labels) {
  const live = grants.filter(g => g.scope === 'selector' && !grantExpired(g))
  const before = live.filter(g => grantMatches(g, product))
  const after = live.filter(g => grantMatches(g, { id: product.id, labels: next }))
  const had = new Set(before.map(g => g.id))
  const has = new Set(after.map(g => g.id))
  return {
    gained: after.filter(g => !had.has(g.id)),
    lost: before.filter(g => !has.has(g.id)),
  }
}

/** "Payments, Jo Smith and 2 more": who a grant reaches. */
export function grantWho(g: Pick<AccessGrantView, 'teams' | 'users'>, max = 2): string {
  const names = [...g.teams.map(t => t.name), ...g.users.map(u => u.name || u.email)]
  if (names.length === 0) return 'nobody'
  if (names.length <= max) return names.join(' and ')
  return `${names.slice(0, max).join(', ')} and ${names.length - max} more`
}

/** Label keys and values in use across products, for autocomplete (never preset). */
export function productLabelKeys(products: Pick<Product, 'labels'>[]): Record<string, string[]> {
  const out: Record<string, Set<string>> = {}
  for (const p of products) {
    for (const [k, v] of Object.entries(p.labels ?? {})) (out[k] ??= new Set()).add(v)
  }
  return Object.fromEntries(Object.entries(out).map(([k, v]) => [k, [...v].sort()]))
}
