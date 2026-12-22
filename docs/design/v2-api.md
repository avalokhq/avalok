# Avalok v2 API contract

This is the contract between the server (`internal/api`), the web UI (`web/`) and the mock server (`web/mock/`). JSON field names match the Go types in `internal/model`, `internal/connector` and `internal/agentproto`. If this document and the Go types disagree, the Go types win.

## Conventions

- **Base path:** `/api/v1`. All bodies are JSON (`application/json`) unless noted otherwise.
- **Auth:** a session cookie `__Host-avalok_session` set by login (named `avalok_session` when served over plain http). Automation sends `Authorization: Bearer avk_<token>` instead.
- **CSRF:** mutating requests (POST/PUT/PATCH/DELETE) that use a cookie must send `Origin` (or `Referer`) matching the public URL, plus the header `X-Avalok-Request: 1`. Browsers send `Origin` automatically. The UI's fetch wrapper always adds the header.
- **Errors:** RFC 9457 `application/problem+json`:
  ```json
  { "type": "about:blank", "title": "Bad Request", "status": 422,
    "detail": "Region is required",
    "hint": "Pick the AWS region where the bucket lives, e.g. eu-west-1.",
    "code": "validation_failed",
    "field_errors": { "region": "Region is required" } }
  ```
  Codes: `unauthenticated` (401), `forbidden` (403), `not_found` (404), `conflict` (409, includes `in_use` with `details.used_by`), `validation_failed` (422), `rate_limited` (429, plus a `Retry-After` header), `upstream_error` (502, the source failed), `unavailable` (503).
- **Pagination:** list endpoints take `?limit=` (default 50, max 500) and `?cursor=`, and return `{ "items": [], "next_cursor": "...", "total": 123 }`. `total` may be an estimate above 10,000.
- **Concurrency:** single-object GETs return an `ETag`. PATCH/PUT may send `If-Match`; on a mismatch the server returns 412.
- **Times:** RFC 3339 UTC.
- **Secrets:** write-only. Send them in `secret: { key: value }`; responses list only `secret_keys`. To keep an existing secret, omit its key. To clear it, send `""`.

## Public endpoints (no auth)

| Method | Path | Response |
|---|---|---|
| GET | `/healthz` | `200 ok` when the process is up (for compose/podman healthchecks) |
| GET | `/api/v1/version` | `{ "version": "2.0.0", "commit": "abc", "built_at": "..." }` |
| GET | `/api/v1/auth/options` | `{ "local": true, "providers": [{ "id": "okta", "kind": "oidc", "display_name": "Okta" }], "banner": "optional login banner" }` |
| POST | `/api/v1/auth/local/login` | Body `{ "username": "<username or email>", "password": "..." }` → `200 { "step": "", "user": User }` and sets the cookie, or `{ "step": "mfa" | "mfa_setup", "mfa_token" }` for the second factor (`/auth/local/mfa`, `/auth/local/mfa-setup[/confirm]`). Answers `401` on bad credentials and `429` when locked out. |
| GET | `/auth/sso/{providerID}/login?return_to=/path` | 302 to the IdP |
| GET | `/auth/sso/{providerID}/callback` | OIDC callback → 302 to `return_to` |
| POST | `/auth/sso/{providerID}/acs` | SAML assertion consumer → 302 |
| GET | `/auth/sso/{providerID}/metadata` | SAML SP metadata XML |
| GET | `/agent/install.sh`, `/agent/install.ps1` | Agent install scripts, pre-filled with this server's public URL |
| POST | `/agent/v1/enroll` | See `internal/agentproto` |
| GET | `/agent/v1/connect` | Agent WebSocket (agent secret auth) |

SSO failures redirect to `/login?error=<code>&message=<text>`. Codes: `sso_failed`, `no_access` (the user was created but no team matched), `disabled`, `state_mismatch`.

## Session

