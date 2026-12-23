// Package kubernetes is the connector for Kubernetes clusters (in-cluster, kubeconfig, EKS, AKS).
//
// Sources are workloads (k8s-workload). Tails follow the pod lifecycle through shared pod
// informers: pods join and leave while tailing and restarted containers are re-followed. One
// clientset and one informer per namespace are shared by every source of a connection, so a
// thousand sources on one cluster cost one set of watches, not a thousand.
package kubernetes

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/url"
	"strings"
	"sync"

	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
)

func init() {
	connector.Register(&Factory{})
}

// Connection modes.
const (
	ModeInCluster  = "in-cluster"
	ModeKubeconfig = "kubeconfig"
	ModeEKS        = "eks"
	ModeAKS        = "aks"
)

// Workload kinds accepted in the workload_kind source config.
const (
	KindDeployment  = "deployment"
	KindStatefulSet = "statefulset"
	KindDaemonSet   = "daemonset"
	KindJob         = "job"
	KindCronJob     = "cronjob"
	KindPod         = "pod"
)

var workloadKinds = []string{KindDeployment, KindStatefulSet, KindDaemonSet, KindJob, KindCronJob, KindPod}

// Annotations and labels read from workloads during discovery.
const (
	AnnotationEnabled   = "avalok.io/enabled"
	AnnotationService   = "avalok.io/service"
	AnnotationLabels    = "avalok.io/labels"
	AnnotationContainer = "avalok.io/container"
)

// defaultMaxStreams caps concurrent log follows per cluster to protect API servers and kubelets.
const defaultMaxStreams = 200

// Factory builds Kubernetes connectors. It also implements connector.Discoverer.
type Factory struct{}

var (
	_ connector.Factory    = (*Factory)(nil)
	_ connector.Discoverer = (*Factory)(nil)
)

// Kind implements connector.Factory.
func (f *Factory) Kind() model.ConnectionKind { return model.ConnKubernetes }

var (
	eksOrAKS     = map[string][]string{"mode": {ModeEKS, ModeAKS}}
	onlyEKS      = map[string][]string{"mode": {ModeEKS}}
	onlyAKS      = map[string][]string{"mode": {ModeAKS}}
	onlyKubecfg  = map[string][]string{"mode": {ModeKubeconfig}}
	connFields   = connectionFields()
	sourceFields = workloadFields()
)

