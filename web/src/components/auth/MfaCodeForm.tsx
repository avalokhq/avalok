import { useState } from 'react'
import { KeyRound, ShieldCheck } from 'lucide-react'
import { ApiError, errorMessage } from '../../lib/api'
import Alert from '../ui/Alert'
import Button from '../ui/Button'
import FormField from '../ui/FormField'
import Input from '../ui/Input'

interface Props {
  /** Called with the trimmed code; throw to show the error. */
  onSubmit: (code: string) => Promise<void>
  /** Offer "Use a recovery code" (sign-in, re-auth); not while setting up. */
  allowRecovery?: boolean
  submitLabel?: string
  autoFocus?: boolean
  /** Extra buttons next to submit (e.g. Back). */
  secondary?: React.ReactNode
}

/** Six-digit authenticator code, with an optional switch to a recovery code. */
export default function MfaCodeForm({ onSubmit, allowRecovery = false, submitLabel = 'Verify', autoFocus = true, secondary }: Props) {
  const [code, setCode] = useState('')
  const [recovery, setRecovery] = useState(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>(null)

  const [missing, setMissing] = useState(false)
  const fieldError = (missing ? (recovery ? 'Enter a recovery code.' : 'Enter the 6-digit code.') : undefined)
    ?? (error instanceof ApiError ? error.fieldErrors.code : undefined)
  const general = error != null && !fieldError ? errorMessage(error) : undefined

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    const v = code.trim()
    setMissing(!v)
    if (!v) return
    setPending(true)
    setError(null)
    try {
      await onSubmit(v)
    } catch (err) {
      setError(err)
      setCode('')
    } finally {
      setPending(false)
    }
  }

  return (
    <form onSubmit={submit} className="space-y-4" noValidate>
      {general && <Alert>{general}</Alert>}
      <FormField
        label={recovery ? 'Recovery code' : 'Authentication code'}
        htmlFor="mfa-code"
        error={fieldError}
        help={recovery ? 'One of the codes you saved when you turned on two-factor. Each works once.' : 'From your authenticator app.'}
      >
        <Input
          id="mfa-code"
          key={recovery ? 'recovery' : 'totp'}
          value={code}
          onChange={e => setCode(e.target.value)}
          autoFocus={autoFocus}
          autoComplete={recovery ? 'off' : 'one-time-code'}
          inputMode={recovery ? 'text' : 'numeric'}
          maxLength={recovery ? 32 : 7}
          placeholder={recovery ? 'xxxxx-xxxxx' : '123456'}
          invalid={!!fieldError}
          className="font-mono tracking-widest"
        />
      </FormField>
      <div className="flex flex-wrap items-center gap-2">
        <Button type="submit" loading={pending} leftIcon={<ShieldCheck />}>{submitLabel}</Button>
        {secondary}
        {allowRecovery && (
          <Button
            variant="ghost"
            size="sm"
            className="ml-auto"
            leftIcon={<KeyRound />}
            onClick={() => { setRecovery(r => !r); setCode(''); setError(null); setMissing(false) }}
          >
            {recovery ? 'Use the app instead' : 'Use a recovery code'}
          </Button>
        )}
      </div>
    </form>
  )
}
