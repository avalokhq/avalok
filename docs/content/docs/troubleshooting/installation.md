---
weight: 910
title: "Installation"
description: "Fix problems with the install script, Docker, Podman, configuration errors, the encryption key and the public URL."
icon: "install_desktop"
---

# Installation problems

This page covers Docker and Podman installs, and problems that look the same on every platform. For pods that won't start on Kubernetes, see [Kubernetes]({{< relref "/docs/troubleshooting/kubernetes" >}}). Database errors have [their own page]({{< relref "/docs/troubleshooting/database-connection" >}}).

## When the install script fails

If Avalok doesn't become healthy, `install.sh` prints **"Avalok did not start correctly. Here is what we know:"**, followed by:

1. the container status;
2. the last 50 log lines of Avalok and PostgreSQL;
3. the output of `avalok doctor`;
4. **"Likely causes and fixes"**, matched to the errors above.

Your settings are kept in `.env` (or `avalok.env` for Quadlet). Fix the cause and **run the installer again**; that is safe.

| Message from the installer | Cause | Fix |
|---|---|---|
| `Port 8080 is already used by another program.` | Something else listens on the port. | `sh install.sh --port 8081`, or find it with `sudo ss -ltnp \| grep :8080`. |
| `The database rejected Avalok's password.` | An old database volume with an old password. | [Password authentication failed after reinstalling]({{< relref "/docs/troubleshooting/database-connection" >}}#password-authentication-failed-after-reinstalling) |
| `AVALOK_DATABASE_URL points at localhost.` | `localhost` inside a container is the container itself. | [localhost inside a container]({{< relref "/docs/troubleshooting/database-connection" >}}#localhost-inside-a-container) |
| `A database volume from an earlier Avalok install still exists.` | You are reinstalling over old data. | Restore the old `.env` to keep the data, or let the installer reset it (it takes a SQL backup first). |
| `Encryption key problem (AVALOK_SECRETS_KEK).` | The key doesn't match the data. | [Encryption key errors](#encryption-key-errors) |
| `The image ... could not be pulled.` | Wrong version, or no access to `ghcr.io`. | Check the version exists; use `--version X.Y.Z`. Behind a proxy, configure Docker's proxy. |
| `SELinux is enforcing and blocked file access.` | A host directory mount without a label. | Add `:Z` to host directory mounts (for example `./data:/data:Z`). Named volumes are fine. |
| `Rootless Podman cannot bind port 80` | Rootless containers can't use ports below 1024. | Use `--port 8080` behind a reverse proxy, or `sudo sysctl -w net.ipv4.ip_unprivileged_port_start=80`. |
| `The disk is full.` | No space for images or the database. | `docker system prune` (or `podman system prune`), then run the installer again. |

## Avalok keeps restarting

Look at the first error in the log:

```bash
docker compose logs --tail 100 avalok        # Compose
journalctl --user -u avalok.service -n 100   # Podman Quadlet
```

Then run the checks without starting the server:

```bash
docker compose run --rm --no-deps avalok doctor
```

## Configuration errors

Avalok checks its whole configuration at startup and lists **every** problem at once:

```text
configuration problems:
  - AVALOK_SECRETS_KEK: must decode to 32 bytes, got 16 (generate with: openssl rand -base64 32)
  - AVALOK_HUB_IDLE_TIMEOUT="60": expected a duration like 30s, 5m or 2h
```

| Message | Fix |
|---|---|
| `expected a duration like 30s, 5m or 2h` | Add a unit: `60s`, not `60`. |
| `expected true or false` | Use `true` or `false`, not `yes` or `1`. |
| `expected a whole number` | Remove units or quotes from numbers. |
| `must be base64` / `must decode to 32 bytes` | Generate the key with `openssl rand -base64 32`. |
| `AVALOK_X_FILE: ...` | The file given in a `_FILE` variable can't be read. Check the path inside the container and the mount. |
| `parse config file ...` | YAML syntax error in the config file. See [Config file]({{< relref "/docs/configuration/config-file" >}}). |

All settings are in the [configuration reference]({{< relref "/docs/configuration/reference" >}}).

## Encryption key errors

| Message | Meaning | Fix |
|---|---|---|
| `AVALOK_SECRETS_KEK` is missing | No key set. | Set it in `.env`. The installer and the Helm chart generate one. |
| `secret could not be decrypted (wrong encryption key?)` | The database was created with a different KEK. | Put the original key back (look in `backups/` for the old `.env`, or the saved Kubernetes Secret). |
| `secret was encrypted with an encryption key that is not configured` | A key rotation is half done, or the old key was removed too early. | Add the old key to `AVALOK_SECRETS_PREVIOUS_KEKS`, restart, run `avalok admin rotate-kek`. See [Rotate the encryption key]({{< relref "/docs/operations/security" >}}#rotate-the-encryption-key). |
| `SAML SP key unreadable (was the KEK changed?)` | Same cause, seen at SAML sign-in. | Same fix. |

If the original key is truly lost, Avalok still runs, but every stored credential must be entered again. Edit each connection and SSO provider and paste its secret. Then [back up the new key]({{< relref "/docs/operations/backup-and-restore" >}}).

## Lost admin password

Reset it from the command line:

```bash
docker compose exec avalok /avalok admin reset-password
```

Details for every platform are in [Local admin and recovery]({{< relref "/docs/authentication/local-admin-and-recovery" >}}). Changing `AVALOK_AUTH_BOOTSTRAP_PASSWORD` after the first start does nothing.

## Public URL

`AVALOK_PUBLIC_URL` (Helm: `publicUrl`, or derived from `ingress.host`) must be **exactly** the address people type in the browser, with the scheme and port and without a trailing slash.

| Symptom | Cause |
|---|---|
| Sign-in fails with "AVALOK_PUBLIC_URL is not set" | Not set; SSO has nowhere to send you back. |
| Saving anything fails with `403 forbidden` though you are admin | You opened Avalok at a different address (for example the IP instead of the DNS name). Cross-site protection compares the browser's `Origin` with the public URL. |
| Agent install commands show `http://localhost:8080` | The public URL is still the default. |
| SSO redirect mismatch | See [SSO]({{< relref "/docs/troubleshooting/sso" >}}#redirect-uri-mismatch). |

Change it in `.env`, then `docker compose up -d`. **Admin → Diagnostics** shows the current value.

## Behind a reverse proxy

Publish Avalok only on localhost (`AVALOK_BIND_ADDRESS=127.0.0.1`), let the proxy terminate TLS, and set `AVALOK_PUBLIC_URL=https://...`. WebSockets need extra proxy settings: see [WebSockets and proxies]({{< relref "/docs/troubleshooting/websockets-and-proxies" >}}).

## Podman specifics

| Problem | Fix |
|---|---|
| Containers stop when you log out | `sudo loginctl enable-linger $USER` |
| Containers don't start after a reboot (compose) | `systemctl --user enable podman-restart.service` |
| `short-name resolution enforced` | Use full image names (`docker.io/library/postgres`, `ghcr.io/avalokhq/avalok`), as the provided files do. |
| `host-gateway` not understood | Podman before 5.3. Remove the `extra_hosts` block from `compose.external-db.yaml`; Podman provides `host.containers.internal` itself. |
| Quotes appear in values | In `avalok.env`, don't quote values; Podman passes the quotes through literally. |
