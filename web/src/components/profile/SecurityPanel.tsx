import { useState } from 'react'
import { FileCode2, KeyRound, Link2, RefreshCw, ShieldCheck, ShieldOff, Unlink } from 'lucide-react'
import { api, errorMessage } from '../../lib/api'
import { formatDateTime, formatRelative } from '../../lib/format'
import { invalidate, useQuery } from '../../lib/query'
import { useSession } from '../../lib/session'
import type { MFASetup, MySecurity } from '../../lib/types'
import { ErrorAlert } from '../forms/QueryState'
import MfaSetupForm from '../auth/MfaSetupForm'
import ReauthForm, { type ReauthBody } from '../auth/ReauthForm'
import RecoveryCodes from '../auth/RecoveryCodes'
import Alert from '../ui/Alert'
import Badge from '../ui/Badge'
import Button from '../ui/Button'
import { useConfirm, useToast } from '../ui/feedbackContext'
import Modal from '../ui/Modal'

import Section from '../ui/Section'
import Skeleton from '../ui/Skeleton'

type Dialog =
  | { kind: 'setup'; setup?: MFASetup; error?: unknown; codes?: string[] }
  | { kind: 'disable' }
  | { kind: 'regenerate'; codes?: string[] }
  | { kind: 'link'; provider: string; name: string }

const KEY = ['me', 'security']

/** Two-factor authentication and linked sign-ins on the profile page. */
export default function SecurityPanel({ justLinked }: { justLinked?: boolean }) {
  const { refresh } = useSession()
  const toast = useToast()
  const confirm = useConfirm()
  const { data, error, loading, refetch } = useQuery(KEY, api.mySecurity)
  const [dialog, setDialog] = useState<Dialog | null>(null)

  function close() {
    setDialog(null)
    invalidate('me')
    void refresh()
  }

  async function startSetup() {
    setDialog({ kind: 'setup' })
    try {
      const setup = await api.startMFASetup()
      setDialog({ kind: 'setup', setup })
    } catch (err) {
      setDialog({ kind: 'setup', error: err })
    }
  }

  async function unlink(sec: MySecurity, provider: string, name: string) {
    if (!(await confirm({
      title: `Unlink ${name}?`,
      description: sec.has_password || sec.identities.length > 1
        ? `You won't be able to sign in with ${name} any more until you link it again.`
        : 'This is your only way to sign in, so it cannot be unlinked.',
      confirmLabel: 'Unlink',
      danger: true,
    }))) return
    try {
      await api.unlinkMyIdentity(provider)
      invalidate('me')
      toast.success(`${name} unlinked`)
    } catch (err) {
      toast.error("Couldn't unlink", errorMessage(err))
    }
  }

  return (
    <Section title="Security" description="Two-factor authentication for your password, and the single sign-on accounts linked to you.">
      <div id="security" className="scroll-mt-6 space-y-4">
        {justLinked && <Alert tone="success">Single sign-on linked. You can now sign in with it.</Alert>}
        {error ? (
          <ErrorAlert error={error} onRetry={refetch} title="Couldn't load your security settings" />
        ) : loading || !data ? (
          <Skeleton.Card />
        ) : (
          <>
            <TwoFactorCard
              sec={data}
              onSetup={() => void startSetup()}
              onDisable={() => setDialog({ kind: 'disable' })}
              onRegenerate={() => setDialog({ kind: 'regenerate' })}
            />
            <LinkedSignIns
              sec={data}
              onLink={(provider, name) => setDialog({ kind: 'link', provider, name })}
              onUnlink={(provider, name) => void unlink(data, provider, name)}
            />
          </>
        )}
      </div>

      {dialog?.kind === 'setup' && (
        <Modal title="Set up two-factor authentication" onClose={close} dismissible={!dialog.codes}>
          {dialog.codes ? (
            <RecoveryCodes codes={dialog.codes} onDone={close} doneLabel="Done" />
          ) : dialog.error != null ? (
            <Alert title="Couldn't start the setup">{errorMessage(dialog.error)}</Alert>
          ) : !dialog.setup ? (
            <Skeleton.Card />
          ) : (
            <MfaSetupForm
              setup={dialog.setup}
              onConfirm={async code => {
                const res = await api.confirmMFASetup(code)
                invalidate('me')
                toast.success('Two-factor authentication is on')
                setDialog({ kind: 'setup', codes: res.recovery_codes })
              }}
            />
          )}
        </Modal>
      )}

      {dialog?.kind === 'disable' && data && (
        <Modal title="Turn off two-factor authentication?" description="Your account is then protected by your password alone." onClose={close}>
          <ReauthForm
            needsPassword={data.has_password}
            needsCode
            danger
            submitLabel="Turn off"
            onCancel={close}
            onSubmit={async (body: ReauthBody) => {
              await api.disableMFA(body)
              toast.success('Two-factor authentication is off')
              close()
            }}
          />
        </Modal>
      )}

      {dialog?.kind === 'regenerate' && data && (
        <Modal title="New recovery codes" description="Your old recovery codes stop working." onClose={close} dismissible={!dialog.codes}>
          {dialog.codes ? (
            <RecoveryCodes codes={dialog.codes} onDone={close} doneLabel="Done" />
          ) : (
            <ReauthForm
              needsPassword={data.has_password}
              needsCode
              submitLabel="Create new codes"
              onCancel={close}
              onSubmit={async body => {
                const res = await api.regenerateRecoveryCodes(body)
                setDialog({ kind: 'regenerate', codes: res.recovery_codes })
              }}
            />
          )}
        </Modal>
      )}

      {dialog?.kind === 'link' && data && (
        <Modal title={`Link ${dialog.name}`} description={`Confirm it's you, then sign in to ${dialog.name}. After that you can use either way to sign in.`} onClose={close}>
          <ReauthForm
            needsPassword={data.has_password}
            needsCode={data.mfa_enabled}
            submitLabel={`Continue to ${dialog.name}`}
            onCancel={close}
            onSubmit={async body => {
              const res = await api.linkIdentity({ provider: dialog.provider, ...body })
              window.location.assign(res.redirect)
            }}
          />
        </Modal>
      )}
    </Section>
  )
}

