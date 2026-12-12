package kubernetes

import (
	"context"
	"fmt"
	"strings"

	authnv1 "k8s.io/api/authentication/v1"
	authzv1 "k8s.io/api/authorization/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8s "k8s.io/client-go/kubernetes"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
)

// Test implements connector.ConnectionTester. It never uses the shared cache, so unsaved edits
// are tested as entered.
func (f *Factory) Test(ctx context.Context, conn *model.Connection) []connector.TestStep {
	ctx, cancel := context.WithTimeout(ctx, 2*callTimeout)
	defer cancel()
	s := parseSettings(conn)
	var steps []connector.TestStep
	fail := func(name, msg, hint string) []connector.TestStep {
		return append(steps, connector.TestStep{Name: name, Message: msg, Hint: hint})
	}

	// 1. Credentials.
	const credStep = "Resolved credentials"
	var arn string
	if s.Mode == ModeEKS {
		// Resolve the AWS identity first so a DescribeCluster failure is not mistaken for it.
		auth, err := newEKSAuth(ctx, s)
		if err != nil {
			return fail(credStep, err.Error(), credentialHint(s))
		}
		if arn, err = auth.callerARN(ctx); err != nil {
			return fail(credStep, "sts:GetCallerIdentity failed: "+err.Error(), credentialHint(s))
		}
	}
	cfg, info, err := buildConfig(ctx, s)
	if err != nil {
		return fail(credStep, err.Error(), credentialHint(s))
	}
	credMsg := info.Identity
	if arn != "" {
		credMsg = "AWS identity " + arn
	}
	steps = append(steps, connector.TestStep{Name: credStep, OK: true, Message: credMsg + " for " + info.Server})
	cs, err := k8s.NewForConfig(cfg)
	if err != nil {
		return fail("API server reachable", err.Error(), "Check the API server URL.")
	}

	// 2. Reachability and identity.
	const reachStep = "API server reachable"
	ver, err := cs.Discovery().ServerVersion()
	if err != nil {
		return fail(reachStep, err.Error(), reachHint(s, err))
	}
	reachMsg := "Kubernetes " + ver.GitVersion
	if r, err := cs.AuthenticationV1().SelfSubjectReviews().Create(ctx, &authnv1.SelfSubjectReview{}, metav1.CreateOptions{}); err == nil {
		reachMsg += ", signed in as " + r.Status.UserInfo.Username
	}
	steps = append(steps, connector.TestStep{Name: reachStep, OK: true, Message: reachMsg})

	// 3. Namespaces.
	const nsStep = "Listed namespaces"
	names, nsErr := namespaces(ctx, cs, s)
	switch {
	case nsErr != nil:
		return fail(nsStep, nsErr.Error(), "Grant list on namespaces, or set a namespace allow-list for namespace-scoped access.")
	case len(names) == 0 && len(s.Namespaces) > 0:
		return fail(nsStep, "none of the allowed namespaces exist", "Check the spelling of the namespaces in the allow-list.")
	default:
		steps = append(steps, connector.TestStep{Name: nsStep, OK: true, Message: fmt.Sprintf("%d namespaces visible", len(names))})
	}

	// 4. Pod and log permissions, checked per allowed namespace (or cluster-wide).
	const permStep = "Can read pods and logs"
	scopes := s.Namespaces
	if len(scopes) == 0 {
		scopes = []string{""}
	}
	var missing []string
	for _, ns := range scopes {
		for _, a := range []authzv1.ResourceAttributes{
			{Namespace: ns, Verb: "list", Resource: "pods"},
			{Namespace: ns, Verb: "watch", Resource: "pods"},
			{Namespace: ns, Verb: "get", Resource: "pods", Subresource: "log"},
		} {
			r, err := cs.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authzv1.SelfSubjectAccessReview{
				Spec: authzv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &a},
			}, metav1.CreateOptions{})
			if err != nil {
				return fail(permStep, "access review failed: "+err.Error(), "Avalok needs create on selfsubjectaccessreviews (granted to every user by default).")
			}
			if !r.Status.Allowed {
				missing = append(missing, describeAttr(a))
			}
		}
	}
	if len(missing) > 0 {
		return fail(permStep, "missing: "+strings.Join(missing, "; "),
			"Bind Avalok's identity to a role with get/list/watch on pods and get on pods/log (see the Helm chart's ClusterRole).")
	}
	where := "all namespaces"
	if len(s.Namespaces) > 0 {
		where = strings.Join(s.Namespaces, ", ")
	}
	steps = append(steps, connector.TestStep{Name: permStep, OK: true, Message: "list/watch pods and read logs in " + where})

	// 5. Discovery.
	const discStep = "Discovery"
	if !s.Discovery {
		return append(steps, connector.TestStep{Name: discStep, OK: true, Message: "disabled"})
	}
	ws, err := annotatedWorkloads(ctx, cs, s)
	if err != nil {
		return append(steps, connector.TestStep{Name: discStep, Warning: true, OK: true, Message: "could not list workloads: " + err.Error(),
			Hint: "Grant list on deployments, statefulsets, daemonsets (apps) and jobs, cronjobs (batch) to discover annotated workloads."})
	}
	msg := fmt.Sprintf("%d workloads annotated %s: \"true\"", len(ws), AnnotationEnabled)
	step := connector.TestStep{Name: discStep, OK: true, Message: msg}
	if len(ws) == 0 {
		step.Hint = "Annotate a workload with avalok.io/enabled: \"true\" to add it automatically, or add sources by hand."
	}
	return append(steps, step)
}

func describeAttr(a authzv1.ResourceAttributes) string {
	res := a.Resource
	if a.Subresource != "" {
		res += "/" + a.Subresource
	}
	where := "cluster-wide"
	if a.Namespace != "" {
		where = "in " + a.Namespace
	}
	return a.Verb + " " + res + " " + where
}

func credentialHint(s settings) string {
	switch s.Mode {
	case ModeInCluster:
		return "In-cluster mode only works when Avalok runs inside the cluster with a mounted service account token (automountServiceAccountToken: true)."
	case ModeKubeconfig:
		return "Check the kubeconfig and context. Exec plugins (aws, gcloud, kubelogin) are not available inside Avalok; use a service account token or client certificate."
	case ModeEKS:
		return "Give the Avalok pod an AWS identity (IRSA or EKS Pod Identity) allowed to call eks:DescribeCluster (unless server and CA are set) and, with a role ARN, sts:AssumeRole on that role."
	case ModeAKS:
		return "Enable Workload Identity on the Avalok service account (azure.workload.identity/client-id annotation and pod label) or assign a managed identity, and check the CA certificate."
	}
	return "Choose a supported authentication mode."
}

func reachHint(s settings, err error) string {
	switch {
	case apierrors.IsUnauthorized(err):
		switch s.Mode {
		case ModeEKS:
			return "The cluster rejected the AWS identity. Add an EKS access entry (or aws-auth mapping) for it."
		case ModeAKS:
			return "The cluster rejected the Azure identity. Use an AKS cluster with Microsoft Entra ID integration and grant the identity access (Azure RBAC or a ClusterRoleBinding)."
		}
		return "The cluster rejected the credentials. Check that the token or certificate is still valid."
	case apierrors.IsForbidden(err):
		return "The identity is authenticated but may not read the API server version; check its RBAC bindings."
	case strings.Contains(err.Error(), "x509"):
		return "TLS verification failed. Check the cluster CA certificate."
	}
	return "Check the API server URL and that Avalok's network can reach it (private endpoints, firewalls, proxies)."
}
