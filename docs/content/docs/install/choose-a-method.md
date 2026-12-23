---
weight: 205
title: "Choose a method"
description: "Compare Helm on Kubernetes, EKS, AKS, Docker and Podman, and pick the right one."
icon: "fact_check"
---

# Choose a method

Avalok ships as one container image (`ghcr.io/avalokhq/avalok`) and runs the same way everywhere. Pick the method that matches where you want to run it.

## Methods

| Method | Best for | High availability | Database | Guide |
|---|---|---|---|---|
| **Helm on Kubernetes** | Production for any team size. The recommended method. | Yes, in `distributed` mode | Bundled PostgreSQL, or external (RDS, Azure Flexible Server, Cloud SQL, CloudNativePG) | [Kubernetes]({{< relref "/docs/install/kubernetes" >}}) |
| **Helm on Amazon EKS** | AWS shops. Adds IRSA or Pod Identity, ALB ingress and RDS. | Yes | RDS for PostgreSQL recommended | [EKS]({{< relref "/docs/install/eks" >}}) |
| **Helm on Azure AKS** | Azure shops. Adds Workload Identity, ingress and Flexible Server. | Yes | Azure Database for PostgreSQL recommended | [AKS]({{< relref "/docs/install/aks" >}}) |
| **Docker, one command** | Evaluation, small teams, a single VM. | No | Bundled PostgreSQL container, or external | [Docker]({{< relref "/docs/install/docker" >}}) |
| **Podman** (compose or Quadlet) | RHEL, Fedora and other Podman hosts, rootless or with systemd. | No | Bundled PostgreSQL container, or external | [Podman]({{< relref "/docs/install/podman" >}}) |

Not sure? Start with the [Quick start]({{< relref "/docs/getting-started/quickstart" >}}) on a laptop or a VM, then move to Kubernetes for production. The catalog export makes moving between installs easy.

## Requirements at a glance

| Item | Requirement |
|---|---|
| Kubernetes | 1.27 or newer, Helm 3.12 or newer |
| Docker | Docker Engine 24+ with the Compose v2 plugin |
| Podman | Podman 4.4+ (Quadlet needs 4.4+; rootless works) |
| PostgreSQL | 14 or newer. The bundled one is used unless you point Avalok at your own. |
| CPU / memory | All-in-one: 0.5 vCPU and 512 MB is enough to start. See [Scaling and sizing]({{< relref "/docs/operations/scaling-and-sizing" >}}). |
| Network (in) | Port 8080 (UI, API, WebSocket, agent connections) behind your ingress or load balancer. |
| Network (out) | To your Kubernetes API servers, object storage endpoints, SSH/WinRM hosts and your identity provider. |

## Ports

| Port | Serves | Expose it? |
|---|---|---|
| **8080** | Web UI, REST API, browser WebSocket, agent WebSocket and `/healthz` | Yes, through your ingress or load balancer |
| **9090** | Internal only: Prometheus `/metrics`, `/livez`, `/readyz` and hub-to-hub traffic | **No.** Keep it inside the cluster or host |

## After installing

1. Set the [public URL]({{< relref "/docs/configuration/reference" >}}#server) if you haven't. SSO and agent install commands need it.
2. [Set up SSO]({{< relref "/docs/authentication/overview" >}}) and [admin groups]({{< relref "/docs/authentication/groups-and-admins" >}}).
3. [Add sources]({{< relref "/docs/sources/overview" >}}) and group them into [products]({{< relref "/docs/using/products" >}}).
4. [Create teams and access grants]({{< relref "/docs/access-control/teams-and-access" >}}).
5. Set up [backups]({{< relref "/docs/operations/backup-and-restore" >}}) of the database **and** the encryption key.
