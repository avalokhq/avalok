// Package azshared holds the Azure Storage account and authentication settings shared by the
// Azure Blob and Azure Files connectors.
package azshared

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
)

// Auth modes.
const (
	AuthDefault          = "default"
	AuthAccountKey       = "account_key"
	AuthSAS              = "sas_token"
	AuthConnectionString = "connection_string"
)

// DefaultEndpointSuffix is the public Azure cloud storage suffix.
const DefaultEndpointSuffix = "core.windows.net"

// StorageScope is the Entra ID scope for Azure Storage data-plane tokens.
const StorageScope = "https://storage.azure.com/.default"

// Fields returns the account and auth fields. service is "Blob" or "Files"; role is the RBAC
// role the identity needs, shown in help texts.
func Fields(service, role string) []connector.Field {
	return []connector.Field{
		{Key: "account_name", Label: "Storage account", Type: connector.FieldText, Required: true, Placeholder: "mylogsaccount",
			ShowIf: map[string][]string{"auth_mode": {AuthDefault, AuthAccountKey, AuthSAS}},
			Help:   "Name of the Azure Storage account (3-24 lowercase letters and digits), as shown in the Azure portal."},
		{Key: "auth_mode", Label: "Authentication", Type: connector.FieldSelect, Required: true, Default: AuthDefault,
			Help: "How Avalok signs in to the storage account. Prefer the Azure identity: no secrets to store or rotate.",
			Options: []connector.Option{
				{Value: AuthDefault, Label: "Azure identity (recommended)",
					Help: "Uses AKS Workload Identity, a VM/managed identity or AZURE_* environment variables. Assign the '" + role + "' role to that identity."},
				{Value: AuthAccountKey, Label: "Account key", Help: "One of the two storage account access keys. Grants full access to the account."},
				{Value: AuthSAS, Label: "SAS token", Help: "A shared access signature limited to read and list. Remember it expires."},
				{Value: AuthConnectionString, Label: "Connection string", Help: "A full connection string, e.g. copied from the portal's 'Access keys' page."},
			}},
		{Key: "client_id", Label: "Managed identity client ID", Type: connector.FieldText, Placeholder: "00000000-0000-0000-0000-000000000000",
			ShowIf: map[string][]string{"auth_mode": {AuthDefault}},
			Help: "Optional. Client ID of the user-assigned managed identity or Workload Identity app to use when the pod or VM " +
				"has more than one. Leave empty to use AZURE_CLIENT_ID or the only identity available."},
		{Key: "account_key", Label: "Account key", Type: connector.FieldPassword, Secret: true, Required: true,
			ShowIf: map[string][]string{"auth_mode": {AuthAccountKey}},
			Help:   "Storage account access key (Azure portal > Storage account > Security + networking > Access keys). Stored encrypted."},
		{Key: "sas_token", Label: "SAS token", Type: connector.FieldPassword, Secret: true, Required: true, Placeholder: "sv=2022-11-02&ss=" + strings.ToLower(service[:1]) + "&srt=sco&sp=rl&...",
			ShowIf: map[string][]string{"auth_mode": {AuthSAS}},
			Help:   "Account or container/share SAS with Read and List permissions, without the leading '?'. Stored encrypted."},
		{Key: "connection_string", Label: "Connection string", Type: connector.FieldPassword, Secret: true, Required: true,
			Placeholder: "DefaultEndpointsProtocol=https;AccountName=...;AccountKey=...;EndpointSuffix=core.windows.net",
			ShowIf:      map[string][]string{"auth_mode": {AuthConnectionString}},
			Help:        "Full storage connection string. It already contains the account name and endpoint. Stored encrypted."},
		{Key: "endpoint_suffix", Label: "Endpoint suffix", Type: connector.FieldText, Default: DefaultEndpointSuffix, Advanced: true,
			ShowIf: map[string][]string{"auth_mode": {AuthDefault, AuthAccountKey, AuthSAS}},
			Help: "Storage DNS suffix. Change it only for sovereign clouds: core.usgovcloudapi.net (US Government) or " +
				"core.chinacloudapi.cn (China)."},
	}
}

// Auth is the parsed account and credential configuration.
type Auth struct {
	Mode             string
	Account          string
	EndpointSuffix   string
	ClientID         string
	AccountKey       string
	SAS              string
	ConnectionString string
}

// Parse reads auth settings from a connection.
func Parse(conn *model.Connection) Auth {
	a := Auth{
		Mode:             connector.ConfigString(conn.Config, "auth_mode"),
		Account:          strings.TrimSpace(connector.ConfigString(conn.Config, "account_name")),
		EndpointSuffix:   strings.Trim(strings.TrimSpace(connector.ConfigString(conn.Config, "endpoint_suffix")), "."),
		ClientID:         strings.TrimSpace(connector.ConfigString(conn.Config, "client_id")),
		AccountKey:       strings.TrimSpace(conn.Secret["account_key"]),
		SAS:              strings.TrimPrefix(strings.TrimSpace(conn.Secret["sas_token"]), "?"),
		ConnectionString: strings.TrimSpace(conn.Secret["connection_string"]),
	}
	if a.Mode == "" {
		a.Mode = AuthDefault
	}
	if a.EndpointSuffix == "" {
		a.EndpointSuffix = DefaultEndpointSuffix
	}
	return a
}