function TwoFactorCard({ sec, onSetup, onDisable, onRegenerate }: {
  sec: MySecurity; onSetup: () => void; onDisable: () => void; onRegenerate: () => void
}) {
  return (
    <div className="rounded-card border border-line bg-surface p-5 shadow-sm">
      <div className="flex flex-wrap items-start gap-3">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <h3 className="text-sm font-semibold text-fg">Two-factor authentication</h3>
            {sec.mfa_enabled
              ? <Badge tone="success" dot>On</Badge>
              : sec.has_password && <Badge tone={sec.mfa_required ? 'warning' : 'neutral'} dot>Off</Badge>}
            {sec.mfa_required && sec.has_password && <Badge tone="info">Required for your role</Badge>}
          </div>
          <p className="mt-1 text-sm text-fg-secondary">
            {!sec.has_password
              ? 'You sign in with single sign-on, so your identity provider handles two-factor.'
              : sec.mfa_enabled
                ? `Signing in with your password also asks for a code from your authenticator app. ${sec.recovery_codes_left === 1 ? '1 recovery code' : `${sec.recovery_codes_left} recovery codes`} left.`
                : 'Ask for a code from an authenticator app every time you sign in with your password.'}
          </p>
          {sec.mfa_enabled && sec.recovery_codes_left <= 2 && (
            <Alert tone="warning" className="mt-3">You're running out of recovery codes. Create new ones.</Alert>
          )}
        </div>
        {sec.has_password && (
          <div className="flex flex-wrap gap-2">
            {sec.mfa_enabled ? (
              <>
                <Button variant="secondary" size="sm" leftIcon={<RefreshCw />} onClick={onRegenerate}>New recovery codes</Button>
                <Button
                  variant="ghost"
                  size="sm"
                  leftIcon={<ShieldOff />}
                  disabled={sec.mfa_required}
                  title={sec.mfa_required ? 'Your role requires two-factor authentication' : undefined}
                  onClick={onDisable}
                >
                  Turn off
                </Button>
              </>
            ) : (
              <Button size="sm" leftIcon={<ShieldCheck />} onClick={onSetup}>Set up</Button>
            )}
          </div>
        )}
      </div>
    </div>
  )
}

function LinkedSignIns({ sec, onLink, onUnlink }: {
  sec: MySecurity; onLink: (provider: string, name: string) => void; onUnlink: (provider: string, name: string) => void
}) {
  const nameOf = (id: string) => sec.providers.find(p => p.id === id)?.display_name ?? id
  const linked = new Set(sec.identities.map(i => i.provider))
  const available = sec.providers.filter(p => !linked.has(p.id))
  const onlyWay = !sec.has_password && sec.identities.length <= 1
  return (
    <div className="rounded-card border border-line bg-surface shadow-sm">
      <div className="border-b border-line px-5 py-3">
        <h3 className="text-sm font-semibold text-fg">Single sign-on</h3>
        <p className="mt-0.5 text-xs text-fg-muted">Accounts at your identity provider that sign you in to this Avalok account.</p>
      </div>
      {sec.identities.length === 0 && available.length === 0 ? (
        <p className="px-5 py-4 text-sm text-fg-muted">No single sign-on provider is set up.</p>
      ) : (
        <ul className="divide-y divide-line">
          {sec.identities.map(i => (
            <li key={i.provider} className="flex items-center gap-3 px-5 py-3">
              <SsoIcon kind={i.provider_kind} className="size-4 shrink-0 text-fg-muted" />
              <div className="min-w-0 flex-1">
                <div className="truncate text-sm font-medium text-fg">{nameOf(i.provider)}</div>
                <div className="truncate text-xs text-fg-muted">
                  {i.email || 'Linked'} · <span title={formatDateTime(i.linked_at)}>linked {formatRelative(i.linked_at)}</span>
                </div>
              </div>
              <Button
                variant="ghost"
                size="sm"
                leftIcon={<Unlink />}
                disabled={onlyWay}
                title={onlyWay ? 'Your only way to sign in' : undefined}
                onClick={() => onUnlink(i.provider, nameOf(i.provider))}
              >
                Unlink
              </Button>
            </li>
          ))}
          {available.map(p => (
            <li key={p.id} className="flex items-center gap-3 px-5 py-3">
              <SsoIcon kind={p.kind} className="size-4 shrink-0 text-fg-faint" />
              <div className="min-w-0 flex-1 text-sm text-fg-secondary">{p.display_name}</div>
              <Button variant="secondary" size="sm" leftIcon={<Link2 />} disabled={!sec.sso_ready} title={!sec.sso_ready ? 'Single sign-on needs AVALOK_PUBLIC_URL' : undefined} onClick={() => onLink(p.id, p.display_name)}>
                Link
              </Button>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

function SsoIcon({ kind, className }: { kind: string; className?: string }) {
  return kind === 'saml' ? <FileCode2 aria-hidden className={className} /> : <KeyRound aria-hidden className={className} />
}
