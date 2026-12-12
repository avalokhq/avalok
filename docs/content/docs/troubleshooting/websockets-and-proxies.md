---
weight: 970
title: "WebSockets and Proxies"
description: "Make live tail work behind nginx, ingress-nginx, AWS ALB, Azure Application Gateway, Traefik, Caddy, HAProxy and Cloudflare."
icon: "swap_horiz"
---

# WebSockets and proxies

Live tail uses **one WebSocket per browser tab** (`/api/v1/stream`), and agents use one each (`/agent/v1/connect`). Every proxy between the browser and Avalok must:

1. pass the WebSocket **upgrade** (`Upgrade` and `Connection` headers, HTTP/1.1);
2. allow **long-lived** connections, with an idle timeout well above 60 seconds;
3. **not buffer** responses.

The server pings every 20 seconds, and the browser reconnects and resumes by itself, so short interruptions don't lose lines. But a proxy that cuts every connection after 60 seconds causes a "Reconnecting" banner every minute.

## Symptoms

| Symptom | Likely cause |
|---|---|
| Live tail never starts; the browser console shows `WebSocket connection failed` or HTTP 400/426 | The proxy doesn't pass the upgrade. |
| "Reconnecting" every 30, 60 or 100 seconds | A proxy idle or read timeout. |
| Works on the office network, not over VPN (or the reverse) | A corporate proxy or firewall that blocks or inspects WebSockets. |
| Streams stall, then deliver everything at once | Response buffering, or a compression proxy. |
| `403` on the WebSocket, while the rest of the UI works | The public URL doesn't match the address in the browser, so the `Origin` check fails. See [Public URL]({{< relref "/docs/troubleshooting/installation" >}}#public-url). |
| Agents reconnect every few minutes with `no message from the hub for 60s` | The same idle timeout, on the agents' path. |

## ingress-nginx

The chart sets these annotations by default:

```yaml
ingress:
  annotations:
    nginx.ingress.kubernetes.io/proxy-read-timeout: "3600"
    nginx.ingress.kubernetes.io/proxy-send-timeout: "3600"
    nginx.ingress.kubernetes.io/proxy-body-size: 20m
```

If you set your own `ingress.annotations`, include the two timeouts again. ingress-nginx passes upgrades automatically.

## nginx (on a VM)

```nginx
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}

server {
    listen 443 ssl;
    server_name avalok.example.com;
    # ssl_certificate ...; ssl_certificate_key ...;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;
        proxy_buffering off;
        client_max_body_size 20m;
    }
}
```

## AWS Application Load Balancer

ALBs support WebSockets, but their idle timeout defaults to **60 seconds**. Raise it:

```yaml
ingress:
  className: alb
  annotations:
    alb.ingress.kubernetes.io/load-balancer-attributes: idle_timeout.timeout_seconds=3600
    alb.ingress.kubernetes.io/healthcheck-path: /healthz
```

The healthz path is on port 8080. For zero-downtime rollouts behind an ALB, also raise `preStopSleepSeconds`; see [High availability]({{< relref "/docs/operations/high-availability" >}}).

## Azure Application Gateway

```yaml
ingress:
  className: azure-application-gateway
  annotations:
    appgw.ingress.kubernetes.io/request-timeout: "3600"
    appgw.ingress.kubernetes.io/health-probe-path: /healthz
```

Application Gateway supports WebSockets on v2 SKUs without extra settings, apart from the timeout.

## Traefik

Traefik passes WebSockets by default. With the Kubernetes ingress provider, nothing extra is needed. On older Traefik versions with custom `respondingTimeouts`, keep `readTimeout` at `0` (no limit) for the entrypoint.

## Caddy

```text
avalok.example.com {
    reverse_proxy 127.0.0.1:8080 {
        flush_interval -1
    }
}
```

Caddy handles upgrades and TLS by itself.

## HAProxy

```text
defaults
    timeout client  1h
    timeout server  1h
    timeout tunnel  1h

backend avalok
    server avalok1 127.0.0.1:8080 check
```

`timeout tunnel` is the one that applies to WebSockets.

## Cloudflare

Turn on **Network → WebSockets** for the zone. Cloudflare's proxy closes idle connections after 100 seconds; Avalok's 20-second pings keep them active. If you use Cloudflare Access or Zero Trust in front of Avalok, make sure `/agent/*` is excluded or uses a service token, or the agents can't connect.

## Corporate proxies for agents

Agents connect out with a normal HTTPS request that upgrades to a WebSocket. Behind an explicit proxy:

- **Linux:** `HTTPS_PROXY=http://proxy:3128 curl ... | sudo -E sh` (the installer saves it to `/etc/avalok-agent/agent.env`), or set `proxy:` in `agent.yaml`.
- **Windows:** set `$env:HTTPS_PROXY` before running the installer.
- **Cluster agent:** `--set proxy=http://proxy:3128`.

A TLS-inspecting proxy re-signs certificates. Give the agent the proxy's CA (`tls.ca_file` / `tls.caSecret`), and make sure the proxy allows WebSockets to Avalok's host.

## Skipped lines

A **"skipped N lines"** marker in a live tail means lines were dropped on purpose:

| Reason | Meaning | Fix |
|---|---|---|
| The browser couldn't keep up | The source produced lines faster than your connection or browser could receive them. Avalok drops the oldest queued lines for **you only**, so other viewers and the source are not slowed down. | Add a **Filter** or **Levels** to reduce the volume, close other panes, or check your network. |
| The gap was too long after a reconnect | You were disconnected for longer than the hub's buffer covers (5,000 lines by default). | Normal after long disconnects (laptop sleep). Use **Files** for older lines where the source has files. |

Many skips for many people at once trigger the `AvalokWebSocketDrops` alert; see [Monitoring]({{< relref "/docs/operations/monitoring" >}}).

## Check the WebSocket from the command line

```bash
curl -i -N https://avalok.example.com/api/v1/stream \
  -H "Connection: Upgrade" -H "Upgrade: websocket" \
  -H "Sec-WebSocket-Version: 13" -H "Sec-WebSocket-Key: SGVsbG8sIHdvcmxkIQ==" \
  -H "Origin: https://avalok.example.com"
```

`401 Unauthorized` means the upgrade reached Avalok (you just aren't signed in). That's the result you want here. `400`, `404`, `426` or an HTML page from the proxy means the proxy doesn't forward the upgrade.
