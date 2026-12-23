---
weight: 1020
title: "Live Tail WebSocket"
description: "Stream log lines from many sources over one WebSocket: messages, resume after reconnect, limits and errors."
icon: "stream"
---

# Live tail WebSocket

One WebSocket carries any number of tails. Each tail is a **subscription** with an id you choose. The web UI opens one socket per browser tab, and one subscription per pane.

```text
GET /api/v1/stream    (WebSocket upgrade)
```

## Connect

Authenticate the upgrade request like any other API call: the session cookie (browser) or `Authorization: Bearer avk_...` (scripts). Browsers must connect from Avalok's own origin. Tokens are never accepted in the URL.

```bash
# websocat: https://github.com/vi/websocat
websocat -H "Authorization: Bearer $AVALOK_TOKEN" wss://avalok.example.com/api/v1/stream
```

Then send a subscribe message:

```json
{"op": "subscribe", "sub": "a", "source_id": "src_123", "mode": "tail", "history": 200}
```

All messages are JSON text frames.

## Client messages

| `op` | Fields | What it does |
|---|---|---|
| `subscribe` | `sub` (your id, 1 to 64 characters), `source_id`, `mode`, `history`, `path`, `resume_from` | Start a tail. Re-using a `sub` id replaces that subscription. |
| `unsubscribe` | `sub` | Stop a tail. You get `closed` with reason `unsubscribed`. |
| `ping` | | The server answers `pong`. Optional: the server pings you anyway. |

Subscribe fields:

| Field | Meaning |
|---|---|
| `mode` | `tail`: start with recent history, then follow. `live`: only new lines from now on. |
| `history` | How many recent lines to send first (`tail` mode). Default: the **Default tail lines** setting. Max 5,000. |
| `path` | For file-based sources, which file or object to follow. Empty = the newest. |
| `resume_from` | After a reconnect, the last `seq` you received. Avalok sends what you missed from its buffer. |

## Server messages

| `type` | Fields | Meaning |
|---|---|---|
| `subscribed` | `sub`, `source` (`id`, `name`, `kind`) | The subscription is active. |
| `lines` | `sub`, `seq`, `lines` | A batch of lines. `seq` grows with each batch; keep the last one for `resume_from`. |
| `history_end` | `sub` | All history lines are sent; what follows is live. |
| `skipped` | `sub`, `count`, `reason` | Lines you will not get, because they left the source's buffer (`hub.buffer_lines`) before you read them: `too_far_behind` (you read more slowly than the source writes, for longer than the buffer covers) or `resume_gap` (you were disconnected for longer than the buffer covers). A slow reader is otherwise never dropped from: the server waits for you and you get every line, just later. `count` is 0 when unknown (the stream moved to another hub). |
| `status` | `sub`, `state`, `message` | The source's state changed, for example a pod restart or "waiting for X to exist". |
| `error` | `sub`, `code`, `message` | The subscription failed. See [Errors](#errors). |
| `closed` | `sub`, `reason` | The subscription ended: `unsubscribed`, `access_revoked` or `source_deleted`. |
| `reconnect` | `after_ms` | The server is shutting down (for example during an upgrade). Reconnect after this delay and resume. |
| `pong` | | The answer to your `ping`. |

Each line in `lines`:

| Key | Meaning |
|---|---|
| `t` | Timestamp (RFC 3339), when the source provides one. |
| `i` | Instance: the pod, container, host or file the line came from. |
| `s` | Stream: `stdout`, `stderr`, or empty. |
| `m` | The line text. |

Example:

```json
{"type": "lines", "sub": "a", "seq": 42, "lines": [
  {"t": "2026-12-12T09:14:03.120Z", "i": "checkout-api-7d9f-x2k4", "s": "stdout", "m": "GET /cart 200 12ms"}
]}
```

## Errors

| `code` | Meaning | What to do |
|---|---|---|
| `not_found` | The source doesn't exist, or you can't see it. | Check the id and your access. |
| `forbidden` | None of your products includes this source. | Ask an admin. |
| `limit` | You watch too many streams at once (default 50 per user). | Unsubscribe from some. |
| `upstream_error` | The source couldn't be loaded. | Retry; check the source's health. |
| `bad_request` | The message is not valid JSON, has no `op`, or a bad `sub` id. | Fix the message. |

If the upgrade itself is refused, you get a normal HTTP error before the WebSocket starts: `401` (not signed in), `403` (wrong origin), or `429` with code `rate_limited` ("You have too many live-tail tabs open"; default 10 sockets per user).

## Keep-alive, limits and access

| Rule | Value |
|---|---|
| Server ping | Every 20 seconds (WebSocket ping frames; clients answer automatically). |
| Idle timeout | The server closes a socket that hasn't answered for 60 seconds. |
| Access re-check | Every 30 seconds. If you lose access to a source, its subscription ends with `closed` / `access_revoked`. If your session or token is revoked, or your user is deleted, the socket closes. |
| Message size from the client | 64 KB. |
| Sockets per user | 10 (`limits.websockets_per_user`). |
| Streams per user | 50 (`limits.streams_per_user`). |

Opening a stream is recorded in the [audit log]({{< relref "/docs/using/audit" >}}).

## Reconnect and resume

1. Keep the last `seq` per subscription.
2. When the socket closes (or you get `reconnect`), wait `after_ms` (or a short backoff with jitter), then reconnect.
3. Subscribe again with the same `source_id`, `mode: "live"` and `resume_from: <last seq>`.
4. If you were gone too long, you get `skipped` with reason `resume_gap` and continue from the oldest buffered line.

The hub keeps the last 5,000 lines (or 5 MB) per source while someone watches it; see `config.settings.hub` in [Helm values]({{< relref "/docs/configuration/helm-values" >}}).
