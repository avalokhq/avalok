// Typed client for the Avalok API (docs/design/v2-api.md).
// Every call goes through `request`, which adds the CSRF header on mutations, sends the
// session cookie, and turns RFC 9457 problem+json bodies into an ApiError.
import type {
  AccessGrantInput, AccessGrantView, AccessPreview, ProductAccessEntry, TeamRef, Agent, APIToken, AuditEvent, AuthOptions, AuthProvider, Connection, Diagnostics,
  EnrollmentToken, EnrollmentTokenCreated, ExploreItem, FileList, FilePage, KindSchema,
  Me, Page, Product, ProductInput, ProductRule, SearchRequest, SearchResult, Service, ServiceGroup, Session, Settings, Source, Status, Team,
  TestStep, User, UserAccess, VersionInfo,
  BulkResult, GlobalRole, LoginResult, MFASetup, MySecurity, NewUserInput, OneTimeCredential, PasswordLinkInfo,
  RoleInfo, SecuritySettings, UserDetail, UserRef,
  SignInSummary,
  UserKindFilter,
} from './types'

export class ApiError extends Error {
  status: number
  code: string
  detail: string
  hint?: string
  fieldErrors: Record<string, string>
  details?: Record<string, unknown>
  retryAfter?: number

  constructor(init: {
    status: number; code?: string; title?: string; detail?: string; hint?: string
    field_errors?: Record<string, string>; details?: Record<string, unknown>; retryAfter?: number
  }) {
    const detail = init.detail || init.title || defaultMessage(init.status)
    super(detail)
    this.name = 'ApiError'
    this.status = init.status
    this.code = init.code || codeFor(init.status)
    this.detail = detail
    this.hint = init.hint
    this.fieldErrors = init.field_errors ?? {}
    this.details = init.details
    this.retryAfter = init.retryAfter
  }
}

function codeFor(status: number): string {
  switch (status) {
    case 401: return 'unauthenticated'
    case 403: return 'forbidden'
    case 404: return 'not_found'
    case 409: return 'conflict'
    case 412: return 'precondition_failed'
    case 422: return 'validation_failed'
    case 429: return 'rate_limited'
    case 502: return 'upstream_error'
    case 503: return 'unavailable'
    default: return status === 0 ? 'network_error' : 'error'
  }
}

function defaultMessage(status: number): string {
  switch (status) {
    case 0: return "Can't reach the Avalok server. Check your connection and try again."
    case 401: return 'Your session has expired. Sign in again.'
    case 403: return "You don't have access to this."
    case 404: return "This doesn't exist anymore."
    case 429: return 'Too many requests. Wait a moment and try again.'
    case 502: return 'The log source returned an error.'
    case 503: return 'The server is temporarily unavailable.'
    default: return `Request failed (${status})`
  }
}

/** Human message for any thrown value, for Alerts and toasts. */
export function errorMessage(err: unknown): string {
  if (err instanceof ApiError) return err.detail
  if (err instanceof Error) return err.message
  return String(err)
}

// ── Session expiry hook ───────────────────────────────────

let onUnauthenticated: (() => void) | null = null
/** The app shell registers this to redirect to /login?return_to= when a call returns 401. */
export function setUnauthenticatedHandler(fn: (() => void) | null) {
  onUnauthenticated = fn
}

// ── Core request ──────────────────────────────────────────

type QueryValue = string | number | boolean | undefined | null | (string | number)[]
export type Query = Record<string, QueryValue>

export function buildQuery(query?: Query): string {
  if (!query) return ''
  const params = new URLSearchParams()
  for (const [k, v] of Object.entries(query)) {
    if (v === undefined || v === null || v === '') continue
    if (Array.isArray(v)) v.forEach(x => params.append(k, String(x)))
    else params.set(k, String(v))
  }
  const s = params.toString()
  return s ? `?${s}` : ''
}

interface RequestOptions {
  query?: Query
  body?: unknown
  signal?: AbortSignal
  /** Don't trigger the global 401 redirect (login, auth options, /me probes). */
  noAuthRedirect?: boolean
  headers?: Record<string, string>
}

