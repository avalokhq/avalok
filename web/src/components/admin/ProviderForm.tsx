import { useState } from 'react'
import { FileCode2, Fingerprint, KeyRound, Lock } from 'lucide-react'
import { ApiError, api, errorMessage } from '../../lib/api'
import { cn } from '../../lib/cn'
import { invalidate } from '../../lib/query'
import type { AuthProvider } from '../../lib/types'
import Alert from '../ui/Alert'
import Button from '../ui/Button'
import ChipInput from '../ui/ChipInput'
import { useToast } from '../ui/feedbackContext'
import FormField from '../ui/FormField'
import Input, { PasswordInput, Textarea } from '../ui/Input'
import Modal from '../ui/Modal'
import SegmentedControl from '../ui/SegmentedControl'
import Toggle from '../ui/Toggle'
import { fieldError, slugify, ssoUrls } from './adminHelpers'
import IdpSetupValues from './IdpSetupValues'
import { draftErrors, draftToInput, emptyProvider, providerToDraft, type ProviderDraft, type ProviderKind } from './providerDraft'
import SsoGuides from './SsoGuides'

interface Props {
  /** Existing provider to edit (or view, when managed). Omit to add a new one. */
  provider?: AuthProvider
  onClose: () => void
  onSaved: (p: AuthProvider) => void
}

const KINDS: { kind: ProviderKind; title: string; text: string; icon: React.ReactNode }[] = [
  { kind: 'oidc', title: 'OpenID Connect', text: 'Easiest to set up. Entra ID, Okta, Google, Keycloak, Auth0 and most others.', icon: <KeyRound /> },
  { kind: 'saml', title: 'SAML 2.0', text: 'For IdPs or policies that require SAML. Uses IdP metadata.', icon: <FileCode2 /> },
]

