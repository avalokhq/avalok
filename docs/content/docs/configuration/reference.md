---
weight: 310
title: "Reference"
description: "Every AVALOK_* environment variable, with its default, an example and when to change it."
icon: "list_alt"
---

# Configuration Reference

Every setting below can be set as an **environment variable** (`AVALOK_` + the name shown) or in the **YAML config file** (the key shown in the *YAML key* column). Environment variables win over the file.

## How values are written

| Type | Format | Examples |
|---|---|---|
| Text | As is | `https://avalok.example.com` |
| Number | Whole number | `5000` |
| True/false | `true` or `false` (also `1`/`0`) | `false` |
| Duration | A number with a unit: `s`, `m` or `h`. There is no `d` for days: use hours. | `30s`, `5m`, `12h`, `2160h` (90 days) |
| List | Comma-separated in an env var; a YAML list in the file | `platform-admins,sre` |

**Secrets from files.** Add `_FILE` to any variable name to read the value from a file instead, for example `AVALOK_SECRETS_KEK_FILE=/run/secrets/kek`. A trailing newline is removed. This is how Docker secrets and Kubernetes Secret volumes are usually mounted. If both `AVALOK_X` and `AVALOK_X_FILE` are set, the file wins.

**Config file location.** `AVALOK_CONFIG=/etc/avalok/config.yaml` loads a YAML file before environment variables are applied. See [Config file]({{< relref "/docs/configuration/config-file" >}}).

## Role

| Variable | YAML key | Default | Example | What it does and when to change it |
|---|---|---|---|---|
| `AVALOK_ROLE` | `role` | `all` | `api` | Which components this process runs: `all` (everything in one process), `api` (UI, REST, sign-in, browser WebSockets), `hub` (connections to sources, ring buffers, agents) or `worker` (discovery, health checks, retention). Leave it at `all` for Docker, Podman and Helm `allInOne` mode. The Helm chart sets it for you in `distributed` mode. Any role other than `all` requires `AVALOK_BROKER_MODE=nats`. |

## Server

| Variable | YAML key | Default | Example | What it does and when to change it |
|---|---|---|---|---|
| `AVALOK_SERVER_ADDR` | `server.addr` | `:8080` | `:8443` | Address and port for the web UI, REST API, browser WebSocket, agent WebSocket and `/healthz`. Change it only if 8080 clashes with something inside the container or pod. |
| `AVALOK_SERVER_INTERNAL_ADDR` | `server.internal_addr` | `:9090` | `:9091` | Internal port for Prometheus `/metrics`, `/livez`, `/readyz` and hub-to-hub traffic. **Never expose it publicly.** |
| `AVALOK_PUBLIC_URL` | `server.public_url` | *(empty)* | `https://avalok.example.com` | The address people type in their browser, without a trailing slash. Used to build SSO redirect URIs, decide whether cookies are `Secure`, check the `Origin` of requests, and pre-fill agent install commands. **Required for SSO.** Set it on every install that others use. |
| `AVALOK_SERVER_TLS_CERT` | `server.tls_cert` | *(empty)* | `/etc/avalok/tls/tls.crt` | Path to a PEM certificate. Set it together with `AVALOK_SERVER_TLS_KEY` to make Avalok serve HTTPS itself. Usually TLS ends at your ingress or reverse proxy instead, and you leave both empty. |
| `AVALOK_SERVER_TLS_KEY` | `server.tls_key` | *(empty)* | `/etc/avalok/tls/tls.key` | Path to the PEM private key for the certificate above. Set both or neither. |
| `AVALOK_SERVER_TRUSTED_PROXIES` | `server.trusted_proxies` | *(empty)* | `10.0.0.0/8,127.0.0.1/32` | Network ranges (CIDRs) of your load balancers and reverse proxies. Avalok only believes their `X-Forwarded-For` header, so the audit log and rate limits (including the per-IP agent enrollment limit) use the real client IP. `X-Forwarded-For` from anyone else is ignored. Set it whenever there is a proxy in front. Leave empty if clients connect directly. |
| `AVALOK_SERVER_SHUTDOWN_GRACE` | `server.shutdown_grace` | `25s` | `55s` | On shutdown (a deploy, `docker stop`), how long Avalok waits for browsers and agents to move to another instance before closing. Keep it below the platform's kill timeout: Kubernetes `terminationGracePeriodSeconds` (30 s by default) or Compose `stop_grace_period` (30 s in the shipped file). |

