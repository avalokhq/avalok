// Product → Access: who can see this product and through which grant. Owners give viewer access
// here; administrators can also make owners.
import { useState } from 'react'
import { KeyRound, Pencil, Plus, Trash2 } from 'lucide-react'
import { api, errorMessage } from '../../lib/api'
import { productTitle } from '../../lib/products'
import { invalidate, useQuery } from '../../lib/query'
import type { AccessGrantView, Product, ProductAccessEntry } from '../../lib/types'
import { ErrorAlert } from '../forms/QueryState'
import Badge from '../ui/Badge'
import Button from '../ui/Button'
import { ActionMenu } from '../ui/Dropdown'
import EmptyState from '../ui/EmptyState'
import { useConfirm, useToast } from '../ui/feedbackContext'
import Skeleton from '../ui/Skeleton'
import { ExpiryNote, GrantWhat, GrantWho, LevelBadge } from '../admin/GrantBits'
import GrantEditor from '../admin/GrantEditor'
import { RoleHelpButton } from '../admin/RoleTable'

const toView = (e: ProductAccessEntry, product: Product): AccessGrantView => ({
  ...e.grant,
  teams: e.teams,
  users: e.users,
  products: [{ id: product.id, name: productTitle(product) }],
  can_change: e.can_change,
})

export default function AccessPanel({ product, canManage }: { product: Product; canManage: boolean }) {
  const toast = useToast()
  const confirm = useConfirm()
  const { data, error, loading, refetch } = useQuery(['product-access', product.id], () => api.productAccess(product.id))
  const [editing, setEditing] = useState<AccessGrantView | 'new' | null>(null)
  const entries = data?.items ?? []
  const owners = entries.filter(e => e.effective && e.level === 'owner')

  async function remove(e: ProductAccessEntry) {
    const g = e.grant
    const others = g.scope === 'products' ? g.product_ids.filter(id => id !== product.id) : []
    const onlyHere = g.scope === 'products' && others.length > 0
    if (!(await confirm({
      title: onlyHere ? `Remove ${productTitle(product)} from this grant?` : 'Remove this access grant?',
      description: onlyHere
        ? `The grant keeps covering its other ${others.length === 1 ? 'product' : `${others.length} products`}. Its teams and people lose access to ${productTitle(product)} unless another grant covers them.`
        : 'Its teams and people lose this access unless another grant covers them. Open live tails close within seconds.',
      confirmLabel: 'Remove',
      danger: true,
    }))) return
    try {
      if (onlyHere) {
        await api.updateAccessGrant(g.id, {
          level: g.level, scope: g.scope, product_ids: others, team_ids: g.team_ids, user_ids: g.user_ids,
          expires_at: g.expires_at ?? null, note: g.note ?? '',
        })
      } else {
        await api.deleteAccessGrant(g.id)
      }
      invalidate('access-grants', 'product-access', 'products', 'users', 'me')
      toast.success('Access removed')
    } catch (err) {
      toast.error("Couldn't remove the access", errorMessage(err))
    }
  }

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 className="text-base font-semibold text-fg">Who has access</h2>
          <p className="mt-0.5 text-sm text-fg-muted">
            Access grants that cover {productTitle(product)}, by its labels, by picking it, or as all products. Administrators and auditors always have access.
          </p>
        </div>
        <div className="flex items-center gap-2">
          <RoleHelpButton />
          {canManage && <Button leftIcon={<Plus className="size-4" />} onClick={() => setEditing('new')}>Give access</Button>}
        </div>
      </div>

      {!loading && !error && owners.length === 0 && (
        <p className="text-xs text-warning">Nobody owns this product. Only administrators can give access to it.</p>
      )}

      {error != null && !data ? (
        <ErrorAlert error={error} onRetry={refetch} title="Couldn't load who has access" />
      ) : loading && !data ? (
        <div className="flex flex-col gap-2" aria-busy>
          <Skeleton className="h-14 rounded-card" />
          <Skeleton className="h-14 rounded-card" />
        </div>
      ) : entries.length === 0 ? (
        <EmptyState
          compact
          icon={<KeyRound />}
          title="Nobody has access yet"
          description="Give teams or people access to let them tail, read and search this product's logs."
          action={canManage && <Button size="sm" leftIcon={<Plus className="size-4" />} onClick={() => setEditing('new')}>Give access</Button>}
        />
      ) : (
        <ul className="divide-y divide-line rounded-card border border-line bg-surface shadow-xs">
          {entries.map(e => (
            <li key={e.grant_id} className="flex flex-wrap items-center gap-3 px-4 py-3">
              <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                <GrantWho teams={e.teams} users={e.users} />
                <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                  <GrantWhat grant={e.grant} products={[{ id: product.id, name: productTitle(product) }]} />
                  <ExpiryNote at={e.grant.expires_at} />
                  {e.grant.note && <span className="truncate text-xs text-fg-muted">{e.grant.note}</span>}
                </div>
              </div>
              {!e.effective && <Badge tone="warning" title="Made by an owner who no longer owns this product">Not in effect</Badge>}
              <LevelBadge level={e.level} />
              {canManage && e.can_change ? (
                <ActionMenu
                  label="Actions for this access"
                  items={[
                    { label: 'Edit grant', icon: <Pencil />, onClick: () => setEditing(toView(e, product)) },
                    { separator: true },
                    { label: 'Remove', icon: <Trash2 />, danger: true, onClick: () => void remove(e) },
                  ]}
                />
              ) : <span className="w-8" aria-hidden />}
            </li>
          ))}
        </ul>
      )}

      {editing && (
        <GrantEditor
          grant={editing === 'new' ? undefined : editing}
          product={editing === 'new' ? product : undefined}
          onClose={() => setEditing(null)}
        />
      )}
    </div>
  )
}
