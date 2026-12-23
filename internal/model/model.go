// Package model holds the domain types shared by every Avalok component.
//
// Types here are plain data: no I/O, no behaviour beyond small helpers. JSON tags define the
// public API shape (snake_case) and are also used for JSONB columns, so renaming a tag is a
// breaking change for both the API and stored data.
package model

import (
	"strings"
	"time"
)

// Labels are free-form key/value tags used for grouping, filtering and access policies.
type Labels map[string]string

// Merge returns a new label set with other's keys overriding l's.
func (l Labels) Merge(other Labels) Labels {
	out := make(Labels, len(l)+len(other))
	for k, v := range l {
		out[k] = v
	}
	for k, v := range other {
		out[k] = v
	}
	return out
}

// ReservedLabelPrefix marks label keys only Avalok sets. Labels from users, agents and
// workload annotations must not use it.
const ReservedLabelPrefix = "avalok.io/"

// WithoutReserved returns l without keys under ReservedLabelPrefix. Use it on labels from
// any source that is not Avalok itself (agents, enrolment, workload annotations).
func (l Labels) WithoutReserved() Labels {
	out := make(Labels, len(l))
	for k, v := range l {
		if !strings.HasPrefix(k, ReservedLabelPrefix) {
			out[k] = v
		}
	}
	return out
}

// Reserved label keys Avalok sets automatically on every source.
const (
	LabelConnection = "avalok.io/connection"
	LabelKind       = "avalok.io/kind"
	LabelService    = "avalok.io/service"
	LabelAgent      = "avalok.io/agent"
	LabelNamespace  = "avalok.io/namespace"
	LabelCluster    = "avalok.io/cluster"

	// Stable IDs, so product rules and policies keep matching across renames and duplicate
	// names. Hidden from label pickers.
	LabelSourceID     = "avalok.io/source-id"
	LabelConnectionID = "avalok.io/connection-id"
	LabelAgentID      = "avalok.io/agent-id"
	LabelServiceID    = "avalok.io/service-id"
)

// Origin records how a catalog entry was created. Discovered and CRD entries are owned by the
// worker and are overwritten on the next reconcile; manual entries are only changed by users.
type Origin string

const (
	OriginManual     Origin = "manual"
	OriginDiscovered Origin = "discovered"
	OriginCRD        Origin = "crd"
)

// Health is the last known state of a source, connection or agent.
type Health string

const (
	HealthUnknown  Health = "unknown"
	HealthOK       Health = "ok"
	HealthDegraded Health = "degraded"
	HealthDown     Health = "down"
)

