---
weight: 650
title: "Google Cloud Storage"
description: "Read and tail log files in GCS buckets with Workload Identity or a service account key."
icon: "cloud"
---

# Google Cloud Storage

Avalok can browse, read, search, download and live-tail log files in GCS buckets: Cloud Logging sinks to storage, load balancer logs, and application logs shipped by Fluent Bit or Vector.

{{% alert context="info" %}}
**What you'll need**

- The bucket name.
- A Google identity for Avalok (recommended: GKE Workload Identity, or the VM's service account), or a service account JSON key.
- The **Storage Object Viewer** role (`roles/storage.objectViewer`) on the bucket.

Time: 5 minutes.
{{% /alert %}}

## 1. Give Avalok read access

Create a service account and grant it read access to the bucket:

```bash
PROJECT=my-project
gcloud iam service-accounts create avalok-reader --project "$PROJECT"

gcloud storage buckets add-iam-policy-binding gs://my-log-bucket \
  --member "serviceAccount:avalok-reader@$PROJECT.iam.gserviceaccount.com" \
  --role roles/storage.objectViewer
```

| Role | Needed for | Required |
|---|---|---|
| `roles/storage.objectViewer` | Listing and reading objects. | Yes |
| `roles/storage.bucketViewer` on the project | Showing a bucket picker in **Add sources** (with **Project ID** set). | No |

### On GKE: Workload Identity

Let the `avalok` Kubernetes service account act as the Google service account:

```bash
gcloud iam service-accounts add-iam-policy-binding \
  avalok-reader@$PROJECT.iam.gserviceaccount.com \
  --role roles/iam.workloadIdentityUser \
  --member "serviceAccount:$PROJECT.svc.id.goog[avalok/avalok]"

kubectl -n avalok annotate serviceaccount avalok \
  iam.gke.io/gcp-service-account=avalok-reader@$PROJECT.iam.gserviceaccount.com
kubectl -n avalok rollout restart deployment
```

With Helm, set `workloadIdentity.gcp.serviceAccount` to the Google service account email instead of annotating by hand, so upgrades keep it.

### Elsewhere: a JSON key

```bash
gcloud iam service-accounts keys create avalok-key.json \
  --iam-account avalok-reader@$PROJECT.iam.gserviceaccount.com
```

Paste the file's contents into the connection, then delete the local file. Many organisations block key creation (`iam.disableServiceAccountKeyCreation`); use Workload Identity there.

## 2. Add the connection

**Fleet → Connections → Add connection → Google Cloud Storage.**

| Field | Required | What it is | Example |
|---|---|---|---|
| **Name** | Yes | Name of the connection. | `gcs-prod` |
| **Authentication** | Yes | **Workload Identity / default credentials (recommended)**: GKE Workload Identity, the VM's service account, or `GOOGLE_APPLICATION_CREDENTIALS`. **Service account key**: paste a JSON key. | Workload Identity |
| **Service account key (JSON)** | With a key | The whole JSON file. Stored encrypted. | `{"type": "service_account", ...}` |
| **Project ID** | No | Needed only to list buckets in **Add sources**. | `my-project` |
| **Test bucket** (advanced) | No | A bucket the **Test** button reads. | `my-log-bucket` |

Click **Test** to check credentials, bucket listing and the test bucket.

## 3. Add sources

| Field | Required | What it is | Example |
|---|---|---|---|
| **Bucket** | Yes | The bucket name, without `gs://`. | `my-log-bucket` |
| **Prefix** | No | A "folder". Live tail follows the newest object under it. | `stdout/2026/12/12/` |
| **Fixed object** | No | One object instead of a prefix. | `exports/today.log` |
| **File name pattern** (advanced) | No | Only objects whose name matches. | `*.json` |
| **Poll interval (seconds)** (advanced) | No | Default 5, minimum 2. | `10` |

Cloud Logging sinks write hourly files under `<log-name>/YYYY/MM/DD/`. Point the prefix at the log name to tail the newest hour.

## Limits

Same as [S3]({{< relref "/docs/sources/s3" >}}#limits).

## Common errors

| Message | Fix |
|---|---|
| `403 ... does not have storage.objects.list access` | Grant `roles/storage.objectViewer` on the bucket. |
| `could not find default credentials` | Workload Identity isn't set up for the `avalok` service account, or the pods weren't restarted. |
| `invalid_grant` with a key | The key was deleted or disabled. Create a new one. |

More in [Troubleshooting: storage]({{< relref "/docs/troubleshooting/storage" >}}).
