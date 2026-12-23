---
weight: 210
title: "Kubernetes (Helm)"
description: "Install Avalok on any Kubernetes cluster with the Helm chart."
icon: "cloud"
---

# Install on Kubernetes with Helm

This is the recommended way to run Avalok in production. It works on any conformant cluster: EKS, AKS, GKE, OpenShift, Rancher, k3s or kind. For cloud-specific extras (workload identity, cloud load balancers, managed PostgreSQL) also read the [EKS]({{< relref "/docs/install/eks" >}}) or [AKS]({{< relref "/docs/install/aks" >}}) guide.

{{% alert context="info" %}}
**What you'll need**

- A Kubernetes cluster, version 1.27 or newer, and `kubectl` access with permission to create namespaces, ClusterRoles and ClusterRoleBindings.
- Helm 3.12 or newer (`helm version`).
- An ingress controller (for example ingress-nginx) or a Gateway API implementation, and a DNS name for Avalok, for example `avalok.example.com`.
- A TLS certificate for that name, or cert-manager to issue one.
- A default StorageClass if you use the bundled PostgreSQL (`kubectl get storageclass`).

Time: about 15 minutes.
{{% /alert %}}

## Step 1: Install the chart

The chart is published as an OCI artifact, so there is no `helm repo add` step.

```bash
helm install avalok oci://ghcr.io/avalokhq/charts/avalok \
  -n avalok --create-namespace \
  --set publicUrl=https://avalok.example.com
```

What you get with the defaults:

- Avalok in **`allInOne`** mode: one Deployment with a single pod running the `all` role (api + hub + worker) and an in-process message broker.
- A **bundled PostgreSQL** StatefulSet (`avalok-postgresql-0`) with a 10 Gi PersistentVolumeClaim.
- A **migrate** init container that creates or upgrades the database schema before Avalok starts.
- A Secret **`avalok-secrets`** with a random **encryption key (KEK)** and a random password for the local `admin` user. It's created once, reused on every upgrade, and kept when you uninstall.
- A read-only **ClusterRole** so Avalok can discover and tail workloads in this cluster.

