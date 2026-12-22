import { useMemo, useState } from 'react'
import { Eye, FileCode2, FlaskConical, KeyRound, Lock, Pencil, Plus, Trash2 } from 'lucide-react'
import { api, errorMessage, itemsOf } from '../../lib/api'
import { formatRelative } from '../../lib/format'
import { invalidate, setQueryData, useQuery } from '../../lib/query'
import type { AuthProvider, TestStep } from '../../lib/types'
import { ErrorAlert } from '../forms/QueryState'
import TestSteps from '../forms/TestSteps'
import { LockoutDescription } from './signInWarning'
import Alert from '../ui/Alert'
import Badge from '../ui/Badge'
import Button from '../ui/Button'
import Card from '../ui/Card'
import { ActionMenu } from '../ui/Dropdown'
import EmptyState from '../ui/EmptyState'
import { useConfirm, useToast } from '../ui/feedbackContext'
import Modal from '../ui/Modal'
import Skeleton from '../ui/Skeleton'
import Spinner from '../ui/Spinner'
import Toggle from '../ui/Toggle'
import Tooltip from '../ui/Tooltip'
import Disclosure from './Disclosure'
import IdpSetupValues from './IdpSetupValues'
import ProviderForm from './ProviderForm'
import { useCapabilities } from '../../lib/session'

const KEY = ['auth-providers'] as const

function TestModal({ provider, onClose }: { provider: AuthProvider; onClose: () => void }) {
  const { data, error, loading, refetch, fetching } = useQuery(
    ['auth-providers', provider.id, 'test'],
    () => api.testAuthProvider(provider.id),
    { staleMs: 0 },
  )
  const steps: TestStep[] = data?.steps ?? []
  return (
    <Modal
      title={`Test ${provider.display_name}`}
      description={provider.kind === 'oidc' ? 'Fetches the discovery document and checks the issuer and keys.' : 'Fetches the IdP metadata and checks its signing certificate.'}
      onClose={onClose}
      footer={
        <>
          <Button variant="secondary" loading={fetching && !loading} onClick={refetch}>Run again</Button>
          <Button onClick={onClose}>Done</Button>
        </>
      }
    >
      {error ? <ErrorAlert error={error} onRetry={refetch} title="The test couldn't run" />
        : loading ? <Spinner label="Contacting the identity provider…" />
          : <TestSteps steps={steps} />}
      <p className="mt-3 text-xs text-fg-muted">The test doesn't sign anyone in. To check groups end to end, sign in from a private window and look at your profile.</p>
    </Modal>
  )
}

function ProviderCard({ p, onEdit, onTest, onDelete, onToggle, toggling, canManage }: {
  p: AuthProvider
  canManage: boolean
  onEdit: () => void
  onTest: () => void
  onDelete: () => void
  onToggle: (v: boolean) => void
  toggling: boolean
}) {
  const kind = p.kind === 'saml' ? 'saml' : 'oidc'
  const issuer = kind === 'oidc' ? String(p.config?.issuer ?? '') : String(p.config?.metadata_url ?? (p.config?.metadata_xml ? 'Metadata XML' : ''))
  return (
    <Card padding="lg" className="flex flex-col gap-4">
      <div className="flex items-start gap-3">
        <span className="flex size-9 shrink-0 items-center justify-center rounded-control bg-surface-sunken text-fg-muted [&_svg]:size-4">
          {kind === 'oidc' ? <KeyRound /> : <FileCode2 />}
        </span>
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="truncate text-base font-semibold text-fg">{p.display_name}</span>
            <Badge tone="info">{kind.toUpperCase()}</Badge>
            {p.managed && (
              <Tooltip content="Defined in Helm values or environment variables. Edit it there and redeploy.">
                <span tabIndex={0} className="inline-flex rounded-control">
                  <Badge tone="neutral"><Lock className="size-3" aria-hidden />Configured in Helm/env</Badge>
                </span>
              </Tooltip>
            )}
            {!p.enabled && <Badge tone="neutral" dot>Disabled</Badge>}
          </div>
          <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-0.5 text-xs text-fg-muted">
            <span className="font-mono">{p.id}</span>
            {issuer && <span className="max-w-md truncate font-mono" title={issuer}>{issuer}</span>}
            {!p.managed && p.updated_at && <span>Updated {formatRelative(p.updated_at)}</span>}
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          <Tooltip content={p.managed ? 'Managed in Helm/env' : p.enabled ? 'Shown on the sign-in page' : 'Hidden from the sign-in page'}>
            <span className="inline-flex">
              <Toggle label={`${p.display_name} enabled`} checked={p.enabled} disabled={!canManage || p.managed || toggling} onChange={onToggle} />
            </span>
          </Tooltip>
          {canManage && (
            <>
              <Button variant="secondary" size="sm" leftIcon={<FlaskConical className="size-4" />} onClick={onTest}>Test</Button>
              <Button variant="secondary" size="sm" leftIcon={p.managed ? <Eye className="size-4" /> : <Pencil className="size-4" />} onClick={onEdit}>
                {p.managed ? 'View' : 'Edit'}
              </Button>
              <ActionMenu
                label={`More actions for ${p.display_name}`}
                items={[{ label: p.managed ? 'Delete (managed in Helm)' : 'Delete', icon: <Trash2 />, danger: true, disabled: p.managed, onClick: onDelete }]}
              />
            </>
          )}
        </div>
      </div>
      <Disclosure title="IdP setup values" meta={kind === 'oidc' ? 'Redirect URI' : 'ACS URL · Entity ID'}>
        <IdpSetupValues id={p.id} kind={kind} />
      </Disclosure>
    </Card>
  )
}