func connectionFields() []connector.Field {
	return []connector.Field{
		{Key: "mode", Label: "Authentication", Type: connector.FieldSelect, Required: true, Default: ModeInCluster,
			Help: "How Avalok signs in to the cluster. Use in-cluster when Avalok runs inside the cluster it reads.",
			Options: []connector.Option{
				{Value: ModeInCluster, Label: "In-cluster service account", Help: "Uses the service account of the Avalok pod. Nothing to configure."},
				{Value: ModeKubeconfig, Label: "Kubeconfig", Help: "Paste a kubeconfig file. Use a dedicated service account token, not a personal login."},
				{Value: ModeEKS, Label: "Amazon EKS", Help: "Signs in with the pod's AWS identity (IRSA, EKS Pod Identity or instance role)."},
				{Value: ModeAKS, Label: "Azure AKS", Help: "Signs in with the pod's Azure identity (Workload Identity or managed identity)."},
			}},
		{Key: "kubeconfig", Label: "Kubeconfig", Type: connector.FieldTextarea, Required: true, Secret: true, ShowIf: onlyKubecfg,
			Placeholder: "apiVersion: v1\nkind: Config\n...",
			Help:        "The full kubeconfig file. It is stored encrypted. Exec plugins (aws, gcloud, kubelogin), file paths and proxies are refused: paste a service account token or client-certificate-data and client-key-data inline."},
		{Key: "context", Label: "Context", Type: connector.FieldText, ShowIf: onlyKubecfg,
			Help: "Which context of the kubeconfig to use. Leave empty for the file's current context."},
		{Key: "cluster_name", Label: "Cluster name", Type: connector.FieldText, Placeholder: "prod-eu-1",
			Help: "A short name for this cluster, used in the avalok.io/cluster label and in discovered source keys. For EKS it must be the EKS cluster name. Defaults to the connection name."},
		{Key: "region", Label: "AWS region", Type: connector.FieldText, Required: true, ShowIf: onlyEKS, Placeholder: "eu-west-1",
			Help: "The AWS region the EKS cluster runs in."},
		{Key: "role_arn", Label: "Role to assume", Type: connector.FieldText, ShowIf: onlyEKS, Placeholder: "arn:aws:iam::123456789012:role/avalok-reader",
			Help: "Optional. An IAM role Avalok assumes before talking to the cluster, for clusters in other accounts. The role needs an EKS access entry or aws-auth mapping."},
		{Key: "server", Label: "API server URL", Type: connector.FieldText, ShowIf: eksOrAKS, Placeholder: "https://my-cluster.hcp.westeurope.azmk8s.io:443",
			Help: "The cluster's API server address. Required for AKS. For EKS it is optional: Avalok looks it up with eks:DescribeCluster when empty."},
		{Key: "ca_data", Label: "Cluster CA certificate", Type: connector.FieldTextarea, ShowIf: eksOrAKS,
			Help: "The API server's CA certificate, PEM or base64 (certificate-authority-data in a kubeconfig). Required for AKS; for EKS it is looked up together with the server URL."},
		{Key: "client_id", Label: "Managed identity client ID", Type: connector.FieldText, ShowIf: onlyAKS,
			Help: "Optional. The client ID of the user-assigned managed identity or workload identity to use when the pod has several."},
		{Key: "namespaces", Label: "Namespaces", Type: connector.FieldList, Placeholder: "payments, checkout",
			Help: "Optional. Only these namespaces are visible to Avalok. Leave empty to allow all namespaces the credentials can read."},
		{Key: "discovery", Label: "Auto-discover workloads", Type: connector.FieldBool, Default: true,
			Help: "Adds workloads annotated avalok.io/enabled: \"true\" as sources automatically, and removes them when the annotation goes away."},
		{Key: "max_streams", Label: "Max concurrent log streams", Type: connector.FieldNumber, Default: defaultMaxStreams, Advanced: true,
			Help: "Upper bound on pod log follows Avalok keeps open against this cluster at once, to protect the API server and kubelets."},
	}
}

func workloadFields() []connector.Field {
	return []connector.Field{
		{Key: "namespace", Label: "Namespace", Type: connector.FieldText, Required: true, Placeholder: "default",
			Help: "The namespace the workload runs in."},
		{Key: "workload_kind", Label: "Workload type", Type: connector.FieldSelect, Default: KindDeployment,
			Help: "What kind of workload to follow. Avalok follows all of its pods, including new ones after a rollout or scale-up.",
			Options: []connector.Option{
				{Value: KindDeployment, Label: "Deployment"},
				{Value: KindStatefulSet, Label: "StatefulSet"},
				{Value: KindDaemonSet, Label: "DaemonSet"},
				{Value: KindJob, Label: "Job"},
				{Value: KindCronJob, Label: "CronJob", Help: "Follows the pods of every job the CronJob starts."},
				{Value: KindPod, Label: "Single pod", Help: "A pod without a controller. Its logs end when it is deleted."},
			}},
		{Key: "workload_name", Label: "Workload name", Type: connector.FieldText, Placeholder: "checkout-api",
			Help: "The name of the workload. Leave empty and set a label selector instead to follow any pods by label."},
		{Key: "selector", Label: "Label selector", Type: connector.FieldText, Placeholder: "app.kubernetes.io/name=checkout,tier!=canary", Advanced: true,
			Help: "Follows every pod matching these labels, instead of a named workload. Uses kubectl's selector syntax."},
		{Key: "container", Label: "Container", Type: connector.FieldText,
			Help: "Which container to read. Leave empty for the pod's default container (the kubectl.kubernetes.io/default-container annotation, else the first one)."},
		{Key: "all_containers", Label: "All containers", Type: connector.FieldBool,
			Help: "Reads every container of each pod, including init and sidecar containers. Lines are tagged pod/container."},
	}
}

