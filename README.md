<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="web/public/avalok-dark-mode.png" />
    <source media="(prefers-color-scheme: light)" srcset="web/public/avalok-light-mode.png" />
    <img alt="avalok" src="web/public/avalok-light-mode.png" width="320" />
  </picture>
</p>

<p align="center">
  Live logs from every cluster, server and bucket &mdash; without handing out infrastructure access.
</p>

<p align="center">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="MIT License" /></a>
  <img src="https://img.shields.io/badge/go-1.26+-00ADD8?logo=go&logoColor=white" alt="Go 1.26+" />
  <img src="https://img.shields.io/badge/node-22+-339933?logo=node.js&logoColor=white" alt="Node 22+" />
  <img src="https://img.shields.io/badge/kubernetes-native-326CE5?logo=kubernetes&logoColor=white" alt="Kubernetes native" />
  <img src="https://img.shields.io/badge/react-19-61DAFB?logo=react&logoColor=black" alt="React 19" />
  <a href="https://avalokhq.github.io/avalok/"><img src="https://img.shields.io/badge/docs-avalokhq.github.io-blue" alt="Documentation" /></a>
  <a href="https://github.com/avalokhq/avalok/pulls"><img src="https://img.shields.io/badge/PRs-welcome-brightgreen.svg" alt="PRs Welcome" /></a>
</p>

---

Avalok gives your whole engineering team **live tail** and **log-file reading** for Kubernetes workloads, VMs and cloud storage, from one web UI. People sign in with SSO and see only the products they've been given access to. Avalok holds the cluster and cloud credentials, so nobody else needs them. It doesn't copy or store your logs: it reads them where they are.

## Features

- **Live tail** Kubernetes Deployments, StatefulSets, DaemonSets, Jobs and CronJobs: all pods, restarts included, in one stream shared by every viewer.
- **VM logs** via a small outbound-only agent: journald, files, Docker, containerd, Windows Event Log and IIS. Agentless SSH and WinRM also work.
- **Log files** in Amazon S3, Azure Blob Storage, Azure Files and Google Cloud Storage: browse, page through, search and download, with live follow of the newest object.
- **Catalog** of services with labels, health and auto-discovery (`avalok.io/enabled: "true"` on a workload).
- **Products**: put everything a product runs on in one place, from namespaces in any cluster to servers, storage and Windows hosts. A shared piece, like an auth gateway, can be in several products.
- **Access by product**: access grants give teams and people **owner** or **viewer** on every product that matches your own product labels, optionally until a date. Owners give viewer access on their own products.
- **SSO** with OIDC and SAML (Entra ID, Okta, Google, Keycloak, ADFS), with **teams mapped from IdP groups**.
- **Local users** with invite links, CSV import and authenticator-app two-factor, next to SSO on the same account. Account types **Admin, Auditor, Member and Guest**; Guests are time-limited accounts for outsiders, without downloads.
- **Audit log** of who tailed, read or downloaded what.
- **Remote clusters** with the cluster agent: no inbound access, no kubeconfig to share.
- **Workload identity** for EKS, AKS and GKE: no long-lived cloud keys.
- **Scales out**: one pod for most teams, or separate api, hub and worker tiers with NATS for high availability.

## Core concepts

Avalok is built in layers. Each one uses the layer below it, and each has a clear owner:

```mermaid
flowchart LR
  subgraph L1["1 · Fleet"]
    C["Connections<br/>clusters, cloud accounts,<br/>SSH and WinRM hosts"]
    AG["Agents<br/>VMs and remote clusters"]
  end
  subgraph L2["2 · Sources"]
    SRC["One thing to tail or read<br/>a workload, a bucket prefix,<br/>a log file, a systemd unit"]
  end
  subgraph L3["3 · Services"]
    SVC["One application<br/>payments-api"]
  end
  subgraph L4["4 · Products"]
    PRD["What a product runs on<br/>Online shop"]
  end
  C --> SRC
  AG --> SRC
  SRC --> SVC
  SVC --> PRD
  SRC -. "or directly: a namespace,<br/>a host, a bucket" .-> PRD
  subgraph L5["5 · People and access"]
    T["Teams<br/>IdP groups or direct members"]
    G["Access grants<br/>owner / viewer on products<br/>by product labels"]
  end
  T --> G
  G -. "owner / viewer" .-> PRD
```

| Layer | What it is | Example | Who manages it |
|---|---|---|---|
| **1. Fleet** | **Where logs live**, and how to reach them: a **connection** holds the credentials for a cluster, a cloud account or a group of hosts, and an **agent** runs on a VM or in a remote cluster and connects out to Avalok. Nobody else needs these credentials. | `eks-prod` (Kubernetes), `app-logs` (S3), agent `web-01` | **Admins only** (**Fleet**) |
| **2. Sources** | **One thing you can tail or read**, on one connection or agent. Discovered automatically (Kubernetes workloads annotated `avalok.io/enabled: "true"`, agent config) or added by hand. | Deployment `payments-api` in `payments-prod`; `s3://app-logs/payments/` | **Admins only** |
| **3. Services** | **One application**, whatever it runs on. A service groups its sources from anywhere: prod on EKS, staging on AKS, archives in S3. The **Catalog** (admins and auditors) lists services, so they find logs by app name. | `payments-api` | **Admins only** |
| **4. Products** | **Everything one product runs on**, filled by rules: whole namespaces, clusters, hosts or storage, services, or single sources. New workloads join automatically, and a shared piece (such as an auth gateway) can be in several products. Products carry free-form labels that you choose. | `Online shop` = `checkout-*` namespaces + `payments-api` + the IIS front end, labelled `project=shop` | **Admins only** |
| **5. People and access** | **Who sees what.** Access is denied by default. **Teams** group people (from IdP groups, or added by hand). **Access grants** give teams and people **owner** or **viewer** on products: by product labels, picked products, or all products. Owners give viewer access on the products they own. | Team `Shop devs` is viewer of every product labelled `project=shop` | Admins (**Admin → Teams**, **Admin → Access**); owners for viewer access on their products |

