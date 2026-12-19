# Avalok v2: Enterprise Architecture

Status: **Proposal**, awaiting sign-off. This is a clean v2; a one-time importer brings over old workspace YAML and credentials.

## 1. Goals and non-goals

**Goals**
- Live-tail logs and read stored log files for **100+ users** across **1,000+ APIs**, scaling horizontally beyond that.
- **Sources:**
  - Kubernetes: EKS, AKS, GKE, or any cluster.
  - VMs on EC2, Azure or on-prem: files, journald, Docker/containerd, IIS and Windows Event Log.
  - Object storage: S3, Azure Blob, Azure Files and GCS.
- **Kubernetes-native.** Kubernetes is the primary platform, installed with Helm. Docker and Podman run the same images for single-node or evaluation installs.
- **Enterprise baseline:**
  - OIDC and SAML 2.0 SSO, with group-based access.
  - Audit logging and encrypted secrets.
  - Zero-downtime upgrades and full observability.

**Non-goals (v2)**
- **No log ingestion, storage or indexing.** Avalok does not become Loki, Elastic or ClickHouse. Logs pass through memory only. This is a deliberate product and compliance advantage: no log data at rest.
- No historical search across time ranges, beyond reading the files that already exist in object storage or on VMs.

**What is removed:**
- The `tail` command.
- The `serve` share mode with tokens.
- The `server start/init/deploy/install` modes.
- Self-registration and the approval flow.
- The workspace-YAML-as-database model.
- Bearer tokens stored in `localStorage`.

There is one product: a multi-user server.

## 2. Why the current design can't scale

| Today | Impact at 100 users / 1,000 APIs | v2 answer |
|---|---|---|
| Every viewer opens its own upstream connection (SSH session or Kubernetes log stream) | Load grows with viewers, not sources; Kubernetes API servers and VMs get hammered | **Stream hub**: one upstream per source, fanned out to all viewers |
| Service lists run one live `/check` per row | Opening a list fires about 1,000 parallel connections | Health comes from informers, agent heartbeats and a cached worker; the UI only reads |
| Health loop is sequential, 5s per check inside a 30s budget | It never finishes | Event-driven health plus a bounded-concurrency worker |
| Each workspace is one JSONB blob, no pagination | Every request decodes everything | Relational catalog, cursor pagination, trigram search |
| Process-local state: rate limit, download tickets, counters, health cache | A second replica breaks things | Stateless API pods; shared state in Postgres or NATS |
| Plaintext credentials in Postgres | Fails any security review | Envelope encryption, workload identity, external secrets |
| Inbound SSH/WinRM with stored keys | Security teams push back; needs inbound firewall rules | **Outbound agent** by default; agentless kept as a fallback |
| Pod list is snapshotted when a stream starts | Rollouts and restarts vanish from open streams | Informer-driven streams follow pod lifecycle |
| No metrics, no readiness check, no WebSocket drain, no client reconnect | Blind operations; every deploy drops every stream | Prometheus/OTel, probes, graceful drain plus resumable streams |

## 3. Architecture

```
                         ┌───────────────── Ingress / Gateway API (TLS) ─────────────────┐
  Browser (SSO cookie) ──┤  /            → web (static, served by api)                   │
                         │  /api/v1, /ws → api                                           │
                         └───────────────────────────────────────────────────────────────┘
                                   │                                 ▲
                         ┌─────────▼─────────┐   NATS (core)   ┌─────┴─────────────┐
                         │ api   (stateless) │◀───────────────▶│ hub  (stateful-ish)│
                         │ authn/z, REST,    │  interest,      │ 1 upstream/source,│
                         │ WS fan-out to     │  log frames     │ ring buffers,     │
                         │ browsers          │                 │ connectors        │
                         └─────────┬─────────┘                 └──┬──────┬──────┬──┘
                                   │                              │      │      │
                         ┌─────────▼─────────┐        K8s API ◀───┘      │      └──▶ S3 / Blob / Files / GCS
                         │ Postgres          │◀── worker (leader)        │
                         │ catalog, users,   │    discovery, health,     ▼
                         │ audit, secrets(enc)│   cleanup        agent gateway (gRPC, mTLS)
                         └───────────────────┘                     ▲              ▲
                                                                   │ outbound     │ outbound
                                                        avalok-agent (VM)   avalok-agent (cluster mode,
                                                        EC2 / Azure VM      remote EKS/AKS)
```

