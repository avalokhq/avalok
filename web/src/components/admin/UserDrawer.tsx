import { useState } from 'react'
import { Trash2 } from 'lucide-react'
import { api, errorMessage } from '../../lib/api'
import { formatDateTime, formatRelative } from '../../lib/format'
import { invalidate } from '../../lib/query'
import { useSession } from '../../lib/session'
import type { User } from '../../lib/types'
import Alert from '../ui/Alert'
import Badge from '../ui/Badge'
import Button from '../ui/Button'
import CopyButton from '../ui/CopyButton'
import Drawer from '../ui/Drawer'
import { useConfirm, useToast } from '../ui/feedbackContext'
import Tabs from '../ui/Tabs'
import Toggle from '../ui/Toggle'
import type { AdminTab } from './adminHelpers'
import { Chips, SignInBadge, UserAvatar } from './UserBits'
import UserAccess from './UserAccess'
import UserSessions from './UserSessions'
import UserSignIn from './UserSignIn'

type Panel = 'overview' | 'access' | 'sessions' | 'sign-in'

interface Props {
  user: User
  onClose: () => void
  onChanged: (u: User) => void
  onDeleted: (id: string) => void
  onNavigate: (tab: AdminTab) => void
}

function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="grid grid-cols-3 gap-3 py-2">
      <dt className="text-xs text-fg-muted">{label}</dt>
      <dd className="col-span-2 min-w-0 text-sm text-fg">{children}</dd>
    </div>
  )
}

