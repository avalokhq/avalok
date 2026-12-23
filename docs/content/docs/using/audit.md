---
weight: 750
title: "Audit Log"
description: "What Avalok records, how to filter and export it, and how long it's kept."
icon: "history"
---

# Audit log

Avalok records sign-ins, every live tail, every file read, search and download, and every configuration change. Admins and Auditors find it under **Admin → Audit log**.

## What's recorded

| Action | When |
|---|---|
| `auth.login` | Someone signed in (SSO or local). |
| `auth.login_failed` | A sign-in failed (wrong password, SSO error, no access). |
| `auth.logout` | Someone signed out. |
| `auth.break_glass` | The admin password was reset with `avalok admin reset-password`. |
| `auth.mfa_enable`, `auth.mfa_disable` | Someone turned two-factor on or off, or an admin reset it. |
| `auth.mfa_failed` | A wrong two-factor code was entered. |
| `user.invite`, `user.activate` | An admin added a local user (invite link or temporary password); the user used their invite. |
| `user.password_reset` | An admin reset a local user's password, or the user used a reset link. |
| `user.identity_link` | An SSO sign-in was linked to an existing account. |
| `user.identity_claim` | An admin added an SSO sign-in to an account by email (linked at the next sign-in) or by user ID. |
| `user.password_add`, `user.password_remove` | An admin gave an SSO user a password, or removed the password from someone who also has SSO. |
| `stream.open`, `stream.close` | A live tail started or ended, with the sources. |
| `file.read` | A file was opened. |
| `file.search` | A search ran, with the pattern. |
| `file.download` | A file was downloaded. |
| `config.create`, `config.update`, `config.delete` | A connection, source, service, product, team, access grant, user, SSO provider or setting changed. The target type says which. Sources and services removed automatically because their workload no longer exists show the actor `system` and the reason. |
| `user.expire` | An account reached its expiry date and was disabled. |
| `access.grant_expire` | An access grant reached its expiry date and was removed. |
| `agent.enroll`, `agent.revoke` | An agent enrolled or was revoked. |
| `token.create`, `token.revoke` | An API or enrollment token was created or revoked. |
| `session.revoke` | An admin signed someone out. |
| `system.support_bundle` | A support bundle was downloaded. |

Each event has:

| Field | Example |
|---|---|
| Time | `2026-12-12T09:14:03Z` |
| Actor | `alice@example.com` (or empty for system events) |
| Action | `file.download` |
| Target | type, ID and name, for example `source` / `checkout-s3` |
| IP | the client address (see `AVALOK_SERVER_TRUSTED_PROXIES` behind a proxy) |
| Outcome | `success`, `denied` or `error` |
| Details | for example the file path or search pattern |

Secrets are never written to the audit log.

## Filter

Filter by actor, action, target and outcome, and by time range. The action filter matches a prefix, so `file.` finds all file actions and `auth.` all sign-in events. `denied` outcomes are a good place to start when reviewing.

## Export

Click **Export** to download the filtered events as **CSV** or **JSON Lines**. The same is available in the API, for a SIEM:

```bash
curl -H "Authorization: Bearer $AVALOK_TOKEN" \
  "https://avalok.example.com/api/v1/audit/export?format=jsonl&from=2026-12-01T00:00:00Z" \
  -o audit.jsonl
```

## Retention

Events are kept for **90 days** by default and pruned by the worker. Change it with `AVALOK_WORKER_AUDIT_RETENTION` (a duration, for example `8760h` for a year). For longer retention, export regularly to your SIEM or object storage.

Avalok's own logs (stdout) also contain each request, but the audit log is the authoritative record.
