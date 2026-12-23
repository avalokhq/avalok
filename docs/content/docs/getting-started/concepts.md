---
weight: 130
title: "Concepts"
description: "Fleet, sources, services, products, labels, teams, access grants, account types, agents and the hub."
icon: "school"
---

# Concepts

Avalok has a small vocabulary, built in layers. The **fleet** (connections and agents) reaches where logs live; **sources** are the things you tail or read there; **services** group sources into applications; **products** group everything one product runs on. On top, **account types**, **teams** and **access grants** decide who sees what. Once you know these words, the rest of the docs and the UI will make sense.

```mermaid
flowchart TB
    subgraph Fleet
        C1["Connection<br/>eks-prod (kubernetes)"]
        C2["Connection<br/>app-logs (s3)"]
        A1["Agent<br/>web-01 (VM)"]
    end
    subgraph Catalog
        S["Service<br/>payments-api"]
        SRC1["Source<br/>payments-api deployment"]
        SRC2["Source<br/>s3://app-logs/payments/"]
        SRC3["Source<br/>/var/log/payments/*.log"]
    end
    C1 --> SRC1
    C2 --> SRC2
    A1 --> SRC3
    SRC1 --> S
    SRC2 --> S
    SRC3 --> S
    S --> P["Product<br/>Online shop"]
    G["Access grant<br/>viewer on products where project=shop"] --> P
    T["Team Shop devs<br/>(IdP group: grp-shop)"] --> G
    O["Owner of Online shop"] -- "gives viewer access" --> P
```

## Connection

A **connection** is a place Avalok can reach, together with the credentials to reach it. Examples:

- a Kubernetes cluster (`kubernetes`)
- an AWS account or S3 bucket (`s3`)
- an Azure storage account for Blob or Files (`azureblob`, `azurefile`)
- a Google Cloud project for GCS (`gcs`)
- a group of SSH or WinRM hosts (`ssh`, `winrm`)

Credentials are encrypted at rest and are **write-only**: once saved, nobody can read them back through the UI or the API. When possible, use workload identity (IRSA, EKS Pod Identity, Azure Workload Identity, GKE Workload Identity) so there are no stored keys at all.

Admins manage connections under **Fleet → Connections**.

## Source

A **source** is one thing you can tail or read. Each source belongs to exactly one connection or one agent. Source kinds:

| Kind | What it is | Tail | Browse files |
|---|---|---|---|
| `k8s-workload` | A Kubernetes deployment, statefulset, daemonset, job, cronjob, pod or label selector. All its pods (and optionally all containers) are merged into one stream. | Yes | No |
| `object-prefix` | A bucket, container or share, plus an optional prefix. Tailing follows the newest object. | Yes | Yes |
| `file` | A file, directory or glob on a VM (agent, SSH or WinRM). | Yes | Yes |
| `journald` | A systemd unit or identifier on a Linux VM. | Yes | No |
| `docker` | A Docker container on a VM. | Yes | No |
| `containerd` | A containerd container on a VM. | Yes | No |
| `iis` | An IIS site's W3C log directory on a Windows VM. | Yes | Yes |
| `eventlog` | A Windows Event Log channel, for example `Application`. | Yes | No |

Sources are created in two ways:

- **Discovered:** Kubernetes workloads annotated `avalok.io/enabled: "true"`, and sources declared in an agent's local config. Avalok keeps these in sync automatically.
- **Manual:** added in the UI with **Add sources**, or through the API.

## Service

A **service** is a logical application, such as `payments-api` or `checkout-web`. It groups sources from anywhere: the prod deployment on EKS, the staging deployment on AKS, and the archived logs in S3 can all belong to one service. The **Catalog** page lists services, so people can find logs by application name without knowing where they physically live.

Discovered Kubernetes workloads are grouped into services automatically: by the `avalok.io/service` annotation, then the `app.kubernetes.io/name` label, then the workload name.

## Product

A **product** is a named container for everything one product runs on: namespaces from any cluster, whole servers or storage accounts, services, or single sources. You fill it with rules rather than by tagging each source, so new workloads in a namespace join automatically, and a shared piece (an auth gateway, say) can be in several products at once. Products are what people get access to. See [Products]({{< relref "/docs/using/products" >}}).

