---
weight: 920
title: "Database Connection"
description: "Fix 'cannot connect to PostgreSQL': localhost in containers, service names, host databases, pg_hba, old passwords on reused volumes, and TLS."
icon: "storage"
---

# Database connection

Avalok stores everything in PostgreSQL. If it can't connect, it won't start. Most database problems come from a handful of networking and password mistakes, and they are all covered below.

When Avalok can't reach the database, it retries for `AVALOK_DATABASE_CONNECT_TIMEOUT` (2 minutes by default) and then stops with a message like this:

```text
cannot connect to PostgreSQL at localhost:5432: dial tcp [::1]:5432: connect: connection refused
hint: Connection refused on localhost. Inside a container, localhost is the container itself, not your machine. ...
```

**Always read the `hint:` line first.** It is written for exactly the error you got.

## Find your error

| You see | Section |
|---|---|
| `connection refused` with `localhost`, `127.0.0.1` or `::1` | [localhost inside a container](#localhost-inside-a-container) |
| `connection refused` with another host | [Nothing is listening](#nothing-is-listening-on-that-port) |
| `no such host`, `server misbehaving`, `could not translate host name` | [The host name doesn't resolve](#the-host-name-doesnt-resolve) |
| `password authentication failed for user "avalok"` (`SQLSTATE 28P01`) | [Password authentication failed after reinstalling](#password-authentication-failed-after-reinstalling) |
| `no pg_hba.conf entry for host` | [pg_hba.conf](#no-pg_hbaconf-entry) |
| `SSL is not enabled on the server`, `x509`, `certificate`, `server does not support SSL` | [TLS and sslmode](#tls-and-sslmode) |
| `i/o timeout`, `context deadline exceeded` | [Timeouts](#timeouts) |
| `database "avalok" does not exist` (`3D000`) | [Database or permissions missing](#database-or-permissions-missing) |
| `permission denied` (`42501`), `extension "pg_trgm" is not allow-listed` | [Database or permissions missing](#database-or-permissions-missing) |

## Read `avalok doctor`

`avalok doctor` runs every startup check without starting the server: configuration, encryption key, public URL and sign-in, then the database step by step (DNS, network, login, schema), then the broker. It prints a hint under every problem. Run it inside the Avalok container:

| Install | Command |
|---|---|
| Docker / Podman Compose | `docker compose exec avalok /avalok doctor` |
| Compose, when Avalok keeps restarting | `docker compose run --rm --no-deps avalok doctor` |
| Podman Quadlet | `podman exec avalok /avalok doctor` |
| Kubernetes | `kubectl -n avalok exec deploy/avalok -- /avalok doctor` (`deploy/avalok-api` in distributed mode) |
| Kubernetes, pod not starting | `kubectl -n avalok logs deploy/avalok -c migrate` (the init container shows the same error and hint) |

`✓` means the check passed, `!` is a warning, and `✗` is a problem, with the fix on the `→` lines below it. For example:

```text
Database
  ✓ url                postgres://avalok:xxxxx@postgres:5432/avalok?sslmode=disable
  ✓ dns                postgres → 172.18.0.2
  ✓ network            postgres:5432 is reachable
  ✗ login              password authentication failed for user "avalok" (SQLSTATE 28P01)
                       → The database rejected the username/password. If you reused an old Postgres volume, ...

1 problem(s) found. Fix the items marked ✗ and run `avalok doctor` again.
```

Fix the first failing check; later checks often depend on it. The Docker and Podman installer runs `avalok doctor` for you when the start fails, and prints "Likely causes and fixes".

## localhost inside a container

**Symptom:** `connection refused` on `localhost:5432` or `127.0.0.1:5432`, although PostgreSQL is clearly running.

**Why:** inside a container, `localhost` means **the container itself**. It doesn't mean your server, and it doesn't mean the database container. Nothing listens on port 5432 inside the Avalok container, so the connection is refused.

**Fix:** use the right host name for where your database runs.

| Where PostgreSQL runs | Host to use | Notes |
|---|---|---|
| The bundled `postgres` service in `compose.yaml` | `postgres` | Already set in `compose.yaml` (`AVALOK_DATABASE_HOST: postgres`). Don't override it in `.env`. |
| Directly on the Docker host (apt/dnf install, or another container publishing 5432) | `host.docker.internal` | Works because `compose.external-db.yaml` adds `extra_hosts: host.docker.internal:host-gateway`. Keep that block. |
| Directly on the Podman host | `host.containers.internal` | Podman adds this name itself. On Podman before 5.3, remove the `host-gateway` block from `compose.external-db.yaml`; older versions don't understand it. |
| In the same **Podman pod** (the Quadlet install) | `127.0.0.1` | Containers in one pod share one network, so here localhost **is** correct. It works only for a database inside the same pod. |
| Kubernetes, bundled | `avalok-postgresql` | Set by the chart. |
| Another machine or a managed service | Its DNS name | For example `mydb.abc123.eu-west-1.rds.amazonaws.com`. |

Example `.env` for a database on the Docker host:

```bash
AVALOK_DATABASE_URL=postgres://avalok:PASSWORD@host.docker.internal:5432/avalok?sslmode=disable
```

{{% alert context="info" %}}
The installer catches this for you. If `--external-db` contains `localhost`, it warns and offers to replace it with `host.docker.internal` or `host.containers.internal`.
{{% /alert %}}

### A database on the host must also listen beyond 127.0.0.1

A PostgreSQL installed with apt or dnf listens on `127.0.0.1` only, and containers connect from a bridge network such as `172.17.0.0/16`. Two changes are needed, then restart PostgreSQL:

```ini
# postgresql.conf
listen_addresses = '*'            # or the docker0 / podman bridge IP
```

```text
# pg_hba.conf: allow container networks
host  avalok  avalok  172.16.0.0/12  scram-sha-256
```

```bash
sudo systemctl restart postgresql
```

A host firewall (ufw, firewalld) may also need to allow 5432 from the container subnet. Never open 5432 to the internet.

## The host name doesn't resolve

**Symptom:** `no such host`, `server misbehaving`, `lookup postgres on 127.0.0.11:53`.

| Situation | Fix |
|---|---|
| Host `postgres` with Compose | Both containers must be in the **same Compose project**. Use the provided `compose.yaml` as-is; don't start Avalok with `docker run` next to a Compose database. |
| You used `compose.external-db.yaml` but your database is the bundled one | Use `compose.yaml` instead. The external-db file has no `postgres` service. |
| `host.docker.internal` on Linux | Needs the `extra_hosts: host-gateway` entry (Docker 20.10+). |
| Kubernetes | Use the Service name (`avalok-postgresql`), or `<service>.<namespace>.svc` from another namespace. |
| A managed database's private DNS name | The host or cluster must use the VPC/VNet DNS. Test from inside: `kubectl run -it --rm dbg --image=busybox -- nslookup <host>`. |

## Password authentication failed after reinstalling

**Symptom:** after reinstalling or re-running the installer, Avalok logs:

```text
password authentication failed for user "avalok" (SQLSTATE 28P01)
hint: The database rejected the username/password. If you reused an old Postgres volume, it still has the old password:
either set AVALOK_DATABASE_PASSWORD to that password, or reset the database (install.sh --reset-db deletes the data).
```

**Why:** the PostgreSQL image applies `POSTGRES_PASSWORD` **only the first time** its data volume is created. If a volume from an earlier install still exists, PostgreSQL keeps the **old** password stored in its data. A new `.env` with a new password doesn't change it. This is the most common problem after "uninstall and install again".

Pick one of three fixes.

**1. Keep the data: put the old password back.** Find the old `.env` (the installer keeps copies in `backups/` in the install directory) and copy its `AVALOK_DATABASE_PASSWORD` into the current `.env`. Also restore the old `AVALOK_SECRETS_KEK`, or the stored credentials can't be decrypted. Then:

```bash
docker compose up -d
```

**2. Keep the data: change the password inside the database** to the value now in `.env`:

```bash
cd /opt/avalok
docker compose exec postgres psql -U avalok -c "ALTER USER avalok PASSWORD '<value of AVALOK_DATABASE_PASSWORD>'"
docker compose restart avalok
```

On Podman Quadlet:

```bash
podman exec avalok-postgres psql -U avalok -c "ALTER USER avalok PASSWORD '<value of AVALOK_DATABASE_PASSWORD>'"
systemctl --user restart avalok.service
```

This works because local connections inside the database container don't need the password. You still need the old KEK to read stored credentials.

**3. Start over: delete the database.** This **deletes all Avalok data**. The installer asks first and takes a SQL backup:

```bash
sh install.sh --reset-db
```

By hand with Compose: `docker compose down -v` removes the volume (and all data), then `docker compose up -d`.

{{% alert context="info" %}}
The installer detects a leftover database volume before it starts. It offers to reset it, or stops so you can restore the old `.env` first.
{{% /alert %}}

**On Kubernetes**, the same thing happens when you uninstall and reinstall with the bundled PostgreSQL: the PVC `data-avalok-postgresql-0` and the Secret `avalok-postgresql` are kept on purpose. Reinstalling in the same namespace reuses both, so the password still matches. If you deleted the Secret but not the PVC, either restore the Secret, or delete the PVC too (this deletes the data):

```bash
kubectl -n avalok delete pvc data-avalok-postgresql-0
```

With an external database, check that the Secret in `postgresql.external.existingSecret` (key `passwordKey`, default `password`) holds the current password.

## Nothing is listening on that port

**Symptom:** `connection refused` to a host other than localhost.

The host is reachable, but nothing accepts connections on that port. Check:

1. PostgreSQL is running: `systemctl status postgresql`, or `docker compose ps`.
2. It listens on all interfaces: `listen_addresses = '*'` in `postgresql.conf`.
3. The port is right (`5432` unless you changed it). Managed poolers often use another port, such as `6432`.

## no pg_hba.conf entry

**Symptom:** `no pg_hba.conf entry for host "10.1.2.3", user "avalok", database "avalok", no encryption`.

PostgreSQL reached the login step but has no rule allowing this client. Add a line to `pg_hba.conf` for the network Avalok connects from, then reload:

```text
# TYPE  DATABASE  USER    ADDRESS         METHOD
host    avalok    avalok  10.0.0.0/8      scram-sha-256
hostssl avalok    avalok  0.0.0.0/0       scram-sha-256   # if the server only accepts TLS
```

```bash
sudo systemctl reload postgresql      # or: SELECT pg_reload_conf();
```

If the message ends with `no encryption` and the server has only `hostssl` rules, set `sslmode=require` on the Avalok side instead.

## TLS and sslmode

| sslmode | Encrypts | Checks the certificate | Use for |
|---|---|---|---|
| `disable` | No | No | The bundled database on the internal network (Compose, Quadlet, Helm bundled). |
| `require` | Yes | No | Managed databases (RDS, Azure Flexible Server, Cloud SQL). The Helm default for external databases. |
| `verify-ca` | Yes | CA only | Private networks with your own CA. |
| `verify-full` | Yes | CA and host name | Best for production. Needs the provider's CA bundle. |

| Error | Fix |
|---|---|
| `SSL is not enabled on the server` | The server has no TLS. Use `sslmode=disable` (only on a private network). |
| `server does not support SSL, but SSL was required` | Same as above. |
| `no pg_hba.conf entry ... no encryption` | The server requires TLS. Use `sslmode=require`. |
| `x509: certificate signed by unknown authority` | You use `verify-ca` / `verify-full` without the CA. Mount the provider's CA bundle and set `AVALOK_DATABASE_SSLROOTCERT` (Helm: `postgresql.external.sslRootCert.secretName`). |
| `x509: certificate is valid for X, not Y` | `verify-full` checks the host name. Connect with the name on the certificate (the endpoint DNS name, not an IP or a CNAME). |

Set it with Helm:

```yaml
postgresql:
  external:
    sslmode: verify-full
    sslRootCert:
      secretName: avalok-db-ca     # kubectl create secret generic avalok-db-ca --from-file=ca.crt=global-bundle.pem
      key: ca.crt
```

Or in `.env`: `AVALOK_DATABASE_SSLMODE=require`, or `?sslmode=require` at the end of `AVALOK_DATABASE_URL`.

CA bundles: [Amazon RDS](https://docs.aws.amazon.com/AmazonRDS/latest/UserGuide/UsingWithRDS.SSL.html), [Azure Flexible Server](https://learn.microsoft.com/azure/postgresql/flexible-server/how-to-connect-tls-ssl), [Cloud SQL](https://cloud.google.com/sql/docs/postgres/configure-ssl-instance).

## Timeouts

**Symptom:** `i/o timeout` or `context deadline exceeded`.

Packets are being dropped on the way, usually by a firewall. Check:

| Where | What to check |
|---|---|
| AWS | The RDS security group allows 5432 from the EKS node or pod security group. |
| Azure | Flexible Server with VNet integration: same or peered VNet, and private DNS zone linked. With public access: a firewall rule for the cluster's outbound IP. |
| GCP | Cloud SQL private IP in the same VPC, or the Cloud SQL Auth Proxy as a sidecar. |
| Kubernetes | A NetworkPolicy blocking egress to 5432. |
| A host | `ufw` / `firewalld` on the database server. |

Test from where Avalok runs:

```bash
kubectl -n avalok run -it --rm pgtest --image=postgres:17-alpine --restart=Never -- \
  psql "postgres://avalok@db.example.com:5432/avalok?sslmode=require" -c 'select 1'
```

## Database or permissions missing

| Error | Fix |
|---|---|
| `database "avalok" does not exist` (`3D000`) | Create it: `CREATE DATABASE avalok OWNER avalok;` or fix `AVALOK_DATABASE_NAME`. |
| `permission denied` (`42501`) | The user must own the database: `ALTER DATABASE avalok OWNER TO avalok;` On PostgreSQL 15+ it also needs rights on the `public` schema, which the owner has by default. |
| `extension "pg_trgm" is not allow-listed` (Azure) | `az postgres flexible-server parameter set --name azure.extensions --value pg_trgm ...`, then restart Avalok so migrations run again. |
| `extension "pg_trgm" does not exist` / `permission denied to create extension` | Install the `postgresql-contrib` package on self-hosted servers, or create it once as a superuser: `CREATE EXTENSION pg_trgm;` |
| A version error | Avalok needs PostgreSQL **14 or newer**. |

Full setup for an external database: [External database]({{< relref "/docs/install/external-database" >}}).

## Special characters in the password

In `AVALOK_DATABASE_URL`, URL-encode special characters in the password: `@` becomes `%40`, `:` becomes `%3A`, `/` becomes `%2F`, `#` becomes `%23`, a space becomes `%20`. In `.env`, avoid `$`, because Compose treats it as a variable (or write it as `%24` in a URL). The separate `AVALOK_DATABASE_PASSWORD` variable doesn't need encoding. Generated passwords (`openssl rand -hex 24`) avoid the problem entirely.

## Still stuck?

Collect `avalok doctor` output and the last 100 lines of the Avalok and PostgreSQL logs, and open an issue. See [Support bundle]({{< relref "/docs/troubleshooting/support-bundle" >}}).