## Database

Avalok needs PostgreSQL 14+. Set **either** `AVALOK_DATABASE_URL` **or** the separate fields. See [External database]({{< relref "/docs/install/external-database" >}}).

| Variable | YAML key | Default | Example | What it does and when to change it |
|---|---|---|---|---|
| `AVALOK_DATABASE_URL` | `database.url` | *(empty)* | `postgres://avalok:pw@db:5432/avalok?sslmode=require` | The full connection URL. When set, every field below except `MAX_CONNS`, `CONNECT_TIMEOUT` and `AUTO_MIGRATE` is ignored. Handy for managed databases that give you a URL. URL-encode special characters in the password. |
| `AVALOK_DATABASE_HOST` | `database.host` | `postgres` | `mydb.abc123.eu-west-1.rds.amazonaws.com` | Database host name. The default `postgres` is the service name in the shipped Compose file. In a Podman pod it is `127.0.0.1`. **Never `localhost` for a database in another container or on the host.** |
| `AVALOK_DATABASE_PORT` | `database.port` | `5432` | `6432` | Database port. |
| `AVALOK_DATABASE_NAME` | `database.name` | `avalok` | `avalok_prod` | Database name. |
| `AVALOK_DATABASE_USER` | `database.user` | `avalok` | `svc_avalok` | Database user. It should own the database. |
| `AVALOK_DATABASE_PASSWORD` | `database.password` | *(empty)* | `AVALOK_DATABASE_PASSWORD_FILE=/run/secrets/db` | Database password. Prefer the `_FILE` form or a Kubernetes Secret. |
| `AVALOK_DATABASE_SSLMODE` | `database.sslmode` | `disable` | `require` | TLS to the database: `disable`, `require`, `verify-ca` or `verify-full`. `disable` is only right for the bundled database on a private network. Managed databases need at least `require`. |
| `AVALOK_DATABASE_SSLROOTCERT` | `database.sslrootcert` | *(empty)* | `/etc/avalok/rds-global-bundle.pem` | CA bundle used to verify the database certificate with `verify-ca` or `verify-full`. |
| `AVALOK_DATABASE_MAX_CONNS` | `database.max_conns` | `20` | `10` | Maximum database connections **per Avalok process**. Lower it when many pods share a small database. Total = this × number of pods. |
| `AVALOK_DATABASE_CONNECT_TIMEOUT` | `database.connect_timeout` | `2m` | `5m` | How long startup keeps retrying the database (with backoff) before giving up with a clear error. Raise it if the database starts slowly, for example after a host reboot. |
| `AVALOK_DATABASE_AUTO_MIGRATE` | `database.auto_migrate` | `true` | `false` | Runs schema migrations at startup. Applies to role `all` only. The Helm chart turns this off and runs `avalok migrate` in an init container (named `migrate`) instead. Turn it off if your DBA applies migrations with `avalok migrate`. |

## Broker

The broker carries log lines from hubs to API servers.

| Variable | YAML key | Default | Example | What it does and when to change it |
|---|---|---|---|---|
| `AVALOK_BROKER_MODE` | `broker.mode` | `memory` | `nats` | `memory` keeps everything in one process. Correct for role `all` with one replica. `nats` uses a NATS server, so separate `api` and `hub` pods can share streams. Required for any role other than `all`. |
| `AVALOK_BROKER_NATS_URL` | `broker.nats_url` | *(empty)* | `nats://avalok-nats:4222` | NATS address. Required when the mode is `nats`. The Helm chart sets it when `nats.enabled=true`. |

## Secrets (encryption)

