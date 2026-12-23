import { useState } from 'react'
import { Package, UsersRound } from 'lucide-react'
import Checkbox from '../ui/Checkbox'
import { SearchInput } from '../ui/Input'
import Skeleton from '../ui/Skeleton'
import { ErrorAlert } from '../forms/QueryState'
import { api, itemsOf } from '../../lib/api'
import { useQuery } from '../../lib/query'
import { productTitle } from '../../lib/products'

interface ListProps {
  items: { id: string; name: string; hint?: string }[]
  value: string[]
  onChange: (ids: string[]) => void
  loading: boolean
  error: unknown
  onRetry: () => void
  icon: React.ReactNode
  empty: string
  what: string
  disabled?: boolean
}

/** A searchable checkbox list (teams, products). */
function CheckList({ items, value, onChange, loading, error, onRetry, icon, empty, what, disabled }: ListProps) {
  const [q, setQ] = useState('')
  if (error != null && items.length === 0) return <ErrorAlert error={error} onRetry={onRetry} title={`Couldn't load ${what}`} />
  if (loading && items.length === 0) return <Skeleton.Line width="w-48" />
  if (items.length === 0) return <p className="text-xs text-fg-muted">{empty}</p>
  const shown = items.filter(i => !q || i.name.toLowerCase().includes(q.toLowerCase()))
  return (
    <div className="space-y-2">
      {items.length > 8 && <SearchInput value={q} onChange={setQ} placeholder={`Filter ${what}…`} aria-label={`Filter ${what}`} />}
      <div className="flex max-h-44 flex-col gap-2 overflow-y-auto rounded-control border border-line bg-surface-sunken p-3">
        {shown.map(i => (
          <Checkbox
            key={i.id}
            disabled={disabled}
            label={<span className="flex items-center gap-1.5">{icon}{i.name}</span>}
            description={i.hint}
            checked={value.includes(i.id)}
            onChange={on => onChange(on ? [...value, i.id] : value.filter(x => x !== i.id))}
          />
        ))}
        {shown.length === 0 && <p className="text-xs text-fg-muted">No {what} match.</p>}
      </div>
    </div>
  )
}

/** A checklist of teams. lookup lists names only (for product owners, who can't read teams). */
export function TeamChecklist({ value, onChange, disabled, lookup }: { value: string[]; onChange: (ids: string[]) => void; disabled?: boolean; lookup?: boolean }) {
  const teams = useQuery(['teams', lookup ? 'names' : 'checklist'], async () =>
    lookup ? (await api.teamNames()).items.map(t => ({ id: t.id, name: t.name, hint: undefined as string | undefined }))
      : itemsOf(await api.listTeams()).map(t => ({ id: t.id, name: t.name, hint: t.description })))
  const items = teams.data ?? []
  return (
    <CheckList
      items={items} value={value} onChange={onChange} disabled={disabled}
      loading={teams.loading} error={teams.error} onRetry={teams.refetch}
      icon={<UsersRound className="size-3.5 text-fg-muted" />} what="teams"
      empty="No teams yet. Administrators create teams under Admin › Teams."
    />
  )
}

/** A checklist of products. owned limits it to products the caller owns. */
export function ProductChecklist({ value, onChange, disabled, owned }: { value: string[]; onChange: (ids: string[]) => void; disabled?: boolean; owned?: boolean }) {
  const products = useQuery(['products', 'all'], () => api.listProducts())
  const items = (products.data?.items ?? []).filter(p => !owned || p.access === 'owner').map(p => ({ id: p.id, name: productTitle(p), hint: p.description }))
  return (
    <CheckList
      items={items} value={value} onChange={onChange} disabled={disabled}
      loading={products.loading} error={products.error} onRetry={products.refetch}
      icon={<Package className="size-3.5 text-fg-muted" />} what="products"
      empty="No products yet."
    />
  )
}
