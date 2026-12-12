---
weight: 850
title: "High Availability"
description: "Run Avalok so upgrades, node drains and zone failures don't interrupt anyone's live tail."
icon: "dns"
---

# High availability

With the right settings, Avalok keeps live tails running through upgrades, node drains and the loss of a node or zone. When a pod goes away, browsers are told to reconnect, and each stream **resumes** from the last line received. People see a short "Reconnecting" banner at most, and no lines are lost.

{{% alert context="info" %}}
**What you'll need**

- Kubernetes with at least 3 nodes, ideally across 3 zones.
- `mode: distributed` in the Helm values.
- A highly available PostgreSQL: a managed database (RDS Multi-AZ, Azure Flexible Server zone-redundant, Cloud SQL HA) or CloudNativePG with replicas. The bundled PostgreSQL is a single pod.
{{% /alert %}}

## Recommended values

```yaml
mode: distributed

api:
  autoscaling:
    enabled: true
    minReplicas: 2
    maxReplicas: 10

hub:
  replicas: 3

worker:
  replicas: 2

nats:
  replicas: 3          # a 3-node NATS cluster

postgresql:
  bundled:
    enabled: false
  external:
    host: avalok-db.example.internal
    existingSecret: avalok-db
    sslmode: require

defaultTopologySpread: true
preStopSleepSeconds: 5
terminationGracePeriodSeconds: 30
```

## What each part does during a failure

| Component | Replicas | If one pod dies |
|---|---|---|
| **api** | 2–10 (HPA) | Browsers connected to it reconnect to another api pod and resume. Other users are not affected. |
| **hub** | 3 | Its sources move to the remaining hubs, which reopen the upstreams. Viewers resume from their last line; lines that arrived while the upstream was being reopened are recovered from the source where it supports history (Kubernetes, files, objects). |
| **worker** | 2 | The standby becomes leader within seconds. Discovery and health checks resume. Nobody notices. |
| **NATS** | 3 | Clients reconnect to another NATS node within seconds. With 1 replica, streams pause until NATS restarts. |
| **PostgreSQL** | Managed HA | Running tails keep going. Sign-ins, catalog changes and new tails fail until the database fails over, and pods report not-ready in the meantime. |

Agents reconnect to any hub after a hub restart. They keep their identity and back off from 1 to 60 seconds between attempts.

## Pod disruption budgets

The chart creates PodDisruptionBudgets for each tier, so node drains and cluster upgrades never take down every pod at once:

| Tier | Default |
|---|---|
| api | `api.pdb.minAvailable: 1` |
| hub | `hub.pdb.maxUnavailable: 1` |
| worker | `worker.pdb.maxUnavailable: 1` |

## Spreading across zones and nodes

With `defaultTopologySpread: true` (the default), the chart spreads each tier's pods across zones and nodes. It does this on a best-effort basis, so it never blocks scheduling. To enforce a strict spread instead, set your own list:

```yaml
topologySpreadConstraints:
  - maxSkew: 1
    topologyKey: topology.kubernetes.io/zone
    whenUnsatisfiable: DoNotSchedule
    labelSelector:
      matchLabels:
        app.kubernetes.io/name: avalok
```

## Zero-downtime upgrades

During a rolling upgrade or a pod deletion:

1. The pod is removed from the Service. It sleeps `preStopSleepSeconds` (5), so load balancers stop sending it new connections.
2. Avalok stops accepting new streams and sends every connected browser a **reconnect** message.
3. Browsers reconnect to another pod and resume each stream from the last line they received.
4. The pod has up to `terminationGracePeriodSeconds` (30) to finish. Avalok itself drains for up to `AVALOK_SERVER_SHUTDOWN_GRACE` (25 s).

Each new pod first runs the `migrate` init container. Migrations run under a database lock, so pods starting together are safe. If a migration fails, the new pods never become ready and the old ones keep serving. See [Upgrading]({{< relref "/docs/install/upgrading" >}}).

{{% alert context="info" %}}
Behind a cloud load balancer that is slow to deregister targets (some ALB and Application Gateway setups), raise `preStopSleepSeconds` to 15–30 and `terminationGracePeriodSeconds` to match. Kubernetes before 1.30 has no built-in pre-stop sleep; check the chart notes for your version.
{{% /alert %}}

## allInOne mode

`allInOne` is one pod with an in-process broker, so it can't run more than one replica. During an upgrade or a node drain, streams stop for a few seconds while the new pod starts, and then browsers reconnect and resume by themselves. For many teams that's acceptable. Docker and Podman installs work the same way.

## Check it

```bash
kubectl -n avalok get pods -o wide            # pods spread over nodes and zones
kubectl -n avalok get pdb                     # budgets for api, hub and worker

# Delete ONE hub pod to test failover
HUB=$(kubectl -n avalok get pod -l app.kubernetes.io/component=hub -o name | head -1)
kubectl -n avalok delete "$HUB"
```

Open a live tail before deleting a hub pod. You should see a brief "Reconnecting" banner, and the stream should carry on without a gap.
