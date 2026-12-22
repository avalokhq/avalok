import { useEffect, useState } from 'react'
import { ArrowLeft } from 'lucide-react'
import { api, errorMessage } from '../../lib/api'
import type { LoginResult, MFASetup } from '../../lib/types'
import Alert from '../ui/Alert'
import Button from '../ui/Button'
import Skeleton from '../ui/Skeleton'
import MfaCodeForm from './MfaCodeForm'
import MfaSetupForm from './MfaSetupForm'
import RecoveryCodes from './RecoveryCodes'

interface Props {
  /** The response that asked for a second step (step "mfa" or "mfa_setup"). */
  pending: LoginResult
  /** Session started: continue into the app. */
  onDone: (result: LoginResult) => void
  /** Start over (e.g. back to the password form). */
  onCancel?: () => void
}

/** Second sign-in step for local users: enter a code, or set up two-factor first. */
export default function SecondFactorStep({ pending, onDone, onCancel }: Props) {
  const token = pending.mfa_token ?? ''
  const [setup, setSetup] = useState<MFASetup | null>(null)
  const [setupError, setSetupError] = useState<unknown>(null)
  const [finished, setFinished] = useState<LoginResult | null>(null)

  useEffect(() => {
    if (pending.step !== 'mfa_setup') return
    let alive = true
    api.loginMFASetup(token).then(s => { if (alive) setSetup(s) }, err => { if (alive) setSetupError(err) })
    return () => { alive = false }
  }, [pending.step, token])

  const back = onCancel && (
    <Button variant="ghost" leftIcon={<ArrowLeft />} onClick={onCancel}>Back</Button>
  )

  if (finished?.recovery_codes?.length) {
    return (
      <div className="space-y-4">
        <h2 className="text-base font-semibold text-fg">Two-factor is on</h2>
        <RecoveryCodes codes={finished.recovery_codes} onDone={() => onDone(finished)} doneLabel="Continue to Avalok" />
      </div>
    )
  }

  if (pending.step === 'mfa') {
    return (
      <div className="space-y-4">
        <div>
          <h2 className="text-base font-semibold text-fg">Two-factor authentication</h2>
          <p className="mt-1 text-sm text-fg-muted">Enter the code from your authenticator app.</p>
        </div>
        <MfaCodeForm
          allowRecovery
          secondary={back}
          onSubmit={async code => {
            const res = await api.loginMFA(token, code)
            onDone(res)
          }}
        />
      </div>
    )
  }

  return (
    <div className="space-y-4">
      <div>
        <h2 className="text-base font-semibold text-fg">Set up two-factor authentication</h2>
        <p className="mt-1 text-sm text-fg-muted">Your role requires a code from an authenticator app at every sign-in.</p>
      </div>
      {setupError != null ? (
        <Alert title="Couldn't start the setup" action={back}>
          {errorMessage(setupError)} Sign in again to get a fresh attempt.
        </Alert>
      ) : !setup ? (
        <Skeleton.Card />
      ) : (
        <MfaSetupForm
          setup={setup}
          secondary={back}
          onConfirm={async code => {
            const res = await api.loginMFASetupConfirm(token, code)
            if (res.recovery_codes?.length) setFinished(res)
            else onDone(res)
          }}
        />
      )}
    </div>
  )
}