export async function request<T>(method: string, path: string, opts: RequestOptions = {}): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json, application/problem+json', ...opts.headers }
  const mutating = method !== 'GET' && method !== 'HEAD'
  if (mutating) headers['X-Avalok-Request'] = '1'
  let body: BodyInit | undefined
  if (opts.body instanceof FormData) body = opts.body
  else if (opts.body !== undefined) {
    headers['Content-Type'] = 'application/json'
    body = JSON.stringify(opts.body)
  }

  let res: Response
  try {
    res = await fetch(path + buildQuery(opts.query), { method, headers, body, credentials: 'same-origin', signal: opts.signal })
  } catch (err) {
    if (err instanceof DOMException && err.name === 'AbortError') throw err
    throw new ApiError({ status: 0 })
  }

  if (!res.ok) {
    let problem: Record<string, unknown> = {}
    const text = await res.text().catch(() => '')
    try { problem = text ? JSON.parse(text) : {} } catch { problem = { detail: text.slice(0, 200) } }
    const retry = Number(res.headers.get('Retry-After'))
    const err = new ApiError({
      status: res.status,
      code: problem.code as string | undefined,
      title: problem.title as string | undefined,
      detail: (problem.detail ?? problem.error) as string | undefined,
      hint: problem.hint as string | undefined,
      field_errors: problem.field_errors as Record<string, string> | undefined,
      details: problem.details as Record<string, unknown> | undefined,
      retryAfter: Number.isFinite(retry) && retry > 0 ? retry : undefined,
    })
    if (res.status === 401 && !opts.noAuthRedirect) onUnauthenticated?.()
    throw err
  }

  if (res.status === 204) return undefined as T
  const ct = res.headers.get('Content-Type') || ''
  if (ct.includes('json')) return (await res.json()) as T
  return (await res.text()) as unknown as T
}

const get = <T>(path: string, query?: Query, signal?: AbortSignal) => request<T>('GET', path, { query, signal })
const post = <T>(path: string, body?: unknown, query?: Query) => request<T>('POST', path, { body, query })
const put = <T>(path: string, body?: unknown) => request<T>('PUT', path, { body })
const patch = <T>(path: string, body?: unknown) => request<T>('PATCH', path, { body })
const del = <T = void>(path: string, query?: Query) => request<T>('DELETE', path, { query })

const V1 = '/api/v1'
const enc = encodeURIComponent

export interface ListParams {
  limit?: number
  cursor?: string
}

export interface ServiceListParams extends ListParams {
  q?: string
  label?: string[]
  health?: string
  origin?: string
  sort?: 'name' | 'health' | 'updated'
  /** Narrow to one group of the grouped view: key=value, or key= for "no value". */
  group?: string[]
  /** Only services with a source in this product (id). */
  product?: string
}

export interface SourceListParams extends ListParams {
  q?: string
  service_id?: string
  connection_id?: string
  agent_id?: string
  kind?: string
  label?: string[]
  health?: string
  /** Only kinds that have files (object-prefix, file, iis). */
  browsable?: boolean
  /** `service` groups by service name (sources without a service last), then name. */
  sort?: 'name' | 'service'
  /** Only members of this product (id). */
  product?: string
}

export interface AuditParams extends ListParams {
  actor?: string
  action?: string
  target_id?: string
  outcome?: string
  from?: string
  to?: string
}

export interface ConnectionInput {
  name: string
  kind: string
  description?: string
  config: Record<string, unknown>
  secret?: Record<string, string>
  labels?: Record<string, string>
}

export interface SourceInput {
  name: string
  kind: string
  service_id?: string
  connection_id?: string
  agent_id?: string
  config: Record<string, unknown>
  labels?: Record<string, string>
}

export interface AuthProviderInput {
  id?: string
  kind: 'oidc' | 'saml'
  display_name: string
  enabled: boolean
  config: Record<string, unknown>
  secret?: Record<string, string>
}

