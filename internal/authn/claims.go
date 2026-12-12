package authn

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/avalokhq/avalok/internal/model"
)

// Role attributes tried when a provider doesn't configure one: Entra ID app roles (SAML claim
// URI and OIDC "roles"), and the names Keycloak / Auth0 / Okta role mappers usually use.
var (
	defaultSAMLRoleAttrs = []string{"http://schemas.microsoft.com/ws/2008/06/identity/claims/role", "roles", "role", "Role"}
	defaultOIDCRoleAttrs = []string{"roles", "role"}
)

// entraGroupsLink is sent by Entra ID instead of the groups claim when a user is in more groups
// than fit in a SAML token (150).
const entraGroupsLink = "http://schemas.microsoft.com/claims/groups.link"

// Limits on what is kept from one sign-in, so a huge assertion can't bloat the users table.
const (
	maxDetailAttrs    = 100
	maxDetailValues   = 200
	maxDetailValueLen = 512
)

// oidcNoiseClaims are protocol claims that never help explain access, so they aren't stored.
var oidcNoiseClaims = map[string]bool{"nonce": true, "at_hash": true, "c_hash": true, "exp": true, "iat": true,
	"nbf": true, "auth_time": true, "aio": true, "rh": true, "uti": true, "sid": true}

// pickAttr returns the values of the configured attribute, or of the first default attribute
// that has values, and the name they came from ("" when none matched).
func pickAttr(attrs map[string][]string, configured string, defaults []string) ([]string, string) {
	if configured != "" {
		if v := attrs[configured]; len(v) > 0 {
			return v, configured
		}
		return []string{}, ""
	}
	for _, k := range defaults {
		if v := attrs[k]; len(v) > 0 {
			return v, k
		}
	}
	return []string{}, ""
}

// mergeUnique returns a followed by the values of b not already in a.
func mergeUnique(a, b []string) []string {
	out := make([]string, 0, len(a)+len(b))
	seen := map[string]bool{}
	for _, list := range [][]string{a, b} {
		for _, v := range list {
			if v != "" && !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	return out
}

// claimAttrs flattens OIDC claims to name → string values, like SAML attributes.
func claimAttrs(claims map[string]any) map[string][]string {
	out := map[string][]string{}
	for k, v := range claims {
		if oidcNoiseClaims[k] {
			continue
		}
		switch x := v.(type) {
		case string:
			out[k] = []string{x}
		case []any:
			vals := make([]string, 0, len(x))
			for _, e := range x {
				vals = append(vals, claimValue(e))
			}
			out[k] = vals
		case nil:
		default:
			out[k] = []string{claimValue(x)}
		}
	}
	return out
}

func claimValue(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case bool, float64, json.Number:
		return fmt.Sprint(x)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// attrSelection is how groups and roles were found in one sign-in.
type attrSelection struct {
	groups, roles                     []string
	groupsFrom, rolesFrom             string
	groupsConfigured, rolesConfigured string
	overage                           bool
}

// loginDetails records what the IdP sent and explains anything that will keep groups or roles
// from matching. The caller fills in time and provider.
func loginDetails(attrs map[string][]string, sel attrSelection) *model.LoginDetails {
	d := &model.LoginDetails{Attributes: trimAttrs(attrs), Groups: sel.groups, Roles: sel.roles,
		GroupsFrom: sel.groupsFrom, RolesFrom: sel.rolesFrom}
	if sel.overage {
		d.Warnings = append(d.Warnings, "The identity provider left the groups out because the user is in too many groups "+
			"(Entra ID: more than 150 in SAML, 200 in OIDC). Use app roles, or send only the groups assigned to the application.")
	}
	if sel.groupsConfigured != "" && sel.groupsFrom == "" {
		d.Warnings = append(d.Warnings, fmt.Sprintf("The configured groups attribute %q was not in the response.", sel.groupsConfigured))
	}
	if sel.rolesConfigured != "" && sel.rolesFrom == "" {
		d.Warnings = append(d.Warnings, fmt.Sprintf("The configured roles attribute %q was not in the response.", sel.rolesConfigured))
	}
	if len(sel.groups) == 0 && len(sel.roles) == 0 && !sel.overage {
		d.Warnings = append(d.Warnings, "No groups or roles were received, so only teams that list this user directly apply. "+
			"Add a groups claim or app roles to the application in your identity provider.")
	}
	return d
}

// trimAttrs caps the number and size of stored attributes.
func trimAttrs(attrs map[string][]string) map[string][]string {
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make(map[string][]string, min(len(keys), maxDetailAttrs))
	for _, k := range keys {
		if len(out) == maxDetailAttrs {
			break
		}
		vals := attrs[k]
		if len(vals) > maxDetailValues {
			vals = append(vals[:maxDetailValues:maxDetailValues], fmt.Sprintf("… %d more", len(attrs[k])-maxDetailValues))
		}
		kept := make([]string, len(vals))
		for i, v := range vals {
			if len(v) > maxDetailValueLen {
				v = v[:maxDetailValueLen] + "…"
			}
			kept[i] = v
		}
		out[k] = kept
	}
	return out
}

// accessSummary describes the groups and roles a user arrived with, for the no_access message.
func accessSummary(d *model.LoginDetails) string {
	all := mergeUnique(d.Groups, d.Roles)
	if len(all) == 0 {
		if len(d.Warnings) > 0 {
			return " " + d.Warnings[0]
		}
		return " Your identity provider sent no groups or roles."
	}
	shown := all
	if len(shown) > 5 {
		shown = shown[:5]
	}
	more := ""
	if len(all) > len(shown) {
		more = fmt.Sprintf(" and %d more", len(all)-len(shown))
	}
	return fmt.Sprintf(" Your identity provider sent %s, none of which is mapped to a team.", strings.Join(shown, ", ")+more)
}
