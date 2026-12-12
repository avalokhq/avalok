import { useEffect } from 'react'
import { useLocation } from 'react-router-dom'
import { LogOut, ShieldCheck, Users } from 'lucide-react'
import Page from '../components/Layout/Page'
import PageHeader from '../components/ui/PageHeader'
import Section from '../components/ui/Section'
import Button from '../components/ui/Button'
import Badge from '../components/ui/Badge'
import Alert from '../components/ui/Alert'
import Tooltip from '../components/ui/Tooltip'
import ApiTokens from '../components/profile/ApiTokens'
import PasswordForm from '../components/profile/PasswordForm'
import { useSession } from '../lib/session'
import { ROLE_HELP, ROLE_TONE } from '../lib/roles'
import { formatDateTime, formatRelative } from '../lib/format'

/** Who you are, what you can reach, API tokens and (local admin) password. */
export default function ProfilePage() {
  const { me, logout } = useSession()
  const { hash } = useLocation()
  const u = me.user
  const isLocal = u.provider_kind === 'local'
  const initials = (u.name || u.email || '?').split(/[\s@.]+/).filter(Boolean).slice(0, 2).map(s => s[0]?.toUpperCase()).join('')

  // Deep links like /profile#password (getting-started checklist, search) land on the section.
  useEffect(() => {
    if (!hash) return
    const el = document.getElementById(hash.slice(1))
    el?.scrollIntoView({ block: 'start' })
    el?.querySelector<HTMLElement>('input')?.focus({ preventScroll: true })
  }, [hash])

  return (
    <Page>
      <PageHeader
        title="Your profile"
        description="Your account, the teams that give you access, and tokens for the API."
        actions={<Button variant="ghost" leftIcon={<LogOut />} onClick={() => void logout()}>Sign out</Button>}
      />

      <div className="max-w-3xl space-y-10">
        <section className="flex items-start gap-4 rounded-card border border-line bg-surface p-5 shadow-sm">
          <div aria-hidden className="flex size-12 shrink-0 items-center justify-center rounded-full bg-accent-soft text-base font-semibold text-accent">
            {initials}
          </div>
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="truncate text-lg font-semibold text-fg">{u.name || u.email}</h2>
              {u.is_admin && <Badge tone="warning"><ShieldCheck className="size-3" /> Admin</Badge>}
            </div>
            {u.name && u.email && <p className="truncate text-sm text-fg-secondary">{u.email}</p>}
            <dl className="mt-3 grid grid-cols-1 gap-x-6 gap-y-2 text-sm sm:grid-cols-2">
              <div>
                <dt className="text-xs text-fg-muted">Signs in with</dt>
                <dd className="text-fg">{isLocal ? 'Local admin account' : u.provider || 'Single sign-on'}</dd>
              </div>
              <div>
                <dt className="text-xs text-fg-muted">Last sign-in</dt>
                <dd className="text-fg" title={u.last_login_at ? formatDateTime(u.last_login_at) : undefined}>
                  {u.last_login_at ? formatRelative(u.last_login_at) : 'This session'}
                </dd>
              </div>
              {!isLocal && (
                <div className="sm:col-span-2">
                  <dt className="text-xs text-fg-muted">Groups from your identity provider</dt>
                  <dd className="mt-1 flex flex-wrap gap-1">
                    {u.groups?.length
                      ? u.groups.map(g => <Badge key={g} size="sm">{g}</Badge>)
                      : <span className="text-fg-muted">None sent. Teams map from groups, so ask your IdP admin if this looks wrong.</span>}
                  </dd>
                </div>
              )}
            </dl>
          </div>
        </section>

        <Section title="Teams" description="Your access comes from these teams. Each team's role applies to the services and sources its policies match.">
          {me.teams.length === 0 ? (
            u.is_admin ? (
              <Alert tone="info">You're not in any team, but as an admin you can see and manage everything.</Alert>
            ) : (
              <Alert tone="warning" title="You're not in any team yet">
                Ask an Avalok admin to map one of your groups to a team, or to add you to one.
              </Alert>
            )
          ) : (
            <ul className="divide-y divide-line overflow-hidden rounded-card border border-line bg-surface shadow-sm">
              {me.teams.map(t => (
                <li key={t.id} className="flex items-center gap-3 px-4 py-3">
                  <Users className="size-4 shrink-0 text-fg-muted" />
                  <span className="min-w-0 flex-1 truncate text-sm font-medium text-fg">{t.name}</span>
                  <Tooltip content={ROLE_HELP[t.role]}>
                    <span tabIndex={0}><Badge tone={ROLE_TONE[t.role]}>{t.role}</Badge></span>
                  </Tooltip>
                </li>
              ))}
            </ul>
          )}
        </Section>

        <div id="tokens" className="scroll-mt-6"><ApiTokens /></div>

        {isLocal ? (
          <PasswordForm />
        ) : (
          <Section title="Password" description={`You sign in with ${u.provider || 'single sign-on'}, so your password is managed there.`}>
            <span id="password" />
          </Section>
        )}

        <p className="text-xs text-fg-muted">Account created {formatDateTime(u.created_at)} · User ID <code className="font-mono">{u.id}</code></p>
      </div>
    </Page>
  )
}
