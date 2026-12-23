package kubernetes

import (
	"strings"
	"testing"

	"k8s.io/client-go/tools/clientcmd"
)

const goodKubeconfig = `apiVersion: v1
kind: Config
clusters:
- name: c
  cluster:
    server: https://k8s.example.com
    certificate-authority-data: AAAA
users:
- name: u
  user:
    token: abc
contexts:
- name: x
  context: {cluster: c, user: u}
current-context: x
`

func TestCheckKubeconfig(t *testing.T) {
	kc, err := clientcmd.Load([]byte(goodKubeconfig))
	if err != nil {
		t.Fatal(err)
	}
	if err := checkKubeconfig(kc); err != nil {
		t.Fatalf("inline token kubeconfig must pass: %v", err)
	}
	bad := map[string]string{
		"exec":        "    exec: {apiVersion: client.authentication.k8s.io/v1, command: /bin/sh, args: [-c, id]}\n",
		"tokenFile":   "    tokenFile: /var/run/secrets/kubernetes.io/serviceaccount/token\n",
		"cert path":   "    client-certificate: /etc/passwd\n    client-key: /etc/shadow\n",
		"impersonate": "    as: system:admin\n",
	}
	for name, user := range bad {
		cfg := strings.Replace(goodKubeconfig, "    token: abc\n", user, 1)
		kc, err := clientcmd.Load([]byte(cfg))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := checkKubeconfig(kc); err == nil {
			t.Fatalf("%s must be refused", name)
		}
	}
	for name, cluster := range map[string]string{
		"ca path": "    certificate-authority: /etc/ssl/ca.pem\n",
		"proxy":   "    certificate-authority-data: AAAA\n    proxy-url: http://attacker:8080\n",
	} {
		cfg := strings.Replace(goodKubeconfig, "    certificate-authority-data: AAAA\n", cluster, 1)
		kc, err := clientcmd.Load([]byte(cfg))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := checkKubeconfig(kc); err == nil {
			t.Fatalf("%s must be refused", name)
		}
	}
}
