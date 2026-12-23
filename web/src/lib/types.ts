// TypeScript mirrors of the Go JSON shapes (internal/model, internal/connector).
// Field names are snake_case on purpose: they are the wire format. See docs/design/v2-api.md.

export type Labels = Record<string, string>

export type Health = 'unknown' | 'ok' | 'degraded' | 'down'

export interface Status {
  health: Health
  message?: string
  checked_at?: string
  /** Sources: when checks first found what it reads no longer exists. It is removed automatically if it doesn't come back. */
  missing_since?: string
}

export type Origin = 'manual' | 'discovered' | 'crd'

export type ConnectionKind = 'kubernetes' | 's3' | 'azureblob' | 'azurefile' | 'gcs' | 'ssh' | 'winrm' | 'agent'

export type SourceKind =
  | 'k8s-workload'
  | 'object-prefix'
  | 'file'
  | 'journald'
  | 'docker'
  | 'containerd'
  | 'iis'
  | 'eventlog'

/** What someone may do on a source: read (tail, read, search; guests), full (+ download), admin. */
export type Role = 'read' | 'full' | 'admin'

export interface Page<T> {
  items: T[]
  next_cursor?: string
  total: number
}

export interface Connection {
  id: string
  name: string
  kind: ConnectionKind
  description?: string
  config: Record<string, unknown>
  secret_keys?: string[]
  labels: Labels
  status: Status
  created_at: string
  updated_at: string
}

export interface Service {
  id: string
  name: string
  display_name?: string
  description?: string
  labels: Labels
  origin: Origin
  source_count: number
  status: Status
  created_at: string
  updated_at: string
}

/** One value of a label in the catalog's grouped view, with how many services carry it. "" is "no value". */
export interface ServiceGroup {
  value: string
  count: number
  children?: ServiceGroup[]
}

/** What a product rule points at. */
export type ProductRuleKind = 'namespace' | 'connection' | 'agent' | 'service' | 'source' | 'labels'

/** Adds sources to a product. Only the fields of its kind are set. */
export interface ProductRule {
  id?: string
  kind: ProductRuleKind
  connection_id?: string
  agent_id?: string
  service_id?: string
  source_id?: string
  namespace?: string
  selector?: Selector
  note?: string
  /** Read-only: name of what the rule points at ('' when you can't see it). */
  target_name?: string
  /** Read-only: sources you can see that the rule matches. */
  matches?: number
}

export interface ProductStats {
  sources: number
  services: number
  kinds: Partial<Record<SourceKind, number>>
  health: Partial<Record<Health, number>>
}

/**
 * A named container of sources picked from anywhere (clusters, servers, storage, Windows hosts).
 * Membership comes from rules, so one source can be in several products.
 */
export interface Product {
  id: string
  name: string
  display_name?: string
  description?: string
  /** Set by admins and matched by access grants. Avalok gives labels no meaning. */
  labels: Labels
  rules: ProductRule[]
  created_by?: string
  created_at: string
  updated_at: string
  stats?: ProductStats
  /** Your level on the product (absent for admins and auditors, who see every product). */
  access?: AccessLevel
  /** You may change the product itself (admins only). */
  can_edit: boolean
  /** You may manage who can view it (admins and the product's owners). */
  can_manage_access: boolean
}

export interface ProductInput {
  name?: string
  display_name?: string
  description?: string
  labels?: Labels
  rules?: ProductRule[]
}

export interface Source {
  id: string
  name: string
  kind: SourceKind
  service_id?: string
  connection_id?: string
  agent_id?: string
  config: Record<string, unknown>
  labels: Labels
  effective_labels: Labels
  /** Catalog viewers only: how many products include this source. */
  product_count?: number
  access?: Role
  origin: Origin
  discovery_key?: string
  status: Status
  created_at: string
  updated_at: string
}

export interface Agent {
  id: string
  name: string
  mode: 'vm' | 'cluster'
  hostname: string
  os: string
  arch: string
  version: string
  labels: Labels
  facts?: Record<string, string>
  allowed?: string[]
  hub_id?: string
  connected: boolean
  last_seen_at?: string
  enrolled_at: string
  revoked: boolean
  status: Status
}

