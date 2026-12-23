---
weight: 450
title: "API Tokens"
description: "Create personal API tokens for scripts and automation, use them with the REST API, and revoke them."
icon: "token"
---

# API Tokens

An API token lets a script call the Avalok API as you, without a browser. Tokens start with `avk_`.

{{% alert context="info" %}}
**What you'll need**

- An Avalok account (SSO or local).
- A place to keep the token safely, such as your CI system's secret store.
{{% /alert %}}

## How tokens behave

- A token acts **as you**, with exactly your permissions at the moment of each request. If you lose access to a product, the token loses it too. If your account is disabled or expires, the token stops working.
- **A password change revokes all your tokens.** That covers changing your own password, an admin setting a temporary password, using a reset or invite link, and resetting the local `admin` from the command line. Create new tokens afterwards.
- A token has a **name** (to remember what it's for) and an **expiry** in days.
- The token value is shown **once**, when you create it. Avalok stores only a hash, so nobody can show it again.
- Every action done with a token appears in the [audit log]({{< relref "/docs/using/audit" >}}) under your name, like any other action.
- Tokens don't need CSRF headers; they are not cookies.

## Create a token

1. Open your profile (top right) → **API tokens** → **New token**.
2. **Name:** what it's for, for example `ci-export-catalog`.
3. **Expires in:** a number of days, for example `90`. Shorter is safer.
4. Click **Create** and copy the `avk_...` value now.

If you signed in with a temporary password, change it first: until then you can't create tokens.

Or with the API, using an existing session or token:

```bash
curl -s -X POST https://avalok.example.com/api/v1/me/tokens \
  -H "Authorization: Bearer $AVALOK_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"name": "ci-export-catalog", "expires_in_days": 90}'
```

The response contains `"plaintext": "avk_..."`.

## Use a token

Send it in the `Authorization` header:

```bash
export AVALOK_TOKEN=avk_xxxxxxxxxxxxxxxxxxxxxxxx
curl -s -H "Authorization: Bearer $AVALOK_TOKEN" https://avalok.example.com/api/v1/me
```

Examples:

```bash
# List services labelled env=prod
curl -s -H "Authorization: Bearer $AVALOK_TOKEN" \
  "https://avalok.example.com/api/v1/services?label=env=prod&limit=100"

# Export the catalog as YAML (admins)
curl -s -H "Authorization: Bearer $AVALOK_TOKEN" \
  https://avalok.example.com/api/v1/export > avalok-catalog.yaml

# Export last week's audit log as JSON lines (admins)
curl -s -H "Authorization: Bearer $AVALOK_TOKEN" \
  "https://avalok.example.com/api/v1/audit/export?format=jsonl&from=2026-12-01T00:00:00Z" > audit.jsonl
```

The live-tail WebSocket accepts the same header, for clients that can set headers. See [WebSocket API]({{< relref "/docs/api/websocket" >}}).

## List and revoke tokens

Profile → **API tokens** lists your tokens with name, creation date, expiry and when each was last used. Click **Revoke** to delete one; it stops working immediately.

API: `GET /api/v1/me/tokens` and `DELETE /api/v1/me/tokens/{id}`.

## Good practice

- One token per script or pipeline, named after it, so you can revoke one without breaking the others.
- Use the shortest expiry that works, and rotate before it ends.
- Store tokens in a secret manager (GitHub Actions secrets, GitLab CI variables, Vault), never in git.
- For automation that should outlive a person, sign in as a dedicated SSO account (for example a service user in your IdP) that is a member of only the teams the automation needs, and create the token there.
- Rate limits apply to tokens like any user: `AVALOK_LIMITS_REQUESTS_PER_MINUTE` (default 600). Over the limit, the API answers `429` with a `Retry-After` header.
