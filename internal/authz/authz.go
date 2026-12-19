// Package authz decides what a user may do on a source.
//
// Users get access only through teams: a team matches a user by IdP group or direct
// membership, and each team policy grants a role on every source whose effective labels match
// the policy's label selector. There is no implicit access: deny by default. Global admins
// (from admin_groups/admin_emails or set in the UI) can do everything.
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
	Admin  bool
	Grants []Grant
	// Teams are the ids of the user's teams (product ownership).
	Teams []string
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
