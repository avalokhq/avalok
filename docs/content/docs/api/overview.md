---
weight: 1005
title: "API overview"
description: "Get a token, make your first call, and learn the rules every endpoint follows."
icon: "api"
---

# API overview

Everything the web UI does goes through a public, versioned API. You can use the same API from scripts and CI.

| Page | What it covers |
|---|---|
| [REST API]({{< relref "/docs/api/rest" >}}) | Authentication, errors, paging, and every endpoint. |
| [Live tail WebSocket]({{< relref "/docs/api/websocket" >}}) | Streaming lines from one or more sources over one connection. |

## Quick start

1. Create an API token: your avatar → **API tokens** → **Create token**. Copy it; it is shown once. See [API tokens]({{< relref "/docs/authentication/api-tokens" >}}).
2. Call the API with the token in the `Authorization` header:

   ```bash
   export AVALOK_URL=https://avalok.example.com
   export AVALOK_TOKEN=avk_...

   curl -fsS -H "Authorization: Bearer $AVALOK_TOKEN" "$AVALOK_URL/api/v1/me"
   ```

3. List the sources you can see:

   ```bash
   curl -fsS -H "Authorization: Bearer $AVALOK_TOKEN" "$AVALOK_URL/api/v1/sources?limit=100"
   ```

{{% alert context="info" %}}
A token acts **as you**. It can do exactly what your account type and access grants allow, nothing more. For automation, create a dedicated user, give it viewer access to only the products it needs, and create the token as that user.
{{% /alert %}}

## Basics

| Topic | Rule |
|---|---|
| Base path | `/api/v1`. Breaking changes would get a new version. |
| Format | JSON in and out (`Content-Type: application/json`). Request bodies are limited to 4 MB. |
| Errors | `application/problem+json` with a stable `code` and a human `detail` and `hint`. |
| Secrets | Write-only. You can set a connection secret, but the API never returns it. |
| Rate limit | 600 requests per minute per user by default (`limits.requests_per_minute`). Over the limit you get `429` with `Retry-After`. |
