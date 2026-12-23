---
weight: 320
title: "Helm Values"
description: "Every value of the avalok and avalok-agent Helm charts, what it does and when to change it."
icon: "tune"
---

# Helm values

Put only the values you change into your own file, and install with `-f my-values.yaml`. To see every value with its comments:

```bash
helm show values oci://ghcr.io/avalokhq/charts/avalok > all-values.yaml
```

The chart checks your values before it installs anything. A mistake stops the install with a message that names the value, for example `ingress.enabled is true but ingress.host is empty`.

{{% alert context="info" %}}
In the tables, `<fullname>` is the release name, or `<release>-avalok` when the release name doesn't contain "avalok". With `helm install avalok ...` every name is simply `avalok`.
{{% /alert %}}

## A typical production file

```yaml
mode: distributed
publicUrl: https://avalok.example.com

ingress:
  enabled: true
  className: nginx
  host: avalok.example.com
  annotations:
    cert-manager.io/cluster-issuer: letsencrypt-prod
    nginx.ingress.kubernetes.io/proxy-read-timeout: "3600"
    nginx.ingress.kubernetes.io/proxy-send-timeout: "3600"
    nginx.ingress.kubernetes.io/proxy-body-size: "20m"
  tls:
    enabled: true

auth:
  adminGroups: [platform-admins]
  oidc:
    - id: entra
      displayName: Microsoft
      issuer: https://login.microsoftonline.com/<tenant-id>/v2.0
      clientId: <client-id>
      clientSecret:
        existingSecret: avalok-oidc
        key: client-secret

postgresql:
  bundled:
    enabled: false
  external:
    host: avalok.abc123.eu-west-1.rds.amazonaws.com
    existingSecret: avalok-db
    sslmode: require

networkPolicy:
  enabled: true
monitoring:
  serviceMonitor: { enabled: true }
  prometheusRule: { enabled: true }
```

## Deployment mode

| Value | Default | What it does |
|---|---|---|
| `mode` | `allInOne` | `allInOne`: one pod runs everything. Keep it at 1 replica. Enough for most teams. `distributed`: separate `api`, `hub` and `worker` Deployments plus NATS, for high availability and scale. See [Scaling and sizing]({{< relref "/docs/operations/scaling-and-sizing" >}}). |

## Image

| Value | Default | What it does |
|---|---|---|
| `image.repository` | `ghcr.io/avalokhq/avalok` | Change only for a private mirror. |
| `image.tag` | the chart's `appVersion` | Pin it if you upgrade the chart separately. |
| `image.digest` | `""` | A `sha256:...` digest. When set, it wins over the tag. |
| `image.pullPolicy` | `IfNotPresent` | `Always` only with moving tags. |
| `imagePullSecrets` | `[]` | For private registries: `[{name: my-registry-creds}]`. |
| `nameOverride`, `fullnameOverride` | `""` | Change the generated resource names. |
| `commonLabels` | `{}` | Labels on every resource (team, cost center). |

## Public address

| Value | Default | What it does |
|---|---|---|
| `publicUrl` | `""` | The URL people open, without a trailing slash. Needed for SSO, secure cookies and agent install commands. When empty, it is derived from `ingress.host` (https if `ingress.tls.enabled`) or the first `gatewayAPI.hostnames` entry. Must start with `http://` or `https://`. |

## Server settings

| Value | Default | What it does |
|---|---|---|
| `config.logLevel` | `info` | `debug`, `info`, `warn`, `error`. |
| `config.logFormat` | `json` | `json` for log platforms, `text` for humans. |
| `config.trustedProxies` | `[]` | CIDRs of proxies whose `X-Forwarded-For` is trusted, so the audit log and the per-IP agent enrollment limit use real client IPs. For example `["10.0.0.0/8"]`. |
| `config.settings` | `{}` | Any other server setting, written into the config file as-is (snake_case, same structure as the [config file]({{< relref "/docs/configuration/config-file" >}})). Environment variables still win. |
| `extraEnv` | `[]` | Extra environment variables for Avalok containers, for example `HTTPS_PROXY` or any `AVALOK_*` from the [reference]({{< relref "/docs/configuration/reference" >}}). |
| `extraEnvFrom` | `[]` | For example `[{secretRef: {name: avalok-extra}}]`. |
| `extraVolumes`, `extraVolumeMounts` | `[]` | For example a corporate CA bundle. |

