// Admin → Access: every access grant as a sentence (who gets which level on which products),
// plus a warning for products nobody owns.
import { useMemo, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { KeyRound, Pencil, Plus, SearchX, ShieldCheck, Trash2 } from 'lucide-react'
import { api, errorMessage } from '../../lib/api'
import { grantExpired } from '../../lib/access'
import { productTitle } from '../../lib/products'
import { invalidate, useQuery } from '../../lib/query'
import { useCapabilities } from '../../lib/session'
import type { AccessGrantView, AccessLevel } from '../../lib/types'
import { ErrorAlert } from '../forms/QueryState'
import Alert from '../ui/Alert'
import Button from '../ui/Button'
import DataTable, { type Column } from '../ui/DataTable'
import { ActionMenu } from '../ui/Dropdown'
import EmptyState from '../ui/EmptyState'
import { useConfirm, useToast } from '../ui/feedbackContext'
import { SearchInput, Select } from '../ui/Input'
import BuiltInRolesModal from './BuiltInRoles'
import { ExpiryNote, GrantWhat, GrantWho, LevelBadge } from './GrantBits'
import GrantEditor from './GrantEditor'
import { RoleHelpButton } from './RoleTable'
import { selectorText } from './selector'

/** Products no unexpired, administrator-made owner grant covers. */
function useUnowned(grants: AccessGrantView[]) {
  const products = useQuery(['products', 'all'], () => api.listProducts())
  return useMemo(() => {
    if (!products.data) return []
    const owned = new Set(grants.filter(g => g.level === 'owner' && !g.bounded_by && !grantExpired(g)).flatMap(g => g.products.map(p => p.id)))
    return products.data.items.filter(p => !owned.has(p.id))
  }, [products.data, grants])
}

export default function AccessTab() {
  const confirm = useConfirm()
  const toast = useToast()
  const caps = useCapabilities()
  const canManage = caps.admin
  const { data, error, loading, refetch } = useQuery(['access-grants'], () => api.listAccessGrants())
  const grants = useMemo(() => data?.items ?? [], [data])
  const unowned = useUnowned(grants)
  const [q, setQ] = useState('')
  const [level, setLevel] = useState<AccessLevel | ''>('')
  const [picked, setPicked] = useState<AccessGrantView | 'new' | null>(null)
  // ?new=1 (from search) opens a new grant.
  const [params, setParams] = useSearchParams()
  const editing = picked ?? (canManage && params.get('new') === '1' ? 'new' : null)
  function setEditing(v: AccessGrantView | 'new' | null) {
    setPicked(v)
    if (!v && params.has('new')) setParams(p => { const n = new URLSearchParams(p); n.delete('new'); return n }, { replace: true })
  }
  const [showRoles, setShowRoles] = useState(false)

  const shown = useMemo(() => {
    const s = q.trim().toLowerCase()
    return grants.filter(g => {
      if (level && g.level !== level) return false
      if (!s) return true
      const hay = [
        ...g.teams.map(t => t.name), ...g.users.flatMap(u => [u.name, u.email]),
        ...g.products.map(p => p.name), g.scope === 'selector' ? selectorText(g.selector) : '', g.note ?? '',
      ].join('\n').toLowerCase()
      return hay.includes(s)
    })
  }, [grants, q, level])

  async function remove(g: AccessGrantView) {
    if (!(await confirm({
      title: 'Remove this access grant?',
      description: `${g.teams.length + g.users.length === 1 ? 'The team or person it names loses' : 'The teams and people it names lose'} the access it gave on ${g.products.length === 1 ? '1 product' : `${g.products.length} products`}, unless another grant still covers them. Open live tails close within seconds.`,
      confirmLabel: 'Remove grant',
      danger: true,
    }))) return
    try {
      await api.deleteAccessGrant(g.id)
      invalidate('access-grants', 'product-access', 'products', 'users', 'me')
      toast.success('Access grant removed')
    } catch (err) {
      toast.error("Couldn't remove the grant", errorMessage(err))
    }
  }

  const columns: Column<AccessGrantView>[] = [
    {
      key: 'who',
      header: 'Who',
      render: g => (
        <div className="flex min-w-0 flex-col gap-1">
          <GrantWho teams={g.teams} users={g.users} />
          {g.note && <span className="truncate text-xs text-fg-muted">{g.note}</span>}
        </div>
      ),
    },
    { key: 'level', header: 'Gets', sortValue: g => (g.level === 'owner' ? 0 : 1), render: g => <LevelBadge level={g.level} /> },
    { key: 'what', header: 'On', render: g => <GrantWhat grant={g} products={g.products} /> },
    {
      key: 'products',
      header: 'Products today',
      numeric: true,
      sortValue: g => g.products.length,
      render: g => <span className="tabular-nums" title={g.products.map(p => p.name).join('\n')}>{g.products.length}</span>,
    },
    {
      key: 'state',
      header: 'Ends',
      sortValue: g => g.expires_at ?? '9999',
      render: g => (
        <div className="flex flex-col gap-0.5">
          {g.expires_at ? <ExpiryNote at={g.expires_at} /> : <span className="text-xs text-fg-faint">Never</span>}
          {g.bounded_by && <span className="text-2xs text-fg-muted">Made by an owner</span>}
        </div>
      ),
    },
    ...(!canManage ? [] : [{
      key: 'actions',
      header: <span className="sr-only">Actions</span>,
      className: 'w-12',
      render: (g: AccessGrantView) => (
        <ActionMenu
          label="Actions for this grant"
          items={[
            { label: 'Edit', icon: <Pencil />, onClick: () => setEditing(g) },
            { separator: true },
            { label: 'Remove', icon: <Trash2 />, danger: true, onClick: () => void remove(g) },
          ]}
        />
      ),
    } satisfies Column<AccessGrantView>]),
  ]

  return (
    <div className="flex flex-col gap-4">
      {!loading && !error && unowned.length > 0 && (
        <Alert tone="warning" title={unowned.length === 1 ? '1 product has no owner' : `${unowned.length} products have no owner`}>
          Nobody but administrators can give access to {unowned.slice(0, 5).map(productTitle).join(', ')}{unowned.length > 5 ? ` and ${unowned.length - 5} more` : ''}.
          {canManage && ' Give a team or person owner access with a grant.'}
        </Alert>
      )}

      <div className="flex flex-wrap items-center gap-2">
        <SearchInput value={q} onChange={setQ} placeholder="Filter by team, person, product or label…" wrapperClassName="w-full sm:w-80" aria-label="Filter grants" />
        <Select value={level} onChange={e => setLevel(e.target.value as AccessLevel | '')} aria-label="Level" className="w-36">
          <option value="">Any level</option>
          <option value="owner">Owner</option>
          <option value="viewer">Viewer</option>
        </Select>
        <div className="ml-auto flex items-center gap-2">
          <Button variant="ghost" size="sm" leftIcon={<ShieldCheck className="size-4" />} onClick={() => setShowRoles(true)}>Built-in roles</Button>
          <RoleHelpButton />
          {canManage && <Button leftIcon={<Plus className="size-4" />} onClick={() => setEditing('new')}>Give access</Button>}
        </div>
      </div>

      {error ? (
        <ErrorAlert error={error} onRetry={refetch} title="Couldn't load access grants" />
      ) : (
        <DataTable
          columns={columns}
          data={shown}
          keyFn={g => g.id}
          loading={loading}
          initialSort={{ key: 'level', dir: 'asc' }}
          onRowClick={canManage ? g => setEditing(g) : undefined}
          rowLabel={() => 'Edit this grant'}
          empty={grants.length > 0 ? (
            <EmptyState
              compact
              tone="neutral"
              icon={<SearchX />}
              title="No grants match"
              action={<Button size="sm" variant="secondary" onClick={() => { setQ(''); setLevel('') }}>Clear filters</Button>}
            />
          ) : (
            <EmptyState
              compact
              icon={<KeyRound />}
              title="No access grants yet"
              description="Only administrators and auditors see logs until you give access. A grant gives teams or people owner or viewer access to the products whose labels match."
              action={canManage ? <Button size="sm" leftIcon={<Plus className="size-4" />} onClick={() => setEditing('new')}>Give access</Button> : undefined}
            />
          )}
        />
      )}

      {editing && <GrantEditor grant={editing === 'new' ? undefined : editing} onClose={() => setEditing(null)} />}
      {showRoles && <BuiltInRolesModal onClose={() => setShowRoles(false)} />}
    </div>
  )
}