// Status is a health value plus a human readable explanation.
type Status struct {
	Health    Health     `json:"health"`
	Message   string     `json:"message,omitempty"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
	// MissingSince: when checks first found that what the source reads no longer exists. The
	// background worker removes the source once this is older than worker.missing_grace.
	MissingSince *time.Time `json:"missing_since,omitempty"`
	// Gone: this check confirmed it no longer exists (not an outage or a permission error).
	// Set by connectors, never stored.
	Gone bool `json:"-"`
}

// ConnectionKind identifies the connector that talks to a connection.
type ConnectionKind string

const (
	ConnKubernetes ConnectionKind = "kubernetes"
	ConnS3         ConnectionKind = "s3"
	ConnAzureBlob  ConnectionKind = "azureblob"
	ConnAzureFile  ConnectionKind = "azurefile"
	ConnGCS        ConnectionKind = "gcs"
	ConnSSH        ConnectionKind = "ssh"
	ConnWinRM      ConnectionKind = "winrm"
	// ConnAgent is implicit: every enrolled agent acts as its own connection.
	ConnAgent ConnectionKind = "agent"
)

// AllConnectionKinds lists the kinds users can create (agent connections come from enrollment).
var AllConnectionKinds = []ConnectionKind{ConnKubernetes, ConnS3, ConnAzureBlob, ConnAzureFile, ConnGCS, ConnSSH, ConnWinRM}

// Connection is a cluster, cloud storage account or host group Avalok can reach.
//
// Config holds non-secret settings (endpoint, region, bucket, namespace defaults). Secret holds
// credentials; it is encrypted at rest, write-only over the API and never serialized back out.
type Connection struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Kind        ConnectionKind    `json:"kind"`
	Description string            `json:"description,omitempty"`
	Config      map[string]any    `json:"config"`
	Secret      map[string]string `json:"-"`
	// SecretKeys lists which secret fields are set, so the UI can show "configured" without values.
	SecretKeys []string  `json:"secret_keys,omitempty"`
	Labels     Labels    `json:"labels"`
	Status     Status    `json:"status"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// Service is a logical application (an API, a worker, a website) grouping sources across
// environments and platforms.
type Service struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	DisplayName string    `json:"display_name,omitempty"`
	Description string    `json:"description,omitempty"`
	Labels      Labels    `json:"labels"`
	Origin      Origin    `json:"origin"`
	SourceCount int       `json:"source_count"`
	Status      Status    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// ServiceGroup is one value of a label in the catalog's grouped view (e.g. product=payments),
// with how many services have a visible source carrying it. Value "" is the "no value" group.
type ServiceGroup struct {
	Value    string         `json:"value"`
	Count    int            `json:"count"`
	Children []ServiceGroup `json:"children,omitempty"`
}

// GroupFilter narrows a service list to one group of the grouped view.
type GroupFilter struct {
	Key, Value string
}

// SourceKind says what a source reads and therefore which config keys apply.
type SourceKind string

const (
	// Kubernetes: config {namespace, workload_kind (deployment|statefulset|daemonset|job|cronjob|pod),
	// workload_name | selector, container, all_containers}
	SourceK8sWorkload SourceKind = "k8s-workload"
	// Object storage: config {bucket|container|share, prefix, path?}. Tails the newest object
	// under prefix (or path when set) and supports browsing/reading.
	SourceObjectPrefix SourceKind = "object-prefix"
	// Agent or SSH/WinRM host file(s): config {path (file, dir or glob)}.
	SourceFile SourceKind = "file"
	// Agent or SSH host: config {unit?, identifier?, priority?}
	SourceJournald SourceKind = "journald"
	// Agent or SSH host: config {container (name or id)}
	SourceDocker     SourceKind = "docker"
	SourceContainerd SourceKind = "containerd"
	// Agent or WinRM host: config {site} (resolves the site's W3C log directory)
	SourceIIS SourceKind = "iis"
	// Agent or WinRM host: config {channel (Application|System|...), provider?, level?}
	SourceEventLog SourceKind = "eventlog"
)

// AllSourceKinds is used for validation.
var AllSourceKinds = []SourceKind{SourceK8sWorkload, SourceObjectPrefix, SourceFile, SourceJournald, SourceDocker, SourceContainerd, SourceIIS, SourceEventLog}

// Source is one tailable or browsable thing. It belongs to exactly one connection or agent and
// optionally to a service.
type Source struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Kind         SourceKind     `json:"kind"`
	ServiceID    string         `json:"service_id,omitempty"`
	ConnectionID string         `json:"connection_id,omitempty"`
	AgentID      string         `json:"agent_id,omitempty"`
	Config       map[string]any `json:"config"`
	Labels       Labels         `json:"labels"`
	// EffectiveLabels = connection labels + service labels + source labels + reserved labels.
	// Computed by the store on write; access policies match against these.
	EffectiveLabels Labels `json:"effective_labels"`
	// Access is the calling user's role on this source, filled in by the API for UI affordances.
	Access Role `json:"access,omitempty"`
	// ProductCount (Catalog viewers only): how many products include this source.
	ProductCount int    `json:"product_count,omitempty"`
	Origin       Origin `json:"origin"`
	// DiscoveryKey is a stable identity for discovered sources (e.g. cluster/ns/kind/name) so
	// re-discovery updates the existing row instead of creating duplicates.
	DiscoveryKey string    `json:"discovery_key,omitempty"`
	Status       Status    `json:"status"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// Browsable reports whether a source supports the file browser (list/read/search/download).
func (s *Source) Browsable() bool {
	switch s.Kind {
	case SourceObjectPrefix, SourceFile, SourceIIS:
		return true
	}
	return false
}

// Agent is an enrolled avalok-agent (VM mode or cluster mode).
type Agent struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Mode     string            `json:"mode"` // vm | cluster
	Hostname string            `json:"hostname"`
	OS       string            `json:"os"`
	Arch     string            `json:"arch"`
	Version  string            `json:"version"`
	Labels   Labels            `json:"labels"`
	Facts    map[string]string `json:"facts,omitempty"`
	// Allowed lists what the agent's local config permits (paths, units, channels), as reported
	// by the agent. Informational; the agent enforces it itself.
	Allowed    []string   `json:"allowed,omitempty"`
	HubID      string     `json:"hub_id,omitempty"`
	Connected  bool       `json:"connected"`
	LastSeenAt *time.Time `json:"last_seen_at,omitempty"`
	EnrolledAt time.Time  `json:"enrolled_at"`
	Revoked    bool       `json:"revoked"`
	Status     Status     `json:"status"`
}

// EnrollmentToken lets agents enroll. Only its hash is stored; the plaintext is shown once.
type EnrollmentToken struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Prefix    string     `json:"prefix"`
	Labels    Labels     `json:"labels"`
	MaxUses   int        `json:"max_uses"` // 0 = unlimited
	Uses      int        `json:"uses"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	CreatedBy string     `json:"created_by"`
	CreatedAt time.Time  `json:"created_at"`
	Hash      string     `json:"-"`
}

