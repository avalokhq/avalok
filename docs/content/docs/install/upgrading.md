---
weight: 270
title: "Upgrading"
description: "Upgrade Avalok v2 on Kubernetes, Docker and Podman, and import your Avalok v1 configuration."
icon: "upgrade"
---

# Upgrading

## Before every upgrade

1. **Read the release notes** on [GitHub Releases](https://github.com/avalokhq/avalok/releases) for breaking changes.
2. **Back up the database.** Migrations only move forward. See [Backup and restore]({{< relref "/docs/operations/backup-and-restore" >}}).
3. **Check you still have the encryption key (KEK)** somewhere safe.
4. Upgrade one minor version at a time if you are several behind (for example 2.1 → 2.2 → 2.3). Patch versions can be skipped.

## Kubernetes (Helm)

```bash
helm upgrade avalok oci://ghcr.io/avalokhq/charts/avalok -n avalok -f values.yaml --version 2.1.0
```

What happens:

1. Each new pod first runs the **migrate** init container, which applies new database migrations (under a database lock, so several pods starting at once is safe). If it fails, the new pod never becomes ready and the old pods keep serving.
2. Pods roll one at a time. Each old pod stops accepting new streams, tells connected browsers to **reconnect**, and drains for up to `AVALOK_SERVER_SHUTDOWN_GRACE` (25 s).
3. Browsers reconnect to a new pod and **resume** each stream from the last line they received, so nobody needs to reload the page. In `allInOne` mode with one replica there is a short gap of a few seconds; with `distributed` mode and 2+ replicas there is none.

Check progress:

```bash
kubectl -n avalok get pods
kubectl -n avalok logs deploy/avalok -c migrate     # deploy/avalok-api in distributed mode
kubectl -n avalok rollout status deploy/avalok
```

Roll back the application (not the database) with `helm rollback avalok -n avalok`. This works as long as the release notes don't flag the migration as incompatible with the previous version.

## Docker / Podman (install script)

From anywhere:

```bash
curl -fsSL https://raw.githubusercontent.com/avalokhq/avalok/main/install.sh | sh -s -- --upgrade --dir /path/to/install
```

Pin a version with `--version 2.1.0`. The script keeps `.env` and the database volume, pulls the new image, restarts Avalok and waits for it to be healthy. Avalok runs migrations on startup.

## Docker / Podman (Compose by hand)

```bash
cd /opt/avalok
# Change AVALOK_VERSION in .env if you pin versions, then:
docker compose pull
docker compose up -d
docker compose ps        # wait for "healthy"
```

## Podman Quadlet

Change the tag on the `Image=` line in `avalok.container` (if pinned), then:

```bash
systemctl --user daemon-reload
systemctl --user restart avalok.service
```

Or let `podman auto-update` handle it (see [Podman]({{< relref "/docs/install/podman" >}}#automatic-updates)).

## Upgrading the agents

Agents announce their version. **Fleet → Agents** flags any that are older than the server. Upgrade them by re-running the install one-liner on the host (it upgrades in place and keeps the agent's identity), or with your SSM / Azure Run Command rollout. See [VM agent]({{< relref "/docs/sources/vm-agent" >}}#upgrade-and-uninstall). The server accepts agents with the same protocol version, so you can upgrade the server first and the agents over the following days.

---

## Moving from Avalok v1 to v2

Avalok v2 is a new design. There is no in-place upgrade: install v2 next to v1, import your v1 configuration, check it, then retire v1.

### What changes

| v1 | v2 |
|---|---|
| `avalok serve` and `avalok tail` on your laptop | Removed. Avalok is always a server. |
| `avalok server` binary with `server.yaml` | A container image, installed with Helm, Docker or Podman. |
| Workspaces → environments → targets → services | **Connections**, **sources** and **services**, organised with **labels** (for example `env=prod`). |
| Path-based scopes per user | **Teams** mapped from IdP groups, with **label-selector policies**. |
| Username/password, registration and approval | **SSO** (OIDC or SAML) with automatic user creation, plus one local `admin`. |
| SSH-only access to VMs | The **agent** (outbound only), with SSH/WinRM as a fallback. |
| YAML config builder | Forms in the UI, plus YAML import and export of the catalog. |

### How v1 maps to v2

| v1 item | Becomes in v2 |
|---|---|
| Kubernetes target (kubeconfig) | A `kubernetes` connection in kubeconfig mode |
| SSH target | An `ssh` connection |
| WinRM target | A `winrm` connection |
| S3 / Azure Blob / Azure Files / GCS service | A storage connection plus an `object-prefix` source |
| Service on a target (docker, file, journalctl, iis, eventlog, containerd) | A source of the same kind on that connection |
| Workspace name | Label `workspace=<name>` |
| Environment name | Label `env=<name>` |
| Managed credentials | Stored, encrypted, on the matching connection |
| Users, roles, scopes | **Not imported.** Recreate access as teams and policies. |
| Local Docker / file / journalctl services on the v1 server host | **Not imported.** Install the agent on that host instead. |

### Step 1: Export from v1

Collect your v1 workspace file(s) (`avalok.yaml`) and, for v1 server installs, the `server.yaml` export from the v1 admin page.

### Step 2: Dry-run the import

Either in the UI: **Admin → Diagnostics → Import from v1**, then drop the YAML file. Avalok runs a dry run first and shows what would be imported; nothing changes until you click **Apply import**.

Or with the CLI inside the v2 container (Docker and Podman). Without `--apply` it only reports what it would do:

```bash
docker compose cp avalok.yaml avalok:/tmp/avalok.yaml
docker compose exec avalok /avalok import-v1 /tmp/avalok.yaml
```

The report lists how many connections, services and sources would be created, plus **warnings** (for example "kubeconfig uses an exec plugin, which is not available in Avalok; replace it with a token") and **skipped** items with the reason.

{{% alert context="info" %}}
The Avalok container has a read-only root filesystem, but `/tmp` is writable, so copy files there. On Kubernetes, `kubectl cp` needs `tar` in the container; the image is distroless and has none, so use the UI import on Kubernetes.
{{% /alert %}}

### Step 3: Apply

```bash
docker compose exec avalok /avalok import-v1 /tmp/avalok.yaml --apply
```

Imported entries are marked with origin `imported`. Running the import again doesn't create duplicates.

### Step 4: Check and finish

1. Open **Fleet → Connections** and click **Test** on each imported connection. Fix any that use exec-plugin kubeconfigs or expired keys.
2. Open the **Catalog** and tail a few services.
3. Create [teams and policies]({{< relref "/docs/access-control/teams-and-policies" >}}). The `env` and `workspace` labels from the import make good selectors, for example `workspace=payments, env in (dev, staging)`.
4. Replace SSH connections with the [agent]({{< relref "/docs/sources/vm-agent" >}}) where you can.
5. Tell users the new URL and retire v1.
