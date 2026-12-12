package store

import (
	"strings"

	"github.com/avalokhq/avalok/internal/authz"
	"github.com/avalokhq/avalok/internal/model"
)

// Visibility restricts queries to sources a user can see. All=true disables filtering
// (admins); otherwise a row is visible when ANY selector matches. No selectors = nothing.
type Visibility struct {
	All       bool
	Selectors []model.Selector
}

// VisibleTo builds the visibility for a subject at a minimum role.
func VisibleTo(s *authz.Subject, min model.Role) Visibility {
	if s == nil {
		return Visibility{}
	}
	if s.Admin {
		return Visibility{All: true}
	}
	return Visibility{Selectors: s.SelectorsAtLeast(min)}
}

// predicate renders the visibility as SQL over the jsonb column col.
func (v Visibility) predicate(b *sqlBuilder, col string) string {
	if v.All {
		return "TRUE"
	}
	if len(v.Selectors) == 0 {
		return "FALSE"
	}
	ors := make([]string, 0, len(v.Selectors))
	for _, sel := range v.Selectors {
		ors = append(ors, selectorSQL(b, col, sel))
	}
	return "(" + strings.Join(ors, " OR ") + ")"
}

// selectorSQL mirrors authz.Match in SQL. Keep the two in sync.
func selectorSQL(b *sqlBuilder, col string, sel model.Selector) string {
	var ands []string
	if len(sel.MatchLabels) > 0 {
		ands = append(ands, col+" @> "+b.arg(string(toJSON(sel.MatchLabels)))+"::jsonb")
	}
	for _, r := range sel.MatchExpressions {
		key := b.arg(r.Key)
		switch r.Operator {
		case "In":
			ands = append(ands, "("+col+" ->> "+key+") = ANY("+b.arg(r.Values)+"::text[])")
		case "NotIn":
			ands = append(ands, "NOT coalesce(("+col+" ->> "+key+") = ANY("+b.arg(r.Values)+"::text[]), false)")
		case "Exists":
			ands = append(ands, col+" ? "+key)
		case "DoesNotExist":
			ands = append(ands, "NOT ("+col+" ? "+key+")")
		case "Glob":
			likes := make([]string, 0, len(r.Values))
			for _, p := range r.Values {
				likes = append(likes, "("+col+" ->> "+key+") LIKE "+b.arg(authz.GlobToLike(p)))
			}
			ands = append(ands, "("+strings.Join(likes, " OR ")+")")
		default:
			ands = append(ands, "FALSE")
		}
	}
	if len(ands) == 0 {
		return "TRUE"
	}
	return "(" + strings.Join(ands, " AND ") + ")"
}

// labelFilter adds "k=v" (exact) or "k" (exists) filters from query strings.
func labelFilter(b *sqlBuilder, col string, filters []string) {
	for _, f := range filters {
		if k, v, ok := strings.Cut(f, "="); ok {
			b.add(col + " @> " + b.arg(string(toJSON(map[string]string{k: v}))) + "::jsonb")
		} else if f != "" {
			b.add(col + " ? " + b.arg(f))
		}
	}
}

// searchFilter adds a case-insensitive substring match (trigram-indexed).
func searchFilter(b *sqlBuilder, expr, q string) {
	q = strings.TrimSpace(strings.ToLower(q))
	if q == "" {
		return
	}
	b.add(expr + " LIKE " + b.arg("%"+escapeLike(q)+"%"))
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}
