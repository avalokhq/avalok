package kubernetes

import (
	"fmt"
	"sort"
	"strings"

	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// checkKubeconfig refuses kubeconfig features that would make Avalok run programs or read
// files on its own host: exec and auth-provider plugins, token/certificate/CA file paths,
// impersonation and proxies. Credentials must be inline (token, *-data fields).
func checkKubeconfig(kc *clientcmdapi.Config) error {
	var bad []string
	for name, u := range kc.AuthInfos {
		if u == nil {
			continue
		}
		add := func(what string) { bad = append(bad, fmt.Sprintf("user %q: %s", name, what)) }
		if u.Exec != nil {
			add("exec plugins are not allowed")
		}
		if u.AuthProvider != nil {
			add("auth-provider plugins are not allowed")
		}
		if u.TokenFile != "" {
			add("tokenFile is not allowed; paste the token")
		}
		if u.ClientCertificate != "" || u.ClientKey != "" {
			add("client-certificate/client-key file paths are not allowed; use client-certificate-data and client-key-data")
		}
		if u.Impersonate != "" || u.ImpersonateUID != "" || len(u.ImpersonateGroups) > 0 || len(u.ImpersonateUserExtra) > 0 {
			add("impersonation is not allowed")
		}
		if u.Username != "" || u.Password != "" {
			add("basic auth is not allowed; use a token or client certificate")
		}
	}
	for name, c := range kc.Clusters {
		if c == nil {
			continue
		}
		if c.CertificateAuthority != "" {
			bad = append(bad, fmt.Sprintf("cluster %q: certificate-authority file paths are not allowed; use certificate-authority-data", name))
		}
		if c.ProxyURL != "" {
			bad = append(bad, fmt.Sprintf("cluster %q: proxy-url is not allowed", name))
		}
		if !strings.HasPrefix(c.Server, "https://") {
			bad = append(bad, fmt.Sprintf("cluster %q: the server must be an https:// URL", name))
		}
	}
	if len(bad) == 0 {
		return nil
	}
	sort.Strings(bad)
	return fmt.Errorf("%s", strings.Join(bad, "; "))
}
