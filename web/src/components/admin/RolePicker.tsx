import { cn } from '../../lib/cn'
import { GLOBAL_ROLES, GLOBAL_ROLE_HELP, GLOBAL_ROLE_LABEL } from '../../lib/roles'
import type { GlobalRole } from '../../lib/types'

interface RolePickerProps {
  value: GlobalRole
  onChange: (role: GlobalRole) => void
  /** Roles that can't be picked, with the reason shown under them. */
  unavailable?: Partial<Record<GlobalRole, string>>
  disabled?: boolean
  name?: string
}

/** The four built-in roles as selectable cards (radio group), each with what it allows. */
export default function RolePicker({ value, onChange, unavailable = {}, disabled, name = 'role' }: RolePickerProps) {
  return (
    <div role="radiogroup" aria-label="Role" className="grid gap-2 sm:grid-cols-2">
      {GLOBAL_ROLES.map(r => {
        const why = unavailable[r]
        const off = disabled || !!why
        const checked = value === r
        return (
          <label
            key={r}
            className={cn(
              'relative flex gap-3 rounded-card border p-3 transition-colors',
              checked ? 'border-accent-line bg-accent-soft' : 'border-line bg-surface',
              off ? 'cursor-not-allowed opacity-60' : 'cursor-pointer hover:bg-hover',
            )}
          >
            <input
              type="radio"
              name={name}
              value={r}
              checked={checked}
              disabled={off}
              onChange={() => onChange(r)}
              className="peer absolute inset-0 m-0 cursor-[inherit] opacity-0"
            />
            <span
              aria-hidden
              className={cn(
                'mt-0.5 flex size-4 shrink-0 items-center justify-center rounded-full border transition-colors',
                'peer-focus-visible:outline-2 peer-focus-visible:outline-offset-2 peer-focus-visible:outline-[var(--focus-ring)]',
                checked ? 'border-accent-solid bg-accent-solid' : 'border-line-strong bg-surface-sunken',
              )}
            >
              {checked && <span className="size-1.5 rounded-full bg-accent-solid-fg" />}
            </span>
            <span className="min-w-0">
              <span className="block text-sm font-medium text-fg">{GLOBAL_ROLE_LABEL[r]}</span>
              <span className="mt-0.5 block text-xs text-fg-muted">{why ?? GLOBAL_ROLE_HELP[r]}</span>
            </span>
          </label>
        )
      })}
    </div>
  )
}
