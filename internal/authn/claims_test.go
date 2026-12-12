package authn

import (
	"reflect"
	"strings"
	"testing"
)

const (
	entraGroups = "http://schemas.microsoft.com/ws/2008/06/identity/claims/groups"
	entraRole   = "http://schemas.microsoft.com/ws/2008/06/identity/claims/role"
)

func TestPickAttr(t *testing.T) {
	attrs := map[string][]string{entraGroups: {"g1"}, entraRole: {"Avalok.Admin"}, "groups": {}}
	v, from := pickAttr(attrs, "", defaultGroupAttrs)
	if !reflect.DeepEqual(v, []string{"g1"}) || from != entraGroups {
		t.Fatalf("default groups: %v from %q", v, from)
	}
	v, from = pickAttr(attrs, "", defaultSAMLRoleAttrs)
	if !reflect.DeepEqual(v, []string{"Avalok.Admin"}) || from != entraRole {
		t.Fatalf("default roles: %v from %q", v, from)
	}
	v, from = pickAttr(attrs, "memberOf", defaultGroupAttrs)
	if len(v) != 0 || from != "" {
		t.Fatalf("missing configured attribute must not fall back: %v from %q", v, from)
	}
}

func TestMergeUnique(t *testing.T) {
	got := mergeUnique([]string{"a", "b", ""}, []string{"b", "c", "a"})
	if !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("got %v", got)
	}
}

func TestLoginDetailsWarnings(t *testing.T) {
	d := loginDetails(map[string][]string{entraGroupsLink: {"https://graph"}}, attrSelection{overage: true})
	if len(d.Warnings) != 1 || !strings.Contains(d.Warnings[0], "too many groups") {
		t.Fatalf("overage: %v", d.Warnings)
	}
	d = loginDetails(map[string][]string{}, attrSelection{groupsConfigured: "groups"})
	if len(d.Warnings) != 2 {
		t.Fatalf("missing configured + nothing received: %v", d.Warnings)
	}
	d = loginDetails(map[string][]string{"roles": {"r"}}, attrSelection{roles: []string{"r"}, rolesFrom: "roles"})
	if len(d.Warnings) != 0 {
		t.Fatalf("roles only: %v", d.Warnings)
	}
}

func TestTrimAttrs(t *testing.T) {
	vals := make([]string, maxDetailValues+5)
	for i := range vals {
		vals[i] = "x"
	}
	vals[0] = strings.Repeat("y", maxDetailValueLen+10)
	got := trimAttrs(map[string][]string{"groups": vals})["groups"]
	if len(got) != maxDetailValues+1 || got[maxDetailValues] != "… 5 more" {
		t.Fatalf("values not capped: %d %q", len(got), got[len(got)-1])
	}
	if len(got[0]) != maxDetailValueLen+len("…") {
		t.Fatalf("value not truncated: %d", len(got[0]))
	}
	if vals[maxDetailValues] != "x" {
		t.Fatal("input was modified")
	}
}

func TestClaimAttrsAndOverage(t *testing.T) {
	claims := map[string]any{"roles": []any{"Avalok.Viewer"}, "nonce": "n", "email_verified": true,
		"_claim_names": map[string]any{"groups": "src1"}}
	attrs := claimAttrs(claims)
	if _, ok := attrs["nonce"]; ok {
		t.Fatal("nonce must be dropped")
	}
	if !reflect.DeepEqual(attrs["roles"], []string{"Avalok.Viewer"}) || !reflect.DeepEqual(attrs["email_verified"], []string{"true"}) {
		t.Fatalf("attrs: %v", attrs)
	}
	if !oidcGroupsOverage(claims) || oidcGroupsOverage(map[string]any{"groups": []any{"a"}}) {
		t.Fatal("overage detection")
	}
}

func TestAccessSummary(t *testing.T) {
	d := loginDetails(map[string][]string{}, attrSelection{groups: []string{"a", "b", "c", "d"}, roles: []string{"e", "f", "a"}})
	got := accessSummary(d)
	if !strings.Contains(got, "a, b, c, d, e and 1 more") {
		t.Fatalf("got %q", got)
	}
	if got := accessSummary(loginDetails(map[string][]string{}, attrSelection{})); !strings.Contains(got, "No groups or roles") {
		t.Fatalf("got %q", got)
	}
}
