---
weight: 660
title: "VM Agent"
description: "Install avalok-agent on Linux and Windows VMs to tail files, journald, Docker, containerd, IIS and the Windows Event Log. Mass rollout with SSM and Azure Run Command."
icon: "dns"
---

# VM agent

`avalok-agent` is a small program you install on Linux and Windows machines. It gives Avalok access to that machine's logs: **files, the systemd journal, Docker and containerd containers, IIS sites and the Windows Event Log**.

It's the recommended way to read VMs, because:

- **It connects out.** The agent opens one WebSocket to Avalok over HTTPS (port 443). The VM needs **no inbound ports**, no SSH keys and no WinRM.
- **The machine owner decides what's readable.** A local **allow-list** in the agent's config file is enforced on the VM itself. Even a compromised Avalok server can't read anything outside it.
- **It streams only when someone's watching.** Idle agents send a heartbeat and nothing else.

{{% alert context="info" %}}
**What you'll need**

- A Linux host with systemd (amd64 or arm64) or Windows Server 2016 or later.
- Outbound HTTPS from the VM to your Avalok URL, and to `github.com` to download the binary (or a mirror, below).
- Admin rights on the VM (`sudo` or an elevated PowerShell).
- An Avalok admin to create an **enrollment token**.

Time: 2 minutes per VM, or one command for a whole fleet.
{{% /alert %}}

## How it works

```mermaid
sequenceDiagram
    participant VM as avalok-agent (VM)
    participant A as Avalok
    participant U as User (browser)
    VM->>A: Enroll once with a one-time token (HTTPS)
    A-->>VM: Agent ID + secret (saved locally, mode 0600)
    VM->>A: Connect: WebSocket wss://avalok/agent/v1/connect
    Note over VM,A: Stays open, ping every 20 s, reconnects on its own
    U->>A: Tail "web-01 / nginx access"
    A->>VM: Start tail (if the allow-list permits)
    VM-->>A: Lines
    A-->>U: Lines
```

1. **Enrollment:** the agent exchanges a one-time **enrollment token** (`ave_...`) for its own identity: an agent ID and a secret. They're saved in `/var/lib/avalok-agent/state.json` (Linux) or `C:\ProgramData\Avalok\state\state.json` (Windows), readable only by the agent. After that the token is no longer needed.
2. **Connection:** the agent connects to `wss://<your-avalok>/agent/v1/connect` and authenticates with `Authorization: Bearer <agent-id>.<secret>`. Avalok pings every 20 seconds; if the agent hears nothing for a minute, it reconnects (with backoff up to 60 seconds).
3. **Facts:** on connect, the agent reports its OS, CPU count and, on AWS, Azure or GCP, instance facts from the metadata service (cloud, account, region, zone, instance ID, instance type and **instance tags** as `tag:<Key>`).
4. **Requests:** when a user tails or browses, Avalok asks the agent; the agent checks its allow-list, then streams.

## 1. Create an enrollment token

1. Go to **Fleet → Agents → Enroll agents** (admins only).
2. Fill in:

   | Field | What it is | Example |
   |---|---|---|
   | **Name** | What the token is for. | `prod web servers` |
   | **Labels** | Labels every agent enrolled with this token gets. Product label rules can select on them (see [Products]({{< relref "/docs/using/products" >}})). | `env=prod`, `team=web` |
   | **Max uses** | How many agents may enroll with it. `0` = unlimited (for fleet rollouts). | `1`, `0` |
   | **Expires after** | After this date the token stops working. Agents already enrolled keep working. | 7 days |

3. Click **Create token**. Copy the token (`ave_...`) and the install commands shown. **The token is shown only once.**

Revoking a token stops new enrollments only. To remove an agent, revoke the **agent** itself under **Fleet → Agents**.

Revoking an agent is final for that machine and token. The agent stops trying to enroll itself again, and Avalok refuses enrollment from the same machine (same hostname) with the token it originally used while the revoked agent exists. To bring it back, delete the revoked agent under **Fleet → Agents**, then enroll again (or use a new token). If the machine may be compromised, also revoke the enrollment token it used.

## 2. Install on Linux

