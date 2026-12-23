package store

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"testing"
	"time"

	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/secrets"
)

// Runs against a real PostgreSQL when AVALOK_TEST_DATABASE_URL is set (empty database), e.g.
//
//	docker run -d -e POSTGRES_PASSWORD=x -p 5432:5432 postgres:17
//	AVALOK_TEST_DATABASE_URL=postgres://postgres:x@localhost:5432/postgres go test ./internal/store -run Products
func TestProductsPostgres(t *testing.T) {
	url := freshDB(t) // a throwaway database, so reruns start clean
	ctx := context.Background()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	box, err := secrets.New(base64.StdEncoding.EncodeToString(key), nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, Options{URL: url, Wait: 30 * time.Second, Box: box})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	aks := &model.Connection{Name: "aks-nonprod", Kind: model.ConnKubernetes, Config: map[string]any{}, Labels: model.Labels{"cloud": "azure"}}
	blob := &model.Connection{Name: "blob-archive", Kind: model.ConnAzureBlob, Config: map[string]any{}, Labels: model.Labels{}}
	must(s.CreateConnection(ctx, aks))
	must(s.CreateConnection(ctx, blob))
	gwSvc := &model.Service{Name: "oauth-gateway", Labels: model.Labels{}}
	must(s.CreateService(ctx, gwSvc))

	k8s := func(name, ns, svc string) *model.Source {
		src := &model.Source{Name: name, Kind: model.SourceK8sWorkload, ConnectionID: aks.ID, ServiceID: svc,
			Config: map[string]any{"namespace": ns, "workload_kind": "deployment", "workload": name}, Labels: model.Labels{"env": "nonprod"}}
		must(s.CreateSource(ctx, src))
		return src
	}
	k8s("abc-api", "abc-dev", "")
	k8s("abc-web", "abc-dev", "")
	k8s("abc-api", "abc-test", "")
	gw := k8s("oauth2-proxy", "oauth-nonprod", gwSvc.ID)
	archive := &model.Source{Name: "abc-archive", Kind: model.SourceObjectPrefix, ConnectionID: blob.ID, Config: map[string]any{"prefix": "abc/"}, Labels: model.Labels{}}
	must(s.CreateSource(ctx, archive))

	// Reserved ID labels and the namespace from config.
	got, err := s.GetSource(ctx, gw.ID)
	must(err)
	for k, want := range map[string]string{model.LabelSourceID: gw.ID, model.LabelConnectionID: aks.ID, model.LabelServiceID: gwSvc.ID,
		model.LabelNamespace: "oauth-nonprod", model.LabelService: "oauth-gateway"} {
		if got.EffectiveLabels[k] != want {
			t.Fatalf("effective label %s = %q, want %q (%v)", k, got.EffectiveLabels[k], want, got.EffectiveLabels)
		}
	}
	// ID labels stay out of label pickers.
	keys, err := s.LabelValues(ctx, Visibility{All: true})
	must(err)
	if _, ok := keys[model.LabelSourceID]; ok {
		t.Fatal("source-id must not be offered as a label")
	}
	if _, ok := keys[model.LabelNamespace]; !ok {
		t.Fatal("namespace should still be offered")
	}

	ns := func(n string) model.ProductRule {
		return model.ProductRule{Kind: model.RuleNamespace, ConnectionID: aks.ID, Namespace: n}
	}
	dev := &model.Product{Name: "abc-dev", Labels: model.Labels{"project": "abc", "stage": "dev"}, Rules: []model.ProductRule{
		ns("abc-dev"), ns("oauth-nonprod"), {Kind: model.RuleSource, SourceID: archive.ID},
	}}
	test := &model.Product{Name: "abc-test", Labels: model.Labels{"project": "abc", "stage": "test"}, Rules: []model.ProductRule{ns("abc-test"), ns("oauth-nonprod")}}
	empty := &model.Product{Name: "empty", Labels: model.Labels{}}
	must(s.CreateProduct(ctx, dev))
	must(s.CreateProduct(ctx, test))
	must(s.CreateProduct(ctx, empty))

	all, err := s.ListProducts(ctx, ProductFilter{Vis: Visibility{All: true}, All: true})
	must(err)
	stats := map[string]*model.ProductStats{}
	for i := range all {
		stats[all[i].Name] = all[i].Stats
	}
	if len(all) != 3 || stats["abc-dev"].Sources != 4 || stats["abc-test"].Sources != 2 || stats["empty"].Sources != 0 {
		t.Fatalf("admin stats wrong: %+v %+v %+v", stats["abc-dev"], stats["abc-test"], stats["empty"])
	}
	if stats["abc-dev"].Kinds[string(model.SourceK8sWorkload)] != 3 || stats["abc-dev"].Kinds[string(model.SourceObjectPrefix)] != 1 {
		t.Fatalf("kinds wrong: %v", stats["abc-dev"].Kinds)
	}
	if stats["abc-dev"].Services != 1 || stats["abc-dev"].Health["unknown"] != 4 {
		t.Fatalf("services/health wrong: %+v", stats["abc-dev"])
	}

	// A user with access to abc-test only: abc-dev is hidden, and stats count only the sources
	// they see. Nobody with no products listed sees any.
	onlyTest := Visibility{Selectors: []model.Selector{{MatchLabels: map[string]string{model.LabelNamespace: "abc-test"}}}}
	mine, err := s.ListProducts(ctx, ProductFilter{Vis: onlyTest, IDs: []string{test.ID}})
	must(err)
	if len(mine) != 1 || mine[0].Name != "abc-test" || mine[0].Stats.Sources != 1 {
		t.Fatalf("restricted list wrong: %+v", mine)
	}
	nobody, err := s.ListProducts(ctx, ProductFilter{Vis: Visibility{}})
	must(err)
	if len(nobody) != 0 {
		t.Fatalf("no products granted, got %+v", nobody)
	}

	// Rule matches.
	p, err := s.GetProduct(ctx, dev.ID)
	must(err)
	if p.Rules[1].TargetName != "aks-nonprod" || p.Rules[2].TargetName != "abc-archive" {
		t.Fatalf("target names: %+v", p.Rules)
	}
	must(s.ProductStats(ctx, p, Visibility{All: true}))
	if p.Rules[0].Matches != 2 || p.Rules[1].Matches != 1 || p.Rules[2].Matches != 1 {
		t.Fatalf("rule matches: %+v", p.Rules)
	}

	// Filters: sources and services of a product, including the shared gateway in both.
	scope := func(id string) *ProductScope {
		sels, err := s.ProductSelectors(ctx, []string{id})
		must(err)
		return &ProductScope{Selectors: sels[id]}
	}
	for _, c := range []struct {
		id   string
		want int
	}{{dev.ID, 4}, {test.ID, 2}, {empty.ID, 0}} {
		page, err := s.ListSources(ctx, SourceFilter{Vis: Visibility{All: true}, Product: scope(c.id), Sort: "service"}, PageReq{Limit: 2})
		must(err)
		if page.Total != c.want {
			t.Fatalf("product %s sources = %d, want %d", c.id, page.Total, c.want)
		}
	}
	svcPage, err := s.ListServices(ctx, ServiceFilter{Vis: Visibility{All: true}, Product: scope(test.ID)}, PageReq{Limit: 10})
	must(err)
	if svcPage.Total != 1 || svcPage.Items[0].SourceCount != 1 {
		t.Fatalf("services in abc-test: %+v", svcPage)
	}
	none, err := s.ListServices(ctx, ServiceFilter{Vis: Visibility{All: true}, NoProduct: &ProductScope{Selectors: append(scope(dev.ID).Selectors, scope(test.ID).Selectors...)}}, PageReq{Limit: 10})
	must(err)
	if none.Total != 0 {
		t.Fatalf("every service is in a product, got %d without", none.Total)
	}
	groups, err := s.ServiceGroups(ctx, ServiceFilter{Vis: Visibility{All: true}, Product: scope(dev.ID)}, "env", "")
	must(err)
	if len(groups) != 1 || groups[0].Value != "nonprod" || groups[0].Count != 1 {
		t.Fatalf("groups in product: %+v", groups)
	}

	// Access grants: a team viewer grant over product labels reaches the product's sources; a
	// picked grant goes away with its product.
	team := &model.Team{Name: "abc devs", Members: []string{"user_1"}}
	must(s.SaveTeam(ctx, team))
	byLabels := &model.AccessGrant{Level: model.LevelViewer, Scope: model.ScopeSelector, TeamIDs: []string{team.ID},
		Selector: &model.Selector{MatchLabels: map[string]string{"project": "abc", "stage": "dev"}}}
	must(s.CreateAccessGrant(ctx, byLabels))
	picked := &model.AccessGrant{Level: model.LevelViewer, Scope: model.ScopeProducts, ProductIDs: []string{dev.ID}, UserIDs: []string{"user_2"}}
	must(s.CreateAccessGrant(ctx, picked))
	sub, err := s.SubjectFor(ctx, &model.User{ID: "user_1", Role: model.GlobalMember})
	must(err)
	if len(sub.Teams) != 1 || sub.Products[dev.ID] != model.LevelViewer || len(sub.Products) != 1 {
		t.Fatalf("subject products: %+v", sub)
	}
	if !sub.Can(got.EffectiveLabels, model.RoleFull) || len(sub.Grants) != 3 {
		t.Fatalf("subject grants: %+v", sub.Grants)
	}
	matched, err := s.MatchingProducts(ctx, byLabels)
	must(err)
	if len(matched) != 1 || matched[0] != dev.ID {
		t.Fatalf("matching products: %v", matched)
	}
	entries, err := s.ProductAccess(ctx, dev.ID)
	must(err)
	if len(entries) != 2 || !entries[0].Effective {
		t.Fatalf("product access: %+v", entries)
	}
	srcs := []model.Source{*got}
	must(s.CountProducts(ctx, srcs))
	if srcs[0].ProductCount < 1 {
		t.Fatalf("source should be in at least abc-dev: %d", srcs[0].ProductCount)
	}
	people := []model.User{{ID: "user_1", Role: model.GlobalMember}, {ID: "user_3", Role: model.GlobalGuest},
		{ID: "user_4", Role: model.GlobalAdmin}}
	must(s.MarkNoAccess(ctx, people))
	if people[0].NoAccess || !people[1].NoAccess || people[2].NoAccess {
		t.Fatalf("no access flags: %v %v %v", people[0].NoAccess, people[1].NoAccess, people[2].NoAccess)
	}
	must(s.DeleteProduct(ctx, dev.ID))
	if _, err := s.GetAccessGrant(ctx, picked.ID); err != ErrNotFound {
		t.Fatalf("a picked grant left with no products must go, got %v", err)
	}
	if _, err := s.GetAccessGrant(ctx, byLabels.ID); err != nil {
		t.Fatalf("a label grant stays when a product goes: %v", err)
	}
	must(s.DeleteTeam(ctx, team.ID))
	if _, err := s.GetAccessGrant(ctx, byLabels.ID); err != ErrNotFound {
		t.Fatalf("a grant left with nobody must go, got %v", err)
	}

	// Deleting what a rule points at removes the rule.
	must(s.DeleteConnection(ctx, aks.ID, true))
	left, err := s.GetProduct(ctx, test.ID)
	must(err)
	if len(left.Rules) != 0 {
		t.Fatalf("rules should cascade: %+v", left.Rules)
	}
}