### 3.1 Components (one image, selected by `--role`)

| Role | Replicas | Responsibility |
|---|---|---|
| **api** | 2+ (HPA) | Serves the SPA, `/api/v1` REST (OpenAPI), SSO login, sessions, authorization, and WebSocket termination for browsers. Subscribes to NATS for the sources its clients are watching and fans frames out with per-client bounded buffers. Holds no state of its own. |
| **hub** | 2+ (HPA) | Owns upstream connections. For each active source it runs one connector, keeps a ring buffer (default 5,000 lines or 5 MB) and publishes frames to NATS. It hosts the **agent gateway** (gRPC over HTTP/2, mTLS) that agents dial into. |
| **worker** | 2 (one active, chosen by a Kubernetes Lease) | Discovery: Kubernetes informers and EC2 / Azure VM inventory by tags. Health aggregation, agent fleet status, session and audit retention, scheduled jobs. |
| **migrate** | Helm Job | Runs schema migrations and bootstrap (admin groups, encryption key check) once per install or upgrade. |
| **all** | 1 | All roles in one process with an in-process broker. Used by Docker/Podman installs. |

Separate binary: **`avalok-agent`** (Linux and Windows), in `vm` or `cluster` mode.

### 3.2 Streaming data path
1. The browser opens `wss://…/ws` with its session cookie. Cookies ride the WebSocket handshake, so no token ever appears in a URL or subprotocol. It then sends `subscribe {sourceId, mode: tail|head|live, resumeFrom?}`.
2. The api pod authorizes the request (§5). It finds the **owner hub** with rendezvous hashing of `sourceId` over the live hub set, taken from NATS presence. Agent sources are owned by whichever hub holds that agent's connection. The api pod then sends `interest(sourceId)` to that hub.
3. The hub starts the connector if it isn't already running. It replies with the ring-buffer history and publishes new frames on `logs.<sourceId>`.
4. The api pod subscribes once per source, whatever its number of browsers, and writes to each browser through a **bounded per-client queue**. When a queue is full, the oldest lines are dropped and a `skipped: N` marker is sent, so one slow browser can never stall the source.
5. Interest is a lease that the api renews every 15s. The hub stops the upstream **60s after the last interest expires**.
6. Every frame carries a monotonic `seq`. On reconnect (after a deploy, network blip or failover) the client sends `resumeFrom=seq` and gets the gap from the ring buffer.
7. Pause is handled on the server per subscription. The upstream keeps running for the other viewers.

**Why NATS:** it is a small, CNCF, Kubernetes-native broker that lets any api pod serve any viewer while each upstream runs only once. Only core NATS is used; JetStream and persistence are not needed. It is bundled as an optional sub-chart (3 pods). Installs with `nats.enabled=false` fall back to hub-direct routing, where the ingress hashes by source, which is fine below about 300 concurrent viewers.

### 3.3 Protection and limits
- **Per upstream connection:** a cap on concurrent streams (for example 200 log follows per Kubernetes cluster) to protect API servers and kubelets, plus a token-bucket rate limit for object-storage list and read calls.
- **Per user and per team:** quotas on concurrent subscriptions.
- **Per line:** a maximum size (default 64 KB, truncated with a marker). Above a configurable rate (for example 2,000 lines/s), the hub samples lines and marks the stream as sampled.
- **Resilience:** circuit breakers and exponential backoff with jitter on every connector, and timeouts on every outbound call.

## 4. Sources (connectors)

All connectors implement one interface: `Discover`, `Open(stream opts)`, `Read(range)` and `Health`.

