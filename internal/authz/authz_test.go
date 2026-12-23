package authz

import (
	"testing"
	"time"

	"github.com/avalokhq/avalok/internal/model"
)

// A shared namespace in two products: people with access to either product see the gateway,
// and only their own product's other sources.
func TestProductGrantsSharedNamespace(t *testing.T) {
	gateway := model.Labels{model.LabelConnectionID: "conn_aks", model.LabelNamespace: "oauth-nonprod", model.LabelSourceID: "src_gw"}
	abcDev := model.Labels{model.LabelConnectionID: "conn_aks", model.LabelNamespace: "abc-dev", model.LabelSourceID: "src_dev"}
	abcTest := model.Labels{model.LabelConnectionID: "conn_aks", model.LabelNamespace: "abc-test", model.LabelSourceID: "src_test"}

	devRules := []model.ProductRule{
		{Kind: model.RuleNamespace, ConnectionID: "conn_aks", Namespace: "abc-dev"},
		{Kind: model.RuleNamespace, ConnectionID: "conn_aks", Namespace: "oauth-nonprod"},
	}
	grants := func(product string, role model.Role, rules []model.ProductRule) []Grant {
		var out []Grant
		for _, sel := range model.CompileRules(rules) {
			out = append(out, Grant{Role: role, Selector: sel, ProductID: product})
		}
		return out
	}
	dev := &Subject{Role: model.GlobalMember, Grants: grants("prod_dev", model.RoleFull, devRules)}
	if !dev.Can(abcDev, model.RoleFull) || !dev.Can(gateway, model.RoleRead) {
		t.Fatal("abc-dev viewers must see abc-dev and the shared gateway")
	}
	if dev.Can(abcTest, model.RoleRead) {
		t.Fatal("abc-dev viewers must not see abc-test")
	}
	guest := &Subject{Role: model.GlobalGuest, Grants: grants("prod_dev", SourceRole(model.GlobalGuest), devRules)}
	if !guest.Can(abcDev, model.RoleRead) || guest.Can(abcDev, model.RoleFull) {
		t.Fatal("guests read and search but never download")
	}
	// A product with no rules grants nothing at all.
	empty := &Subject{Grants: grants("prod_x", model.RoleFull, nil)}
	if empty.Can(gateway, model.RoleRead) || len(empty.Grants) != 0 {
		t.Fatal("an empty product must grant nothing")
	}
}

// products is the worked example: labels a customer chose (project, stage); Avalok gives them
// no meaning.
var products = []ProductInfo{
	{ID: "a-dev", Labels: model.Labels{"project": "a", "stage": "dev"}},
	{ID: "a-test", Labels: model.Labels{"project": "a", "stage": "test"}},
	{ID: "a-prod", Labels: model.Labels{"project": "a", "stage": "prod"}},
	{ID: "b-test", Labels: model.Labels{"project": "b", "stage": "test"}},
	{ID: "b-prod", Labels: model.Labels{"project": "b", "stage": "prod"}},
	{ID: "c-test", Labels: model.Labels{"project": "c", "stage": "test"}},
	{ID: "unlabelled", Labels: model.Labels{}},
}

func sel(match map[string]string, exprs ...model.Requirement) *model.Selector {
	return &model.Selector{MatchLabels: match, MatchExpressions: exprs}
}

func in(key string, values ...string) model.Requirement {
	return model.Requirement{Key: key, Operator: "In", Values: values}
}

func TestResolveProductsUnionAndHighestWins(t *testing.T) {
	now := time.Now()
	grants := []model.AccessGrant{
		// Testers-ABC: viewer on the test products of a, b and c.
		{Level: model.LevelViewer, Scope: model.ScopeSelector, Selector: sel(nil, in("project", "a", "b", "c"), in("stage", "test"))},
		// Owners-B: owner of every b product.
		{Level: model.LevelOwner, Scope: model.ScopeSelector, Selector: sel(map[string]string{"project": "b"})},
	}
	got := ResolveProducts(model.GlobalMember, grants, products, nil, now)
	want := map[string]model.AccessLevel{
		"a-test": model.LevelViewer, "c-test": model.LevelViewer,
		"b-test": model.LevelOwner, // both grants match: owner wins
		"b-prod": model.LevelOwner,
	}
	assertLevels(t, got, want)
}

func TestResolveProductsGuestCappedAtViewer(t *testing.T) {
	grants := []model.AccessGrant{{Level: model.LevelOwner, Scope: model.ScopeProducts, ProductIDs: []string{"a-dev"}}}
	got := ResolveProducts(model.GlobalGuest, grants, products, nil, time.Now())
	assertLevels(t, got, map[string]model.AccessLevel{"a-dev": model.LevelViewer})
}

