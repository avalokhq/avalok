// Package authz decides what a user may do.
//
// Every user has one account type (admin, auditor, member, guest). It decides platform-wide
// rights only. What someone can do on a product comes from access grants: a grant gives teams
// and users a level (owner or viewer) on the products it matches, by product labels, picked
// products, or all products. A user's access is the union of every grant that reaches them,
// directly or through a team, and per product the highest level wins.
//
// Access to sources follows products: a user can read every source of every product they can
// access. Admins and auditors cover every product without grants. There is no other implicit
// access: deny by default.
package authz

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/avalokhq/avalok/internal/model"
)

// Grant is source access derived from one rule of a product the user can access.
type Grant struct {
	Role     model.Role
	Selector model.Selector
	// ProductID is the product the grant comes from ("" for the auditor's grant on everything).
	ProductID string
}

// Subject is an authenticated user with resolved access.
type Subject struct {
	UserID string
	Email  string
	Role   model.GlobalRole
	Admin  bool
	// Grants are the source grants derived from Products.
	Grants []Grant
	// Teams are the ids of the user's teams.
	Teams []string
	// Products maps each product the user can access to their level on it. Admins and
	// auditors cover every product and leave it empty.
	Products map[string]model.AccessLevel
}

// Permission is something an account type allows outside of products.
type Permission string

const (
	PermUsersRead     Permission = "users.read"     // list users, their access and sessions
	PermUsersManage   Permission = "users.manage"   // create, invite, change, disable, delete users
	PermUsersLookup   Permission = "users.lookup"   // search people by name (pickers)
	PermTeamsRead     Permission = "teams.read"     // see teams
	PermTeamsManage   Permission = "teams.manage"   // change teams
	PermTeamsLookup   Permission = "teams.lookup"   // list team names (pickers)
	PermAccessRead    Permission = "access.read"    // see every access grant
	PermAccessManage  Permission = "access.manage"  // create any access grant
	PermSSORead       Permission = "sso.read"       // see sign-in providers (no secrets)
	PermSSOManage     Permission = "sso.manage"     // change sign-in providers
	PermAuditRead     Permission = "audit.read"     // read and export the audit log
	PermSettingsRead  Permission = "settings.read"  // see settings
	PermSettingsWrite Permission = "settings.write" // change settings
	PermDiagnostics   Permission = "diagnostics.read"
	PermProductsAdmin Permission = "products.admin" // create, change and delete products
	PermCatalogRead   Permission = "catalog.read"   // browse the Catalog (services and sources)
	PermCatalogManage Permission = "catalog.manage" // change services and sources
	PermFleetRead     Permission = "fleet.read"     // see connections and agents
	PermFleetManage   Permission = "fleet.manage"   // connections, agents, enrollment tokens
	PermSystem        Permission = "system"         // support bundle, export
)

// allPerms is every permission, in display order (admins have all of them).
var allPerms = []Permission{PermUsersRead, PermUsersManage, PermUsersLookup, PermTeamsRead, PermTeamsManage,
	PermTeamsLookup, PermAccessRead, PermAccessManage, PermSSORead, PermSSOManage, PermAuditRead,
	PermSettingsRead, PermSettingsWrite, PermDiagnostics, PermProductsAdmin, PermCatalogRead,
	PermCatalogManage, PermFleetRead, PermFleetManage, PermSystem}

// rolePerms are the permissions of each account type (admins: all).
var rolePerms = map[model.GlobalRole][]Permission{
	model.GlobalAuditor: {PermUsersRead, PermUsersLookup, PermTeamsRead, PermTeamsLookup, PermAccessRead,
		PermSSORead, PermAuditRead, PermSettingsRead, PermDiagnostics, PermCatalogRead, PermFleetRead},
	model.GlobalMember: {},
	model.GlobalGuest:  {},
}

// ownerPerms are added for anyone who owns at least one product: they pick people and teams
// when granting viewer access.
var ownerPerms = []Permission{PermUsersLookup, PermTeamsLookup}

// RoleHas reports whether an account type includes a permission. Admins have every permission.
func RoleHas(r model.GlobalRole, p Permission) bool {
	if r == model.GlobalAdmin {
		return true
	}
	for _, x := range rolePerms[r] {
		if x == p {
			return true
		}
	}
	return false
}

// RolePermissions lists the permissions of an account type (for the roles reference in the UI).
func RolePermissions(r model.GlobalRole) []Permission {
	if r == model.GlobalAdmin {
		return append([]Permission{}, allPerms...)
	}
	return append([]Permission{}, rolePerms[r]...)
}

