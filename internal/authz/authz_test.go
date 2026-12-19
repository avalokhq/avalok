package authz

import (
	"testing"

	"github.com/avalokhq/avalok/internal/model"
)

// A shared namespace in two products: teams granted either product see the gateway, and
// only their own product's other sources.
func TestProductGrantsSharedNamespace(t *testing.T) {
	gateway := model.Labels{model.LabelConnectionID: "conn_aks", model.LabelNamespace: "oauth-nonprod", model.LabelSourceID: "src_gw"}
	abcDev := model.Labels{model.LabelConnectionID: "conn_aks", model.LabelNamespace: "abc-dev", model.LabelSourceID: "src_dev"}
	abcTest := model.Labels{model.LabelConnectionID: "conn_aks", model.LabelNamespace: "abc-test", model.LabelSourceID: "src_test"}

	devRules := []model.ProductRule{
		{Kind: model.RuleNamespace, ConnectionID: "conn_aks", Namespace: "abc-dev"},
		{Kind: model.RuleNamespace, ConnectionID: "conn_aks", Namespace: "oauth-nonprod"},
	}
	grants := func(team string, rules []model.ProductRule) []Grant {
		var out []Grant
		for _, sel := range model.CompileRules(rules) {
			out = append(out, Grant{TeamID: team, Role: model.RoleViewer, Selector: sel, ProductID: "prod_" + team})
		}
		return out
	}
	dev := &Subject{Grants: grants("dev", devRules)}

	if !dev.Can(abcDev, model.RoleViewer) || !dev.Can(gateway, model.RoleViewer) {
		t.Fatal("abc-dev team must see abc-dev and the shared gateway")
	}
	if dev.Can(abcTest, model.RoleViewer) {
		t.Fatal("abc-dev team must not see abc-test")
	}
	if dev.Can(gateway, model.RoleOperator) {
		t.Fatal("a viewer grant must not give operator")
	}
	// A product with no rules grants nothing at all.
	empty := &Subject{Grants: grants("x", nil)}
	if empty.Can(gateway, model.RoleViewer) || len(empty.Grants) != 0 {
		t.Fatal("an empty product must grant nothing")
	}
}

func TestInTeam(t *testing.T) {
	s := &Subject{Teams: []string{"team_a", "team_b"}}
	if !s.InTeam([]string{"team_x", "team_b"}) {
		t.Fatal("expected membership")
	}
	if s.InTeam(nil) || (*Subject)(nil).InTeam([]string{"team_a"}) {
		t.Fatal("no owners or no subject means not a member")
	}
}
