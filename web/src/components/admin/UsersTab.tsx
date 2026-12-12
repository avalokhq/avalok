import { useState } from 'react'
import { KeyRound, SearchX, Users } from 'lucide-react'
import { api } from '../../lib/api'
import { formatDateTime, formatRelative, plural } from '../../lib/format'
import { useInfiniteList } from '../../lib/query'
import type { User } from '../../lib/types'
import { useDebouncedValue } from '../../lib/useDebouncedValue'
import { ErrorAlert } from '../forms/QueryState'
import Badge from '../ui/Badge'
import Button from '../ui/Button'
import DataTable, { type Column } from '../ui/DataTable'
import EmptyState from '../ui/EmptyState'
import { SearchInput } from '../ui/Input'
import SegmentedControl from '../ui/SegmentedControl'
import { SpinnerIcon } from '../ui/Spinner'
import type { AdminTab } from './adminHelpers'
import UserDrawer from './UserDrawer'
import { Chips, SignInBadge, UserIdentity } from './UserBits'
import { useLoadMoreSentinel } from './useLoadMoreSentinel'

type StatusFilter = 'all' | 'active' | 'disabled'

const columns: Column<User>[] = [
  { key: 'user', header: 'User', render: u => <UserIdentity user={u} /> },
  { key: 'provider', header: 'Signs in with', render: u => <SignInBadge user={u} /> },
  { key: 'groups', header: 'Groups', render: u => <Chips values={u.groups} max={3} empty="No groups" /> },
  { key: 'role', header: 'Role', render: u => (u.is_admin ? <Badge tone="accent">Admin</Badge> : <span className="text-xs text-fg-muted">Member</span>) },
  {
    key: 'status',
    header: 'Status',
    render: u => (u.disabled ? <Badge tone="neutral" dot>Disabled</Badge> : <Badge tone="success" dot>Active</Badge>),
  },
  {
    key: 'last_login',
    header: 'Last sign-in',
    className: 'whitespace-nowrap',
    render: u => (
      <span className="text-xs text-fg-secondary tabular-nums" title={u.last_login_at ? formatDateTime(u.last_login_at) : undefined}>
        {u.last_login_at ? formatRelative(u.last_login_at) : 'Never'}
      </span>
    ),
  },
]

export default function UsersTab({ onNavigate }: { onNavigate: (tab: AdminTab) => void }) {
  const [q, setQ] = useState('')
  const [status, setStatus] = useState<StatusFilter>('all')
  const [selected, setSelected] = useState<User | null>(null)
  const dq = useDebouncedValue(q.trim(), 300)
  const disabled = status === 'all' ? undefined : status === 'disabled'

  const list = useInfiniteList(['users', 'list', dq, status], cursor => api.listUsers({ q: dq || undefined, disabled, cursor, limit: 50 }))
  const sentinel = useLoadMoreSentinel<HTMLDivElement>(list.loadMore, list.hasMore && !list.loadingMore, list.items.length)
  const filtered = !!dq || status !== 'all'

  function clear() {
    setQ('')
    setStatus('all')
  }

  function onChanged(u: User) {
    list.update(items => items.map(x => (x.id === u.id ? u : x)))
    setSelected(u)
  }

  function onDeleted(id: string) {
    list.update(items => items.filter(x => x.id !== id))
    setSelected(null)
  }

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-3">
        <SearchInput value={q} onChange={setQ} placeholder="Search name, email or group…" wrapperClassName="w-full sm:w-80" aria-label="Search users" />
        <SegmentedControl<StatusFilter>
          label="Status"
          value={status}
          onChange={setStatus}
          options={[
            { value: 'all', label: 'All' },
            { value: 'active', label: 'Active' },
            { value: 'disabled', label: 'Disabled' },
          ]}
        />
        <div className="ml-auto flex items-center gap-2 text-xs text-fg-muted tabular-nums">
          {list.loading && list.items.length > 0 && <SpinnerIcon />}
          {!list.loading && !list.error && plural(list.total || list.items.length, 'user')}
        </div>
      </div>

      {list.error && list.items.length === 0 ? (
        <ErrorAlert error={list.error} onRetry={list.refetch} title="Couldn't load users" />
      ) : (
        <>
          <DataTable
            columns={columns}
            data={list.items}
            keyFn={u => u.id}
            loading={list.loading}
            onRowClick={setSelected}
            rowLabel={u => `Open ${u.name || u.email}`}
            isRowSelected={u => u.id === selected?.id}
            empty={filtered ? (
              <EmptyState
                compact
                tone="neutral"
                icon={<SearchX />}
                title="No users match"
                description="Try another name, email or group, or clear the filters."
                action={<Button variant="secondary" size="sm" onClick={clear}>Clear filters</Button>}
              />
            ) : (
              <EmptyState
                compact
                icon={<Users />}
                title="No users yet"
                description="People appear here the first time they sign in. Set up single sign-on so your colleagues can sign in."
                action={<Button size="sm" leftIcon={<KeyRound className="size-4" />} onClick={() => onNavigate('sso')}>Set up single sign-on</Button>}
              />
            )}
          />
          {list.error != null && list.items.length > 0 && (
            <ErrorAlert error={list.error} onRetry={list.loadMore} title="Couldn't load more users" />
          )}
          {list.hasMore && (
            <div ref={sentinel} className="flex justify-center">
              <Button variant="secondary" size="sm" loading={list.loadingMore} onClick={list.loadMore}>Load more</Button>
            </div>
          )}
        </>
      )}

      {selected && (
        <UserDrawer
          user={selected}
          onClose={() => setSelected(null)}
          onChanged={onChanged}
          onDeleted={onDeleted}
          onNavigate={tab => { setSelected(null); onNavigate(tab) }}
        />
      )}
    </div>
  )
}