func TestResolveProductsExpiredAndEmpty(t *testing.T) {
	past := time.Now().Add(-time.Minute)
	future := time.Now().Add(time.Hour)
	grants := []model.AccessGrant{
		{Level: model.LevelViewer, Scope: model.ScopeAll, ExpiresAt: &past},
		// An empty selector must never mean "everything".
		{Level: model.LevelViewer, Scope: model.ScopeSelector, Selector: &model.Selector{}},
		{Level: model.LevelViewer, Scope: model.ScopeSelector},
		{Level: model.LevelViewer, Scope: "bogus"},
		{Level: "bogus", Scope: model.ScopeAll},
		{Level: model.LevelViewer, Scope: model.ScopeProducts, ProductIDs: []string{"a-prod"}, ExpiresAt: &future},
	}
	got := ResolveProducts(model.GlobalMember, grants, products, nil, time.Now())
	assertLevels(t, got, map[string]model.AccessLevel{"a-prod": model.LevelViewer})
}

func TestResolveProductsAllAndNotIn(t *testing.T) {
	grants := []model.AccessGrant{
		{Level: model.LevelViewer, Scope: model.ScopeSelector, Selector: sel(nil, model.Requirement{Key: "stage", Operator: "NotIn", Values: []string{"prod"}})},
	}
	got := ResolveProducts(model.GlobalMember, grants, products, nil, time.Now())
	// NotIn also matches products without the key: labels are matched literally.
	assertLevels(t, got, map[string]model.AccessLevel{"a-dev": model.LevelViewer, "a-test": model.LevelViewer,
		"b-test": model.LevelViewer, "c-test": model.LevelViewer, "unlabelled": model.LevelViewer})

	all := ResolveProducts(model.GlobalMember, []model.AccessGrant{{Level: model.LevelViewer, Scope: model.ScopeAll}}, products, nil, time.Now())
	if len(all) != len(products) {
		t.Fatalf("scope all covers %d products, want %d", len(all), len(products))
	}
}

// A grant created by an owner only covers what its creator owns right now, and only as viewer.
func TestResolveProductsBoundedByOwner(t *testing.T) {
	owned := map[string]map[string]bool{"usr_owner": {"a-dev": true, "a-test": true}}
	ownedBy := func(id string) map[string]bool { return owned[id] }
	grants := []model.AccessGrant{
		// The owner asked for every stage=prod product and every a product.
		{Level: model.LevelViewer, Scope: model.ScopeSelector, Selector: sel(map[string]string{"stage": "prod"}), BoundedBy: "usr_owner"},
		{Level: model.LevelOwner, Scope: model.ScopeSelector, Selector: sel(map[string]string{"project": "a"}), BoundedBy: "usr_owner"},
		// Bounded by someone who owns nothing: covers nothing.
		{Level: model.LevelViewer, Scope: model.ScopeAll, BoundedBy: "usr_gone"},
	}
	got := ResolveProducts(model.GlobalMember, grants, products, ownedBy, time.Now())
	assertLevels(t, got, map[string]model.AccessLevel{"a-dev": model.LevelViewer, "a-test": model.LevelViewer})

	// The owner loses a-test: the grant shrinks with them.
	owned["usr_owner"] = map[string]bool{"a-dev": true}
	got = ResolveProducts(model.GlobalMember, grants, products, ownedBy, time.Now())
	assertLevels(t, got, map[string]model.AccessLevel{"a-dev": model.LevelViewer})

	// Without an owner lookup, bounded grants cover nothing (fail closed).
	if got := ResolveProducts(model.GlobalMember, grants, products, nil, time.Now()); len(got) != 0 {
		t.Fatalf("bounded grants without a lookup = %v, want none", got)
	}
}

func TestSubjectProductLevels(t *testing.T) {
	m := &Subject{Role: model.GlobalMember, Products: map[string]model.AccessLevel{"a": model.LevelOwner, "b": model.LevelViewer}}
	if !m.OwnsProduct("a") || m.OwnsProduct("b") || !m.CanAccessProduct("b") || m.CanAccessProduct("c") {
		t.Fatal("member levels come from Products")
	}
	if !m.OwnsAny() || len(m.OwnedProducts()) != 1 || !m.HasAccess() {
		t.Fatal("member owns a")
	}
	admin := &Subject{Role: model.GlobalAdmin, Admin: true}
	if !admin.OwnsProduct("anything") || !admin.AllProducts() {
		t.Fatal("admins own every product")
	}
	aud := &Subject{Role: model.GlobalAuditor}
	if aud.OwnsProduct("x") || !aud.CanAccessProduct("x") || !aud.AllProducts() {
		t.Fatal("auditors view every product and own none")
	}
	none := &Subject{Role: model.GlobalMember, Products: map[string]model.AccessLevel{}}
	if none.HasAccess() || none.OwnsAny() {
		t.Fatal("a member with no grants has no access")
	}
	var nilSub *Subject
	if nilSub.CanAccessProduct("x") || nilSub.OwnsAny() || nilSub.Has(PermUsersRead) {
		t.Fatal("a nil subject has nothing")
	}
}

func assertLevels(t *testing.T, got, want map[string]model.AccessLevel) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("levels = %v, want %v", got, want)
	}
	for id, l := range want {
		if got[id] != l {
			t.Fatalf("level on %s = %q, want %q (all: %v)", id, got[id], l, got)
		}
	}
}
