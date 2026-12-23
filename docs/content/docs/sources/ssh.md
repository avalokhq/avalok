---
weight: 670
title: "SSH (agentless Linux)"
description: "Read logs on Linux hosts over SSH when you can't install the agent: files, journald, Docker and containerd."
icon: "terminal"
---

# SSH: agentless Linux hosts

When you can't install the [VM agent]({{< relref "/docs/sources/vm-agent" >}}) (appliances, hosts owned by another team, a quick look at a legacy box), Avalok can log in over SSH and run read-only commands: `tail -F`, `cat`, `grep`, `journalctl`, `docker logs` and `crictl logs`.

{{% alert context="warning" %}}
**Prefer the agent where you can.** SSH needs an inbound port from Avalok to every host, a stored credential per host, and gives Avalok whatever that user can read. The agent connects out and enforces a local allow-list. Use SSH as the fallback.
{{% /alert %}}

{{% alert context="info" %}}
**What you'll need**

- Network access from the Avalok **hub** pods (or container) to the host's SSH port.
- A dedicated, read-only Linux user on the host, with a key pair (recommended) or a password.
- The host's SSH key fingerprint (Avalok shows it on the first test).

Time: 10 minutes per host.
{{% /alert %}}

## 1. Prepare the host

Create a dedicated user and give it read access to logs. On the host, as root:

```bash
useradd --create-home --shell /bin/bash avalok
usermod -aG adm,systemd-journal avalok      # /var/log files and the full journal
# usermod -aG docker avalok                 # only if you need Docker logs (root-equivalent!)

mkdir -p /home/avalok/.ssh
echo "ssh-ed25519 AAAA... avalok" > /home/avalok/.ssh/authorized_keys
chown -R avalok:avalok /home/avalok/.ssh
chmod 700 /home/avalok/.ssh && chmod 600 /home/avalok/.ssh/authorized_keys
```

Generate the key pair somewhere safe (not on the host): `ssh-keygen -t ed25519 -f avalok -C avalok -N ""`. You'll paste the private key `avalok` into Avalok.

| Group | Gives access to | Distribution |
|---|---|---|
| `adm` | Most of `/var/log` | Debian, Ubuntu |
| `systemd-journal` | The full systemd journal (not only the user's own) | all systemd distros |
| `docker` | `docker logs` (and full control of Docker) | where Docker runs |

On RHEL-family systems, `/var/log/messages` and `/var/log/secure` are root-only. Use ACLs (`setfacl -m u:avalok:r /var/log/messages`) or `sudo` below.

### Optional: sudo for root-only logs

Turn on **Use sudo** in the connection, and allow the commands without a password. Create `/etc/sudoers.d/avalok` with `visudo -f /etc/sudoers.d/avalok`:

```text
avalok ALL=(root) NOPASSWD: /usr/bin/tail, /usr/bin/cat, /usr/bin/grep, /usr/bin/journalctl, /usr/bin/docker, /usr/bin/crictl
```

Avalok runs them as `sudo -n` (non-interactive), so a missing rule fails immediately instead of hanging.

### Check sshd limits

Avalok opens **one** SSH connection per host and runs each tail, read or search in its own session on it. sshd allows 10 sessions per connection by default (`MaxSessions 10`). Avalok's **Max concurrent sessions** defaults to 8 to stay under it.

## 2. Add the connection

**Fleet → Connections → Add connection → SSH host.**

| Field | Required | What it is | Example |
|---|---|---|---|
| **Name** | Yes | Name of the connection; usually the host name. | `legacy-db-01` |
| **Host** | Yes | Hostname or IP, as reachable from Avalok. | `10.0.12.7` |
| **Port** | No | SSH port. | `22` |
| **Username** | Yes | The user you created. | `avalok` |
| **Authentication** | Yes | **Private key** (recommended) or **Password**. | Private key |
| **Private key** | With a key | The whole private key file (OpenSSH or PEM). Stored encrypted. | `-----BEGIN OPENSSH PRIVATE KEY-----...` |
| **Key passphrase** | No | Only if the key has one. | |
| **Password** | With a password | Stored encrypted. | |
| **Host key fingerprint** | Recommended | Pins the host's identity, so nobody can impersonate it. Leave empty and click **Test**: Avalok shows the fingerprint it sees. Copy it here. | `SHA256:3f9P...` |
| **Use sudo** (advanced) | No | Run commands through `sudo -n` (see above). | off |
| **Jump host** | No | A bastion to go through (`host` or `host:port`). Uses the same credentials. | `bastion.example.com` |
| **Jump host username** | No | If different on the bastion. | `jump` |
| **Jump host key fingerprint** | Recommended with a jump host | Pins the bastion's identity. | `SHA256:...` |
| **Max concurrent sessions** (advanced) | No | Simultaneous tails, reads and searches on this host. Keep below sshd's `MaxSessions`. | `8` |
| **Skip host key verification** (advanced) | No | Accept any host key. **Labs only.** | off |

To check the fingerprint yourself, on the host run `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`.

## 3. Test

Click **Test**. The steps:

1. **Credentials**: the key or password could be parsed.
2. **TCP connection**: the port is reachable.
3. **SSH handshake** and **Host key**: shows the fingerprint, and whether it matches the pinned one.
4. **Authentication as avalok**: logged in, with the server's SSH version.
5. **sudo**: only with **Use sudo**; passwordless sudo works.
6. **Tools** and access: which of `tail`, `journalctl`, `docker`, `crictl` exist, and warnings if the user can't read the journal, Docker or containerd.

## 4. Add sources

Click **Add sources** to browse `/var/log`, journald units and containers, or add by hand:

| Kind | Fields | Notes |
|---|---|---|
| **Log files** | **Path**: a file (`/var/log/app.log`), a folder (`/var/log/app`) or a glob (`/var/log/app/*.log`). | `tail -F`, so rotation is followed. A folder or glob follows **every** matching file, and each line shows which file it came from. Files can also be browsed, read, searched and downloaded. |
| **systemd journal** | **Unit** (empty = all), **Syslog identifier**, **Minimum priority** (Emergency (0) ... Debug (7) and above). | `journalctl -f -u ... -t ... -p ...` |
| **Docker container** | **Container**: name or ID from `docker ps`. | A name keeps working after the container is recreated. |
| **containerd container** | **Container**: name from `crictl ps`, or an ID. | With a name, follows the newest container of that name, so restarts are picked up. Needs `crictl` on the host. |

## Limits and notes

- Lines longer than 64 KB are cut, with a `…[truncated]` marker.
- Each viewer of the same source shares one remote `tail`. Different sources each take a session.
- If the connection drops, Avalok reconnects and resumes, showing a marker for the gap.
- SSH host keys change when a host is rebuilt. The test then fails with a fingerprint mismatch: check it's expected, then update **Host key fingerprint**. Changing the host, port, jump host or host-key settings of a connection requires entering its password or key again: the saved secret is never sent to a new address.

More in [Troubleshooting: agents]({{< relref "/docs/troubleshooting/agents" >}}#ssh-and-winrm).
