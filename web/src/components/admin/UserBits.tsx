import { cn } from '../../lib/cn'
import type { User } from '../../lib/types'
import Badge from '../ui/Badge'
import { initials, PROVIDER_KIND_LABEL } from './adminHelpers'

/** Round initials avatar. */
export function UserAvatar({ user, size = 'md' }: { user: Pick<User, 'name' | 'email'>; size?: 'md' | 'lg' }) {
  return (
    <span
      aria-hidden
      className={cn(
        'flex shrink-0 items-center justify-center rounded-full border border-line bg-surface-sunken font-medium text-fg-secondary',
        size === 'lg' ? 'size-11 text-base' : 'size-8 text-xs',
      )}
    >
      {initials(user.name, user.email)}
    </span>
  )
}

/** Avatar + name + email, for table cells and headers. */
export function UserIdentity({ user }: { user: Pick<User, 'name' | 'email'> }) {
  return (
    <div className="flex min-w-0 items-center gap-3">
      <UserAvatar user={user} />
      <div className="min-w-0">
        <div className="truncate text-sm font-medium text-fg">{user.name || user.email}</div>
        {user.name && <div className="truncate text-xs text-fg-muted">{user.email}</div>}
      </div>
    </div>
  )
}

/** How the user signs in: "Local", or "OIDC · okta". */
/** Every way a user can sign in: password (or a pending invite) and their SSO providers. */
export function SignInMethods({ user }: { user: Pick<User, 'username' | 'has_password' | 'pending' | 'sso_providers'> }) {
  const sso = user.sso_providers ?? []
  if (!user.username && sso.length === 0) return <span className="text-xs text-fg-faint">None</span>
  return (
    <span className="flex flex-wrap items-center gap-1">
      {user.username && <Badge tone="neutral">{user.pending ? 'Password (invited)' : 'Password'}</Badge>}
      {sso.map(p => <Badge key={p} tone="info"><span className="font-mono">{p}</span></Badge>)}
    </span>
  )
}

export function SignInBadge({ user }: { user: Pick<User, 'provider' | 'provider_kind'> }) {
  const kind = PROVIDER_KIND_LABEL[user.provider_kind] ?? user.provider_kind
  return (
    <span className="inline-flex items-center gap-1.5">
      <Badge tone={user.provider_kind === 'local' ? 'neutral' : 'info'}>{kind}</Badge>
      {user.provider_kind !== 'local' && user.provider && (
        <span className="truncate font-mono text-xs text-fg-muted">{user.provider}</span>
      )}
    </span>
  )
}

/** Mono chips, at most `max`, then "+N" with the rest in a tooltip. */
export function Chips({ values, max, empty = '—' }: { values: string[] | undefined; max?: number; empty?: string }) {
  const all = values ?? []
  if (all.length === 0) return <span className="text-xs text-fg-faint">{empty}</span>
  const shown = max ? all.slice(0, max) : all
  const rest = all.length - shown.length
  return (
    <div className="flex flex-wrap items-center gap-1">
      {shown.map(g => (
        <span key={g} title={g} className="inline-flex h-5 max-w-48 items-center truncate rounded-control border border-line bg-surface-sunken px-1.5 font-mono text-2xs text-fg-secondary">
          {g}
        </span>
      ))}
      {rest > 0 && <span className="text-2xs text-fg-muted" title={all.slice(shown.length).join('\n')}>+{rest}</span>}
    </div>
  )
}
