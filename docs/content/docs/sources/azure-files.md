---
weight: 640
title: "Azure Files"
description: "Read and tail log files on Azure file shares, without mounting them."
icon: "folder_shared"
---

# Azure Files

Many Windows and lift-and-shift applications write logs to an **Azure file share** (SMB) mounted on several VMs or containers. Avalok reads those shares directly over the Azure Files REST API. Nothing needs to be mounted in Avalok.

{{% alert context="info" %}}
**What you'll need**

- The storage account name and the share name.
- An Azure identity for Avalok, or an account key, SAS token or connection string.
- The **Storage File Data Privileged Reader** role, when using an identity.

Time: 5 minutes.
{{% /alert %}}

## How it works

Like the other object storage sources: browse folders, read, search, download (`.gz` decompressed on the fly), and live-tail the newest file in a folder. Files that grow (an application appending to `app.log` on the share) are followed by reading only the new bytes.

## 1. Give Avalok read access

{{% alert context="warning" %}}
**Use Storage File Data Privileged Reader.** Identity-based access to Azure Files over REST requires this role. The SMB roles (**Storage File Data SMB Share Reader**) don't work for it, and neither do management roles such as Reader.
{{% /alert %}}

```bash
IDENTITY_ID=$(az identity show -g my-rg -n avalok-identity --query principalId -o tsv)
ACCOUNT_ID=$(az storage account show -g my-rg -n mylogsaccount --query id -o tsv)

az role assignment create --assignee-object-id "$IDENTITY_ID" --assignee-principal-type ServicePrincipal \
  --role "Storage File Data Privileged Reader" --scope "$ACCOUNT_ID"
```

Despite its name, this role is **read-only**. "Privileged" means it bypasses file-level NTFS permissions, so grant it on the account or share that holds logs, not more.

Key-based options (SAS with **Read** and **List**, account key, connection string) work exactly as described for [Azure Blob]({{< relref "/docs/sources/azure-blob" >}}#1-give-avalok-read-access). For a SAS, choose the **File** service.

## 2. Add the connection

**Fleet → Connections → Add connection → Azure Files.** The fields are the same as for Azure Blob:

| Field | Required | What it is | Example |
|---|---|---|---|
| **Name** | Yes | Name of the connection. | `files-erp` |
| **Storage account** | Yes (except with a connection string) | The account name. | `erpshared` |
| **Authentication** | Yes | **Azure identity (recommended)**, **Account key**, **SAS token** or **Connection string**. | Azure identity |
| **Managed identity client ID** | No | Which user-assigned identity to use. | |
| **Account key** / **SAS token** / **Connection string** | Depending on the mode | Stored encrypted. SAS without the leading `?`. | |
| **Endpoint suffix** (advanced) | No | Default `core.windows.net`. | `core.usgovcloudapi.net` |
| **Test share** (advanced) | No | A share the **Test** button opens. | `logs` |

Click **Test**: it gets a token (identity mode), lists shares, and opens the test share.

## 3. Add sources

| Field | Required | What it is | Example |
|---|---|---|---|
| **File share** | Yes | The share name. | `logs` |
| **Prefix** | No | A folder in the share. Live tail follows the newest file in it. | `erp/app01/` |
| **Fixed object** | No | One file instead of a folder. | `erp/app01/current.log` |
| **File name pattern** (advanced) | No | Only files whose name matches. | `*.log` |
| **Poll interval (seconds)** (advanced) | No | Default 5, minimum 2. | `5` |

## Common errors

| Message | Fix |
|---|---|
| `AuthorizationPermissionMismatch` or 403 with an identity | Assign **Storage File Data Privileged Reader** (not an SMB role), and wait a few minutes. |
| `AuthorizationFailure` | The account firewall blocks Avalok. |
| `ShareNotFound` | Check the spelling of the share; names are lowercase. |

More in [Troubleshooting: storage]({{< relref "/docs/troubleshooting/storage" >}}).
