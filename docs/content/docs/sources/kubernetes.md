---
weight: 610
title: "Kubernetes"
description: "Tail pod logs from the cluster Avalok runs in, EKS, AKS or any cluster with a kubeconfig. Annotations, RBAC and remote clusters."
icon: "deployed_code"
---

# Kubernetes

Avalok follows the logs of every pod of a workload (Deployment, StatefulSet, DaemonSet, Job, CronJob or a single pod). Pods that start later (after a rollout, scale-up or restart) join the tail automatically, and each line shows which pod and container it came from.

{{% alert context="info" %}}
**What you'll need**

- Credentials that can **list and watch pods** and **get pods/log** in the namespaces you want. Listing **namespaces** and the **workloads** (apps and batch) is needed for browsing and discovery.
- Network access from Avalok to the cluster's API server.

Time: 5 minutes per cluster.
{{% /alert %}}

## How Avalok reads a cluster

- **One connection per cluster.** All sources on that cluster share one client and one set of watches, so 1,000 sources cost about as much as 10.
- **One upstream per source.** If 50 people tail `checkout-api`, Avalok follows its pods once and fans the lines out.
- **Concurrent follows are capped** per cluster (`max_streams`, default 200) to protect the API server and kubelets.
- Logs come from the Kubernetes API (`kubectl logs` style). Nothing is installed in the cluster.

## Connection modes

Add a connection under **Fleet → Connections → Add connection → Kubernetes** and choose **Authentication**:

| Mode | Use it when | What you fill in |
|---|---|---|
| **In-cluster service account** | Avalok runs inside this cluster (Helm install). | Nothing. The Helm chart creates the ServiceAccount and a read-only ClusterRole, and Avalok creates this connection for you. |
| **Kubeconfig** | Any cluster you can reach with a token or client certificate: on-prem, GKE, k3s, OpenShift, kind, a cluster in another cloud. | Paste a kubeconfig. |
| **Amazon EKS** | EKS clusters, signing in with Avalok's AWS identity (IRSA, Pod Identity or instance role). | Region, cluster name, optional role ARN. |
| **Azure AKS** | AKS clusters with Microsoft Entra ID integration, signing in with Avalok's Azure identity. | API server URL and CA certificate, optional client ID. |

### Connection fields

| Field | Applies to | Required | What it is | Example |
|---|---|---|---|---|
| **Authentication** (`mode`) | all | Yes | One of the modes above. Default: in-cluster. | `eks` |
| **Kubeconfig** (`kubeconfig`) | kubeconfig | Yes | The whole kubeconfig file. Stored encrypted. | `apiVersion: v1 ...` |
| **Context** (`context`) | kubeconfig | No | Which context to use. Empty = the file's current context. | `prod-admin` |
| **Cluster name** (`cluster_name`) | all | No | Short name used in the `avalok.io/cluster` label. For **EKS** it must be the real EKS cluster name. Default: the connection's name. | `prod-eu-1` |
| **AWS region** (`region`) | EKS | Yes | The cluster's region. | `eu-west-1` |
| **Role to assume** (`role_arn`) | EKS | No | IAM role to assume first, for clusters in another account. | `arn:aws:iam::123456789012:role/avalok-reader` |
| **API server URL** (`server`) | EKS, AKS | AKS: Yes | The API server address. For EKS Avalok looks it up with `eks:DescribeCluster` when empty. | `https://my-aks-dns-abc123.hcp.westeurope.azmk8s.io:443` |
| **Cluster CA certificate** (`ca_data`) | EKS, AKS | AKS: Yes | The CA, PEM or base64 (the `certificate-authority-data` of a kubeconfig). Looked up for EKS. | `LS0tLS1CRUdJTi...` |
| **Managed identity client ID** (`client_id`) | AKS | No | Which identity to use when the pod has several. | `00000000-...` |
| **Namespaces** (`namespaces`) | all | No | Only these namespaces are visible. Empty = everything the credentials can read. | `payments, checkout` |
| **Auto-discover workloads** (`discovery`) | all | No | Add annotated workloads automatically (below). Default on. | on |
| **Max concurrent log streams** (`max_streams`) | all (advanced) | No | Cap on simultaneous pod log follows against this cluster. Default 200. | `400` |

