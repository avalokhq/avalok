// Read-only pieces for showing an access grant as a sentence: who, gets which level, on what.
import { Clock, UserRound, UsersRound } from 'lucide-react'
import { grantExpired } from '../../lib/access'
import { formatDateTime, formatRelative } from '../../lib/format'
import { LEVEL_LABEL, LEVEL_TONE } from '../../lib/roles'
import type { AccessGrant, TeamRef, UserRef } from '../../lib/types'
import Badge from '../ui/Badge'
import SelectorSummary from './SelectorSummary'

/** Teams and people a grant reaches, as small chips. */
export function GrantWho({ teams, users }: { teams: TeamRef[]; users: UserRef[] }) {
  if (teams.length === 0 && users.length === 0) return <span className="text-xs text-fg-muted">Nobody</span>
  return (
    <span className="flex flex-wrap items-center gap-1">
      {teams.map(t => (
        <span key={t.id} className="inline-flex h-6 items-center gap-1 rounded-control border border-line bg-surface-sunken px-1.5 text-xs text-fg">
          <UsersRound aria-hidden className="size-3.5 text-fg-muted" />{t.name}
        </span>
      ))}
      {users.map(u => (
        <span key={u.id} className="inline-flex h-6 items-center gap-1 rounded-control border border-line bg-surface-sunken px-1.5 text-xs text-fg" title={u.email}>
          <UserRound aria-hidden className="size-3.5 text-fg-muted" />{u.name || u.email}
        </span>
      ))}
    </span>
  )
}

/** Which products a grant covers: its selector, the picked products, or all. */
export function GrantWhat({ grant, products }: { grant: Pick<AccessGrant, 'scope' | 'selector' | 'product_ids'>; products?: { id: string; name: string }[] }) {
  if (grant.scope === 'all') return <Badge tone="warning">All products</Badge>
  if (grant.scope === 'selector') return <span className="flex flex-wrap items-center gap-1"><span className="text-xs text-fg-muted">products with</span><SelectorSummary selector={grant.selector} empty="No conditions" /></span>
  if (grant.scope === 'products') {
    const ids = grant.product_ids ?? []
    const names = ids.map(id => products?.find(p => p.id === id)?.name).filter((n): n is string => !!n)
    const others = ids.length - names.length
    if (ids.length === 0) return <span className="text-xs text-fg-muted">No products</span>
    return (
      <span className="text-xs text-fg">
        <span className="text-fg-muted">picked: </span>{names.join(', ')}
        {others > 0 && <span className="text-fg-muted">{names.length ? ' and ' : ''}{others} other {others === 1 ? 'product' : 'products'}</span>}
      </span>
    )
  }
  return <Badge tone="danger">Unreadable grant</Badge>
}

export function LevelBadge({ level }: { level: AccessGrant['level'] }) {
  return <Badge tone={LEVEL_TONE[level]}>{LEVEL_LABEL[level]}</Badge>
}

/** "Ends in 3 weeks" / "Ended" for a grant or account expiry. */
export function ExpiryNote({ at, prefix = 'Ends' }: { at?: string | null; prefix?: string }) {
  if (!at) return null
  const ended = grantExpired({ expires_at: at })
  return (
    <span className={ended ? 'inline-flex items-center gap-1 text-xs text-danger' : 'inline-flex items-center gap-1 text-xs text-fg-muted'} title={formatDateTime(at)}>
      <Clock aria-hidden className="size-3.5" />{ended ? 'Ended' : `${prefix} ${formatRelative(at)}`}
    </span>
  )
}
