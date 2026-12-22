import { useEffect, useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { ChevronDown, KeyRound, LogIn, ShieldCheck } from 'lucide-react'
import AuthLayout from '../components/Layout/AuthLayout'
import Alert from '../components/ui/Alert'
import Button from '../components/ui/Button'
import FormField from '../components/ui/FormField'
import Input, { PasswordInput } from '../components/ui/Input'
import Skeleton from '../components/ui/Skeleton'
import { ErrorAlert } from '../components/forms/QueryState'
import SecondFactorStep from '../components/auth/SecondFactorStep'
import { api, ApiError } from '../lib/api'
import { useQuery } from '../lib/query'
import type { LoginResult } from '../lib/types'
import { safeReturnTo } from '../lib/session'
import { useTheme } from '../lib/useTheme'
import { loginErrorText } from '../lib/loginErrors'
import { cn } from '../lib/cn'

/** Sign-in: SSO buttons first, then username and password for local users (plus a second factor). */
export default function LoginPage() {
  useTheme()
  const [params] = useSearchParams()
  const navigate = useNavigate()
  const returnTo = safeReturnTo(params.get('return_to'))
  const opts = useQuery(['auth-options'], api.authOptions, { staleMs: 0 })
  const providers = opts.data?.providers ?? []
  const hasSso = providers.length > 0
  const [showLocal, setShowLocal] = useState(false)
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [pending, setPending] = useState(false)
  const [formError, setFormError] = useState<string | null>(null)
  const [second, setSecond] = useState<LoginResult | null>(null)

  const urlError = params.get('error')
  const urlMessage = params.get('message')
  const banner = urlError ? loginErrorText(urlError, urlMessage) : null

  // Already signed in (e.g. the user hit Back): skip the form.
  useEffect(() => {
    let alive = true
    api.me().then(() => { if (alive && !urlError) navigate(returnTo, { replace: true }) }).catch(() => {})
    return () => { alive = false }
  }, [navigate, returnTo, urlError])

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault()
    if (!username.trim()) { setFormError('Enter your username or email.'); return }
    if (!password) { setFormError('Enter the password.'); return }
    setPending(true)
    setFormError(null)
    try {
      const res = await api.localLogin(username.trim(), password)
      if (res.step) {
        setSecond(res)
        setPassword('')
        setPending(false)
        return
      }
      done(res)
    } catch (err) {
      setFormError(err instanceof ApiError && err.status === 401
        ? 'That username or password is not correct.'
        : err instanceof ApiError ? err.detail : 'Sign-in failed. Try again.')
      setPending(false)
    }
  }

  function done(res: LoginResult) {
    // A temporary password from an admin must be replaced before anything else.
    navigate(res.must_change_password ? '/profile#password' : returnTo, { replace: true })
  }

  const localOpen = !hasSso || showLocal

  if (second) {
    return (
      <AuthLayout>
        <SecondFactorStep pending={second} onDone={done} onCancel={() => setSecond(null)} />
      </AuthLayout>
    )
  }

  return (
    <AuthLayout title="Sign in to Avalok" description="Live logs and log files from everything you run.">
      <div className="space-y-5">
        {banner && (
          <Alert tone={banner.tone} title={banner.title}>{banner.body}</Alert>
        )}

        {opts.data?.banner && (
          <div className="whitespace-pre-line rounded-card border border-line bg-surface-sunken px-3 py-2.5 text-xs text-fg-secondary">
            {opts.data.banner}
          </div>
        )}

        {opts.loading && (
          <div className="space-y-2">
            <Skeleton className="h-9 w-full !rounded-control" />
            <Skeleton className="h-9 w-full !rounded-control" />
          </div>
        )}

        {opts.error != null && !opts.data && <ErrorAlert error={opts.error} onRetry={opts.refetch} title="Can't load sign-in options" />}

        {hasSso && (
          <div className="space-y-2">
            {providers.map(p => (
              <a
                key={p.id}
                href={api.ssoLoginURL(p.id, returnTo)}
                className="flex h-10 w-full items-center justify-center gap-2 rounded-control border border-line-strong bg-surface text-sm font-medium text-fg shadow-xs transition-colors hover:bg-hover"
              >
                <ShieldCheck className="size-4 text-fg-muted" />
                Continue with {p.display_name}
              </a>
            ))}
          </div>
        )}

        {opts.data && opts.data.local && hasSso && (
          <button
            type="button"
            onClick={() => setShowLocal(s => !s)}
            aria-expanded={showLocal}
            className="mx-auto flex cursor-pointer items-center gap-1 rounded-control px-2 py-1 text-xs text-fg-muted transition-colors hover:text-fg"
          >
            <KeyRound className="size-3.5" />
            Sign in with username and password
            <ChevronDown className={cn('size-3.5 transition-transform', showLocal && 'rotate-180')} />
          </button>
        )}

        {opts.data?.local && localOpen && (
          <form onSubmit={onSubmit} className="space-y-4 animate-fade-in" noValidate>
            {formError && <Alert>{formError}</Alert>}
            <FormField label="Username or email" htmlFor="login-user">
              <Input id="login-user" autoComplete="username" value={username} autoFocus={!hasSso || showLocal} onChange={e => setUsername(e.target.value)} />
            </FormField>
            <FormField label="Password" htmlFor="login-pass">
              <PasswordInput
                id="login-pass"
                autoComplete="current-password"
                value={password}
                invalid={!!formError}
                onChange={e => setPassword(e.target.value)}
              />
            </FormField>
            <Button type="submit" size="lg" className="w-full" loading={pending} leftIcon={<LogIn />}>
              Sign in
            </Button>
          </form>
        )}

        {opts.data && !opts.data.local && !hasSso && (
          <Alert tone="warning" title="No way to sign in is configured">
            Local sign-in is turned off and no single sign-on provider is enabled. An operator can re-enable local
            sign-in in the Helm values (<code className="font-mono">auth.local.enabled</code>).
          </Alert>
        )}
      </div>
    </AuthLayout>
  )
}
