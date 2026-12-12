---
weight: 980
title: "Support Bundle and Getting Help"
description: "Collect a redacted support bundle, run the built-in checks, and report a problem."
icon: "support"
---

# Support bundle and getting help

When you can't solve a problem with the other pages, collect the facts first. Avalok has three tools for this.

| Tool | Where | What it tells you |
|---|---|---|
| **Diagnostics** | **Admin → Diagnostics** | A list of checks with a status and a hint each. |
| **`avalok doctor`** | A shell in the container or pod | The same checks from the command line. It works even when the web UI doesn't start. |
| **Support bundle** | **Admin → Diagnostics → Download support bundle** | A ZIP file with everything someone else needs to help you. |

## Diagnostics checks

| Check | What it means when it fails | Next step |
|---|---|---|
| **Database** | Avalok can't reach PostgreSQL. | [Database connection]({{< relref "/docs/troubleshooting/database-connection" >}}) |
| **Migrations** | The database schema is older than the server. | Run `avalok migrate`. The Helm chart and the installer do this automatically. |
| **Broker** | NATS is unreachable (`distributed` mode only). | Check the NATS pod and `AVALOK_BROKER_NATS_URL`. |
| **Encryption key** | Shows which key is in use. | [Encryption key errors]({{< relref "/docs/troubleshooting/installation" >}}#encryption-key-errors) |
| **Public URL** | A warning when it isn't set: SSO and agent install commands won't work. | [Public URL]({{< relref "/docs/troubleshooting/installation" >}}#public-url) |
| **Single sign-on** | How many providers are enabled. | [SSO and sign-in]({{< relref "/docs/troubleshooting/sso" >}}) |
| **Local admin login** | A warning while the local login is on. | Turn it off once SSO works. See [Security]({{< relref "/docs/operations/security" >}}). |
| **Background worker** | Whether this replica leads discovery and health checks, or is on standby. | Standby is normal on extra replicas. |
| **Kubernetes** | Shown when Avalok runs in a cluster. | Nothing to do. |
| **Audit log** | Events that couldn't be queued and went only to the server log. | Check database load. |

## Run `avalok doctor`

```bash
# Kubernetes
kubectl -n avalok exec deploy/avalok -c avalok -- /avalok doctor

# Docker Compose (from the install directory)
docker compose exec avalok /avalok doctor
# ... or, when the container keeps restarting
docker compose run --rm --no-deps avalok doctor

# Podman
podman exec avalok /avalok doctor
```

In `distributed` mode, use `deploy/avalok-api`. If the pod doesn't stay up long enough, read the logs instead: `kubectl -n avalok logs <pod> -c avalok --previous`. Database errors end with a `hint:` line.

## Download a support bundle

1. Sign in as an admin.
2. Open **Admin → Diagnostics**.
3. Click **Download support bundle**. You get `avalok-support-<date>-<time>.zip`.

Or with an [API token]({{< relref "/docs/authentication/api-tokens" >}}) of an admin:

```bash
curl -fsS -H "Authorization: Bearer $AVALOK_TOKEN" \
  -o avalok-support.zip https://avalok.example.com/api/v1/diagnostics/bundle
```

Each download is recorded in the [audit log]({{< relref "/docs/using/audit" >}}) as `system.support_bundle`.

### What's inside

| File | Contents |
|---|---|
| `README.txt` | A short note on redaction. |
| `version.json` | Version, commit and build date. |
| `diagnostics.json` | The same checks as **Admin → Diagnostics**. |
| `config.redacted.yaml` | The running configuration, with secrets replaced by `<redacted>`. |
| `hubs.json` | The hub replicas seen in the last 10 minutes. |
| `server.log` | Recent server log lines from the replica that served the download. |

### What is redacted

- The database password, and the password inside a database URL.
- The encryption key (KEK) and previous keys.
- The bootstrap admin password.
- OIDC client secrets and SAML SP private keys.
- Tokens in the log (`avs_`, `avk_`, `avu_`, `ave_` prefixes).

Credentials stored in Avalok (connection secrets) are never in the bundle. Log lines from your sources are not included either.

{{% alert context="warning" %}}
The bundle still contains host names, user email addresses, group names and connection names. **Review it before you share it** outside your organization.
{{% /alert %}}

## Report a problem

Open an issue at [github.com/avalokhq/avalok/issues](https://github.com/avalokhq/avalok/issues) with:

1. What you did, what you expected, and what happened instead.
2. How you installed Avalok (Helm `allInOne` or `distributed`, Docker Compose, Podman) and the version (from `version.json`).
3. The exact error message, and the hint if there is one.
4. Relevant parts of the support bundle. Don't attach the whole bundle to a public issue.

For security problems, don't open a public issue. See [Security]({{< relref "/docs/operations/security" >}}).