export interface EnrollmentToken {
  id: string
  name: string
  prefix: string
  labels: Labels
  max_uses: number
  uses: number
  expires_at?: string
  created_by: string
  created_at: string
}

export interface EnrollmentTokenCreated {
  token: EnrollmentToken
  plaintext: string
  install: { linux: string; windows: string; helm: string; docker: string }
}

export type IdentityProviderKind = 'oidc' | 'saml' | 'local'

/**
 * Account type: platform-wide rights only. What someone can do on a product (owner or viewer)
 * comes from access grants.
 */
export type GlobalRole = 'admin' | 'auditor' | 'member' | 'guest'

/** Level on a product. */
export type AccessLevel = 'owner' | 'viewer'

export interface User {
  id: string
  email: string
  name: string
  /** How the account was created ("local" for local users). */
  provider: string
  provider_kind: IdentityProviderKind
  groups: string[]
  role: GlobalRole
  /** The role follows role groups / admin emails at the IdP. */
  role_from_idp: boolean
  is_admin: boolean
  disabled: boolean
  /** The account is disabled once this passes (required for guests). */
  expires_at?: string
  /** In lists: a member or guest that no access grant gives any product. */
  no_access?: boolean
  created_by?: string
  created_at: string
  last_login_at?: string
  /** Local sign-in state. */
  username?: string
  has_password: boolean
  /** Invited, hasn't chosen a password yet. */
  pending: boolean
  locked_until?: string
  mfa_enabled: boolean
  /** Single sign-on providers they can sign in with (ids). */
  sso_providers?: string[]
  identities?: UserIdentity[]
  /** Pending "this user is <email> at <provider>" links, used at their next SSO sign-in. */
  identity_claims?: IdentityClaim[]
}

export interface IdentityClaim {
  provider: string
  email: string
  created_by?: string
  created_at: string
}

/** How people can sign in, for warnings before turning a method off. */
export interface SignInSummary {
  password_only: number
  sso_only: number
  both: number
  /** With ?without=…: people who can sign in only through those providers. */
  only_through?: number
}

export type UserKindFilter = 'password' | 'sso' | 'password_only' | 'sso_only'

export interface UserIdentity {
  provider: string
  provider_kind: IdentityProviderKind
  email: string
  linked_at: string
  last_login_at?: string
}

export interface UserRef {
  id: string
  email: string
  name: string
  role: GlobalRole
  disabled?: boolean
}

/** GET /users/{id}. */
export interface UserDetail extends User {
  invite_expires_at?: string
  team_ids: string[]
  /** Products the user can access through grants (empty for admins and auditors). */
  products: { id: string; name: string; level: AccessLevel; owner: boolean }[]
  mfa_required: boolean
}

export interface RoleInfo {
  id: GlobalRole
  name: string
  description: string
  source_cap: Role
  permissions: Permission[]
  mfa_required: boolean
}

export type Permission =
  | 'users.read' | 'users.manage' | 'users.lookup' | 'teams.read' | 'teams.manage' | 'teams.lookup'
  | 'access.read' | 'access.manage' | 'sso.read' | 'sso.manage' | 'audit.read' | 'settings.read' | 'settings.write'
  | 'diagnostics.read' | 'products.admin' | 'catalog.read' | 'catalog.manage' | 'fleet.read' | 'fleet.manage' | 'system'

export interface NewUserInput {
  email: string
  name?: string
  username?: string
  role: GlobalRole
  /** Team / product ids or names. */
  teams?: string[]
  products?: string[]
  mode: 'invite' | 'password'
  /** Required for guests. */
  expires_at?: string
}

/** One-time result of creating a user, re-inviting or resetting a password. */
export interface OneTimeCredential {
  user?: User
  invite_url?: string
  password?: string
  expires_at?: string
}

export interface BulkResult {
  created: number
  failed: number
  results: (OneTimeCredential & { email: string; error?: string })[]
}

export interface SecuritySettings {
  admin_registration: 'blocked' | 'allowed'
  require_mfa_roles: GlobalRole[]
  link_by_email: boolean
}

export interface MFASetup {
  secret: string
  uri: string
  qr_code: string
}

/** Local sign-in response: done (session started) or a second step. */
export type LoginStep = '' | 'mfa' | 'mfa_setup'

