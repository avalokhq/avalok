// SSO provider form state ↔ AuthProviderInput (config + secret). Keys match the YAML config.
import type { AuthProviderInput } from '../../lib/api'
import type { AuthProvider } from '../../lib/types'
import { PROVIDER_ID_RE } from './adminHelpers'

export type ProviderKind = 'oidc' | 'saml'

export interface ProviderDraft {
  kind: ProviderKind
  id: string
  display_name: string
  enabled: boolean
  // OIDC
  issuer: string
  client_id: string
  client_secret: string
  scopes: string[]
  groups_claim: string
  roles_claim: string
  email_claim: string
  // SAML
  metadata_mode: 'url' | 'xml'
  metadata_url: string
  metadata_xml: string
  entity_id: string
  email_attribute: string
  groups_attribute: string
  roles_attribute: string
  name_attribute: string
}

export const DEFAULT_SCOPES = ['openid', 'profile', 'email', 'groups']

const str = (v: unknown) => (typeof v === 'string' ? v : '')

export function emptyProvider(kind: ProviderKind): ProviderDraft {
  return {
    kind,
    id: '',
    display_name: '',
    enabled: true,
    issuer: '',
    client_id: '',
    client_secret: '',
    scopes: DEFAULT_SCOPES,
    groups_claim: 'groups',
    roles_claim: '',
    email_claim: 'email',
    metadata_mode: 'url',
    metadata_url: '',
    metadata_xml: '',
    entity_id: '',
    email_attribute: '',
    // Blank = auto-detect, which also finds Entra ID's long claim URIs.
    groups_attribute: '',
    roles_attribute: '',
    name_attribute: '',
  }
}

export function providerToDraft(p: AuthProvider): ProviderDraft {
  const c = p.config ?? {}
  const kind: ProviderKind = p.kind === 'saml' ? 'saml' : 'oidc'
  const scopes = Array.isArray(c.scopes) ? (c.scopes as unknown[]).map(String) : DEFAULT_SCOPES
  return {
    ...emptyProvider(kind),
    id: p.id,
    display_name: p.display_name,
    enabled: p.enabled,
    issuer: str(c.issuer),
    client_id: str(c.client_id),
    scopes,
    groups_claim: str(c.groups_claim),
    roles_claim: str(c.roles_claim),
    email_claim: str(c.email_claim),
    metadata_mode: str(c.metadata_xml) && !str(c.metadata_url) ? 'xml' : 'url',
    metadata_url: str(c.metadata_url),
    metadata_xml: str(c.metadata_xml),
    entity_id: str(c.entity_id),
    email_attribute: str(c.email_attribute),
    groups_attribute: str(c.groups_attribute),
    roles_attribute: str(c.roles_attribute),
    name_attribute: str(c.name_attribute),
  }
}

/** Only non-empty values are sent; a blank client secret on edit keeps the stored one. */
export function draftToInput(d: ProviderDraft): AuthProviderInput {
  const config: Record<string, unknown> = {}
  const put = (k: string, v: string) => { if (v.trim()) config[k] = v.trim() }
  let secret: Record<string, string> | undefined
  if (d.kind === 'oidc') {
    put('issuer', d.issuer)
    put('client_id', d.client_id)
    config.scopes = d.scopes
    put('groups_claim', d.groups_claim)
    put('roles_claim', d.roles_claim)
    put('email_claim', d.email_claim)
    if (d.client_secret) secret = { client_secret: d.client_secret }
  } else {
    if (d.metadata_mode === 'url') put('metadata_url', d.metadata_url)
    else put('metadata_xml', d.metadata_xml)
    put('entity_id', d.entity_id)
    put('email_attribute', d.email_attribute)
    put('groups_attribute', d.groups_attribute)
    put('roles_attribute', d.roles_attribute)
    put('name_attribute', d.name_attribute)
  }
  return {
    id: d.id.trim(),
    kind: d.kind,
    display_name: d.display_name.trim(),
    enabled: d.enabled,
    config,
    ...(secret ? { secret } : {}),
  }
}

/** Required-field checks before calling the API (which validates again). */
export function draftErrors(d: ProviderDraft, isNew: boolean): Record<string, string> {
  const e: Record<string, string> = {}
  if (isNew && !PROVIDER_ID_RE.test(d.id.trim())) e.id = 'Up to 40 lowercase letters, digits and hyphens, e.g. okta.'
  if (!d.display_name.trim()) e.display_name = 'Shown on the sign-in button.'
  if (d.kind === 'oidc') {
    if (!/^https?:\/\/\S+$/.test(d.issuer.trim())) e.issuer = 'Enter the issuer URL, e.g. https://example.okta.com.'
    if (!d.client_id.trim()) e.client_id = 'Copy it from the app registration.'
    if (!d.scopes.includes('openid')) e.scopes = 'The openid scope is required.'
  } else if (d.metadata_mode === 'url') {
    if (!/^https?:\/\/\S+$/.test(d.metadata_url.trim())) e.metadata_url = 'Enter the IdP metadata URL.'
  } else if (!d.metadata_xml.trim().startsWith('<')) {
    e.metadata_xml = 'Paste the IdP metadata XML.'
  }
  return e
}