// Permissions lists what the subject may do: their account type's permissions, plus the
// owner permissions when they own a product.
func (s *Subject) Permissions() []Permission {
	out := RolePermissions(s.Role)
	if s.Admin {
		return append([]Permission{}, allPerms...)
	}
	if s.OwnsAny() {
		for _, p := range ownerPerms {
			if !containsPerm(out, p) {
				out = append(out, p)
			}
		}
	}
	return out
}

func containsPerm(list []Permission, p Permission) bool {
	for _, x := range list {
		if x == p {
			return true
		}
	}
	return false
}

// Has reports whether the subject may do p.
func (s *Subject) Has(p Permission) bool {
	if s == nil {
		return false
	}
	if s.Admin || RoleHas(s.Role, p) {
		return true
	}
	return containsPerm(ownerPerms, p) && s.OwnsAny()
}

// Auditor reports whether the subject is an auditor.
func (s *Subject) Auditor() bool { return s != nil && !s.Admin && s.Role == model.GlobalAuditor }

// AllProducts reports whether the subject covers every product without grants.
func (s *Subject) AllProducts() bool { return s != nil && (s.Admin || s.Role == model.GlobalAuditor) }

// ProductLevel is the subject's level on a product: owner for admins, viewer for auditors,
// otherwise what their grants give ("" for no access).
func (s *Subject) ProductLevel(id string) model.AccessLevel {
	switch {
	case s == nil:
		return ""
	case s.Admin:
		return model.LevelOwner
	case s.Role == model.GlobalAuditor:
		return model.LevelViewer
	}
	return s.Products[id]
}

// CanAccessProduct reports whether the subject can see the product.
func (s *Subject) CanAccessProduct(id string) bool { return s.ProductLevel(id) != "" }

// OwnsProduct reports whether the subject may manage viewer access to the product.
func (s *Subject) OwnsProduct(id string) bool { return s.ProductLevel(id) == model.LevelOwner }

// OwnsAny reports whether the subject owns at least one product (admins own all).
func (s *Subject) OwnsAny() bool {
	if s == nil {
		return false
	}
	if s.Admin {
		return true
	}
	for _, l := range s.Products {
		if l == model.LevelOwner {
			return true
		}
	}
	return false
}