/** Add / edit an OIDC or SAML provider, with the values to paste into the IdP and setup guides alongside. */
export default function ProviderForm({ provider, onClose, onSaved }: Props) {
  const toast = useToast()
  const isNew = !provider
  const readOnly = !!provider?.managed
  const [d, setD] = useState<ProviderDraft>(() => (provider ? providerToDraft(provider) : emptyProvider('oidc')))
  const [idTouched, setIdTouched] = useState(false)
  const [submitted, setSubmitted] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const hasSecret = !!provider?.secret_keys?.includes('client_secret')

  const local = draftErrors(d, isNew)
  const server = error instanceof ApiError ? error.fieldErrors : {}
  const err = (k: string) => (submitted ? local[k] : undefined) ?? fieldError(server, k)

  function set<K extends keyof ProviderDraft>(k: K, v: ProviderDraft[K]) {
    setD(prev => ({ ...prev, [k]: v }))
  }

  function setName(v: string) {
    setD(prev => ({ ...prev, display_name: v, id: isNew && !idTouched ? slugify(v) : prev.id }))
  }

  function setKind(kind: ProviderKind) {
    setD(prev => ({ ...emptyProvider(kind), id: prev.id, display_name: prev.display_name, enabled: prev.enabled }))
  }

  async function save(e: React.FormEvent) {
    e.preventDefault()
    setSubmitted(true)
    if (readOnly || Object.keys(local).length > 0) return
    setSaving(true)
    setError(null)
    try {
      const input = draftToInput(d)
      const saved = provider
        ? await api.updateAuthProvider(provider.id, { display_name: input.display_name, enabled: input.enabled, config: input.config, ...(input.secret ? { secret: input.secret } : {}) })
        : await api.createAuthProvider(input)
      invalidate('auth-providers', 'diagnostics')
      toast.success(provider ? `${saved.display_name} saved` : `${saved.display_name} added`, isNew ? 'Use Test to check the IdP answers, then try signing in from a private window.' : undefined)
      onSaved(saved)
    } catch (e2) {
      setError(e2)
    } finally {
      setSaving(false)
    }
  }

  const title = readOnly ? provider!.display_name : provider ? `Edit ${provider.display_name}` : 'Add sign-in provider'
  const formId = 'sso-provider-form'
  const kindLabel = d.kind === 'oidc' ? 'OIDC' : 'SAML'
  const idForUrls = d.id.trim()
  const baseUrls = ssoUrls(idForUrls || d.kind)
  const guideUrls = { ...baseUrls, entity: d.entity_id.trim() || baseUrls.entity }

  return (
    <Modal
      size="xl"
      title={title}
      description={readOnly ? 'Configured in Helm / environment. Change it there; it is read-only here.' : `${kindLabel} single sign-on. People sign in with their company account and land in the teams their groups match.`}
      onClose={onClose}
      dismissible={false}
      footer={readOnly ? (
        <Button variant="secondary" onClick={onClose}>Close</Button>
      ) : (
        <>
          <Button variant="secondary" onClick={onClose}>Cancel</Button>
          <Button type="submit" form={formId} loading={saving}>{isNew ? 'Add provider' : 'Save'}</Button>
        </>
      )}
    >
      <div className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_20rem]">
        <form id={formId} onSubmit={save} noValidate className="flex min-w-0 flex-col gap-5">
          {readOnly && (
            <Alert tone="info" title="Managed provider">
              This provider comes from the server configuration (<code className="font-mono">auth.{d.kind}</code> in Helm values or env). Edit it there and redeploy.
            </Alert>
          )}
          {error != null && (
            <Alert tone="danger" title="Couldn't save the provider">
              {errorMessage(error)}
              {error instanceof ApiError && error.hint && <div className="mt-1 text-fg-muted">{error.hint}</div>}
            </Alert>
          )}

          {isNew && (
            <div role="radiogroup" aria-label="Protocol" className="grid gap-3 sm:grid-cols-2">
              {KINDS.map(k => {
                const active = d.kind === k.kind
                return (
                  <button
                    key={k.kind}
                    type="button"
                    role="radio"
                    aria-checked={active}
                    onClick={() => setKind(k.kind)}
                    className={cn(
                      'flex cursor-pointer items-start gap-3 rounded-card border p-3 text-left shadow-xs transition-[box-shadow,border-color] duration-150',
                      active ? 'border-accent-line bg-selected ring-3 ring-accent-soft' : 'border-line bg-surface hover:border-line-strong hover:shadow-sm',
                    )}
                  >
                    <span className={cn('flex size-8 shrink-0 items-center justify-center rounded-control [&_svg]:size-4', active ? 'bg-accent-soft text-accent' : 'bg-surface-sunken text-fg-muted')}>
                      {k.icon}
                    </span>
                    <span className="min-w-0">
                      <span className="block text-sm font-medium text-fg">{k.title}</span>
                      <span className="mt-0.5 block text-xs text-fg-muted">{k.text}</span>
                    </span>
                  </button>
                )
              })}
            </div>
          )}

          <fieldset disabled={readOnly} className="flex min-w-0 flex-col gap-4">
            <div className="grid gap-4 sm:grid-cols-2">
              <FormField label="Display name" required htmlFor="sso-name" error={err('display_name')} help={err('display_name') ? undefined : 'Shown as "Sign in with …".'}>
                <Input id="sso-name" value={d.display_name} onChange={e => setName(e.target.value)} placeholder={d.kind === 'oidc' ? 'Okta' : 'Entra ID'} invalid={!!err('display_name')} autoFocus={!readOnly} />
              </FormField>
              <FormField
                label="Provider ID"
                required={isNew}
                htmlFor="sso-id"
                error={err('id')}
                help={isNew ? 'Part of the redirect URL. Pick it once: changing it later breaks the IdP setup.' : 'Fixed after creation.'}
              >
                <Input
                  id="sso-id"
                  value={d.id}
                  onChange={e => { setIdTouched(true); set('id', e.target.value.toLowerCase()) }}
                  placeholder="okta"
                  disabled={!isNew}
                  invalid={!!err('id')}
                  className="font-mono text-xs"
                />
              </FormField>
            </div>

            {d.kind === 'oidc' ? (
              <>
                <FormField label="Issuer URL" required htmlFor="sso-issuer" error={err('issuer')} help={err('issuer') ? undefined : 'Exactly as in the IdP\'s discovery document, without /.well-known/….'}>
                  <Input id="sso-issuer" value={d.issuer} onChange={e => set('issuer', e.target.value)} placeholder="https://example.okta.com" invalid={!!err('issuer')} className="font-mono text-xs" />
                </FormField>
                <div className="grid gap-4 sm:grid-cols-2">
                  <FormField label="Client ID" required htmlFor="sso-client" error={err('client_id')}>
                    <Input id="sso-client" value={d.client_id} onChange={e => set('client_id', e.target.value)} invalid={!!err('client_id')} className="font-mono text-xs" />
                  </FormField>
                  <FormField
                    label="Client secret"
                    htmlFor="sso-secret"
                    error={err('client_secret')}
                    help={hasSecret ? 'Stored encrypted. Leave blank to keep the current secret.' : 'Stored encrypted; never shown again.'}
                  >
                    <PasswordInput
                      id="sso-secret"
                      value={d.client_secret}
                      onChange={e => set('client_secret', e.target.value)}
                      placeholder={hasSecret ? '•••••••• (unchanged)' : ''}
                      autoComplete="new-password"
                      invalid={!!err('client_secret')}
                    />
                  </FormField>
                </div>
                <FormField label="Scopes" htmlFor="sso-scopes" error={err('scopes')} help={err('scopes') ? undefined : 'Add groups for IdPs that need it (Okta, Keycloak). Entra and Google don\'t use a groups scope.'}>
                  <ChipInput id="sso-scopes" values={d.scopes} onChange={v => set('scopes', v)} suggestions={['openid', 'profile', 'email', 'groups', 'offline_access']} aria-label="Scopes" invalid={!!err('scopes')} />
                </FormField>
                <div className="grid gap-4 sm:grid-cols-3">
                  <FormField label="Groups claim" htmlFor="sso-groups" error={err('groups_claim')} help="Claim listing the user's groups; matched against team IdP groups.">
                    <Input id="sso-groups" value={d.groups_claim} onChange={e => set('groups_claim', e.target.value)} placeholder="groups" className="font-mono text-xs" />
                  </FormField>
                  <FormField label="Roles claim" hint="optional" htmlFor="sso-roles" error={err('roles_claim')} help="App roles (Entra ID sends roles). Matched like groups. Blank tries roles, then role.">
                    <Input id="sso-roles" value={d.roles_claim} onChange={e => set('roles_claim', e.target.value)} placeholder="auto-detect" className="font-mono text-xs" />
                  </FormField>
                  <FormField label="Email claim" htmlFor="sso-email" error={err('email_claim')} help="Use preferred_username or upn if the IdP has no email claim.">
                    <Input id="sso-email" value={d.email_claim} onChange={e => set('email_claim', e.target.value)} placeholder="email" className="font-mono text-xs" />
                  </FormField>
                </div>
              </>
            ) : (
              <>
                <div className="flex flex-col gap-2">
                  <div className="flex items-center justify-between gap-3">
                    <span className="text-xs font-medium text-fg-secondary">IdP metadata <span className="text-danger">*</span></span>
                    <SegmentedControl
                      size="sm"
                      label="Metadata source"
                      value={d.metadata_mode}
                      onChange={v => set('metadata_mode', v)}
                      options={[{ value: 'url', label: 'URL' }, { value: 'xml', label: 'Paste XML' }]}
                    />
                  </div>
                  {d.metadata_mode === 'url' ? (
                    <FormField label={<span className="sr-only">IdP metadata URL</span>} htmlFor="sso-meta-url" error={err('metadata_url')} help={err('metadata_url') ? undefined : "The IdP's federation metadata address, shown on its SAML setup page."}>
                      <Input id="sso-meta-url" value={d.metadata_url} onChange={e => set('metadata_url', e.target.value)} placeholder="https://login.microsoftonline.com/…/federationmetadata.xml" invalid={!!err('metadata_url')} className="font-mono text-xs" />
                    </FormField>
                  ) : (
                    <FormField label={<span className="sr-only">IdP metadata XML</span>} htmlFor="sso-meta-xml" error={err('metadata_xml')} help={err('metadata_xml') ? undefined : 'Paste the whole EntityDescriptor. Update it here when the IdP certificate changes.'}>
                      <Textarea id="sso-meta-xml" value={d.metadata_xml} onChange={e => set('metadata_xml', e.target.value)} rows={6} placeholder="<EntityDescriptor …>" invalid={!!err('metadata_xml')} className="font-mono text-xs" spellCheck={false} />
                    </FormField>
                  )}
                </div>
                <FormField label="SP entity ID" hint="optional" htmlFor="sso-entity" error={err('entity_id')} help="Leave blank to use the SP metadata URL shown on the right. Must match the IdP's Identifier / Audience.">
                  <Input id="sso-entity" value={d.entity_id} onChange={e => set('entity_id', e.target.value)} placeholder={ssoUrls(idForUrls).metadata} className="font-mono text-xs" />
                </FormField>
                <div className="grid gap-4 sm:grid-cols-2">
                  <FormField label="Groups attribute" htmlFor="sso-groups-attr" error={err('groups_attribute')} help="Blank tries groups, memberOf and Entra ID's groups claim.">
                    <Input id="sso-groups-attr" value={d.groups_attribute} onChange={e => set('groups_attribute', e.target.value)} placeholder="auto-detect" className="font-mono text-xs" />
                  </FormField>
                  <FormField label="Roles attribute" htmlFor="sso-roles-attr" error={err('roles_attribute')} help="App roles, matched like groups. Blank tries Entra ID's role claim, roles and role.">
                    <Input id="sso-roles-attr" value={d.roles_attribute} onChange={e => set('roles_attribute', e.target.value)} placeholder="auto-detect" className="font-mono text-xs" />
                  </FormField>
                  <FormField label="Email attribute" htmlFor="sso-email-attr" error={err('email_attribute')} help="Leave blank if the IdP sends the email as NameID.">
                    <Input id="sso-email-attr" value={d.email_attribute} onChange={e => set('email_attribute', e.target.value)} placeholder="auto-detect" className="font-mono text-xs" />
                  </FormField>
                  <FormField label="Name attribute" htmlFor="sso-name-attr" error={err('name_attribute')}>
                    <Input id="sso-name-attr" value={d.name_attribute} onChange={e => set('name_attribute', e.target.value)} placeholder="auto-detect" className="font-mono text-xs" />
                  </FormField>
                </div>
                <p className="text-xs text-fg-muted">
                  Leave these blank unless sign-in picks up the wrong values. A user's <span className="text-fg-secondary">Sign-in details</span> (Admin → Users) list the exact attribute names your IdP sent.
                </p>
              </>
            )}

            <div className="flex items-center justify-between gap-6 rounded-card border border-line px-3 py-3">
              <div className="min-w-0">
                <div className="text-sm font-medium text-fg">Enabled</div>
                <div className="mt-0.5 text-xs text-fg-muted">Show "Sign in with {d.display_name || '…'}" on the sign-in page.</div>
              </div>
              <Toggle label="Enabled" checked={d.enabled} onChange={v => set('enabled', v)} disabled={readOnly} />
            </div>
          </fieldset>
        </form>

        <aside className="flex min-w-0 flex-col gap-5 lg:border-l lg:border-line lg:pl-6">
          <div>
            <div className="mb-2 flex items-center gap-2 text-sm font-semibold text-fg">
              <Fingerprint aria-hidden className="size-4 text-fg-muted" />
              Give your IdP
            </div>
            {idForUrls ? (
              <IdpSetupValues id={idForUrls} kind={d.kind} entityId={d.entity_id.trim()} />
            ) : (
              <p className="flex items-start gap-2 text-xs text-fg-muted">
                <Lock aria-hidden className="mt-0.5 size-3.5 shrink-0" />
                Enter a provider ID and the {d.kind === 'oidc' ? 'redirect URI' : 'ACS URL and entity ID'} to paste into your IdP appear here.
              </p>
            )}
          </div>
          <SsoGuides kind={d.kind} urls={guideUrls} />
        </aside>
      </div>
    </Modal>
  )
}
