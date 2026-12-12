---
weight: 230
title: "Azure AKS"
description: "Install Avalok on AKS with Workload Identity, ingress-nginx or Application Gateway, and Azure Database for PostgreSQL."
icon: "cloud_queue"
---

# Install on Azure AKS

This guide adds the Azure-specific pieces to the generic [Kubernetes install]({{< relref "/docs/install/kubernetes" >}}):

- **Microsoft Entra Workload ID** so Avalok can read Blob Storage, Azure Files and other AKS clusters without keys;
- an ingress with **ingress-nginx** or **Application Gateway for Containers / AGIC**;
- **Azure Database for PostgreSQL – Flexible Server** as the database (optional, recommended for production).

{{% alert context="info" %}}
**What you'll need**

- An AKS cluster (1.27+) and `kubectl` pointing at it.
- The Azure CLI (`az`) 2.50+, signed in with rights to create managed identities and role assignments (Owner or User Access Administrator on the storage accounts).
- Helm 3.12+.
- A DNS name (for example `avalok.example.com`) and a way to issue a TLS certificate (cert-manager or a Key Vault certificate).

Time: 30 to 45 minutes.
{{% /alert %}}

Set these shell variables first:

```bash
export RG=rg-platform
export CLUSTER=aks-prod-weu
export LOCATION=westeurope
export NAMESPACE=avalok
export SA=avalok                 # the ServiceAccount the chart creates
export IDENTITY=id-avalok
export SUBSCRIPTION=$(az account show --query id -o tsv)
```

## Step 1: Enable the OIDC issuer and Workload Identity on the cluster

```bash
az aks update -g "$RG" -n "$CLUSTER" --enable-oidc-issuer --enable-workload-identity
export OIDC_ISSUER=$(az aks show -g "$RG" -n "$CLUSTER" --query oidcIssuerProfile.issuerUrl -o tsv)
```

This is safe on running clusters and only adds a mutating webhook.

## Step 2: Create a managed identity and federate it with Avalok's ServiceAccount

```bash
az identity create -g "$RG" -n "$IDENTITY" -l "$LOCATION"
export CLIENT_ID=$(az identity show -g "$RG" -n "$IDENTITY" --query clientId -o tsv)
export PRINCIPAL_ID=$(az identity show -g "$RG" -n "$IDENTITY" --query principalId -o tsv)

az identity federated-credential create \
  --name avalok \
  --identity-name "$IDENTITY" -g "$RG" \
  --issuer "$OIDC_ISSUER" \
  --subject "system:serviceaccount:${NAMESPACE}:${SA}" \
  --audiences api://AzureADTokenExchange
```

The `--subject` must exactly match the namespace and ServiceAccount name.

## Step 3: Grant read access to storage

Give the identity **read-only data** roles on each storage account (or on a single container or share) that holds logs:

```bash
STORAGE_ID=$(az storage account show -g rg-logs -n stapplogs --query id -o tsv)

# Azure Blob Storage
az role assignment create --assignee-object-id "$PRINCIPAL_ID" --assignee-principal-type ServicePrincipal \
  --role "Storage Blob Data Reader" --scope "$STORAGE_ID"

# Azure Files (identity-based access to file data over REST)
az role assignment create --assignee-object-id "$PRINCIPAL_ID" --assignee-principal-type ServicePrincipal \
  --role "Storage File Data Privileged Reader" --scope "$STORAGE_ID"
```

To let Avalok list storage accounts and containers in **Add sources**, also give it **Reader** on the resource group or subscription. This is optional.

Role assignments can take up to 10 minutes to take effect. A `403 AuthorizationPermissionMismatch` right after creating them usually just means "wait".

## Step 4: (Optional) Let Avalok read other AKS clusters

To read a **different** AKS cluster directly, that cluster must use **Microsoft Entra ID authentication with Azure RBAC**. Grant the identity the built-in reader role there:

```bash
OTHER_ID=$(az aks show -g rg-other -n aks-other --query id -o tsv)
az role assignment create --assignee-object-id "$PRINCIPAL_ID" --assignee-principal-type ServicePrincipal \
  --role "Azure Kubernetes Service RBAC Reader" --scope "$OTHER_ID"
```

`Azure Kubernetes Service RBAC Reader` allows reading pods and pod logs. Then in Avalok add a **Kubernetes** connection with **Authentication: Azure AKS**, and fill in:

- **API server URL**: `az aks show -g rg-other -n aks-other --query fqdn -o tsv`, written as `https://<fqdn>:443`, or the `server:` line of a kubeconfig.
- **Cluster CA certificate**: the `certificate-authority-data` value from `az aks get-credentials -g rg-other -n aks-other -f -`.

If the other cluster's API server is private, or uses local accounts only, use the [cluster-mode agent]({{< relref "/docs/sources/kubernetes" >}}#remote-clusters-with-the-agent) instead.

## Step 5: (Optional) Create Azure Database for PostgreSQL – Flexible Server