export default function SsoTab() {
  const confirm = useConfirm()
  const toast = useToast()
  const { data, error, loading, refetch } = useQuery(KEY, api.listAuthProviders)
  const providers = useMemo(() => itemsOf(data), [data])
  const [editing, setEditing] = useState<AuthProvider | 'new' | null>(null)
  const [testing, setTesting] = useState<AuthProvider | null>(null)
  const [toggling, setToggling] = useState<string | null>(null)
  const anyEnabled = providers.some(p => p.enabled)
  const canManage = useCapabilities().can('sso.manage')

  // People with no password whose every SSO sign-in goes through p (0 when the count fails).
  async function onlyThrough(p: AuthProvider) {
    const summary = await api.signInSummary([p.id]).catch(() => null)
    return summary?.only_through ?? 0
  }

  async function toggle(p: AuthProvider, enabled: boolean) {
    if (!enabled) {
      const lead = providers.filter(x => x.enabled).length === 1
        ? 'It is the only enabled sign-in provider. Only people with a password (if local sign-in is on) will be able to sign in.'
        : `The "Sign in with ${p.display_name}" button disappears until you enable it again.`
      const stuck = await onlyThrough(p)
      if ((stuck > 0 || providers.filter(x => x.enabled).length === 1) && !(await confirm({
        title: `Disable ${p.display_name}?`,
        description: stuck > 0
          ? <LockoutDescription count={stuck} kind="sso_only" lead={lead} fix="Give them a password first (open the user, then Set a password) or add another sign-in." />
          : lead,
        confirmLabel: 'Disable',
        danger: true,
      }))) return
    }
    setToggling(p.id)
    try {
      const saved = await api.updateAuthProvider(p.id, { enabled })
      setQueryData<AuthProvider[] | { items: AuthProvider[]; total: number }>(KEY, prev => {
        const list = itemsOf(prev).map(x => (x.id === saved.id ? saved : x))
        return list
      })
      invalidate('auth-providers', 'diagnostics')
      toast.success(enabled ? `${p.display_name} enabled` : `${p.display_name} disabled`)
    } catch (err) {
      toast.error("Couldn't change the provider", errorMessage(err))
    } finally {
      setToggling(null)
    }
  }

  async function remove(p: AuthProvider) {
    const lead = 'The "Sign in with" button disappears. Existing users keep their accounts but can\'t sign in with this provider any more. Remember to remove the app from your IdP too.'
    const stuck = p.enabled ? await onlyThrough(p) : 0
    if (!(await confirm({
      title: `Delete ${p.display_name}?`,
      description: stuck > 0
        ? <LockoutDescription count={stuck} kind="sso_only" lead={lead} fix="Give them a password first (open the user, then Set a password) or add another sign-in." />
        : lead,
      confirmLabel: 'Delete provider',
      danger: true,
    }))) return
    try {
      await api.deleteAuthProvider(p.id)
      invalidate('auth-providers', 'diagnostics')
      toast.success(`${p.display_name} deleted`)
    } catch (err) {
      toast.error("Couldn't delete the provider", errorMessage(err))
    }
  }

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="max-w-2xl text-sm text-fg-secondary">
          People sign in with your identity provider; Avalok creates their account on first sign-in and matches their groups to teams.
        </p>
        {canManage && <Button leftIcon={<Plus className="size-4" />} onClick={() => setEditing('new')}>Add provider</Button>}
      </div>

      {error ? (
        <ErrorAlert error={error} onRetry={refetch} title="Couldn't load sign-in providers" />
      ) : loading ? (
        <div className="flex flex-col gap-4" aria-busy>
          <Skeleton.Card />
          <Skeleton.Card />
        </div>
      ) : providers.length === 0 ? (
        <Card padding="none">
          <EmptyState
            icon={<KeyRound />}
            title="No single sign-on yet"
            description="Right now only local users can sign in. Add your company's identity provider (Entra ID, Okta, Google, Keycloak…) so colleagues can sign in with their own account."
            action={canManage ? <Button leftIcon={<Plus className="size-4" />} onClick={() => setEditing('new')}>Add provider</Button> : undefined}
          />
        </Card>
      ) : (
        <>
          {!anyEnabled && (
            <Alert tone="warning" title="No provider is enabled">
              Nobody can sign in with SSO. Enable a provider, or keep local login on.
            </Alert>
          )}
          {providers.map(p => (
            <ProviderCard
              key={p.id}
              p={p}
              toggling={toggling === p.id}
              canManage={canManage}
              onEdit={() => setEditing(p)}
              onTest={() => setTesting(p)}
              onDelete={() => void remove(p)}
              onToggle={v => void toggle(p, v)}
            />
          ))}
        </>
      )}

      {editing && (
        <ProviderForm
          provider={editing === 'new' ? undefined : editing}
          onClose={() => setEditing(null)}
          onSaved={() => setEditing(null)}
        />
      )}
      {testing && <TestModal provider={testing} onClose={() => setTesting(null)} />}
    </div>
  )
}
