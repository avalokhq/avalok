package kubernetes

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
)

func TestParseLine(t *testing.T) {
	ts, text, ok := parseLine([]byte("2024-05-01T10:00:00.123456789Z hello world"))
	if !ok || text != "hello world" || ts.Nanosecond() != 123456789 {
		t.Fatalf("got %v %q %v", ts, text, ok)
	}
	if _, text, ok := parseLine([]byte("2024-05-01T10:00:00Z")); !ok || text != "" {
		t.Fatalf("empty message: %q %v", text, ok)
	}
	if _, text, ok := parseLine([]byte("no timestamp here")); ok || text != "no timestamp here" {
		t.Fatalf("undated: %q %v", text, ok)
	}
}

func TestReadLineTruncatesLongLines(t *testing.T) {
	long := strings.Repeat("x", 100)
	br := bufio.NewReaderSize(strings.NewReader(long+"\r\nshort"), 16)
	got, err := readLine(br, 40)
	if err != nil || len(got) != 40 {
		t.Fatalf("first line: len %d err %v", len(got), err)
	}
	got, err = readLine(br, 40)
	if !errors.Is(err, io.EOF) || string(got) != "short" {
		t.Fatalf("second line: %q %v", got, err)
	}
}

func TestConfigListAndLabels(t *testing.T) {
	cfg := map[string]any{"a": "x, y\nz,,x", "b": []any{"p", " q "}}
	if got := configList(cfg, "a"); strings.Join(got, "|") != "x|y|z" {
		t.Fatalf("string list: %v", got)
	}
	if got := configList(cfg, "b"); strings.Join(got, "|") != "p|q" {
		t.Fatalf("array list: %v", got)
	}
	l := parseLabelList("team=payments, tier = web ,bad,=x")
	if len(l) != 2 || l["team"] != "payments" || l["tier"] != "web" {
		t.Fatalf("labels: %v", l)
	}
}

func TestOwnedByCronJob(t *testing.T) {
	pod := func(job string) *corev1.Pod {
		return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{OwnerReferences: []metav1.OwnerReference{{Kind: "Job", Name: job}}}}
	}
	if !ownedByCronJob(pod("backup-28500000"), "backup") {
		t.Fatal("expected match")
	}
	if ownedByCronJob(pod("backup-full-28500000"), "backup") || ownedByCronJob(pod("backup-"), "backup") {
		t.Fatal("unexpected match")
	}
}

func TestContainerNames(t *testing.T) {
	p := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{defaultContainer: "app"}},
		Spec: corev1.PodSpec{
			InitContainers: []corev1.Container{{Name: "init"}},
			Containers:     []corev1.Container{{Name: "proxy"}, {Name: "app"}},
		},
	}
	if got := containerNames(p, workloadRef{}); len(got) != 1 || got[0] != "app" {
		t.Fatalf("default: %v", got)
	}
	if got := containerNames(p, workloadRef{AllContainers: true}); len(got) != 3 {
		t.Fatalf("all: %v", got)
	}
	if got := containerNames(p, workloadRef{Container: "missing"}); len(got) != 0 {
		t.Fatalf("missing: %v", got)
	}
}

func TestValidateConnection(t *testing.T) {
	f := &Factory{}
	cases := []struct {
		name string
		cfg  map[string]any
		keys []string
	}{
		{"in-cluster ok", map[string]any{"mode": ModeInCluster}, nil},
		{"eks needs cluster and region", map[string]any{"mode": ModeEKS}, []string{"region"}},
		{"eks cluster name", map[string]any{"mode": ModeEKS, "region": "eu-west-1"}, []string{"cluster_name"}},
		{"aks needs server and ca", map[string]any{"mode": ModeAKS}, []string{"server", "ca_data"}},
		{"bad namespace", map[string]any{"mode": ModeInCluster, "namespaces": "Bad_NS"}, []string{"namespaces"}},
		{"unknown mode", map[string]any{"mode": "gke"}, []string{"mode"}},
	}
	for _, c := range cases {
		err := f.ValidateConnection(&model.Connection{Config: c.cfg})
		var ve *connector.ValidationError
		if len(c.keys) == 0 {
			if err != nil {
				t.Errorf("%s: unexpected error %v", c.name, err)
			}
			continue
		}
		if !errors.As(err, &ve) {
			t.Errorf("%s: want ValidationError, got %v", c.name, err)
			continue
		}
		for _, k := range c.keys {
			if ve.Fields[k] == "" {
				t.Errorf("%s: missing error for %s in %v", c.name, k, ve.Fields)
			}
		}
	}
}