// IdentityProviderKind is how a user signed in.
type IdentityProviderKind string

const (
	IdPOIDC  IdentityProviderKind = "oidc"
	IdPSAML  IdentityProviderKind = "saml"
	IdPLocal IdentityProviderKind = "local"
)

// User is created by an administrator (local users), just-in-time on first SSO login, or by
// the bootstrap for the built-in admin.
type User struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
	// Provider/ProviderKind is how the account was created ("local" for local users). Every
	// way the user can sign in is listed in Identities.
	Provider     string               `json:"provider"`
	ProviderKind IdentityProviderKind `json:"provider_kind"`
	Subject      string               `json:"-"`
	Groups       []string             `json:"groups"`
	Role         GlobalRole           `json:"role"`
	// RoleFromIdP: the role came from role_groups / admin_emails and follows the IdP.
	RoleFromIdP bool `json:"role_from_idp"`
	// IsAdmin is Role == admin (kept for API clients).
	IsAdmin  bool `json:"is_admin"`
	Disabled bool `json:"disabled"`
	// ExpiresAt disables the account once it passes (required for guests).
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
	CreatedBy   string     `json:"created_by,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	LastLoginAt *time.Time `json:"last_login_at,omitempty"`

	// Local sign-in state (computed).
	Username    string     `json:"username,omitempty"`
	HasPassword bool       `json:"has_password"`
	Pending     bool       `json:"pending"` // invited, has not set a password yet
	LockedUntil *time.Time `json:"locked_until,omitempty"`
	MFAEnabled  bool       `json:"mfa_enabled"`
	// MustChangePassword: signed in with a generated password; until it is changed the
	// session may only reach the profile (enforced by the API).
	MustChangePassword bool `json:"-"`

	// SSOProviders lists the providers the user can sign in with (ids).
	SSOProviders []string `json:"sso_providers"`

	// NoAccess (computed for lists): a member or guest that no access grant gives any product.
	NoAccess bool `json:"no_access,omitempty"`

	// Identities and IdentityClaims are filled in on single-user reads.
	Identities     []UserIdentity  `json:"identities,omitempty"`
	IdentityClaims []IdentityClaim `json:"identity_claims,omitempty"`
}

// Expired reports whether the account's expiry date has passed at now.
func (u *User) Expired(now time.Time) bool {
	return u.ExpiresAt != nil && !u.ExpiresAt.After(now)
}

// IdentityClaim is an admin's note that a user is Email at Provider: their next SSO sign-in with
// that email is linked to them.
type IdentityClaim struct {
	Provider  string    `json:"provider"`
	Email     string    `json:"email"`
	CreatedBy string    `json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// UserRef is the public face of a user (pickers, product people).
type UserRef struct {
	ID       string     `json:"id"`
	Email    string     `json:"email"`
	Name     string     `json:"name"`
	Role     GlobalRole `json:"role"`
	Disabled bool       `json:"disabled,omitempty"`
}

