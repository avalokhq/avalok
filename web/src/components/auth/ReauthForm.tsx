import { useState } from 'react'
import { ApiError, errorMessage } from '../../lib/api'
import Alert from '../ui/Alert'
import Button from '../ui/Button'
import FormField from '../ui/FormField'
import Input, { PasswordInput } from '../ui/Input'

export interface ReauthBody {
  password?: string
  code?: string
}

interface Props {
  needsPassword: boolean
  needsCode: boolean
  submitLabel: string
  danger?: boolean
  onSubmit: (body: ReauthBody) => Promise<void>
  onCancel: () => void
}

/** Confirm it's really you (password and/or authenticator code) before a sensitive change. */
export default function ReauthForm({ needsPassword, needsCode, submitLabel, danger, onSubmit, onCancel }: Props) {
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const fe = error instanceof ApiError ? error.fieldErrors : {}
  const general = error != null && !fe.password && !fe.code ? errorMessage(error) : undefined

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setPending(true)
    setError(null)
    try {
      await onSubmit({ password: needsPassword ? password : undefined, code: needsCode ? code.trim() : undefined })
    } catch (err) {
      setError(err)
    } finally {
      setPending(false)
    }
  }

  return (
    <form onSubmit={submit} className="space-y-4" noValidate>
      {general && <Alert>{general}</Alert>}
      {needsPassword && (
        <FormField label="Your password" htmlFor="reauth-password" error={fe.password}>
          <PasswordInput id="reauth-password" autoComplete="current-password" autoFocus value={password} onChange={e => setPassword(e.target.value)} invalid={!!fe.password} />
        </FormField>
      )}
      {needsCode && (
        <FormField label="Authentication code" htmlFor="reauth-code" error={fe.code} help="From your authenticator app, or a recovery code.">
          <Input
            id="reauth-code"
            autoComplete="one-time-code"
            autoFocus={!needsPassword}
            value={code}
            onChange={e => setCode(e.target.value)}
            invalid={!!fe.code}
            className="font-mono tracking-widest"
          />
        </FormField>
      )}
      {!needsPassword && !needsCode && <p className="text-sm text-fg-secondary">Continue?</p>}
      <div className="flex justify-end gap-2">
        <Button variant="secondary" onClick={onCancel}>Cancel</Button>
        <Button type="submit" variant={danger ? 'destructive' : 'primary'} loading={pending}>{submitLabel}</Button>
      </div>
    </form>
  )
}