func TestValidateSource(t *testing.T) {
	f := &Factory{}
	ok := &model.Source{Kind: model.SourceK8sWorkload, Config: map[string]any{"namespace": "shop", "workload_kind": "deployment", "workload_name": "api"}}
	if err := f.ValidateSource(ok); err != nil {
		t.Fatal(err)
	}
	sel := &model.Source{Kind: model.SourceK8sWorkload, Config: map[string]any{"namespace": "shop", "selector": "app in (a,b)"}}
	if err := f.ValidateSource(sel); err != nil {
		t.Fatal(err)
	}
	bad := &model.Source{Kind: model.SourceK8sWorkload, Config: map[string]any{"namespace": "shop"}}
	if err := f.ValidateSource(bad); err == nil {
		t.Fatal("want error without name or selector")
	}
}

func TestDiscover(t *testing.T) {
	two := int32(2)
	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name: "checkout-api", Namespace: "shop",
			Labels:      map[string]string{"app.kubernetes.io/name": "checkout", "app.kubernetes.io/part-of": "store"},
			Annotations: map[string]string{AnnotationEnabled: "true", AnnotationLabels: "team=payments", AnnotationContainer: "app"},
		},
		Spec:   appsv1.DeploymentSpec{Replicas: &two, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "checkout"}}},
		Status: appsv1.DeploymentStatus{ReadyReplicas: 1},
	}
	other := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "quiet", Namespace: "shop"}}
	bare := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "debug", Namespace: "shop",
		Annotations: map[string]string{AnnotationEnabled: "true", AnnotationService: "toolbox"}}}
	cs := fake.NewSimpleClientset(dep, other, bare)

	ws, err := annotatedWorkloads(context.Background(), cs, settings{})
	if err != nil {
		t.Fatal(err)
	}
	if len(ws) != 2 {
		t.Fatalf("want 2 annotated workloads, got %d", len(ws))
	}
	d := discovered(ws[0], "conn1", "prod")
	if d.Source.DiscoveryKey != "prod/shop/deployment/checkout-api" || d.ServiceName != "checkout" {
		t.Fatalf("unexpected %+v", d)
	}
	if d.Source.Labels["team"] != "payments" || d.Source.Labels[model.LabelCluster] != "prod" || d.Source.Config["container"] != "app" {
		t.Fatalf("labels/config: %v %v", d.Source.Labels, d.Source.Config)
	}
	if ws[0].Status.Health != model.HealthDegraded {
		t.Fatalf("status: %+v", ws[0].Status)
	}
	if p := discovered(ws[1], "conn1", "prod"); p.ServiceName != "toolbox" || p.Source.Origin != model.OriginDiscovered {
		t.Fatalf("pod: %+v", p)
	}

	m, err := resolveMatcher(context.Background(), cs, workloadRef{Namespace: "shop", Kind: KindDeployment, Name: "checkout-api"})
	if err != nil {
		t.Fatal(err)
	}
	if !m.selector.Matches(labels.Set{"app": "checkout"}) {
		t.Fatal("selector does not match pod labels")
	}
	st := checkWorkload(context.Background(), cs, workloadRef{Namespace: "shop", Kind: KindDeployment, Name: "gone"})
	if st.Health != model.HealthDown || !st.Gone {
		t.Fatalf("missing workload must be gone: %+v", st)
	}
	if st := checkWorkload(context.Background(), cs, workloadRef{Namespace: "shop", Kind: KindDeployment, Name: "checkout-api"}); st.Gone {
		t.Fatalf("an existing workload is not gone: %+v", st)
	}
}

func TestGoneOnlyOnDefinitiveNotFound(t *testing.T) {
	gr := schema.GroupResource{Group: "apps", Resource: "deployments"}
	if !objectGone(apierrors.NewNotFound(gr, "api"), "api") {
		t.Fatal("not found for the named object is gone")
	}
	if objectGone(apierrors.NewNotFound(gr, ""), "api") {
		t.Fatal("a 404 without the object name (resource type not served) is not gone")
	}
	if objectGone(apierrors.NewForbidden(gr, "api", errors.New("rbac")), "api") || objectGone(errors.New("dial tcp: timeout"), "api") {
		t.Fatal("permission errors and outages are not gone")
	}

	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "shop"}}
	cs := fake.NewSimpleClientset(ns)
	ctx := context.Background()
	if st := checkWorkload(ctx, cs, workloadRef{Namespace: "shop", Selector: "app=x"}); st.Gone {
		t.Fatalf("no pods in an existing namespace (scaled to zero) is not gone: %+v", st)
	}
	if st := checkWorkload(ctx, cs, workloadRef{Namespace: "deleted", Selector: "app=x"}); !st.Gone {
		t.Fatalf("a deleted namespace is gone: %+v", st)
	}
}

func TestReplicaStatus(t *testing.T) {
	for _, c := range []struct {
		ready, desired int32
		want           model.Health
	}{{3, 3, model.HealthOK}, {1, 3, model.HealthDegraded}, {0, 3, model.HealthDown}, {0, 0, model.HealthDown}} {
		if got := replicaStatus(c.ready, c.desired).Health; got != c.want {
			t.Errorf("%d/%d: got %s want %s", c.ready, c.desired, got, c.want)
		}
	}
}
