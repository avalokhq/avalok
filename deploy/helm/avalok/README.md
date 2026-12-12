# Avalok Helm chart

Runs [Avalok](https://github.com/avalokhq/avalok) on Kubernetes 1.27+ (1.30+ recommended).

- **allInOne** (default): one Avalok pod plus PostgreSQL. This is enough for most teams.
- **distributed**: separate `api`, `hub` and `worker` tiers with NATS, for high availability and large fleets.

## Quick start

```bash
helm install avalok oci://ghcr.io/avalokhq/charts/avalok -n avalok --create-namespace
kubectl -n avalok rollout status deploy/avalok
kubectl -n avalok port-forward svc/avalok 8080:8080
```

Open http://localhost:8080 and log in as **admin**. To get the password:

```bash
kubectl -n avalok get secret avalok-secrets -o jsonpath='{.data.adminPassword}' | base64 -d; echo
```

To expose Avalok on a host name with TLS (ingress-nginx and cert-manager):

```bash
helm upgrade --install avalok oci://ghcr.io/avalokhq/charts/avalok -n avalok --create-namespace \
  --set ingress.enabled=true --set ingress.className=nginx \
  --set ingress.host=avalok.example.com --set ingress.tls.enabled=true \
  --set-string ingress.annotations.cert-manager\.io/cluster-issuer=letsencrypt-prod
```

`publicUrl` is derived from `ingress.host`, which gives `https://avalok.example.com` here. Always open Avalok at that address: SSO and the cross-site protection depend on it.

Every value is documented in [values.yaml](values.yaml). To see the defaults:

```bash
helm show values oci://ghcr.io/avalokhq/charts/avalok
```

## What gets installed

| Object | When | Notes |
|---|---|---|
| Deployment `avalok` | allInOne | One pod (`role=all`). |
| Deployments `avalok-api` / `-hub` / `-worker` | distributed | The api tier uses an HPA. The hub and worker tiers have a fixed replica count. Each tier has a PodDisruptionBudget. |
| StatefulSet `avalok-postgresql` | `postgresql.bundled.enabled` (default) | Single PostgreSQL 17 instance on a PVC, with no automatic backups. |
| StatefulSet `avalok-nats` | distributed, unless `nats.url` is set | Core NATS only. No persistence. |
| Secret `avalok-secrets` | unless `secrets.existingSecret` is set | Holds the encryption key and the admin password. Generated once, **kept on uninstall**. |
| Secret `avalok-config` | always | Holds `config.yaml` (sign-in providers and extra settings). It contains no secrets. |
| ClusterRole (or Roles) | `rbac.create` | Read access to pods, logs and workloads, so Avalok can tail this cluster. |
| Ingress / HTTPRoute | when enabled | In distributed mode, `/agent/v1/connect` is routed to the hubs. |

On every start, a `migrate` init container applies database migrations. It takes a lock, so rolling updates and multiple replicas are safe.

The port layout:

- **8080** serves the UI, API and WebSocket traffic.
- **9090** serves metrics, the health probes and the hub RPC. It is internal and is never exposed through the Service or Ingress.

## Production checklist

1. **Use a managed PostgreSQL** with backups (RDS/Aurora, Azure Flexible Server, Cloud SQL, CloudNativePG):

   ```yaml
   postgresql:
     bundled:
       enabled: false
     external:
       host: mydb.abc123.eu-west-1.rds.amazonaws.com
       existingSecret: avalok-db        # kubectl -n avalok create secret generic avalok-db --from-literal=password=...
       sslmode: require
   ```

2. **Keep the encryption key in your own secret store** (External Secrets, Sealed Secrets, Vault):

   ```bash
   kubectl -n avalok create secret generic avalok-secrets \
     --from-literal=kek="$(openssl rand -base64 32)" \
     --from-literal=adminPassword="$(openssl rand -hex 12)"
   ```

   Then set `secrets.existingSecret: avalok-secrets`. This is required for Argo CD or Flux: `helm template` cannot read back generated secrets, so they would change on every sync.

   **Never lose or change `kek`.** Without it, the credentials Avalok stores can't be decrypted. To rotate it, use `avalok admin rotate-kek`.

3. **Configure SSO**, then set `auth.local: false`. For emergency access:

   ```bash
   kubectl -n avalok exec deploy/avalok -- /avalok admin reset-password
   ```

4. **Pin the version** with `image.tag`, or with `image.digest` to make sure you run exactly the image you verified with cosign.

5. **Switch on monitoring** if you run the Prometheus Operator: `monitoring.serviceMonitor.enabled` and `monitoring.prometheusRule.enabled`.

## Single sign-on

OIDC (Entra ID example). The redirect URI to register is `https://avalok.example.com/auth/sso/entra/callback`.

```bash
kubectl -n avalok create secret generic avalok-oidc --from-literal=client-secret='...'
```

```yaml
auth:
  adminGroups: ["<object-id-of-your-admin-group>"]
  oidc:
    - id: entra
      displayName: Microsoft
      issuer: https://login.microsoftonline.com/<tenant-id>/v2.0
      clientId: <application-client-id>
      clientSecret:
        existingSecret: avalok-oidc
        key: client-secret
```

SAML (Okta example). The ACS URL is `https://avalok.example.com/auth/sso/okta/acs`.

```yaml
auth:
  saml:
    - id: okta
      displayName: Okta
      metadataUrl: https://acme.okta.com/app/abc123/sso/saml/metadata
```

Client secrets never go into values or into the config Secret. Each one is passed as an environment variable from your Secret, and `config.yaml` refers to it as `${AVALOK_OIDC_<n>_CLIENT_SECRET}`.

## Amazon EKS example

This setup uses IRSA, so Avalok can use AWS APIs (S3 logs, EC2 discovery, EKS clusters) without access keys. It also uses an ALB ingress and RDS.

```yaml
# values-eks.yaml
publicUrl: https://avalok.example.com

ingress:
  enabled: true
  className: alb
  host: avalok.example.com
  annotations:
    alb.ingress.kubernetes.io/scheme: internet-facing      # or internal
    alb.ingress.kubernetes.io/target-type: ip
    alb.ingress.kubernetes.io/listen-ports: '[{"HTTPS":443}]'
    alb.ingress.kubernetes.io/certificate-arn: arn:aws:acm:eu-west-1:123456789012:certificate/abc
    alb.ingress.kubernetes.io/load-balancer-attributes: idle_timeout.timeout_seconds=3600
    alb.ingress.kubernetes.io/healthcheck-path: /healthz

workloadIdentity:
  aws:
    roleArn: arn:aws:iam::123456789012:role/avalok

postgresql:
  bundled:
    enabled: false
  external:
    host: avalok.cluster-abc.eu-west-1.rds.amazonaws.com
    existingSecret: avalok-db
    sslmode: require

secrets:
  existingSecret: avalok-secrets
```

```bash
helm upgrade --install avalok oci://ghcr.io/avalokhq/charts/avalok -n avalok --create-namespace -f values-eks.yaml
```

The IAM role's trust policy must allow `system:serviceaccount:avalok:avalok`. If you use EKS Pod Identity instead, leave `roleArn` empty and run `aws eks create-pod-identity-association --cluster-name <c> --namespace avalok --service-account avalok --role-arn <arn>`.

## Azure AKS example

This setup uses Azure Workload Identity (Azure Monitor and Blob logs, VM discovery, AKS clusters), the application routing add-on (managed nginx) and Azure Database for PostgreSQL.

```yaml
# values-aks.yaml
publicUrl: https://avalok.example.com

ingress:
  enabled: true
  className: webapprouting.kubernetes.azure.com
  host: avalok.example.com
  tls:
    enabled: true
    secretName: avalok-tls

workloadIdentity:
  azure:
    enabled: true
    clientId: 00000000-0000-0000-0000-000000000000   # the user-assigned managed identity

postgresql:
  bundled:
    enabled: false
  external:
    host: avalok.postgres.database.azure.com
    username: avalok
    existingSecret: avalok-db
    sslmode: require

secrets:
  existingSecret: avalok-secrets
```

```bash
az identity federated-credential create --name avalok --identity-name <identity> -g <rg> \
  --issuer "$(az aks show -n <cluster> -g <rg> --query oidcIssuerProfile.issuerUrl -o tsv)" \
  --subject system:serviceaccount:avalok:avalok
helm upgrade --install avalok oci://ghcr.io/avalokhq/charts/avalok -n avalok --create-namespace -f values-aks.yaml
```

The cluster needs `--enable-oidc-issuer --enable-workload-identity`.

## Distributed mode

```yaml
mode: distributed
api:
  autoscaling: { enabled: true, minReplicas: 2, maxReplicas: 10 }
hub:
  replicas: 3
nats:
  replicas: 3        # optional: a NATS cluster instead of a single NATS pod
```

The api pods serve the UI and the API, and they fan streams out to browsers. Hubs hold the upstream connections (Kubernetes, SSH, cloud APIs) and the agent connections. A hub serves each source once, however many people watch it. The worker runs discovery, health checks and retention, with one active replica elected through a Kubernetes Lease.

Ingress controllers must keep WebSockets open: set the idle and read timeouts to 3600s or more. The defaults already do this for ingress-nginx.

## Upgrading

```bash
helm upgrade avalok oci://ghcr.io/avalokhq/charts/avalok -n avalok --reuse-values --version <new>
```

Migrations run automatically. Check the release notes before you change a major version.

## Uninstalling

```bash
helm uninstall avalok -n avalok
```

These objects are kept on purpose: `avalok-secrets` (the encryption key), `avalok-postgresql` (the DB password) and the PostgreSQL PVC. Reinstalling under the same release name reuses them. To remove everything, after taking a backup:

```bash
kubectl -n avalok delete secret avalok-secrets avalok-postgresql
kubectl -n avalok delete pvc -l app.kubernetes.io/instance=avalok
```

## Troubleshooting

| Symptom | Check |
|---|---|
| Pod stuck in `Init:0/1` | `kubectl -n avalok logs deploy/avalok -c migrate`. The database is unreachable or rejects the password. |
| `password authentication failed` after a reinstall | The PVC was kept but the password Secret was deleted. Restore the Secret, or delete the PVC (this loses the data). |
| `CrashLoopBackOff` | `kubectl -n avalok logs deploy/avalok -c avalok --previous`, then `kubectl -n avalok exec deploy/avalok -- /avalok doctor`. |
| Login works, then fails with "origin" or CSRF errors | The address in the browser differs from `publicUrl`. |
| Live tail stops after 60s | The ingress idle timeout is too short. See the annotations in `values.yaml`. |
| Pods in other namespaces are not listed | `rbac.clusterWide: false` limits access to `rbac.namespaces`. |