export interface LoginResult {
  step: LoginStep
  mfa_token?: string
  user?: User
  must_change_password?: boolean
  recovery_codes?: string[]
  recovery_codes_left?: number
}

export interface PasswordLinkInfo {
  purpose: 'invite' | 'reset'
  email: string
  name: string
  username: string
  expires_at: string
  mfa_required: boolean
  local_enabled: boolean
  /** They already sign in with single sign-on; this link adds a password. */
  has_sso?: boolean
  org_name?: string
}

export interface MySecurity {
  has_password: boolean
  mfa_enabled: boolean
  mfa_required: boolean
  recovery_codes_left: number
  identities: UserIdentity[]
  providers: { id: string; kind: IdentityProviderKind; display_name: string }[]
  sso_ready: boolean
}

export interface Session {
  id: string
  user_id: string
  created_at: string
  expires_at: string
  last_seen_at: string
  ip: string
  user_agent: string
}

export interface APIToken {
  id: string
  user_id: string
  name: string
  prefix: string
  expires_at?: string
  last_used_at?: string
  created_at: string
}

export interface Requirement {
  key: string
  operator: 'In' | 'NotIn' | 'Exists' | 'DoesNotExist' | 'Glob'
  values?: string[]
}

export interface Selector {
  match_labels?: Record<string, string>
  match_expressions?: Requirement[]
}

export interface Team {
  id: string
  name: string
  description?: string
  idp_groups: string[]
  members?: string[]
  created_at: string
  updated_at: string
}

export interface AuthProvider {
  id: string
  kind: IdentityProviderKind
  display_name: string
  enabled: boolean
  managed: boolean
  config: Record<string, unknown>
  secret_keys?: string[]
  created_at: string
  updated_at: string
}

export interface AuditEvent {
  id: number
  at: string
  actor_id?: string
  actor_email?: string
  action: string
  target_type?: string
  target_id?: string
  target_name?: string
  ip?: string
  outcome: 'success' | 'denied' | 'error'
  details?: Record<string, unknown>
}

// ── Session ───────────────────────────────────────────────

export interface Permissions {
  admin: boolean
  role: GlobalRole
  /** Account type permissions, plus users.lookup and teams.lookup for product owners. */
  perms: Permission[]
  /** False for someone with nothing granted yet: they see an empty page. */
  has_access: boolean
  /** Owns at least one product (manages viewer access to it). */
  owns_products: boolean
  can_download: boolean
  can_view_fleet: boolean
  can_manage_fleet: boolean
  can_view_catalog: boolean
  can_manage_catalog: boolean
  max_role?: Role | ''
}

export interface Me {
  user: User
  teams: { id: string; name: string }[]
  permissions: Permissions
  /** Signed in with a temporary password that must be replaced. */
  must_change_password?: boolean
}

export interface AuthOptions {
  local: boolean
  providers: { id: string; kind: IdentityProviderKind; display_name: string }[]
  banner?: string
}

export interface VersionInfo {
  version: string
  commit: string
  built_at: string
}

// ── Connector schema (internal/connector) ─────────────────

export type FieldType = 'text' | 'password' | 'textarea' | 'select' | 'bool' | 'number' | 'list'

export interface FieldOption {
  value: string
  label: string
  help?: string
}

export interface Field {
  key: string
  label: string
  type: FieldType
  required?: boolean
  secret?: boolean
  placeholder?: string
  help?: string
  default?: unknown
  options?: FieldOption[]
  show_if?: Record<string, string[]>
  advanced?: boolean
}

export interface SourceSchema {
  kind: SourceKind
  display_name: string
  description?: string
  browsable: boolean
  fields: Field[]
}

export interface KindSchema {
  kind: ConnectionKind
  display_name: string
  description: string
  category: 'kubernetes' | 'object-storage' | 'host' | string
  docs_path?: string
  fields: Field[]
  sources: SourceSchema[]
}

export interface TestStep {
  name: string
  ok: boolean
  warning?: boolean
  message?: string
  hint?: string
}

export interface ExploreItem {
  name: string
  path: string
  type: string
  leaf: boolean
  labels?: Labels
  status?: Status
  suggested?: Partial<Source>
}

export interface FileEntry {
  path: string
  name: string
  is_dir: boolean
  size: number
  modified: string
}

