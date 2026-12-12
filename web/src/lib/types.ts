// TypeScript mirrors of the Go JSON shapes (internal/model, internal/connector).
// Field names are snake_case on purpose: they are the wire format. See docs/design/v2-api.md.

export type Labels = Record<string, string>

export type Health = 'unknown' | 'ok' | 'degraded' | 'down'

export interface Status {
  health: Health
  message?: string
  checked_at?: string
}

export type Origin = 'manual' | 'discovered' | 'crd' | 'imported'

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

export type Role = 'viewer' | 'operator' | 'editor' | 'admin'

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

export interface User {
  id: string
  email: string
  name: string
  provider: string
  provider_kind: IdentityProviderKind
  groups: string[]
  is_admin: boolean
  disabled: boolean
  created_at: string
  last_login_at?: string
}

/** What the identity provider sent at a user's last SSO sign-in (GET /users/{id}/sign-in). */
export interface LoginDetails {
  at: string
  provider: string
  provider_kind: IdentityProviderKind
  /** SAML attributes or OIDC claims, name → values. */
  attributes: Record<string, string[]>
  /** Attribute the groups / roles were read from; absent when none was found. */
  groups_from?: string
  roles_from?: string
  groups: string[]
  roles: string[]
  warnings?: string[]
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

export interface Policy {
  id: string
  team_id: string
  role: Exclude<Role, 'admin'>
  selector: Selector
  description?: string
}

export interface Team {
  id: string
  name: string
  description?: string
  idp_groups: string[]
  members?: string[]
  policies: Policy[]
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
  can_create_services: boolean
  can_create_sources: boolean
  max_role?: Role | ''
}

export interface Me {
  user: User
  teams: { id: string; name: string; role: Role }[]
  permissions: Permissions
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
  teams: { id: string; name: string; role?: Role }[]
  policies: Policy[]
  source_count: number
  sample: Source[]
}

export interface AccessPreview {
  count: number
  sample: Source[]
}

export interface ImportReport {
  connections: number
  services: number
  sources: number
  warnings: string[]
  skipped: { item: string; reason: string }[]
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
  | { type: 'skipped'; sub: string; count: number; reason: 'slow_client' | 'resume_gap' | string }
  | { type: 'status'; sub: string; state: 'connecting' | 'live' | 'reconnecting' | 'error'; message?: string }
  | { type: 'error'; sub: string; code: 'forbidden' | 'not_found' | 'limit' | 'upstream_error' | string; message?: string }
  | { type: 'closed'; sub: string; reason: 'access_revoked' | 'source_deleted' | 'unsubscribed' | string }
  | { type: 'reconnect'; after_ms: number }
  | { type: 'pong' }