// UserIdentity is one SSO sign-in linked to a user.
type UserIdentity struct {
	Provider     string               `json:"provider"`
	ProviderKind IdentityProviderKind `json:"provider_kind"`
	Email        string               `json:"email"`
	LinkedAt     time.Time            `json:"linked_at"`
	LastLoginAt  *time.Time           `json:"last_login_at,omitempty"`
}

// GlobalRole is a user's account type. It decides platform-wide rights only; what someone can
// do on a product comes from access grants (an AccessLevel per product).
type GlobalRole string

const (
	// GlobalAdmin can do everything, on every product.
	GlobalAdmin GlobalRole = "admin"
	// GlobalAuditor reads everything (Fleet, Catalog, Admin area, every product's logs) but
	// changes nothing.
	GlobalAuditor GlobalRole = "auditor"
	// GlobalMember gets only what access grants give them. A member with no grants has no
	// access yet.
	GlobalMember GlobalRole = "member"
	// GlobalGuest is a third party: only what access grants give them, capped at viewer and
	// without downloads. Guest accounts must have an expiry date.
	GlobalGuest GlobalRole = "guest"
)

// GlobalRoles lists the account types, most privileged first.
var GlobalRoles = []GlobalRole{GlobalAdmin, GlobalAuditor, GlobalMember, GlobalGuest}

// GlobalRoleRank orders account types by privilege (0 for unknown types).
func GlobalRoleRank(r GlobalRole) int {
	switch r {
	case GlobalGuest:
		return 1
	case GlobalMember:
		return 2
	case GlobalAuditor:
		return 3
	case GlobalAdmin:
		return 4
	}
	return 0
}

// ValidGlobalRole reports whether r is a built-in role.
func ValidGlobalRole(r GlobalRole) bool {
	for _, x := range GlobalRoles {
		if x == r {
			return true
		}
	}
	return false
}

// SecuritySettings are the UI-editable sign-in policies (stored in the settings table).
type SecuritySettings struct {
	// AdminRegistration "blocked" (default): no new account can start out as Admin; only an
	// existing admin can promote an active user. "allowed": invites and IdP groups may grant it.
	AdminRegistration string `json:"admin_registration"`
	// RequireMFARoles: local users with these roles must set up an authenticator app.
	RequireMFARoles []GlobalRole `json:"require_mfa_roles"`
	// LinkByEmail links an SSO sign-in to an existing user with the same email (default on).
	LinkByEmail *bool `json:"link_by_email,omitempty"`
}

// AdminRegistrationBlocked reports whether new accounts may not start out as admin.
func (s SecuritySettings) AdminRegistrationBlocked() bool { return s.AdminRegistration != "allowed" }

// LinkByEmailEnabled reports whether SSO logins are linked to users by email.
func (s SecuritySettings) LinkByEmailEnabled() bool { return s.LinkByEmail == nil || *s.LinkByEmail }

// MFARequired reports whether role must use a second factor.
func (s SecuritySettings) MFARequired(role GlobalRole) bool {
	for _, r := range s.RequireMFARoles {
		if r == role {
			return true
		}
	}
	return false
}

// DefaultSecuritySettings are used until an admin saves the security settings. Two-factor is
// opt-in: nobody is forced to set it up until an admin picks roles in Admin → Settings.
func DefaultSecuritySettings() SecuritySettings {
	return SecuritySettings{AdminRegistration: "blocked", RequireMFARoles: []GlobalRole{}}
}

// Session is a server-side login session referenced by an opaque cookie.
type Session struct {
	ID         string    `json:"id"`
	UserID     string    `json:"user_id"`
	CreatedAt  time.Time `json:"created_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	IP         string    `json:"ip"`
	UserAgent  string    `json:"user_agent"`
}

// APIToken authenticates automation. Only the hash is stored.
type APIToken struct {
	ID         string     `json:"id"`
	UserID     string     `json:"user_id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	Hash       string     `json:"-"`
}

// Role is what someone may do on a source. It is derived from the products they can access,
// never granted directly. Higher roles include lower ones.
type Role string