| Method | Path | Notes |
|---|---|---|
| GET | `/api/v1/me` | `{ "user": User, "teams": [{id,name,role}], "permissions": Permissions }` |
| POST | `/api/v1/auth/logout` | 204 |
| PUT | `/api/v1/me/password` | Local users only. Body `{ "current": "...", "new": "..." }` |
| GET | `/api/v1/me/tokens` | Lists the user's `APIToken`s |
| POST | `/api/v1/me/tokens` | Body `{ "name", "expires_in_days" }` → `{ "token": APIToken, "plaintext": "avk_..." }`. The plaintext is shown once. |
| DELETE | `/api/v1/me/tokens/{id}` | 204 |

The `Permissions` object:

```json
{
  "admin": false,
  "can_create_services": true,
  "can_create_sources": true,
  "max_role": "editor"
}
```

- `can_create_*` is true for admins, and for anyone with an editor policy.
- `max_role` is the highest role the user has on any source.

## Catalog

### Services

| Method | Path | Notes |
|---|---|---|
| GET | `/api/v1/services` | `?q=` (fuzzy name or label search), `?label=k=v` (repeatable, ANDed), `?health=ok\|degraded\|down\|unknown`, `?origin=`, `?sort=name\|health\|updated`, `?group=k=v` (repeatable; services with a visible source labelled `k=v`, or `k=` for sources without `k`). Returns `Page<Service>`, with only services that have at least one visible source (all services for admins). |
| GET | `/api/v1/services/groups` | `?by=<label key>` (required), `?then=<label key>`, plus the list filters above. Counts services per value of `by` (and of `then` inside each), using the labels of their visible sources: `{ "by", "then", "groups": [{ "value", "count", "children"?: [{ "value", "count" }] }] }`. A service with sources in several values is counted in each; `""` is the "no value" group. At most 500 groups and 200 children each. `by=avalok.io/product` groups by product (value = product name; `then` can't be product). Both list and groups take `?product=<id>` and `?group=avalok.io/product=<name>`. |
| POST | `/api/v1/services` | `{ name, display_name?, description?, labels? }`. Requires admin or an editor policy whose selector matches the labels. |
| GET | `/api/v1/services/{id}` | Service |
| PATCH | `/api/v1/services/{id}` | Partial update |
| DELETE | `/api/v1/services/{id}` | `?cascade=true` also deletes the service's sources. Without it, sources are detached. |
| GET | `/api/v1/labels` | `{ "keys": { "env": ["prod","staging"], "team": ["payments"] } }`, built from visible sources, for filter chips |

### Sources

| Method | Path | Notes |
|---|---|---|
| GET | `/api/v1/sources` | `?q=` (source or service name), `?product=<id>` (product members), `?service_id=`, `?connection_id=`, `?agent_id=`, `?kind=`, `?label=k=v`, `?health=`, `?browsable=true`, `?sort=name\|service` (`service`: grouped by service name, sources without a service last). Returns `Page<Source>` filtered by access; each item has `access`. |
| POST | `/api/v1/sources` | `{ name, kind, service_id?, connection_id? \| agent_id?, config, labels? }`. Validated by the connector schema; returns 422 with `field_errors`. |
| GET | `/api/v1/sources/{id}` | Source |
| PATCH | `/api/v1/sources/{id}` | Discovered sources only allow changes to `labels` and `service_id`. |
| DELETE | `/api/v1/sources/{id}` | A discovered source comes back on the next discovery unless its workload loses the annotation. |
| POST | `/api/v1/sources/{id}/check` | Forces a health check now → `Status` |

### Products

A product is a named container of sources from anywhere. Membership is computed from **rules** at query time; each rule compiles to a label selector over effective labels (stable `avalok.io/{source,connection,agent,service}-id` labels, plus `avalok.io/namespace`), so SQL filtering and authz use the same matcher. A source can be in many products; a product without usable rules has no members.

| Method | Path | Notes |
|---|---|---|
| GET | `/api/v1/products` | `?q=`. `{ items: Product[], total }` with `stats { sources, services, kinds, health }` over visible sources; rules omitted. Admins see all; others see products with a visible member or owned by one of their teams. |
| POST | `/api/v1/products` | Admin. `{ name, display_name?, description?, labels?, owner_teams?, rules? }` |
| GET | `/api/v1/products/{id}` | Product with `rules` (`matches`, `target_name`; names hidden from non-admins when they can't see the target), `stats`, `can_edit`. 404 when not visible. |
| PATCH | `/api/v1/products/{id}` | Admin or Product Owner of it (`owner_users`, or a Product Owner in `owner_teams`). `rules` replaces all rules. Rename, `owner_teams` and `owner_users`: admin only; owners may change `viewer_users`. Owners: new rules must not match any source they aren't editor of (`CountOutside`), and `labels` rules are admin only. `If-Match` supported. Clears the subject cache (product policies). |
| DELETE | `/api/v1/products/{id}` | Admin. Cascades to rules and to access policies with this `product_id`. |
| POST | `/api/v1/products/preview` | `{ rules }` → `{ count, sample }` over the caller's visible sources. |

Rules: `namespace` (`connection_id` xor `agent_id`, `namespace`), `connection`, `agent`, `service`, `source` (the id), `labels` (non-empty `selector`); optional `note`. Rule FKs cascade when the target is deleted.

Policies: `access_policies.product_id` (nullable FK, `ON DELETE CASCADE`). `GrantsFor` expands a product policy into one grant per compiled rule; `POST /access/preview` accepts `{ product_id }`.

### Files (browsable sources: `object-prefix`, `file`, `iis`)

| Method | Path | Notes |
|---|---|---|
| GET | `/api/v1/sources/{id}/files?path=&cursor=&limit=` | Returns `connector.FileList`. Needs viewer. |
| GET | `/api/v1/sources/{id}/files/read?path=&offset=&lines=` | Returns `connector.FilePage`. `offset=-1` reads the last `lines` lines. `lines` defaults to 500, max 5000. Needs viewer; audited as `file.read`. |
| GET | `/api/v1/sources/{id}/files/download?path=` | Streams the raw bytes with `Content-Disposition: attachment`. Needs operator; audited. The UI uses a plain `<a href download>`: the same-origin cookie authenticates it, so no tickets are needed. |
| POST | `/api/v1/sources/{id}/files/search` | Body `connector.SearchRequest`. Returns `connector.SearchResult`. Needs operator; audited. |

## Connections and agents (fleet)

| Method | Path | Notes |
|---|---|---|
| GET | `/api/v1/connection-kinds` | `[connector.KindSchema]`. The UI renders every form from this, including the per-field `help` text. |
| GET | `/api/v1/connections` | `Page<Connection>` (admin, or editor for read-only listing) |
| POST | `/api/v1/connections` | `{ name, kind, description?, config, secret?, labels? }` (admin) |
| GET/PATCH/DELETE | `/api/v1/connections/{id}` | DELETE returns 409 `in_use` while sources reference the connection, unless `?cascade=true` |
| POST | `/api/v1/connections/test` | Unsaved `{ kind, config, secret }` → `{ "steps": [TestStep] }` |
| POST | `/api/v1/connections/{id}/test` | Saved connection; body may override config or secret |
| GET | `/api/v1/connections/{id}/explore?path=` | `[connector.ExploreItem]` (admin/editor). The UI's "Add sources" picker walks this. |
| POST | `/api/v1/connections/{id}/import` | Body `{ "items": [ExploreItem.suggested...], "service_id"?: "...", "create_services": true }` → `{ "created": n, "skipped": n }` |
| GET | `/api/v1/agents` | `Page<Agent>`. Filters: `?q=`, `?connected=true\|false`, `?label=`. Needs admin, or any policy match on the agent's sources. |
| GET/PATCH/DELETE | `/api/v1/agents/{id}` | PATCH `{ name?, labels? }` |
| POST | `/api/v1/agents/{id}/revoke` | Revokes the agent and disconnects it immediately |
| GET | `/api/v1/agents/{id}/explore?path=` | `[connector.ExploreItem]`. The agent answers from its local allow-list. Cluster mode: namespaces, then workloads. VM mode: `""` lists categories (`files`, `journald`, `docker`, `containerd`, `iis`, `eventlog`, whichever are allowed on that OS), then `files:<dir>`, `containerd:<namespace>` and so on. Returns 503 while the agent is offline. |
| POST | `/api/v1/agents/{id}/import` | Same body and response as the connection import; the sources read through this agent. |
| GET | `/api/v1/enrollment-tokens` | Admin |
| POST | `/api/v1/enrollment-tokens` | `{ name, labels?, max_uses?, expires_in_hours? }` → `{ "token": EnrollmentToken, "plaintext": "ave_...", "install": { "linux": "curl ... \| sudo sh -s -- --token ave_...", "windows": "powershell one-liner", "helm": "helm install ... --set token=...", "docker": "docker run ..." } }` |
| DELETE | `/api/v1/enrollment-tokens/{id}` | 204 |

## Live tail WebSocket: `GET /api/v1/stream`

One socket per browser tab carries many subscriptions. Frames are JSON text messages. The server pings every 20s. A client that has sent nothing (not even a pong) for 60s is dropped.

### Client to server

```jsonc
{ "op": "subscribe", "sub": "p1", "source_id": "src_123",
  "mode": "tail",          // "tail" = recent history then follow; "live" = new lines only
  "history": 500,          // lines of history in tail mode (max 5000)
  "path": "",              // browsable sources: tail one specific file/object
  "resume_from": 0 }       // after a reconnect: last seq received + 1
{ "op": "unsubscribe", "sub": "p1" }
{ "op": "ping" }
```

### Server to client

```jsonc
{ "type": "subscribed", "sub": "p1", "source": { "id": "...", "name": "...", "kind": "..." } }
{ "type": "lines", "sub": "p1", "seq": 1042, "lines": [ { "t": "2026-...", "i": "api-7f9/app", "s": "stdout", "m": "text" } ] }
//   seq is the sequence number of the first line in the batch; lines are consecutive.
{ "type": "history_end", "sub": "p1" }
{ "type": "skipped", "sub": "p1", "count": 1200, "reason": "too_far_behind" | "resume_gap" }
//   reason "too_far_behind": the viewer read more slowly than the source wrote, for longer than
//   the hub's buffer covers; the lines in between left the buffer before it got to them.
//   reason "resume_gap": resume_from is older than the hub's buffer; lines in between are lost.
//   count 0 = unknown (the upstream moved to another hub, which numbers lines afresh).
{ "type": "status", "sub": "p1", "state": "connecting" | "live" | "reconnecting" | "error", "message": "pod api-7f9 restarted" }
{ "type": "error", "sub": "p1", "code": "forbidden" | "not_found" | "limit" | "upstream_error", "message": "..." }
{ "type": "closed", "sub": "p1", "reason": "access_revoked" | "source_deleted" | "unsubscribed" }
{ "type": "reconnect", "after_ms": 1500 }  // the server is draining; reconnect and resume each sub
{ "type": "pong" }
```

Access is re-checked every 30s and whenever policies change. Revoked subscriptions receive `closed` with `access_revoked`.

## Administration (admin; reads also for auditors via `authz` permissions)

| Method | Path | Notes |
|---|---|---|
| GET | `/api/v1/users` | `?q=`, `?disabled=`, `?role=`, `?kind=password\|sso\|password_only\|sso_only`, `?status=pending\|locked`. Returns `Page<User>` |
| POST | `/api/v1/users`, `/api/v1/users/bulk` | Create local users (invite link or temporary password). See docs/content/docs/api/rest.md for invites, resets, unlock, 2FA reset and identities. |
| PATCH | `/api/v1/users/{id}` | `{ role?, disabled?, team_ids?, name?, email? }`. Promotion to admin is checked against `settings/security.admin_registration`. |
| DELETE | `/api/v1/users/{id}` | |
| POST/DELETE | `/api/v1/users/{id}/password` | Give an SSO user a password (`{ mode: invite\|temporary, username? }`) or remove it from someone who also has SSO |
| POST | `/api/v1/users/{id}/identities` | `{ provider, subject }` links now; `{ provider, email }` stores an identity claim, consumed at that email's next sign-in |
| DELETE | `/api/v1/users/{id}/identity-claims/{provider}` | Cancel a pending claim |
| GET | `/api/v1/users/sign-in-summary` | `{ password_only, sso_only, both, only_through? }`; `?without=p1,p2` fills `only_through` (lockout warnings) |
| GET | `/api/v1/users/{id}/access` | `{ "teams": [...], "policies": [...], "source_count": n, "sample": [Source] }` |
| GET | `/api/v1/users/{id}/sessions` | `[Session]` |
| DELETE | `/api/v1/sessions/{id}` | Signs out that session |
| GET/POST | `/api/v1/teams` | Team, with policies embedded |
| GET/PUT/DELETE | `/api/v1/teams/{id}` | PUT replaces the team, including its policies |
| POST | `/api/v1/teams/{id}/add-group-members` | Copies the members of the team's IdP groups into `members`. `{ "added": n, "team": Team }` |
| POST | `/api/v1/access/preview` | `{ "selector": Selector }` → `{ "count": n, "sample": [Source] }`, so the UI can show "this policy matches 42 sources" |
| GET/POST | `/api/v1/auth-providers` | `AuthProvider` (OIDC/SAML). Providers with `managed: true` are read-only. |
| GET/PATCH/DELETE | `/api/v1/auth-providers/{id}` | |
| POST | `/api/v1/auth-providers/{id}/test` | `{ "steps": [TestStep] }` (discovery or metadata fetch, certificate validity) |
| GET | `/api/v1/audit` | `?actor=`, `?action=` (prefix match, e.g. `file.`), `?target_id=`, `?outcome=`, `?from=`, `?to=`. Returns `Page<AuditEvent>`, newest first |
| GET | `/api/v1/audit/export` | `?format=csv\|jsonl`, same filters, streamed |
| GET/PUT | `/api/v1/settings` | See the settings object below |
| GET | `/api/v1/diagnostics` | See the diagnostics object below |
| GET | `/api/v1/diagnostics/bundle` | A zip of redacted config, diagnostics, recent logs, hub stats and version info. Audited. |
| GET | `/api/v1/export` | YAML of connections (without secrets), services, sources and teams |

The settings object:

```json
{
  "org_name": "Acme",
  "login_banner": "",
  "default_tail_lines": 500,
  "session_ttl_hours": 12,
  "idle_timeout_minutes": 120,
  "local_login_enabled": true
}
```

The diagnostics object:

```json
{
  "version": "2.0.0",
  "role": "all",
  "uptime_seconds": 123,
  "checks": [
    { "name": "Database", "ok": true, "message": "PostgreSQL 17.2, 23 ms", "hint": "" },
    { "name": "Migrations", "ok": true, "message": "version 7" },
    { "name": "Broker", "ok": true, "message": "memory" },
    { "name": "Encryption key", "ok": true, "message": "set" },
    { "name": "Public URL", "ok": false, "message": "not set", "hint": "Set AVALOK_PUBLIC_URL so SSO redirects and agent install commands work." },
    { "name": "SSO", "ok": true, "message": "2 providers" },
    { "name": "Kubernetes in-cluster access", "ok": true, "message": "service account can list pods in 12 namespaces" }
  ],
  "hubs": [
    { "id": "avalok-hub-0", "addr": "10.0.0.4:9090", "upstreams": 31, "subscribers": 120, "agents": 14, "last_heartbeat": "..." }
  ],
  "stats": { "users": 87, "services": 1040, "sources": 2210, "agents": 40, "connections": 6 }
}
```

## Mock server

`web/mock/` (gitignored) implements this contract in memory for UI development:

```bash
cd web && npx vite --config mock/vite.config.ts
```

- Streams are simulated with timers.
- Logging in as admin uses any password.
