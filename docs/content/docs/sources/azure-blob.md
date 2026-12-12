---
weight: 630
title: "Azure Blob Storage"
description: "Read and tail log files in Azure Blob Storage containers, with Workload Identity, managed identity, keys or SAS."
icon: "cloud"
---

# Azure Blob Storage

Avalok can browse, read, search, download and live-tail log files in Azure Blob Storage: App Service and Functions logs, diagnostic settings archives, storage analytics (`$logs`), and application logs shipped by Fluent Bit or Vector.

{{% alert context="info" %}}
**What you'll need**

- The storage account name.
- An Azure identity for Avalok (recommended: AKS Workload Identity, or a managed identity on the VM), or an account key, SAS token or connection string.
- The **Storage Blob Data Reader** role on the container or the account.

Time: 5 minutes.
{{% /alert %}}

## How it works

Same as all object storage sources: files are streamed directly (`.gz` decompressed on the fly), and live tail polls the prefix and follows the newest blob. **Append blobs** (what most Azure services write) are followed as they grow. Nothing is copied, and Avalok never writes.

## 1. Give Avalok read access

{{% alert context="warning" %}}
**"Reader" or "Contributor" are not enough.** Those are management roles. Reading data needs a **data** role: **Storage Blob Data Reader**.
{{% /alert %}}

Assign the role to Avalok's identity:

```bash
# Avalok's identity: the client (app) ID of the user-assigned managed identity
IDENTITY_ID=$(az identity show -g my-rg -n avalok-identity --query principalId -o tsv)
ACCOUNT_ID=$(az storage account show -g my-rg -n mylogsaccount --query id -o tsv)

# Whole account (also lets Avalok list containers in "Add sources")
az role assignment create --assignee-object-id "$IDENTITY_ID" --assignee-principal-type ServicePrincipal \
  --role "Storage Blob Data Reader" --scope "$ACCOUNT_ID"

# Or a single container
az role assignment create --assignee-object-id "$IDENTITY_ID" --assignee-principal-type ServicePrincipal \
  --role "Storage Blob Data Reader" --scope "$ACCOUNT_ID/blobServices/default/containers/app-logs"
```

Role assignments take a few minutes to apply. On AKS, set up Workload Identity for the Avalok service account first; see [Install on AKS]({{< relref "/docs/install/aks" >}}).

If you can't use an identity, use one of these instead:

| Option | How to get it | Notes |
|---|---|---|
| **SAS token** | Storage account → **Shared access signature**, or on a container → **Generate SAS**. Permissions **Read** and **List**. | Scoped and expiring. Paste it without the leading `?`. |
| **Account key** | Storage account → **Access keys**. | Full access to the whole account. Avoid in production. |
| **Connection string** | Storage account → **Access keys** → Connection string. | Same power as the account key. Handy for Azurite or sovereign clouds. |

## 2. Add the connection

**Fleet → Connections → Add connection → Azure Blob Storage.**

| Field | Required | What it is | Example |
|---|---|---|---|
| **Name** | Yes | Name of the connection, also the `avalok.io/connection` label. | `blob-prod` |
| **Storage account** | Yes (except with a connection string) | The account name, not the URL. | `mylogsaccount` |
| **Authentication** | Yes | **Azure identity (recommended)**: AKS Workload Identity, managed identity, or `AZURE_*` environment variables. **Account key**, **SAS token** or **Connection string**: paste a secret. | Azure identity |
| **Managed identity client ID** | No | Which user-assigned identity to use when several are attached. | `00000000-0000-...` |
| **Account key** | With account key | Stored encrypted. | |
| **SAS token** | With SAS token | Read and List permissions, without the leading `?`. | `sv=2022-11-02&ss=b&srt=co&sp=rl&...` |
| **Connection string** | With connection string | The full connection string. | `DefaultEndpointsProtocol=https;AccountName=...` |
| **Endpoint suffix** (advanced) | No | For sovereign clouds. Default `core.windows.net`. | `core.usgovcloudapi.net`, `core.chinacloudapi.cn` |
| **Test container** (advanced) | No | A container the **Test** button reads, if the identity can't list containers. | `app-logs` |

## 3. Test

Click **Test**:

1. **Got an Azure identity token** (identity mode only).
2. **Listed containers**: a warning if the role is only on one container.
3. **Read container**: the test container, if set.

## 4. Add sources

Click **Add sources**, pick a container and a prefix. Or by hand:

| Field | Required | What it is | Example |
|---|---|---|---|
| **Container** | Yes | The blob container. | `app-logs` |
| **Prefix** | No | A "folder". Live tail follows the newest blob under it; browsing and search stay inside it. | `checkout/2026/` |
| **Fixed object** | No | One specific blob instead of a prefix. | `checkout/current.log` |
| **File name pattern** (advanced) | No | Only blobs whose name matches. | `*.log` |
| **Poll interval (seconds)** (advanced) | No | Default 5, minimum 2. | `10` |

Common locations:

| Logs | Container and prefix |
|---|---|
| App Service application logs (blob) | The container you chose in **App Service logs** |
| Diagnostic settings archive | `insights-logs-<category>` (one container per category) |
| Storage analytics logs | `$logs` |

## Limits

Same as [S3]({{< relref "/docs/sources/s3" >}}#limits): 10,000 objects per search, 64 KB per result line, skip-ahead after 64 MB, slower rescans above 1,000 objects.

## Common errors

| Message | Fix |
|---|---|
| `AuthorizationPermissionMismatch` | The identity has no **data** role. Assign **Storage Blob Data Reader**, then wait a few minutes. |
| `AuthorizationFailure` | The storage account firewall blocks Avalok. Add Avalok's outbound IP or VNet, or use a private endpoint. |
| `AuthenticationFailed` with a SAS | The SAS expired, lacks Read or List, or was pasted with the `?`. |
| "no identity" / `ManagedIdentityCredential` error | On AKS: the service account annotation `azure.workload.identity/client-id` or the pod label `azure.workload.identity/use: "true"` is missing, or the federated credential doesn't match. |

More in [Troubleshooting: storage]({{< relref "/docs/troubleshooting/storage" >}}).