{{% alert context="warning" %}}
**Kubeconfig exec plugins don't work.** Kubeconfigs produced by `aws eks update-kubeconfig`, `gcloud container clusters get-credentials` or `az aks get-credentials` with `kubelogin` call a program (`exec:`) to get a token. That program isn't in the Avalok container. Use the **Amazon EKS** or **Azure AKS** mode for those clouds, or a kubeconfig with a ServiceAccount token (below).
{{% /alert %}}

Avalok refuses a kubeconfig that would make it run programs or read files on its own host. Anywhere in the file, these are not allowed:

- `exec` plugins (`aws`, `gcloud`, `kubelogin`) and `auth-provider` plugins;
- `tokenFile`, and `client-certificate`, `client-key` or `certificate-authority` file paths;
- impersonation (`as`, `as-uid`, `as-groups`, `as-user-extra`);
- `username` and `password`;
- `proxy-url`;
- a `server` that isn't `https://`.

Paste credentials inline instead: a ServiceAccount `token`, or `client-certificate-data` and `client-key-data`, with `certificate-authority-data` for the CA.

### Make a kubeconfig with a read-only ServiceAccount token

Run against the cluster you want Avalok to read:

```bash
kubectl create namespace avalok-reader
kubectl -n avalok-reader create serviceaccount avalok

kubectl apply -f - <<'EOF'
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: avalok-reader
rules:
  - apiGroups: [""]
    resources: ["namespaces", "pods"]
    verbs: ["get", "list", "watch"]
  - apiGroups: [""]
    resources: ["pods/log"]
    verbs: ["get"]
  - apiGroups: ["apps"]
    resources: ["deployments", "statefulsets", "daemonsets", "replicasets"]
    verbs: ["get", "list", "watch"]
  - apiGroups: ["batch"]
    resources: ["jobs", "cronjobs"]
    verbs: ["get", "list", "watch"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: avalok-reader
roleRef: { apiGroup: rbac.authorization.k8s.io, kind: ClusterRole, name: avalok-reader }
subjects:
  - { kind: ServiceAccount, name: avalok, namespace: avalok-reader }
---
apiVersion: v1
kind: Secret
metadata:
  name: avalok-token
  namespace: avalok-reader
  annotations: { kubernetes.io/service-account.name: avalok }
type: kubernetes.io/service-account-token
EOF
```

Build the kubeconfig:

```bash
SERVER=$(kubectl config view --minify -o jsonpath='{.clusters[0].cluster.server}')
CA=$(kubectl -n avalok-reader get secret avalok-token -o jsonpath='{.data.ca\.crt}')
TOKEN=$(kubectl -n avalok-reader get secret avalok-token -o jsonpath='{.data.token}' | base64 -d)
cat > avalok-kubeconfig.yaml <<EOF
apiVersion: v1
kind: Config
clusters:
  - name: target
    cluster: { server: $SERVER, certificate-authority-data: $CA }
users:
  - name: avalok
    user: { token: $TOKEN }
contexts:
  - name: target
    context: { cluster: target, user: avalok }
current-context: target
EOF
```

Paste the contents of `avalok-kubeconfig.yaml` into the connection. The token in a `service-account-token` Secret doesn't expire; delete the Secret to revoke it.

To limit Avalok to some namespaces, use a **Role** and **RoleBinding** in each namespace instead of the ClusterRole binding (namespaces can't be listed then, so fill in the connection's **Namespaces** field).

### EKS and AKS

The cloud-side setup (IAM role, access entries, Workload Identity, role assignments) is in the install guides:

- [EKS: reading other clusters]({{< relref "/docs/install/eks" >}})
- [AKS: reading other clusters]({{< relref "/docs/install/aks" >}})

## Test the connection

Click **Test**. The steps are:

1. **Resolved credentials**: which identity Avalok uses (for EKS, the AWS ARN).
2. **API server reachable**: the Kubernetes version, and who the cluster thinks you are.
3. **Listed namespaces**: how many are visible.
4. **Can read pods and logs**: can list and watch pods and read logs (checked with `SelfSubjectAccessReview`).
5. **Discovery**: how many workloads carry `avalok.io/enabled: "true"`, or a warning if workloads can't be listed.

## Add sources by hand

1. On the connection, click **Add sources**.
2. Pick a namespace, then tick workloads.
3. Avalok suggests a service name (from `app.kubernetes.io/name`, else the workload name) and labels.
4. Click **Import**.

Source fields, if you add or edit one by hand:

| Field | Required | What it is | Example |
|---|---|---|---|
| **Namespace** (`namespace`) | Yes | Where the workload runs. | `checkout` |
| **Workload type** (`workload_kind`) | No | `deployment` (default), `statefulset`, `daemonset`, `job`, `cronjob` (follows the pods of every job it starts), or `pod` (a single pod without a controller). | `statefulset` |
| **Workload name** (`workload_name`) | One of name / selector | Name of the workload. | `checkout-api` |
| **Label selector** (`selector`, advanced) | One of name / selector | Follow any pods matching these labels, in kubectl syntax. | `app.kubernetes.io/name=checkout,tier!=canary` |
| **Container** (`container`) | No | Which container to read. Empty = the pod's default container (the `kubectl.kubernetes.io/default-container` annotation, else the first). | `app` |
| **All containers** (`all_containers`) | No | Read every container, including init and sidecars. Lines are tagged `pod/container`. | on |

## Automatic discovery with annotations

With **Auto-discover workloads** on (the default), Avalok scans the cluster every 30 seconds (`AVALOK_WORKER_DISCOVERY_INTERVAL`) for workloads annotated `avalok.io/enabled: "true"`, and adds them as sources. Remove the annotation and the source goes away, with its service if it was the service's last source. Sources you added by hand are removed when their workload has been deleted for 5 minutes; see [Removed workloads]({{< relref "/docs/sources/overview" >}}#removed-workloads).

Annotations can be on the workload itself or on its pod template; the workload's own annotations win.

| Annotation | What it does | Example |
|---|---|---|
| `avalok.io/enabled` | Turns discovery on for this workload. Must be `"true"` (quoted in YAML). | `"true"` |
| `avalok.io/service` | The catalog service this workload belongs to. Several workloads (in several clusters) with the same service name are grouped together. Default: the `app.kubernetes.io/name` label, else the workload name. | `payments-api` |
| `avalok.io/labels` | Extra labels for the source, as `key=value` pairs separated by commas. Product label rules can select on them to put the source in [products]({{< relref "/docs/using/products" >}}). | `"team=payments,tier=api"` |
| `avalok.io/container` | Which container to tail. `*` = all containers. Default: the pod's default container. | `app` |

Example:

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: checkout-api
  namespace: checkout
  labels:
    app.kubernetes.io/name: checkout
    app.kubernetes.io/part-of: shop
  annotations:
    avalok.io/enabled: "true"
    avalok.io/service: checkout-api
    avalok.io/labels: "team=payments,tier=api,env=prod"
    avalok.io/container: app
spec:
  # ...
```

Or from the command line:

```bash
kubectl -n checkout annotate deployment/checkout-api \
  avalok.io/enabled="true" \
  avalok.io/labels="team=payments,tier=api"
