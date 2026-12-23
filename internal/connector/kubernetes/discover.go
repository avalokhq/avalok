package kubernetes

import (
	"context"
	"strings"

	k8s "k8s.io/client-go/kubernetes"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
)

// Discover implements connector.Discoverer: workloads annotated avalok.io/enabled: "true"
// (on the workload or its pod template) in the allowed namespaces become sources.
func (f *Factory) Discover(ctx context.Context, conn *model.Connection) ([]connector.Discovered, error) {
	s := parseSettings(conn)
	if !s.Discovery {
		return nil, nil
	}
	var out []connector.Discovered
	err := withCluster(ctx, conn, func(cs k8s.Interface, c *cluster) error {
		ws, err := annotatedWorkloads(ctx, cs, c.settings)
		if err != nil {
			return err
		}
		for _, w := range ws {
			out = append(out, discovered(w, conn.ID, c.label))
		}
		return nil
	})
	return out, err
}

// annotatedWorkloads lists workloads with avalok.io/enabled=true in the allowed namespaces.
func annotatedWorkloads(ctx context.Context, cs k8s.Interface, s settings) ([]workload, error) {
	scopes := s.Namespaces
	if len(scopes) == 0 {
		scopes = []string{""} // all namespaces in one list call per kind
	}
	var out []workload
	for _, ns := range scopes {
		ws, err := listWorkloads(ctx, cs, ns)
		if err != nil {
			return nil, err
		}
		for _, w := range ws {
			if strings.EqualFold(strings.TrimSpace(w.Annotations[AnnotationEnabled]), "true") {
				out = append(out, w)
			}
		}
	}
	sortWorkloads(out)
	return out, nil
}

// discovered builds the catalog entry for an annotated workload.
func discovered(w workload, connID, cluster string) connector.Discovered {
	src := suggestedSource(w, connID, cluster)
	src.Origin = model.OriginDiscovered
	src.DiscoveryKey = cluster + "/" + w.Namespace + "/" + w.Kind + "/" + w.Name
	src.Labels = parseLabelList(w.Annotations[AnnotationLabels]).WithoutReserved().Merge(src.Labels)
	switch c := strings.TrimSpace(w.Annotations[AnnotationContainer]); c {
	case "":
	case "*":
		src.Config["all_containers"] = true
	default:
		src.Config["container"] = c
	}

	service := strings.TrimSpace(w.Annotations[AnnotationService])
	if service == "" {
		service = w.Labels["app.kubernetes.io/name"]
	}
	if service == "" {
		service = w.Name
	}
	svcLabels := model.Labels{}
	if v := w.Labels["app.kubernetes.io/part-of"]; v != "" {
		svcLabels["app.kubernetes.io/part-of"] = v
	}
	return connector.Discovered{Source: *src, ServiceName: service, ServiceLabels: svcLabels}
}

// parseLabelList parses "k=v,k2=v2". Malformed pairs and empty keys are ignored.
func parseLabelList(s string) model.Labels {
	out := model.Labels{}
	for _, pair := range strings.Split(s, ",") {
		k, v, ok := strings.Cut(pair, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			continue
		}
		out[k] = strings.TrimSpace(v)
	}
	return out
}
