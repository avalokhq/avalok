---
weight: 680
title: "WinRM (agentless Windows)"
description: "Read log files, IIS logs and the Windows Event Log over WinRM when you can't install the agent."
icon: "desktop_windows"
---

# WinRM: agentless Windows hosts

When you can't install the [VM agent]({{< relref "/docs/sources/vm-agent" >}}) on a Windows server, Avalok can connect over **WinRM** (Windows Remote Management) and run read-only PowerShell to tail log files, IIS site logs and Event Log channels.

{{% alert context="warning" %}}
**Prefer the agent where you can.** WinRM needs an inbound port (5986) from Avalok to every server and a stored password per server. The agent connects out and enforces a local allow-list.
{{% /alert %}}

{{% alert context="info" %}}
**What you'll need**

- Windows Server 2012 R2 or later with PowerShell 5.1.
- WinRM enabled, ideally with an **HTTPS** listener (port 5986).
- Network access from the Avalok **hub** pods (or container) to that port.
- A dedicated account in **Remote Management Users** and **Event Log Readers**.

Time: 15 minutes per server (or a GPO for many).
{{% /alert %}}

## 1. Prepare the server

In an elevated PowerShell on the server:

```powershell
# 1. A dedicated local account (or use a domain account, below)
$pw = Read-Host -AsSecureString "Password for avalok"
New-LocalUser -Name avalok -Password $pw -PasswordNeverExpires -Description "Avalok log reader"
Add-LocalGroupMember -Group "Remote Management Users" -Member avalok
Add-LocalGroupMember -Group "Event Log Readers" -Member avalok

# 2. Enable WinRM
Enable-PSRemoting -Force

# 3. An HTTPS listener (a certificate whose name matches the host name Avalok uses)
$cert = Get-ChildItem Cert:\LocalMachine\My | Where-Object { $_.Subject -eq "CN=web-01.corp.example.com" }
New-Item -Path WSMan:\localhost\Listener -Transport HTTPS -Address * -CertificateThumbPrint $cert.Thumbprint -Force
New-NetFirewallRule -DisplayName "WinRM HTTPS" -Direction Inbound -Protocol TCP -LocalPort 5986 -Action Allow
```

For a lab without a CA certificate, a self-signed one works with **Skip TLS certificate verification** (not for production):

```powershell
$cert = New-SelfSignedCertificate -DnsName web-01.corp.example.com -CertStoreLocation Cert:\LocalMachine\My
```

Then give the account read access to the log folders it should see (IIS logs are readable by Users by default; application folders may not be):

```powershell
icacls "D:\Apps\Billing\logs" /grant "avalok:(OI)(CI)RX"
```

| Group or right | Gives access to |
|---|---|
| **Remote Management Users** | Connecting over WinRM without being an administrator. |
| **Event Log Readers** | Reading event logs, including `Security`. |
| NTFS read on log folders | Log files and IIS logs. |

The account does **not** need to be an administrator; the test warns if it is.

**Domain accounts** work too (`CORP\avalok` or `avalok@corp.example.com`), and you can add them to those groups on many servers with Group Policy (Restricted Groups), along with a GPO that enables WinRM.

## 2. Add the connection

**Fleet → Connections → Add connection → Windows host (WinRM).**

| Field | Required | What it is | Example |
|---|---|---|---|
| **Name** | Yes | Name of the connection; usually the server name. | `web-01` |
| **Host** | Yes | Host name or IP. With HTTPS, use the name on the certificate. | `web-01.corp.example.com` |
| **Use HTTPS** | No | Connect to the HTTPS listener (5986). Recommended, on by default. | on |
| **Port** | No | Empty = 5986 with HTTPS, 5985 without. | |
| **Username** | Yes | `avalok`, `CORP\avalok` or `avalok@corp.example.com`. | `CORP\avalok` |
| **Password** | Yes | Stored encrypted. | |
| **Authentication** | No | **NTLM** (default; local and domain accounts) or **Basic** (local accounts, HTTPS only, must be enabled on the server). | NTLM |
| **Max concurrent shells** (advanced) | No | Simultaneous tails, reads and searches on this server, 1 to 30. Keep below the server's `MaxShellsPerUser` (30 by default). | `10` |
| **Skip TLS certificate verification** (advanced) | No | Accept any certificate. **Labs only.** | off |

Over plain HTTP (5985), NTLM still encrypts the WinRM messages, but Basic would send the password in clear text, so Avalok refuses Basic without HTTPS.

## 3. Test

Click **Test**. The steps:

1. **TCP connection**: the port is reachable.
2. **TLS certificate** (HTTPS) or **Transport** (HTTP: a warning that only NTLM protects the traffic).
3. **Authentication**: "signed in as `CORP\avalok` on `WEB-01`".
4. **PowerShell**: version 3.0 or later is required, 5.1 recommended.
5. **IIS WebAdministration module**: available, or a warning if IIS isn't installed.
6. **Event log** access for common channels, with a hint if access is denied.
7. **Privileges**: a note if the account is an administrator (not recommended).

## 4. Add sources

Click **Add sources** to browse folders, IIS sites and event logs, or add by hand:

| Kind | Fields | Notes |
|---|---|---|
| **Log files** | **Path**: a file (`C:\ProgramData\MyApp\logs\app.log`), a folder, or a wildcard in the file name (`C:\app\logs\*.log`). | For folders and wildcards, follows the most recently written file and switches when a newer one appears. Polls every 2 seconds. Files can be browsed, read, searched and downloaded. For a single file, that means the file and its rotated copies only (`app.log.1`, `app.log.2.gz`, `app.1.log`, `app-20240131.log`), not other files that start with the same name (`app.config`, `appsettings.json`). |
| **IIS site logs** | **Site**: the name in IIS Manager (`Default Web Site`) or the site ID. | Finds the `W3SVC<id>` folder automatically and follows the current W3C file across rollovers. |
| **Windows event log** | **Channel** (default `Application`; any name from `Get-WinEvent -ListLog *`), **Provider** (optional), **Minimum level** (All, Critical, Error, Warning, Information and above). | One event per line. `Security` needs **Event Log Readers**. |

## Common errors

| Message | Fix |
|---|---|
| Connection refused or timeout on 5986 | No HTTPS listener (`winrm enumerate winrm/config/listener`) or the firewall blocks it. |
| `401` / authentication failed | Wrong password, account locked, or the account isn't in **Remote Management Users**. For local accounts with NTLM, check the user name has no domain prefix (or `.\avalok`). |
| Certificate error | The host name doesn't match the certificate, or the CA isn't trusted by Avalok. |
| "access denied" on an event log | Add the account to **Event Log Readers**. |
| "access denied" on a file | Grant the account read access to the folder with `icacls`. |
| Too many shells | Lower **Max concurrent shells** or raise `MaxShellsPerUser` (`winrm set winrm/config/winrs '@{MaxShellsPerUser="50"}'`). |

More in [Troubleshooting: agents]({{< relref "/docs/troubleshooting/agents" >}}#ssh-and-winrm).
