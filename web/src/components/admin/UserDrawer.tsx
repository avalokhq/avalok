import { useState } from 'react'
import { Link } from 'react-router-dom'
import { KeyRound, Link2, LockOpen, Package, Pencil, Plus, ShieldOff, Trash2, Unlink, X } from 'lucide-react'
import { api, errorMessage, ApiError } from '../../lib/api'
import { formatDateTime, formatRelative } from '../../lib/format'
import { invalidate, setQueryData, useQuery } from '../../lib/query'
import { useCapabilities, useSession } from '../../lib/session'
import { GLOBAL_ROLES, GLOBAL_ROLE_HELP, GLOBAL_ROLE_LABEL, GLOBAL_ROLE_TONE } from '../../lib/roles'
import type { GlobalRole, OneTimeCredential as Cred, User, UserDetail } from '../../lib/types'
import Alert from '../ui/Alert'
import Badge from '../ui/Badge'
import Button from '../ui/Button'
import CopyButton from '../ui/CopyButton'
import Drawer from '../ui/Drawer'
import FormField from '../ui/FormField'
import Input, { Select } from '../ui/Input'
import Modal from '../ui/Modal'
import Skeleton from '../ui/Skeleton'
import { useConfirm, useToast } from '../ui/feedbackContext'
import Tabs from '../ui/Tabs'
import Toggle from '../ui/Toggle'
import { ErrorAlert } from '../forms/QueryState'
import type { AdminTab } from './adminHelpers'
import { PROVIDER_KIND_LABEL } from './adminHelpers'
import { TeamChecklist } from './AssignmentPicker'
import ExpiryField from './ExpiryField'
import { defaultGuestExpiry } from '../../lib/expiry'
import { LevelBadge } from './GrantBits'
import AddSignInModal from './AddSignInModal'
import OneTimeCredential from './OneTimeCredential'
import { Chips, SignInBadge, UserAvatar } from './UserBits'
import UserAccess from './UserAccess'
import UserSessions from './UserSessions'

type Panel = 'overview' | 'assignments' | 'access' | 'sessions'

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

function Row({ title, description, children }: { title: React.ReactNode; description?: React.ReactNode; children?: React.ReactNode }) {
  return (
    <div className="flex items-start justify-between gap-6 py-3">
      <div className="min-w-0">
        <div className="text-sm font-medium text-fg">{title}</div>
        {description && <div className="mt-0.5 text-xs text-fg-muted">{description}</div>}
      </div>
      {children && <div className="flex shrink-0 flex-wrap items-center justify-end gap-2">{children}</div>}
    </div>
  )
}