```bash
curl -fsSL https://avalok.example.com/agent/install.sh | sudo sh -s -- --token ave_xxxxxxxxxxxxxxxx
```

The script is served by your own Avalok, so it already knows the server URL. It:

1. Detects the CPU (amd64 or arm64), downloads `avalok-agent` from the GitHub release matching your Avalok version, and **verifies its SHA-256 checksum**.
2. Installs it to `/usr/local/bin/avalok-agent`.
3. Creates the unprivileged system user `avalok-agent`. The service gets the `adm` and `systemd-journal` groups (when they exist) so it can read `/var/log` and the journal.
4. Writes `/etc/avalok-agent/agent.yaml` (keeping your edits on re-runs).
5. Installs and starts the `avalok-agent` systemd service, which enrolls.

Then the VM appears under **Fleet → Agents** within seconds.

Installer options:

| Option | What it does | Default |
|---|---|---|
| `--token TOKEN` | The enrollment token. Not needed if the agent is already enrolled. | |
| `--server URL` | The Avalok URL. | The Avalok that served the script |
| `--name NAME` | Name shown in Avalok. | The hostname |
| `--labels k=v,k2=v2` | Extra labels for this agent. | none |
| `--allow-files GLOBS` | Comma-separated file globs the agent may read. | `/var/log/**` |
| `--version X.Y.Z` | Install a specific agent version. | Your Avalok's version |
| `--user USER` | Service user. `root` can read every file (see below). | `avalok-agent` |
| `--uninstall` | Remove the service and binary. Add `--purge` to delete config and identity too. | |

Example: a payments app server that should also expose `/opt/payments/logs`:

```bash
curl -fsSL https://avalok.example.com/agent/install.sh | sudo sh -s -- \
  --token ave_xxxxxxxxxxxxxxxx \
  --labels team=payments,env=prod \
  --allow-files '/var/log/**,/opt/payments/logs/**'
```

**Behind a proxy:** export `HTTPS_PROXY` (and `NO_PROXY`) and run with `sudo -E`. The installer uses it for the download and saves it in `/etc/avalok-agent/agent.env` for the service.

**No access to GitHub:** host the release files (`avalok-agent_<version>_linux_<arch>.tar.gz` and `checksums.txt`) on an internal server and set `AVALOK_AGENT_DOWNLOAD_URL` to that folder.

Logs and status:

```bash
systemctl status avalok-agent
journalctl -u avalok-agent -f
```

### Reading files the agent user can't read

The agent runs as `avalok-agent` with a hardened systemd unit (read-only filesystem, no new privileges). It can read what that user can read **and** the allow-list permits. For application logs with tight permissions, either:

- Grant read access with ACLs (preferred):

  ```bash
  sudo setfacl -R -m u:avalok-agent:rX /opt/myapp/logs
  sudo setfacl -R -d -m u:avalok-agent:rX /opt/myapp/logs   # new files too
  ```

- Or install with `--user root`. The agent then keeps only the "read any file" capability (`CAP_DAC_READ_SEARCH`), and the allow-list still applies.

## 3. Install on Windows

In an **elevated PowerShell** (Run as administrator):

```powershell
& ([scriptblock]::Create((irm https://avalok.example.com/agent/install.ps1))) -Token ave_xxxxxxxxxxxxxxxx
```

This installs `avalok-agent.exe` under `C:\Program Files\Avalok`, writes `C:\ProgramData\Avalok\agent.yaml` (only SYSTEM and Administrators can read `C:\ProgramData\Avalok`), enrolls, and registers and starts the `avalok-agent` Windows service. By default the agent may read `C:\inetpub\logs\**` and `C:\ProgramData\**\*.log`. Turn on IIS and Event Log access in the config file (below).

| Parameter | What it does |
|---|---|
| `-Token` | The enrollment token. Not needed when upgrading an enrolled agent. Also read from `$env:AVALOK_TOKEN`. |
| `-Server` | Avalok's URL. Already filled in when you download the script from your server. |
| `-Name` | The agent's name in Avalok. Default: the computer name. |
| `-Labels` | Labels as `k=v,k2=v2`. |
| `-AllowFiles` | Comma-separated file globs the agent may read. |
| `-Version` | A specific agent version. Default: the server's version. |
| `-Uninstall` (`-Purge`) | Remove the service and binary (with `-Purge`, also the config and identity). |