`publicUrl` is the address people type in their browser. Avalok uses it for SSO redirect URIs, secure cookies and the agent install commands. Always set it (or set `ingress.host`, from which it's derived).

{{% alert context="info" %}}
The resource names above assume the release is called `avalok`. With another release name, `avalok` is replaced by `<release>-avalok` (unless the release name already contains `avalok`). `helm install` prints the exact commands for your release.
{{% /alert %}}

## Step 2: Wait for it to be ready

```bash
kubectl -n avalok rollout status deploy/avalok --timeout=5m
kubectl -n avalok get pods
```

All pods should be `Running` and `READY 1/1`. If the Avalok pod stays in `Init`, the migrate container is waiting for the database: `kubectl -n avalok logs deploy/avalok -c migrate`. See [Troubleshooting: installation]({{< relref "/docs/troubleshooting/installation" >}}).

## Step 3: Get the admin password

```bash
kubectl -n avalok get secret avalok-secrets -o jsonpath='{.data.adminPassword}' | base64 -d; echo
```

The password is applied on the first start only. Change it in the UI afterwards.

## Step 4: Expose Avalok

Avalok listens on port **8080** for the UI, API and WebSockets. Choose one option.

**Option A: Ingress (most common).** Create a `values.yaml`:

```yaml
publicUrl: https://avalok.example.com

ingress:
  enabled: true
  className: nginx
  host: avalok.example.com
  annotations:
    cert-manager.io/cluster-issuer: letsencrypt
    # Long-lived WebSockets for live tail and agents:
    nginx.ingress.kubernetes.io/proxy-read-timeout: "3600"
    nginx.ingress.kubernetes.io/proxy-send-timeout: "3600"
  tls:
    enabled: true
    secretName: avalok-tls
```

Apply it:

```bash
helm upgrade avalok oci://ghcr.io/avalokhq/charts/avalok -n avalok -f values.yaml
```

Then point DNS for `avalok.example.com` at your ingress controller's address (`kubectl -n ingress-nginx get svc`).

**Option B: try it without DNS.** Port-forward from your machine:

```bash
kubectl -n avalok port-forward svc/avalok 8080:8080
```

Open `http://localhost:8080`. SSO won't work this way unless `publicUrl` is `http://localhost:8080`.

{{% alert context="warning" %}}
Live tail and agents use WebSockets that stay open for a long time. Most ingress controllers and cloud load balancers close idle connections after 60 seconds by default. Raise the timeout to at least 3600 seconds, as shown above. See [WebSockets and proxies]({{< relref "/docs/troubleshooting/websockets-and-proxies" >}}) for ALB, Application Gateway, Traefik and HAProxy.
{{% /alert %}}

## Step 5: Sign in

1. Open `https://avalok.example.com`.
2. Sign in as `admin` with the password from Step 3.
3. Go to **Admin → Diagnostics**. Every check should be green. The "Kubernetes in-cluster access" check shows how many namespaces Avalok can read.

## Step 6: Show this cluster's workloads

Avalok reads the cluster it runs in with its own ServiceAccount. Check **Fleet → Connections** for a Kubernetes connection using **In-cluster service account**; if there isn't one, add it (**Add connection → Kubernetes**, Authentication **In-cluster service account**, nothing else to fill in). To make workloads appear in the catalog, annotate them:

```bash
kubectl -n checkout annotate deployment/checkout-api avalok.io/enabled="true"
```

Within about 30 seconds `checkout-api` shows up in the **Catalog**. See [Kubernetes sources]({{< relref "/docs/sources/kubernetes" >}}) for every annotation, and for adding other clusters.

## Step 7: Set up SSO and access

1. [Configure OIDC]({{< relref "/docs/authentication/oidc" >}}) or [SAML]({{< relref "/docs/authentication/saml" >}}) in values (`auth.oidc`, `auth.saml`) or in the UI, and set `auth.adminGroups` to your platform team's group.
2. Create [products]({{< relref "/docs/using/products" >}}), then [teams and access grants]({{< relref "/docs/access-control/teams-and-access" >}}).
3. When SSO works, consider [turning off local sign-in]({{< relref "/docs/authentication/local-admin-and-recovery" >}}) with `auth.local: false`.

## Common customisations

### Use an external PostgreSQL

```yaml
postgresql:
  bundled:
    enabled: false
  external:
    host: mydb.example.internal
    port: 5432
    database: avalok
    username: avalok
    existingSecret: avalok-db      # a Secret with key "password"
    sslmode: require
```

```bash
kubectl -n avalok create secret generic avalok-db --from-literal=password='S3cure!'
```

Full guide: [External database]({{< relref "/docs/install/external-database" >}}).

### Bring your own encryption key

To manage the KEK and admin password yourself (for example from a vault through External Secrets Operator, or with Argo CD, which can't reuse generated values), create the Secret first and point the chart at it:

```bash
kubectl -n avalok create secret generic avalok-keys \
  --from-literal=kek="$(openssl rand -base64 32)" \
  --from-literal=adminPassword="$(openssl rand -base64 18)"
```

```yaml
secrets:
  existingSecret: avalok-keys
  kekKey: kek                    # defaults shown
  adminPasswordKey: adminPassword
```

The KEK must never change after the first install (to replace it, see [rotating the key]({{< relref "/docs/operations/security" >}}#rotate-the-encryption-key)).

### Restrict Avalok to some namespaces

By default Avalok can read pods and logs in all namespaces. To limit it:

```yaml
rbac:
  clusterWide: false
  namespaces: [checkout, payments, orders]
```

### Distributed mode for large installs

For high availability or when one pod isn't enough, split the roles. NATS is bundled automatically:

```yaml
mode: distributed
api:
  autoscaling: { enabled: true, minReplicas: 2, maxReplicas: 10 }
hub:
  replicas: 3
worker:
  replicas: 2
postgresql:
  bundled:
    enabled: false
  external: { ... }   # use a managed database with distributed mode
```

See [Scaling and sizing]({{< relref "/docs/operations/scaling-and-sizing" >}}) and [High availability]({{< relref "/docs/operations/high-availability" >}}).

### Workload identity for cloud storage

So Avalok can read S3, Azure Blob or GCS (and EKS or AKS clusters) without keys:

```yaml
workloadIdentity:
  aws:
    roleArn: arn:aws:iam::111122223333:role/avalok      # IRSA (with EKS Pod Identity, set nothing)
  azure:
    enabled: true
    clientId: 00000000-0000-0000-0000-000000000000      # adds the annotation and pod label
  gcp:
    serviceAccount: avalok@my-project.iam.gserviceaccount.com
```

Every value is described in [Helm values]({{< relref "/docs/configuration/helm-values" >}}).

## Uninstall

```bash
helm uninstall avalok -n avalok
```

What is kept on purpose:

- The **`avalok-secrets`** Secret (KEK and admin password) and, with the bundled database, the **`avalok-postgresql`** password Secret. Both are annotated `helm.sh/resource-policy: keep`. Without the KEK, credentials stored in the database can't be decrypted if you reinstall.
- The bundled PostgreSQL **PersistentVolumeClaim**, which also needs the same password.

To remove everything, including all data:

```bash
kubectl delete namespace avalok
```

{{% alert context="danger" %}}
Deleting the namespace deletes the database and the encryption key. Back them up first if you might want them again. See [Backup and restore]({{< relref "/docs/operations/backup-and-restore" >}}).
{{% /alert %}}

## Next steps

- [Upgrading]({{< relref "/docs/install/upgrading" >}})
- [Monitoring]({{< relref "/docs/operations/monitoring" >}})
- [Security hardening]({{< relref "/docs/operations/security" >}})
