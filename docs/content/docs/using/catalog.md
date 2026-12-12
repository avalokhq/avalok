---
weight: 710
title: "Catalog"
description: "Find services and their log sources, see health and labels."
icon: "apps"
---

# Catalog

The catalog is the home page. It lists the **services** you have access to. A service (`checkout-api`) groups every log source that belongs to it, wherever it runs: its pods in three clusters, its access logs in S3, its old VM's files.

## Find a service

- **Search** by name, description or label. `team=payments` and `env=prod` style terms filter by label.
- **Filter** by health, environment or kind of source.
- **Ctrl+K** / **⌘K** jumps straight to a service or source from anywhere.

Each card shows the service's name, labels, how many sources it has and a health dot:

| Dot | Meaning |
|---|---|
| Green | All sources are healthy. |
| Amber | Some sources are degraded or down. |
| Red | All sources are down. |
| Grey | Not checked yet. |

## A service page

Click a service to open it:

| Tab | What's there |
|---|---|
| **Sources** | Every source of the service: kind, where it runs (cluster and namespace, bucket and prefix, agent and path), health with the last error, and labels. Buttons to **Tail** or **Browse files**, depending on the kind and your role. |
| **About** | Description, owner, links (runbook, dashboard, repository), labels. Editors can change them. |

Select several sources and click **Tail** to follow them together in one view, each line tagged with its source.

## Where services come from

| Origin | How |
|---|---|
| Kubernetes annotations | `avalok.io/service` on the workload, else `app.kubernetes.io/name`, else the workload name. |
| Agent config | `service:` on a declared source. |
| Add sources | You pick or type a service when importing. |
| Editors and admins | Create services by hand and move sources between them. |

Sources without a service are listed under **Fleet → Sources** and can still be tailed from there.

## Health checks

The background worker checks each source every minute (`AVALOK_WORKER_HEALTH_INTERVAL`): can Avalok reach it, are pods running, is the newest file recent? Hover over a dot to see the reason. **Check now** on a source runs the check immediately.

A down source usually means credentials changed or the thing it points at was deleted. See [Troubleshooting]({{< relref "/docs/troubleshooting/symptoms" >}}).