/** One user: who they are, role, how they sign in (password, 2FA, SSO links), assignments, access and sessions. */
export default function UserDrawer({ user, onClose, onChanged, onDeleted, onNavigate }: Props) {
  const { me } = useSession()
  const caps = useCapabilities()
  const canManage = caps.can('users.manage')
  const confirm = useConfirm()
  const toast = useToast()
  const detail = useQuery(['users', user.id, 'detail'], () => api.getUser(user.id))
  const d: UserDetail | undefined = detail.data
  const u: User = d ?? user
  const [panel, setPanel] = useState<Panel>('overview')
  const [busy, setBusy] = useState<string | null>(null)
  const [error, setError] = useState<unknown>(null)
  const [secret, setSecret] = useState<{ cred: Cred; kind: 'invite' | 'reset' } | null>(null)
  const [editing, setEditing] = useState(false)
  const [addingSignIn, setAddingSignIn] = useState(false)
  const isSelf = me.user.id === u.id
  const who = u.name || u.email
  const local = !!u.username
  const sso = u.sso_providers ?? []
  const builtinAdmin = u.username === 'admin'

  function applied(next: UserDetail) {
    setQueryData(['users', user.id, 'detail'], () => next)
    onChanged(next)
    invalidate('users')
  }

  async function run<T>(key: string, fn: () => Promise<T>, done?: (r: T) => void) {
    setBusy(key)
    setError(null)
    try {
      const r = await fn()
      done?.(r)
    } catch (err) {
      setError(err)
    } finally {
      setBusy(null)
    }
  }

  async function setRole(role: GlobalRole) {
    if (role === u.role) return
    if (role === 'admin' && !(await confirm({
      title: `Make ${who} an admin?`,
      description: 'Admins can see every log and change everything in Avalok, including other admins and sign-in settings.',
      confirmLabel: 'Make admin',
    }))) return
    // Guests need an expiry; give one a month out if the account has none.
    const expiry = role === 'guest' && !u.expires_at ? defaultGuestExpiry() : undefined
    await run('role', () => api.updateUser(u.id, { role, ...(expiry ? { expires_at: expiry } : {}) }), next => {
      applied(next)
      toast.success(`${who} is now ${GLOBAL_ROLE_LABEL[role] === 'Admin' ? 'an' : 'a'} ${GLOBAL_ROLE_LABEL[role]}`, expiry ? `The account expires ${formatRelative(expiry)}. Change it under Account expires.` : undefined)
    })
  }

  async function setExpiry(at: string) {
    await run('expiry', () => api.updateUser(u.id, { expires_at: at || null }), next => {
      applied(next)
      toast.success(at ? `${who}'s account expires ${formatRelative(at)}` : `${who}'s account no longer expires`)
    })
  }

  async function setDisabled(next: boolean) {
    if (next && !(await confirm({
      title: `Disable ${who}?`,
      description: 'They are signed out everywhere, their open live tails close within seconds, pending links stop working, and they can\'t sign in until you enable them again.',
      confirmLabel: 'Disable user',
      danger: true,
    }))) return
    await run('disabled', () => api.updateUser(u.id, { disabled: next }), r => {
      applied(r)
      toast.success(next ? `${who} is disabled` : `${who} is enabled`)
    })
  }

  async function reinvite() {
    await run('invite', () => api.reinviteUser(u.id), cred => {
      setSecret({ cred, kind: 'invite' })
      void detail.refetch()
    })
  }

  async function revokeInvite() {
    if (!(await confirm({ title: 'Revoke the invite link?', description: `The link stops working. You can create a new one for ${who} later.`, confirmLabel: 'Revoke', danger: true }))) return
    await run('revoke', () => api.revokeInvite(u.id), () => {
      toast.success('Invite link revoked')
      void detail.refetch()
    })
  }

  async function resetPassword(mode: 'link' | 'temporary') {
    if (mode === 'temporary' && !(await confirm({
      title: `Set a temporary password for ${who}?`,
      description: 'Their current password stops working and they are signed out everywhere. They must choose a new password when they sign in.',
      confirmLabel: 'Set temporary password',
      danger: true,
    }))) return
    await run(mode, () => api.resetUserPassword(u.id, mode), cred => setSecret({ cred, kind: 'reset' }))
  }

  async function addPassword(mode: 'invite' | 'temporary') {
    if (mode === 'temporary' && !(await confirm({
      title: `Set a temporary password for ${who}?`,
      description: 'They are signed out everywhere and must choose their own password at their next sign-in. Single sign-on keeps working.',
      confirmLabel: 'Set temporary password',
    }))) return
    await run('add:' + mode, () => api.addUserPassword(u.id, mode), cred => {
      setSecret({ cred, kind: mode === 'invite' ? 'invite' : 'reset' })
      void detail.refetch()
      invalidate('users')
    })
  }

  async function removePassword() {
    if (!(await confirm({
      title: `Remove ${who}'s password?`,
      description: `They can then only sign in with single sign-on (${sso.join(', ')}). Their two-factor setup and any pending password links are removed too.`,
      confirmLabel: 'Remove password',
      danger: true,
    }))) return
    await run('remove-password', () => api.removeUserPassword(u.id), r => {
      applied(r)
      toast.success('Password removed')
    })
  }

  async function cancelClaim(provider: string) {
    await run('claim:' + provider, () => api.deleteIdentityClaim(u.id, provider), r => {
      applied(r)
      toast.success('Pending link cancelled')
    })
  }

  async function unlock() {
    await run('unlock', () => api.unlockUser(u.id), r => {
      applied(r)
      toast.success(`${who} can sign in again`)
    })
  }

  async function resetMFA() {
    if (!(await confirm({
      title: `Reset two-factor authentication for ${who}?`,
      description: 'Their authenticator app and recovery codes stop working, and they are signed out everywhere. They set up a new authenticator at their next sign-in if their role requires it.',
      confirmLabel: 'Reset 2FA',
      danger: true,
    }))) return
    await run('mfa', () => api.resetUserMFA(u.id), r => {
      applied(r)
      toast.success('Two-factor authentication was reset')
    })
  }

  async function unlink(provider: string) {
    if (!(await confirm({ title: `Unlink ${provider}?`, description: `${who} can no longer sign in with ${provider}. If they sign in with it again and their email matches, it may be linked again.`, confirmLabel: 'Unlink', danger: true }))) return
    await run('unlink:' + provider, () => api.unlinkUserIdentity(u.id, provider), r => {
      applied(r)
      toast.success(`${provider} unlinked`)
    })
  }

  async function remove() {
    if (!(await confirm({
      title: `Delete ${who}?`,
      description: 'Their account, sessions, API tokens and assignments are removed. If they can still sign in with SSO, a new account is created the next time they do. To keep someone out, disable them instead.',
      confirmLabel: 'Delete user',
      danger: true,
    }))) return
    setBusy('delete')
    try {
      await api.deleteUser(u.id)
      invalidate('users', 'teams', 'products')
      toast.success(`${who} was deleted`)
      onDeleted(u.id)
    } catch (err) {
      toast.error("Couldn't delete the user", errorMessage(err))
    } finally {
      setBusy(null)
    }
  }

  // The server only sends locked_until while the lock is active.
  const locked = !!u.locked_until
  const lockedOut = d?.mfa_required && local && u.has_password && !u.mfa_enabled

  return (
    <Drawer
      size="lg"
      onClose={onClose}
      title={
        <span className="flex items-center gap-3">
          <UserAvatar user={u} />
          <span className="min-w-0 truncate">{who}</span>
        </span>
      }
      description={u.name ? u.email : undefined}
      actions={
        <div className="flex items-center gap-1.5">
          <Badge tone={GLOBAL_ROLE_TONE[u.role]}>{GLOBAL_ROLE_LABEL[u.role] ?? u.role}</Badge>
          {u.pending && <Badge tone="info" dot>Invited</Badge>}
          {u.disabled && <Badge tone="neutral" dot>Disabled</Badge>}
        </div>
      }
    >
      <Tabs
        variant="pill"
        active={panel}
        onChange={id => setPanel(id as Panel)}
        tabs={[
          { id: 'overview', label: 'Overview' },
          { id: 'assignments', label: 'Teams & products' },
          { id: 'access', label: 'Access' },
          { id: 'sessions', label: 'Sessions' },
        ]}
        className="mb-5"
      />

      {panel === 'overview' && (
        <div className="flex flex-col gap-6">
          {detail.error != null && !d && <ErrorAlert error={detail.error} onRetry={detail.refetch} title="Couldn't load the user" />}
          {error != null && <ErrorAlert error={error} title="That didn't work" />}

          <dl className="divide-y divide-line">
            <Field label="Email">{u.email || '—'}</Field>
            {local && <Field label="Username"><span className="font-mono text-xs">{u.username}</span></Field>}
            <Field label="Created as"><SignInBadge user={u} /></Field>
            {sso.length > 0 && <Field label="IdP groups"><Chips values={u.groups} empty="None received at last sign-in" /></Field>}
            <Field label="Last sign-in">
              <span className="tabular-nums" title={u.last_login_at ? formatDateTime(u.last_login_at) : undefined}>
                {u.last_login_at ? formatRelative(u.last_login_at) : 'Never'}
              </span>
            </Field>
            <Field label="Created">
              <span className="tabular-nums">{formatDateTime(u.created_at)}</span>
              {u.created_by && <span className="text-fg-muted"> by {u.created_by}</span>}
            </Field>
            <Field label="User ID">
              <span className="flex items-center gap-1">
                <code className="truncate font-mono text-xs text-fg-secondary">{u.id}</code>
                <CopyButton value={u.id} label="Copy user ID" size="xs" />
              </span>
            </Field>
          </dl>
          {local && canManage && (
            <div className="-mt-4">
              <Button size="sm" variant="ghost" leftIcon={<Pencil />} onClick={() => setEditing(true)}>Edit name and email</Button>
            </div>
          )}

          <section>
            <h3 className="mb-1 text-sm font-semibold text-fg">Role</h3>
            <div className="flex flex-wrap items-start gap-4">
              <div className="w-56">
                <Select
                  aria-label="Role"
                  value={u.role}
                  disabled={!canManage || isSelf || busy !== null}
                  onChange={e => void setRole(e.target.value as GlobalRole)}
                >
                  {GLOBAL_ROLES.map(r => <option key={r} value={r}>{GLOBAL_ROLE_LABEL[r]}</option>)}
                </Select>
              </div>
              <p className="min-w-0 flex-1 text-xs text-fg-muted">{GLOBAL_ROLE_HELP[u.role]}</p>
            </div>
            {isSelf && <p className="mt-2 text-xs text-fg-secondary">You can't change your own role.</p>}
            {u.role_from_idp && (
              <p className="mt-2 text-xs text-fg-secondary">
                This role comes from the user's groups at the identity provider (<code className="font-mono">role_groups</code>). Changing it here stops it following the IdP.
              </p>
            )}
          </section>

          <section>
            <h3 className="mb-1 text-sm font-semibold text-fg">Account expires</h3>
            <div className="flex flex-wrap items-end gap-3">
              <div className="w-56">
                <ExpiryField
                  id="user-expires"
                  label="Date"
                  value={u.expires_at ?? ''}
                  onChange={at => { if (at) void setExpiry(at) }}
                  required={u.role === 'guest'}
                  disabled={!canManage || isSelf || busy !== null}
                />
              </div>
              {u.expires_at && u.role !== 'guest' && canManage && !isSelf && (
                <Button size="sm" variant="ghost" loading={busy === 'expiry'} onClick={() => void setExpiry('')}>Never expire</Button>
              )}
            </div>
            <p className="mt-2 text-xs text-fg-muted">
              {u.expires_at
                ? <>The account is disabled {formatRelative(u.expires_at)}: they are signed out and can't sign in until you change the date.</>
                : 'The account never expires.'}
              {u.role === 'guest' && ' Guest accounts always have an expiry date.'}
            </p>
          </section>

          {!local && (
            <section>
              <h3 className="mb-1 text-sm font-semibold text-fg">Password</h3>
              <Row
                title="No password"
                description="They sign in with single sign-on only. Give this same account a password, for example when moving away from your identity provider; their teams, products and history stay."
              >
                {canManage && <>
                  <Button size="sm" variant="ghost" loading={busy === 'add:temporary'} disabled={u.disabled} onClick={() => void addPassword('temporary')}>Temporary password</Button>
                  <Button size="sm" variant="secondary" leftIcon={<KeyRound />} loading={busy === 'add:invite'} disabled={u.disabled} onClick={() => void addPassword('invite')}>Set a password</Button>
                </>}
              </Row>
            </section>
          )}

          {local && (
            <section>
              <h3 className="mb-1 text-sm font-semibold text-fg">Password & two-factor</h3>
              <div className="divide-y divide-line">
                {u.pending ? (
                  <Row
                    title="Invite not accepted yet"
                    description={d?.invite_expires_at
                      ? <>The link expires {formatRelative(d.invite_expires_at)}. Lost it? Create a new one; the old link stops working.</>
                      : 'The invite link expired or was revoked. Create a new one to send.'}
                  >
                    {canManage && <>
                      {d?.invite_expires_at && <Button size="sm" variant="ghost" loading={busy === 'revoke'} onClick={() => void revokeInvite()}>Revoke</Button>}
                      <Button size="sm" variant="secondary" leftIcon={<Link2 />} loading={busy === 'invite'} disabled={u.disabled} onClick={() => void reinvite()}>New invite link</Button>
                    </>}
                  </Row>
                ) : (
                  <Row
                    title="Password"
                    description={sso.length > 0 && !builtinAdmin
                      ? 'Send a reset link, set a temporary password, or remove it so they only use single sign-on.'
                      : 'Send a reset link, or set a temporary password they must change.'}
                  >
                    {canManage && !isSelf && <>
                      {sso.length > 0 && !builtinAdmin && (
                        <Button size="sm" variant="ghost" loading={busy === 'remove-password'} onClick={() => void removePassword()}>Remove</Button>
                      )}
                      <Button size="sm" variant="ghost" loading={busy === 'temporary'} onClick={() => void resetPassword('temporary')}>Temporary password</Button>
                      <Button size="sm" variant="secondary" leftIcon={<KeyRound />} loading={busy === 'link'} onClick={() => void resetPassword('link')}>Reset link</Button>
                    </>}
                  </Row>
                )}
                {locked && (
                  <Row title={<span className="text-warning">Locked out</span>} description={<>Too many wrong passwords or codes. Unlocks by itself {formatRelative(u.locked_until)}.</>}>
                    {canManage && <Button size="sm" variant="secondary" leftIcon={<LockOpen />} loading={busy === 'unlock'} onClick={() => void unlock()}>Unlock</Button>}
                  </Row>
                )}
                <Row
                  title={<span className="flex items-center gap-2">Two-factor authentication {u.mfa_enabled ? <Badge tone="success" dot>On</Badge> : <Badge tone="neutral" dot>Off</Badge>}</span>}
                  description={u.mfa_enabled
                    ? 'Signs in with an authenticator app code after the password.'
                    : lockedOut
                      ? 'Their role requires it: they will set it up at their next sign-in.'
                      : 'They can turn it on in their profile.'}
                >
                  {canManage && !isSelf && u.mfa_enabled && (
                    <Button size="sm" variant="ghost" leftIcon={<ShieldOff />} loading={busy === 'mfa'} onClick={() => void resetMFA()}>Reset 2FA</Button>
                  )}
                </Row>
              </div>
            </section>
          )}

          <section>
            <div className="mb-1 flex items-center justify-between gap-3">
              <h3 className="text-sm font-semibold text-fg">Single sign-on</h3>
              {canManage && d && (
                <Button size="sm" variant="ghost" leftIcon={<Plus />} onClick={() => setAddingSignIn(true)}>Add sign-in</Button>
              )}
            </div>
            {!d ? (
              <Skeleton.Line width="w-48" />
            ) : (d.identities ?? []).length === 0 && (d.identity_claims ?? []).length === 0 ? (
              <p className="py-2 text-xs text-fg-muted">
                No single sign-on account linked. When they sign in with SSO using <span className="font-medium text-fg-secondary">{u.email}</span>, it links to this account automatically (unless they're an admin). Different email at the identity provider? Use Add sign-in.
              </p>
            ) : (
              <div className="divide-y divide-line">
                {(d.identity_claims ?? []).map(c => (
                  <Row
                    key={'claim:' + c.provider}
                    title={<span className="flex items-center gap-2"><Badge tone="warning" dot>Waiting</Badge><span className="font-mono text-xs">{c.provider}</span></span>}
                    description={<>Links at their next sign-in as <span className="font-medium text-fg-secondary">{c.email}</span> · added {formatRelative(c.created_at)}{c.created_by && <> by {c.created_by}</>}</>}
                  >
                    {canManage && (
                      <Button size="sm" variant="ghost" leftIcon={<X />} loading={busy === 'claim:' + c.provider} onClick={() => void cancelClaim(c.provider)}>Cancel</Button>
                    )}
                  </Row>
                ))}
                {(d.identities ?? []).map(id => (
                  <Row
                    key={id.provider}
                    title={<span className="flex items-center gap-2"><Badge tone="info">{PROVIDER_KIND_LABEL[id.provider_kind] ?? id.provider_kind}</Badge><span className="font-mono text-xs">{id.provider}</span></span>}
                    description={<>{id.email || 'No email'} · linked {formatRelative(id.linked_at)}{id.last_login_at && <> · last used {formatRelative(id.last_login_at)}</>}</>}
                  >
                    {canManage && (
                      <Button size="sm" variant="ghost" leftIcon={<Unlink />} loading={busy === 'unlink:' + id.provider} onClick={() => void unlink(id.provider)}>Unlink</Button>
                    )}
                  </Row>
                ))}
              </div>
            )}
          </section>

          <section>
            <h3 className="mb-1 text-sm font-semibold text-fg">Account</h3>
            <Row title="Disabled" description={isSelf ? "You can't disable your own account." : 'Blocks sign-in and API tokens, and ends their sessions.'}>
              <Toggle label="Disabled" checked={u.disabled} disabled={!canManage || busy !== null || (isSelf && !u.disabled)} onChange={v => void setDisabled(v)} />
            </Row>
          </section>

          {canManage && (
            <section className="rounded-card border border-danger-line p-4">
              <div className="flex items-start justify-between gap-4">
                <div className="min-w-0">
                  <h3 className="text-sm font-semibold text-fg">Delete user</h3>
                  <p className="mt-0.5 text-xs text-fg-muted">
                    {isSelf ? "You can't delete your own account." : 'Removes the account, its sessions, API tokens and assignments. Audit events are kept.'}
                  </p>
                </div>
                <Button variant="danger" size="sm" leftIcon={<Trash2 className="size-4" />} loading={busy === 'delete'} disabled={isSelf || (busy !== null && busy !== 'delete')} onClick={() => void remove()}>
                  Delete
                </Button>
              </div>
            </section>
          )}
        </div>
      )}

      {panel === 'assignments' && <Assignments user={u} detail={d} canManage={canManage} loadError={detail.error} onRetry={detail.refetch} onSaved={applied} />}
      {panel === 'access' && <UserAccess user={u} onNavigate={onNavigate} />}
      {panel === 'sessions' && <UserSessions user={u} isSelf={isSelf} />}

      {secret && (
        <Modal
          title={secret.kind === 'invite' ? `New invite link for ${who}` : `Password reset for ${who}`}
          onClose={() => setSecret(null)}
          dismissible={false}
          footer={<Button onClick={() => setSecret(null)}>Done</Button>}
        >
          <OneTimeCredential cred={secret.cred} who={who} kind={secret.kind} />
        </Modal>
      )}
      {addingSignIn && d && (
        <AddSignInModal
          user={d}
          onClose={() => setAddingSignIn(false)}
          onSaved={next => { applied(next); setAddingSignIn(false); toast.success('Sign-in added') }}
        />
      )}
      {editing && d && <EditDetails user={d} onClose={() => setEditing(false)} onSaved={next => { applied(next); setEditing(false); toast.success('Saved') }} />}
    </Drawer>
  )
}

/** Teams (editable) and the products access grants give the user. */
function Assignments({ user, detail, canManage, loadError, onRetry, onSaved }: {
  user: User; detail?: UserDetail; canManage: boolean; loadError: unknown; onRetry: () => void; onSaved: (u: UserDetail) => void
}) {
  const toast = useToast()
  const [teams, setTeams] = useState<string[] | null>(null)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<unknown>(null)
  if (loadError != null && !detail) return <ErrorAlert error={loadError} onRetry={onRetry} title="Couldn't load assignments" />
  if (!detail) return <Skeleton className="h-40 rounded-card" />
  const current = teams ?? detail.team_ids
  const dirty = teams !== null && (teams.length !== detail.team_ids.length || teams.some(t => !detail.team_ids.includes(t)))
  const everything = user.role === 'admin' || user.role === 'auditor'

  async function save() {
    setSaving(true)
    setError(null)
    try {
      const next = await api.updateUser(user.id, { team_ids: current })
      onSaved(next)
      setTeams(null)
      invalidate('teams')
      toast.success('Teams saved')
    } catch (err) {
      setError(err)
    } finally {
      setSaving(false)
    }
  }

  return (
    <div className="flex flex-col gap-6">
      {everything && (
        <Alert tone="info" title={`${GLOBAL_ROLE_LABEL[user.role]} sees every log`}>
          Teams and access grants still matter if their role changes later.
        </Alert>
      )}
      <section>
        <h3 className="text-sm font-semibold text-fg">Teams</h3>
        <p className="mb-3 mt-0.5 text-xs text-fg-muted">
          Direct memberships. Teams matched through IdP groups are listed under Access.
        </p>
        <TeamChecklist value={current} onChange={setTeams} disabled={!canManage} />
        {error != null && <ErrorAlert error={error} title="Couldn't save teams" className="mt-3" />}
        {dirty && canManage && (
          <div className="mt-3 flex justify-end gap-2">
            <Button variant="secondary" size="sm" onClick={() => setTeams(null)} disabled={saving}>Discard</Button>
            <Button size="sm" onClick={() => void save()} loading={saving}>Save teams</Button>
          </div>
        )}
      </section>
      <section>
        <h3 className="text-sm font-semibold text-fg">Products</h3>
        <p className="mb-3 mt-0.5 text-xs text-fg-muted">From access grants, directly or through teams. Change them under Admin › Access or on the product's Access tab.</p>
        {detail.products.length === 0 ? (
          <p className="text-xs text-fg-muted">No access to any product.</p>
        ) : (
          <ul className="divide-y divide-line rounded-card border border-line">
            {detail.products.map(p => (
              <li key={p.id} className="flex items-center gap-3 px-3 py-2">
                <Package className="size-4 shrink-0 text-fg-muted" />
                <Link to={`/products/${encodeURIComponent(p.id)}?tab=access`} className="min-w-0 flex-1 truncate text-sm text-fg hover:underline">{p.name}</Link>
                <LevelBadge level={p.level} />
              </li>
            ))}
          </ul>
        )}
      </section>
    </div>
  )
}

/** Name and email of a local user (SSO users get these from their IdP). */
function EditDetails({ user, onClose, onSaved }: { user: UserDetail; onClose: () => void; onSaved: (u: UserDetail) => void }) {
  const [name, setName] = useState(user.name)
  const [email, setEmail] = useState(user.email)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const fe = error instanceof ApiError ? error.fieldErrors : {}

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setSaving(true)
    setError(null)
    try {
      onSaved(await api.updateUser(user.id, { name: name.trim(), email: email.trim() }))
    } catch (err) {
      setError(err)
    } finally {
      setSaving(false)
    }
  }

  return (
    <Modal
      title="Edit name and email"
      onClose={onClose}
      footer={<>
        <Button variant="secondary" onClick={onClose}>Cancel</Button>
        <Button type="submit" form="edit-user" loading={saving} disabled={!email.trim()}>Save</Button>
      </>}
    >
      <form id="edit-user" onSubmit={submit} className="space-y-4" noValidate>
        {error != null && !Object.keys(fe).length && <ErrorAlert error={error} title="Couldn't save" />}
        <FormField label="Name" htmlFor="eu-name" error={fe.name}>
          <Input id="eu-name" value={name} onChange={e => setName(e.target.value)} autoFocus />
        </FormField>
        <FormField label="Email" htmlFor="eu-email" error={fe.email} help="Their username stays the same; they can sign in with either.">
          <Input id="eu-email" type="email" value={email} onChange={e => setEmail(e.target.value)} invalid={!!fe.email} />
        </FormField>
      </form>
    </Modal>
  )
}