| Connector | Live tail | Read files | Auth (preferred first) |
|---|---|---|---|
| **Kubernetes** (EKS, AKS, GKE, any) | Pod log follow via informers, so new pods join and deleted pods leave; multi-container | Not applicable | In-cluster ServiceAccount; **EKS Pod Identity / IRSA**; **AKS Workload Identity**; GKE Workload Identity; kubeconfig as a last resort |
| **Remote cluster via agent** | Same as above, run by `avalok-agent --mode=cluster` inside the remote cluster | Not applicable | Agent mTLS. Remote API servers are never exposed |
| **S3** | Polls the newest object with ETag/size tracking and ranged GETs | Browse prefixes, paged ranged reads, gz support, streamed download | IRSA or Pod Identity role; static keys as a fallback |
| **Azure Blob / Azure Files** | Same approach | Same | Azure Workload Identity / managed identity; SAS or key as a fallback |
| **GCS** | Same approach | Same | GKE Workload Identity; service-account key as a fallback |
| **VM via agent** (EC2, Azure, on-prem) | Files, journald, Docker/containerd, IIS, Windows Event Log; tails only while someone is watching | Browse, ranged read and remote grep run on the agent, with paging | Agent mTLS |
| **VM agentless** (fallback) | SSH (`tail -F`), WinRM | Remote read and grep | Encrypted key/password, or an SSH certificate authority |

Notes:
- Avalok's own logs come through the Kubernetes connector on its own pods. The `self` provider is removed.
- Downloads always **stream**. Nothing buffers a whole file in memory.

### 4.1 The agent (`avalok-agent`)
- **Connection:** a single static binary (Linux amd64/arm64, Windows amd64). It dials **out** to the agent gateway, so VMs need no inbound ports and Avalok stores no SSH keys.
- **Enrollment:**
  1. The agent starts with a one-time token, scoped to a fleet and expiring after a set time.
  2. It sends a CSR.
  3. The hub's internal CA issues a short-lived client certificate (24h) that the agent auto-renews.
  4. Admins can revoke an agent from the UI.
- **Least privilege:** the agent does nothing until a hub asks. Allowed paths, units and channels are allow-listed in the agent's local config, so a compromised Avalok server can't read arbitrary files.
- **Distribution:**
  - **EC2:** SSM Run Command or Distributor.
  - **Azure VMs:** Custom Script Extension or Arc.
  - **Everything else:** an Ansible role, plus `.deb`, `.rpm` and `.msi` packages.
  - **Remote clusters:** a tiny Helm chart, `avalok-agent`.
- **Reporting:** the agent reports host facts and cloud instance tags for discovery and heartbeats for health.
- **Updates:** signed binaries (cosign). Agents announce their version, and the UI flags any that are out of date.

## 5. Identity and access

### 5.1 Authentication
- **OIDC:** authorization code with PKCE, tested against Okta, Entra ID, Google Workspace, Keycloak and Auth0.
- **SAML 2.0:** SP-initiated login, signed assertions required, IdP metadata by URL or file, SP metadata published at `/saml/metadata`.
- **JIT provisioning** on first login. **SCIM 2.0** comes later for de-provisioning; until then, group membership is refreshed on every login and session refresh.
- **Sessions:**
  - Server-side sessions in Postgres, cached for 10s on each pod.
  - A `__Host-` cookie with HttpOnly, Secure and SameSite=Lax; CSRF protection on mutations.
  - Idle timeout 8h, absolute timeout 24h (both configurable).
  - Revocation takes effect immediately and also closes the user's live streams.
- **Bootstrap:** `auth.adminGroups` in Helm values names the IdP groups that become Avalok admins. SSO itself is configured from values or Secrets, so nobody needs a local account to set it up.
- **Break-glass** (optional, **off by default**): a single local admin whose password comes from a Kubernetes Secret. Each use is audited and raises an alert.
- **Machine access:** scoped, expiring **API tokens** for automation, managed per user or as service accounts.