export default function UserDrawer({ user, onClose, onChanged, onDeleted, onNavigate }: Props) {
  const { me } = useSession()
  const confirm = useConfirm()
  const toast = useToast()
  const [panel, setPanel] = useState<Panel>('overview')
  const [busy, setBusy] = useState<'admin' | 'disabled' | 'delete' | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [adminLocked, setAdminLocked] = useState(false)
  const isSelf = me.user.id === user.id
  const who = user.name || user.email

  async function setAdmin(next: boolean) {
    setBusy('admin')
    setError(null)
    try {
      const u = await api.updateUser(user.id, { is_admin: next })
      onChanged(u)
      invalidate('users')
      if (!next && u.is_admin) {
        // The server ignores is_admin when admin comes from admin_groups / admin_emails.
        setAdminLocked(true)
      } else {
        toast.success(next ? `${who} is now an admin` : `${who} is no longer an admin`)
      }
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(null)
    }
  }

  async function setDisabled(next: boolean) {
    if (next && !(await confirm({
      title: `Disable ${who}?`,
      description: 'They are signed out everywhere, their open live tails close within seconds, and they can\'t sign in until you enable them again.',
      confirmLabel: 'Disable user',
      danger: true,
    }))) return
    setBusy('disabled')
    setError(null)
    try {
      const u = await api.updateUser(user.id, { disabled: next })
      onChanged(u)
      invalidate('users')
      toast.success(next ? `${who} is disabled` : `${who} is enabled`)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(null)
    }
  }

  async function remove() {
    if (!(await confirm({
      title: `Delete ${who}?`,
      description: 'Their account, sessions and API tokens are removed. If they can still sign in with SSO, a new account is created the next time they do. To keep someone out, disable them instead.',
      confirmLabel: 'Delete user',
      danger: true,
    }))) return
    setBusy('delete')
    try {
      await api.deleteUser(user.id)
      invalidate('users', 'teams')
      toast.success(`${who} was deleted`)
      onDeleted(user.id)
    } catch (err) {
      toast.error("Couldn't delete the user", errorMessage(err))
    } finally {
      setBusy(null)
    }
  }

  return (
    <Drawer
      size="lg"
      onClose={onClose}
      title={
        <span className="flex items-center gap-3">
          <UserAvatar user={user} />
          <span className="min-w-0 truncate">{who}</span>
        </span>
      }
      description={user.name ? user.email : undefined}
      actions={
        <div className="flex items-center gap-1.5">
          {user.is_admin && <Badge tone="accent">Admin</Badge>}
          {user.disabled && <Badge tone="neutral" dot>Disabled</Badge>}
        </div>
      }
    >
      <Tabs
        variant="pill"
        active={panel}
        onChange={id => setPanel(id as Panel)}
        tabs={[
          { id: 'overview', label: 'Overview' },
          { id: 'access', label: 'Access' },
          { id: 'sessions', label: 'Sessions' },
          { id: 'sign-in', label: 'Sign-in details' },
        ]}
        className="mb-5"
      />

      {panel === 'overview' && (
        <div className="flex flex-col gap-6">
          <dl className="divide-y divide-line">
            <Field label="Email">{user.email || '—'}</Field>
            <Field label="Signs in with"><SignInBadge user={user} /></Field>
            <Field label="IdP groups and roles"><Chips values={user.groups} empty="None received at last sign-in" /></Field>
            <Field label="Last sign-in">
              <span className="tabular-nums" title={user.last_login_at ? formatDateTime(user.last_login_at) : undefined}>
                {user.last_login_at ? formatRelative(user.last_login_at) : 'Never'}
              </span>
            </Field>
            <Field label="Created"><span className="tabular-nums">{formatDateTime(user.created_at)}</span></Field>
            <Field label="User ID">
              <span className="flex items-center gap-1">
                <code className="truncate font-mono text-xs text-fg-secondary">{user.id}</code>
                <CopyButton value={user.id} label="Copy user ID" size="xs" />
              </span>
            </Field>
          </dl>

          {error && <Alert tone="danger">{error}</Alert>}

          <section>
            <h3 className="mb-1 text-sm font-semibold text-fg">Permissions</h3>
            <div className="divide-y divide-line">
              <div className="flex items-start justify-between gap-6 py-3">
                <div className="min-w-0">
                  <div className="text-sm font-medium text-fg">Avalok admin</div>
                  <div className="mt-0.5 text-xs text-fg-muted">
                    Full access to every source and to this Admin area. Admins granted through <code className="font-mono">admin_groups</code> or <code className="font-mono">admin_emails</code> in Helm can only be demoted there.
                  </div>
                  {isSelf && <div className="mt-1 text-xs text-fg-secondary">You can't remove your own admin rights.</div>}
                </div>
                <Toggle
                  label="Avalok admin"
                  checked={user.is_admin}
                  disabled={busy !== null || (isSelf && user.is_admin)}
                  onChange={v => void setAdmin(v)}
                />
              </div>
              {adminLocked && (
                <Alert tone="warning" title="Still an admin" className="my-2">
                  {who} gets admin from an admin group or email in the server configuration. Remove them from <code className="font-mono">admin_groups</code> / <code className="font-mono">admin_emails</code> (Helm or env) to demote them.
                </Alert>
              )}
              <div className="flex items-start justify-between gap-6 py-3">
                <div className="min-w-0">
                  <div className="text-sm font-medium text-fg">Disabled</div>
                  <div className="mt-0.5 text-xs text-fg-muted">Blocks sign-in and API tokens, and ends their sessions.</div>
                  {isSelf && <div className="mt-1 text-xs text-fg-secondary">You can't disable your own account.</div>}
                </div>
                <Toggle
                  label="Disabled"
                  checked={user.disabled}
                  disabled={busy !== null || (isSelf && !user.disabled)}
                  onChange={v => void setDisabled(v)}
                />
              </div>
            </div>
          </section>

          <section className="rounded-card border border-danger-line p-4">
            <div className="flex items-start justify-between gap-4">
              <div className="min-w-0">
                <h3 className="text-sm font-semibold text-fg">Delete user</h3>
                <p className="mt-0.5 text-xs text-fg-muted">
                  {isSelf ? "You can't delete your own account." : 'Removes the account, its sessions and API tokens. Audit events are kept.'}
                </p>
              </div>
              <Button variant="danger" size="sm" leftIcon={<Trash2 className="size-4" />} loading={busy === 'delete'} disabled={isSelf || (busy !== null && busy !== 'delete')} onClick={() => void remove()}>
                Delete
              </Button>
            </div>
          </section>
        </div>
      )}

      {panel === 'access' && <UserAccess user={user} onNavigate={onNavigate} />}
      {panel === 'sessions' && <UserSessions user={user} isSelf={isSelf} />}
      {panel === 'sign-in' && <UserSignIn user={user} />}
    </Drawer>
  )
}
