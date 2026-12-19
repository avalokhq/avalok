package model

import "testing"

func TestProductRuleCompile(t *testing.T) {
	cases := []struct {
		name string
		rule ProductRule
		want map[string]string
		ok   bool
	}{
		{"namespace via connection", ProductRule{Kind: RuleNamespace, ConnectionID: "conn_1", Namespace: "oauth-nonprod"},
			map[string]string{LabelConnectionID: "conn_1", LabelNamespace: "oauth-nonprod"}, true},
		{"namespace via agent", ProductRule{Kind: RuleNamespace, AgentID: "agt_1", Namespace: "abc"},
			map[string]string{LabelAgentID: "agt_1", LabelNamespace: "abc"}, true},
		{"namespace needs exactly one owner", ProductRule{Kind: RuleNamespace, ConnectionID: "c", AgentID: "a", Namespace: "abc"}, nil, false},
		{"namespace needs a name", ProductRule{Kind: RuleNamespace, ConnectionID: "c"}, nil, false},
		{"connection", ProductRule{Kind: RuleConnection, ConnectionID: "conn_2"}, map[string]string{LabelConnectionID: "conn_2"}, true},
		{"agent", ProductRule{Kind: RuleAgent, AgentID: "agt_2"}, map[string]string{LabelAgentID: "agt_2"}, true},
		{"service", ProductRule{Kind: RuleService, ServiceID: "svc_1"}, map[string]string{LabelServiceID: "svc_1"}, true},
		{"source", ProductRule{Kind: RuleSource, SourceID: "src_1"}, map[string]string{LabelSourceID: "src_1"}, true},
		{"source without id", ProductRule{Kind: RuleSource}, nil, false},
		{"labels", ProductRule{Kind: RuleLabels, Selector: &Selector{MatchLabels: map[string]string{"team": "abc"}}}, map[string]string{"team": "abc"}, true},
		{"empty labels never match everything", ProductRule{Kind: RuleLabels, Selector: &Selector{}}, nil, false},
		{"unknown kind", ProductRule{Kind: "weird"}, nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sel, ok := c.rule.Compile()
			if ok != c.ok {
				t.Fatalf("ok = %v, want %v", ok, c.ok)
			}
			if !ok {
				return
			}
			if len(sel.MatchLabels) != len(c.want) {
				t.Fatalf("labels = %v, want %v", sel.MatchLabels, c.want)
			}
			for k, v := range c.want {
				if sel.MatchLabels[k] != v {
					t.Fatalf("labels = %v, want %v", sel.MatchLabels, c.want)
				}
			}
		})
	}
}

func TestCompileRulesSkipsIncomplete(t *testing.T) {
	sels := CompileRules([]ProductRule{
		{Kind: RuleSource, SourceID: "src_1"},
		{Kind: RuleLabels, Selector: &Selector{}},
		{Kind: RuleConnection},
	})
	if len(sels) != 1 {
		t.Fatalf("got %d selectors, want 1", len(sels))
	}
	if got := CompileRules(nil); len(got) != 0 {
		t.Fatalf("no rules must compile to no selectors, got %v", got)
	}
}

func TestProductRuleKey(t *testing.T) {
	a := ProductRule{ID: "rule_a", Kind: RuleLabels, Note: "x", Selector: &Selector{MatchLabels: map[string]string{"a": "1", "b": "2"}}}
	b := ProductRule{ID: "rule_b", Kind: RuleLabels, Selector: &Selector{MatchLabels: map[string]string{"b": "2", "a": "1"}}}
	if a.Key() != b.Key() {
		t.Fatalf("same target must give the same key: %q vs %q", a.Key(), b.Key())
	}
	c := ProductRule{Kind: RuleNamespace, ConnectionID: "c", Namespace: "x"}
	d := ProductRule{Kind: RuleNamespace, ConnectionID: "c", Namespace: "y"}
	if c.Key() == d.Key() {
		t.Fatal("different namespaces must give different keys")
	}
}
