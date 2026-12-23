import { KeyRound, ShieldAlert, UsersRound } from 'lucide-react'
import { api } from '../../lib/api'
import { formatCount } from '../../lib/format'
import { useQuery } from '../../lib/query'
import { GLOBAL_ROLE_LABEL } from '../../lib/roles'
import type { User } from '../../lib/types'
import { ErrorAlert } from '../forms/QueryState'
import Alert from '../ui/Alert'
import Button from '../ui/Button'
import EmptyState from '../ui/EmptyState'
import Skeleton from '../ui/Skeleton'
import type { AdminTab } from './adminHelpers'
import { LevelBadge } from './GrantBits'

/** "View access": the user's teams, the products they reach (and through which grants), and their sources. */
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

  return (
    <div className="flex flex-col gap-6">
      {data.all_products && (
        <Alert tone="info" title={GLOBAL_ROLE_LABEL[data.role]}>
          {data.admin
            ? 'Administrators see and manage every product, source and setting, whatever grants say.'
            : 'Auditors read every product\'s logs and every setting, without changing anything.'}
        </Alert>
      )}
      {data.role === 'guest' && (
        <Alert tone="info" title="Guest">Guests tail, read and search the products granted to them. They can't download.</Alert>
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

      {!data.all_products && (
        <section>
          <h3 className="mb-2 text-sm font-semibold text-fg">
            Products <span className="font-normal text-fg-muted">· {data.products.length}</span>
          </h3>
          {data.products.length === 0 ? (
            <EmptyState
              compact
              tone="warning"
              icon={<ShieldAlert />}
              title="No access"
              description="No access grant reaches this user, directly or through a team. They can sign in but see no products."
              action={<Button size="sm" variant="secondary" leftIcon={<KeyRound className="size-4" />} onClick={() => onNavigate('access')}>Open access</Button>}
            />
          ) : (
            <ul className="divide-y divide-line rounded-card border border-line">
              {data.products.map(p => (
                <li key={p.id} className="flex items-start justify-between gap-3 px-3 py-2.5">
                  <div className="min-w-0">
                    <div className="truncate text-sm text-fg">{p.name}</div>
                    <div className="mt-0.5 text-xs text-fg-muted">
                      {(p.via ?? []).map(v => (v.direct ? 'granted directly' : `through ${v.teams.map(t => t.name).join(', ')}`)).filter((x, i, a) => a.indexOf(x) === i).join(' · ') || 'granted'}
                    </div>
                  </div>
                  <LevelBadge level={p.level} />
                </li>
              ))}
            </ul>
          )}
        </section>
      )}

      <section>
        <h3 className="mb-2 text-sm font-semibold text-fg">Teams</h3>
        {data.teams.length === 0 ? (
          <p className="text-sm text-fg-muted">
            Not in any team.{' '}
            {user.groups.length
              ? `None of their groups (${user.groups.slice(0, 3).join(', ')}${user.groups.length > 3 ? '…' : ''}) is mapped to a team.`
              : 'Their identity provider sent no groups.'}
          </p>
        ) : (
          <ul className="flex flex-wrap gap-1.5">
            {data.teams.map(t => (
              <li key={t.id} className="inline-flex h-6 items-center gap-1 rounded-control border border-line bg-surface-sunken px-1.5 text-xs text-fg">
                <UsersRound aria-hidden className="size-3.5 text-fg-muted" />{t.name}
              </li>
            ))}
          </ul>
        )}
        <Button size="sm" variant="ghost" className="mt-2" leftIcon={<UsersRound className="size-4" />} onClick={() => onNavigate('teams')}>Open teams</Button>
      </section>
    </div>
  )
}