```

### Labels on discovered sources

A discovered source gets:

| Label | From |
|---|---|
| `avalok.io/cluster` | The connection's cluster name. |
| `avalok.io/namespace` | The workload's namespace. |
| `app.kubernetes.io/part-of`, `app.kubernetes.io/component`, `app.kubernetes.io/instance` | Copied from the workload's labels, if set. |
| Everything in `avalok.io/labels` | The annotation. |
| Labels on the connection (for example `env=prod`) | Inherited. |
| `avalok.io/kind`, `avalok.io/connection`, `avalok.io/service` | Set by Avalok. |

The annotation can't set the reserved `avalok.io/*` labels: such keys in `avalok.io/labels` are ignored, so a team can't relabel its workload into another team's cluster or namespace. Services also get `app.kubernetes.io/part-of` as a label, if set.

In the UI, discovered sources can only have their **labels** and **service** changed; everything else is owned by the annotation. If you delete a discovered source in the UI, it comes back on the next scan as long as the annotation is there.

## Remote clusters with the agent

Reading a cluster over its API server needs network access to it. When that isn't possible (private API endpoints, clusters behind NAT, on-premises, edge), install the **cluster-mode agent** in that cluster instead. It connects **out** to Avalok over WebSocket (port 443), so nothing needs to reach the cluster.

1. In Avalok, go to **Fleet → Agents → Enroll agents** and create an enrollment token.
2. Install the `avalok-agent` chart in the remote cluster:

   ```bash
   helm install avalok-agent oci://ghcr.io/avalokhq/charts/avalok-agent \
     -n avalok-agent --create-namespace \
     --set server=https://avalok.example.com \
     --set name=prod-eks \
     --set token=ave_xxxxxxxxxxxxxxxx \
     --set labels.env=prod
   ```

3. Check that it connected: `kubectl -n avalok-agent logs deploy/avalok-agent -f`. Within a minute the agent shows as online under **Fleet → Agents**. Use **Add sources** on it to pick namespaces and workloads, the same way as for a cluster connection.

| Value | Required | What it is |
|---|---|---|
| `server` | Yes | Avalok's public URL, exactly as users open it. |
| `name` | Yes | Name of this cluster in Avalok, unique per server (for example `prod-eks`). |
| `token` | First install | The one-time enrollment token. Or put it in a Secret and set `existingSecret` (key `existingSecretKey`, default `token`), which is better for GitOps. |
| `labels` | No | Labels added to this cluster's sources, for example `env: prod`. Product label rules can select on these. |
| `rbac.clusterWide` | No | `true` (default): read every namespace. `false`: only the namespaces in `rbac.namespaces` (default: the release namespace). |
| `proxy` | No | `""` uses `HTTPS_PROXY`/`NO_PROXY` from `extraEnv`, `none` connects directly, or a proxy URL. |
| `tls.caSecret` | No | A Secret with your CA certificate (key `ca.crt`) when Avalok uses a private CA. |
| `stateSecretName` | No | Where the agent keeps its identity after enrolling. Default `<release>-state`. The chart creates this Secret (empty) and keeps it on uninstall. |
| `resources` | No | Default request 50m / 64Mi, limit 512Mi. Memory grows with the number of pods tailed at once. |

After enrolling, the agent keeps its identity (agent ID and secret) in the state Secret, so it survives rescheduling without a volume and the token is no longer needed. The chart creates that Secret empty and keeps it on uninstall, so a reinstall keeps the identity. If the Secret is deleted, run `helm upgrade` to recreate it, then delete the agent in **Fleet → Agents** and enroll again with a new token. The agent's ServiceAccount is read-only (namespaces, pods, pod logs, workloads) plus get and update on its own state Secret; it can't create Secrets.

Common problems show in the agent's logs:

| Log message | Fix |
|---|---|
| `x509: certificate signed by unknown authority` | Set `tls.caSecret` to a Secret with your CA. |
| `token expired` or `token already used` | Create a new token, then `helm upgrade avalok-agent ... --reuse-values --set token=<new token>`. |
| `no such host` or timeouts | The cluster can't reach Avalok. Check egress rules, or set `proxy`. |

See also [VM agent]({{< relref "/docs/sources/vm-agent" >}}) for how agents work and [Troubleshooting: agents]({{< relref "/docs/troubleshooting/agents" >}}).

## Tips

- **Put `env` on the connection**, not on every workload. Every source inherits it.
- **Large clusters:** raise `max_streams` only if many people tail many different workloads at once; it doesn't limit the number of viewers per workload.
- **CronJobs and Jobs:** a tail waits for the next pod to start. Use **tail** mode to see the most recent run's history first.
- **Pods with many containers:** set `avalok.io/container` so people see the app, not the sidecar.
- **Restarts:** after a container restarts, Avalok follows the new instance. The previous instance's last lines are in the history.
