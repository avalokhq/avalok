---
weight: 260
title: "External Database"
description: "Use your own PostgreSQL: RDS, Azure Flexible Server, Cloud SQL, CloudNativePG or a server on the same host."
icon: "database"
---

# Use an External PostgreSQL

Avalok keeps its catalog, users, teams, audit log and encrypted credentials in PostgreSQL. Every install method can use a bundled PostgreSQL or yours. Use your own when you want managed backups, high availability, or a database team to look after it.

{{% alert context="info" %}}
**What you'll need**

- PostgreSQL **14 or newer** (17 recommended).
- An empty database and a user that **owns** it.
- The `pg_trgm` extension available. Avalok's first migration runs `CREATE EXTENSION IF NOT EXISTS pg_trgm`.
- Network access from Avalok to the database on port 5432.

Avalok stores no log lines, so the database stays small: typically well under 1 GB, mostly audit events.
{{% /alert %}}

## Step 1: Create the database and user

Connect as an administrator (`psql -h <host> -U postgres`) and run:

```sql
CREATE USER avalok WITH PASSWORD 'change-me';
CREATE DATABASE avalok OWNER avalok;
\c avalok
CREATE EXTENSION IF NOT EXISTS pg_trgm;   -- if the avalok user may not create extensions
```

Managed services:

| Service | Notes |
|---|---|
| **Amazon RDS / Aurora PostgreSQL** | `pg_trgm` is supported; the master user can create it. Use `sslmode=require` (or `verify-full` with the RDS CA bundle). Full walkthrough: [EKS]({{< relref "/docs/install/eks" >}}#step-4-optional-create-an-rds-for-postgresql-database). |
| **Azure Database for PostgreSQL – Flexible Server** | Allow-list the extension first: `az postgres flexible-server parameter set ... --name azure.extensions --value pg_trgm`. TLS is required. Walkthrough: [AKS]({{< relref "/docs/install/aks" >}}#step-5-optional-create-azure-database-for-postgresql--flexible-server). |
| **Google Cloud SQL** | `pg_trgm` is supported. Connect through the private IP, or run the Cloud SQL Auth Proxy as a sidecar and use `127.0.0.1`. |
| **CloudNativePG** | Create a `Cluster` with `bootstrap.initdb.database: avalok`, `owner: avalok` and `postInitApplicationSQL: ["CREATE EXTENSION IF NOT EXISTS pg_trgm"]`. Point Avalok at the `<cluster>-rw` Service. |

## Step 2: Build the connection settings

You can give Avalok **either** one URL **or** separate fields. If `AVALOK_DATABASE_URL` is set, the separate fields are ignored.

**As a URL:**

```text
postgres://avalok:PASSWORD@db.example.com:5432/avalok?sslmode=require
```

Special characters in the password (`@ : / ? # %`) must be URL-encoded, for example `p@ss` becomes `p%40ss`. To avoid that, use the separate fields.

**As separate fields:**

| Variable | Example |
|---|---|
| `AVALOK_DATABASE_HOST` | `db.example.com` |
| `AVALOK_DATABASE_PORT` | `5432` |
| `AVALOK_DATABASE_NAME` | `avalok` |
| `AVALOK_DATABASE_USER` | `avalok` |
| `AVALOK_DATABASE_PASSWORD` (or `AVALOK_DATABASE_PASSWORD_FILE`) | `change-me` |
| `AVALOK_DATABASE_SSLMODE` | `require` |
| `AVALOK_DATABASE_SSLROOTCERT` | `/etc/avalok/rds-ca.pem` (for `verify-ca` / `verify-full`) |

### Which sslmode?

| `sslmode` | Encrypts traffic | Checks the server's certificate | Use it for |
|---|---|---|---|
| `disable` | No | No | The bundled database on a private container network only. |
| `require` | Yes | No | Managed databases where you trust the network path. The usual choice. |
| `verify-ca` | Yes | Yes, against `sslrootcert` | When you want to prove it's your CA. |
| `verify-full` | Yes | Yes, and the host name must match | Strictest. Recommended for databases reached over shared networks. |

Managed databases almost always **require** TLS. With `sslmode=disable` they answer `no pg_hba.conf entry for host ... no encryption`.

## Step 3: Point Avalok at it

**Helm:**

```yaml
postgresql:
  bundled:
    enabled: false
  external:
    host: db.example.com
    port: 5432
    database: avalok
    username: avalok
    existingSecret: avalok-db        # Secret with key "password"
    sslmode: require
```

```bash
kubectl -n avalok create secret generic avalok-db --from-literal=password='change-me'
helm upgrade --install avalok oci://ghcr.io/avalokhq/charts/avalok -n avalok -f values.yaml
```

**Docker / Podman with the install script:**

```bash
curl -fsSL https://raw.githubusercontent.com/avalokhq/avalok/main/install.sh \
  | sh -s -- --external-db 'postgres://avalok:change-me@db.example.com:5432/avalok?sslmode=require'
```

**Docker / Podman by hand:** use `compose.external-db.yaml` and set `AVALOK_DATABASE_URL` in `.env`. See [Docker]({{< relref "/docs/install/docker" >}}#use-your-own-postgresql).

## Database on the same host as Docker

This is the setup that trips most people up. Avalok runs in a container; PostgreSQL runs on the host (installed with `apt` or `dnf`, or another container publishing port 5432).

1. **Don't use `localhost` or `127.0.0.1`.** Inside the Avalok container they mean the container itself, so you get `connection refused`.
2. **Use the host's special name:**
   - Docker: `host.docker.internal`. `compose.external-db.yaml` already maps it with `extra_hosts: host.docker.internal:host-gateway`.
   - Podman: `host.containers.internal`, added automatically.

   ```text
   AVALOK_DATABASE_URL=postgres://avalok:change-me@host.docker.internal:5432/avalok?sslmode=disable
   ```

3. **Make PostgreSQL listen on more than loopback.** In `postgresql.conf`:

   ```text
   listen_addresses = '*'
   ```

4. **Allow the container network in `pg_hba.conf`:**

   ```text
   # TYPE  DATABASE  USER    ADDRESS         METHOD
   host    avalok    avalok  172.16.0.0/12   scram-sha-256
   ```

   Docker's default bridge networks are in `172.16.0.0/12`. Podman's are usually `10.88.0.0/16` (rootful) or come through `10.0.2.2` / the host's address with rootless networking.
5. **Restart PostgreSQL** (`sudo systemctl restart postgresql`).
6. **Open the firewall** for port 5432 from the container subnet if `ufw` or `firewalld` is active:

   ```bash
   sudo ufw allow from 172.16.0.0/12 to any port 5432 proto tcp
   # or
   sudo firewall-cmd --permanent --zone=trusted --add-source=172.16.0.0/12 && sudo firewall-cmd --reload
   ```

Full explanation and more cases: [Troubleshooting: database connection]({{< relref "/docs/troubleshooting/database-connection" >}}).

## Step 4: Verify

```bash
# Kubernetes
kubectl -n avalok exec deploy/avalok -- /avalok doctor
# Docker
docker compose exec avalok /avalok doctor
```

Look for `Database ... ok` and `Migrations ... ok`. Or sign in and open **Admin → Diagnostics**.

## Connection pool and timeouts

| Setting | Default | When to change it |
|---|---|---|
| `AVALOK_DATABASE_MAX_CONNS` | `20` | Per Avalok process. Multiply by the number of pods and keep the total under the server's `max_connections`, leaving headroom. With 3 api + 3 hub + 2 worker pods that is 160. |
| `AVALOK_DATABASE_CONNECT_TIMEOUT` | `2m` | How long startup keeps retrying the database before giving up with a diagnostic message. Raise it if your database starts slowly. |
| `AVALOK_DATABASE_AUTO_MIGRATE` | `true` | Docker/Podman run migrations at startup. Helm sets this to `false` and runs `avalok migrate` in an init container instead. |

If you use PgBouncer, use **session** pooling. Avalok uses prepared statements, which transaction pooling breaks.

## Moving from the bundled database to an external one

1. Back up: `docker compose exec -T postgres pg_dump -U avalok -Fc avalok > avalok.dump`.
2. Restore into the new server: `pg_restore -h db.example.com -U avalok -d avalok --no-owner avalok.dump`.
3. Switch Avalok to the new database as above. **Keep the same `AVALOK_SECRETS_KEK`**, or stored credentials can't be decrypted.
