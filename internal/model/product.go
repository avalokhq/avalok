package model

import (
	"encoding/json"
	"time"
)

// Product is a named container of sources picked from anywhere (clusters, VMs, storage,
// Windows hosts). Membership is defined by rules, not stored on sources, so one source can
// belong to any number of products and new sources join automatically when a rule matches.
type Product struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	DisplayName string   `json:"display_name,omitempty"`
	Description string   `json:"description,omitempty"`
	Labels      Labels   `json:"labels"`
	OwnerTeams  []string `json:"owner_teams"`
	// OwnerUsers are Product Owners assigned directly; ViewerUsers are people (usually
	// Observers) who may view the product's logs.
	OwnerUsers  []string `json:"owner_users"`
	ViewerUsers []string `json:"viewer_users"`
	// People resolves OwnerUsers and ViewerUsers for display (read-only).
	People    []UserRef     `json:"people,omitempty"`
	Rules     []ProductRule `json:"rules"`
	CreatedBy string        `json:"created_by,omitempty"`
	CreatedAt time.Time     `json:"created_at"`
	UpdatedAt time.Time     `json:"updated_at"`

	// Read-only, computed for the caller (only sources they can see are counted).
	Stats *ProductStats `json:"stats,omitempty"`
	// CanEdit is true when the caller may change the rules (admin or owner-team member).
	CanEdit bool `json:"can_edit"`
}

// ProductStats summarizes the visible members of a product.
type ProductStats struct {
	Sources  int            `json:"sources"`
	Services int            `json:"services"`
	Kinds    map[string]int `json:"kinds"`
	Health   map[string]int `json:"health"`
}

// ProductRuleKind says what a rule points at.
type ProductRuleKind string

const (
	// RuleNamespace: one namespace of a cluster connection or an in-cluster agent.
	RuleNamespace ProductRuleKind = "namespace"
	// RuleConnection: every source of a connection (cluster, server, storage account…).
	RuleConnection ProductRuleKind = "connection"
	// RuleAgent: every source of an agent.
	RuleAgent ProductRuleKind = "agent"
	// RuleService: every source of a service.
	RuleService ProductRuleKind = "service"
	// RuleSource: one source.
	RuleSource ProductRuleKind = "source"
	// RuleLabels: a label selector (advanced; administrators only).
	RuleLabels ProductRuleKind = "labels"
)

// ProductRule adds sources to a product. Exactly the fields for its Kind are set.
type ProductRule struct {
	ID           string          `json:"id"`
	Kind         ProductRuleKind `json:"kind"`
	ConnectionID string          `json:"connection_id,omitempty"`
	AgentID      string          `json:"agent_id,omitempty"`
	ServiceID    string          `json:"service_id,omitempty"`
	SourceID     string          `json:"source_id,omitempty"`
	Namespace    string          `json:"namespace,omitempty"`
	Selector     *Selector       `json:"selector,omitempty"`
	Note         string          `json:"note,omitempty"`

	// Read-only: the referenced item's name ("" when the caller can't see it) and how many
	// visible sources the rule matches.
	TargetName string `json:"target_name,omitempty"`
	Matches    int    `json:"matches"`
}

// Compile turns the rule into a label selector over effective labels. ok is false when the
// rule is incomplete; such rules match nothing (never everything).
func (r ProductRule) Compile() (sel Selector, ok bool) {
	switch r.Kind {
	case RuleNamespace:
		if r.Namespace == "" || (r.ConnectionID == "") == (r.AgentID == "") {
			return Selector{}, false
		}
		m := map[string]string{LabelNamespace: r.Namespace}
		if r.ConnectionID != "" {
			m[LabelConnectionID] = r.ConnectionID
		} else {
			m[LabelAgentID] = r.AgentID
		}
		return Selector{MatchLabels: m}, true
	case RuleConnection:
		return idSelector(LabelConnectionID, r.ConnectionID)
	case RuleAgent:
		return idSelector(LabelAgentID, r.AgentID)
	case RuleService:
		return idSelector(LabelServiceID, r.ServiceID)
	case RuleSource:
		return idSelector(LabelSourceID, r.SourceID)
	case RuleLabels:
		if r.Selector == nil || (len(r.Selector.MatchLabels) == 0 && len(r.Selector.MatchExpressions) == 0) {
			return Selector{}, false
		}
		return *r.Selector, true
	}
	return Selector{}, false
}

func idSelector(key, id string) (Selector, bool) {
	if id == "" {
		return Selector{}, false
	}
	return Selector{MatchLabels: map[string]string{key: id}}, true
}

// CompileRules returns the selectors of the usable rules. A source is in the product when
// any selector matches; no selectors means no members.
func CompileRules(rules []ProductRule) []Selector {
	out := make([]Selector, 0, len(rules))
	for _, r := range rules {
		if sel, ok := r.Compile(); ok {
			out = append(out, sel)
		}
	}
	return out
}

// Key identifies what a rule points at, to tell new rules from unchanged ones.
func (r ProductRule) Key() string {
	k := string(r.Kind) + "|" + r.ConnectionID + "|" + r.AgentID + "|" + r.ServiceID + "|" + r.SourceID + "|" + r.Namespace
	if r.Selector != nil {
		k += "|" + selectorKey(*r.Selector)
	}
	return k
}

func selectorKey(sel Selector) string {
	b, _ := json.Marshal(sel) // map keys are sorted, so equal selectors give equal keys
	return string(b)
}