If the host needs a proxy, set `$env:HTTPS_PROXY = "http://proxy:3128"` before running the script; it is saved into the agent's config.

Check it:

```powershell
Get-Service avalok-agent
Get-Content C:\ProgramData\Avalok\agent.yaml
```

## 4. The config file

`/etc/avalok-agent/agent.yaml` (Linux) or `C:\ProgramData\Avalok\agent.yaml` (Windows). Every setting can also be set by an environment variable `AVALOK_AGENT_<KEY>`, and command-line flags win over both.

```yaml
server: https://avalok.example.com
name: web-01
labels:
  env: prod
  team: web

allow:
  files:
    - /var/log/**
    - /opt/myapp/logs/*.log
  journald: [nginx.service, "app-*.service"]
  docker: false
  containerd: false
  iis: false
  eventlog: []

sources:
  - name: nginx-access
    kind: file
    service: web
    config:
      path: /var/log/nginx/access.log
    labels:
      tier: frontend
  - name: app
    kind: journald
    config:
      unit: myapp.service
```

Apply changes:

| Changed | Linux | Windows |
|---|---|---|
| `allow`, `sources`, `labels` | `sudo systemctl reload avalok-agent` (no reconnect) | `Restart-Service avalok-agent` |
| `server`, `mode`, `tls`, `proxy`, `state_dir` | `sudo systemctl restart avalok-agent` | Restart the service |

Check the file without starting anything: `avalok-agent check-config`.

### Settings

| Setting | Environment variable | What it is | Default |
|---|---|---|---|
| `server` | `AVALOK_AGENT_SERVER` | Your Avalok URL (the one users open). Must be `https://` (or `http://` for tests). | set by the installer |
| `token` | `AVALOK_AGENT_TOKEN` | Enrollment token. Only used until the agent is enrolled; you can remove it afterwards. | |
| `name` | `AVALOK_AGENT_NAME` | Name shown in Avalok and in the `avalok.io/agent` label. | hostname |
| `mode` | `AVALOK_AGENT_MODE` | `vm`, or `cluster` for the Kubernetes agent (the Helm chart sets it). | `vm` |
| `labels` | `AVALOK_AGENT_LABELS` (`k=v,k2=v2`) | Labels on the agent. All its sources inherit them. Merged with the token's labels; the token's labels win. Keys starting with `avalok.io/` are dropped. | none |
| `state_dir` | `AVALOK_AGENT_STATE_DIR` | Where `state.json` (agent ID and secret) is kept. | `/var/lib/avalok-agent`, `C:\ProgramData\Avalok\state` |
| `state_secret` | `AVALOK_AGENT_STATE_SECRET` | Cluster mode only: keep the identity in this Kubernetes Secret. | |
| `tls.ca_file` | `AVALOK_AGENT_TLS_CA_FILE` | Extra CA bundle, for an Avalok certificate from a private CA. | system CAs |
| `tls.insecure_skip_verify` | `AVALOK_AGENT_TLS_INSECURE_SKIP_VERIFY` | Don't check the certificate. Tests only. | `false` |
| `proxy` | `AVALOK_AGENT_PROXY` | Empty = use `HTTPS_PROXY`/`NO_PROXY`; `none` = direct; or a proxy URL. | empty |
| `cloud_facts` | `AVALOK_AGENT_CLOUD_FACTS` | Ask the AWS, Azure or GCP metadata service for instance facts (500 ms timeout, so harmless elsewhere). | `true` |
| `cloud_tags` | `AVALOK_AGENT_CLOUD_TAGS` | Also report instance tags as `tag:<Key>` facts (up to 50). On AWS, needs "Allow tags in instance metadata". | `true` |
| `log_level` | `AVALOK_AGENT_LOG_LEVEL` | `debug`, `info`, `warn` or `error`. | `info` |
| `allow` | `AVALOK_AGENT_ALLOW_FILES` (files only) | The allow-list (below). | see below |
| `sources` | | Sources declared on the VM (below). | none |