Example `config.settings`:

```yaml
config:
  settings:
    hub:
      buffer_lines: 10000      # history kept per live source (default 5000)
      max_upstreams: 3000      # concurrent upstream tails per hub (default 2000)
    limits:
      streams_per_user: 100    # default 50
    worker:
      audit_retention: 2160h   # 90 days
    database:
      max_conns: 40
```

## Encryption key and admin password

| Value | Default | What it does |
|---|---|---|
| `secrets.existingSecret` | `""` | A Secret you manage (External Secrets, Sealed Secrets, Vault). When empty, the chart creates `<fullname>-secrets` **once** with a random key and admin password. It is kept on `helm uninstall`. Set this for Argo CD or Flux, which can't reuse generated values. |
| `secrets.kekKey` | `kek` | The key holding the encryption key: base64 of 32 random bytes (`openssl rand -base64 32`). Never change it after the first install. |
| `secrets.adminPasswordKey` | `adminPassword` | The key holding the initial `admin` password. Optional in your own Secret. |

{{% alert context="danger" %}}
Back up the encryption key. Without it, every stored credential is unreadable. See [Backup and restore]({{< relref "/docs/operations/backup-and-restore" >}}).
{{% /alert %}}

## Sign-in

| Value | Default | What it does |
|---|---|---|
| `auth.local` | `true` | Username/password sign-in for local users, including the built-in `admin`. Set `false` once SSO works to force everyone through SSO. |
| `auth.bootstrapPassword` | `""` | Initial admin password. Empty = random (shown in the install notes). Used only on first start. |
| `auth.adminGroups` | `[]` | IdP groups whose members are admins. Entra ID sends group object IDs unless configured otherwise. |
| `auth.adminEmails` | `[]` | Emails that become admins on SSO sign-in. |
| `auth.auditorGroups` | `[]` | IdP groups whose members get the **Auditor** account type. |
| `auth.autoCreateUsers` | `true` | Create users on first SSO sign-in, as **Members**. They see nothing until an access grant covers them (directly or through a team). |
| `auth.oidc` | `[]` | OIDC providers. See [OIDC]({{< relref "/docs/authentication/oidc" >}}). |
| `auth.saml` | `[]` | SAML providers. See [SAML]({{< relref "/docs/authentication/saml" >}}). |