### 5.2 Authorization (replaces path-based scopes)
At 1,000 services, per-service path lists don't scale. v2 uses **teams and label selectors**:
- **Team:** maps to one or more IdP groups.
- **Role** (per team binding): `viewer` (tail and read), `operator` (adds download and file search), `editor` (manages sources and connections), `admin` (global).
- **Access policy:** `team X has role R on sources matching selector S`, for example `env in (dev, staging), owner = payments` or `cluster = eks-prod, namespace = checkout-*`.
- **Defaults:** deny by default. Policies are evaluated in the api tier and re-checked when a stream is set up and on every policy change: policy changes are pushed over NATS, and affected streams close within seconds rather than on a 30s poll.
- **Where labels come from:**
  - Kubernetes labels and annotations
  - EC2 and Azure tags
  - agent config
  - manual edits in the UI

### 5.3 Audit
- **What is recorded:** login and logout, stream open and close (who, which source, how long), file reads and downloads, searches, and every configuration or policy change.
- **Where it goes:** stored in Postgres with configurable retention. It can also be exported as JSON to stdout, a webhook, or a SIEM such as Splunk HEC or Sentinel.

## 6. Catalog and data model

**Concepts:**
- **Connection:** a cluster, a cloud account or storage account, an agent fleet, or an SSH/WinRM host group. It carries the credentials.
- **Source:** something you can tail or read, such as a Kubernetes workload or selector, an object prefix, or a VM file/unit/channel.
- **Service:** a logical API or application that groups sources across environments, for example `payments-api` with prod on EKS, staging on AKS and archives in S3.
- **Labels on everything:** `env`, `team`, `owner`, `region`, `cloud`, plus anything custom.

**How services get into the catalog:**
- **Discovery (worker):**
  - Kubernetes workloads with `avalok.io/enabled: "true"` (or a whole namespace opted in) become sources automatically, grouped into services by `app.kubernetes.io/name`.
  - VMs tagged `avalok:service=<name>` get the same treatment.
- **Declarative:** `avalok.io/v1` CRDs (`Service`, `LogSource`, `AccessPolicy`) for GitOps teams. These are optional, and the worker reconciles them into the catalog.
- **UI and API:** CRUD, plus YAML import and export of the catalog for review in git.

**Postgres:**
- Normalized tables with indexes, cursor pagination on every list, and `pg_trgm` search across services, sources and labels.
- Health and status live in their own table, so the UI never triggers live checks.
- Migrations use goose and run in the Helm `migrate` Job, never in app pods.

## 7. Secrets
- **Envelope encryption:** each secret is encrypted with AES-256-GCM using a per-record data key. The data key is wrapped by a key-encryption key (KEK) taken from a Kubernetes Secret or a cloud KMS (AWS KMS, Azure Key Vault). Keys can be rotated with `avalok-admin rotate-kek`.
- **Workload identity first:** static cloud keys are only a fallback.
- **External Secrets Operator** and existing-Secret references are supported for database, OIDC/SAML and connection credentials.
- Secrets are write-only through the API. They are never returned or logged.

## 8. Operations
- **Probes:** `/livez`, and `/readyz` (database, NATS and, for hub, gateway listener).
- **Metrics:** Prometheus `/metrics` with a ServiceMonitor and a shipped **Grafana dashboard** and **PrometheusRules**. Covered: active subscriptions and upstreams, frames/s, dropped and sampled lines, connector errors, agent count and versions, auth failures, p95 latencies.
- **Tracing and logging:** OpenTelemetry traces (OTLP); structured JSON logs to stdout only.
- **Graceful shutdown:** on SIGTERM the pod becomes unready, stops taking new subscriptions, and sends clients a `reconnect` close. Clients resume through `seq` on another pod. Hub ownership moves to other hubs, which rebuild upstreams; the ring-buffer gap is accepted and shown as a marker.
- **High availability:**
  - PodDisruptionBudgets and topology spread across zones.
  - HPA on CPU plus custom metrics: subscriptions for api, upstreams for hub.
  - Leader election for the worker.
- **Pod security:**
  - Pod Security `restricted`: non-root, read-only root filesystem, distroless image, no privilege escalation, seccomp `RuntimeDefault`.
  - NetworkPolicies included, default-deny within the namespace.
  - RBAC is a read-only ClusterRole (namespaces, pods, pods/log, workloads, events), or Roles limited to a list of namespaces.