### The allow-list

The agent refuses anything not listed here, whatever Avalok asks. Requests outside it fail with `not_allowed`.

| Key | Value | What it allows | Default |
|---|---|---|---|
| `files` | List of path globs. `*` = anything within one folder name, `**` = any number of folders. Absolute paths only. | Tailing, browsing, reading, searching and downloading matching files. | Linux: `/var/log/**`. Windows: `C:\inetpub\logs\**`, `C:\ProgramData\**\*.log`. An **empty list** allows no files. |
| `journald` | `true` (all units), `false`, or a list of unit globs | The systemd journal. | `false` |
| `docker` | `true` / `false` | Docker container logs. | `false` |
| `containerd` | `true` / `false` | containerd and CRI-O container logs. | `false` |
| `iis` | `true` / `false` | IIS site logs. | `false` |
| `eventlog` | List of channels, or `["*"]` for all | Windows Event Log channels. | none |
| `namespaces` | List of namespace globs | Cluster mode only: which namespaces' pods can be read. | all the agent's ServiceAccount can read |

Glob examples:

| Glob | Matches | Doesn't match |
|---|---|---|
| `/var/log/**` | `/var/log/syslog`, `/var/log/nginx/access.log` | `/opt/app/app.log` |
| `/var/log/*.log` | `/var/log/kern.log` | `/var/log/nginx/access.log` |
| `/opt/*/logs/*.log` | `/opt/shop/logs/app.log` | `/opt/shop/logs/old/app.log` |
| `/home/*/app/logs/**` | `/home/alice/app/logs/2026/12/app.log` | `/home/alice/other.log` |
| `D:\Apps\**\*.log` | `D:\Apps\Billing\logs\app.log` | `D:\Apps\Billing\app.txt` |

Symlinks are resolved and checked again, so a link inside an allowed folder can't point outside it.

### Declared sources

Sources listed under `sources:` appear in the catalog automatically when the agent connects. They're the easiest way to roll out standard sources with configuration management (Ansible, Puppet, a golden image). They still have to pass the allow-list. An agent can declare at most 1000 sources, and Avalok applies changes to the list at most every 5 seconds.

| Key | Required | What it is |
|---|---|---|
| `name` | Yes | Unique on this agent. Shown in the catalog. |
| `kind` | Yes | `file`, `journald`, `docker`, `containerd`, `iis` or `eventlog`. |
| `service` | No | The catalog service to group it under, for example `web`. Avalok creates it if needed. An existing service is joined only if it was created by discovery; a service made by hand in Avalok isn't joined (Avalok logs a warning). |
| `config` | Yes | Kind-specific settings (next table). |
| `labels` | No | Labels on this source, added to the agent's. Keys starting with `avalok.io/` are dropped. |

You can also add sources from the UI, without editing the config file: **Fleet → Agents**, open the agent, and click **Browse & add logs**. The agent lists only what its allow-list permits, grouped by kind:

| Category | What you can pick |
|---|---|
| Log files | Folders under each `allow.files` pattern, then single files, or **Newest file in** a folder (for apps that start a new file per day or run). Rotated copies such as `syslog.1` or `app.log-20261219.gz` are hidden; reading the current file covers them. |
| systemd journal | Units that have entries in the journal, and **Whole journal** with `journald: true`. Linux only. |
| Docker containers | All containers, running or not. Linux only. |
| Kubernetes containers | Namespaces, then one item per workload and container, matching all of its pods (`checkout-*`), so the source keeps working after restarts. |
| IIS sites | Sites in `applicationHost.config`. Windows only. |
| Windows Event Log | The allowed channels (`*` offers Application, System and Setup). |

Pick the logs, choose how to group them into services, and click **Add**. The agent must be online to browse; an agent older than this release can browse only in cluster mode.

## Source kinds

