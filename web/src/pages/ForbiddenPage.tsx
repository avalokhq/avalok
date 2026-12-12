import { ShieldOff } from 'lucide-react'
import Page from '../components/Layout/Page'
import EmptyState from '../components/ui/EmptyState'
import ButtonLink from '../components/ui/ButtonLink'
import { useSession } from '../lib/session'
import CopyButton from '../components/ui/CopyButton'

type Reason = 'no-team' | 'admin' | 'fleet' | 'source'

const COPY: Record<Reason, { title: string; body: string }> = {
  'no-team': {
    title: "You're signed in, but you don't have access to anything yet",
    body: 'Access in Avalok comes from teams. An Avalok admin needs to map one of your identity-provider groups to a team, or add you to a team directly.',
  },
  admin: {
    title: 'This area is for Avalok admins',
    body: 'Administration (users, teams, single sign-on, audit log and settings) is only available to admins. Ask an existing admin if you need something changed.',
  },
  fleet: {
    title: "You can't manage connections or agents",
    body: 'Fleet management needs the admin role or a team role that can create sources. Ask an Avalok admin to grant your team the editor role.',
  },
  source: {
    title: "You don't have access to this",
    body: "It exists, but none of your teams' policies match it. Ask an Avalok admin to extend a policy, or to add you to the team that owns it.",
  },
}

/** Explains why a page is off-limits and what to ask an admin for. */
export default function ForbiddenPage({ reason = 'source' }: { reason?: Reason }) {
  const { me } = useSession()
  const c = COPY[reason]
  const groups = me.user.groups ?? []
  const summary = `User: ${me.user.email}\nGroups: ${groups.join(', ') || '(none)'}\nTeams: ${me.teams.map(t => t.name).join(', ') || '(none)'}`
  return (
    <Page>
      <EmptyState
        icon={<ShieldOff />}
        tone="warning"
        title={c.title}
        description={
          <div className="flex max-w-lg flex-col items-center gap-4">
            <p>{c.body}</p>
            <div className="w-full rounded-card border border-line bg-surface p-3 text-left shadow-sm">
              <div className="mb-2 flex items-center justify-between gap-2">
                <span className="text-xs font-medium text-fg-secondary">Send this to your admin</span>
                <CopyButton value={summary} label="Copy details" size="xs" />
              </div>
              <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-xs">
                <dt className="text-fg-muted">Signed in as</dt>
                <dd className="truncate text-fg">{me.user.email}</dd>
                <dt className="text-fg-muted">Your groups</dt>
                <dd className="font-mono text-fg">{groups.length ? groups.join(', ') : 'none reported by your identity provider'}</dd>
                <dt className="text-fg-muted">Your teams</dt>
                <dd className="text-fg">{me.teams.length ? me.teams.map(t => `${t.name} (${t.role})`).join(', ') : 'none'}</dd>
              </dl>
            </div>
          </div>
        }
        action={
          reason === 'no-team'
            ? <ButtonLink to="/profile">View your profile</ButtonLink>
            : <ButtonLink to="/">Back to catalog</ButtonLink>
        }
      />
    </Page>
  )
}
