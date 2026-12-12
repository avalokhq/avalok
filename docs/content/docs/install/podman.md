---
weight: 250
title: "Podman"
description: "Run Avalok with Podman, using podman compose or systemd Quadlet units, rootless or as root."
icon: "view_in_ar"
---

# Install with Podman

Avalok runs on Podman in two ways:

- **Compose** (`podman compose` or `podman-compose`) with the same `compose.yaml` as Docker. Quickest.
- **Quadlet**: systemd units that Podman turns into services. Best for long-running hosts: starts on boot, restarts on failure, and supports `podman auto-update`.

{{% alert context="info" %}}
**What you'll need**

- A Linux host with **Podman 4.4+** for Compose, or **Podman 5.0+** for the Quadlet units (they use a `.pod` file).
- For Compose: `podman compose` (Podman 4.7+, uses `docker-compose` or `podman-compose` behind the scenes) or `podman-compose` 1.0+.
- 1 vCPU and 1 GB of memory, and port 8080 free.

Time: 5 to 10 minutes.
{{% /alert %}}

## Option 1: the install script

The same one-liner as Docker detects Podman automatically:

```bash
curl -fsSL https://raw.githubusercontent.com/avalokhq/avalok/main/install.sh | sh
```

It looks for Docker first, then `podman compose`, then Podman 5.0+ for Quadlet. To choose yourself:

```bash
# Podman with Compose
curl -fsSL https://raw.githubusercontent.com/avalokhq/avalok/main/install.sh | sh -s -- --runtime podman
# Podman with systemd Quadlet units (recommended for long-running hosts)
curl -fsSL https://raw.githubusercontent.com/avalokhq/avalok/main/install.sh | sh -s -- --runtime quadlet
```

With `--runtime quadlet` the script:

1. Keeps its own copy of the unit files in `<install dir>/units/` and writes your settings to `<install dir>/avalok.env`.
2. Installs the units into `~/.config/containers/systemd/` (or `/etc/containers/systemd/` as root), pointing `EnvironmentFile=` at that `avalok.env` and setting the image tag and port.
3. Skips the PostgreSQL units when you pass `--external-db`.
4. Runs `systemctl daemon-reload`, starts `avalok.service`, and enables lingering for rootless installs so Avalok keeps running after you log out.

