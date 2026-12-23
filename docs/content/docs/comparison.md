---
weight: 1100
title: "Comparison"
description: "Where Avalok fits next to kubectl, Stern, Kubetail, Dozzle, Loki, ELK and commercial platforms."
icon: "balance"
---

# How Avalok compares

Avalok is **not** a log aggregation system. It doesn't collect, index or keep copies of your logs. It gives your team secure, audited, read-only access to logs **where they already are**: live from Kubernetes and servers, and as files in object storage.

Most teams use it **next to** an aggregation stack. Avalok covers "what is this service printing right now?" and "open last night's log file". Loki, Elastic or a commercial platform covers long-term search, dashboards and alerting.

## At a glance

| Tool | What it is | Where logs live |
|---|---|---|
| **Avalok** | Shared, access-controlled live tail and log-file reader | Where they are: Kubernetes, VMs, S3, Azure, GCS |
| **kubectl logs / Stern** | Command-line tailing of pod logs | Kubernetes |
| **Kubetail** | Kubernetes log dashboard | Kubernetes |
| **Dozzle** | Web UI for Docker container logs | Docker hosts |
| **Loki + Grafana** | Log aggregation and query | Shipped into Loki's storage |
| **ELK / OpenSearch** | Log aggregation, full-text search | Shipped into Elasticsearch |
| **Datadog, Splunk, New Relic** | Commercial observability | Shipped to the vendor |

## Features

| | Avalok | kubectl / Stern | Kubetail | Dozzle | Loki | ELK |
|---|:---:|:---:|:---:|:---:|:---:|:---:|
| Live tail, Kubernetes | Yes | Yes | Yes | No | Yes | Yes |
| Live tail, VMs (journald, files, Docker, Event Log, IIS) | Yes | No | No | Docker only | Yes | Yes |
| Log files in S3, Azure Blob/Files, GCS | Yes | No | No | No | No | Via ingestion |
| Web UI | Yes | No | Yes | Yes | Grafana | Kibana |
| SSO (OIDC and SAML) | Yes | No | No | Limited | Grafana | Paid tiers or plugins |
| Per-team access by product labels | Yes | Kubernetes RBAC | Kubernetes RBAC | Limited | Grafana / tenants | Yes |
| Audit log of who read what | Yes | API server audit | No | No | Limited | Paid tiers |
| Users need cluster or cloud credentials | No | Yes | Yes | No | No | No |
| Copies and stores your logs | No | No | No | No | Yes | Yes |
| Full-text search over history | Within one file | No | No | No | Yes | Yes |
| Alerting on log content | No | No | No | No | Yes | Yes |
| Open source, self-hosted | Yes | Yes | Yes | Yes | Yes | Yes |

## When to use what

### Avalok vs kubectl and Stern

`kubectl logs` and [Stern](https://github.com/stern/stern) are great for people who already have cluster access.

**Use Avalok when** people who shouldn't have `kubectl` access to production still need to read logs, or when you need one place for many clusters plus VMs and storage. Avalok holds the cluster credentials; people sign in with SSO and see only the products they've been given access to. Every view is in the audit log.

### Avalok vs Kubetail

[Kubetail](https://github.com/kubetail-org/kubetail) is a log dashboard for Kubernetes that uses the viewer's cluster access.

**Use Avalok when** you also need VM and object-storage logs, SSO with per-product access independent of Kubernetes RBAC, an audit trail, or many clusters in one catalog.

### Avalok vs Dozzle

[Dozzle](https://dozzle.dev/) is a lightweight, polished viewer for Docker container logs.

**Use Avalok when** you run Kubernetes or mixed estates, need SSO and per-team access, or need to read rotated files and storage, not only container output.

### Avalok vs Loki, ELK and commercial platforms

Aggregation systems ship every line to central storage, index it, and keep it.

**They are stronger at:** searching months of history, dashboards, alerts on log patterns, and correlating logs with metrics and traces.

**Avalok is stronger when:**

- You need to see what a service prints **right now**, without ingestion delay or sampling.
- Logs must **stay where they are**, for cost, data residency or compliance.
- You want to read **files that were never shipped**: archived logs in S3, IIS logs, rotated files on a VM.
- Ingestion costs make it too expensive to ship everything.

Avalok adds a small footprint: a server and PostgreSQL, plus optional agents for VMs and remote clusters. See [Scaling and sizing]({{< relref "/docs/operations/scaling-and-sizing" >}}).

## Summary

Choose Avalok to give a whole engineering organization safe, audited access to live and file logs across Kubernetes, VMs and cloud storage, **without** handing out cluster or cloud credentials and **without** moving the logs. Keep your aggregation stack for history, dashboards and alerts.