- **Supply chain:** multi-arch images, cosign signatures, SBOM (SPDX), a vulnerability-scan gate in CI, and the chart published as an OCI artifact.

## 9. Installation

### 9.1 Kubernetes (primary)
```bash
helm install avalok oci://ghcr.io/avalokhq/charts/avalok -n avalok --create-namespace -f values.yaml
```
Key values:
```yaml
ingress: { enabled: true, className: nginx, host: avalok.company.com, tls: { certManagerIssuer: letsencrypt } }
gatewayAPI: { enabled: false }                 # alternative to ingress
auth:
  oidc: { enabled: true, issuer: https://login.microsoftonline.com/<tenant>/v2.0, clientId: ..., existingSecret: avalok-oidc, groupsClaim: groups }
  saml: { enabled: false, metadataUrl: ... }
  adminGroups: [platform-admins]
  breakGlass: { enabled: false }
postgres:
  bundled: true                                 # single StatefulSet, PVC, backups via CronJob to S3/Blob
  external: { existingSecret: "", host: "", sslMode: require }   # RDS / Azure Flexible Server / CloudNativePG
nats: { enabled: true, replicas: 3 }
api:    { replicas: 2, autoscaling: { enabled: true, maxReplicas: 10 } }
hub:    { replicas: 2, autoscaling: { enabled: true, maxReplicas: 10 } }
agentGateway: { service: { type: LoadBalancer }, hostname: agents.avalok.company.com }
encryption: { kekSecret: avalok-kek, kms: { provider: none } }   # aws-kms | azure-keyvault
serviceAccount: { annotations: { eks.amazonaws.com/role-arn: ..., azure.workload.identity/client-id: ... } }
rbac: { clusterWide: true, namespaces: [] }
monitoring: { serviceMonitor: true, grafanaDashboard: true, prometheusRules: true }
```
Notes:
- The bundled Postgres is a plain StatefulSet for simplicity. For production HA, the docs recommend a managed database or CloudNativePG.
- The chart passes `helm lint`, `kubeconform` and `ct install` on kind in CI.

### 9.2 Docker / Podman (single node, evaluation or small teams)
- One `compose.yaml` that runs as-is under `docker compose` and `podman compose`. It runs `avalok --role=all` plus Postgres, with an in-process broker and no NATS.
- **Podman Quadlet** units (`.container`, `.network`, `.volume`) for systemd-managed hosts. `podman kube play` works with a generated manifest.
- Same configuration surface (environment variables or a config file) as the Helm chart. Not HA, and documented as such.

### 9.3 Configuration
A single typed config, loaded in this order: defaults, then file, then environment (`AVALOK_*`), then flags. It is validated at startup and fails fast. All secrets can be referenced by file path, which suits mounted Secrets.

## 10. API and frontend
- **API:** `/api/v1` designed from an **OpenAPI 3.1** spec, with a generated TypeScript client in `web/`. Consistent errors in RFC 9457 problem+json; cursor pagination; ETags for optimistic concurrency on edits.
- **WebSocket protocol:** one multiplexed socket per browser tab carrying many subscriptions, using JSON frames with `seq`. This replaces one socket per pane.
- **Frontend information architecture:** the Phase 1–5 design system is kept.
  - **Catalog:** search and filter 1,000+ services by team, environment, cluster or label, with a cached health status.
  - **Live Tail:** multi-source merged view, split panes, saved views, shareable deep links.
  - **Storage:** browse, read, search and download files in buckets and on VMs.
  - **Fleet:** connections, clusters, agents (version, last seen, enroll and revoke).
  - **Admin:** SSO, teams and group mapping, access policies, audit log, settings.
- **Removed:** the serve-mode and token paths, registration and approval, the workspace / standalone environment / standalone service split, and the YAML-centric config builder (replaced by forms backed by the catalog, plus YAML import/export).