All flags are listed in [Docker: install script flags]({{< relref "/docs/install/docker" >}}#install-script-flags).

## Option 2: podman compose

```bash
mkdir -p ~/avalok && cd ~/avalok
curl -fsSLO https://raw.githubusercontent.com/avalokhq/avalok/main/deploy/compose/compose.yaml
curl -fsSL -o .env https://raw.githubusercontent.com/avalokhq/avalok/main/deploy/compose/.env.example
chmod 600 .env
# Fill in AVALOK_SECRETS_KEK, AVALOK_DATABASE_PASSWORD and AVALOK_PUBLIC_URL (see the Docker page).
podman compose up -d
podman compose ps
```

The Compose file only uses features that `podman-compose` understands and fully-qualified image names (`docker.io/library/postgres`, `ghcr.io/avalokhq/avalok`), so it works without a configured search registry.

If you use `compose.external-db.yaml` on **Podman older than 5.3**, delete the `extra_hosts: host.docker.internal:host-gateway` block (between the `# >>> host-gateway` and `# <<< host-gateway` comments). Older Podman doesn't understand `host-gateway`; it adds `host.containers.internal` by itself, so use that name in the database URL instead. The install script does this for you.

Older `podman-compose` versions ignore `condition: service_healthy`. That is fine: Avalok keeps retrying the database for up to `AVALOK_DATABASE_CONNECT_TIMEOUT` (2 minutes by default).

## Option 3: Quadlet (systemd)

The Quadlet files live in [`deploy/podman/`](https://github.com/avalokhq/avalok/tree/main/deploy/podman):

| File | Becomes | What it is |
|---|---|---|
| `avalok.pod` | `avalok-pod.service` | A pod that both containers join. Publishes port 8080 only. |
| `avalok-postgres.container` | `avalok-postgres.service` | PostgreSQL 17, with a TCP health check and `Notify=healthy` so Avalok only starts once the database is ready. |
| `avalok-pgdata.volume` | `avalok-pgdata-volume.service` | The named volume holding all data. |
| `avalok.container` | `avalok.service` | Avalok itself: read-only root filesystem, all capabilities dropped, `NoNewPrivileges`. |
| `avalok.env` | (environment file) | Settings for both containers. |

### Step 1: Copy the files

Rootless (runs as your user):

```bash
mkdir -p ~/.config/containers/systemd
cd ~/.config/containers/systemd
for f in avalok.pod avalok.container avalok-postgres.container avalok-pgdata.volume avalok.env; do
  curl -fsSLO "https://raw.githubusercontent.com/avalokhq/avalok/main/deploy/podman/$f"
done
chmod 600 avalok.env
```

As root, use `/etc/containers/systemd/` instead and drop `--user` from the commands below.

### Step 2: Fill in avalok.env

```bash
KEK=$(openssl rand -base64 32); PW=$(openssl rand -hex 24)
sed -i "s|^AVALOK_SECRETS_KEK=.*|AVALOK_SECRETS_KEK=$KEK|; \
        s|^AVALOK_DATABASE_PASSWORD=.*|AVALOK_DATABASE_PASSWORD=$PW|; \
        s|^POSTGRES_PASSWORD=.*|POSTGRES_PASSWORD=$PW|" avalok.env
```

Then edit `AVALOK_PUBLIC_URL`. Rules for this file:

- `KEY=value`, one per line. **No quotes**: Podman passes them through literally, so `"secret"` becomes a password with quote characters in it.
- `AVALOK_DATABASE_PASSWORD` and `POSTGRES_PASSWORD` must be **identical**.
- No comments after a value on the same line.

### Step 3: Start

```bash
systemctl --user daemon-reload
systemctl --user start avalok.service
systemctl --user status avalok.service
```

Systemd starts the pod, the volume and PostgreSQL first, because of the `Requires=` and `After=` lines.

### Step 4: Admin password and boot start

If `AVALOK_AUTH_BOOTSTRAP_PASSWORD` was empty, the generated password is in the journal:

```bash
journalctl --user -u avalok.service | grep -i password
```

For rootless services to start at boot without anyone logged in, enable lingering once:

```bash
sudo loginctl enable-linger "$USER"
```

The `[Install] WantedBy=default.target` lines take care of the rest. Quadlet units are generated, so `systemctl enable` is not needed and does not work on them.

### Networking inside the pod

Containers in a pod **share one network namespace**. That is why `avalok.container` sets `AVALOK_DATABASE_HOST=127.0.0.1`. This is the one place where `127.0.0.1` is correct. In Compose it is the service name `postgres` instead. See [Database connection]({{< relref "/docs/troubleshooting/database-connection" >}}).

### Automatic updates

Both containers have `AutoUpdate=registry`. Enable the timer to pull new images for the same tag nightly, with automatic rollback if the new container fails its health check:

```bash
systemctl --user enable --now podman-auto-update.timer
```

Pin a version (for example `Image=ghcr.io/avalokhq/avalok:2.0`) if you want only patch updates.

## Rootless notes

- **Ports below 1024.** Rootless Podman can't bind port 80 or 443. Keep 8080 and put a reverse proxy in front, or lower `net.ipv4.ip_unprivileged_port_start`.
- **Client IPs.** With rootless networking, Avalok may see connections as coming from the pod gateway rather than real client addresses. Put a reverse proxy in front and set `AVALOK_SERVER_TRUSTED_PROXIES`, so the audit log shows real IPs.
- **Reaching the host.** From a rootless container, the host is `host.containers.internal`, not `localhost`.
- **Resources.** Rootless containers can only use the cgroup controllers delegated to your user. On cgroup v2 this works out of the box on current distributions.

## SELinux

On Fedora, RHEL, Rocky and Alma, SELinux is enforcing by default.

- The provided files use **named volumes**, which need no relabeling.
- If you switch PostgreSQL to a host directory, add `:Z` so Podman relabels it for this container only:

  ```ini
  Volume=/srv/avalok/pgdata:/var/lib/postgresql/data:Z
  ```

- If you mount a file into Avalok (for example a config file or a CA bundle), use `:z` (shared) or `:Z` (private) as well, for example `Volume=/etc/avalok/config.yaml:/etc/avalok/config.yaml:ro,Z`.
- To confirm SELinux is the problem, look for `avc: denied` with `sudo ausearch -m avc -ts recent`. Don't disable SELinux; fix the label.

## Everyday commands (Quadlet)

| Task | Command |
|---|---|
| Status | `systemctl --user status avalok.service avalok-postgres.service` |
| Logs | `journalctl --user -u avalok.service -f` |
| Diagnostics | `podman exec avalok /avalok doctor` |
| Reset the admin password | `podman exec avalok /avalok admin reset-password` |
| Back up | `podman exec avalok-postgres pg_dump -U avalok avalok > avalok-$(date +%F).sql` |
| Stop | `systemctl --user stop avalok-pod.service` |

## Run with podman kube play

If you prefer Kubernetes-style YAML, capture the running pod once and replay it on other hosts:

```bash
podman generate kube avalok > avalok-pod.yaml     # from a working install
podman kube play avalok-pod.yaml                  # on another host
```

Review the generated file before sharing it: it contains the environment values, including secrets. The same networking rule applies: containers in one pod reach each other on `127.0.0.1`.
