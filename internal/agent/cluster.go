package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/avalokhq/avalok/internal/agent/sources"
	"github.com/avalokhq/avalok/internal/agentproto"
	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
)

// Cluster mode: the agent runs in a Kubernetes cluster and serves k8s-workload sources and
// OpExplore through the Kubernetes connector registered in internal/connector (in-cluster
// ServiceAccount credentials). The connector is only reached through the registry, so builds
// with -tags nok8s simply report "unsupported".

// localConnection is the synthetic connection the agent uses for its own cluster. A fresh copy
// is made per request so connectors never share mutable config maps.
func localConnection(allow *sources.Allow) *model.Connection {
	cfg := map[string]any{"mode": "in-cluster"}
	// Exact namespace names (no globs) are also passed down so the connector lists only those.
	var exact []any
	for _, ns := range allow.Namespaces {
		if !strings.ContainsAny(ns, "*?[") {
			exact = append(exact, ns)
		}
	}
	if len(exact) > 0 && len(exact) == len(allow.Namespaces) {
		cfg["namespaces"] = exact
	}
	return &model.Connection{ID: "local", Name: "local", Kind: model.ConnKubernetes, Config: cfg}
}

func k8sFactory() (connector.Factory, error) {
	f, err := connector.Get(model.ConnKubernetes)
	if err != nil {
		return nil, fmt.Errorf("%w: this agent was built without Kubernetes support", connector.ErrNotSupported)
	}
	return f, nil
}

// clusterSource builds a connector for a k8s-workload source ref.
func clusterSource(cfg *Config, ref agentproto.SourceRef) (sources.Source, func(), error) {
	if !cfg.ClusterMode() {
		return nil, nil, fmt.Errorf("%w: k8s-workload sources need an agent in cluster mode (mode: cluster)", connector.ErrNotSupported)
	}
	ns := strings.TrimSpace(connector.ConfigString(ref.Config, "namespace"))
	if ns == "" {
		ns = PodNamespace()
		if ref.Config == nil {
			ref.Config = map[string]any{}
		}
		ref.Config["namespace"] = ns
	}
	if !cfg.Allow.NamespaceAllowed(ns) {
		return nil, nil, fmt.Errorf("%w: namespace %q (allow.namespaces)", sources.ErrNotAllowed, ns)
	}
	f, err := k8sFactory()
	if err != nil {
		return nil, nil, err
	}
	src := &model.Source{ID: "agent", Name: "agent", Kind: model.SourceK8sWorkload, ConnectionID: "local", Config: ref.Config}
	if err := f.ValidateSource(src); err != nil {
		return nil, nil, err
	}
	c, err := f.New(connector.Source{Connection: localConnection(&cfg.Allow), Source: src})
	if err != nil {
		return nil, nil, err
	}
	return c, func() { _ = c.Close() }, nil
}

// clusterExplore answers OpExplore: "" lists namespaces, "<ns>" lists workloads.
func clusterExplore(ctx context.Context, cfg *Config, path string) ([]connector.ExploreItem, error) {
	if !cfg.ClusterMode() {
		return nil, fmt.Errorf("%w: explore is only available in cluster mode", connector.ErrNotSupported)
	}
	path = strings.Trim(path, "/")
	if path != "" {
		ns, _, _ := strings.Cut(path, "/")
		if !cfg.Allow.NamespaceAllowed(ns) {
			return nil, fmt.Errorf("%w: namespace %q (allow.namespaces)", sources.ErrNotAllowed, ns)
		}
	}
	f, err := k8sFactory()
	if err != nil {
		return nil, err
	}
	items, err := f.Explore(ctx, localConnection(&cfg.Allow), path)
	if err != nil {
		return nil, err
	}
	if path == "" {
		kept := items[:0]
		for _, it := range items {
			if it.Type != "namespace" || cfg.Allow.NamespaceAllowed(it.Name) {
				kept = append(kept, it)
			}
		}
		items = kept
	}
	return items, nil
}