## 11. Repository layout (v2)
```
cmd/avalok/            server binary (--role=api|hub|worker|all), `migrate`, `admin` subcommands
cmd/avalok-agent/      agent binary (vm | cluster mode)
api/                   OpenAPI spec, protobuf (agent + hub RPC)
internal/
  config/              typed config loading + validation
  app/                 role wiring, lifecycle, graceful shutdown
  authn/{oidc,saml,session,breakglass,apitoken}
  authz/               teams, policies, label selectors
  catalog/             services, sources, connections, labels, search
  discovery/{k8s,aws,azure,agent}
  hub/                 stream sessions, ring buffers, interest leases, ownership
  broker/{nats,inproc}
  gateway/             agent gRPC gateway, enrollment, internal CA
  connectors/{kubernetes,s3,azureblob,azurefile,gcs,agent,ssh,winrm}
  agent/sources/{file,journald,docker,containerd,iis,eventlog}
  secrets/             envelope encryption, KMS adapters
  audit/  store/postgres/  telemetry/
deploy/helm/avalok/, deploy/helm/avalok-agent/, deploy/compose/, deploy/quadlet/
web/                   SPA (existing design system kept)
```
- **Removed:** `internal/cli/{serve,tail,install,create,providers}`, `server deploy/install/init`, `internal/setup`, token auth, `logbuffer` file writer, and local-host providers in the server. Those providers move into the agent.
- **Reused, reworked behind the connector interface:** the Kubernetes, S3, Azure and GCS client code; the WinRM and SSH clients; the file-browser remote commands (moved to the agent); the scope-matching ideas.

## 12. Delivery plan

| Milestone | Scope | Exit criteria |
|---|---|---|
| **M0 Foundations** | Repo restructure, config, roles, v2 schema and migrate Job, `/api/v1` skeleton plus OpenAPI client, **OIDC** sessions, Helm chart and compose skeleton, CI (lint, unit, image, chart lint, kind e2e) | `helm install` on kind gives SSO login and an empty catalog; the compose stack does the same |
| **M1 Kubernetes at scale** | Kubernetes connector (informers, pod follow), hub with ring buffer and fan-out, NATS, seq/resume, backpressure, discovery by annotation, catalog UI, teams, policies, audit (core), metrics, dashboards | 100 simulated viewers on 1,000 workloads within the SLOs in §13; rolling upgrade with no lost streams |
| **M2 Object storage + SAML** | S3, Azure Blob/Files and GCS browse, read, tail and download with workload identity; **SAML 2.0**; envelope encryption with KMS | Read and tail across all four stores; SAML login with Entra ID and Okta |
| **M3 VMs** | Agent (vm mode) with all VM source types, gateway and enrollment, EC2/Azure tag discovery, agent packaging (SSM, Azure extension, deb/rpm/msi); agentless SSH/WinRM fallback | Linux and Windows VMs tail and read through the agent with no inbound ports |
| **M4 Enterprise hardening** | Remote-cluster agent mode, SCIM, audit export, quotas, redaction rules, break-glass, API tokens, Gateway API, CloudNativePG guide, v1 importer, load tests and docs | Security review checklist passed; install guides for EKS, AKS and Docker/Podman |

## 13. SLOs and load-test targets (validated with k6 in CI against kind and a staging EKS)
- **Catalog:** the list and search page responds in under 300 ms at p95 with 1,000 services and 10,000 sources.
- **Time to first line:** under 2 s at p95 for a Kubernetes source with history.
- **Fan-out latency** from upstream to browser: under 500 ms at p95.
- **Load:** 100 concurrent users and 300 active upstreams at 50k lines/s total with 3 api and 3 hub pods (about 1 vCPU / 1 GB each).
- **Rolling upgrade:** zero lost subscriptions; resume within 5 s.

## 14. Risks and open points
- **Remote EKS/AKS clusters:** decide per cluster between the agent (recommended) and direct workload-identity access.
- **NATS dependency:** optional by design (hub-direct fallback), but it is the recommended path for HA.
- **Agent rollout:** this is an organisational dependency on the platform team (SSM / Azure extension access).
- **Kubelet log-follow limits** on very large clusters: mitigated by per-cluster stream caps. A DaemonSet node-reader mode is the escape hatch if needed.
- **Testing:** e2e and load tests run in CI (kind and a staging cluster), not on developer machines.

