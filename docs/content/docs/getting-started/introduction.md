---
weight: 110
title: "Introduction"
description: "What Avalok is, who it is for and how it works."
icon: "info"
---

# Introduction

Avalok is a self-hosted web application for **live-tailing logs** and **reading log files** across your whole estate, with single sign-on and team-based access control. It is built for organisations with many teams and many services: about 100 users and 1,000+ services is the design target, and it scales out beyond that.

## What Avalok does

- **Live tail** from:
  - **Kubernetes**: EKS, AKS, GKE or any conformant cluster. New pods join an open stream automatically and deleted pods leave it.
  - **Object storage**: Amazon S3, Azure Blob Storage, Azure Files and Google Cloud Storage. Avalok follows the newest object under a prefix.
  - **Virtual machines**: EC2, Azure VMs and on-prem servers, through the lightweight **Avalok agent**. The agent reads log files, journald, Docker, containerd, IIS and the Windows Event Log.
  - **Agentless hosts**: SSH and WinRM, as a fallback when you can't install the agent.
- **Read, search and download files** in buckets and on VMs, including `.gz` files, without copying them anywhere first.
- **Single sign-on** with OIDC (Microsoft Entra ID, Okta, Google Workspace, Keycloak, Auth0 and others) or SAML 2.0 (Entra ID, Okta, ADFS and others). A built-in local `admin` account exists for first setup and recovery.
- **Teams and policies:** map your identity provider's groups to teams, then grant each team a role on every source that matches a label selector, for example `team=payments, env in (dev, staging)`.
- **Audit log** of sign-ins, streams opened, files read, downloaded and searched, and every configuration change.

## What Avalok does not do

Avalok is **not** a log storage or indexing system like Loki, Elasticsearch or Splunk.

- It does **not** ingest, copy or store your log lines. Lines pass through memory on their way to the browser and are gone afterwards. The only buffer is a small in-memory ring buffer (5,000 lines per source by default) that gives new viewers instant recent history.
- It does **not** search across historical time ranges. It can search the files that already exist in buckets and on VMs.

This is deliberate: there is no log data at rest to secure, retain or pay for.

## How it works

```mermaid
flowchart LR
    U["Browsers<br/>(SSO session)"] -->|HTTPS + WebSocket| ING["Ingress / load balancer"]
    ING --> API["api<br/>UI, REST, auth,<br/>WebSocket fan-out"]
    API <-->|interest + log frames| HUB["hub<br/>one upstream per source,<br/>ring buffers"]
    API --> PG[("PostgreSQL<br/>catalog, users,<br/>audit, encrypted secrets")]
    WRK["worker<br/>discovery, health,<br/>retention"] --> PG
    HUB --> K8S["Kubernetes API<br/>(EKS / AKS / GKE / any)"]
    HUB --> OBJ["S3 / Azure Blob /<br/>Azure Files / GCS"]
    HUB --> SSH["SSH / WinRM hosts<br/>(agentless fallback)"]
    AG1["avalok-agent<br/>on VMs"] -->|outbound WebSocket| ING
    AG2["avalok-agent<br/>in remote clusters"] -->|outbound WebSocket| ING
```

The server is a single container image that runs in one of four **roles**:

| Role | What it does |
|---|---|
| `api` | Serves the web UI and the REST API, handles sign-in and access checks, and sends log lines to browsers over WebSocket. Holds no state of its own. |
| `hub` | Owns the connections to your log sources. For each source that someone is watching it opens **one** upstream stream, keeps a ring buffer of recent lines, and shares the stream with every viewer. Agents connect here. |
| `worker` | Background jobs: Kubernetes discovery, health checks, audit retention. One instance is active at a time. |
| `all` | All three in one process. This is the default for Docker, Podman and small Kubernetes installs. |

Small installs run a single `all` process. Large installs run `api`, `hub` and `worker` separately, with [NATS](https://nats.io) carrying log frames between them. See [Scaling and sizing]({{< relref "/docs/operations/scaling-and-sizing" >}}).

### Why one upstream per source matters

If twenty engineers watch the same service during an incident, Avalok still opens only **one** log stream to Kubernetes (or one tail on the VM). The hub fans the lines out to all twenty browsers. Load on your clusters and hosts grows with the number of **sources being watched**, not the number of **people watching**.

Other built-in protections:

- Each browser has a bounded queue. A slow browser gets a "skipped N lines" marker instead of slowing everyone down.
- Every line has a sequence number. After a network blip or a server upgrade the browser resumes where it left off.
- The upstream stops 60 seconds after the last viewer leaves.

### The agent

`avalok-agent` is a small binary for Linux and Windows. It dials **out** to Avalok over a WebSocket on the same HTTPS address as the UI, so VMs need **no inbound ports** and Avalok stores **no SSH keys**. The agent only reads what its local allow-list permits, so even a compromised Avalok server can't make it read arbitrary files. See [VM agent]({{< relref "/docs/sources/vm-agent" >}}).

## Install options at a glance

| Method | Best for | Guide |
|---|---|---|
| Docker or Podman, one command | Evaluation, small teams, a single server | [Quick start]({{< relref "/docs/getting-started/quickstart" >}}), [Docker]({{< relref "/docs/install/docker" >}}), [Podman]({{< relref "/docs/install/podman" >}}) |
| Helm on Kubernetes | Production, any size | [Kubernetes]({{< relref "/docs/install/kubernetes" >}}), [EKS]({{< relref "/docs/install/eks" >}}), [AKS]({{< relref "/docs/install/aks" >}}) |

## Coming from Avalok v1?

Version 2 is a clean redesign. The following v1 features are **gone**:

- The `avalok tail`, `avalok serve` and `avalok server ...` command-line modes, and the standalone server binary. The server now ships only as a container image.
- Workspaces and environments. They are replaced by services, sources and labels.
- Self-registration and the approval flow. Users now sign in with SSO and are created automatically.
- The YAML config builder. It is replaced by forms in the UI, plus catalog import and export.

You can bring your v1 connections, services and credentials across with the importer. See [Upgrading]({{< relref "/docs/install/upgrading" >}}).