// Schema implements connector.Factory.
func (f *Factory) Schema() connector.KindSchema {
	return connector.KindSchema{
		Kind:        model.ConnKubernetes,
		DisplayName: "Kubernetes",
		Description: "Live pod logs from any cluster: the one Avalok runs in, EKS, AKS or a kubeconfig.",
		Category:    "kubernetes",
		DocsPath:    "/docs/sources/kubernetes/",
		Fields:      connFields,
		Sources: []connector.SourceSchema{{
			Kind:        model.SourceK8sWorkload,
			DisplayName: "Workload",
			Description: "Follows the logs of every pod of a Deployment, StatefulSet, DaemonSet, Job, CronJob or pod.",
			Fields:      sourceFields,
		}},
	}
}

// settings are the parsed connection config.
type settings struct {
	Mode        string
	Kubeconfig  string
	Context     string
	ClusterName string // label value; for EKS also the cluster name
	Region      string
	RoleARN     string
	Server      string
	CAData      string
	ClientID    string
	Namespaces  []string
	Discovery   bool
	MaxStreams  int
}

func parseSettings(conn *model.Connection) settings {
	cfg := conn.Config
	s := settings{
		Mode:        connector.ConfigString(cfg, "mode"),
		Context:     strings.TrimSpace(connector.ConfigString(cfg, "context")),
		ClusterName: strings.TrimSpace(connector.ConfigString(cfg, "cluster_name")),
		Region:      strings.TrimSpace(connector.ConfigString(cfg, "region")),
		RoleARN:     strings.TrimSpace(connector.ConfigString(cfg, "role_arn")),
		Server:      strings.TrimSpace(connector.ConfigString(cfg, "server")),
		CAData:      strings.TrimSpace(connector.ConfigString(cfg, "ca_data")),
		ClientID:    strings.TrimSpace(connector.ConfigString(cfg, "client_id")),
		Namespaces:  configList(cfg, "namespaces"),
		Discovery:   true,
		MaxStreams:  connector.ConfigInt(cfg, "max_streams", defaultMaxStreams),
	}
	if s.Mode == "" {
		s.Mode = ModeInCluster
	}
	if _, ok := cfg["discovery"]; ok {
		s.Discovery = connector.ConfigBool(cfg, "discovery")
	}
	if s.MaxStreams <= 0 {
		s.MaxStreams = defaultMaxStreams
	}
	if conn.Secret != nil {
		s.Kubeconfig = conn.Secret["kubeconfig"]
	}
	return s
}

// clusterLabel is the avalok.io/cluster value for a connection.
func (s settings) clusterLabel(conn *model.Connection) string {
	if s.ClusterName != "" {
		return s.ClusterName
	}
	return conn.Name
}

// allowed reports whether ns is in the namespace allow-list (an empty list allows all).
func (s settings) allowed(ns string) bool {
	if len(s.Namespaces) == 0 {
		return true
	}
	for _, n := range s.Namespaces {
		if n == ns {
			return true
		}
	}
	return false
}