// OwnedProducts lists the ids of the products the subject owns through grants, sorted.
func (s *Subject) OwnedProducts() []string {
	out := []string{}
	if s == nil {
		return out
	}
	for id, l := range s.Products {
		if l == model.LevelOwner {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// HasAccess reports whether the subject can see anything at all.
func (s *Subject) HasAccess() bool { return s.AllProducts() || len(s.Products) > 0 }

// CanDownload reports whether the subject may download files (everyone but guests).
func (s *Subject) CanDownload() bool { return s != nil && s.Role != model.GlobalGuest }

// SourceRole is the role a user of this account type gets on the sources of the products they
// can access: guests read and search, everyone else may also download.
func SourceRole(r model.GlobalRole) model.Role {
	switch r {
	case model.GlobalAdmin:
		return model.RoleAdmin
	case model.GlobalAuditor, model.GlobalMember:
		return model.RoleFull
	case model.GlobalGuest:
		return model.RoleRead
	}
	return "" // unknown types get nothing (fail closed)
}

// ProductInfo is what grant resolution needs to know about a product.
type ProductInfo struct {
	ID     string
	Labels model.Labels
}

// GrantMatches reports whether a grant covers the product, ignoring BoundedBy and expiry.
func GrantMatches(g *model.AccessGrant, p ProductInfo) bool {
	switch g.Scope {
	case model.ScopeAll:
		return true
	case model.ScopeProducts:
		return contains(g.ProductIDs, p.ID)
	case model.ScopeSelector:
		// An empty selector would match every product; such a grant matches nothing.
		if g.Selector == nil || (len(g.Selector.MatchLabels) == 0 && len(g.Selector.MatchExpressions) == 0) {
			return false
		}
		return Match(*g.Selector, p.Labels)
	}
	return false // unknown scopes match nothing (fail closed)
}

// ResolveProducts computes the level a user of account type role gets on each product from the
// grants that reach them. owned returns the products a grant's BoundedBy user owns right now;
// a bounded grant only covers those, and only ever as viewer. Expired grants are ignored.
// Guests are capped at viewer. Per product the highest level wins.
func ResolveProducts(role model.GlobalRole, grants []model.AccessGrant, products []ProductInfo,
	owned func(userID string) map[string]bool, now time.Time) map[string]model.AccessLevel {
	out := map[string]model.AccessLevel{}
	for i := range grants {
		g := &grants[i]
		if g.Expired(now) || model.AccessLevelRank(g.Level) == 0 {
			continue
		}
		level := g.Level
		var bound map[string]bool
		if g.BoundedBy != "" {
			level = model.LevelViewer // owners can only hand out viewer access
			if owned != nil {
				bound = owned(g.BoundedBy)
			}
			if len(bound) == 0 {
				continue
			}
		}
		if role == model.GlobalGuest {
			level = model.LevelViewer
		}
		for _, p := range products {
			if bound != nil && !bound[p.ID] {
				continue
			}
			if !GrantMatches(g, p) {
				continue
			}
			if model.AccessLevelRank(level) > model.AccessLevelRank(out[p.ID]) {
				out[p.ID] = level
			}
		}
	}
	return out
}

// RoleFor returns the highest role the subject has on a source with these effective labels,
// model.RoleAdmin for admins, or "" for no access.
func (s *Subject) RoleFor(labels model.Labels) model.Role {
	if s == nil {
		return ""
	}
	if s.Admin {
		return model.RoleAdmin
	}
	var best model.Role
	for _, g := range s.Grants {
		if model.RoleRank(g.Role) > model.RoleRank(best) && Match(g.Selector, labels) {
			best = g.Role
		}
	}
	return best
}

// Can reports whether the subject has at least role need on the labels.
func (s *Subject) Can(labels model.Labels, need model.Role) bool {
	return model.RoleRank(s.RoleFor(labels)) >= model.RoleRank(need)
}

// SelectorsAtLeast returns the selectors of grants with at least role min; used to filter
// queries in SQL.
func (s *Subject) SelectorsAtLeast(min model.Role) []model.Selector {
	var out []model.Selector
	for _, g := range s.Grants {
		if model.RoleRank(g.Role) >= model.RoleRank(min) {
			out = append(out, g.Selector)
		}
	}
	return out
}

// MaxRole is the highest role across all grants.
func (s *Subject) MaxRole() model.Role {
	if s.Admin {
		return model.RoleAdmin
	}
	var best model.Role
	for _, g := range s.Grants {
		if model.RoleRank(g.Role) > model.RoleRank(best) {
			best = g.Role
		}
	}
	return best
}

// Match reports whether labels satisfy sel. An empty selector matches everything.
func Match(sel model.Selector, labels model.Labels) bool {
	for k, v := range sel.MatchLabels {
		if lv, ok := labels[k]; !ok || lv != v {
			return false
		}
	}
	for _, r := range sel.MatchExpressions {
		v, ok := labels[r.Key]
		switch r.Operator {
		case "In":
			if !ok || !contains(r.Values, v) {
				return false
			}
		case "NotIn":
			if ok && contains(r.Values, v) {
				return false
			}
		case "Exists":
			if !ok {
				return false
			}
		case "DoesNotExist":
			if ok {
				return false
			}
		case "Glob":
			if !ok {
				return false
			}
			matched := false
			for _, pat := range r.Values {
				if GlobMatch(pat, v) {
					matched = true
					break
				}
			}
			if !matched {
				return false
			}
		default:
			return false // unknown operators never match (fail closed)
		}
	}
	return true
}

// ValidateSelector checks operators and values.
func ValidateSelector(sel model.Selector) error {
	for k := range sel.MatchLabels {
		if strings.TrimSpace(k) == "" {
			return fmt.Errorf("label keys must not be empty")
		}
	}
	for _, r := range sel.MatchExpressions {
		if strings.TrimSpace(r.Key) == "" {
			return fmt.Errorf("expression keys must not be empty")
		}
		switch r.Operator {
		case "In", "NotIn", "Glob":
			if len(r.Values) == 0 {
				return fmt.Errorf("operator %s on %q needs at least one value", r.Operator, r.Key)
			}
		case "Exists", "DoesNotExist":
			if len(r.Values) > 0 {
				return fmt.Errorf("operator %s on %q takes no values", r.Operator, r.Key)
			}
		default:
			return fmt.Errorf("unknown operator %q (use In, NotIn, Exists, DoesNotExist or Glob)", r.Operator)
		}
	}
	return nil
}

// GlobMatch matches * (any run of characters) and ? (one character), case-sensitively.
func GlobMatch(pattern, s string) bool {
	return globRegexp(pattern).MatchString(s)
}

var globCache sync.Map // pattern -> *regexp.Regexp

func globRegexp(pattern string) *regexp.Regexp {
	if re, ok := globCache.Load(pattern); ok {
		return re.(*regexp.Regexp)
	}
	var b strings.Builder
	b.WriteString("^")
	for _, r := range pattern {
		switch r {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteString(".")
		default:
			b.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	b.WriteString("$")
	re := regexp.MustCompile(b.String())
	globCache.Store(pattern, re)
	return re
}

// GlobToLike converts a glob to a SQL LIKE pattern (escape character '\').
func GlobToLike(pattern string) string {
	var b strings.Builder
	for _, r := range pattern {
		switch r {
		case '*':
			b.WriteByte('%')
		case '?':
			b.WriteByte('_')
		case '%', '_', '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
