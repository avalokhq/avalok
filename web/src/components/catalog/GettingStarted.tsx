import { useState } from 'react'
import { Link } from 'react-router-dom'
import { ArrowRight, Check, Rocket, X } from 'lucide-react'
import IconButton from '../ui/IconButton'
import { api, itemsOf } from '../../lib/api'
import { useQuery } from '../../lib/query'
import { useSession } from '../../lib/session'
import { PASSWORD_CHANGED_KEY } from '../../lib/setup'
import { cn } from '../../lib/cn'

const DISMISS_KEY = 'avalok-getting-started-dismissed'

interface Step {
  id: string
  title: string
  body: string
  to: string
  cta: string
  done: boolean
}

/** First-run checklist for admins. Hides itself when every step is done or it's dismissed. */
export default function GettingStarted() {
  const { me } = useSession()
  const [dismissed, setDismissed] = useState(() => localStorage.getItem(DISMISS_KEY) === '1')
  const enabled = me.permissions.admin && !dismissed
  const providers = useQuery(['auth-providers'], api.listAuthProviders, { enabled })
  const conns = useQuery(['connections', 'count'], () => api.listConnections({ limit: 1 }), { enabled })
  const agents = useQuery(['agents', 'count'], () => api.listAgents({ limit: 1 }), { enabled })
  const grants = useQuery(['access-grants'], () => api.listAccessGrants(), { enabled })

  if (!enabled) return null
  if (providers.loading || conns.loading || agents.loading || grants.loading) return null

  const steps: Step[] = [
    {
      id: 'password',
      title: 'Change the admin password',
      body: 'The local admin is your break-glass account. Give it a strong password before anyone else signs in.',
      to: '/profile#password',
      cta: 'Change password',
      done: me.user.provider_kind !== 'local' || localStorage.getItem(PASSWORD_CHANGED_KEY) === '1',
    },
    {
      id: 'sso',
      title: 'Set up single sign-on',
      body: 'Let people sign in with Entra ID, Okta, Google or Keycloak, so access follows your existing groups.',
      to: '/admin?tab=sso',
      cta: 'Add a provider',
      done: itemsOf(providers.data).length > 0,
    },
    {
      id: 'connection',
      title: 'Connect a Kubernetes cluster or storage',
      body: 'Point Avalok at a cluster, an S3 bucket or Azure storage. Services and log sources are discovered from there.',
      to: '/fleet?tab=connections',
      cta: 'Add a connection',
      done: (conns.data?.total ?? 0) > 0,
    },
    {
      id: 'agent',
      title: 'Enroll a VM agent',
      body: 'Install the small agent on Linux or Windows servers to read their log files, journald and Event Log.',
      to: '/fleet?tab=agents&enroll=1',
      cta: 'Enroll agents',
      done: (agents.data?.total ?? 0) > 0,
    },
    {
      id: 'access',
      title: 'Give access',
      body: 'Group services into products, then give teams or people access to them. Until then, only admins and auditors see any logs.',
      to: '/admin?tab=access&new=1',
      cta: 'Give access',
      done: (grants.data?.total ?? 0) > 0,
    },
  ]
  const doneCount = steps.filter(s => s.done).length
  if (doneCount === steps.length) return null

  function dismiss() {
    localStorage.setItem(DISMISS_KEY, '1')
    setDismissed(true)
  }

  return (
    <section aria-labelledby="getting-started" className="mb-6 rounded-card border border-line bg-surface shadow-sm animate-fade-up">
      <div className="flex items-start gap-3 border-b border-line px-5 py-4">
        <span className="flex size-8 shrink-0 items-center justify-center rounded-control bg-accent-soft text-accent">
          <Rocket className="size-4" />
        </span>
        <div className="min-w-0 flex-1">
          <h2 id="getting-started" className="text-base font-semibold text-fg">Getting started</h2>
          <p className="text-sm text-fg-muted">
            {doneCount} of {steps.length} done. A few steps to make Avalok useful for your whole team.
          </p>
          <div className="mt-2 h-1 w-full max-w-xs overflow-hidden rounded-full bg-surface-sunken" aria-hidden>
            <div className="h-full rounded-full bg-accent transition-[width] duration-300" style={{ width: `${(doneCount / steps.length) * 100}%` }} />
          </div>
        </div>
        <IconButton label="Hide getting started" onClick={dismiss}>
          <X className="size-4" />
        </IconButton>
      </div>
      <ol className="divide-y divide-line">
        {steps.map((s, i) => (
          <li key={s.id} className="flex items-center gap-3 px-5 py-3">
            <span
              className={cn(
                'flex size-6 shrink-0 items-center justify-center rounded-full border text-2xs font-semibold tabular-nums',
                s.done ? 'border-success-line bg-success-soft text-success' : 'border-line-strong text-fg-muted',
              )}
              aria-hidden
            >
              {s.done ? <Check className="size-3.5" /> : i + 1}
            </span>
            <div className="min-w-0 flex-1">
              <div className={cn('text-sm font-medium', s.done ? 'text-fg-muted line-through' : 'text-fg')}>
                {s.title}
                {s.done && <span className="sr-only"> (done)</span>}
              </div>
              {!s.done && <p className="text-xs text-fg-muted">{s.body}</p>}
            </div>
            {!s.done && (
              <Link
                to={s.to}
                className="inline-flex shrink-0 items-center gap-1 rounded-control px-2 py-1 text-sm font-medium text-accent transition-colors hover:bg-accent-soft"
              >
                {s.cta}
                <ArrowRight className="size-3.5" />
              </Link>
            )}
          </li>
        ))}
      </ol>
    </section>
  )
}