// configList reads a list config value given as a JSON array or a comma/newline separated string.
func configList(cfg map[string]any, key string) []string {
	var raw []string
	switch t := cfg[key].(type) {
	case []string:
		raw = t
	case []any:
		for _, v := range t {
			raw = append(raw, fmt.Sprint(v))
		}
	case string:
		raw = strings.FieldsFunc(t, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' })
	}
	out := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, v := range raw {
		v = strings.TrimSpace(v)
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// decodeCA accepts a PEM certificate or base64-encoded PEM (kubeconfig certificate-authority-data).
func decodeCA(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	if strings.HasPrefix(s, "-----BEGIN") {
		return []byte(s), nil
	}
	b, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(s), ""))
	if err != nil {
		return nil, fmt.Errorf("not PEM or base64: %w", err)
	}
	if !strings.Contains(string(b), "-----BEGIN") {
		return nil, fmt.Errorf("decoded value is not a PEM certificate")
	}
	return b, nil
}

// ValidateConnection implements connector.Factory.
func (f *Factory) ValidateConnection(conn *model.Connection) error {
	if err := connector.RequireFields(connFields, conn.Config, conn.Secret, conn.SecretKeys); err != nil {
		return err
	}
	s := parseSettings(conn)
	errs := map[string]string{}
	switch s.Mode {
	case ModeInCluster:
	case ModeKubeconfig:
		if s.Kubeconfig != "" {
			kc, err := clientcmd.Load([]byte(s.Kubeconfig))
			if err != nil {
				errs["kubeconfig"] = "not a valid kubeconfig: " + err.Error()
			} else if err := checkKubeconfig(kc); err != nil {
				errs["kubeconfig"] = err.Error()
			} else if s.Context != "" {
				if _, ok := kc.Contexts[s.Context]; !ok {
					errs["context"] = fmt.Sprintf("context %q is not in the kubeconfig", s.Context)
				}
			} else if kc.CurrentContext == "" && len(kc.Contexts) != 1 {
				errs["context"] = "the kubeconfig has no current context; name the context to use"
			}
		}
	case ModeEKS:
		if s.ClusterName == "" {
			errs["cluster_name"] = "Cluster name is required for EKS"
		}
		if s.RoleARN != "" && !strings.HasPrefix(s.RoleARN, "arn:") {
			errs["role_arn"] = "must be an IAM role ARN (arn:aws:iam::<account>:role/<name>)"
		}
		if (s.Server == "") != (s.CAData == "") {
			errs["server"] = "set both the API server URL and the CA certificate, or neither to look them up"
		}
	case ModeAKS:
		if s.Server == "" {
			errs["server"] = "API server URL is required for AKS"
		}
		if s.CAData == "" {
			errs["ca_data"] = "Cluster CA certificate is required for AKS"
		}
	default:
		errs["mode"] = fmt.Sprintf("unknown mode %q", s.Mode)
	}
	if s.Server != "" && errs["server"] == "" {
		if u, err := url.Parse(s.Server); err != nil || u.Scheme != "https" || u.Host == "" {
			errs["server"] = "must be an https:// URL"
		}
	}
	if s.CAData != "" {
		if _, err := decodeCA(s.CAData); err != nil {
			errs["ca_data"] = err.Error()
		}
	}
	for _, ns := range s.Namespaces {
		if msgs := validation.IsDNS1123Label(ns); len(msgs) > 0 {
			errs["namespaces"] = fmt.Sprintf("%q is not a valid namespace name", ns)
			break
		}
	}
	if n, ok := conn.Config["max_streams"]; ok && n != nil && connector.ConfigInt(conn.Config, "max_streams", -1) <= 0 {
		errs["max_streams"] = "must be a positive number"
	}
	if len(errs) > 0 {
		return &connector.ValidationError{Fields: errs}
	}
	return nil
}

// workloadRef is a parsed k8s-workload source config.
type workloadRef struct {
	Namespace     string
	Kind          string
	Name          string
	Selector      string
	Container     string
	AllContainers bool
}

func parseWorkload(cfg map[string]any) workloadRef {
	w := workloadRef{
		Namespace:     strings.TrimSpace(connector.ConfigString(cfg, "namespace")),
		Kind:          strings.ToLower(strings.TrimSpace(connector.ConfigString(cfg, "workload_kind"))),
		Name:          strings.TrimSpace(connector.ConfigString(cfg, "workload_name")),
		Selector:      strings.TrimSpace(connector.ConfigString(cfg, "selector")),
		Container:     strings.TrimSpace(connector.ConfigString(cfg, "container")),
		AllContainers: connector.ConfigBool(cfg, "all_containers"),
	}
	if w.Kind == "" && w.Name != "" {
		w.Kind = KindDeployment
	}
	return w
}

// String names the workload for messages ("deployment payments/api").
func (w workloadRef) String() string {
	if w.Name == "" {
		return fmt.Sprintf("pods in %s matching %q", w.Namespace, w.Selector)
	}
	return fmt.Sprintf("%s %s/%s", w.Kind, w.Namespace, w.Name)
}

// ValidateSource implements connector.Factory.
func (f *Factory) ValidateSource(src *model.Source) error {
	if src.Kind != model.SourceK8sWorkload {
		return connector.Invalid("kind", fmt.Sprintf("Kubernetes connections only support %s sources", model.SourceK8sWorkload))
	}
	if err := connector.RequireFields(sourceFields, src.Config, nil, nil); err != nil {
		return err
	}
	w := parseWorkload(src.Config)
	errs := map[string]string{}
	if msgs := validation.IsDNS1123Label(w.Namespace); len(msgs) > 0 {
		errs["namespace"] = "not a valid namespace name"
	}
	switch {
	case w.Name == "" && w.Selector == "":
		errs["workload_name"] = "set a workload name or a label selector"
	case w.Name != "" && w.Selector != "":
		errs["selector"] = "set either a workload name or a label selector, not both"
	case w.Name != "":
		if !contains(workloadKinds, w.Kind) {
			errs["workload_kind"] = fmt.Sprintf("must be one of %s", strings.Join(workloadKinds, ", "))
		}
		if msgs := validation.IsDNS1123Subdomain(w.Name); len(msgs) > 0 {
			errs["workload_name"] = "not a valid Kubernetes object name"
		}
	default:
		if _, err := labels.Parse(w.Selector); err != nil {
			errs["selector"] = "invalid label selector: " + err.Error()
		}
	}
	if w.Container != "" {
		if msgs := validation.IsDNS1123Label(w.Container); len(msgs) > 0 {
			errs["container"] = "not a valid container name"
		}
	}
	if len(errs) > 0 {
		return &connector.ValidationError{Fields: errs}
	}
	return nil
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// New implements connector.Factory. It does no network I/O; the shared cluster client is built
// on first use.
func (f *Factory) New(src connector.Source) (connector.Connector, error) {
	if src.Connection == nil || src.Source == nil {
		return nil, fmt.Errorf("kubernetes: connection and source are required")
	}
	if err := f.ValidateSource(src.Source); err != nil {
		return nil, err
	}
	w := parseWorkload(src.Source.Config)
	c := acquire(src.Connection)
	if !c.settings.allowed(w.Namespace) {
		release(c)
		return nil, fmt.Errorf("namespace %q is not in the connection's namespace allow-list", w.Namespace)
	}
	return &workloadConnector{cluster: c, ref: w}, nil
}

// workloadConnector is the connector for one k8s-workload source.
type workloadConnector struct {
	cluster *cluster
	ref     workloadRef
	once    sync.Once
}

// Browser implements connector.Connector; workloads are not browsable.
func (w *workloadConnector) Browser() connector.Browser { return nil }

// Close releases the shared cluster client. Safe to call more than once.
func (w *workloadConnector) Close() error {
	w.once.Do(func() { release(w.cluster) })
	return nil
}

// Check implements connector.Checker.
func (w *workloadConnector) Check(ctx context.Context) model.Status {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	cs, err := w.cluster.client(ctx)
	if err != nil {
		return status(model.HealthDown, "cannot connect to the cluster: "+err.Error())
	}
	return checkWorkload(ctx, cs, w.ref)
}
