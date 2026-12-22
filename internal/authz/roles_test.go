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
		{model.GlobalAuditor, PermAuditRead, true},
		{model.GlobalAuditor, PermUsersRead, true},
		{model.GlobalAuditor, PermUsersManage, false},
		{model.GlobalAuditor, PermTeamsManage, false},
		{model.GlobalAuditor, PermSettingsWrite, false},
		{model.GlobalAuditor, PermSSOManage, false},
		{model.GlobalProductOwner, PermProductsOwn, true},
		{model.GlobalProductOwner, PermUsersLookup, true},
		{model.GlobalProductOwner, PermProductsAdmin, false},
		{model.GlobalProductOwner, PermUsersRead, false},
		{model.GlobalObserver, PermUsersLookup, false},
		{model.GlobalObserver, PermAuditRead, false},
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

func TestCapGrants(t *testing.T) {
	gs := []Grant{{TeamID: "t", Role: model.RoleEditor}, {TeamID: "t", Role: model.RoleViewer}}
	obs := &Subject{Role: model.GlobalObserver, Grants: CapGrants(gs, RoleCap(model.GlobalObserver))}
	if obs.MaxRole() != model.RoleViewer {
		t.Fatalf("observer max role = %s, want viewer", obs.MaxRole())
	}
	if obs.Can(model.Labels{}, model.RoleOperator) {
		t.Fatal("observer must never reach operator")
	}
	aud := CapGrants(gs, RoleCap(model.GlobalAuditor))
	if aud[0].Role != model.RoleOperator {
		t.Fatalf("auditor cap = %s, want operator", aud[0].Role)
	}
	if len(CapGrants(gs, RoleCap("bogus"))) != 0 {
		t.Fatal("unknown roles must get no grants")
	}
}

func TestOwnsProduct(t *testing.T) {
	p := &model.Product{OwnerUsers: []string{"usr_po"}, OwnerTeams: []string{"team_a"}}
	po := &Subject{UserID: "usr_po", Role: model.GlobalProductOwner}
	poTeam := &Subject{UserID: "usr_x", Role: model.GlobalProductOwner, Teams: []string{"team_a"}}
	obsTeam := &Subject{UserID: "usr_y", Role: model.GlobalObserver, Teams: []string{"team_a"}}
	obsDirect := &Subject{UserID: "usr_po", Role: model.GlobalObserver}
	if !po.OwnsProduct(p) || !poTeam.OwnsProduct(p) {
		t.Fatal("product owners assigned directly or by team own the product")
	}
	if obsTeam.OwnsProduct(p) || obsDirect.OwnsProduct(p) {
		t.Fatal("observers never own products")
	}
	if !(&Subject{Admin: true}).OwnsProduct(p) {
		t.Fatal("admins own everything")
	}
}

func TestTeamsSummarySkipsNonTeamGrants(t *testing.T) {
	s := &Subject{Grants: []Grant{{TeamID: "", TeamName: "Product X", Role: model.RoleViewer}, {TeamID: "t1", TeamName: "Ops", Role: model.RoleViewer}}}
	if got := s.TeamsSummary(); len(got) != 1 || got[0].ID != "t1" {
		t.Fatalf("TeamsSummary = %+v", got)
	}
}
