import { useState } from 'react'
import { LogOut, MonitorSmartphone } from 'lucide-react'
import { api, errorMessage } from '../../lib/api'
import { formatDateTime, formatRelative, plural } from '../../lib/format'
import { invalidate, useQuery } from '../../lib/query'
import type { Session, User } from '../../lib/types'
import { ErrorAlert } from '../forms/QueryState'
import Button from '../ui/Button'
import EmptyState from '../ui/EmptyState'
import { useConfirm, useToast } from '../ui/feedbackContext'
import Skeleton from '../ui/Skeleton'
import { shortUserAgent } from './adminHelpers'

function When({ iso }: { iso: string }) {
  return <span className="tabular-nums" title={formatDateTime(iso)}>{formatRelative(iso)}</span>
}

/** A user's server-side sessions with per-session (and bulk) sign-out. */
export default function UserSessions({ user, isSelf }: { user: User; isSelf: boolean }) {
  const confirm = useConfirm()
  const toast = useToast()
  const key = ['users', user.id, 'sessions'] as const
  const { data, error, loading, refetch } = useQuery(key, () => api.userSessions(user.id))
  const [busy, setBusy] = useState<string | null>(null)
  const who = user.name || user.email
  const sessions = data ?? []

  async function revoke(s: Session) {
    if (!(await confirm({
      title: 'Sign out this session?',
      description: `${shortUserAgent(s.user_agent)} from ${s.ip || 'an unknown address'}. ${isSelf ? 'If this is the browser you are using, you will be signed out.' : 'Their open live tails in that session close within seconds.'}`,
      confirmLabel: 'Sign out',
      danger: true,
    }))) return
    setBusy(s.id)
    try {
      await api.revokeSession(s.id)
      invalidate(key)
      toast.success('Session signed out')
    } catch (err) {
      toast.error("Couldn't sign out the session", errorMessage(err))
    } finally {
      setBusy(null)
    }
  }

  async function revokeAll() {
    if (!(await confirm({
      title: `Sign ${who} out everywhere?`,
      description: `Ends ${plural(sessions.length, 'session')}. ${isSelf ? 'This includes the browser you are using.' : 'They can sign in again unless you disable them.'}`,
      confirmLabel: 'Sign out everywhere',
      danger: true,
    }))) return
    setBusy('*')
    const results = await Promise.allSettled(sessions.map(s => api.revokeSession(s.id)))
    setBusy(null)
    invalidate(key)
    const failed = results.filter(r => r.status === 'rejected').length
    if (failed) toast.error(`Couldn't sign out ${plural(failed, 'session')}`)
    else toast.success(`${who} was signed out everywhere`)
  }

  if (error) return <ErrorAlert error={error} onRetry={refetch} title="Couldn't load sessions" />
  if (loading) {
    return (
      <div className="flex flex-col gap-2" aria-busy>
        {[0, 1, 2].map(i => <Skeleton key={i} className="h-16 rounded-card" />)}
      </div>
    )
  }
  if (sessions.length === 0) {
    return (
      <EmptyState
        compact
        tone="neutral"
        icon={<MonitorSmartphone />}
        title="No active sessions"
        description={`${who} isn't signed in anywhere right now.`}
      />
    )
  }

  return (
    <div className="flex flex-col gap-3">
      <div className="flex items-center justify-between gap-3">
        <span className="text-xs text-fg-muted">{plural(sessions.length, 'active session')}</span>
        <Button variant="danger" size="sm" leftIcon={<LogOut className="size-4" />} loading={busy === '*'} disabled={busy !== null && busy !== '*'} onClick={() => void revokeAll()}>
          Sign out everywhere
        </Button>
      </div>
      <ul className="divide-y divide-line rounded-card border border-line">
        {sessions.map(s => (
          <li key={s.id} className="flex items-start gap-3 px-3 py-3">
            <div className="min-w-0 flex-1">
              <div className="truncate text-sm font-medium text-fg" title={s.user_agent}>{shortUserAgent(s.user_agent)}</div>
              <div className="mt-1 grid grid-cols-2 gap-x-4 gap-y-0.5 text-xs text-fg-muted">
                <span>IP <span className="font-mono text-fg-secondary">{s.ip || '—'}</span></span>
                <span>Last seen <span className="text-fg-secondary"><When iso={s.last_seen_at} /></span></span>
                <span>Signed in <span className="text-fg-secondary"><When iso={s.created_at} /></span></span>
                <span>Expires <span className="text-fg-secondary"><When iso={s.expires_at} /></span></span>
              </div>
            </div>
            <Button variant="secondary" size="sm" loading={busy === s.id} disabled={busy !== null && busy !== s.id} onClick={() => void revoke(s)}>
              Sign out
            </Button>
          </li>
        ))}
      </ul>
    </div>
  )
}
