package authz

import (
	"testing"

	"github.com/avalokhq/avalok/internal/model"
)

func TestRolePermissions(t *testing.T) {
	cases := []struct {
		role model.GlobalRole
		perm Permission
		want bool
	}{
		{model.GlobalAdmin, PermUsersManage, true},
		{model.GlobalAdmin, PermSystem, true},
		{model.GlobalAdmin, PermAccessManage, true},
		{model.GlobalAuditor, PermAuditRead, true},
		{model.GlobalAuditor, PermUsersRead, true},
		{model.GlobalAuditor, PermAccessRead, true},
		{model.GlobalAuditor, PermFleetRead, true},
		{model.GlobalAuditor, PermCatalogRead, true},
		{model.GlobalAuditor, PermAccessManage, false},
		{model.GlobalAuditor, PermFleetManage, false},
		{model.GlobalAuditor, PermCatalogManage, false},
		{model.GlobalAuditor, PermUsersManage, false},
		{model.GlobalAuditor, PermTeamsManage, false},
		{model.GlobalAuditor, PermSettingsWrite, false},
		{model.GlobalAuditor, PermSSOManage, false},
		{model.GlobalMember, PermUsersLookup, false},
		{model.GlobalMember, PermFleetRead, false},
		{model.GlobalMember, PermCatalogRead, false},
		{model.GlobalGuest, PermUsersLookup, false},
		{model.GlobalGuest, PermAuditRead, false},
		{"bogus", PermUsersRead, false},
	}
	for _, c := range cases {
		if got := RoleHas(c.role, c.perm); got != c.want {
			t.Errorf("RoleHas(%s, %s) = %v, want %v", c.role, c.perm, got, c.want)
		}
	}
	// RolePermissions agrees with RoleHas.
	for _, r := range model.GlobalRoles {
		for _, p := range RolePermissions(r) {
			if !RoleHas(r, p) {
				t.Errorf("RolePermissions(%s) lists %s but RoleHas says no", r, p)
			}
		}
	}
}

// Owning a product adds the pickers owners need to grant viewer access, and nothing else.
func TestOwnerPermissions(t *testing.T) {
	owner := &Subject{Role: model.GlobalMember, Products: map[string]model.AccessLevel{"p": model.LevelOwner}}
	viewer := &Subject{Role: model.GlobalMember, Products: map[string]model.AccessLevel{"p": model.LevelViewer}}
	for _, p := range []Permission{PermUsersLookup, PermTeamsLookup} {
		if !owner.Has(p) {
			t.Errorf("owners need %s", p)
		}
		if viewer.Has(p) {
			t.Errorf("viewers must not have %s", p)
		}
	}
	for _, p := range []Permission{PermUsersRead, PermTeamsManage, PermAccessManage, PermAccessRead, PermFleetRead, PermCatalogRead, PermProductsAdmin} {
		if owner.Has(p) {
			t.Errorf("owners must not have %s", p)
		}
	}
	if perms := owner.Permissions(); len(perms) != 2 {
		t.Errorf("owner permissions = %v", perms)
	}
}

func TestSourceRoleAndDownload(t *testing.T) {
	cases := map[model.GlobalRole]model.Role{
		model.GlobalAdmin:   model.RoleAdmin,
		model.GlobalAuditor: model.RoleFull,
		model.GlobalMember:  model.RoleFull,
		model.GlobalGuest:   model.RoleRead,
		"bogus":             "",
	}
	for r, want := range cases {
		if got := SourceRole(r); got != want {
			t.Errorf("SourceRole(%s) = %q, want %q", r, got, want)
		}
	}
	if (&Subject{Role: model.GlobalGuest}).CanDownload() || !(&Subject{Role: model.GlobalMember}).CanDownload() {
		t.Fatal("everyone but guests may download")
	}
}