| Kind | Config | Notes |
|---|---|---|
| `file` | `path`: a file, a folder (the newest file in it is followed) or a glob such as `/var/log/app/*.log`. `newest` (`true`/`false`, globs only): follow only the newest match. | Follows rotation (rename and copy-truncate). Browsing, reading, searching and downloading work for every allowed file. |
| `journald` | `unit` (e.g. `nginx.service`), `identifier` (syslog identifier), `priority` (`emerg`, `alert`, `crit`, `err`, `warning`, `notice`, `info`, `debug`: that level and above). | Linux only. Uses `journalctl`; the service user must be in `systemd-journal` (the installer adds it). |
| `docker` | `container`: name or ID. | **Linux only.** Uses the Docker API over `/var/run/docker.sock` (or a `unix://` `DOCKER_HOST`). Docker on Windows isn't supported. Follows the container across restarts. |
| `containerd` | `container` (required), `pod` and `namespace` (globs, optional). | Reads the CRI log files under `/var/log/pods/<namespace>_<pod>_<uid>/<container>/` directly, so `crictl` isn't needed. Works for containerd and CRI-O. Survives restarts and log rotation. |
| `iis` | `site`: site name or ID. Optional when the server has only one site. | Windows only. Finds the log folder from `applicationHost.config` (default `%SystemDrive%\inetpub\logs\LogFiles\W3SVC<id>`), follows the newest W3C file and switches at rollover. |
| `eventlog` | `channel` (e.g. `Application`, `System`, `Microsoft-Windows-PowerShell/Operational`), `provider` (optional), `level` (`critical`, `error`, `warning`, `information`, `verbose`, or 1 to 5). | Windows only. Lines are rendered one event per line. Reading `Security` needs the service account in **Event Log Readers** (or LocalSystem). |

{{% alert context="warning" %}}
**Docker access is root-equivalent.** Membership in the `docker` group lets a process control Docker, so only grant it to the agent when you really need `allow.docker`. If you can, use `containerd` on Kubernetes nodes or read the container's JSON log files with a `file` source instead.
{{% /alert %}}

## Labels and cloud tags

Every source on an agent carries:

- the reserved label `avalok.io/agent` = the agent's name,
- the agent's labels (from the token, `--labels`, and `labels:` in the config; the token's labels win),
- its own labels.

Facts (cloud, region, instance ID, `tag:Team`, ...) are shown on the agent page and are useful when searching the fleet. To use a cloud tag in a product label rule, put the value in the agent's labels too, for example `--labels team=$(...)` in your rollout script.

## EC2 at scale with SSM Run Command

To install the agent on many EC2 instances at once, use **AWS Systems Manager Run Command**. The instances need the SSM agent (included in Amazon Linux, Ubuntu and Windows AMIs) and an instance profile with `AmazonSSMManagedInstanceCore`.

1. Create an enrollment token with **Max uses** `0` (unlimited), labels such as `env=prod`, and a short expiry.
2. Run the install on every instance with a tag, for example `avalok=enabled`:

   ```bash
   aws ssm send-command \
     --document-name "AWS-RunShellScript" \
     --targets "Key=tag:avalok,Values=enabled" \
     --comment "Install avalok-agent" \
     --max-concurrency "10%" --max-errors "5%" \
     --parameters 'commands=["curl -fsSL https://avalok.example.com/agent/install.sh | sh -s -- --token ave_xxxxxxxxxxxxxxxx --labels env=prod"]'
   ```

   Run Command already runs as root, so no `sudo` is needed.

3. For Windows instances, use `AWS-RunPowerShellScript`:

   ```bash
   aws ssm send-command \
     --document-name "AWS-RunPowerShellScript" \
     --targets "Key=tag:avalok,Values=enabled" \
     --parameters 'commands=["& ([scriptblock]::Create((irm https://avalok.example.com/agent/install.ps1))) -Token ave_xxxxxxxxxxxxxxxx"]'
   ```

4. Watch the results with `aws ssm list-command-invocations --command-id <id> --details`, and the agents appearing under **Fleet → Agents**.

To cover instances launched later, create an **SSM State Manager association** with the same document, targets and parameters. It runs on new instances automatically, and re-running the installer on an enrolled host is safe (it upgrades in place and keeps the identity).

Instance tags reach Avalok as `tag:<Key>` facts if **instance metadata tags** are enabled on the instance (`aws ec2 modify-instance-metadata-options --instance-metadata-tags enabled`).

