import { useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { FileUp, KeyRound, SearchX, UserPlus, Users } from 'lucide-react'
import { api } from '../../lib/api'
import { formatDateTime, formatRelative, plural } from '../../lib/format'
import { useInfiniteList } from '../../lib/query'
import type { GlobalRole, User, UserKindFilter } from '../../lib/types'
import { useCapabilities } from '../../lib/session'
import { GLOBAL_ROLES, GLOBAL_ROLE_LABEL, GLOBAL_ROLE_TONE } from '../../lib/roles'
import { ExpiryNote } from './GrantBits'
import { Select } from '../ui/Input'
import AddUserModal from './AddUserModal'
import BulkImportModal from './BulkImportModal'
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
import { Chips, SignInMethods, UserIdentity } from './UserBits'
import { useLoadMoreSentinel } from './useLoadMoreSentinel'

type StatusFilter = 'all' | 'active' | 'pending' | 'locked' | 'disabled'
type KindFilter = 'all' | UserKindFilter

const KIND_FILTERS: { value: KindFilter; label: string }[] = [
  { value: 'all', label: 'Any sign-in' },
  { value: 'password', label: 'Has a password' },
  { value: 'sso', label: 'Has single sign-on' },
  { value: 'password_only', label: 'Password only' },
  { value: 'sso_only', label: 'Single sign-on only' },
]
const isKind = (v: string | null): v is UserKindFilter => !!v && KIND_FILTERS.some(k => k.value === v && v !== 'all')

const columns: Column<User>[] = [
  { key: 'user', header: 'User', render: u => <UserIdentity user={u} /> },
  { key: 'signin', header: 'Signs in with', render: u => <SignInMethods user={u} /> },
  { key: 'groups', header: 'Groups', render: u => <Chips values={u.groups} max={3} empty="No groups" /> },
  {
    key: 'role',
    header: 'Role',
    render: u => (
      <div className="flex flex-col items-start gap-1">
        <span className="flex flex-wrap items-center gap-1">
          <Badge tone={GLOBAL_ROLE_TONE[u.role] ?? 'neutral'}>{GLOBAL_ROLE_LABEL[u.role] ?? u.role}</Badge>
          {u.no_access && <Badge tone="warning" title="No access grant gives them any product">No access</Badge>}
        </span>
        <ExpiryNote at={u.expires_at} prefix="Expires" />
      </div>
    ),
  },
  {
    key: 'status',
    header: 'Status',
    render: u => (
      <span className="flex flex-wrap items-center gap-1">
        {u.disabled ? <Badge tone="neutral" dot>Disabled</Badge>
          : u.pending ? <Badge tone="info" dot>Invited</Badge>
            : u.locked_until && new Date(u.locked_until).getTime() > Date.now() ? <Badge tone="warning" dot>Locked</Badge>
              : <Badge tone="success" dot>Active</Badge>}
        {u.mfa_enabled && <Badge size="sm" tone="neutral">2FA</Badge>}
      </span>
    ),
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
  const [role, setRole] = useState<GlobalRole | ''>('')
  const [params, setParams] = useSearchParams()
  // ?kind=password_only etc. (links from sign-in warnings) preselect the filter.
  const [kind, setKind] = useState<KindFilter>(() => (isKind(params.get('kind')) ? params.get('kind') as UserKindFilter : 'all'))
  const [selected, setSelected] = useState<User | null>(null)
  const caps = useCapabilities()
  const canManage = caps.can('users.manage')
  // ?add=1 / ?add=bulk (search shortcuts) open the dialogs.
  const addParam = params.get('add')
  const [adding, setAddingState] = useState<'one' | 'bulk' | null>(() => (!canManage ? null : addParam === 'bulk' ? 'bulk' : addParam ? 'one' : null))
  function setAdding(v: 'one' | 'bulk' | null) {
    setAddingState(v)
    if (v === null && params.has('add')) {
      const next = new URLSearchParams(params)
      next.delete('add')
      setParams(next, { replace: true })
    }
  }
  const dq = useDebouncedValue(q.trim(), 300)
  const disabled = status === 'disabled' ? true : status === 'active' ? false : undefined

  const list = useInfiniteList(['users', 'list', dq, status, role, kind], cursor => api.listUsers({
    q: dq || undefined, disabled, role: role || undefined, kind: kind === 'all' ? undefined : kind,
    status: status === 'pending' || status === 'locked' ? status : undefined, cursor, limit: 50,
  }))
  const sentinel = useLoadMoreSentinel<HTMLDivElement>(list.loadMore, list.hasMore && !list.loadingMore, list.items.length)
  const filtered = !!dq || status !== 'all' || !!role || kind !== 'all'

  function clear() {
    setQ('')
    setStatus('all')
    setRole('')
    setKind('all')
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
            { value: 'pending', label: 'Invited' },
            { value: 'locked', label: 'Locked' },
            { value: 'disabled', label: 'Disabled' },
          ]}
        />
        <div className="w-40">
          <Select aria-label="Role" value={role} onChange={e => setRole(e.target.value as GlobalRole | '')}>
            <option value="">All roles</option>
            {GLOBAL_ROLES.map(r => <option key={r} value={r}>{GLOBAL_ROLE_LABEL[r]}</option>)}
          </Select>
        </div>
        <div className="w-48">
          <Select aria-label="Sign-in method" value={kind} onChange={e => setKind(e.target.value as KindFilter)}>
            {KIND_FILTERS.map(k => <option key={k.value} value={k.value}>{k.label}</option>)}
          </Select>
        </div>
        <div className="ml-auto flex items-center gap-2 text-xs text-fg-muted tabular-nums">
          {list.loading && list.items.length > 0 && <SpinnerIcon />}
          {!list.loading && !list.error && plural(list.total || list.items.length, 'user')}
        </div>
        {canManage && (
          <div className="flex items-center gap-2">
            <Button variant="secondary" leftIcon={<FileUp className="size-4" />} onClick={() => setAdding('bulk')}>Import</Button>
            <Button leftIcon={<UserPlus className="size-4" />} onClick={() => setAdding('one')}>Add user</Button>
          </div>
        )}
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
                description="Add people with a username and password, or set up single sign-on so they appear the first time they sign in."
                action={canManage ? (
                  <div className="flex flex-wrap justify-center gap-2">
                    <Button size="sm" leftIcon={<UserPlus className="size-4" />} onClick={() => setAdding('one')}>Add user</Button>
                    <Button size="sm" variant="secondary" leftIcon={<KeyRound className="size-4" />} onClick={() => onNavigate('sso')}>Set up single sign-on</Button>
                  </div>
                ) : undefined}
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

      {adding === 'one' && <AddUserModal onClose={() => setAdding(null)} />}
      {adding === 'bulk' && <BulkImportModal onClose={() => setAdding(null)} />}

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
