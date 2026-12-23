---
weight: 605
title: "Sources overview"
description: "Which connection type to use for each place your logs live, and what each one can do."
icon: "hub"
---

# Sources overview

Avalok reads logs **where they already are**. It never copies them into its own storage. You connect it to places that hold logs (a **connection**), and pick what to tail there (a **source**).

| You have logs in ... | Use | Live tail | Browse, read, search, download files |
|---|---|:-:|:-:|
| Kubernetes pods (any cluster) | [Kubernetes]({{< relref "/docs/sources/kubernetes" >}}) | ✓ | |
| Amazon S3 or S3-compatible storage (MinIO, R2, Ceph) | [Amazon S3]({{< relref "/docs/sources/s3" >}}) | ✓ (polling) | ✓ |
| Azure Blob Storage | [Azure Blob]({{< relref "/docs/sources/azure-blob" >}}) | ✓ (polling) | ✓ |
| Azure Files | [Azure Files]({{< relref "/docs/sources/azure-files" >}}) | ✓ (polling) | ✓ |
| Google Cloud Storage | [GCS]({{< relref "/docs/sources/gcs" >}}) | ✓ (polling) | ✓ |
| Linux or Windows VMs: files, journald, Docker, containerd, IIS, Event Log | [VM agent]({{< relref "/docs/sources/vm-agent" >}}) (recommended) | ✓ | ✓ (files, IIS) |
| Linux hosts where you can't install the agent | [SSH]({{< relref "/docs/sources/ssh" >}}) | ✓ | ✓ (files) |
| Windows hosts where you can't install the agent | [WinRM]({{< relref "/docs/sources/winrm" >}}) | ✓ | ✓ (files, IIS) |

## The general flow

1. **Add a connection** (admins): **Fleet → Connections → Add connection**, pick a kind, fill in the form. Every field has a help text. Agents are added differently: **Fleet → Agents → Enroll agents**.
2. **Test it.** Each connection has a **Test** button that runs step-by-step checks ("resolved credentials", "listed buckets", ...) and shows a hint for any step that fails.
3. **Add sources**: click **Add sources** on the connection to browse it (namespaces and workloads, buckets and prefixes, files on an agent) and tick what you want. Avalok suggests a name, a service and labels.
4. **Or let Avalok discover them**: Kubernetes workloads annotated `avalok.io/enabled: "true"` appear on their own, and agents can declare sources in their config file.
5. **Group them into [products]({{< relref "/docs/using/products" >}})** with product rules (by namespace, connection, agent, service, single sources, or source labels you choose), then give people access to those products with [access grants]({{< relref "/docs/access-control/teams-and-access" >}}).

## Prefer identities over keys

For every cloud, Avalok supports both workload identity (no secrets stored) and static keys. Prefer the identity:

| Cloud | Recommended | Fallback |
|---|---|---|
| AWS | EKS Pod Identity or IRSA on the Avalok service account; instance role on EC2 | Access keys |
| Azure | AKS Workload Identity; managed identity on a VM | Account key, SAS token, connection string |
| Google Cloud | GKE Workload Identity; the VM's service account | Service account JSON key |

Secrets you do enter are encrypted with the KEK, are write-only in the API, and are never shown again.

## Health

Avalok checks every source in the background (every minute by default, `AVALOK_WORKER_HEALTH_INTERVAL`). The catalog shows a dot per source and service:

| Dot | Meaning |
|---|---|
| Green: **ok** | The last check could reach and read the source. |
| Amber: **degraded** | Reachable, but something is off, for example some pods missing or the newest file is old. |
| Red: **down** | The check failed. Hover for the reason. |
| Grey: **unknown** | Not checked yet. |

Click **Check now** on a source to run its check immediately.
