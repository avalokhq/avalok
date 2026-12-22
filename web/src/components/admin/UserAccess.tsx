import { ShieldAlert, UsersRound } from 'lucide-react'
import { api } from '../../lib/api'
import { formatCount } from '../../lib/format'
import { useQuery } from '../../lib/query'
import type { User } from '../../lib/types'
import { ErrorAlert } from '../forms/QueryState'
import Alert from '../ui/Alert'
import Badge from '../ui/Badge'
import Button from '../ui/Button'
import EmptyState from '../ui/EmptyState'
import Skeleton from '../ui/Skeleton'
import { ROLE_LABEL, type AdminTab } from './adminHelpers'
import SelectorSummary from './SelectorSummary'

/** "View access": the teams a user is in, the policies that apply, and what they can see. */
export default function UserAccess({ user, onNavigate }: { user: User; onNavigate: (tab: AdminTab) => void }) {
  const { data, error, loading, refetch } = useQuery(['users', user.id, 'access'], () => api.userAccess(user.id))

  if (error) return <ErrorAlert error={error} onRetry={refetch} title="Couldn't load access" />
  if (loading || !data) {
    return (
      <div className="flex flex-col gap-3" aria-busy>
        <Skeleton className="h-16 rounded-card" />
        <Skeleton.Line width="w-1/3" />
        <Skeleton className="h-24 rounded-card" />
      </div>
    )
  }

  const teamName = (id: string) => data.teams.find(t => t.id === id)?.name ?? id

  return (
    <div className="flex flex-col gap-6">
      {user.is_admin && (
        <Alert tone="info" title="Admin">
          Admins can see and manage every source, whatever their teams say.
        </Alert>
      )}

      <div className="rounded-card border border-line bg-surface-sunken p-4">
        <div className="text-xs text-fg-muted">Can see</div>
        <div className="mt-0.5 text-2xl font-semibold text-fg tabular-nums">{formatCount(data.source_count)} <span className="text-sm font-normal text-fg-muted">{data.source_count === 1 ? 'source' : 'sources'}</span></div>
        {data.sample.length > 0 && (
          <ul className="mt-3 flex flex-wrap gap-1">
            {data.sample.map(s => (
              <li key={s.id} className="inline-flex h-5 items-center rounded-control border border-line bg-surface px-1.5 font-mono text-2xs text-fg-secondary" title={s.kind}>
                {s.name}
              </li>
            ))}
            {data.source_count > data.sample.length && (
              <li className="self-center text-2xs text-fg-muted">+{formatCount(data.source_count - data.sample.length)} more</li>
            )}
          </ul>
        )}
      </div>

      <section>
        <h3 className="mb-2 text-sm font-semibold text-fg">Teams</h3>
        {data.teams.length === 0 && data.policies.length > 0 ? (
          <p className="text-sm text-fg-muted">Not in any team. The access below comes from products or their role.</p>
        ) : data.teams.length === 0 ? (
          <EmptyState
            compact
            tone="warning"
            icon={<ShieldAlert />}
            title="No team matches this user"
            description={user.groups.length
              ? `Add one of their groups (${user.groups.slice(0, 3).join(', ')}${user.groups.length > 3 ? '…' : ''}) to a team, or add them as a direct member.`
              : 'Their identity provider sent no groups. Add them to a team as a direct member, or fix the groups claim.'}
            action={<Button size="sm" variant="secondary" leftIcon={<UsersRound className="size-4" />} onClick={() => onNavigate('teams')}>Open teams</Button>}
          />
        ) : (
          <ul className="divide-y divide-line rounded-card border border-line">
            {data.teams.map(t => (
              <li key={t.id} className="flex items-center justify-between gap-3 px-3 py-2.5">
                <span className="truncate text-sm text-fg">{t.name}</span>
                {t.role && <Badge tone="accent">{ROLE_LABEL[t.role]}</Badge>}
              </li>
            ))}
          </ul>
        )}
      </section>

      {data.policies.length > 0 && (
        <section>
          <h3 className="mb-2 text-sm font-semibold text-fg">
            Policies <span className="font-normal text-fg-muted">· {data.policies.length} {data.policies.length === 1 ? 'applies' : 'apply'}</span>
          </h3>
          <ul className="flex flex-col gap-2">
            {data.policies.map((p, i) => (
              <li key={`${p.team_id}|${p.product_id ?? ''}|${i}`} className="rounded-card border border-line p-3">
                <div className="mb-2 flex items-center gap-2">
                  <Badge tone="accent">{ROLE_LABEL[p.role]}</Badge>
                  <span className="text-xs text-fg-muted">
                    {p.team_id ? `from ${teamName(p.team_id)}` : p.product_id ? 'assigned directly on the product' : `from the ${p.team_name || 'built-in role'}`}
                  </span>
                </div>
                {!p.product_id && !p.team_id
                  ? <p className="text-sm text-fg-secondary">Every source</p>
                  : p.product_id
                  ? <p className="text-sm text-fg-secondary">Every source in product <b className="font-medium text-fg">{p.product_name || p.product_id}</b></p>
                  : <SelectorSummary selector={p.selector} />}
                {p.description && <p className="mt-2 text-xs text-fg-muted">{p.description}</p>}
              </li>
            ))}
          </ul>
        </section>
      )}
    </div>
  )
}
