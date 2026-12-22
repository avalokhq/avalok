import { useState } from 'react'
import { Plus, X } from 'lucide-react'
import { api } from '../../lib/api'
import { useQuery } from '../../lib/query'
import { useDebouncedValue } from '../../lib/useDebouncedValue'
import { GLOBAL_ROLE_LABEL } from '../../lib/roles'
import type { GlobalRole, UserRef } from '../../lib/types'
import { ErrorAlert } from '../forms/QueryState'
import { UserAvatar } from '../admin/UserBits'
import Button from './Button'
import IconButton from './IconButton'
import { SearchInput } from './Input'
import Popover from './Popover'
import { SpinnerIcon } from './Spinner'

interface UserPickerProps {
  /** Selected people (resolved, for display). */
  value: UserRef[]
  onChange: (value: UserRef[]) => void
  /** Only offer people with these roles (others are listed disabled with the reason). */
  roles?: GlobalRole[]
  addLabel?: string
  empty?: string
  disabled?: boolean
}

/**
 * Pick people by name or email: selected people as removable rows plus an "Add" popover that
 * searches /users/lookup. Used for product owners and viewers.
 */
export default function UserPicker({ value, onChange, roles, addLabel = 'Add person', empty = 'Nobody yet.', disabled }: UserPickerProps) {
  const [q, setQ] = useState('')
  const dq = useDebouncedValue(q.trim(), 250)
  const results = useQuery(['users', 'lookup', dq], () => api.lookupUsers(dq), { staleMs: 10_000 })
  const chosen = new Set(value.map(u => u.id))
  const allowed = (u: UserRef) => !roles || roles.includes(u.role)

  return (
    <div className="space-y-2">
      {value.length === 0 ? (
        <p className="text-xs text-fg-muted">{empty}</p>
      ) : (
        <ul className="divide-y divide-line rounded-card border border-line">
          {value.map(u => (
            <li key={u.id} className="flex items-center gap-3 px-3 py-2">
              <UserAvatar user={u} />
              <div className="min-w-0 flex-1">
                <div className="truncate text-sm text-fg">{u.name || u.email}</div>
                <div className="truncate text-xs text-fg-muted">
                  {u.name ? `${u.email} · ` : ''}{GLOBAL_ROLE_LABEL[u.role] ?? u.role}{u.disabled ? ' · disabled' : ''}
                </div>
              </div>
              {!disabled && (
                <IconButton label={`Remove ${u.name || u.email}`} size="xs" onClick={() => onChange(value.filter(x => x.id !== u.id))}>
                  <X className="size-3.5" />
                </IconButton>
              )}
            </li>
          ))}
        </ul>
      )}
      {!disabled && (
        <Popover
          width={340}
          label={addLabel}
          trigger={({ open, toggle }) => (
            <Button size="sm" variant="secondary" leftIcon={<Plus className="size-4" />} aria-expanded={open} onClick={toggle}>{addLabel}</Button>
          )}
        >
          {close => (
            <div className="p-2">
              <SearchInput value={q} onChange={setQ} placeholder="Search name or email…" aria-label="Search people" autoFocus />
              <div className="mt-2 max-h-64 overflow-y-auto">
                {results.error != null && !results.data && <ErrorAlert error={results.error} onRetry={results.refetch} title="Couldn't search people" />}
                {results.loading && !results.data && <div className="flex justify-center py-4"><SpinnerIcon /></div>}
                {results.data && results.data.items.length === 0 && <p className="px-2 py-4 text-center text-xs text-fg-muted">No one matches.</p>}
                {results.data?.items.map(u => {
                  const ok = allowed(u) && !chosen.has(u.id)
                  const why = chosen.has(u.id) ? 'Already added' : !allowed(u) ? `${GLOBAL_ROLE_LABEL[u.role]}: change their role first` : ''
                  return (
                    <button
                      key={u.id}
                      type="button"
                      disabled={!ok}
                      onClick={() => { onChange([...value, u]); close() }}
                      className="flex w-full cursor-pointer items-center gap-3 rounded-control px-2 py-1.5 text-left transition-colors hover:bg-hover disabled:cursor-not-allowed disabled:opacity-50"
                    >
                      <UserAvatar user={u} />
                      <span className="min-w-0 flex-1">
                        <span className="block truncate text-sm text-fg">{u.name || u.email}</span>
                        <span className="block truncate text-xs text-fg-muted">{why || (u.name ? u.email : GLOBAL_ROLE_LABEL[u.role])}</span>
                      </span>
                    </button>
                  )
                })}
              </div>
            </div>
          )}
        </Popover>
      )}
    </div>
  )
}
