import { useState } from 'react'
import { Link2, KeyRound, UserPlus } from 'lucide-react'
import Modal from '../ui/Modal'
import Button from '../ui/Button'
import FormField from '../ui/FormField'
import Input from '../ui/Input'
import SegmentedControl from '../ui/SegmentedControl'
import Alert from '../ui/Alert'
import { ErrorAlert } from '../forms/QueryState'
import { useToast } from '../ui/feedbackContext'
import { api, ApiError } from '../../lib/api'
import { invalidate } from '../../lib/query'
import { GLOBAL_ROLE_LABEL } from '../../lib/roles'
import type { GlobalRole, NewUserInput, OneTimeCredential as Cred } from '../../lib/types'
import RolePicker from './RolePicker'
import OneTimeCredential from './OneTimeCredential'
import { useAdminBlocked } from './useAdminBlocked'
import { ProductChecklist, TeamChecklist } from './AssignmentPicker'
import ExpiryField from './ExpiryField'
import { defaultGuestExpiry } from '../../lib/expiry'

type Mode = NewUserInput['mode']

/** Add one local user: details, role, what they can see, and how they get in (invite link or temporary password). */
export default function AddUserModal({ onClose }: { onClose: () => void }) {
  const toast = useToast()
  const adminBlocked = useAdminBlocked()
  const [email, setEmail] = useState('')
  const [name, setName] = useState('')
  const [role, setRole] = useState<GlobalRole>('member')
  const [mode, setMode] = useState<Mode>('invite')
  const [teams, setTeams] = useState<string[]>([])
  const [products, setProducts] = useState<string[]>([])
  const [expires, setExpires] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const [result, setResult] = useState<Cred | null>(null)
  const fe = error instanceof ApiError ? error.fieldErrors : {}
  const who = name.trim() || email.trim()

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setPending(true)
    setError(null)
    try {
      const res = await api.createUser({ email: email.trim(), name: name.trim(), role, mode, teams, products, expires_at: expires || undefined })
      invalidate('users', 'teams', 'products')
      toast.success(`${who} was added`)
      setResult(res)
    } catch (err) {
      setError(err)
    } finally {
      setPending(false)
    }
  }

  function another() {
    setEmail('')
    setName('')
    setResult(null)
    setError(null)
  }

  if (result) {
    return (
      <Modal
        title={`${who} was added`}
        description={`${GLOBAL_ROLE_LABEL[role]} · ${mode === 'invite' ? 'chooses a password with the link below' : 'signs in with the temporary password below'}`}
        onClose={onClose}
        dismissible={false}
        footer={<>
          <Button variant="secondary" leftIcon={<UserPlus />} onClick={another}>Add another</Button>
          <Button onClick={onClose}>Done</Button>
        </>}
      >
        <OneTimeCredential cred={result} who={who} />
      </Modal>
    )
  }

  const fullAccess = role === 'admin' || role === 'auditor'
  const productsHelp = fullAccess
    ? 'Not needed: this role already sees every product.'
    : role === 'guest'
      ? 'They can tail, read and search these products\' logs, without downloads.'
      : 'They can view these products\' logs. Make someone an owner with an access grant (Admin → Access).'

  function pickRole(r: GlobalRole) {
    setRole(r)
    if (r === 'guest' && !expires) setExpires(defaultGuestExpiry())
  }

  return (
    <Modal
      title="Add user"
      description="A local account that signs in with a username and password, without single sign-on."
      size="lg"
      onClose={onClose}
      dismissible={false}
      footer={<>
        <Button variant="secondary" onClick={onClose}>Cancel</Button>
        <Button type="submit" form="add-user" loading={pending} disabled={!email.trim()}>
          {mode === 'invite' ? 'Create invite link' : 'Create user'}
        </Button>
      </>}
    >
      <form id="add-user" onSubmit={submit} className="space-y-5" noValidate>
        {error != null && !Object.keys(fe).length && <ErrorAlert error={error} title="Couldn't add the user" />}
        <div className="grid gap-4 sm:grid-cols-2">
          <FormField label="Email" htmlFor="nu-email" required error={fe.email} help="Also their username.">
            <Input id="nu-email" type="email" autoComplete="off" autoFocus value={email} onChange={e => setEmail(e.target.value)} invalid={!!fe.email} />
          </FormField>
          <FormField label="Name" htmlFor="nu-name" hint="optional" error={fe.name}>
            <Input id="nu-name" autoComplete="off" value={name} onChange={e => setName(e.target.value)} />
          </FormField>
        </div>

        <FormField label="Role" error={fe.role}>
          <RolePicker value={role} onChange={pickRole} unavailable={adminBlocked ? { admin: adminBlocked } : undefined} />
        </FormField>

        <div className="grid gap-4 sm:grid-cols-2">
          <FormField label="Teams" hint="optional" help="Access grants given to these teams apply to them." error={fe.teams}>
            <TeamChecklist value={teams} onChange={setTeams} />
          </FormField>
          <FormField label="Products" hint="optional" help={productsHelp} error={fe.products}>
            <ProductChecklist value={products} onChange={setProducts} disabled={fullAccess} />
          </FormField>
        </div>

        <ExpiryField
          id="nu-expires"
          label="Account expires"
          value={expires}
          onChange={setExpires}
          required={role === 'guest'}
          error={fe.expires_at}
          help={role === 'guest' ? 'Guest accounts need an end date. The account is disabled at the end of that day.' : 'The account is disabled at the end of that day.'}
        />

        <FormField label="How they get in">
          <SegmentedControl<Mode>
            label="How they get in"
            value={mode}
            onChange={setMode}
            options={[
              { value: 'invite', label: <span className="flex items-center gap-1.5"><Link2 className="size-3.5" />Invite link</span> },
              { value: 'password', label: <span className="flex items-center gap-1.5"><KeyRound className="size-3.5" />Temporary password</span> },
            ]}
          />
        </FormField>
        <Alert tone="info">
          {mode === 'invite'
            ? 'You get a one-time link to send them. They choose their own password (valid for 7 days).'
            : 'You get a generated password to send them. They must change it when they first sign in.'}
        </Alert>
      </form>
    </Modal>
  )
}