// ServiceURL returns https://<account>.<service>.<suffix>/ for service "blob" or "file".
func (a Auth) ServiceURL(service string) string {
	return fmt.Sprintf("https://%s.%s.%s/", a.Account, service, a.EndpointSuffix)
}

// TokenCredential builds the Entra ID credential for AuthDefault. With a client ID it tries
// Workload Identity (when the federated token file is mounted) and then that managed identity;
// without one it uses DefaultAzureCredential.
func (a Auth) TokenCredential() (azcore.TokenCredential, error) {
	if a.ClientID == "" {
		return azidentity.NewDefaultAzureCredential(nil)
	}
	var chain []azcore.TokenCredential
	if os.Getenv("AZURE_FEDERATED_TOKEN_FILE") != "" {
		wi, err := azidentity.NewWorkloadIdentityCredential(&azidentity.WorkloadIdentityCredentialOptions{ClientID: a.ClientID})
		if err == nil {
			chain = append(chain, wi)
		}
	}
	mi, err := azidentity.NewManagedIdentityCredential(&azidentity.ManagedIdentityCredentialOptions{ID: azidentity.ClientID(a.ClientID)})
	if err != nil {
		return nil, err
	}
	chain = append(chain, mi)
	return azidentity.NewChainedTokenCredential(chain, nil)
}

var accountRe = regexp.MustCompile(`^[a-z0-9]{3,24}$`)

// Validate checks auth settings against fields.
func Validate(fields []connector.Field, conn *model.Connection) error {
	if err := connector.RequireFields(fields, conn.Config, conn.Secret, conn.SecretKeys); err != nil {
		return err
	}
	a := Parse(conn)
	var modeMsg, accountMsg, connMsg string
	switch a.Mode {
	case AuthDefault, AuthAccountKey, AuthSAS:
		if !accountRe.MatchString(a.Account) {
			accountMsg = "must be 3-24 lowercase letters and digits"
		}
	case AuthConnectionString:
		if a.ConnectionString != "" && !strings.Contains(a.ConnectionString, "=") {
			connMsg = "does not look like a connection string (expected Key=Value;Key=Value)"
		}
	default:
		modeMsg = "unknown authentication mode"
	}
	return connector.Invalid("auth_mode", modeMsg, "account_name", accountMsg, "connection_string", connMsg)
}

// StatusCode returns the HTTP status of an Azure SDK error, or 0.
func StatusCode(err error) int {
	var re *azcore.ResponseError
	if errors.As(err, &re) {
		return re.StatusCode
	}
	return 0
}

// ErrorCode returns the Azure Storage error code (e.g. "AuthorizationPermissionMismatch").
func ErrorCode(err error) string {
	var re *azcore.ResponseError
	if errors.As(err, &re) {
		return re.ErrorCode
	}
	return ""
}

// Describe turns an Azure Storage error into one sentence. role is the RBAC role to suggest.
func Describe(err error, role string) string {
	if err == nil {
		return ""
	}
	var authErr *azidentity.AuthenticationFailedError
	if errors.As(err, &authErr) || strings.Contains(err.Error(), "DefaultAzureCredential") || strings.Contains(err.Error(), "ManagedIdentityCredential") {
		return "could not get an Azure identity token: " + firstLine(err.Error())
	}
	code, status := ErrorCode(err), StatusCode(err)
	switch {
	case code == "AuthorizationPermissionMismatch" || code == "AuthorizationFailure" || (status == http.StatusForbidden && code == ""):
		return fmt.Sprintf("access denied (%s): assign the '%s' role to the identity on the storage account or container/share", nonEmpty(code, "403"), role)
	case code == "AuthenticationFailed":
		return "authentication failed: the account key or SAS token is wrong or expired"
	case code == "InvalidAuthenticationInfo" || code == "NoAuthenticationInformation":
		return "the storage account rejected the credentials (" + code + ")"
	case code == "ContainerNotFound" || code == "ShareNotFound":
		return "the container or share does not exist (" + code + ")"
	case code == "AccountIsDisabled":
		return "the storage account is disabled"
	case status != 0:
		return fmt.Sprintf("Azure Storage returned %d %s", status, code)
	}
	msg := firstLine(err.Error())
	if strings.Contains(msg, "no such host") {
		return "the storage account endpoint does not resolve: check the account name and endpoint suffix (" + msg + ")"
	}
	return msg
}

// TokenStep acquires a storage token to prove the Azure identity works.
func TokenStep(ctx context.Context, cred azcore.TokenCredential, role string) connector.TestStep {
	step := connector.TestStep{Name: "Got an Azure identity token"}
	if _, err := cred.GetToken(ctx, policy.TokenRequestOptions{Scopes: []string{StorageScope}}); err != nil {
		step.Message = firstLine(err.Error())
		step.Hint = "On AKS, enable Workload Identity: label the avalok pods azure.workload.identity/use=true, annotate their " +
			"service account with azure.workload.identity/client-id and add a federated credential for it. On a VM, enable a " +
			"managed identity. Then assign it the '" + role + "' role. Or switch to an account key or SAS token."
		return step
	}
	step.OK = true
	step.Message = "Entra ID token acquired for Azure Storage"
	return step
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	if len(s) > 300 {
		s = s[:300] + "..."
	}
	return s
}

func nonEmpty(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
