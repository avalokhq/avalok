import { useState } from 'react'
import Section from '../ui/Section'
import Button from '../ui/Button'
import Alert from '../ui/Alert'
import FormField from '../ui/FormField'
import { PasswordInput } from '../ui/Input'
import { useToast } from '../ui/feedbackContext'
import { api, ApiError, errorMessage } from '../../lib/api'
import { PASSWORD_CHANGED_KEY } from '../../lib/setup'
import { useSession } from '../../lib/session'

const MIN_LENGTH = 12

/** Change your local password. SSO-only users manage passwords at their identity provider. */
export default function PasswordForm() {
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const [again, setAgain] = useState('')
  const [error, setError] = useState<unknown>(null)
  const [pending, setPending] = useState(false)
  const toast = useToast()
  const { refresh } = useSession()

  const fields = error instanceof ApiError ? error.fieldErrors : {}
  const mismatch = again.length > 0 && next !== again
  const tooShort = next.length > 0 && next.length < MIN_LENGTH
  const currentError = fields.current ?? (error instanceof ApiError && error.status === 401 ? 'That is not your current password.' : undefined)
  const newError = fields.new ?? (tooShort ? `Use at least ${MIN_LENGTH} characters.` : undefined)
  const general = error != null && !currentError && !fields.new ? errorMessage(error) : undefined

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    if (!current || !next || mismatch || tooShort) return
    setPending(true)
    setError(null)
    try {
      await api.changePassword(current, next)
      localStorage.setItem(PASSWORD_CHANGED_KEY, '1')
      setCurrent('')
      setNext('')
      setAgain('')
      toast.success('Password changed')
      void refresh()
    } catch (err) {
      setError(err)
    } finally {
      setPending(false)
    }
  }

  return (
    <Section title="Password" description="For signing in with your username or email. Use a long, unique password. Changing it signs out your other sessions and revokes your API tokens.">
      <form id="password" onSubmit={submit} className="max-w-md scroll-mt-6 space-y-4 rounded-card border border-line bg-surface p-5 shadow-sm">
        {general && <Alert>{general}</Alert>}
        <FormField label="Current password" htmlFor="pw-current" error={currentError}>
          <PasswordInput id="pw-current" autoComplete="current-password" value={current} onChange={e => setCurrent(e.target.value)} aria-invalid={!!currentError} />
        </FormField>
        <FormField label="New password" htmlFor="pw-new" error={newError} help={`At least ${MIN_LENGTH} characters.`}>
          <PasswordInput id="pw-new" autoComplete="new-password" value={next} onChange={e => setNext(e.target.value)} aria-invalid={!!newError} />
        </FormField>
        <FormField label="Confirm new password" htmlFor="pw-again" error={mismatch ? "The passwords don't match." : undefined}>
          <PasswordInput id="pw-again" autoComplete="new-password" value={again} onChange={e => setAgain(e.target.value)} aria-invalid={mismatch} />
        </FormField>
        <Button type="submit" variant="primary" loading={pending} disabled={!current || !next || !again || mismatch || tooShort}>
          Change password
        </Button>
      </form>
    </Section>
  )
}
