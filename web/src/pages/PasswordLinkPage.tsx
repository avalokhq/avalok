import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { KeyRound, LogIn } from 'lucide-react'
import AuthLayout from '../components/Layout/AuthLayout'
import SecondFactorStep from '../components/auth/SecondFactorStep'
import { ErrorAlert } from '../components/forms/QueryState'
import Alert from '../components/ui/Alert'
import Button from '../components/ui/Button'
import FormField from '../components/ui/FormField'
import Input, { PasswordInput } from '../components/ui/Input'
import Skeleton from '../components/ui/Skeleton'
import { api, ApiError, errorMessage } from '../lib/api'
import { formatDateTime, formatRelative } from '../lib/format'
import { useQuery } from '../lib/query'
import type { LoginResult } from '../lib/types'
import { useTheme } from '../lib/useTheme'

const MIN_LENGTH = 12

/** /invite/:token and /reset/:token: choose a password, then sign in (with two-factor when required). */
export default function PasswordLinkPage({ kind }: { kind: 'invite' | 'reset' }) {
  useTheme()
  const { token = '' } = useParams()
  const navigate = useNavigate()
  const info = useQuery(['password-link', token], () => api.passwordLink(token), { staleMs: 0 })
  const [password, setPassword] = useState('')
  const [again, setAgain] = useState('')
  const [touched, setTouched] = useState(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const [second, setSecond] = useState<LoginResult | null>(null)

  const invite = (info.data?.purpose ?? kind) === 'invite'
  const tooShort = password.length > 0 && password.length < MIN_LENGTH
  const mismatch = again.length > 0 && password !== again
  const fields = error instanceof ApiError ? error.fieldErrors : {}
  const passwordError = fields.password ?? (tooShort ? `Use at least ${MIN_LENGTH} characters.` : touched && !password ? 'Choose a password.' : undefined)
  const general = error != null && !fields.password ? errorMessage(error) : undefined
  const gone = info.error instanceof ApiError && (info.error.status === 410 || info.error.status === 404)

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setTouched(true)
    if (!password || tooShort || mismatch) return
    setPending(true)
    setError(null)
    try {
      const res = await api.usePasswordLink(token, password)
      if (res.step) setSecond(res)
      else navigate('/', { replace: true })
    } catch (err) {
      setError(err)
    } finally {
      setPending(false)
    }
  }

  if (second) {
    return (
      <AuthLayout>
        <Alert tone="success" className="mb-5">Your password is set.</Alert>
        <SecondFactorStep pending={second} onDone={() => navigate('/', { replace: true })} />
      </AuthLayout>
    )
  }

  // An invite for someone who already signs in with SSO adds a password to their existing account.
  const addsPassword = invite && !!info.data?.has_sso
  const title = addsPassword ? 'Add a password to your account' : invite ? 'Welcome to Avalok' : 'Choose a new password'
  return (
    <AuthLayout
      title={title}
      description={info.data ? (addsPassword ? `${info.data.email} can then sign in with a password as well as single sign-on.` : invite ? `Set a password to finish setting up ${info.data.email}.` : `For ${info.data.email}.`) : undefined}
      footer={<Link to="/login" className="rounded-control text-fg-secondary hover:text-fg">Back to sign-in</Link>}
    >
      {info.loading ? (
        <div className="space-y-3"><Skeleton.Line /><Skeleton className="h-9 w-full !rounded-control" /><Skeleton className="h-9 w-full !rounded-control" /></div>
      ) : gone ? (
        <Alert tone="warning" title={invite ? 'This invite link no longer works' : 'This reset link no longer works'}>
          It was already used, replaced by a newer link, or expired. Ask an Avalok admin for a new one.
        </Alert>
      ) : info.error != null || !info.data ? (
        <ErrorAlert error={info.error} onRetry={info.refetch} title="Couldn't open the link" />
      ) : !info.data.local_enabled ? (
        <Alert tone="warning" title="Local sign-in is turned off">
          An admin turned off username and password sign-in. Use single sign-on from the sign-in page instead.
        </Alert>
      ) : (
        <form onSubmit={submit} className="space-y-4" noValidate>
          {general && <Alert>{general}</Alert>}
          <FormField label="Username" htmlFor="link-user" help="You can also sign in with your email.">
            <Input id="link-user" value={info.data.username} readOnly autoComplete="username" />
          </FormField>
          <FormField label="New password" htmlFor="link-pass" error={passwordError} help={`At least ${MIN_LENGTH} characters.`}>
            <PasswordInput id="link-pass" autoComplete="new-password" autoFocus value={password} onChange={e => setPassword(e.target.value)} invalid={!!passwordError} />
          </FormField>
          <FormField label="Confirm password" htmlFor="link-again" error={mismatch ? "The passwords don't match." : undefined}>
            <PasswordInput id="link-again" autoComplete="new-password" value={again} onChange={e => setAgain(e.target.value)} invalid={mismatch} />
          </FormField>
          {info.data.mfa_required && (
            <Alert tone="info">Next you'll set up an authenticator app; your role requires two-factor authentication.</Alert>
          )}
          <Button type="submit" size="lg" className="w-full" loading={pending} leftIcon={invite ? <LogIn /> : <KeyRound />}>
            {invite ? 'Set password and sign in' : 'Save password and sign in'}
          </Button>
          <p className="text-center text-xs text-fg-muted" title={formatDateTime(info.data.expires_at)}>
            This link expires {formatRelative(info.data.expires_at)}.
          </p>
        </form>
      )}
    </AuthLayout>
  )
}
