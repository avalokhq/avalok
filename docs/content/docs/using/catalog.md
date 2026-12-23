---
weight: 710
title: "Catalog"
description: "Find services and their log sources, see health and labels."
icon: "apps"
---

# Catalog

The catalog is the home page for **admins and auditors**. It lists every **service**. Members and Guests don't see the catalog: they find their logs under [Products]({{< relref "/docs/using/products" >}}), Live Tail and Files. A service (`checkout-api`) groups every log source that belongs to it, wherever it runs: its pods in three clusters, its access logs in S3, its old VM's files.

## Find a service

- **Search** by name, description or label. `team=payments` and `env=prod` style terms filter by label.
- **Filter** by health, environment or kind of source.
- **Ctrl+K** / **⌘K** jumps straight to a service or source from anywhere.

## Group by product and environment

Click **Group** to arrange the catalog by label instead of one flat list, for example by **product**, then **env**:

```text
▾ product  payments          12 services · 2 env
    ▸ env  prod               8 services
    ▸ env  staging            7 services
▸ product  search             5 services · 1 env
▸ No product                  3 services
```

- Groups come from the labels of each service's **sources**, which include the labels of the service and of its connection or agent. A service that runs in prod and staging appears under both.
- **No product** collects services that have a source without a `product` label.
- Search, label and health filters still apply inside the groups.
- The grouping is part of the URL (`?group=product&then=env`), so you can bookmark or share the view.

To use it, put the same label keys on your connections, agents or services: for example `product=payments` on the service, and `env=prod` on the production cluster's connection or the production servers' agents.

**Group › Product** groups by [products]({{< relref "/docs/using/products" >}}) instead of a label. A product can pull in namespaces, servers and storage from anywhere, and a shared service shows under every product that contains one of its sources. **No product** collects services none of whose sources are in a product. You can still add **Then: env** inside each product.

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
| **Sources** | Every source of the service: kind, where it runs (cluster and namespace, bucket and prefix, agent and path), health with the last error, and labels. Buttons to **Tail** or **Browse files**, depending on the kind. A source that is in several products shows **in N products**: anyone with access to any of them can read it. |
| **About** | Description, owner, links (runbook, dashboard, repository), labels. Admins can change them. |

Select several sources and click **Tail** to follow them together in one view, each line tagged with its source.

## Where services come from

| Origin | How |
|---|---|
| Kubernetes annotations | `avalok.io/service` on the workload, else `app.kubernetes.io/name`, else the workload name. |
| Agent config | `service:` on a declared source. |
| Add sources | You pick or type a service when importing. |
| Admins | Create services by hand and move sources between them. |

Sources without a service are listed under **Fleet → Sources** and can still be tailed from there.

## Health checks

The background worker checks each source every minute (`AVALOK_WORKER_HEALTH_INTERVAL`): can Avalok reach it, are pods running, is the newest file recent? Hover over a dot to see the reason. **Check now** on a source runs the check immediately.

A down source usually means credentials changed or the thing it points at was deleted. See [Troubleshooting]({{< relref "/docs/troubleshooting/symptoms" >}}).