## Labels

**Labels** are `key=value` tags such as `env=prod`, `team=payments`, `region=eu-west-1`. Connections, services and sources all have labels. A source's **effective labels** combine, in order (later wins):

1. the connection's labels,
2. the service's labels,
3. the source's own labels,
4. **reserved labels** that Avalok sets itself and you can't override.

| Reserved label | Value |
|---|---|
| `avalok.io/connection` | The connection's name |
| `avalok.io/kind` | The source kind, for example `k8s-workload` |
| `avalok.io/service` | The service's name |
| `avalok.io/agent` | The agent's name, for agent sources |
| `avalok.io/namespace` | The Kubernetes namespace, for Kubernetes sources |
| `avalok.io/cluster` | The cluster (connection or agent) name, for Kubernetes sources |
| `avalok.io/source-id`, `avalok.io/connection-id`, `avalok.io/agent-id`, `avalok.io/service-id` | Stable IDs, used by product rules so renames don't break them. Not offered in label pickers. |

Labels come from Kubernetes annotations, EC2 and Azure instance tags reported by agents, enrollment tokens, agent config, and manual edits. Use them for filtering in the catalog and in product **label rules**, which decide which sources are in a product.

**Products have labels too**, set by admins: free-form `key=value` pairs that access grants match on. Avalok gives label keys and values no meaning; only the reserved `avalok.io/*` labels mean something.

## Teams and access grants

A **team** is a group of people, through **IdP groups** (groups from Entra ID, Okta and so on) or as **direct members** (local users, or anyone not in the right group). A team gives nothing by itself.

An **access grant** says:

> These **teams and people** are **owner** or **viewer** of the products that match **these product labels** (or of picked products, or of all products), optionally until a date.

For example, say you label products `project=shop`: a grant can make the team `Shop devs` (group `grp-shop`) viewer of every product with that label, including ones created later.

A user's access is the union of every grant that reaches them, directly or through their teams; per product, the highest level wins. Access to a product gives every source in it. Access is **deny by default**: a user no grant reaches sees *"You don't have access to any products yet."* See [Teams and access grants]({{< relref "/docs/access-control/teams-and-access" >}}).

## Account types and levels

Every user has one **account type**. It decides what they can do in Avalok itself:

| Account type | Can do |
|---|---|
| **Admin** | Everything: every product, the Fleet, the Catalog, users, teams, access grants, sign-in, settings |
| **Auditor** | Reads every product's logs, the Fleet, the Catalog, the audit log and the Admin area, without changing anything |
| **Member** | Only what access grants give them (the default) |
| **Guest** | Only what access grants give them, as viewer, with no downloads; admin-created, with a required expiry date |

On each product, a grant gives one of two **levels**:

| Level | Can do |
|---|---|
| `viewer` | Live tail, read, search and download files (Guests can't download) |
| `owner` | Viewer, plus give other people and teams viewer access to the product |

See [Account types and levels]({{< relref "/docs/access-control/roles" >}}).

## Agents

An **agent** (`avalok-agent`) is a small program you install on a VM or in a remote Kubernetes cluster. It connects **out** to Avalok and acts as its own connection. Admins enroll agents with a one-time token from **Fleet → Agents → Enroll**, and can revoke them at any time. The agent enforces a local allow-list of files, units, containers and channels. See [VM agent]({{< relref "/docs/sources/vm-agent" >}}).

## The hub

The **hub** is the part of Avalok that talks to your sources. For each source that at least one person is watching, it runs exactly one upstream tail, keeps the last 5,000 lines in memory, and shares the stream with all viewers. It stops the upstream about 60 seconds after the last viewer leaves. Agents connect to the hub. You only need to think about the hub when you [scale out]({{< relref "/docs/operations/scaling-and-sizing" >}}).

## Health

Every connection, source and agent has a health: `ok`, `degraded`, `down` or `unknown`. The worker checks health in the background on a schedule, so opening the catalog never fires off a thousand live checks. Use **Check now** on a source to force a check.
