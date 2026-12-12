//go:build !nok8s

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

const (
	stateSecretKey = "state.json"
	saNamespace    = "/var/run/secrets/kubernetes.io/serviceaccount/namespace"
)

// secretStore keeps the state in a Kubernetes Secret (cluster mode), so the agent's identity
// survives pod restarts without a volume. RBAC: get/create/update on that Secret.
type secretStore struct {
	name, namespace string
	client          kubernetes.Interface
}

// PodNamespace returns POD_NAMESPACE or the ServiceAccount namespace file.
func PodNamespace() string {
	if ns := os.Getenv("POD_NAMESPACE"); ns != "" {
		return ns
	}
	if b, err := os.ReadFile(saNamespace); err == nil {
		return strings.TrimSpace(string(b))
	}
	return ""
}

func newSecretStore(name string) (StateStore, error) {
	ns := PodNamespace()
	if ns == "" {
		return nil, fmt.Errorf("state_secret: cannot determine the namespace (set POD_NAMESPACE)")
	}
	rc, err := rest.InClusterConfig()
	if err != nil {
		return nil, fmt.Errorf("state_secret: not running in a cluster: %w", err)
	}
	cs, err := kubernetes.NewForConfig(rc)
	if err != nil {
		return nil, err
	}
	return &secretStore{name: name, namespace: ns, client: cs}, nil
}

func (s *secretStore) Describe() string { return "secret " + s.namespace + "/" + s.name }

func (s *secretStore) Load(ctx context.Context) (*State, error) {
	sec, err := s.client.CoreV1().Secrets(s.namespace).Get(ctx, s.name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", s.Describe(), err)
	}
	b := sec.Data[stateSecretKey]
	if len(b) == 0 {
		return nil, nil
	}
	var st State
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, fmt.Errorf("%s is corrupt: %w", s.Describe(), err)
	}
	return &st, nil
}

func (s *secretStore) Save(ctx context.Context, st *State) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	api := s.client.CoreV1().Secrets(s.namespace)
	sec, err := api.Get(ctx, s.name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = api.Create(ctx, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      s.name,
				Namespace: s.namespace,
				Labels:    map[string]string{"app.kubernetes.io/name": "avalok-agent"},
			},
			Type: corev1.SecretTypeOpaque,
			Data: map[string][]byte{stateSecretKey: b},
		}, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	if sec.Data == nil {
		sec.Data = map[string][]byte{}
	}
	sec.Data[stateSecretKey] = b
	_, err = api.Update(ctx, sec, metav1.UpdateOptions{})
	return err
}
