---
weight: 810
title: "Scaling and Sizing"
description: "How much CPU and memory Avalok needs, when to switch to distributed mode, and which settings to tune."
icon: "speed"
---

# Scaling and sizing

Avalok's cost depends on **how many sources are being watched at the same moment**. It does not depend on how many sources are in the catalog, or on how many people look at each one. Each watched source has exactly one upstream connection (one Kubernetes log stream, one SSH session, one poller on a bucket), and every viewer shares it.

## What uses resources

| Thing | Cost | Why |
|---|---|---|
| A source in the catalog that nobody watches | Almost nothing: a database row and a health check every minute. | Avalok only connects when someone tails. |
| A source being watched | About **5 MB of memory** at the default buffer, plus a little CPU per line. | The hub keeps the last 5,000 lines (or 5 MB), so new viewers get history instantly and reconnecting browsers can resume. |
| An extra viewer of a source someone already watches | A small per-viewer queue in the api tier. | The upstream is shared, not opened again. |
| A connected agent | One WebSocket and a few hundred KB. | Agents stay connected even when idle. |
| A file read, search or download | Short CPU and network bursts. | Reads are paged (500 lines by default, max 5,000). |

The hub stops an upstream **60 seconds** after the last viewer leaves (`AVALOK_HUB_IDLE_TIMEOUT`), so closing a tab frees its resources soon after.

## Choose a mode

| | `allInOne` (default) | `distributed` |
|---|---|---|
| Pods | 1 Avalok pod + PostgreSQL | api (2–10, autoscaled), hub (2+), worker (2), NATS + PostgreSQL |
| High availability | No. A pod restart drops streams for a few seconds; browsers reconnect and resume. | Yes. Rolling upgrades and node drains don't lose streams. |
| Good for | Most teams. One pod serves many users; the limit is the number of sources watched at once. | Production where Avalok must stay up during upgrades and node failures, or when one pod is not enough. |
| Replicas | Must stay at **1** (it uses an in-process broker). | Every tier scales on its own. |
| Docker / Podman | The only mode. | Kubernetes only. |

Switch with one value:

```yaml
mode: distributed
```

The chart then runs separate api, hub and worker Deployments. It also starts a bundled NATS (core NATS only, no persistence), unless `nats.url` points at your own. You can switch back and forth safely, because all state is in PostgreSQL.

## Starting points

Treat these as starting points and adjust them using the [metrics]({{< relref "/docs/operations/monitoring" >}}). They are not guarantees. Watch memory on the hub and CPU on the api tier.

| Size | Sources watched at once | Mode | Avalok resources | PostgreSQL |
|---|---|---|---|---|
| Small team, evaluation | up to ~50 | `allInOne` | request 100m / 256Mi, limit 1Gi (chart default) | Bundled, 10 Gi |
| Department | up to ~150 | `allInOne` | request 500m / 1Gi, limit 2Gi | Bundled or managed, 2 vCPU |
| Organisation, HA required | up to ~300 | `distributed` | api 2–10 (default HPA), 3 hubs with a 2Gi limit, 2 workers | Managed (RDS, Flexible Server, Cloud SQL) or CloudNativePG |
| Large | 300+ | `distributed` | Add hubs: roughly one per 150–200 watched sources at the default buffers | Managed, 4 vCPU |

The v2 design load test runs 100 concurrent users and 300 active sources at 50,000 lines per second in total. It uses 3 api and 3 hub pods of about 1 vCPU / 1 GB each.

To change the `allInOne` resources:

```yaml
allInOne:
  resources:
    requests:
      cpu: 500m
      memory: 1Gi
    limits:
      memory: 2Gi
```

{{% alert context="info" %}}
The chart sets **no CPU limit** on purpose: CPU throttling makes live streams stutter. Set CPU requests so the scheduler places pods sensibly, and set memory limits to protect the node.
{{% /alert %}}

## Scale each tier (distributed mode)

| Tier | What it does | How to scale | Values |
|---|---|---|---|
| **api** | Web UI, REST API, browser WebSockets, sign-in. Stateless. | Automatically on CPU with the HPA (needs metrics-server). | `api.autoscaling.minReplicas` (2), `maxReplicas` (10), `targetCPUUtilizationPercentage` (70) |
| **hub** | Holds the upstream connections and the agent connections. Sources are spread across hubs. | By count. Add hubs when one runs short of memory or reaches `hub.max_upstreams`. | `hub.replicas` (2), `hub.resources` (limit 2Gi) |
| **worker** | Discovery, health checks, audit retention. One leader does the work; the other stands by. | Don't. Two is right at every size. | `worker.replicas` (2) |
| **NATS** | Carries lines between hubs and api pods. | `nats.replicas: 3` for HA. One is fine otherwise, because clients reconnect within seconds. | `nats.replicas` |

## Tune the hub

Set these under `config.settings` in Helm, or as environment variables (see the [configuration reference]({{< relref "/docs/configuration/reference" >}})):

```yaml
config:
  settings:
    hub:
      buffer_lines: 5000      # recent lines kept per watched source
      buffer_bytes: 5242880   # 5 MB cap per source, whichever is hit first
      idle_timeout: 60s       # keep an upstream open after the last viewer leaves
      max_upstreams: 2000     # safety valve per hub; beyond it, new tails get a "limit" error
```

| If you see | Do this |
|---|---|
| Hub pods near their memory limit | Add hub replicas, or lower `buffer_lines` / `buffer_bytes`. |
| "limit" errors when opening a tail | A hub reached `max_upstreams`. Add hubs rather than raising it a lot. |
| Re-opening a tab is slow (history takes a moment) | Raise `idle_timeout`, for example to `5m`. Upstreams then stay open longer and use memory longer. |
| `AvalokWebSocketDrops` alerts | Browsers can't keep up. Usually slow client networks; otherwise add api replicas. |
| Health checks load your API servers or hosts | Raise `worker.health_interval` or lower `worker.health_concurrency`. |

## Kubernetes API servers

Each watched workload opens one log follow per pod on the cluster's API server, and all viewers share it. On very large or busy clusters, cap the number per connection with **Max concurrent log streams** on the Kubernetes connection.

## PostgreSQL

PostgreSQL load is light: catalog reads, audit writes and health results. Size it for the number of connections rather than throughput. Each Avalok pod opens up to `AVALOK_DATABASE_MAX_CONNS` connections. In distributed mode with the HPA at 10 api pods plus hubs and workers, check the server's `max_connections`. The audit log is the main source of growth; see [audit retention]({{< relref "/docs/using/audit" >}}#retention).
