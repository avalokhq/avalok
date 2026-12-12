---
weight: 240
title: "Docker"
description: "Run Avalok and PostgreSQL on one host with Docker, using the install script or Compose by hand."
icon: "deployed_code"
---

# Install with Docker

Run Avalok and a bundled PostgreSQL on a single Linux host. This is ideal for evaluation, small teams and single-VM installs. It is **not** highly available: for that, use [Kubernetes]({{< relref "/docs/install/kubernetes" >}}).

{{% alert context="info" %}}
**What you'll need**

- A Linux host (or macOS / Windows with WSL 2) with **Docker Engine 24+** and the **Compose v2 plugin** (`docker compose version`).
- 1 vCPU and 1 GB of memory for Avalok and PostgreSQL together, plus disk for the database (a few GB is plenty).
- Port 8080 free on the host, or another port of your choice.
- Optional: a DNS name and a reverse proxy for HTTPS.

Time: 5 minutes.
{{% /alert %}}

## Option 1: the install script (recommended)

### Step 1: Run it

```bash
curl -fsSL https://raw.githubusercontent.com/avalokhq/avalok/main/install.sh | sh
```

The script:

1. Detects a container runtime, in this order: Docker with Compose, then Podman with `podman compose`, then Podman Quadlet.
2. Creates the install folder (`/opt/avalok` when run as root, `~/avalok` otherwise), downloads `compose.yaml` and writes a `.env` with freshly generated secrets: the database password, the encryption key (`AVALOK_SECRETS_KEK`) and the admin password.
3. Pulls the images and starts **PostgreSQL** and **Avalok**. PostgreSQL sits on an *internal* network and is not published on the host.
4. Waits up to 3 minutes for Avalok's health check to pass. If it doesn't, it prints the logs, the output of `avalok doctor`, and a list of **likely causes and fixes**.
5. Prints a summary with **Open:** (the URL), **Username:** `admin`, **Password:**, and the path of the settings file.

The script is safe to run again. It **never overwrites an existing `.env`** (that file holds your encryption key), and it copies any file it changes into `backups/` inside the install folder first.

{{% alert context="info" %}}
The script needs **bash**. If you pipe it into a shell that isn't bash (such as `dash` on Debian and Ubuntu), it downloads itself again and re-runs under bash automatically. It only stops if bash isn't installed at all (on Alpine, run `apk add bash`).
{{% /alert %}}

### Step 2: Sign in

