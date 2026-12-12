//go:build nok8s

package agent

import (
	"fmt"
	"os"
	"strings"
)

// PodNamespace returns POD_NAMESPACE or the ServiceAccount namespace file.
func PodNamespace() string {
	if ns := os.Getenv("POD_NAMESPACE"); ns != "" {
		return ns
	}
	if b, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/namespace"); err == nil {
		return strings.TrimSpace(string(b))
	}
	return ""
}

func newSecretStore(name string) (StateStore, error) {
	return nil, fmt.Errorf("state_secret %q: this agent was built without Kubernetes support (nok8s)", name)
}