export interface FileList {
  entries: FileEntry[]
  next_cursor?: string
}

export interface FilePage {
  path: string
  size: number
  offset: number
  next_offset: number
  lines: string[]
  eof: boolean
  compressed: boolean
}

export interface SearchRequest {
  path: string
  pattern: string
  regex: boolean
  max_hits: number
}

export interface SearchHit {
  path: string
  line: number
  text: string
}

export interface SearchResult {
  hits: SearchHit[]
  truncated: boolean
}

// ── Admin ─────────────────────────────────────────────────

export interface Settings {
  org_name: string
  login_banner: string
  default_tail_lines: number
  session_ttl_hours: number
  idle_timeout_minutes: number
  local_login_enabled: boolean
}

export interface DiagnosticCheck {
  name: string
  ok: boolean
  message: string
  hint?: string
}

export interface HubInfo {
  id: string
  addr: string
  upstreams: number
  subscribers: number
  agents: number
  last_heartbeat: string
}

export interface Diagnostics {
  version: string
  role: string
  uptime_seconds: number
  checks: DiagnosticCheck[]
  hubs: HubInfo[]
  stats: { users: number; services: number; sources: number; agents: number; connections: number }
}

export interface UserAccess {
  admin: boolean
  role: GlobalRole
  /** Admins and auditors cover every product without grants. */
  all_products: boolean
  has_access: boolean
  teams: TeamRef[]
  products: {
    id: string
    name: string
    level: AccessLevel
    /** The grants behind it: direct, or through these teams. */
    via: { grant_id: string; level: AccessLevel; teams: TeamRef[]; direct: boolean }[] | null
  }[]
  source_count: number
  sample: Source[]
}

export interface TeamRef {
  id: string
  name: string
}

export type GrantScope = 'selector' | 'products' | 'all'

/** Gives teams and people a level on the products it matches. */
export interface AccessGrant {
  id: string
  level: AccessLevel
  scope: GrantScope
  /** scope = selector: matched literally against product labels. */
  selector?: Selector
  product_ids: string[]
  team_ids: string[]
  user_ids: string[]
  expires_at?: string
  /** Created by this owner: only ever covers products they own, as viewer. */
  bounded_by?: string
  note?: string
  created_by?: string
  created_at: string
  updated_at: string
}

/** A grant with what it resolves to, from GET /access-grants. */
export interface AccessGrantView extends AccessGrant {
  products: { id: string; name: string }[]
  teams: TeamRef[]
  users: UserRef[]
  can_change: boolean
}

export interface AccessGrantInput {
  level: AccessLevel
  scope: GrantScope
  selector?: Selector
  product_ids?: string[]
  team_ids: string[]
  user_ids: string[]
  expires_at?: string | null
  note?: string
}

/** GET /products/{id}/access. */
export interface ProductAccessEntry {
  grant_id: string
  level: AccessLevel
  /** False when the grant matches but its creator no longer owns the product. */
  effective: boolean
  grant: AccessGrant
  teams: TeamRef[]
  users: UserRef[]
  can_change: boolean
}

export interface AccessPreview {
  count: number
  sample: Source[]
}


// ── Live tail wire format ─────────────────────────────────

/** One log line on the wire (connector.Line). */
export interface WireLine {
  t?: string
  i?: string
  s?: string
  m: string
}

export type StreamMode = 'tail' | 'live'

export type ServerFrame =
  | { type: 'subscribed'; sub: string; source: { id: string; name: string; kind: SourceKind } }
  | { type: 'lines'; sub: string; seq: number; lines: WireLine[] }
  | { type: 'history_end'; sub: string }
  | { type: 'skipped'; sub: string; count: number; reason: 'too_far_behind' | 'resume_gap' | string }
  | { type: 'status'; sub: string; state: 'connecting' | 'live' | 'reconnecting' | 'error'; message?: string }
  | { type: 'error'; sub: string; code: 'forbidden' | 'not_found' | 'limit' | 'upstream_error' | string; message?: string }
  | { type: 'closed'; sub: string; reason: 'access_revoked' | 'source_deleted' | 'unsubscribed' | string }
  | { type: 'reconnect'; after_ms: number }
  | { type: 'pong' }
