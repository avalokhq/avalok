// Package authz decides what a user may do.
//
// Every user has one built-in global role (admin, auditor, product_owner, observer). The
// global role decides the permissions outside of sources (the Admin area, products) and caps
// what policies can grant on sources.
//
// Access to sources comes from grants: a team matches a user by IdP group or direct
// membership, and each team policy grants a role on every source whose effective labels match
// the policy's label selector (or on a product's sources). Products also grant directly: their
// viewer_users get viewer, and Product Owners get operator on the products they own. Auditors
// get operator on everything. There is no other implicit access: deny by default. Admins can
// do everything.
package authz

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/avalokhq/avalok/internal/model"
)

// Grant is one policy as applied to a user.
type Grant struct {
	TeamID   string
	TeamName string
	Role     model.Role
	Selector model.Selector
	// ProductID is set when the grant comes from a product policy (one grant per product rule).
	ProductID string
}

// Subject is an authenticated user with resolved grants.
type Subject struct {
	UserID string
	Email  string
	Role   model.GlobalRole
	Admin  bool
	Grants []Grant
	// Teams are the ids of the user's teams (product ownership).
	Teams []string
}

// Permission is something a global role allows outside of sources.
type Permission string

const (
	PermUsersRead     Permission = "users.read"     // list users, their access and sessions
	PermUsersManage   Permission = "users.manage"   // create, invite, change, disable, delete users
	PermUsersLookup   Permission = "users.lookup"   // search people by name (pickers)
	PermTeamsRead     Permission = "teams.read"     // see teams and policies
	PermTeamsManage   Permission = "teams.manage"   // change teams and policies
	PermSSORead       Permission = "sso.read"       // see sign-in providers (no secrets)
	PermSSOManage     Permission = "sso.manage"     // change sign-in providers
	PermAuditRead     Permission = "audit.read"     // read and export the audit log
	PermSettingsRead  Permission = "settings.read"  // see settings
	PermSettingsWrite Permission = "settings.write" // change settings
	PermDiagnostics   Permission = "diagnostics.read"
	PermProductsAdmin Permission = "products.admin" // create and delete products, choose owners
	PermProductsOwn   Permission = "products.own"   // edit owned products, assign their viewers
	PermFleetManage   Permission = "fleet.manage"   // connections, agents, enrollment tokens
	PermSystem        Permission = "system"         // support bundle, export
)

var rolePerms = map[model.GlobalRole][]Permission{
	model.GlobalAuditor: {PermUsersRead, PermUsersLookup, PermTeamsRead, PermSSORead, PermAuditRead,
		PermSettingsRead, PermDiagnostics},
	model.GlobalProductOwner: {PermUsersLookup, PermProductsOwn},
	model.GlobalObserver:     {},
}

// RoleHas reports whether a global role includes a permission. Admins have every permission.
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

// RolePermissions lists the permissions of a role (for the roles reference in the UI).
func RolePermissions(r model.GlobalRole) []Permission {
	if r == model.GlobalAdmin {
		return []Permission{PermUsersRead, PermUsersManage, PermUsersLookup, PermTeamsRead, PermTeamsManage,
			PermSSORead, PermSSOManage, PermAuditRead, PermSettingsRead, PermSettingsWrite, PermDiagnostics,
			PermProductsAdmin, PermProductsOwn, PermFleetManage, PermSystem}
	}
	return append([]Permission{}, rolePerms[r]...)
}

// Has reports whether the subject's global role includes p.
func (s *Subject) Has(p Permission) bool {
	if s == nil {
		return false
	}
	if s.Admin {
		return true
	}
	return RoleHas(s.Role, p)
}

// RoleCap is the highest source role a global role can hold, whatever policies grant.
func RoleCap(r model.GlobalRole) model.Role {
	switch r {
	case model.GlobalAdmin:
		return model.RoleAdmin
	case model.GlobalAuditor:
		return model.RoleOperator
	case model.GlobalProductOwner:
		return model.RoleEditor
	case model.GlobalObserver:
		return model.RoleViewer
	}
	return "" // unknown roles get nothing (fail closed)
}

// CapGrants lowers every grant to at most max and drops grants when max is "".
func CapGrants(gs []Grant, max model.Role) []Grant {
	out := make([]Grant, 0, len(gs))
	for _, g := range gs {
		if max == "" {
			continue
		}
		if model.RoleRank(g.Role) > model.RoleRank(max) {
			g.Role = max
		}
		out = append(out, g)
	}
	return out
}

// OwnsProduct reports whether the subject may edit the product: admins, and Product Owners
// assigned to it directly or through an owner team.
func (s *Subject) OwnsProduct(p *model.Product) bool {
	if s == nil {
		return false
	}
	if s.Admin {
		return true
	}
	if s.Role != model.GlobalProductOwner {
		return false
	}
	return contains(p.OwnerUsers, s.UserID) || s.InTeam(p.OwnerTeams)
}

// InTeam reports whether the subject belongs to any of the teams.
func (s *Subject) InTeam(teams []string) bool {
	if s == nil {
		return false
	}
	for _, t := range s.Teams {
		for _, x := range teams {
			if t == x {
				return true
			}
		}
	}
	return false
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
// queries in SQL. Admins should be handled by the caller (no filter).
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

// ValidRole reports whether r can be granted by a policy.
func ValidRole(r model.Role) bool {
	return r == model.RoleViewer || r == model.RoleOperator || r == model.RoleEditor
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

// TeamsSummary lists distinct teams with the subject's best role in each.
func (s *Subject) TeamsSummary() []TeamRole {
	best := map[string]TeamRole{}
	for _, g := range s.Grants {
		if g.TeamID == "" {
			continue // granted by a product assignment or the global role, not a team
		}
		cur, ok := best[g.TeamID]
		if !ok || model.RoleRank(g.Role) > model.RoleRank(cur.Role) {
			best[g.TeamID] = TeamRole{ID: g.TeamID, Name: g.TeamName, Role: g.Role}
		}
	}
	out := make([]TeamRole, 0, len(best))
	for _, t := range best {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// TeamRole is used by /api/v1/me.
type TeamRole struct {
	ID   string     `json:"id"`
	Name string     `json:"name"`
	Role model.Role `json:"role"`
}