OIDC provider fields: `id` (lowercase letters, digits and dashes, max 31 characters; never change it), `displayName`, `issuer`, `clientId`, `clientSecret.existingSecret` and `clientSecret.key`, `scopes` (default `[openid, profile, email]`), `groupsClaim` (`groups`), `emailClaim` (`email`), `trustEmail` (`false`; treat the provider's emails as verified, see [OIDC]({{< relref "/docs/authentication/oidc" >}})).

SAML provider fields: `id`, `displayName`, `metadataUrl` or `metadataXml`, `entityId`, `groupsAttribute`, `emailAttribute`, `trustEmail` (`false`; without it SAML emails never link to existing accounts), `nameAttribute`, `signRequests`, and `spCertificate.existingSecret` / `certKey` / `keyKey` (a `kubernetes.io/tls` Secret, only with `signRequests: true`).

## PostgreSQL

### Bundled

| Value | Default | What it does |
|---|---|---|
| `postgresql.bundled.enabled` | `true` | One PostgreSQL pod with a volume. Fine for trials and small installs. It has no automatic backups. |
| `postgresql.bundled.image.*` | `postgres:17-alpine` | Image of the bundled database. |
| `postgresql.bundled.database`, `.username` | `avalok` | Database and user names. |
| `postgresql.bundled.existingSecret` | `""` | Secret with the password. Empty = the chart creates `<fullname>-postgresql` once, and keeps it. |
| `postgresql.bundled.passwordKey` | `password` | The key in that Secret. |
| `postgresql.bundled.persistence.size` | `10Gi` | Grows mainly with the audit log. |
| `postgresql.bundled.persistence.storageClass` | `""` | Empty = the cluster default. |
| `postgresql.bundled.resources` | 100m / 256Mi, limit 1Gi | Database pod resources. |
| `postgresql.bundled.nodeSelector`, `tolerations`, `affinity` | empty | Scheduling. |

### External

Set `postgresql.bundled.enabled: false` and fill these. See [External database]({{< relref "/docs/install/external-database" >}}).

| Value | Default | What it does |
|---|---|---|
| `postgresql.external.host` | `""` | Required. The database host name. |
| `postgresql.external.port` | `5432` | |
| `postgresql.external.database`, `.username` | `avalok` | |
| `postgresql.external.password` | `""` | Plain text (stored in a Secret by the chart). Prefer `existingSecret`. |
| `postgresql.external.existingSecret` | `""` | Secret with the password, for example from External Secrets. |
| `postgresql.external.passwordKey` | `password` | |
| `postgresql.external.urlKey` | `""` | Key holding a full `postgres://` URL that replaces all fields above. For CloudNativePG's `<cluster>-app` Secret, use `uri`. |
| `postgresql.external.sslmode` | `require` | `disable`, `require`, `verify-ca`, `verify-full`. Managed databases need at least `require`. |
| `postgresql.external.sslRootCert.secretName`, `.key` | `""`, `ca.crt` | CA bundle for `verify-ca` / `verify-full` (for RDS, `global-bundle.pem`). |

## Migrations

| Value | Default | What it does |
|---|---|---|
| `migrations.enabled` | `true` | Runs `avalok migrate` as the `migrate` init container. A database lock makes parallel starts safe. |
| `migrations.wait` | `5m` | How long it waits for the database and the lock. |
| `migrations.resources` | 50m / 64Mi, limit 256Mi | |

## NATS (distributed mode)

| Value | Default | What it does |
|---|---|---|
| `nats.enabled` | `false` | Turned on automatically in `distributed` mode unless `nats.url` is set. Only core NATS, no persistence. |
| `nats.url` | `""` | Use an existing NATS, for example `nats://nats.nats.svc:4222`. |
| `nats.replicas` | `1` | `3` forms a cluster. One is fine: clients reconnect within seconds. |
| `nats.image.*`, `resources`, scheduling | `nats:2-alpine`, 50m / 64Mi, limit 256Mi | |

## Per-tier settings

| Value | Default | What it does |
|---|---|---|
| `allInOne.resources` | 100m / 256Mi, limit 1Gi | Memory grows with live sources: about 5 MB per actively viewed source. No CPU limit, on purpose. |
| `api.replicas` | `2` | When autoscaling is off. |
| `api.autoscaling.enabled` | `true` | HPA on CPU (needs metrics-server). `minReplicas` 2, `maxReplicas` 10, `targetCPUUtilizationPercentage` 70. |
| `api.resources` | 100m / 128Mi, limit 512Mi | |
| `api.pdb` | `minAvailable: 1` | |
| `hub.replicas` | `2` | Add hubs when one runs out of memory or CPU, or reaches `max_upstreams`. |
| `hub.resources` | 200m / 256Mi, limit 2Gi | |
| `hub.pdb` | `maxUnavailable: 1` | |
| `worker.replicas` | `2` | One leader, one standby. |
| `worker.resources` | 50m / 128Mi, limit 512Mi | |
| `worker.pdb` | `maxUnavailable: 1` | |

Each tier (and `allInOne`) also takes `podAnnotations`, `podLabels`, `nodeSelector`, `tolerations` and `affinity`, merged on top of the shared ones below.

## Shared pod settings

| Value | Default | What it does |
|---|---|---|
| `podAnnotations`, `podLabels` | `{}` | On every Avalok pod. |
| `nodeSelector`, `tolerations`, `affinity` | empty | Scheduling for every Avalok pod. |
| `priorityClassName` | `""` | |
| `defaultTopologySpread` | `true` | Spread each tier across zones and nodes (best effort). |
| `topologySpreadConstraints` | `[]` | Your own constraints instead. |
| `podSecurityContext` | non-root, uid 65532, `RuntimeDefault` seccomp | Compatible with the "restricted" Pod Security Standard. |
| `securityContext` | read-only root, no privilege escalation, all capabilities dropped | |
| `tmpSizeLimit` | `1Gi` | Size of the `/tmp` emptyDir (temporary files, decompressing downloads). |
| `terminationGracePeriodSeconds` | `30` | Time to drain WebSockets on shutdown. |
| `preStopSleepSeconds` | `5` | Wait before draining so load balancers stop sending traffic. Raise it behind slow load balancers. |
| `probes.startup` | every 5 s, 60 failures | `/livez` on port 9090. |
| `probes.liveness` | every 10 s, timeout 3 s, 6 failures | `/livez`. |
| `probes.readiness` | every 5 s, timeout 3 s, 3 failures | `/readyz`: fails when the database or broker is unreachable. |

## Networking

| Value | Default | What it does |
|---|---|---|
| `service.type` | `ClusterIP` | `LoadBalancer` exposes Avalok directly; terminate TLS on the load balancer and set `publicUrl`. |
| `service.port` | `8080` | |
| `service.annotations` | `{}` | |
| `ingress.enabled` | `false` | Create an Ingress. |
| `ingress.className` | `""` | `nginx`, `traefik`, `alb`, `azure-application-gateway`. Empty = the cluster default. |
| `ingress.host` | `""` | Required when enabled. |
| `ingress.annotations` | ingress-nginx timeouts of 3600 s and body size 20m | Live tail needs long idle timeouts. If you replace the annotations, keep equivalent timeouts. See [WebSockets and proxies]({{< relref "/docs/troubleshooting/websockets-and-proxies" >}}). |
| `ingress.tls.enabled` | `false` | Serve HTTPS; also makes the derived `publicUrl` https. |
| `ingress.tls.secretName` | `<fullname>-tls` | The certificate Secret (cert-manager fills it). |
| `gatewayAPI.enabled` | `false` | Create an HTTPRoute instead of an Ingress. |
| `gatewayAPI.parentRefs` | `[]` | For example `[{name: public-gateway, namespace: gateway-system, sectionName: https}]`. |
| `gatewayAPI.hostnames` | `[]` | The first one forms the default `publicUrl`. |

## Identity and RBAC

| Value | Default | What it does |
|---|---|---|
| `serviceAccount.create` | `true` | The account Avalok uses to read this cluster and to reach cloud APIs with workload identity. |
| `serviceAccount.name` | `<fullname>` | Set it with `create: false` to use an existing one. |
| `serviceAccount.annotations` | `{}` | Extra annotations. |
| `workloadIdentity.aws.roleArn` | `""` | IRSA role. With EKS Pod Identity, leave it empty and create a pod identity association instead. See [EKS]({{< relref "/docs/install/eks" >}}). |
| `workloadIdentity.azure.enabled`, `.clientId`, `.tenantId` | off | Azure Workload Identity. See [AKS]({{< relref "/docs/install/aks" >}}). |
| `workloadIdentity.gcp.serviceAccount` | `""` | Google service account email for GKE Workload Identity. |
| `rbac.create` | `true` | Read access to pods, logs and workloads in this cluster. |
| `rbac.clusterWide` | `true` | `false`: Roles only in `rbac.namespaces` (or the release namespace). |
| `rbac.namespaces` | `[]` | |
| `rbac.extraRules` | `[]` | Extra rules, for example to read events. |
| `networkPolicy.enabled` | `false` | Allow traffic to Avalok, PostgreSQL and NATS only from where it's needed. See [Security]({{< relref "/docs/operations/security" >}}#network-policies). |
| `networkPolicy.ingressFrom` | `[]` | Who may reach port 8080 (your ingress controller). Empty = anyone. |
| `networkPolicy.metricsFrom` | `[]` | Who may scrape port 9090 (Prometheus). |

## Monitoring

| Value | Default | What it does |
|---|---|---|
| `monitoring.serviceMonitor.enabled` | `false` | Scrape `/metrics` on 9090. Needs the Prometheus Operator CRDs. |
| `monitoring.serviceMonitor.interval` | `30s` | |
| `monitoring.serviceMonitor.labels` | `{}` | Labels your Prometheus selects by, for example `{release: kube-prometheus-stack}`. |
| `monitoring.prometheusRule.enabled` | `false` | Alerts. See [Monitoring]({{< relref "/docs/operations/monitoring" >}}). |
| `monitoring.prometheusRule.upstreamErrorsPerSecond` | `1` | Threshold for the hub upstream errors alert. |
| `monitoring.prometheusRule.wsDroppedLinesPerSecond` | `500` | Threshold for the WebSocket drops alert. |
| `monitoring.grafanaDashboard.enabled` | `false` | A dashboard ConfigMap for the Grafana sidecar. |
| `monitoring.grafanaDashboard.namespace` | release namespace | The sidecar must watch it. |
| `monitoring.grafanaDashboard.labels` | `grafana_dashboard: "1"` | |

## The avalok-agent chart

Installs the [cluster agent]({{< relref "/docs/sources/kubernetes" >}}#remote-clusters-with-the-agent) in a cluster Avalok can't reach directly. Needs Kubernetes 1.27 or newer.

```bash
helm install avalok-agent oci://ghcr.io/avalokhq/charts/avalok-agent \
  -n avalok-agent --create-namespace \
  --set server=https://avalok.example.com \
  --set name=prod-eks \
  --set token=<enrollment token> \
  --set labels.env=prod
```

| Value | Default | What it does |
|---|---|---|
| `server` | `""` | Required. Avalok's public URL. |
| `name` | `""` | Required. The cluster's name in Avalok, unique per server. |
| `token` | `""` | One-time enrollment token. Not needed after enrolling. |
| `existingSecret`, `existingSecretKey` | `""`, `token` | Your own Secret holding the token (for GitOps). |
| `labels` | `{}` | Labels on this cluster's sources. Product label rules can select on them to put sources in products; access then comes from grants on those products. |
| `stateSecretName` | `<release>-state` | Where the agent keeps its identity after enrolling. The chart creates it (empty) and keeps it on uninstall; the agent may only read and update it. Deleting it means running `helm upgrade` to recreate it, then enrolling again with a new token. |
| `proxy` | `""` | `""` uses `HTTPS_PROXY` / `NO_PROXY` from `extraEnv`; `none` connects directly; or a URL like `http://proxy.corp:3128`. |
| `tls.caSecret`, `tls.caSecretKey` | `""`, `ca.crt` | A CA certificate (PEM) to trust, when Avalok uses a private CA. |
| `tls.insecureSkipVerify` | `false` | Testing only. |
| `logLevel` | `info` | |
| `image.repository` | `ghcr.io/avalokhq/avalok-agent` | |
| `rbac.create`, `rbac.clusterWide`, `rbac.namespaces`, `rbac.extraRules` | `true`, `true`, `[]`, `[]` | Read access to pods and logs: everywhere, or only in the listed namespaces. |
| `resources` | 50m / 64Mi, limit 512Mi | |
| `nodeSelector` | `kubernetes.io/os: linux` | |
| `extraEnv`, `extraEnvFrom`, `extraVolumes`, `extraVolumeMounts` | empty | |
| `podSecurityContext`, `securityContext` | non-root (uid 65532), read-only | |
