import { KeyRound } from 'lucide-react'
import { api } from '../../lib/api'
import { formatDateTime, formatRelative, plural } from '../../lib/format'
import { useQuery } from '../../lib/query'
import type { User } from '../../lib/types'
import { ErrorAlert } from '../forms/QueryState'
import Alert from '../ui/Alert'
import CopyButton from '../ui/CopyButton'
import EmptyState from '../ui/EmptyState'
import Skeleton from '../ui/Skeleton'
import { Chips } from './UserBits'

const GUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i

function Source({ from, what }: { from?: string; what: string }) {
  if (!from) return <span className="text-2xs text-fg-faint">No {what} attribute found</span>
  return <span className="break-all text-2xs text-fg-muted">from <code className="font-mono">{from}</code></span>
}

/**
 * What the identity provider sent at the user's last SSO sign-in: the attributes (SAML) or
 * claims (OIDC), the groups and roles Avalok read from them, and anything that stops them matching.
 */
export default function UserSignIn({ user }: { user: User }) {
  const { data, error, loading, refetch } = useQuery(['users', user.id, 'sign-in'] as const, () => api.userLoginDetails(user.id))
  const who = user.name || user.email

  if (error) return <ErrorAlert error={error} onRetry={refetch} title="Couldn't load sign-in details" />
  if (loading) {
    return (
      <div className="flex flex-col gap-2" aria-busy>
        {[0, 1, 2].map(i => <Skeleton key={i} className="h-12 rounded-card" />)}
      </div>
    )
  }
  if (!data) {
    return (
      <EmptyState
        compact
        tone="neutral"
        icon={<KeyRound />}
        title="No SSO sign-in recorded"
        description={user.provider_kind === 'local'
          ? `${who} uses the built-in local account, so no identity provider is involved.`
          : `Details appear here the next time ${who} signs in with single sign-on.`}
      />
    )
  }

  const kind = data.provider_kind === 'saml' ? 'SAML' : 'OIDC'
  const noun = data.provider_kind === 'saml' ? 'attribute' : 'claim'
  const used = new Set([data.groups_from, data.roles_from].filter(Boolean))
  const names = Object.keys(data.attributes).sort((a, b) => Number(used.has(b)) - Number(used.has(a)) || a.localeCompare(b))
  const guids = data.groups.length > 0 && data.groups.every(g => GUID_RE.test(g))

  return (
    <div className="flex flex-col gap-5">
      <p className="text-xs text-fg-muted">
        Last {kind} sign-in through <code className="font-mono text-fg-secondary">{data.provider}</code>{' '}
        <span className="tabular-nums text-fg-secondary" title={formatDateTime(data.at)}>{formatRelative(data.at)}</span>.
        Groups and roles both count when matching teams and admin groups.
      </p>

      {data.warnings?.map(w => <Alert key={w} tone="warning">{w}</Alert>)}
      {guids && (
        <Alert tone="info" title="Groups arrived as object IDs">
          Entra ID sends cloud groups as object IDs, not names. Put these IDs in a team's IdP groups (find them under Entra ID → Groups → Object ID), or use app roles, which arrive by name.
        </Alert>
      )}

      <dl className="divide-y divide-line rounded-card border border-line">
        <div className="grid grid-cols-3 gap-3 px-3 py-2.5">
          <dt className="text-xs text-fg-muted">Groups</dt>
          <dd className="col-span-2 flex min-w-0 flex-col gap-1">
            <Chips values={data.groups} empty="None" />
            <Source from={data.groups_from} what="groups" />
          </dd>
        </div>
        <div className="grid grid-cols-3 gap-3 px-3 py-2.5">
          <dt className="text-xs text-fg-muted">Roles</dt>
          <dd className="col-span-2 flex min-w-0 flex-col gap-1">
            <Chips values={data.roles} empty="None" />
            <Source from={data.roles_from} what="roles" />
          </dd>
        </div>
      </dl>

      <section>
        <h3 className="mb-1 text-sm font-semibold text-fg">Received {noun}s</h3>
        <p className="mb-2 text-xs text-fg-muted">
          {plural(names.length, noun)} from the identity provider. Copy a name into the provider's groups or roles {noun} setting if it wasn't picked up.
        </p>
        {names.length === 0 ? (
          <span className="text-xs text-fg-faint">The identity provider sent no {noun}s.</span>
        ) : (
          <ul className="divide-y divide-line rounded-card border border-line">
            {names.map(n => (
              <li key={n} className="flex flex-col gap-1 px-3 py-2">
                <div className="flex min-w-0 items-center gap-1">
                  <code className="min-w-0 break-all font-mono text-xs text-fg">{n}</code>
                  <CopyButton value={n} label={`Copy ${noun} name`} size="xs" />
                  {used.has(n) && (
                    <span className="ml-auto shrink-0 text-2xs text-accent">{n === data.groups_from ? 'groups' : 'roles'}</span>
                  )}
                </div>
                <Chips values={data.attributes[n]} max={12} empty="(empty)" />
              </li>
            ))}
          </ul>
        )}
      </section>
    </div>
  )
}
