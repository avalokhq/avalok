package kubernetes

import (
	"context"
	"fmt"
	"sort"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8s "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/pager"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
)

// Explore implements connector.Explorer. Path "" lists namespaces; "<ns>" lists its workloads.
func (f *Factory) Explore(ctx context.Context, conn *model.Connection, path string) ([]connector.ExploreItem, error) {
	path = strings.Trim(path, "/")
	ctx, cancel := context.WithTimeout(ctx, 2*callTimeout)
	defer cancel()
	var items []connector.ExploreItem
	err := withCluster(ctx, conn, func(cs k8s.Interface, c *cluster) error {
		if path == "" {
			names, err := namespaces(ctx, cs, c.settings)
			if err != nil {
				return err
			}
			for _, ns := range names {
				items = append(items, connector.ExploreItem{Name: ns, Path: ns, Type: "namespace"})
			}
			return nil
		}
		ns := path
		if i := strings.IndexByte(ns, '/'); i >= 0 {
			ns = ns[:i]
		}
		if !c.settings.allowed(ns) {
			return fmt.Errorf("namespace %q is not in the connection's namespace allow-list: %w", ns, connector.ErrNotFound)
		}
		ws, err := listWorkloads(ctx, cs, ns)
		if err != nil {
			return err
		}
		sortWorkloads(ws)
		for _, w := range ws {
			st := w.Status
			items = append(items, connector.ExploreItem{
				Name:      w.Name,
				Path:      ns + "/" + w.Kind + "/" + w.Name,
				Type:      w.Kind,
				Leaf:      true,
				Labels:    recommendedLabels(w.Labels),
				Status:    &st,
				Suggested: suggestedSource(w, conn.ID, c.label),
			})
		}
		return nil
	})
	return items, err
}

// namespaces lists namespaces visible through the connection: the allow-list when set (only
// those that exist, if the credentials may list namespaces), else every namespace.
func namespaces(ctx context.Context, cs k8s.Interface, s settings) ([]string, error) {
	var all []string
	p := pager.New(func(ctx context.Context, o metav1.ListOptions) (runtime.Object, error) {
		return cs.CoreV1().Namespaces().List(ctx, o)
	})
	err := p.EachListItem(ctx, metav1.ListOptions{}, func(obj runtime.Object) error {
		all = append(all, obj.(*corev1.Namespace).Name)
		return nil
	})
	if len(s.Namespaces) > 0 {
		if err != nil {
			// Namespace-scoped credentials often cannot list namespaces; trust the allow-list.
			return append([]string(nil), s.Namespaces...), nil
		}
		var out []string
		for _, ns := range all {
			if s.allowed(ns) {
				out = append(out, ns)
			}
		}
		return out, nil
	}
	if err != nil {
		return nil, fmt.Errorf("listing namespaces: %w", err)
	}
	sort.Strings(all)
	return all, nil
}

var kindOrder = map[string]int{KindDeployment: 0, KindStatefulSet: 1, KindDaemonSet: 2, KindCronJob: 3, KindJob: 4, KindPod: 5}

func sortWorkloads(ws []workload) {
	sort.Slice(ws, func(i, j int) bool {
		if ws[i].Namespace != ws[j].Namespace {
			return ws[i].Namespace < ws[j].Namespace
		}
		if kindOrder[ws[i].Kind] != kindOrder[ws[j].Kind] {
			return kindOrder[ws[i].Kind] < kindOrder[ws[j].Kind]
		}
		return ws[i].Name < ws[j].Name
	})
}