const (
	RoleRead Role = "read" // live tail, read, list and search files (guests)
	RoleFull Role = "full" // + download files
	// RoleAdmin marks global admins in API views.
	RoleAdmin Role = "admin"
)

// RoleRank orders roles for "at least" checks.
func RoleRank(r Role) int {
	switch r {
	case RoleRead:
		return 1
	case RoleFull:
		return 2
	case RoleAdmin:
		return 3
	}
	return 0
}

// Team is a group of people: members of its IdP groups and members added directly. Teams
// get access through access grants.
type Team struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	IdPGroups   []string  `json:"idp_groups"`
	Members     []string  `json:"members,omitempty"` // user ids added directly
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Selector is a Kubernetes-style label selector. An empty selector matches everything.
type Selector struct {
	MatchLabels      map[string]string `json:"match_labels,omitempty"`
	MatchExpressions []Requirement     `json:"match_expressions,omitempty"`
}

// Requirement operators: In, NotIn, Exists, DoesNotExist, Glob.
type Requirement struct {
	Key      string   `json:"key"`
	Operator string   `json:"operator"`
	Values   []string `json:"values,omitempty"`
}

// AuthProvider is an SSO configuration. Created from Helm values/env at startup or in the UI.
type AuthProvider struct {
	ID          string               `json:"id"` // slug used in URLs: /auth/login/{id}
	Kind        IdentityProviderKind `json:"kind"`
	DisplayName string               `json:"display_name"`
	Enabled     bool                 `json:"enabled"`
	// Managed providers come from config (Helm/env) and are read-only in the UI.
	Managed    bool              `json:"managed"`
	Config     map[string]any    `json:"config"`
	Secret     map[string]string `json:"-"`
	SecretKeys []string          `json:"secret_keys,omitempty"`
	CreatedAt  time.Time         `json:"created_at"`
	UpdatedAt  time.Time         `json:"updated_at"`
}

// AuditEvent is an append-only record of a security-relevant action.
type AuditEvent struct {
	ID         int64          `json:"id"`
	At         time.Time      `json:"at"`
	ActorID    string         `json:"actor_id,omitempty"`
	ActorEmail string         `json:"actor_email,omitempty"`
	Action     string         `json:"action"`
	TargetType string         `json:"target_type,omitempty"`
	TargetID   string         `json:"target_id,omitempty"`
	TargetName string         `json:"target_name,omitempty"`
	IP         string         `json:"ip,omitempty"`
	Outcome    string         `json:"outcome"` // success | denied | error
	Details    map[string]any `json:"details,omitempty"`
}

// Audit actions.
const (
	AuditLogin          = "auth.login"
	AuditLoginFailed    = "auth.login_failed"
	AuditLogout         = "auth.logout"
	AuditBreakGlass     = "auth.break_glass"
	AuditStreamOpen     = "stream.open"
	AuditStreamClose    = "stream.close"
	AuditFileRead       = "file.read"
	AuditFileDownload   = "file.download"
	AuditFileSearch     = "file.search"
	AuditCreate         = "config.create"
	AuditUpdate         = "config.update"
	AuditDelete         = "config.delete"
	AuditAgentEnroll    = "agent.enroll"
	AuditAgentRevoke    = "agent.revoke"
	AuditTokenCreate    = "token.create"
	AuditTokenRevoke    = "token.revoke"
	AuditSessionRevoke  = "session.revoke"
	AuditSupportBundle  = "system.support_bundle"
	AuditUserInvite     = "user.invite"
	AuditUserActivate   = "user.activate"
	AuditPasswordReset  = "user.password_reset"
	AuditIdentityLink   = "user.identity_link"
	AuditPasswordAdd    = "user.password_add"
	AuditPasswordRemove = "user.password_remove"
	AuditIdentityClaim  = "user.identity_claim"
	AuditMFAEnable      = "auth.mfa_enable"
	AuditMFADisable     = "auth.mfa_disable"
	AuditMFAFailed      = "auth.mfa_failed"
	AuditUserExpire     = "user.expire"
	AuditGrantExpire    = "access.grant_expire"
)

// Page is a cursor-paginated list response.
type Page[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"next_cursor,omitempty"`
	Total      int    `json:"total"`
}
