import { useMemo, useState } from 'react'
import { ApiError, api, errorMessage, itemsOf } from '../../lib/api'
import { useQuery } from '../../lib/query'
import type { User, UserDetail } from '../../lib/types'
import { ErrorAlert } from '../forms/QueryState'
import Alert from '../ui/Alert'
import Button from '../ui/Button'
import FormField from '../ui/FormField'
import Input, { Select } from '../ui/Input'
import Modal from '../ui/Modal'
import SegmentedControl from '../ui/SegmentedControl'
import Skeleton from '../ui/Skeleton'

type Match = 'email' | 'subject'

/**
 * Link a single sign-on account to a user by hand: by their email at the identity provider
 * (linked at their next sign-in) or by the provider's user ID (linked now).
 */
export default function AddSignInModal({ user, onClose, onSaved }: { user: User; onClose: () => void; onSaved: (u: UserDetail) => void }) {
  const providersQ = useQuery(['auth-providers'], api.listAuthProviders)
  const linked = useMemo(() => new Set(user.sso_providers ?? []), [user.sso_providers])
  const providers = itemsOf(providersQ.data).filter(p => !linked.has(p.id))
  const [provider, setProvider] = useState('')
  const [match, setMatch] = useState<Match>('email')
  const [value, setValue] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const chosen = provider || providers[0]?.id || ''
  const fe = error instanceof ApiError ? error.fieldErrors : {}
  const fieldErr = fe[match] ?? fe.provider
  const general = error != null && !fieldErr ? errorMessage(error) : undefined
  const formId = 'add-sign-in-form'

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    if (!chosen || !value.trim()) return
    setPending(true)
    setError(null)
    try {
      const next = await api.addUserIdentity(user.id, { provider: chosen, [match]: value.trim() })
      onSaved(next)
    } catch (err) {
      setError(err)
    } finally {
      setPending(false)
    }
  }

  return (
    <Modal
      title="Add a single sign-on account"
      description={`Use this when ${user.name || user.email} signs in to your identity provider with a different email, or to link them before their first sign-in.`}
      onClose={onClose}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>Cancel</Button>
          <Button type="submit" form={formId} loading={pending} disabled={!chosen || !value.trim()}>
            {match === 'email' ? 'Link at next sign-in' : 'Link now'}
          </Button>
        </>
      }
    >
      {providersQ.error != null ? (
        <ErrorAlert error={providersQ.error} onRetry={providersQ.refetch} title="Couldn't load sign-in providers" />
      ) : providersQ.loading ? (
        <Skeleton.Card />
      ) : providers.length === 0 ? (
        <Alert tone="info">
          {itemsOf(providersQ.data).length === 0
            ? 'No single sign-on provider is set up yet. Add one under Single sign-on first.'
            : 'This user is already linked to every provider.'}
        </Alert>
      ) : (
        <form id={formId} onSubmit={submit} className="space-y-4" noValidate>
          {general && <Alert>{general}</Alert>}
          <FormField label="Provider" htmlFor="sign-in-provider" error={fe.provider}>
            <Select id="sign-in-provider" value={chosen} onChange={e => setProvider(e.target.value)}>
              {providers.map(p => <option key={p.id} value={p.id}>{p.display_name} ({p.id})</option>)}
            </Select>
          </FormField>
          <FormField label="Match them by" htmlFor="sign-in-match">
            <SegmentedControl<Match>
              label="Match them by"
              value={match}
              onChange={m => { setMatch(m); setValue(''); setError(null) }}
              options={[{ value: 'email', label: 'Email at the provider' }, { value: 'subject', label: 'User ID at the provider' }]}
            />
          </FormField>
          {match === 'email' ? (
            <FormField
              label="Their email at the provider"
              htmlFor="sign-in-value"
              error={fieldErr}
              help="Their next sign-in with this email is linked to this account, even if it's an admin, but only when the provider marks the email verified or is set to trust emails. Otherwise use their user ID. Until then it shows as waiting."
            >
              <Input id="sign-in-value" type="email" autoFocus value={value} onChange={e => setValue(e.target.value)} invalid={!!fieldErr} placeholder="jo.smith@corp.example" />
            </FormField>
          ) : (
            <FormField
              label="Their user ID at the provider"
              htmlFor="sign-in-value"
              error={fieldErr}
              help="The OIDC sub claim, or the SAML NameID. Linked right away; find it in your identity provider, or in a test sign-in under Single sign-on."
            >
              <Input id="sign-in-value" autoFocus value={value} onChange={e => setValue(e.target.value)} invalid={!!fieldErr} className="font-mono" />
            </FormField>
          )}
        </form>
      )}
    </Modal>
  )
}
