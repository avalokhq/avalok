---
weight: 820
title: "Monitoring"
description: "Health endpoints, Prometheus metrics, the bundled alerts and the Grafana dashboard."
icon: "monitoring"
---

# Monitoring

Avalok exposes health checks and Prometheus metrics on an **internal port, 9090**, separate from the web port 8080. The Helm chart can create a ServiceMonitor, alert rules and a Grafana dashboard for you.

{{% alert context="info" %}}
**What you'll need**

- For metrics on Kubernetes: the Prometheus Operator CRDs (for example kube-prometheus-stack).
- For the dashboard: Grafana with the dashboard sidecar, which loads ConfigMaps labelled `grafana_dashboard: "1"`.
{{% /alert %}}

## Endpoints

| Port | Path | What it answers | Used by |
|---|---|---|---|
| 8080 | `/healthz` | `200 ok` while the process is up. Public. | Docker and Podman health checks, load balancer probes |
| 9090 | `/livez` | The process is alive. | Kubernetes startup and liveness probes |
| 9090 | `/readyz` | The pod can serve: the database (and NATS, in distributed mode) is reachable. | Kubernetes readiness probe |
| 9090 | `/metrics` | Prometheus metrics. | Prometheus |

{{% alert context="warning" %}}
Never expose port 9090 outside the cluster or host. The Compose files publish only 8080, and the chart's Service for 9090 is internal.
{{% /alert %}}

## Turn it on with Helm

```yaml
monitoring:
  serviceMonitor:
    enabled: true
    interval: 30s
    labels:
      release: kube-prometheus-stack   # whatever your Prometheus selects on
  prometheusRule:
    enabled: true
    labels:
      release: kube-prometheus-stack
  grafanaDashboard:
    enabled: true
    # namespace: monitoring           # where the Grafana sidecar looks; default: the release namespace
```

| Value | Default | What it does |
|---|---|---|
| `monitoring.serviceMonitor.enabled` | `false` | Creates a ServiceMonitor that scrapes `/metrics` on port 9090 of every Avalok pod. |
| `monitoring.serviceMonitor.interval` | `30s` | Scrape interval. |
| `monitoring.serviceMonitor.labels` | `{}` | Labels your Prometheus uses to pick ServiceMonitors. If metrics don't show up, this is usually why. |
| `monitoring.prometheusRule.enabled` | `false` | Creates the alerts below. |
| `monitoring.prometheusRule.upstreamErrorsPerSecond` | `1` | Threshold for `AvalokHubUpstreamErrors`. |
| `monitoring.prometheusRule.wsDroppedLinesPerSecond` | `500` | Threshold for `AvalokWebSocketDrops`. |
| `monitoring.grafanaDashboard.enabled` | `false` | Creates a ConfigMap with the Avalok dashboard. |
| `monitoring.grafanaDashboard.namespace` | release namespace | Where to put the ConfigMap. |
| `monitoring.grafanaDashboard.labels` | `grafana_dashboard: "1"` | The label the Grafana sidecar watches. |

With `networkPolicy.enabled: true`, also allow Prometheus in with `networkPolicy.metricsFrom` (see [Security]({{< relref "/docs/operations/security" >}}#network-policies)).

Without the Prometheus Operator, scrape the pods with a normal job on port 9090, path `/metrics`.

## Alerts

| Alert | Fires when | What to do |
|---|---|---|
| `AvalokDown` | Prometheus can't scrape any Avalok pod. | `kubectl -n avalok get pods`, then [Troubleshooting: Kubernetes]({{< relref "/docs/troubleshooting/kubernetes" >}}). |
| `AvalokDatabaseDown` | A pod reports it can't reach PostgreSQL (`avalok_db_up == 0`). | `kubectl -n avalok exec <pod> -- /avalok doctor`, then [Database connection]({{< relref "/docs/troubleshooting/database-connection" >}}). |
| `AvalokHubUpstreamErrors` | A hub has more upstream (source) errors per second than the threshold, over 5 minutes. | Open the catalog and **Fleet → Connections** and look for red health dots: usually expired credentials or an unreachable host. |
| `AvalokWebSocketDrops` | Browsers on a pod miss more lines per second than the threshold because they fell further behind than the hub buffer. | Slow browsers are normally just delayed, not dropped from; misses mean a source writes faster than viewers read for longer than `hub.buffer_lines` covers. Raise `hub.buffer_lines` / `buffer_bytes` for busy sources, or add api replicas if the pods are overloaded. See [Scaling]({{< relref "/docs/operations/scaling-and-sizing" >}}). |

## Metrics

| Metric | Type | Meaning |
|---|---|---|
| `up` | gauge | Prometheus's own scrape status for each pod. |
| `avalok_db_up` | gauge | `1` when the pod can reach PostgreSQL, `0` when it can't. |
| `avalok_hub_upstream_errors_total` | counter | Errors from connectors (sources failing to connect or dropping). |
| `avalok_ws_dropped_lines_total` | counter | Lines browsers missed because they fell further behind than the hub buffer. Slow browsers are otherwise delayed, never dropped from. Each miss is shown in the browser as a "lines missing" marker. |
| `avalok_http_requests_total` | counter | HTTP requests, by `method`, `route` and status `code` class (`2xx`, `4xx`, ...). |
| `avalok_http_request_duration_seconds` | histogram | HTTP request latency. |
| `avalok_ws_clients` | gauge | Open live-tail WebSocket connections on this pod. |
| `avalok_ws_subscriptions` | gauge | Live-tail subscriptions on this pod (one per source per browser pane). |
| `avalok_hub_upstreams` | gauge | Log streams this hub is reading from sources right now. Viewers of the same source share one stream. |
| `avalok_hub_lines_total` | counter | Log lines received from sources. |
| `avalok_agents_connected` | gauge | Agents connected to this hub. |
| `avalok_worker_job_runs_total` | counter | Background jobs (discovery, health checks, cleanup), by `job` and `outcome`. |
| `avalok_audit_dropped_total` | counter | Audit events that could not be saved. Should stay at 0; if it grows, check the database. |
| `avalok_build_info` | gauge | Always `1`; the `version`, `commit` and `role` labels show what each pod runs. |

Avalok also exports the standard Go and process metrics (`go_*`, `process_*`). Browse `/metrics` for the full list in your version:

```bash
kubectl -n avalok port-forward deploy/avalok 9090:9090    # deploy/avalok-hub in distributed mode
curl -s localhost:9090/metrics | grep '^avalok_'
```

## The dashboard

The bundled **Avalok** dashboard has these panels: pods up, hub upstream errors per second, WebSocket lines dropped per second, and CPU and memory by pod. Use memory by pod to decide when to add hubs.

## Avalok's own logs

Avalok writes its own logs to stdout: JSON on Kubernetes (`config.logFormat: json`), text in Docker and Podman. Collect them with your usual log pipeline.

```bash
kubectl -n avalok logs deploy/avalok -c avalok -f
docker compose logs -f avalok
journalctl --user -u avalok.service -f          # Podman Quadlet
```

Set `config.logLevel: debug` (or `AVALOK_LOG_LEVEL=debug`) for more detail while troubleshooting. Secrets are never logged.

## Inside Avalok

Admins also see health inside the app under **Admin → Diagnostics**: database, migrations, broker, encryption key, public URL, SSO, Kubernetes access, and each hub's number of upstreams, viewers and agents.