Every person also has one **account type**, which decides what they can do in Avalok itself:

| Account type | Can do |
|---|---|
| **Admin** | Everything: every product, the Fleet, the Catalog, users, teams, access grants, sign-in, settings. |
| **Auditor** | Reads every product's logs, the Fleet, the Catalog, the audit log and the Admin area, without changing anything. |
| **Member** | Only what access grants give them, as owner or viewer of products. The default. |
| **Guest** | Only what access grants give them, as viewer, with no downloads. Created by admins, with a required expiry date. |

On a product, **viewers** tail, read, search and download its logs (Guests can't download), and **owners** can also give other people and teams viewer access. Access to a product gives every source in it.

**In practice**, a typical setup takes four steps:

1. An admin connects the fleet: a cluster, a bucket, an agent on a VM.
2. Sources show up, and are grouped into services in the Catalog.
3. An admin creates a product, `Online shop`, adds the shop's namespaces and hosts, and labels it `project=shop` (the label is your own choice; Avalok gives it no meaning).
4. An admin gives the team `Shop leads`, mapped from an IdP group, **owner** on products labelled `project=shop`. A lead then gives the support engineers **viewer** access from the product's **Access** tab.

Each person then sees exactly their slice, and nobody holds a kubeconfig or a cloud key. See [Concepts](https://avalokhq.github.io/avalok/docs/getting-started/concepts/), [Account types and levels](https://avalokhq.github.io/avalok/docs/access-control/roles/) and [Teams and access grants](https://avalokhq.github.io/avalok/docs/access-control/teams-and-access/) for the details.

## Install

**Docker or Podman** (one Linux host, with a bundled PostgreSQL):

```bash
curl -fsSL https://raw.githubusercontent.com/avalokhq/avalok/main/install.sh | sh
```

**Kubernetes** (Helm 3, Kubernetes 1.27+):

```bash
helm install avalok oci://ghcr.io/avalokhq/charts/avalok \
  -n avalok --create-namespace \
  --set ingress.enabled=true \
  --set ingress.host=avalok.example.com

# The generated admin password:
kubectl -n avalok get secret avalok-secrets -o jsonpath='{.data.adminPassword}' | base64 -d; echo
```

Then open the URL, sign in as `admin`, and follow [the quickstart](https://avalokhq.github.io/avalok/docs/getting-started/quickstart/).

## How it works

```mermaid
flowchart LR
  U[Browsers<br/>SSO sign-in] -- HTTPS + WebSocket --> A[Avalok]
  A --- DB[(PostgreSQL<br/>catalog, users, audit,<br/>encrypted credentials)]
  A -- Kubernetes API --> K[Clusters]
  A -- S3 / Azure / GCS APIs --> O[Buckets and shares]
  A -- SSH / WinRM --> H[Hosts]
  AG[Agents on VMs and<br/>remote clusters] -- outbound WebSocket --> A
```

- Avalok opens **one upstream connection per source**, no matter how many people watch it, and fans the lines out to every viewer.
- **Agents** connect out to Avalok over HTTPS/WebSocket with a per-agent secret from a one-time enrollment token. They never accept inbound connections, and a local allow-list limits what they can read.
- **Access** is denied by default. Access grants give teams and people a level on products, matched by product labels you define, and access is re-checked on open streams every 30 seconds.
- Credentials are encrypted with a key you hold. PostgreSQL stores configuration, never log lines.

## Documentation

**[avalokhq.github.io/avalok](https://avalokhq.github.io/avalok/)**

| | |
|---|---|
| [Getting started](https://avalokhq.github.io/avalok/docs/getting-started/) | Concepts and a 10-minute quickstart. |
| [Install](https://avalokhq.github.io/avalok/docs/install/) | Kubernetes, EKS, AKS, Docker, Podman, external PostgreSQL, upgrading. |
| [Sources](https://avalokhq.github.io/avalok/docs/sources/) | Kubernetes, S3, Azure, GCS, VM agent, SSH, WinRM. |
| [Authentication](https://avalokhq.github.io/avalok/docs/authentication/) and [access control](https://avalokhq.github.io/avalok/docs/access-control/) | SSO, local users, two-factor, account types, groups, teams and access grants. |
| [Operations](https://avalokhq.github.io/avalok/docs/operations/) | Sizing, monitoring, backups, security, high availability. |
| [Troubleshooting](https://avalokhq.github.io/avalok/docs/troubleshooting/) | Symptom-based fixes. |
| [API](https://avalokhq.github.io/avalok/docs/api/) | REST and live tail WebSocket. |

## Development

Needs Go 1.26+ and Node.js 22+.

```bash
# Build the web UI, bin/avalok and the agents (bin/avalok-agent, bin/avalok-agent.exe)
./build.sh

# Add the container image avalok:dev
./build.sh --image

# Work on the UI without a backend (mock server with fake data)
cd web && npx vite --config mock/vite.config.ts
```

| Path | What's there |
|---|---|
| `cmd/avalok`, `cmd/avalok-agent` | Server and agent entry points. |
| `internal/` | API, hub, connectors, agent, auth, store. |
| `web/` | React UI. Follow `web/DESIGN.md`. |
| `deploy/` | Helm charts, Compose and Podman files. |
| `docs/` | This documentation site (Hugo). |

Releases ship signed container images (cosign) and agent binaries with SLSA provenance.

## License

[MIT](LICENSE)
