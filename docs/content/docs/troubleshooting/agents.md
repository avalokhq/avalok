---
weight: 960
title: "Agents, SSH and WinRM"
description: "Fix agents that don't enroll, go offline or can't read files, and SSH and WinRM connections that fail their test."
icon: "dns"
---

# Agents, SSH and WinRM

## Where to look

| Agent | Logs | Status |
|---|---|---|
| Linux VM | `journalctl -u avalok-agent -f` | `sudo avalok-agent status`, `systemctl status avalok-agent` |
| Windows VM | **Event Viewer → Windows Logs → Application**, or `Get-Service avalok-agent` | `& "C:\Program Files\Avalok\avalok-agent.exe" status` |
| Cluster agent | `kubectl -n avalok-agent logs deploy/avalok-agent -f` | **Fleet → Agents** |

Check the config file without restarting: `sudo avalok-agent check-config`.

## The agent doesn't enroll

| Message in the agent log or the installer | Fix |
|---|---|
| `the enrollment token is invalid, expired or has no uses left` | Create a new token under **Fleet → Agents → Enroll agents**. Tokens can have **Max uses** and **Expires after**. |
| `not enrolled and no enrollment token` | Pass `--token` (Linux), `-Token` (Windows) or `--set token=` (Helm), or set `token:` in the config. |
| `enrollment token is missing (set AVALOK_AGENT_TOKEN)` | Same. |
| `too many enrollment attempts; wait a minute and retry` | Rate limit from the server, per client IP. Wait, then retry. Common when a golden image enrolls many VMs at once with a bad token. Behind a reverse proxy, set `AVALOK_SERVER_TRUSTED_PROXIES`, or every agent counts as the proxy's IP. |
| `the agent on this machine was revoked in Avalok ...` | An agent from this machine (same hostname) enrolled with this token was revoked. Delete the revoked agent under **Fleet → Agents**, or use a new token. |
| `... answered 404: is this an Avalok server with the agent gateway enabled?` | `server` points at the wrong address, or a proxy doesn't forward `/agent/`. Use Avalok's public URL. |
| `unexpected enrollment response from ... (is this an Avalok server?)` | A proxy or login page answered instead of Avalok. Check `server` and the proxy settings. |
| `x509: certificate signed by unknown authority` | Avalok uses a private CA. Set `tls.ca_file` (VM) or `tls.caSecret` (cluster). |
| `connecting to ... timed out` / `no such host` | The host can't reach Avalok on 443. Check DNS, egress firewall rules, security groups, or set a proxy. |
| `enrolled as ... but could not save the state to ...` | The state directory isn't writable. Linux: `/var/lib/avalok-agent` must belong to the agent user. Cluster: the chart creates the (empty) state Secret and the agent may only read and update it, not create it. If the Secret was deleted, run `helm upgrade` to recreate it. |
| `the server refused this agent version ...: upgrade avalok-agent` | The agent is too old for the server. Re-run the installer to upgrade. |

## The agent shows offline

| Cause | How to tell | Fix |
|---|---|---|
| The service is stopped | `systemctl status avalok-agent` | `sudo systemctl start avalok-agent` |
| Network or proxy | `connection lost` or timeouts in the log; the agent retries with a backoff of 1 to 60 seconds | Allow outbound 443 to Avalok. For a proxy, set `proxy:` in the config (Linux installers save `HTTPS_PROXY` to `/etc/avalok-agent/agent.env`). |
| A proxy or load balancer cuts idle WebSockets | `no message from the hub for 60s, reconnecting` every few minutes | Raise the proxy's idle timeout above 60 seconds. See [WebSockets and proxies]({{< relref "/docs/troubleshooting/websockets-and-proxies" >}}). |
| The agent was revoked | `this agent was revoked in Avalok`; the agent doesn't try to enroll again on its own | Delete the agent under **Fleet → Agents**. Then delete the state file (`/var/lib/avalok-agent/state.json`, `C:\ProgramData\Avalok\state\state.json`, or the cluster agent's state Secret, then `helm upgrade` to recreate it empty) and enroll again with a new token. If the machine may be compromised, also revoke the token it used. |
| `unknown agent or wrong secret` | The agent was deleted in Avalok, or the state file was copied from another machine. | Delete the state file, then enroll with a new token. |
| Cloned VMs fight over one identity | Two hosts flap online/offline under one name | Never bake `state.json` into an image. Delete it on each clone and enroll each one. See [VM agent]({{< relref "/docs/sources/vm-agent" >}}). |

## The agent can't read a file

**"not allowed by the agent's local allow-list"**: the agent refuses anything outside its allow-list, even when the server asks. This is by design.

1. Add the path to `allow.files` in `/etc/avalok-agent/agent.yaml` (or `C:\ProgramData\Avalok\agent.yaml`). Globs: `**` matches any number of directories.

   ```yaml
   allow:
     files:
       - /var/log/**
       - /opt/myapp/logs/*.log
   ```

2. Apply it: `sudo systemctl reload avalok-agent` (Linux) or `Restart-Service avalok-agent` (Windows).

The same applies to `allow.journald` (units), `allow.docker`, `allow.containerd`, `allow.iis`, `allow.eventlog` (channels) and, for cluster agents, `allow.namespaces`. A cluster agent also needs RBAC for the namespace; see `rbac.clusterWide` and `rbac.namespaces` in the agent chart.

**"permission denied"** although the path is allowed: the operating system blocks the agent user. Grant read access with an ACL, or install with `--user root`:

```bash
sudo setfacl -R -m u:avalok-agent:rX /opt/myapp/logs
sudo setfacl -R -d -m u:avalok-agent:rX /opt/myapp/logs
```

| Source kind | What the agent user needs |
|---|---|
| journald | Membership of `systemd-journal` (or `adm`). The installer adds it when the group exists. |
| Docker | Access to the Docker socket. The `docker` group is root-equivalent, so consider `--user root`, which keeps only the read-files capability. |
| containerd | `crictl` and access to the runtime socket (usually root). |
| Windows Event Log | The service account (LocalSystem by default) can read all channels. |
| IIS | The IIS log folders (readable by administrators by default). |

## Other agent problems

| Message | Fix |
|---|---|
| `k8s-workload sources need an agent in cluster mode` | You added a Kubernetes source to a VM agent. Install the [cluster agent]({{< relref "/docs/sources/kubernetes" >}}#remote-clusters-with-the-agent). |
| `namespace "x" (allow.namespaces)` | Add the namespace to the cluster agent's allow-list. |
| `download stalled: the hub stopped acknowledging chunks` | A download was interrupted, usually during a server restart. Try again. |
| `tls.ca_file ... contains no PEM certificates` | The file must be PEM (`-----BEGIN CERTIFICATE-----`), not DER. |
| `label "x" must be key=value` | Fix `--labels` / `labels:`. |
| The agent shows **Update available** | Re-run the installer to upgrade. |

## SSH and WinRM

The **Test** button on an SSH or WinRM connection runs step by step and stops at the first failure, with a hint. Typical fixes are below. If you manage the host, consider the [agent]({{< relref "/docs/sources/vm-agent" >}}) instead: it needs no inbound ports and no stored passwords.

### SSH

| Step that fails | Hint or message | Fix |
|---|---|---|
| **TCP connection to** host:22 | Timeout or refused | Open port 22 from Avalok's pods (or the Docker host) to the server: security groups, firewalls, NetworkPolicies. |
| **Jump host** | "Check the jump host address and that the hub pods can reach it" | The jump host must be reachable from Avalok. |
| **Jump host** | "The jump host could not reach the server" | Check the host and port as seen from the jump host, and `AllowTcpForwarding yes` in its `sshd_config`. |
| **SSH handshake** | "The server did not complete an SSH handshake" | The port isn't SSH, or the server only offers old algorithms. |
| **Host key** | "The server's key changed or someone is intercepting the connection" | Check the key on the server (`ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`) before updating **Host key fingerprint**. Fingerprints are SHA256 (`SHA256:AbCd...`); MD5 isn't supported. |
| **Authentication as** user | Key or password rejected | Paste the whole private key, including the `BEGIN`/`END` lines. Check the passphrase, that the public key is in `~/.ssh/authorized_keys`, and that `sshd` allows that method. |
| **sudo** | "Add a sudoers rule such as ..." | Avalok runs sudo without a password prompt. Add the suggested `NOPASSWD` rule for the specific commands, or turn off **Use sudo**. |
| **Tools** | "Avalok needs a POSIX shell (sh) on the server" | Restricted shells and `ForceCommand` aren't supported. |
| **journald access** | "Add the user to the systemd-journal (or adm) group, or turn on Use sudo." | `sudo usermod -aG systemd-journal <user>` |
| **Docker access** | "Add the user to the docker group, or turn on Use sudo" | The `docker` group is root-equivalent; prefer sudo for just the needed commands. |
| **containerd access** | "crictl usually needs root" | Turn on **Use sudo**, and make sure `/etc/crictl.yaml` points at the runtime socket. |

If the test passes but tails stop after a while, raise **Max concurrent sessions** on the connection, and check `MaxSessions` and `MaxStartups` in the server's `sshd_config`. Avalok opens one session per tailed source.

### WinRM

| Step that fails | Fix |
|---|---|
| **TCP connection to** host:5986 | Check the host and port, and the Windows Firewall rule for WinRM. WinRM needs an HTTPS listener (5986), or HTTP (5985) with **HTTPS** off. Set up HTTPS with `winrm quickconfig -transport:https` and a certificate for the host name. |
| **TLS certificate** | Use a certificate issued for this host name by a CA Avalok trusts, and connect with the name on the certificate. For a lab with a self-signed certificate, turn on **Skip TLS certificate verification**. |
| **Transport** | "The port did not complete a TLS handshake": it is probably the HTTP listener. Use 5986, or turn **HTTPS** off for 5985. |
| **Authentication as** user | Domain accounts: `DOMAIN\user` with **NTLM**. The account must be an administrator or in **Remote Management Users**. **Basic** works only with local accounts, only over HTTPS, and only if Basic auth is turned on on the server. |
| (signed in, but access denied) | Add the account to **Remote Management Users**, or allow it with `Set-PSSessionConfiguration Microsoft.PowerShell -ShowSecurityDescriptorUI`. |
| **PowerShell** | Windows PowerShell 3.0 or newer is required; 5.1 is recommended. |
| **IIS WebAdministration module** | Only needed for IIS sources. Install it with `Install-WindowsFeature Web-Scripting-Tools`, or enter numeric site IDs. |
| **\<channel\> event log** | Add the account to **Event Log Readers** to read the channel. The Security log needs more rights. |
| **Privileges** | Grant read access to the log folders. IIS log folders are readable by administrators only, by default. |

`MaxShellsPerUser` on the server defaults to 30. Keep **Max shells** on the connection below it (default 10). With many tailed sources on one host, the agent is a better fit.