```bash
DB_PASSWORD=$(openssl rand -hex 24)
az postgres flexible-server create -g "$RG" -n psql-avalok -l "$LOCATION" \
  --tier GeneralPurpose --sku-name Standard_D2ds_v5 --storage-size 32 \
  --version 16 --high-availability ZoneRedundant \
  --admin-user avalok --admin-password "$DB_PASSWORD" \
  --vnet vnet-aks --subnet snet-postgres          # private access in the cluster's VNet

# Avalok needs the pg_trgm extension; Flexible Server only allows allow-listed extensions.
az postgres flexible-server parameter set -g "$RG" -s psql-avalok \
  --name azure.extensions --value pg_trgm

az postgres flexible-server db create -g "$RG" -s psql-avalok -d avalok

kubectl create namespace "$NAMESPACE"
kubectl -n "$NAMESPACE" create secret generic avalok-db --from-literal=password="$DB_PASSWORD"
```

{{% alert context="warning" %}}
If you skip the `azure.extensions` step, the migration fails with `extension "pg_trgm" is not allow-listed`. Set the parameter and restart the Avalok pod: its migrate init container runs again.
{{% /alert %}}

Flexible Server requires TLS, so use `sslmode: require` (or `verify-full` with the DigiCert root CA mounted). For public access instead of VNet integration, add a firewall rule for the cluster's outbound IP.

## Step 6: Choose an ingress

**Option A: ingress-nginx** (simplest, works with cert-manager):

```bash
helm upgrade --install ingress-nginx ingress-nginx --repo https://kubernetes.github.io/ingress-nginx \
  -n ingress-nginx --create-namespace \
  --set controller.service.annotations."service\.beta\.kubernetes\.io/azure-load-balancer-health-probe-request-path"=/healthz
```

```yaml
ingress:
  enabled: true
  className: nginx
  host: avalok.example.com
  annotations:
    cert-manager.io/cluster-issuer: letsencrypt
    nginx.ingress.kubernetes.io/proxy-read-timeout: "3600"
    nginx.ingress.kubernetes.io/proxy-send-timeout: "3600"
  tls:
    enabled: true
    secretName: avalok-tls
```

**Option B: Application Gateway Ingress Controller (AGIC):**

```yaml
ingress:
  enabled: true
  className: azure-application-gateway
  host: avalok.example.com
  annotations:
    appgw.ingress.kubernetes.io/ssl-redirect: "true"
    appgw.ingress.kubernetes.io/health-probe-path: /healthz
    # Application Gateway keeps WebSockets open, but its backend timeout
    # applies to the upgrade request; raise it from the 30 s default:
    appgw.ingress.kubernetes.io/request-timeout: "3600"
    appgw.ingress.kubernetes.io/connection-draining: "true"
    appgw.ingress.kubernetes.io/connection-draining-timeout: "30"
  tls:
    enabled: true
    secretName: avalok-tls
```

See [WebSockets and proxies]({{< relref "/docs/troubleshooting/websockets-and-proxies" >}}) for more about timeouts.

## Step 7: Write the values file and install

```yaml
# values-aks.yaml
publicUrl: https://avalok.example.com

# Adds the azure.workload.identity/client-id annotation on the "avalok" ServiceAccount
# and the azure.workload.identity/use: "true" pod label the webhook needs.
workloadIdentity:
  azure:
    enabled: true
    clientId: 00000000-0000-0000-0000-000000000000   # $CLIENT_ID

ingress:
  enabled: true
  className: nginx
  host: avalok.example.com
  annotations:
    cert-manager.io/cluster-issuer: letsencrypt
    nginx.ingress.kubernetes.io/proxy-read-timeout: "3600"
    nginx.ingress.kubernetes.io/proxy-send-timeout: "3600"
  tls:
    enabled: true
    secretName: avalok-tls

# Remove this block to use the bundled PostgreSQL.
postgresql:
  bundled:
    enabled: false
  external:
    host: psql-avalok.postgres.database.azure.com
    port: 5432
    database: avalok
    username: avalok
    existingSecret: avalok-db
    sslmode: require
```

```bash
helm install avalok oci://ghcr.io/avalokhq/charts/avalok \
  -n "$NAMESPACE" --create-namespace -f values-aks.yaml
kubectl -n "$NAMESPACE" rollout status deploy/avalok
```

Point DNS for `avalok.example.com` at the ingress public IP (`kubectl -n ingress-nginx get svc ingress-nginx-controller`).

## Step 8: Verify

1. Admin password:

   ```bash
   kubectl -n "$NAMESPACE" get secret avalok-secrets -o jsonpath='{.data.adminPassword}' | base64 -d; echo
   ```

2. Check that the workload identity token is injected:

   ```bash
   kubectl -n "$NAMESPACE" get pod -l app.kubernetes.io/name=avalok -o yaml | grep -E 'AZURE_CLIENT_ID|AZURE_FEDERATED_TOKEN_FILE'
   ```

   Both variables must be present. If not, the `azure.workload.identity/use: "true"` pod label is missing.
3. Sign in, open **Admin → Diagnostics**, then add an **Azure Blob Storage** connection with **Authentication: Workload identity / managed identity** and click **Test**. See [Azure Blob]({{< relref "/docs/sources/azure-blob" >}}).

## Next steps

- [Set up Microsoft Entra ID SSO]({{< relref "/docs/authentication/oidc" >}}#microsoft-entra-id-azure-ad).
- Roll the agent out to Azure VMs with [Run Command]({{< relref "/docs/sources/vm-agent" >}}#azure-vms-at-scale).