export const api = {
  // Public
  version: () => get<VersionInfo>(`${V1}/version`),
  authOptions: () => request<AuthOptions>('GET', `${V1}/auth/options`, { noAuthRedirect: true }),
  localLogin: (username: string, password: string) =>
    request<LoginResult>('POST', `${V1}/auth/local/login`, { body: { username, password }, noAuthRedirect: true }),
  loginMFA: (mfaToken: string, code: string) =>
    request<LoginResult>('POST', `${V1}/auth/local/mfa`, { body: { mfa_token: mfaToken, code }, noAuthRedirect: true }),
  loginMFASetup: (mfaToken: string) =>
    request<MFASetup>('POST', `${V1}/auth/local/mfa-setup`, { body: { mfa_token: mfaToken }, noAuthRedirect: true }),
  loginMFASetupConfirm: (mfaToken: string, code: string) =>
    request<LoginResult>('POST', `${V1}/auth/local/mfa-setup/confirm`, { body: { mfa_token: mfaToken, code }, noAuthRedirect: true }),
  passwordLink: (token: string) =>
    request<PasswordLinkInfo>('GET', `${V1}/auth/password-links/${enc(token)}`, { noAuthRedirect: true }),
  usePasswordLink: (token: string, password: string) =>
    request<LoginResult>('POST', `${V1}/auth/password-links/${enc(token)}`, { body: { password }, noAuthRedirect: true }),
  ssoLoginURL: (providerId: string, returnTo?: string) => `/auth/sso/${enc(providerId)}/login${buildQuery({ return_to: returnTo })}`,

  // Session
  me: () => request<Me>('GET', `${V1}/me`, { noAuthRedirect: true }),
  logout: () => request<void>('POST', `${V1}/auth/logout`, { noAuthRedirect: true }),
  changePassword: (current: string, next: string) => put<void>(`${V1}/me/password`, { current, new: next }),
  mySecurity: () => get<MySecurity>(`${V1}/me/security`),
  startMFASetup: () => post<MFASetup>(`${V1}/me/mfa/setup`, {}),
  confirmMFASetup: (code: string) => post<{ recovery_codes: string[] }>(`${V1}/me/mfa/confirm`, { code }),
  disableMFA: (body: { password?: string; code?: string }) => post<void>(`${V1}/me/mfa/disable`, body),
  regenerateRecoveryCodes: (body: { password?: string; code?: string }) =>
    post<{ recovery_codes: string[] }>(`${V1}/me/mfa/recovery-codes`, body),
  linkIdentity: (body: { provider: string; password?: string; code?: string }) =>
    post<{ redirect: string }>(`${V1}/me/identities/link`, body),
  unlinkMyIdentity: (provider: string) => del(`${V1}/me/identities/${enc(provider)}`),
  listTokens: () => get<APIToken[]>(`${V1}/me/tokens`),
  createToken: (name: string, expires_in_days?: number) =>
    post<{ token: APIToken; plaintext: string }>(`${V1}/me/tokens`, { name, expires_in_days }),
  deleteToken: (id: string) => del(`${V1}/me/tokens/${enc(id)}`),

  // Catalog
  listServices: (p: ServiceListParams = {}, signal?: AbortSignal) => get<Page<Service>>(`${V1}/services`, { ...p }, signal),
  serviceGroups: (p: Omit<ServiceListParams, keyof ListParams | 'sort'> & { by: string; then?: string }) =>
    get<{ by: string; then: string; groups: ServiceGroup[] }>(`${V1}/services/groups`, { ...p }),
  getService: (id: string) => get<Service>(`${V1}/services/${enc(id)}`),
  createService: (body: Partial<Service>) => post<Service>(`${V1}/services`, body),
  updateService: (id: string, body: Partial<Service>) => patch<Service>(`${V1}/services/${enc(id)}`, body),
  deleteService: (id: string, cascade = false) => del(`${V1}/services/${enc(id)}`, { cascade: cascade || undefined }),
  labels: () => get<{ keys: Record<string, string[]> }>(`${V1}/labels`),

  listProducts: (p: { q?: string } = {}) => get<{ items: Product[]; total: number }>(`${V1}/products`, { ...p }),
  getProduct: (id: string) => get<Product>(`${V1}/products/${enc(id)}`),
  createProduct: (body: ProductInput) => post<Product>(`${V1}/products`, body),
  updateProduct: (id: string, body: ProductInput) => patch<Product>(`${V1}/products/${enc(id)}`, body),
  deleteProduct: (id: string) => del(`${V1}/products/${enc(id)}`),
  previewProduct: (rules: ProductRule[], signal?: AbortSignal) =>
    request<AccessPreview>('POST', `${V1}/products/preview`, { body: { rules }, signal }),

  listSources: (p: SourceListParams = {}, signal?: AbortSignal) => get<Page<Source>>(`${V1}/sources`, { ...p }, signal),
  getSource: (id: string) => get<Source>(`${V1}/sources/${enc(id)}`),
  createSource: (body: SourceInput) => post<Source>(`${V1}/sources`, body),
  updateSource: (id: string, body: Partial<SourceInput>) => patch<Source>(`${V1}/sources/${enc(id)}`, body),
  deleteSource: (id: string) => del(`${V1}/sources/${enc(id)}`),
  checkSource: (id: string) => post<Status>(`${V1}/sources/${enc(id)}/check`),

  // Files
  listFiles: (id: string, path: string, cursor?: string, limit = 200) =>
    get<FileList>(`${V1}/sources/${enc(id)}/files`, { path, cursor, limit }),
  readFile: (id: string, path: string, offset: number, lines = 500) =>
    get<FilePage>(`${V1}/sources/${enc(id)}/files/read`, { path, offset, lines }),
  fileDownloadURL: (id: string, path: string) => `${V1}/sources/${enc(id)}/files/download${buildQuery({ path })}`,
  searchFiles: (id: string, body: SearchRequest) => post<SearchResult>(`${V1}/sources/${enc(id)}/files/search`, body),

  // Fleet
  connectionKinds: () => get<KindSchema[]>(`${V1}/connection-kinds`),
  listConnections: (p: ListParams & { q?: string; kind?: string } = {}) => get<Page<Connection>>(`${V1}/connections`, { ...p }),
  getConnection: (id: string) => get<Connection>(`${V1}/connections/${enc(id)}`),
  createConnection: (body: ConnectionInput) => post<Connection>(`${V1}/connections`, body),
  updateConnection: (id: string, body: Partial<ConnectionInput>) => patch<Connection>(`${V1}/connections/${enc(id)}`, body),
  deleteConnection: (id: string, cascade = false) => del(`${V1}/connections/${enc(id)}`, { cascade: cascade || undefined }),
  testConnectionDraft: (body: { kind: string; config: Record<string, unknown>; secret?: Record<string, string> }) =>
    post<{ steps: TestStep[] }>(`${V1}/connections/test`, body),
  testConnection: (id: string, body?: { config?: Record<string, unknown>; secret?: Record<string, string> }) =>
    post<{ steps: TestStep[] }>(`${V1}/connections/${enc(id)}/test`, body ?? {}),
  exploreConnection: (id: string, path = '') => get<ExploreItem[]>(`${V1}/connections/${enc(id)}/explore`, { path }),
  importFromConnection: (id: string, body: { items: Partial<Source>[]; service_id?: string; create_services?: boolean }) =>
    post<{ created: number; skipped: number }>(`${V1}/connections/${enc(id)}/import`, body),

  listAgents: (p: ListParams & { q?: string; connected?: boolean; label?: string[] } = {}) => get<Page<Agent>>(`${V1}/agents`, { ...p }),
  getAgent: (id: string) => get<Agent>(`${V1}/agents/${enc(id)}`),
  updateAgent: (id: string, body: { name?: string; labels?: Record<string, string> }) => patch<Agent>(`${V1}/agents/${enc(id)}`, body),
  deleteAgent: (id: string) => del(`${V1}/agents/${enc(id)}`),
  revokeAgent: (id: string) => post<void>(`${V1}/agents/${enc(id)}/revoke`),
  exploreAgent: (id: string, path = '') => get<ExploreItem[]>(`${V1}/agents/${enc(id)}/explore`, { path }),
  importFromAgent: (id: string, body: { items: Partial<Source>[]; service_id?: string; create_services?: boolean }) =>
    post<{ created: number; skipped: number }>(`${V1}/agents/${enc(id)}/import`, body),

  listEnrollmentTokens: () => get<EnrollmentToken[] | Page<EnrollmentToken>>(`${V1}/enrollment-tokens`),
  createEnrollmentToken: (body: { name: string; labels?: Record<string, string>; max_uses?: number; expires_in_hours?: number }) =>
    post<EnrollmentTokenCreated>(`${V1}/enrollment-tokens`, body),
  deleteEnrollmentToken: (id: string) => del(`${V1}/enrollment-tokens/${enc(id)}`),

  // Admin: users and access
  listUsers: (p: ListParams & { q?: string; disabled?: boolean; role?: GlobalRole; kind?: UserKindFilter; status?: 'pending' | 'locked' } = {}) =>
    get<Page<User>>(`${V1}/users`, { ...p }),
  getUser: (id: string) => get<UserDetail>(`${V1}/users/${enc(id)}`),
  createUser: (body: NewUserInput) => post<OneTimeCredential>(`${V1}/users`, body),
  bulkCreateUsers: (users: NewUserInput[], mode: NewUserInput['mode']) => post<BulkResult>(`${V1}/users/bulk`, { users, mode }),
  lookupUsers: (q: string) => get<{ items: UserRef[] }>(`${V1}/users/lookup`, { q }),
  updateUser: (id: string, body: { disabled?: boolean; role?: GlobalRole; name?: string; email?: string; team_ids?: string[]; expires_at?: string | null }) =>
    patch<UserDetail>(`${V1}/users/${enc(id)}`, body),
  reinviteUser: (id: string) => post<OneTimeCredential>(`${V1}/users/${enc(id)}/invite`, {}),
  revokeInvite: (id: string) => del(`${V1}/users/${enc(id)}/invite`),
  resetUserPassword: (id: string, mode: 'link' | 'temporary') => post<OneTimeCredential>(`${V1}/users/${enc(id)}/reset-password`, { mode }),
  unlockUser: (id: string) => post<UserDetail>(`${V1}/users/${enc(id)}/unlock`, {}),
  resetUserMFA: (id: string) => request<UserDetail>('DELETE', `${V1}/users/${enc(id)}/mfa`),
  unlinkUserIdentity: (id: string, provider: string) => request<UserDetail>('DELETE', `${V1}/users/${enc(id)}/identities/${enc(provider)}`),
  /** Link SSO by hand: `subject` (the IdP's user ID) links now, `email` links at their next sign-in. */
  addUserIdentity: (id: string, body: { provider: string; email?: string; subject?: string }) =>
    post<UserDetail>(`${V1}/users/${enc(id)}/identities`, body),
  deleteIdentityClaim: (id: string, provider: string) => request<UserDetail>('DELETE', `${V1}/users/${enc(id)}/identity-claims/${enc(provider)}`),
  addUserPassword: (id: string, mode: 'invite' | 'temporary') => post<OneTimeCredential>(`${V1}/users/${enc(id)}/password`, { mode }),
  removeUserPassword: (id: string) => request<UserDetail>('DELETE', `${V1}/users/${enc(id)}/password`),
  signInSummary: (withoutProviders?: string[]) =>
    get<SignInSummary>(`${V1}/users/sign-in-summary`, { without: withoutProviders?.length ? withoutProviders.join(',') : undefined }),
  addGroupMembersToTeam: (id: string) => post<{ added: number; team: Team }>(`${V1}/teams/${enc(id)}/add-group-members`, {}),
  listRoles: () => get<{ items: RoleInfo[]; admin_registration: SecuritySettings['admin_registration'] }>(`${V1}/roles`),
  getSecuritySettings: () => get<SecuritySettings>(`${V1}/settings/security`),
  updateSecuritySettings: (body: Partial<SecuritySettings>) => put<SecuritySettings>(`${V1}/settings/security`, body),
  deleteUser: (id: string) => del(`${V1}/users/${enc(id)}`),
  userAccess: (id: string) => get<UserAccess>(`${V1}/users/${enc(id)}/access`),
  userSessions: (id: string) => get<Session[]>(`${V1}/users/${enc(id)}/sessions`),
  revokeSession: (id: string) => del(`${V1}/sessions/${enc(id)}`),

  listTeams: () => get<Team[] | Page<Team>>(`${V1}/teams`),
  getTeam: (id: string) => get<Team>(`${V1}/teams/${enc(id)}`),
  createTeam: (body: Partial<Team>) => post<Team>(`${V1}/teams`, body),
  updateTeam: (id: string, body: Partial<Team>) => put<Team>(`${V1}/teams/${enc(id)}`, body),
  deleteTeam: (id: string) => del(`${V1}/teams/${enc(id)}`),
  teamNames: () => get<{ items: TeamRef[] }>(`${V1}/team-names`),

  listAccessGrants: (product?: string) => get<Page<AccessGrantView>>(`${V1}/access-grants`, { product }),
  createAccessGrant: (body: AccessGrantInput) => post<AccessGrantView>(`${V1}/access-grants`, body),
  updateAccessGrant: (id: string, body: AccessGrantInput) => put<AccessGrantView>(`${V1}/access-grants/${enc(id)}`, body),
  deleteAccessGrant: (id: string) => del(`${V1}/access-grants/${enc(id)}`),
  /** The products a draft grant covers (bounded to the caller's owned products for owners). */
  previewAccessGrant: (body: Pick<AccessGrantInput, 'scope' | 'selector' | 'product_ids'>, signal?: AbortSignal) =>
    request<{ products: { id: string; name: string }[]; count: number }>('POST', `${V1}/access-grants/preview`, { body, signal }),
  productAccess: (id: string) => get<{ items: ProductAccessEntry[] }>(`${V1}/products/${enc(id)}/access`),

  listAuthProviders: () => get<AuthProvider[] | Page<AuthProvider>>(`${V1}/auth-providers`),
  createAuthProvider: (body: AuthProviderInput) => post<AuthProvider>(`${V1}/auth-providers`, body),
  updateAuthProvider: (id: string, body: Partial<AuthProviderInput>) => patch<AuthProvider>(`${V1}/auth-providers/${enc(id)}`, body),
  deleteAuthProvider: (id: string) => del(`${V1}/auth-providers/${enc(id)}`),
  testAuthProvider: (id: string) => post<{ steps: TestStep[] }>(`${V1}/auth-providers/${enc(id)}/test`),

  listAudit: (p: AuditParams = {}) => get<Page<AuditEvent>>(`${V1}/audit`, { ...p }),
  auditExportURL: (format: 'csv' | 'jsonl', p: AuditParams = {}) =>
    `${V1}/audit/export${buildQuery({ ...p, cursor: undefined, limit: undefined, format })}`,

  getSettings: () => get<Settings>(`${V1}/settings`),
  updateSettings: (body: Settings) => put<Settings>(`${V1}/settings`, body),
  diagnostics: () => get<Diagnostics>(`${V1}/diagnostics`),
  supportBundleURL: () => `${V1}/diagnostics/bundle`,
  exportURL: () => `${V1}/export`,
}

/** Some list endpoints may answer a bare array or a Page; normalize to an array. */
export function itemsOf<T>(res: T[] | Page<T> | undefined | null): T[] {
  if (!res) return []
  return Array.isArray(res) ? res : res.items ?? []
}