## 15. Implementation notes (as built)
These notes record decisions made during implementation that refine or settle points left open above.

**Process and roles**
- `cmd/avalok` is a single binary with the commands `run` (default), `migrate --wait`, `doctor`, `healthcheck`, `admin reset-password|rotate-kek|generate-key`, `import-v1` and `version`.
- The role comes from `AVALOK_ROLE` (`all`, `api`, `hub` or `worker`). `internal/app.Run` wires the components for each role.
- Role `all` migrates on start when `database.auto_migrate` is on. Every other role waits up to 2 minutes for the Helm `migrate` init container. Migrations take an advisory lock, so concurrent runs are safe.
- Shutdown order:
  1. Readiness goes false.
  2. WebSocket clients get a `reconnect` frame with jittered `after_ms` (500–5000).
  3. Agents disconnect.
  4. The public server stops.
  5. The hub stops.
  6. The internal server stops.
- The internal port (9090) serves `/livez`, `/readyz` (database and broker), `/metrics` and `/internal/` hub RPC. Hub RPC is authenticated with a key derived from the KEK (`box.Derive("hub-rpc")`).

**Connector contract** (`internal/connector`)
- File offsets are **bytes**. `ReadPage(offset<0)` means "the last N lines". `NextOffset == Size` at EOF.
- For gzip objects, `Compressed=true` is set and `Size` is the compressed size. Offsets then refer to the decompressed stream.
- `HistoryEnd()` is called exactly once per tail, including in `live` mode, where it is called immediately. The hub forwards it as `history_end`.
- `Emitter.Status` states are short free-form strings (for example `reconnecting` or `truncated`). The message is human-readable and shown as is.
- Search is case-insensitive for both plain text and regex on every connector (SSH `grep -i`, WinRM `Select-String`, object storage, agent). `SearchResult.Truncated` means the search stopped at its object, file or hit cap.
- Lines longer than `hostcmd.MaxLineBytes` are cut and marked ` …[truncated]`.

**Agent protocol** (`internal/agentproto`)
- Requests are JSON ops over the agent's outbound WebSocket. `explore` (cluster-mode agents) takes `{"path": ...}` and returns `connector.ExploreItem`s.
- The agent's `hello` includes `allowed`, a readable summary of its local allow-list (for example `file:/var/log/**`). It is stored on the agent record and shown in Fleet.
- Paths outside the allow-list fail with the `not_allowed` code, which the server shows as a permission message rather than a generic error.

**Streaming**
- A slow client never stalls the hub, and is never dropped from either. Each local viewer reads the upstream's ring buffer from its own cursor (`hub/follower.go`), so nothing is queued per viewer: a slow WebSocket just makes that viewer's delivery wait (backpressure) while the hub keeps appending. Only if a viewer falls further behind than the ring holds (`hub.buffer_lines` / `buffer_bytes`) does it get one `skipped{reason:"too_far_behind"}` with the exact count, counted in `avalok_ws_dropped_lines_total`.
- api replicas in distributed mode get lines over the broker; if their small queue overflows or the broker loses a message, the gap in `seq` is detected and the missing range is fetched again from the owner hub's ring (`attachment.catchUp`).
- Agents never drop lines for a slow link either: when 20,000 lines are queued for the hub, tails wait (the data stays in the file, journal or container log) instead of discarding the oldest.
- Access is re-checked every 30 s and on policy, user or agent-revoke events. A revoked subscription is closed with `access_revoked` or `source_deleted`.

**v1 importer** (`internal/importv1`)
- Reads a v1 `avalok.yaml` or a v1 server export and maps providers to connections and sources.
- Each input problem the importer cannot map produces a plain-language warning that points to where to fix it (for example "Upload the private key for connection X in Fleet > Connections"). v1 users, tokens and scopes are not imported; recreate access as teams and policies.
- Dry run is the default. Re-running is idempotent: existing names are skipped.

**Follow-ups**
- Add a server-side `line=` parameter to `/files/read`. Today the UI scans forward from a search hit's line number in 5000-line pages, up to 300k lines.
- Add a `secret` field on sources, if a future source kind needs one. Today only connections hold secrets.
