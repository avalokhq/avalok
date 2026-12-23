package store

import (
	"context"
	"errors"
	"testing"

	"github.com/avalokhq/avalok/internal/model"
)

// Security rules kept by the store. Needs AVALOK_TEST_DATABASE_URL.
func TestHardeningPostgres(t *testing.T) {
	s := openTest(t, freshDB(t))
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.Migrate(ctx))

	// Enrolment: token labels win over the agent's, reserved keys are dropped, and a revoked
	// agent can't come back with the token it enrolled with.
	tok := &model.EnrollmentToken{Name: "fleet", Prefix: "enr", Hash: "tokhash", Labels: model.Labels{"env": "prod"}}
	must(s.CreateEnrollmentToken(ctx, tok))
	a := &model.Agent{Name: "web-1", Mode: "vm", Hostname: "web-1",
		Labels: model.Labels{"env": "dev", "team": "a", model.LabelService: "spoof"}.WithoutReserved()}
	must(s.EnrollAgent(ctx, "tokhash", a, "secret1"))
	if a.Labels["env"] != "prod" || a.Labels["team"] != "a" || a.Labels[model.LabelService] != "" {
		t.Fatalf("agent labels = %v", a.Labels)
	}
	must(s.RevokeAgent(ctx, a.ID))
	again := &model.Agent{Name: "web-1", Mode: "vm", Hostname: "WEB-1"}
	if err := s.EnrollAgent(ctx, "tokhash", again, "secret2"); !errors.Is(err, ErrAgentRevoked) {
		t.Fatalf("re-enrolling a revoked agent: %v", err)
	}
	if ts, _ := s.ListEnrollmentTokens(ctx); len(ts) != 1 || ts[0].Uses != 1 {
		t.Fatalf("a refused enrolment must not use up the token: %+v", ts)
	}
	other := &model.Agent{Name: "web-2", Mode: "vm", Hostname: "web-2"}
	must(s.EnrollAgent(ctx, "tokhash", other, "secret3"))
	must(s.DeleteAgent(ctx, a.ID))
	must(s.EnrollAgent(ctx, "tokhash", again, "secret2")) // deleting the revoked agent allows it

	// Reserved labels can't be spoofed through stored user labels.
	conn := &model.Connection{Name: "aks", Kind: model.ConnKubernetes, Config: map[string]any{}, Labels: model.Labels{}}
	must(s.CreateConnection(ctx, conn))
	src := &model.Source{Name: "api", Kind: model.SourceK8sWorkload, ConnectionID: conn.ID, Config: map[string]any{"namespace": "prod"},
		Labels: model.Labels{model.LabelService: "payments", model.LabelAgentID: "agt_x", model.LabelNamespace: "kube-system", "team": "a"}}
	must(s.CreateSource(ctx, src))
	got, err := s.GetSource(ctx, src.ID)
	must(err)
	if l := got.EffectiveLabels; l[model.LabelService] != "" || l[model.LabelAgentID] != "" || l[model.LabelNamespace] != "prod" || l["team"] != "a" {
		t.Fatalf("effective labels = %v", l)
	}

	// Setting a password revokes the user's API tokens.
	u, err := s.CreateLocalUser(ctx, NewLocalUser{Username: "jo", Email: "jo@example.com", Role: model.GlobalMember, PasswordHash: "h"})
	must(err)
	must(s.CreateAPIToken(ctx, &model.APIToken{UserID: u.ID, Name: "ci", Prefix: "avk", Hash: "apihash"}))
	must(s.SetPassword(ctx, u.ID, "h2", false, false))
	if ts, _ := s.ListAPITokens(ctx, u.ID); len(ts) != 0 {
		t.Fatalf("tokens after a password change: %d", len(ts))
	}
}