Open the printed URL, sign in as `admin`, and continue with [Quick start: connect something]({{< relref "/docs/getting-started/quickstart" >}}#step-3-connect-something-to-tail).

### Install script flags

Pass flags after `sh -s --`:

```bash
curl -fsSL https://raw.githubusercontent.com/avalokhq/avalok/main/install.sh \
  | sh -s -- --dir /opt/avalok --port 8080 --public-url https://logs.example.com --non-interactive
```

| Flag | What it does | When to use it |
|---|---|---|
| `--dir PATH` | Folder for `compose.yaml`, `.env` and helper files. Default: `/opt/avalok` as root, `~/avalok` otherwise. | You want the install somewhere specific. |
| `--port N` | Host port to publish Avalok on (the container port is always 8080). Default `8080`. | 8080 is taken, or you want port 80 without a proxy (needs root). |
| `--public-url URL` | Sets `AVALOK_PUBLIC_URL`: the address users type in the browser. Default: `http://<this host's IP>:<port>`. | Always, if people other than you will use it, and before setting up SSO or agents. |
| `--runtime docker\|podman\|quadlet` | Picks the container runtime. `quadlet` runs Avalok as Podman systemd units instead of Compose. | Both Docker and Podman are installed, or you want [Quadlet]({{< relref "/docs/install/podman" >}}). |
| `--external-db URL` | Uses your own PostgreSQL instead of the bundled one, for example `postgres://avalok:pw@db.internal:5432/avalok?sslmode=require`. | You have RDS, Azure Flexible Server, Cloud SQL or a central database server. See [External database]({{< relref "/docs/install/external-database" >}}). |
| `--version TAG` | Image tag to install, for example `2.0.0`. Default: the latest release. | Pin a version for predictable upgrades. |
| `--non-interactive` (or `-y`, `--yes`) | Never prompts; uses flags and defaults. | Automation (cloud-init, Ansible, CI). |
| `--upgrade` | Dumps the database to `backups/`, updates the Compose or unit files, pulls the new image and restarts. Keeps `.env` and data. | [Upgrading]({{< relref "/docs/install/upgrading" >}}). |
| `--uninstall` | Stops and removes the containers. Data and `.env` are kept. | Removing Avalok but maybe coming back. |
| `--uninstall --purge` | Also deletes the database volume and the install folder, **including `.env` and its encryption key**. | Removing **everything**. Irreversible. |
| `--reset-db` | Asks you to type `reset`, saves `.env` and a SQL dump (`backups/avalok-db.<time>.sql`), deletes the bundled database volume and starts fresh with the password in `.env`. Bundled database only. | The bundled database refuses the password (an old volume from an earlier install). See [Database connection]({{< relref "/docs/troubleshooting/database-connection" >}}#password-authentication-failed-after-reinstalling). Deletes all Avalok data. |
| `-h`, `--help` | Prints every option. | When in doubt. |

The script also reads two environment variables: `NO_COLOR=1` turns off colours, and `AVALOK_INSTALL_URL` changes where it re-downloads itself from (useful with a mirror).

To run a maintenance flag later, use the copy in the install folder (`cd /opt/avalok && sh install.sh --upgrade`), or pipe it again with `--dir` (`curl -fsSL https://raw.githubusercontent.com/avalokhq/avalok/main/install.sh | sh -s -- --upgrade --dir /opt/avalok`).

## Option 2: Docker Compose by hand

Use this if you'd rather not pipe a script to `sh`, or you manage files with your own tooling. The Compose file works with `docker compose` (v2), `docker-compose` 1.29+, `podman compose` and `podman-compose`.

### Step 1: Get the files

```bash
mkdir -p /opt/avalok && cd /opt/avalok
curl -fsSLO https://raw.githubusercontent.com/avalokhq/avalok/main/deploy/compose/compose.yaml
curl -fsSL -o .env https://raw.githubusercontent.com/avalokhq/avalok/main/deploy/compose/.env.example
chmod 600 .env
```

### Step 2: Fill in the required values

Generate the secrets:

```bash
echo "AVALOK_SECRETS_KEK=$(openssl rand -base64 32)"
echo "AVALOK_DATABASE_PASSWORD=$(openssl rand -hex 24)"
```

Edit `.env` and set at least:

| Variable | What it is | Example |
|---|---|---|
| `AVALOK_SECRETS_KEK` | Encryption key for stored credentials. **Never lose or change it.** | output of `openssl rand -base64 32` |
| `AVALOK_DATABASE_PASSWORD` | Password for the bundled PostgreSQL. Used by both containers. | output of `openssl rand -hex 24` |
| `AVALOK_PUBLIC_URL` | The URL people open. | `http://192.168.1.20:8080` or `https://logs.example.com` |
| `AVALOK_AUTH_BOOTSTRAP_PASSWORD` | Optional. The first password of the `admin` user. If empty, a random one is printed in the logs on first start. | `Change-me-2026!` |

Compose-only settings (read by `compose.yaml`, not by Avalok):

| Variable | Default | What it does |
|---|---|---|
| `AVALOK_PORT` | `8080` | Host port to publish. |
| `AVALOK_BIND_ADDRESS` | `0.0.0.0` | Host address to bind. Use `127.0.0.1` when a reverse proxy on the same host is in front. |
| `AVALOK_IMAGE` | `ghcr.io/avalokhq/avalok` | Image to run, for a mirror or private registry. |
| `AVALOK_VERSION` | `latest` | Image tag. Pin it, for example `2.0.0`. |

Every other `AVALOK_*` setting is described in the [configuration reference]({{< relref "/docs/configuration/reference" >}}).

### Step 3: Start

```bash
docker compose up -d
docker compose ps
```

Wait until `avalok` shows `healthy` (up to a minute on first start, while PostgreSQL initialises).

### Step 4: Get the admin password

If you didn't set `AVALOK_AUTH_BOOTSTRAP_PASSWORD`:

```bash
docker compose logs avalok | grep -i password
```

## How the Compose file is laid out

- **Two networks.** `backend` is *internal*: PostgreSQL lives only there and has no route to the outside. `frontend` publishes Avalok's port and gives it outbound access to clusters, clouds and agents.
- **Avalok connects to the database at host `postgres`**, the Compose service name. It is set in `compose.yaml`, so you don't configure it. Never change it to `localhost`: inside a container that is the container itself. See [Database connection]({{< relref "/docs/troubleshooting/database-connection" >}}).
- **Only port 8080 is published.** Port 9090 (metrics, readiness) stays inside the container network.
- **Hardened container:** read-only root filesystem, all Linux capabilities dropped, a `/tmp` tmpfs, and a built-in health check (`/avalok healthcheck`).
- **Data** lives in the `pgdata` volume. That volume plus the `.env` file is everything you need to back up.

## Use your own PostgreSQL

Use `compose.external-db.yaml` **instead of** `compose.yaml`:

```bash
curl -fsSLO https://raw.githubusercontent.com/avalokhq/avalok/main/deploy/compose/compose.external-db.yaml
# in .env:
#   AVALOK_DATABASE_URL=postgres://avalok:PASSWORD@mydb.example.com:5432/avalok?sslmode=require
docker compose -f compose.external-db.yaml up -d
```

Or put `COMPOSE_FILE=compose.external-db.yaml` in `.env` so that a plain `docker compose up -d` uses it. For a database **on the same host**, see [External database]({{< relref "/docs/install/external-database" >}}#database-on-the-same-host-as-docker).

## Put HTTPS in front

Avalok itself speaks plain HTTP on 8080. For anything beyond a lab, put a reverse proxy with TLS in front and set `AVALOK_PUBLIC_URL` to the `https://` address. A minimal [Caddy](https://caddyserver.com) example:

```text
logs.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

Set `AVALOK_BIND_ADDRESS=127.0.0.1` so Avalok is only reachable through the proxy, and `AVALOK_SERVER_TRUSTED_PROXIES=127.0.0.1/32` so audit entries show real client IPs. For nginx, see [WebSockets and proxies]({{< relref "/docs/troubleshooting/websockets-and-proxies" >}}).

## Everyday commands

Run these in the install folder.

| Task | Command |
|---|---|
| Status | `docker compose ps` |
| Follow Avalok's logs | `docker compose logs -f avalok` |
| Run the diagnostics | `docker compose exec avalok /avalok doctor` |
| Reset the admin password | `docker compose exec avalok /avalok admin reset-password` |
| Restart | `docker compose restart avalok` |
| Stop everything | `docker compose down` (keeps data) |
| Back up the database | `docker compose exec -T postgres pg_dump -U avalok avalok > avalok-$(date +%F).sql` |
| Open a SQL shell | `docker compose exec postgres psql -U avalok` |

## Next steps

- [Set up SSO]({{< relref "/docs/authentication/overview" >}})
- [Upgrade]({{< relref "/docs/install/upgrading" >}})
- [Back up]({{< relref "/docs/operations/backup-and-restore" >}})
