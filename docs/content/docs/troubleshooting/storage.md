---
weight: 950
title: "Object Storage"
description: "Fix S3, Azure Blob, Azure Files and Google Cloud Storage access: credentials, permissions, regions, and files that don't show up."
icon: "inventory_2"
---

# Object storage problems

Start with **Fleet → Connections → (the connection) → Test**. Each step shows what worked, and a hint for the first one that failed. Set **Test bucket**, **Test container** or **Test share** on the connection so the test also reads from the place you care about.

## Amazon S3

| Message | Cause | Fix |
|---|---|---|
| `no AWS credentials available` | Avalok's pod has no AWS identity. | On EKS, create a Pod Identity association (or IRSA with `workloadIdentity.aws.roleArn`) for the `avalok` service account in the `avalok` namespace, then restart the pods. Or use **Access keys**. See [S3]({{< relref "/docs/sources/s3" >}}). |
| `access denied: ...` | The identity lacks permissions. | Grant `s3:ListBucket` on `arn:aws:s3:::<bucket>` and `s3:GetObject` on `arn:aws:s3:::<bucket>/*`. Also check the bucket policy, and SCPs in AWS Organizations. |
| `the object is encrypted with SSE-KMS and the identity may not use the key: grant kms:Decrypt` | The bucket uses a customer-managed KMS key. | Add `kms:Decrypt` on that key to the policy, and allow the role in the key policy. |
| `bucket X does not exist` | Typo, or an ARN or `s3://` prefix. | Use only the name: `my-log-bucket`. |
| `the bucket is in a different region than configured` | Region mismatch. | Set the connection's **Region** to the bucket's region, or create a connection per region. |
| `the access key ID does not exist` / `the secret access key is wrong` | Wrong keys. | Paste them again; check the IAM user is active. |
| `the AWS credentials have expired` | A **Session token** that expired. | Use a role or long-lived keys instead of temporary credentials. |
| `cannot resolve the S3 endpoint` | Wrong region or **Custom endpoint**, or no DNS/network to S3. | Check the region and endpoint. Private clusters need a VPC endpoint for S3 or a NAT gateway. |
| `AccessDenied` on `sts:AssumeRole` (cross-account) | The trust policy doesn't allow Avalok's role, or the **External ID** differs. | Fix the trust policy on the target role. See [Cross-account buckets]({{< relref "/docs/sources/s3" >}}#cross-account-buckets). |
| MinIO or another S3-compatible store: signature or "bucket not found" errors | Path-style addressing. | Turn on **Path-style URLs** and set **Custom endpoint**. |

Check the identity from inside the pod's view: the **Resolved credentials** test step shows the ARN Avalok actually uses.

## Azure Blob Storage and Azure Files

| Message | Cause | Fix |
|---|---|---|
| `could not get an Azure identity token: ...` | Workload identity isn't working. | Set `workloadIdentity.azure.enabled: true` and `clientId` in Helm. Check that the pod has `AZURE_CLIENT_ID` and `AZURE_FEDERATED_TOKEN_FILE`, and that the federated credential's subject is `system:serviceaccount:avalok:avalok`. See [AKS]({{< relref "/docs/install/aks" >}}). |
| `access denied (AuthorizationPermissionMismatch): assign the '...' role ...` | The identity has no data role, or it was just assigned. | Blob: **Storage Blob Data Reader**. Files: **Storage File Data Privileged Reader**. Role assignments can take up to 10 minutes to apply. |
| `access denied (AuthorizationFailure)` | The storage account firewall blocks Avalok's network. | Under **Networking**, allow the AKS subnet or outbound IP, or use a private endpoint. |
| `authentication failed: the account key or SAS token is wrong or expired` | A rotated key or an expired SAS. | Paste the current key, or create a new SAS with **read** and **list** permissions and a later expiry. |
| `the storage account rejected the credentials (InvalidAuthenticationInfo)` | Malformed key or connection string. | The account key must be base64; copy the connection string whole. |
| `the container or share does not exist` | Typo, or the share is in another account. | Names are lowercase. Check **Storage account** too. |
| `the storage account endpoint does not resolve` | Wrong account name, or a sovereign cloud. | Check the account name; set **Endpoint suffix** (for example `core.chinacloudapi.cn`). Private endpoints need the private DNS zone linked to the cluster's VNet. |
| `the storage account is disabled` | Disabled in Azure. | Fix it in Azure. |

**Azure Files and identity:** reading file data over REST with an identity needs **Storage File Data Privileged Reader**. The regular "SMB Share Reader" roles don't apply here. Azure Files can't list shares with a SAS limited to one share, so type share names when you add sources.

## Google Cloud Storage

| Message | Cause | Fix |
|---|---|---|
| `no Google credentials found` | No Workload Identity and no key. | Set up Workload Identity (`workloadIdentity.gcp.serviceAccount` in Helm), or paste a **Service account key (JSON)**. See [GCS]({{< relref "/docs/sources/gcs" >}}). |
| `access denied on gs://X: grant roles/storage.objectViewer ...` | Missing role. | `gcloud storage buckets add-iam-policy-binding gs://X --member serviceAccount:... --role roles/storage.objectViewer` |
| `the credentials were rejected` | Key deleted or service account disabled. | Create a new key, or re-enable the account. |
| `bucket X does not exist` | Typo, or a `gs://` prefix. | Use only the name. |
| Listing buckets fails, but reading works | No `storage.buckets.list` on the project. | Optional. Grant `roles/storage.bucketViewer` on the project, or type bucket names. |

With Workload Identity, check that the `avalok` Kubernetes service account has the `iam.gke.io/gcp-service-account` annotation, and that the Google service account allows `roles/iam.workloadIdentityUser` for `serviceAccount:<project>.svc.id.goog[avalok/avalok]`.

## Files don't show up, or the tail waits

| What you see | Fix |
|---|---|
| "no objects under X yet; waiting for one to appear" | The prefix is empty or wrong. Prefixes are case-sensitive and usually end with `/`. Browse the bucket in **Files** to find the right one. |
| "waiting for X to exist" | The **Fixed object** doesn't exist (yet). |
| New files appear late | The tail polls every **Poll interval (seconds)** (default 5). Shippers like Fluent Bit or CloudWatch exports also buffer before writing. |
| The tail follows the wrong file | Live tail follows the **newest** object under the prefix. Narrow the prefix, or set **File name pattern** (for example `*.json`). |
| Some objects are skipped | **File name pattern** filters by name. Clear it to check. |
| `.gz` files show binary text | Gzip is decompressed by name (`.gz`). Objects that are gzipped without the extension aren't. |
| Very large files load slowly | Reads are paged. Use **Search** instead of scrolling, or download the file. |

## Network and proxies

Avalok's pods need HTTPS (443) to the storage endpoints. In locked-down clusters:

- AWS: an S3 gateway VPC endpoint, or NAT.
- Azure: a private endpoint (with private DNS) or a storage firewall rule.
- GCP: Private Google Access.
- Corporate proxy: set `HTTPS_PROXY` and `NO_PROXY` with `extraEnv` in Helm, or in `.env`.
