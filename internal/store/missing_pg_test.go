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

// Sources whose workload is gone are removed after the grace period, with services they leave
// empty; anything that comes back in time stays. Needs AVALOK_TEST_DATABASE_URL.
func TestRemoveMissingPostgres(t *testing.T) {
	url := freshDB(t)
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
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.Migrate(ctx))

	conn := &model.Connection{Name: "aks", Kind: model.ConnKubernetes, Config: map[string]any{}, Labels: model.Labels{}}
	must(s.CreateConnection(ctx, conn))
	svc := func(name string, origin model.Origin) *model.Service {
		sv := &model.Service{Name: name, Labels: model.Labels{}, Origin: origin}
		must(s.CreateService(ctx, sv))
		return sv
	}
	src := func(name, service string, origin model.Origin) *model.Source {
		x := &model.Source{Name: name, Kind: model.SourceK8sWorkload, ConnectionID: conn.ID, ServiceID: service, Origin: origin,
			Config: map[string]any{"namespace": "shop", "workload_kind": "deployment", "workload": name}, Labels: model.Labels{}}
		must(s.CreateSource(ctx, x))
		return x
	}
	checkout := svc("checkout", model.OriginManual)
	shared := svc("shared", model.OriginManual)
	crd := svc("crd-managed", model.OriginCRD)
	empty := svc("just-created", model.OriginManual) // never had sources: must stay
	api := src("checkout-api", checkout.ID, model.OriginManual)
	left := src("shared-a", shared.ID, model.OriginManual)
	stays := src("shared-b", shared.ID, model.OriginManual)
	back := src("comes-back", "", model.OriginManual)
	fromCRD := src("crd-source", crd.ID, model.OriginCRD)

	gone := model.Status{Health: model.HealthDown, Message: "not found", Gone: true}
	first, err := s.SetSourceStatus(ctx, api.ID, gone)
	must(err)
	if first.MissingSince == nil {
		t.Fatal("a gone result records missing_since")
	}
	time.Sleep(10 * time.Millisecond)
	again, err := s.SetSourceStatus(ctx, api.ID, gone)
	must(err)
	if again.MissingSince == nil || !again.MissingSince.Equal(*first.MissingSince) {
		t.Fatalf("missing_since must keep the first time: %v then %v", first.MissingSince, again.MissingSince)
	}
	for _, x := range []*model.Source{left, back, fromCRD} {
		_, err := s.SetSourceStatus(ctx, x.ID, gone)
		must(err)
	}
	// It came back: any other result clears missing_since.
	ok, err := s.SetSourceStatus(ctx, back.ID, model.Status{Health: model.HealthOK})
	must(err)
	if ok.MissingSince != nil {
		t.Fatal("a source that came back must not stay marked missing")
	}

	// Still within the grace period: nothing goes.
	removed, err := s.RemoveMissingSources(ctx, first.MissingSince.Add(-time.Minute))
	must(err)
	if len(removed) != 0 {
		t.Fatalf("nothing is past the grace period yet: %+v", removed)
	}

	removed, err = s.RemoveMissingSources(ctx, time.Now().Add(time.Minute))
	must(err)
	got := map[string]bool{}
	for _, r := range removed {
		got[r.Kind+":"+r.Name] = true
	}
	if len(removed) != 3 || !got["source:checkout-api"] || !got["source:shared-a"] || !got["service:checkout"] {
		t.Fatalf("want checkout-api, shared-a and the emptied checkout service, got %+v", removed)
	}
	for _, id := range []string{stays.ID, back.ID, fromCRD.ID} {
		if _, err := s.GetSource(ctx, id); err != nil {
			t.Fatalf("source %s must stay: %v", id, err)
		}
	}
	for _, id := range []string{shared.ID, crd.ID, empty.ID} {
		if _, err := s.GetService(ctx, id, Visibility{All: true}); err != nil {
			t.Fatalf("service %s must stay: %v", id, err)
		}
	}
	if _, err := s.GetService(ctx, checkout.ID, Visibility{All: true}); err != ErrNotFound {
		t.Fatalf("the emptied service must go, got %v", err)
	}

	// Discovery: a service whose last discovered source disappears goes with it.
	disc := svc("discovered-svc", model.OriginDiscovered)
	item := model.Source{Name: "worker", Kind: model.SourceK8sWorkload, ConnectionID: conn.ID, ServiceID: disc.ID, DiscoveryKey: "aks/shop/deployment/worker",
		Config: map[string]any{"namespace": "shop", "workload_kind": "deployment", "workload": "worker"}, Labels: model.Labels{}}
	_, err = s.ReconcileDiscovered(ctx, "connection_id", conn.ID, []model.Source{item})
	must(err)
	res, err := s.ReconcileDiscovered(ctx, "connection_id", conn.ID, nil)
	must(err)
	if res.Deleted != 1 || len(res.RemovedServices) != 1 || res.RemovedServices[0].ID != disc.ID {
		t.Fatalf("reconcile should remove the source and its emptied service: %+v", res)
	}
	if ev := RemovalEvents(removed, "gone"); len(ev) != 3 || ev[0].ActorEmail != "system" || ev[0].Action != model.AuditDelete {
		t.Fatalf("audit events: %+v", ev)
	}
}
