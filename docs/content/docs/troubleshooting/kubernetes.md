---
weight: 940
title: "Kubernetes"
description: "Fix Avalok pods that won't start, and Kubernetes connections, sources and discovery that don't work."
icon: "deployed_code"
---

# Kubernetes problems

This page has two parts. The first covers **running Avalok on Kubernetes** (the Helm chart). The second covers **reading logs from Kubernetes** (connections and sources).

## Avalok pods

Start here:

```bash
kubectl -n avalok get pods
kubectl -n avalok describe pod <pod>                    # events at the bottom
kubectl -n avalok logs deploy/avalok -c migrate         # database and migrations
kubectl -n avalok logs deploy/avalok -c avalok          # the server
```

In `distributed` mode the Deployments are `avalok-api`, `avalok-hub` and `avalok-worker`. If your release name doesn't contain "avalok", every name is prefixed with it (for example `logs-avalok`).

| Pod status | Likely cause | Fix |
|---|---|---|
| `Init:0/1` for a long time | The `migrate` init container is waiting for the database (up to `migrations.wait`, 5 minutes). | `kubectl -n avalok logs <pod> -c migrate`. The last line has a `hint:`. See [Database connection]({{< relref "/docs/troubleshooting/database-connection" >}}). |
| `Init:CrashLoopBackOff` / `Init:Error` | A migration failed, or the database rejected the login. | Same log. Common: wrong password in the Secret, `pg_trgm` not allowed (Azure), PostgreSQL older than 14. |
| `CrashLoopBackOff` | A configuration error. | `kubectl -n avalok logs <pod> -c avalok --previous`. Avalok lists every configuration problem at once. See [Installation]({{< relref "/docs/troubleshooting/installation" >}}#configuration-errors). |
| `Running` but `0/1` ready | `/readyz` fails: the database or NATS is unreachable. | `kubectl -n avalok exec <pod> -c avalok -- /avalok doctor` |
| `Pending` | No node fits, or the PVC can't bind. | `kubectl describe pod`: check requests, `nodeSelector`, tolerations, and `postgresql.bundled.persistence.storageClass`. |
| `ImagePullBackOff` | No access to `ghcr.io`, or a wrong tag. | Check `image.tag`. For a private mirror, set `image.repository` and `imagePullSecrets`. |
| `CreateContainerConfigError` | A referenced Secret or key is missing. | Check `secrets.existingSecret`, `postgresql.external.existingSecret`, and the OIDC `clientSecret.existingSecret`, plus their keys. |
| OOMKilled | Too many sources watched for the memory limit. | Raise `allInOne.resources.limits.memory` (or `hub.resources`), or switch to `distributed`. See [Scaling]({{< relref "/docs/operations/scaling-and-sizing" >}}). |

### Helm errors

| Error | Fix |
|---|---|
| A validation message from the chart, for example `ingress.enabled is true but ingress.host is empty` or `auth.local is false and no SSO provider is configured: nobody could sign in` | The chart checks your values before installing. The message names the value to change and usually gives an example. |
| `rendered manifests contain a resource that already exists` | Leftovers from an earlier install, often the kept `avalok-secrets` Secret with different Helm ownership. Reuse the same release name and namespace, or delete the old object if you don't need its data. |
| Argo CD / Flux keeps regenerating the admin password or KEK | Tools that render without cluster access can't reuse the generated Secret. Create your own Secret and set `secrets.existingSecret`. |
| `no matches for kind "ServiceMonitor"` | The Prometheus Operator CRDs are missing. Install them, or set `monitoring.serviceMonitor.enabled: false`. |
| `no matches for kind "HTTPRoute"` | The Gateway API CRDs are missing. Install them, or use `ingress` instead. |

### The ingress returns 502 or 504

- `kubectl -n avalok get endpoints avalok`: the Service needs ready pods.
- The Service port is **8080**. Port 9090 is internal and must not be routed.
- Load balancer health checks should use `/healthz` on port 8080.
- WebSockets need longer timeouts. See [WebSockets and proxies]({{< relref "/docs/troubleshooting/websockets-and-proxies" >}}).

## Kubernetes sources

Open **Fleet → Connections**, select the cluster, and click **Test**. The first failing step tells you where to look.

| Step that fails | Message or cause | Fix |
|---|---|---|
| **Resolved credentials** (in-cluster) | `in-cluster config: ...` | In-cluster mode works only when Avalok runs inside that cluster with a mounted service account token. |
| **Resolved credentials** (kubeconfig) | `parsing kubeconfig`, `exec plugins are not allowed`, or another `... is not allowed` | Avalok refuses exec and auth-provider plugins (`aws`, `gcloud`, `kubelogin`), file paths, impersonation, username/password, `proxy-url` and non-https servers. Use a kubeconfig with a service account token or a client certificate pasted inline (`*-data` fields). See [Kubernetes]({{< relref "/docs/sources/kubernetes" >}}). |
| **Resolved credentials** (EKS) | `loading AWS credentials`, `sts:GetCallerIdentity failed`, `eks:DescribeCluster ... AccessDenied` | Give Avalok's pod an AWS identity (IRSA or Pod Identity) allowed to call `eks:DescribeCluster`, and `sts:AssumeRole` when you set a role. |
| **Resolved credentials** (AKS) | `azure credentials ...` | Turn on Workload Identity for the Avalok service account (`workloadIdentity.azure`), or assign a managed identity. |
| **API server reachable** | `Unauthorized` on EKS | Add an **EKS access entry** for the identity (or an `aws-auth` mapping). |
| **API server reachable** | `Unauthorized` on AKS | The cluster needs Microsoft Entra ID integration, and the identity needs a role (Azure RBAC or a ClusterRoleBinding). |
| **API server reachable** | `Unauthorized` (other) | The token or certificate expired or was revoked. Create a new one. |
| **API server reachable** | `x509: ...` | Wrong cluster CA certificate. Copy `certificate-authority-data` again. |
| **API server reachable** | timeout, `no such host`, `connection refused` | Avalok's network can't reach the API server: a private endpoint, an authorized IP range, a firewall or a proxy. Use the [cluster agent]({{< relref "/docs/sources/kubernetes" >}}#remote-clusters-with-the-agent) instead. |
| **Listed namespaces** | 0 visible, or forbidden | Grant `list` on namespaces, or set **Namespaces** on the connection to the ones it may read. |
| **Can read pods and logs** | Forbidden | Grant `get`, `list`, `watch` on `pods` and `get` on `pods/log`. The ClusterRole is in [Kubernetes]({{< relref "/docs/sources/kubernetes" >}}). |
| **Discovery** (warning) | "could not list workloads" | Grant `list` on deployments, statefulsets, daemonsets (apps) and jobs, cronjobs (batch). Only discovery needs it. |

### A source is red, or the tail shows nothing

| Status message | Fix |
|---|---|
| `Deployment shop/checkout-api not found` | The workload was renamed or deleted. Edit the source, or delete it. |
| `namespace "x" is not in the connection's namespace allow-list` | Add the namespace to the connection's **Namespaces**. |
| `could not list and watch pods in namespace x` | Missing RBAC in that namespace. |
| `... has no pod selector` / `invalid selector` | Fix the **Label selector** on the source. |
| The tail is connected but empty | No pods are running (scaled to 0, or a CronJob between runs), or the app logs to a file instead of stdout. Pick **All containers** to check sidecars. |
| Only some pods appear | Pods not yet `Running` are picked up when they start. Check the **Container** field: a wrong container name shows nothing. |

### Discovery doesn't find a workload

1. The annotation must be on the **workload** (Deployment, StatefulSet, DaemonSet, Job or CronJob) metadata, not on the pod template: `avalok.io/enabled: "true"` (a string, quoted).
2. **Auto-discover workloads** must be on for the connection, and the namespace must be in its **Namespaces** list (if one is set).
3. Discovery runs every `AVALOK_WORKER_DISCOVERY_INTERVAL` (30 seconds). Wait a minute.
4. The **Discovery** test step must pass (RBAC to list workloads).
5. In `distributed` mode, check the worker: `kubectl -n avalok logs deploy/avalok-worker`. Only the leader does discovery.

A discovered source you delete in the UI comes back on the next scan while the annotation is there. Remove the annotation, or set `avalok.io/enabled: "false"`.

### Lots of load on the API server

Each watched workload opens one log follow per pod, shared by all viewers. On big clusters, set **Max concurrent log streams** on the connection, and raise `AVALOK_WORKER_HEALTH_INTERVAL` if health checks are noisy. See [Scaling]({{< relref "/docs/operations/scaling-and-sizing" >}}#kubernetes-api-servers).
