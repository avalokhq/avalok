---
weight: 830
title: "Backup and Restore"
description: "Back up the PostgreSQL database and the encryption key, and restore them."
icon: "backup"
---

# Backup and restore

A complete Avalok backup has **two parts**. You need both.

| Part | What's in it | If you lose it |
|---|---|---|
| **The PostgreSQL database** | Catalog, connections, products, teams, access grants, users, settings, audit log, and credentials (encrypted) | You start from an empty Avalok. |
| **The encryption key (KEK)** | The key that decrypts the credentials stored in the database | The database still restores, but every stored credential (kubeconfigs, cloud keys, SSH keys, SSO client secrets) must be re-entered. |

{{% alert context="warning" %}}
Store the KEK **separately** from the database backups, for example in a password manager or a cloud secret store. A database dump together with its key in the same place gives away every stored credential.
{{% /alert %}}

Avalok never stores the logs themselves, so there is nothing else to back up.

## Back up the encryption key

Do this once after installing, and again after every [key rotation]({{< relref "/docs/operations/security" >}}#rotate-the-encryption-key).

**Kubernetes (Helm):**

```bash
kubectl -n avalok get secret avalok-secrets -o yaml > avalok-secrets.yaml
```

The Secret holds the KEK (key `kek`) and the first admin password (key `adminPassword`). It is created with `helm.sh/resource-policy: keep`, so `helm uninstall` doesn't delete it. If you use `secrets.existingSecret`, back up that Secret instead, or rely on wherever it comes from (for example External Secrets).

**Docker / Podman:** copy the `.env` file (Compose) or `avalok.env` (Quadlet) from the install directory. It holds `AVALOK_SECRETS_KEK` and the database password. The install script also keeps copies in `backups/` in the install directory.

## Back up the database

### Bundled PostgreSQL on Kubernetes

```bash
kubectl -n avalok exec avalok-postgresql-0 -- pg_dump -U avalok -Fc avalok > avalok-$(date +%F).dump
```

Run this from a CronJob or your backup tool. Volume snapshots (Velero, CSI snapshots) of the bundled database volume (PVC `data-avalok-postgresql-0`) also work, but a logical dump is easier to restore elsewhere.

### Docker Compose

```bash
cd /opt/avalok
docker compose exec -T postgres pg_dump -U avalok -Fc avalok > avalok-$(date +%F).dump
```

Use `podman compose` (or `podman-compose`) on Podman.

### Podman Quadlet

```bash
podman exec avalok-postgres pg_dump -U avalok -Fc avalok > avalok-$(date +%F).dump
```

### Managed or external PostgreSQL

Use the provider's backups: RDS automated backups and snapshots, Azure Flexible Server backups, Cloud SQL backups, or CloudNativePG's `Backup` / `ScheduledBackup`. Turn on point-in-time recovery if it's available. A `pg_dump` from any machine that can reach the database also works:

```bash
pg_dump "postgres://avalok@db.example.com:5432/avalok?sslmode=require" -Fc > avalok-$(date +%F).dump
```

### How often

| Install | Suggested schedule |
|---|---|
| Evaluation | Before upgrades. |
| Production | Daily, kept for 14–30 days, plus before every upgrade. |
| Audit-sensitive | Daily, plus a regular [audit export]({{< relref "/docs/using/audit" >}}#export) to your SIEM. |

## Restore

1. **Stop Avalok** so nothing writes during the restore:

   ```bash
   # Kubernetes
   kubectl -n avalok scale deploy -l app.kubernetes.io/name=avalok --replicas=0
   # Compose
   docker compose stop avalok
   ```

2. **Restore the database** into an empty database:

   ```bash
   # Kubernetes, bundled PostgreSQL
   kubectl -n avalok exec -i avalok-postgresql-0 -- pg_restore -U avalok -d avalok --clean --if-exists < avalok-2026-12-12.dump

   # Compose
   docker compose exec -T postgres pg_restore -U avalok -d avalok --clean --if-exists < avalok-2026-12-12.dump
   ```

3. **Make sure the KEK matches** the one in use when the backup was taken. On Kubernetes, re-apply the saved Secret (`kubectl apply -f avalok-secrets.yaml`) before starting Avalok. On Docker and Podman, put the same `AVALOK_SECRETS_KEK` in `.env`.

4. **Start Avalok again**:

   ```bash
   # Kubernetes: Helm sets the replica counts back
   helm upgrade avalok oci://ghcr.io/avalokhq/charts/avalok -n avalok -f values.yaml
   # Compose
   docker compose start avalok
   ```

   If the backup is from an older Avalok version, the newer version applies its migrations on start. Restoring a backup into an **older** Avalok version is not supported.

5. Sign in, open **Admin → Diagnostics**, and check that **Encryption key** is OK. Then click **Test** on one connection. If it fails with a decryption error, the KEK doesn't match the database.

## Move Avalok to a new install

Restore the database and the KEK on the new install, using the steps above. This works between install methods too, for example from Docker to Kubernetes. Afterwards, update `publicUrl` / `AVALOK_PUBLIC_URL` and the SSO redirect URLs if the address changed. Agents reconnect by themselves if they can reach the new address under the URL they were enrolled with. Otherwise, re-enroll them.

## Export the catalog (not a backup)

**Admin** can export connections (without secrets), services, sources and teams as YAML via `GET /api/v1/export`. This is useful for reviews and Git history. It is **not** a backup: users, the audit log and all credentials are left out.
