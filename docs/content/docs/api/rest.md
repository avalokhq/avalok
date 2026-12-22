---
weight: 1010
title: "REST API"
description: "Authentication, errors, paging, concurrency and the full list of REST endpoints."
icon: "http"
---

# REST API

## Authentication

| Method | How | Use it for |
|---|---|---|
| **API token** | `Authorization: Bearer avk_...` | Scripts, CI, integrations. |
| **Session cookie** | `__Host-avalok_session` (`avalok_session` over plain HTTP), set at sign-in | The web UI. |

Requests with a session cookie that change something (`POST`, `PUT`, `PATCH`, `DELETE`) must also send `X-Avalok-Request: 1`, and come from Avalok's own origin. This blocks cross-site request forgery. Requests with an API token don't need the header.

A missing or expired token gives `401` with code `unauthenticated`.

## Errors

Errors use [RFC 9457](https://www.rfc-editor.org/rfc/rfc9457) problem details:

```json
{
  "status": 422,
  "title": "Unprocessable Entity",
  "type": "about:blank",
  "code": "validation_failed",
  "detail": "Give the token a name so you can recognise it later, e.g. \"CI pipeline\".",
  "field_errors": { "name": "Give the token a name ..." }
}
```

| Field | Meaning |
|---|---|
| `code` | Stable, machine-readable. Use this in scripts, not `detail`. |
| `detail` | What went wrong, in plain language. |
| `hint` | What to do about it (when there is a suggestion). |
| `field_errors` | Per-field messages for validation errors. |
| `details` | Extra data, for example `used_by` counts for `in_use`. |

| Code | Status | Meaning |
|---|---|---|
| `unauthenticated` | 401 | No valid token or session, or a wrong password. |
| `forbidden` | 403 | Signed in, but your role doesn't allow this. |
| `disabled` | 403 | The account is disabled. |
| `not_found` | 404 | It doesn't exist, **or you can't see it**. Avalok doesn't reveal items you have no access to. |
| `conflict` | 409 | The name is taken, or the item changed since you read it (see [Concurrency](#concurrency)). |
| `in_use` | 409 | Still used by other items, for example a connection with sources. |
| `validation_failed` | 422 | Fix the fields listed in `field_errors`. |
| `too_large` | 413 | A download over `limits.max_download_mb`. |
| `rate_limited` | 429 | Too many requests, or too many failed logins. Wait for `Retry-After` seconds. |
| `limit` | 503 | A per-user stream limit was reached. |
| `timeout` | 504 | The source was too slow. |
| `internal` | 500 | A server error. Details are in the server log. |

Errors from a source or cloud provider (for example S3 `access denied`) come back as `502` with a specific code and the provider's message.

## Paging

List endpoints return:

```json
{ "items": [ ... ], "next_cursor": "eyJ...", "total": 812 }
```

Pass `limit` (default 50, max 500) and `cursor` (the previous `next_cursor`). When `next_cursor` is missing, you have the last page.

```bash
cursor=""
while :; do
  page=$(curl -fsS -H "Authorization: Bearer $AVALOK_TOKEN" \
    "$AVALOK_URL/api/v1/sources?limit=500&cursor=$cursor")
  echo "$page" | jq -c '.items[] | {id, name, kind}'
  cursor=$(echo "$page" | jq -r '.next_cursor // empty')
  [ -z "$cursor" ] && break
done
```

## Concurrency

`GET` on a single service, source, connection or team returns an `ETag` header. Send it back as `If-Match` on `PATCH` or `PUT`. If someone else changed the item in between, you get `409 conflict` instead of overwriting their change. Without `If-Match`, the last write wins.

## Endpoints

The **Who** column shows the minimum access. "Viewer", "Operator" and "Editor" mean that role on the item, from your [teams and policies]({{< relref "/docs/access-control" >}}). Lists only return items you can see.

### Public and session

| Method and path | Who | What it does |
|---|---|---|
| `GET /healthz` | Anyone | Liveness for load balancers. |
| `GET /api/v1/version` | Anyone | `version`, `commit`, `built_at`. |
| `GET /api/v1/auth/options` | Anyone | Which sign-in methods are offered. |
| `POST /api/v1/auth/local/login` | Anyone | Local sign-in with `username` (or email) and `password` (rate limited). Returns `step`: `""` when signed in, `"mfa"` when a code is needed, or `"mfa_setup"` when the user's role requires two-factor they haven't set up, plus a short-lived `mfa_token`. |
| `POST /api/v1/auth/local/mfa` | Anyone | Second step: `{"mfa_token", "code"}` (an authenticator or recovery code). |
| `POST /api/v1/auth/local/mfa-setup`; `POST .../mfa-setup/confirm` | Anyone | Required setup during sign-in: get `secret`, `uri` and `qr_code`, then confirm with `{"mfa_token", "code"}`. The confirm response signs in and has `recovery_codes` **once**. |
| `GET`, `POST /api/v1/auth/password-links/{token}` | Anyone with the link | Read an invite or reset link (`purpose`, `email`, `username`, `expires_at`), then use it with `{"password"}`. Answers like the login (`step`). `410` when used or expired. |
| `GET /api/v1/me` | Signed in | Your user, teams and permissions, and the server version. |
| `POST /api/v1/auth/logout` | Signed in | End the current session. |
| `PUT /api/v1/me/password` | Local users | Change your password. |
| `GET /api/v1/me/security` | Signed in | Your two-factor status, recovery codes left, linked SSO sign-ins and the providers you can link. |
| `POST /api/v1/me/mfa/setup`; `POST /api/v1/me/mfa/confirm` | Local users | Start two-factor setup, then confirm with `{"code"}`; the response has `recovery_codes` **once**. |
| `POST /api/v1/me/mfa/disable`; `POST /api/v1/me/mfa/recovery-codes` | Local users with two-factor | Turn it off (not when your role requires it) or replace the recovery codes. Body: `{"password", "code"}`. |
| `POST /api/v1/me/identities/link` | Signed in (browser session) | `{"provider", "password", "code"}` → `{"redirect"}`: sign in to the provider there to link it. |
| `DELETE /api/v1/me/identities/{provider}` | Signed in | Unlink an SSO sign-in (you must keep at least one way to sign in). |
| `GET /api/v1/roles` | Signed in | The built-in roles with their permissions, plus `admin_registration`. |
| `GET /api/v1/me/tokens` | Signed in | Your API tokens. |
| `POST /api/v1/me/tokens` | Signed in | Create a token: `{"name": "CI", "expires_in_days": 90}` (0 = never). The response has `plaintext` **once**. |
| `DELETE /api/v1/me/tokens/{id}` | Signed in | Revoke a token. |

### Services and sources

| Method and path | Who | What it does |
|---|---|---|
| `GET /api/v1/services` | Viewer | List services. Filters: `q`, `label=key=value` (repeatable), `group=key=value` (services with a source labelled `key=value`; `key=` for sources without the key). |
| `GET /api/v1/services/groups` | Viewer | Count services per label value for the grouped catalog: `by=product`, optional `then=env`, plus the list filters. `by=avalok.io/product` groups by product (value = product name, `""` = no product). |
| `POST /api/v1/services` | Editor | Create a service. |
| `GET`, `PATCH`, `DELETE /api/v1/services/{id}` | Viewer / Editor / Editor | Read, change or delete a service. |
| `GET /api/v1/labels` | Signed in | Known label keys, for filters. |
| `GET /api/v1/sources` | Viewer | List sources. Filters: `q` (source or service name), `service_id`, `connection_id`, `agent_id`, `kind`, `health`, `browsable=true`, `label=`, `product=<id>` (members of a product). `sort=service` groups by service name (sources without a service last), then name. |
| `POST /api/v1/sources` | Editor | Create a source: `name`, `kind`, `service_id`, `connection_id` or `agent_id`, `config`, `labels`. |
| `GET`, `PATCH`, `DELETE /api/v1/sources/{id}` | Viewer / Editor / Editor | Read, change or delete a source. |
| `POST /api/v1/sources/{id}/check` | Viewer | Check that the source works now. |

`GET /api/v1/services` also takes `product=<id>` (services with a source in the product; `source_count` then counts only those) and `group=avalok.io/product=<name>`.

### Products

| Method and path | Who | What it does |
|---|---|---|
| `GET /api/v1/products` | Signed in | Products you can see (a visible source, you own it, one of your teams owns it, or you're one of its viewers), with `stats` over the sources you can see: `sources`, `services`, `kinds`, `health`. Filter: `q`. |
| `POST /api/v1/products` | Admin | Create a product: `name`, optional `display_name`, `description`, `labels`, `owner_teams` (team ids), `owner_users` (Product Owner user ids), `viewer_users` (user ids), `rules`. |
| `GET /api/v1/products/{id}` | Viewer of a member, or owner | A product with its `rules` (each with `matches` and `target_name`), `stats` and `can_edit`. |
| `PATCH /api/v1/products/{id}` | Admin or Product Owner of it | Change fields and replace `rules`. Product Owners can change `viewer_users`; only admins rename or change `owner_teams` and `owner_users`; owners can only add rules covering sources they're editors of, and no `labels` rules. Supports `If-Match`. |
| `DELETE /api/v1/products/{id}` | Admin | Delete a product and the policies that grant access through it. Sources are untouched. |
| `POST /api/v1/products/preview` | Signed in | `{"rules": [...]}` → `{count, sample}` of the sources you can see that the rules match. |

A rule is `{"kind": ..., ...}`, one of:

| `kind` | Fields | Matches |
|---|---|---|
| `namespace` | `connection_id` or `agent_id`, `namespace` | Workloads in that namespace of that cluster |
| `connection` | `connection_id` | Every source of the connection |
| `agent` | `agent_id` | Every source of the agent |
| `service` | `service_id` | Every source of the service |
| `source` | `source_id` | One source |
| `labels` | `selector` (not empty) | Sources whose effective labels match |

All kinds take an optional `note`.

Source kinds: `k8s-workload`, `object-prefix`, `file`, `journald`, `docker`, `containerd`, `iis`, `eventlog`.

### Files

Only for sources with files (`object-prefix`, `file`, `iis`).

| Method and path | Who | What it does |
|---|---|---|
| `GET /api/v1/sources/{id}/files?path=&cursor=&limit=` | Viewer | List files and folders under `path`. |
| `GET /api/v1/sources/{id}/files/read?path=&offset=&lines=` | Viewer | Read a page of lines. `offset` is a byte position (`-1` = the end); `lines` defaults to 500, max 5,000. Opening a file is audited. |
| `GET /api/v1/sources/{id}/files/download?path=` | Operator | Download the file. Audited. |
| `POST /api/v1/sources/{id}/files/search` | Operator | Search: `{"path": "...", "pattern": "timeout", "regex": false, "max_hits": 500}`. |

### Connections and agents

| Method and path | Who | What it does |
|---|---|---|
| `GET /api/v1/connection-kinds` | Signed in | The connection types and their fields. |
| `GET /api/v1/connections` | Signed in | List connections (no secrets). |
| `POST /api/v1/connections` | Admin | Create a connection. |
| `POST /api/v1/connections/test` | Admin | Test settings before saving. |
| `GET`, `PATCH`, `DELETE /api/v1/connections/{id}` | Signed in / Admin / Admin | Read, change or delete. Delete fails with `in_use` while sources use it. |
| `POST /api/v1/connections/{id}/test` | Admin | Run the step-by-step test. |
| `GET /api/v1/connections/{id}/explore` | Signed in | Browse namespaces, workloads, buckets and so on, to pick sources. |
| `POST /api/v1/connections/{id}/import` | Signed in, Editor on the target service | Create sources from explored items. |
| `GET /api/v1/agents`, `GET /api/v1/agents/{id}` | Signed in | List and read agents. |
| `PATCH`, `DELETE /api/v1/agents/{id}` | Admin | Rename or relabel, or delete. |
| `POST /api/v1/agents/{id}/revoke` | Admin | Revoke the agent's secret. It disconnects and can't reconnect. |
| `GET /api/v1/agents/{id}/explore` | Signed in | Browse what the agent's allow-list permits: files, journald units, containers, IIS sites and Event Log channels, or namespaces and workloads in cluster mode. |
| `POST /api/v1/agents/{id}/import` | Signed in, Editor on the target service | Create sources from explored items, read through this agent. |
| `GET`, `POST /api/v1/enrollment-tokens` | Admin | List or create enrollment tokens (`ave_...`). |
| `DELETE /api/v1/enrollment-tokens/{id}` | Admin | Delete a token. Agents already enrolled are not affected. |

### Administration

Admins can call all of these. **Auditors** can call the reads (`GET`, and the access preview); everything that changes something is admin-only. **Product Owners** can only use `GET /api/v1/users/lookup`.

| Method and path | What it does |
|---|---|
| `GET /api/v1/users` | List users. Filters: `q`, `role`, `kind` (`password`, `sso`, `password_only` or `sso_only`), `status` (`pending` or `locked`), `disabled`. |
| `POST /api/v1/users` | Add a local user: `email`, `name`, `role`, `teams`, `products` (ids or names), `mode` (`invite` or `password`). The response has `invite_url` or `password` **once**. |
| `POST /api/v1/users/bulk` | Add up to 500 users: `{"users": [...], "mode"}`. Each row reports its result. |
| `GET /api/v1/users/lookup?q=` | Search people by name or email (for pickers); up to 20, with their role. |
| `GET`, `PATCH`, `DELETE /api/v1/users/{id}` | Read a user (with teams, products and SSO sign-ins), change `role`, `disabled`, `team_ids`, and for local users `name` and `email`, or delete them. |
| `POST`, `DELETE /api/v1/users/{id}/invite` | Issue a new invite link (the old one stops working), or revoke it. |
| `POST /api/v1/users/{id}/reset-password` | `{"mode": "link"}` (24-hour link) or `{"mode": "temporary"}` (signs them out; must change at next sign-in). |
| `POST`, `DELETE /api/v1/users/{id}/password` | Give an SSO user a password: `{"mode": "invite"}` or `{"mode": "temporary"}`, optional `username` (default: their email); the response has `invite_url` or `password` **once**. `DELETE` removes the password from someone who also has SSO. |
| `POST /api/v1/users/{id}/unlock` | Clear a sign-in lockout. |
| `DELETE /api/v1/users/{id}/mfa` | Turn off two-factor (lost device) and end their sessions. |
| `POST /api/v1/users/{id}/identities` | Add an SSO sign-in: `{"provider", "subject"}` links now; `{"provider", "email"}` links at that email's next sign-in. |
| `DELETE /api/v1/users/{id}/identities/{provider}` | Unlink an SSO sign-in. |
| `DELETE /api/v1/users/{id}/identity-claims/{provider}` | Cancel a waiting sign-in added by email. |
| `GET /api/v1/users/sign-in-summary` | Count enabled users with `password_only`, `sso_only` and `both`. With `?without=p1,p2`, also `only_through`: people who'd have no way in without those providers. |
| `GET /api/v1/users/{id}/access` | What a user can see, and why. |
| `GET /api/v1/users/{id}/sessions`; `DELETE /api/v1/sessions/{id}` | List and end sessions. |
| `GET`, `POST /api/v1/teams`; `GET`, `PUT`, `DELETE /api/v1/teams/{id}` | Teams, their group mappings and policies. `members` are user ids of existing users. `POST /api/v1/teams/{id}/add-group-members` adds everyone in the team's IdP groups as direct members and returns `added` and the `team`. A policy has a `selector`, or a `product_id` to grant its role on every source of a product (reads add `product_name`). |
| `POST /api/v1/access/preview` | Preview the effect of a policy before saving. |
| `GET`, `POST /api/v1/auth-providers`; `GET`, `PATCH`, `DELETE /api/v1/auth-providers/{id}`; `POST .../{id}/test` | SSO providers. |
| `GET /api/v1/audit` | Audit events. Filters: `action`, `actor`, `target_id`, `outcome`, `q`. |
| `GET /api/v1/audit/export?format=csv` | Export the audit log (`csv` or `jsonl`). The export itself is audited. |
| `GET`, `PUT /api/v1/settings` | Runtime settings (session lifetime, idle timeout, default tail lines and so on). |
| `GET`, `PUT /api/v1/settings/security` | `admin_registration` (`blocked` or `allowed`), `require_mfa_roles`, `link_by_email`. |
| `GET /api/v1/diagnostics` | The checks from **Admin → Diagnostics**. |
| `GET /api/v1/diagnostics/bundle` | A redacted support bundle (ZIP). Admin only. See [Support bundle]({{< relref "/docs/troubleshooting/support-bundle" >}}). |
| `GET /api/v1/export` | Export connections, services and sources as JSON. Secrets are not exported. Admin only. |

### Agent and sign-in endpoints

These are used by agents and identity providers, not by scripts: `/agent/install.sh`, `/agent/install.ps1`, `/agent/v1/enroll`, `/agent/v1/connect`, and `/auth/sso/{provider}/login`, `/callback`, `/acs`, `/metadata`.

## Examples

Create a service and an S3 source in it:

```bash
H=(-H "Authorization: Bearer $AVALOK_TOKEN" -H "Content-Type: application/json")

svc=$(curl -fsS "${H[@]}" -X POST "$AVALOK_URL/api/v1/services" \
  -d '{"name": "checkout", "labels": {"env": "prod", "team": "payments"}}' | jq -r .id)

curl -fsS "${H[@]}" -X POST "$AVALOK_URL/api/v1/sources" -d @- <<EOF
{
  "name": "checkout ALB logs",
  "kind": "object-prefix",
  "service_id": "$svc",
  "connection_id": "<connection id>",
  "config": { "bucket": "my-log-bucket", "prefix": "alb/checkout/" }
}
EOF
```

List recent failed sign-ins:

```bash
curl -fsS -H "Authorization: Bearer $AVALOK_TOKEN" \
  "$AVALOK_URL/api/v1/audit?action=auth.login_failed&limit=500" | jq '.items[]'
```

{{% alert context="info" %}}
The exact `config` fields per source kind are the ones the UI shows on the source form. The easiest way to find them is to create one source in the UI and read it back with `GET /api/v1/sources/{id}`.
{{% /alert %}}