| Variable | YAML key | Default | Example | What it does and when to change it |
|---|---|---|---|---|
| `AVALOK_SECRETS_KEK` | `secrets.kek` | *(none, required)* | `AVALOK_SECRETS_KEK_FILE=/run/secrets/kek` | The **key-encryption key**: a base64-encoded 32-byte key that protects every stored credential (kubeconfigs, cloud keys, SSH keys, SSO client secrets). Generate it with `openssl rand -base64 32`. **If you lose it, every stored credential has to be re-entered.** Back it up separately from the database. The installers and the Helm chart generate one for you. |
| `AVALOK_SECRETS_PREVIOUS_KEKS` | `secrets.previous_keks` | *(empty)* | `oldkeyAAA...=,olderkeyBBB...=` | Old KEKs, still accepted for **decrypting** during a key rotation. Set the new key as `AVALOK_SECRETS_KEK`, list the old one here, run `avalok admin rotate-kek`, then remove it. See [Security]({{< relref "/docs/operations/security" >}}#rotate-the-encryption-key). |

## Authentication

| Variable | YAML key | Default | Example | What it does and when to change it |
|---|---|---|---|---|
| `AVALOK_AUTH_SESSION_TTL` | `auth.session_ttl` | `12h` | `24h` | The absolute lifetime of a sign-in. After this, users sign in again even if they are active. |
| `AVALOK_AUTH_IDLE_TIMEOUT` | `auth.idle_timeout` | `2h` | `8h` | Signs users out after this long without any activity. An open live-tail tab counts as activity. |
| `AVALOK_AUTH_LOCAL` | `auth.local` | `true` | `false` | Enables username/password sign-in for local users (the built-in `admin` and users added under **Admin → Users**). Turn it off once SSO works. You can still recover with `avalok admin reset-password`. See [Local users and recovery]({{< relref "/docs/authentication/local-admin-and-recovery" >}}). |
| `AVALOK_AUTH_BOOTSTRAP_PASSWORD` | `auth.bootstrap_password` | *(empty)* | `AVALOK_AUTH_BOOTSTRAP_PASSWORD_FILE=/run/secrets/admin` | The `admin` password set on the **first start only**. If empty, Avalok generates a random one and prints it once in its log. Changing it later has no effect: use `avalok admin reset-password`. |
| `AVALOK_AUTH_ADMIN_GROUPS` | `auth.admin_groups` | *(empty)* | `platform-admins,sre-leads` | IdP groups whose members become Avalok **admins** at sign-in. Matching is exact, against the group values your IdP sends (names, or object IDs for Entra ID). Membership is re-checked at every sign-in. See [Groups and admins]({{< relref "/docs/authentication/groups-and-admins" >}}). |
| `AVALOK_AUTH_ADMIN_EMAILS` | `auth.admin_emails` | *(empty)* | `alice@example.com,bob@example.com` | Email addresses that become admins at SSO sign-in. Useful before group claims are set up, or for a couple of named owners. |
| `AVALOK_AUTH_AUDITOR_GROUPS` | `auth.auditor_groups` | *(empty)* | `security-audit` | IdP groups whose members get the **Auditor** account type at sign-in. See [Account types and levels]({{< relref "/docs/access-control/roles" >}}). |
| `AVALOK_AUTH_AUTO_CREATE_USERS` | `auth.auto_create_users` | `true` | `false` | Creates a user automatically the first time someone signs in with SSO ("just-in-time" provisioning). New users are **Members** and see nothing until an access grant covers them, directly or through a team. Turn off to only allow users an admin already created. |

SSO providers (`auth.oidc` and `auth.saml`) have many fields each, so they are configured in the **config file** or the **Helm values**, not as individual environment variables. You can still keep their secrets in environment variables with `${VAR}`. See [OIDC]({{< relref "/docs/authentication/oidc" >}}) and [SAML]({{< relref "/docs/authentication/saml" >}}).

## Hub

| Variable | YAML key | Default | Example | What it does and when to change it |
|---|---|---|---|---|
| `AVALOK_HUB_ID` | `hub.id` | the host name (pod name) | `hub-eu-1` | A unique name for this hub, shown in diagnostics. Leave it empty on Kubernetes. |
| `AVALOK_HUB_ADVERTISE_ADDR` | `hub.advertise_addr` | *(empty)* | `10.0.12.7:9090` | How other pods reach this hub's internal port. The Helm chart sets it from the pod IP. Only set it by hand for custom multi-host setups. |
| `AVALOK_HUB_BUFFER_LINES` | `hub.buffer_lines` | `5000` | `20000` | Recent lines kept in memory per active source, so new viewers get instant history, reconnecting browsers can resume, and a slow browser can fall this far behind without missing lines. Raising it uses more memory per watched source. |
| `AVALOK_HUB_BUFFER_BYTES` | `hub.buffer_bytes` | `5242880` (5 MB) | `10485760` | A size cap for the same buffer, whichever limit is hit first. Protects memory against sources with very long lines. |
| `AVALOK_HUB_IDLE_TIMEOUT` | `hub.idle_timeout` | `60s` | `5m` | How long a source's upstream keeps running after the last viewer leaves. A longer value makes re-opening a tab instant but keeps connections to clusters and VMs open longer. |
| `AVALOK_HUB_MAX_UPSTREAMS` | `hub.max_upstreams` | `2000` | `500` | The most sources one hub tails at once. Beyond it, new tails are refused with a "limit" error. A safety valve. Add hubs rather than raising it a lot. |

## Worker

| Variable | YAML key | Default | Example | What it does and when to change it |
|---|---|---|---|---|
| `AVALOK_WORKER_HEALTH_INTERVAL` | `worker.health_interval` | `1m` | `5m` | How often background health checks run for connections and sources. The catalog shows the last result, so it never runs checks on page load. Raise it to reduce load on very large fleets. |
| `AVALOK_WORKER_HEALTH_CONCURRENCY` | `worker.health_concurrency` | `32` | `8` | How many health checks run at the same time. Lower it if checks put pressure on your API servers or hosts. |
| `AVALOK_WORKER_DISCOVERY_INTERVAL` | `worker.discovery_interval` | `30s` | `2m` | How often Kubernetes discovery reconciles annotated workloads into the catalog. It is also the longest you wait for a newly annotated workload to appear. |
| `AVALOK_WORKER_MISSING_GRACE` | `worker.missing_grace` | `5m` | `30m` | How long a Kubernetes workload (or its namespace) can be missing before its source is removed, with its service if that is left empty. A workload that comes back sooner keeps its source. Raise it if you often delete and recreate workloads. |
| `AVALOK_WORKER_AUDIT_RETENTION` | `worker.audit_retention` | `2160h` (90 days) | `8760h` | Audit events older than this are deleted. `0` keeps them forever. Use [audit export]({{< relref "/docs/using/audit" >}}) to keep a longer history elsewhere. |

## Logging (Avalok's own logs)

| Variable | YAML key | Default | Example | What it does and when to change it |
|---|---|---|---|---|
| `AVALOK_LOG_LEVEL` | `log.level` | `info` | `debug` | How chatty Avalok's own logs are: `debug`, `info`, `warn` or `error`. Use `debug` temporarily when troubleshooting. |
| `AVALOK_LOG_FORMAT` | `log.format` | `json` | `text` | `json` for log collectors, `text` for reading in a terminal or `journalctl`. The Podman env file sets `text`. |

## Limits

These keep one user or one runaway script from hurting everyone else.

| Variable | YAML key | Default | Example | What it does and when to change it |
|---|---|---|---|---|
| `AVALOK_LIMITS_STREAMS_PER_USER` | `limits.streams_per_user` | `50` | `100` | Maximum live-tail subscriptions a user can have open at once, across all tabs. Raise it for heavy users of split panes. |
| `AVALOK_LIMITS_WEBSOCKETS_PER_USER` | `limits.websockets_per_user` | `10` | `20` | Maximum browser WebSocket connections per user. There is one per open tab. |
| `AVALOK_LIMITS_REQUESTS_PER_MINUTE` | `limits.requests_per_minute` | `600` | `1200` | REST API requests per user (or API token) per minute. Over the limit, Avalok answers `429` with a `Retry-After` header. Raise it for automation that polls a lot. |
| `AVALOK_LIMITS_MAX_DOWNLOAD_MB` | `limits.max_download_mb` | `2048` | `10240` | Largest file a user can download, in MB. Downloads always stream, so this protects bandwidth rather than memory. |
| `AVALOK_LIMITS_SEARCH_MAX_MB` | `limits.search_max_objects_mb` | `512` | `2048` | The most data, in MB, one file search reads before stopping and reporting "truncated". Raising it makes searches over big prefixes more complete but slower and, on cloud storage, more expensive. |

## Server commands

The `avalok` binary in the image has a few commands besides starting the server. They read the same configuration (environment variables and config file), so run them inside the Avalok container or pod: `docker compose exec avalok /avalok <command>`, `podman exec avalok /avalok <command>` or `kubectl -n avalok exec deploy/avalok -- /avalok <command>`.

| Command | What it does |
|---|---|
| `avalok run` | Starts the server. The role comes from `AVALOK_ROLE`. This is the image's default command. |
| `avalok migrate` | Creates or upgrades the database schema. The Helm chart runs it as an init container. |
| `avalok doctor` | Runs every startup check without starting the server and explains each problem. See [Database connection]({{< relref "/docs/troubleshooting/database-connection" >}}#read-avalok-doctor). |
| `avalok healthcheck [URL]` | Exits 0 when the local server answers. Used by the container health check. |
| `avalok admin reset-password [--password ...] [--reset-mfa]` | Resets the built-in `admin` password; `--reset-mfa` also turns off its two-factor. See [Local users and recovery]({{< relref "/docs/authentication/local-admin-and-recovery" >}}). |
| `avalok admin reset-mfa <username-or-email>` | Turns off two-factor for a local user who lost their authenticator, and clears their lockout. |
| `avalok admin generate-key` | Prints a new random encryption key for `AVALOK_SECRETS_KEK`. |
| `avalok admin rotate-kek` | Re-encrypts stored credentials with a new key. See [Security]({{< relref "/docs/operations/security" >}}#rotate-the-encryption-key). |
| `avalok version` | Prints the version. |

## Variables used only by the Compose file

These are read by `compose.yaml`, not by Avalok:

| Variable | Default | What it does |
|---|---|---|
| `AVALOK_PORT` | `8080` | Host port that Avalok is published on. |
| `AVALOK_BIND_ADDRESS` | `0.0.0.0` | Host address to bind. Use `127.0.0.1` behind a local reverse proxy. |
| `AVALOK_IMAGE` | `ghcr.io/avalokhq/avalok` | Image repository, for mirrors and private registries. |
| `AVALOK_VERSION` | `latest` | Image tag. |
| `POSTGRES_USER`, `POSTGRES_DB`, `POSTGRES_PASSWORD` | from the `AVALOK_DATABASE_*` values | Used by the PostgreSQL container on first start only. |

## Validation messages you may see

Avalok refuses to start, and lists everything that is wrong, when:

- `AVALOK_SECRETS_KEK` is missing. Generate it with `openssl rand -base64 32`.
- Neither `AVALOK_DATABASE_URL` nor `AVALOK_DATABASE_HOST` is set.
- `AVALOK_ROLE` is not `all`, `api`, `hub` or `worker`.
- `AVALOK_BROKER_MODE` is not `memory` or `nats`, or it is `nats` without `AVALOK_BROKER_NATS_URL`.
- The role is `api`, `hub` or `worker` but the broker is `memory`.
- `AVALOK_PUBLIC_URL` is not a full `http(s)://host` URL, or SSO providers are configured without it.
- Only one of `AVALOK_SERVER_TLS_CERT` / `AVALOK_SERVER_TLS_KEY` is set.
- An OIDC provider lacks `id`, `issuer` or `client_id`, or a SAML provider lacks `id` or metadata.
- A value has the wrong type, for example `AVALOK_HUB_IDLE_TIMEOUT=60` (needs a unit: `60s`) or `AVALOK_AUTH_LOCAL=yes` (needs `true` or `false`).
