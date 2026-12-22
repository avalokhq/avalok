import { useEffect } from 'react'
import { useLocation, useSearchParams } from 'react-router-dom'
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
import SecurityPanel from '../components/profile/SecurityPanel'
import { useCapabilities, useSession } from '../lib/session'
import { GLOBAL_ROLE_HELP, GLOBAL_ROLE_LABEL, GLOBAL_ROLE_TONE, ROLE_HELP, ROLE_TONE } from '../lib/roles'
import { formatDateTime, formatRelative } from '../lib/format'

/** Who you are, what you can reach, security (2FA, linked sign-ins), API tokens and password. */
export default function ProfilePage() {
  const { me, logout } = useSession()
  const { hash } = useLocation()
  const [params] = useSearchParams()
  const caps = useCapabilities()
  const u = me.user
  const hasPassword = !!u.has_password
  const ssoNames = (u.identities ?? []).map(i => i.provider)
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
              <Tooltip content={GLOBAL_ROLE_HELP[caps.role]}>
                <span tabIndex={0} className="inline-flex rounded-control">
                  <Badge tone={GLOBAL_ROLE_TONE[caps.role]}>{caps.admin && <ShieldCheck className="size-3" />} {GLOBAL_ROLE_LABEL[caps.role]}</Badge>
                </span>
              </Tooltip>
            </div>
            {u.name && u.email && <p className="truncate text-sm text-fg-secondary">{u.email}</p>}
            <dl className="mt-3 grid grid-cols-1 gap-x-6 gap-y-2 text-sm sm:grid-cols-2">
              <div>
                <dt className="text-xs text-fg-muted">Signs in with</dt>
                <dd className="text-fg">
                  {[hasPassword && `Username and password${u.username ? ` (${u.username})` : ''}`, ...(ssoNames.length ? ssoNames : hasPassword ? [] : [u.provider || 'Single sign-on'])].filter(Boolean).join(' · ')}
                </dd>
              </div>
              <div>
                <dt className="text-xs text-fg-muted">Last sign-in</dt>
                <dd className="text-fg" title={u.last_login_at ? formatDateTime(u.last_login_at) : undefined}>
                  {u.last_login_at ? formatRelative(u.last_login_at) : 'This session'}
                </dd>
              </div>
              {!hasPassword && (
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
            caps.admin ? (
              <Alert tone="info">You're not in any team, but as an admin you can see and manage everything.</Alert>
            ) : caps.role === 'auditor' ? (
              <Alert tone="info">You're not in any team, but as an auditor you can read every log.</Alert>
            ) : caps.noAccess ? (
              <Alert tone="warning" title="You're not in any team yet">
                Ask an Avalok admin to add you to a team or a product.
              </Alert>
            ) : (
              <Alert tone="info">You're not in any team. Your access comes from the products you're assigned to.</Alert>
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

        <SecurityPanel justLinked={params.get('linked') === '1'} />

        <div id="tokens" className="scroll-mt-6"><ApiTokens /></div>

        {hasPassword ? (
          <>
            {me.must_change_password && (
              <Alert tone="warning" title="Choose your own password">
                You signed in with a temporary password from an admin. Replace it now.
              </Alert>
            )}
            <PasswordForm />
          </>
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
