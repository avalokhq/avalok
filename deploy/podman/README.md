# Avalok on Podman with Quadlet (systemd)

These units run Avalok and PostgreSQL as a rootless Podman pod managed by systemd: they start at boot, restart on failure and log to the journal.

The fastest path is the installer, which does every step below for you:

```bash
curl -fsSL https://raw.githubusercontent.com/avalokhq/avalok/main/install.sh | sh -s -- --runtime quadlet
```

Follow the steps below to do it by hand.

## What you get

| File | Becomes | Purpose |
|---|---|---|
| `avalok.pod` | `avalok-pod.service` | The pod. It publishes port 8080, and its containers share `localhost`. |
| `avalok-postgres.container` | `avalok-postgres.service` | PostgreSQL 17. It is not published outside the pod. |
| `avalok.container` | `avalok.service` | The Avalok server (`role=all`, in-process broker). |
| `avalok-pgdata.volume` | `avalok-pgdata-volume.service` | The named volume `avalok-pgdata` that holds all data. |
| `avalok.env` | (template) | Secrets and settings read by both containers. |

Inside a pod, containers share one network namespace, so Avalok reaches the database at `127.0.0.1:5432`. This differs from Compose, where it uses the service name `postgres`.

## Requirements

- Podman **5.0 or newer**, which Quadlet `.pod` files need. Check with `podman --version`.
  - Ubuntu 24.10+, Debian 13, Fedora 40+, RHEL/Alma/Rocky 9.5+ and openSUSE Tumbleweed ship it.
- systemd with a user session. Log in over SSH or a console, not through `su`.

## Steps (rootless, as a normal user)

1. **Download the units** into Quadlet's user directory:

   ```bash
   mkdir -p ~/.config/containers/systemd
   cd ~/.config/containers/systemd
   for f in avalok.pod avalok.container avalok-postgres.container avalok-pgdata.volume avalok.env; do
     curl -fsSLO "https://raw.githubusercontent.com/avalokhq/avalok/main/deploy/podman/$f"
   done
   chmod 600 avalok.env
   ```

2. **Fill in the secrets** in `avalok.env`:

   ```bash
   KEK=$(openssl rand -base64 32)
   DBPW=$(openssl rand -hex 24)
   ADMINPW=$(openssl rand -hex 12)
   sed -i \
     -e "s|^AVALOK_SECRETS_KEK=.*|AVALOK_SECRETS_KEK=$KEK|" \
     -e "s|^AVALOK_DATABASE_PASSWORD=.*|AVALOK_DATABASE_PASSWORD=$DBPW|" \
     -e "s|^POSTGRES_PASSWORD=.*|POSTGRES_PASSWORD=$DBPW|" \
     -e "s|^AVALOK_AUTH_BOOTSTRAP_PASSWORD=.*|AVALOK_AUTH_BOOTSTRAP_PASSWORD=$ADMINPW|" \
     -e "s|^AVALOK_PUBLIC_URL=.*|AVALOK_PUBLIC_URL=http://$(hostname -I | awk '{print $1}'):8080|" \
     avalok.env
   echo "admin password: $ADMINPW"
   ```

   **Back up `avalok.env`.** If you lose `AVALOK_SECRETS_KEK`, the credentials stored in Avalok can't be decrypted.

3. **Optional: pin a version.** Edit `Image=` in `avalok.container`, for example `ghcr.io/avalokhq/avalok:2.0.0`. To change the port, edit `PublishPort=` in `avalok.pod`.

4. **Keep the services running after you log out**, and start them at boot:

   ```bash
   sudo loginctl enable-linger "$USER"
   ```

5. **Generate and start the services:**

   ```bash
   systemctl --user daemon-reload
   systemctl --user start avalok.service      # also starts the pod, volume and postgres
   ```

   The first start pulls the images, which can take a minute.

6. **Check it:**

   ```bash
   systemctl --user status avalok.service avalok-postgres.service
   curl -fsS http://127.0.0.1:8080/healthz && echo
   ```

   Open `http://<server-ip>:8080` and log in as **admin** with the password from step 2.

To install system-wide as root, use `/etc/containers/systemd/` and drop `--user` from every `systemctl` and `journalctl` command. You can skip `enable-linger`.

## Everyday operations

| Task | Command |
|---|---|
| Logs | `journalctl --user -u avalok.service -f` |
| Restart | `systemctl --user restart avalok.service` |
| Stop everything | `systemctl --user stop avalok-pod.service` |
| Diagnose | `podman exec avalok /avalok doctor` |
| Reset the admin password | `podman exec -it avalok /avalok admin reset-password` |
| Back up the database | `podman exec avalok-postgres pg_dump -U avalok avalok > avalok-$(date +%F).sql` |
| Upgrade (pinned tag) | Edit `Image=`, then `systemctl --user daemon-reload && systemctl --user restart avalok.service` |
| Upgrade (`latest` tag) | `podman auto-update`, or enable `podman-auto-update.timer` |

## Troubleshooting

- **`Failed to start avalok.service: Unit avalok.service not found`.** Quadlet didn't generate the units. Check the files with:
  ```bash
  /usr/libexec/podman/quadlet -dryrun -user
  ```
  On Podman 4.x, `.pod` files aren't supported. Upgrade Podman, or use the Compose install.
- **`password authentication failed for user "avalok"`.** The database volume was created earlier with a different password. Put the old password back in `avalok.env`. If the data is disposable, reset it instead (this deletes all data):
  ```bash
  systemctl --user stop avalok.service avalok-postgres.service
  podman volume rm avalok-pgdata
  systemctl --user start avalok.service
  ```
- **The port is already in use.** Change `PublishPort=` in `avalok.pod`, then run `systemctl --user daemon-reload` and restart the services.
- **You need a port below 1024 (for example 80).** Rootless Podman can't bind it by default. Either put a reverse proxy in front, or run:
  ```bash
  sudo sysctl -w net.ipv4.ip_unprivileged_port_start=80
  ```
  Persist that setting in `/etc/sysctl.d/`.
- **`Permission denied` with a host directory mount, on SELinux systems (Fedora/RHEL).** Add `:Z` to the `Volume=` line. The named volume used by default doesn't need it.
- **The services stop when you log out.** Run `sudo loginctl enable-linger "$USER"`.
- **You want to use a database outside the pod.** Remove `Requires=` and `After=` from `avalok.container`, and delete `avalok-postgres.container`. Then set the `AVALOK_DATABASE_HOST=` line in `avalok.container` to the database host:
  - for a database on this machine, use `host.containers.internal`, not `127.0.0.1`, which is the pod itself;
  - or set `AVALOK_DATABASE_URL` in `avalok.env`.