## Azure VMs at scale

### Run Command (one-off)

```bash
# Linux VMs in a resource group
for vm in $(az vm list -g my-rg --query "[?storageProfile.osDisk.osType=='Linux'].name" -o tsv); do
  az vm run-command invoke -g my-rg -n "$vm" --command-id RunShellScript \
    --scripts "curl -fsSL https://avalok.example.com/agent/install.sh | sh -s -- --token ave_xxxxxxxxxxxxxxxx --labels env=prod" \
    --no-wait
done

# Windows VMs
az vm run-command invoke -g my-rg -n win-01 --command-id RunPowerShellScript \
  --scripts "& ([scriptblock]::Create((irm https://avalok.example.com/agent/install.ps1))) -Token ave_xxxxxxxxxxxxxxxx"
```

### Custom Script Extension (new and scale-set VMs)

The Custom Script Extension also runs on new instances of a **Virtual Machine Scale Set**:

```bash
az vmss extension set -g my-rg --vmss-name web-vmss \
  --publisher Microsoft.Azure.Extensions --name CustomScript --version 2.1 \
  --protected-settings '{"commandToExecute":"curl -fsSL https://avalok.example.com/agent/install.sh | sh -s -- --token ave_xxxxxxxxxxxxxxxx --labels env=prod"}'
az vmss update-instances -g my-rg -n web-vmss --instance-ids '*'
```

Use `--protected-settings` so the token isn't visible in the VM's configuration. For policy-driven rollout across subscriptions, wrap the same command in an Azure Policy with a `deployIfNotExists` effect, or use Azure Arc for non-Azure machines.

Azure VM tags appear as `tag:<Name>` facts automatically (from the instance metadata service).

## Upgrade and uninstall

**Upgrade (Linux):** re-run the installer without a token. It downloads the new version, keeps the config and identity, and restarts the service:

```bash
curl -fsSL https://avalok.example.com/agent/install.sh | sudo sh
```

To pin a version, add `-s -- --version 2.1.0`. The agent page shows each agent's version, and agents older than the server keep working within the same major version.

**Upgrade (Windows):** re-run the PowerShell installer without `-Token`. It keeps your edits to `agent.yaml` and restarts the service.

**Uninstall (Windows):** run the installer with `-Uninstall` (add `-Purge` to also delete the config and identity).

**Uninstall (Linux):**

```bash
curl -fsSL https://avalok.example.com/agent/install.sh | sudo sh -s -- --uninstall          # keep config and identity
curl -fsSL https://avalok.example.com/agent/install.sh | sudo sh -s -- --uninstall --purge  # remove everything
```

Then revoke the agent under **Fleet → Agents** so its identity can't be reused. Its sources stay in the catalog, marked down, until you delete them.

**Re-enroll** (for example after cloning a VM image that already had an identity, or after revoking): `sudo avalok-agent enroll --token ave_... --force`, then `sudo systemctl restart avalok-agent`. After revoking, first delete the revoked agent under **Fleet → Agents**, or use a new token.

{{% alert context="warning" %}}
**Golden images:** don't bake an enrolled agent into an image. Every clone would share one identity. Install the agent in the image without enrolling (no token), then enroll at first boot (cloud-init, SSM, Custom Script Extension) with a multi-use token.
{{% /alert %}}

## Security summary

| Concern | How the agent handles it |
|---|---|
| Inbound access | None. The agent only connects out. |
| What Avalok can read | Only what the local allow-list permits, and what the service user can read. |
| Credentials on the VM | One agent secret in `state.json` (mode 0600). Revoking the agent in Avalok invalidates it. |
| Token leaks | Tokens are one-time or limited-use and expire. An agent revoked in Avalok can't reconnect, or enroll again from the same machine with the same token. |
| Process hardening | Unprivileged user, read-only filesystem, no new privileges, no capabilities (or only `CAP_DAC_READ_SEARCH` as root). |
| Network | TLS to Avalok, proxy support, custom CA. |

Problems? See [Troubleshooting: agents]({{< relref "/docs/troubleshooting/agents" >}}).
