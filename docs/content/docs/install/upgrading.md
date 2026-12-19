---
weight: 270
title: "Upgrading"
description: "Upgrade Avalok on Kubernetes, Docker and Podman, and upgrade the agents."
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

