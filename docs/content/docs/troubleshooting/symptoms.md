---
weight: 905
title: "Find your symptom"
description: "A symptom index that jumps straight to the fix."
icon: "search"
---

# Find your symptom

Find your symptom below. Each row links to the page with the fix.

{{% alert context="info" %}}
**Three commands that answer most questions**

- `avalok doctor` inside the Avalok container checks the database, migrations, encryption key, broker and public URL, and prints a hint for each problem.
- **Admin → Diagnostics** in the UI shows the same checks, plus each hub's load.
- **Test** on a connection (**Fleet → Connections**) shows step by step where access to a source fails.
{{% /alert %}}

## Installing and starting

| Symptom | Go to |
|---|---|
| Avalok exits with `cannot connect to PostgreSQL` | [Database connection]({{< relref "/docs/troubleshooting/database-connection" >}}) |
| `password authentication failed` after reinstalling | [Database connection]({{< relref "/docs/troubleshooting/database-connection" >}}#password-authentication-failed-after-reinstalling) |
| `connection refused` to `localhost:5432` in Docker or Podman | [Database connection]({{< relref "/docs/troubleshooting/database-connection" >}}#localhost-inside-a-container) |
| The installer says the port is in use, or the container keeps restarting | [Installation]({{< relref "/docs/troubleshooting/installation" >}}) |
| `AVALOK_SECRETS_KEK` errors, or stored credentials can't be decrypted | [Installation]({{< relref "/docs/troubleshooting/installation" >}}#encryption-key-errors) |
| I lost the admin password | [Installation]({{< relref "/docs/troubleshooting/installation" >}}#lost-admin-password) |
| Pods stuck in `Init`, `CrashLoopBackOff` or `Pending` | [Kubernetes]({{< relref "/docs/troubleshooting/kubernetes" >}}) |
| The page loads but the browser shows a blank screen or wrong address | [Installation]({{< relref "/docs/troubleshooting/installation" >}}#public-url) |

## Signing in

| Symptom | Go to |
|---|---|
| "your account has not been added to Avalok yet" or "You don't have access to any products yet" | [SSO]({{< relref "/docs/troubleshooting/sso" >}}#no-access) |
| Redirect URI mismatch at the identity provider | [SSO]({{< relref "/docs/troubleshooting/sso" >}}#redirect-uri-mismatch) |
| "this sign-in link has expired or was already used" | [SSO]({{< relref "/docs/troubleshooting/sso" >}}#sign-in-expired-or-started-in-another-browser) |
| Groups from the IdP don't reach Avalok, so team mapping doesn't work | [SSO]({{< relref "/docs/troubleshooting/sso" >}}#groups-missing) |
| SAML: "the SAML response could not be verified" | [SSO]({{< relref "/docs/troubleshooting/sso" >}}#saml-response-could-not-be-verified) |
| "too many failed attempts; try again later" | [SSO]({{< relref "/docs/troubleshooting/sso" >}}#local-login-locked-out) |

## Live tail

| Symptom | Go to |
|---|---|
| Live tail keeps showing "Reconnecting" or stops after a minute | [WebSockets and proxies]({{< relref "/docs/troubleshooting/websockets-and-proxies" >}}) |
| Live tail never starts behind nginx, an ALB, Application Gateway or Cloudflare | [WebSockets and proxies]({{< relref "/docs/troubleshooting/websockets-and-proxies" >}}) |
| A "skipped N lines" marker appears | [WebSockets and proxies]({{< relref "/docs/troubleshooting/websockets-and-proxies" >}}#skipped-lines) |
| `forbidden` or "You don't have access to this" when opening a source | The source isn't in any product you can access. See [Access control]({{< relref "/docs/access-control" >}}) |
| A "limit" error | [Scaling]({{< relref "/docs/operations/scaling-and-sizing" >}}#tune-the-hub) |

## Sources

| Symptom | Go to |
|---|---|
| Kubernetes connection test fails, or pods are missing | [Kubernetes]({{< relref "/docs/troubleshooting/kubernetes" >}}#kubernetes-sources) |
| Annotated workloads don't appear in the catalog | [Kubernetes]({{< relref "/docs/troubleshooting/kubernetes" >}}#discovery-doesnt-find-a-workload) |
| S3, Azure Blob, Azure Files or GCS: `403`, `AccessDenied`, no files | [Storage]({{< relref "/docs/troubleshooting/storage" >}}) |
| An agent doesn't show up, or shows offline | [Agents]({{< relref "/docs/troubleshooting/agents" >}}) |
| The agent can't read a file ("not allowed") | [Agents]({{< relref "/docs/troubleshooting/agents" >}}#the-agent-cant-read-a-file) |
| SSH or WinRM connection test fails | [Agents, SSH and WinRM]({{< relref "/docs/troubleshooting/agents" >}}#ssh-and-winrm) |

## Getting help

If you can't solve it, download a [support bundle]({{< relref "/docs/troubleshooting/support-bundle" >}}) and open an issue on [GitHub](https://github.com/avalokhq/avalok/issues).
