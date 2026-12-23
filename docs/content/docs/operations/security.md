---
weight: 840
title: "Security"
description: "Hardening checklist, network policies, TLS, how credentials are protected, and rotating the encryption key."
icon: "shield"
---

# Security

Avalok holds credentials for your clusters, clouds and VMs, so treat it like any other privileged platform tool. This page explains what Avalok already does for you and what you should configure.

## Production checklist

| # | Do this | Why | How |
|---|---|---|---|
| 1 | Serve Avalok over **HTTPS** only. | Session cookies are marked `Secure` and use the `__Host-` prefix over HTTPS. | `ingress.tls.enabled: true`, or TLS on your reverse proxy. |
| 2 | Set the **public URL** exactly. | Sign-in redirects and cross-site request protection check it. | `publicUrl` / `AVALOK_PUBLIC_URL` |
| 3 | Turn on **SSO** and add your admins by group. | Central off-boarding and MFA. | [Authentication]({{< relref "/docs/authentication/overview" >}}) |
| 4 | Turn off **local sign-in** once SSO works, or require two-factor for every account type that has local users. | Fewer passwords to protect. It can be turned back on for recovery. | `auth.local: false` / `AVALOK_AUTH_LOCAL=false`, or **Admin → Settings → Security**. See [Local users and recovery]({{< relref "/docs/authentication/local-admin-and-recovery" >}}). |
| 5 | Give the **least access** needed. | Access is denied by default. Prefer `viewer` over `owner`, narrow selectors over **All products**, expiry dates for temporary access, and **Guest** accounts (no downloads, required expiry) for outsiders. Remember that access to a product gives every source in it, including shared ones. | [Access control]({{< relref "/docs/access-control" >}}) |
| 6 | Use **workload identity** instead of stored keys. | No long-lived secrets to leak or rotate. | IRSA / Pod Identity, Entra Workload ID, GKE Workload Identity |
| 7 | Give Avalok **read-only** access to sources. | Avalok never writes to your systems. | The permissions in each [source guide]({{< relref "/docs/sources/overview" >}}) |
| 8 | Prefer the **agent** to SSH and WinRM. | Outbound-only, with a local allow-list the server can't override. | [VM agent]({{< relref "/docs/sources/vm-agent" >}}) |
| 9 | Turn on **NetworkPolicies**. They are off by default. | Only your ingress reaches Avalok; only Avalok reaches the database. | `networkPolicy.enabled: true`. [Below](#network-policies) |
| 10 | **Back up the KEK** separately from the database. | Losing it means re-entering every credential. | [Backup and restore]({{< relref "/docs/operations/backup-and-restore" >}}) |
| 11 | Send the **audit log** to your SIEM. | Longer retention and alerting. | [Audit export]({{< relref "/docs/using/audit" >}}#export) |
| 12 | Set **trusted proxies**. | Real client IPs in the audit log and in the per-IP agent enrollment limit, and no spoofed `X-Forwarded-For`. `X-Forwarded-For` from anyone else is ignored. | `config.trustedProxies` / `AVALOK_SERVER_TRUSTED_PROXIES` |

## What Avalok does for you

| Area | Built in |
|---|---|
| **Credentials** | Encrypted at rest with envelope encryption: each secret has its own data key, protected by the KEK. Secrets are write-only in the API and UI. They are never returned, logged or included in exports or support bundles. |
| **Containers** | Distroless image, runs as UID 65532, read-only root filesystem, all capabilities dropped, seccomp `RuntimeDefault`. Compatible with the Pod Security Standard **restricted**. |
| **Sessions** | HttpOnly cookies, CSRF protection on every change (`Origin` check and the `X-Avalok-Request` header), idle and absolute timeouts, and sign-out of any session by an admin. After sign-in, Avalok only redirects to paths on its own site (no control characters or backslashes). SAML sign-in is bound to the browser that started it, which needs an https public URL; on plain http Avalok logs a warning. |
| **Web UI** | Served with `X-Content-Type-Options`, `Referrer-Policy`, `X-Frame-Options`, HSTS over HTTPS, and this Content-Security-Policy: `default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'self'; frame-ancestors 'none'`. If your reverse proxy injects scripts or sets its own policy, make sure it doesn't override or break this one. |
| **Passwords** | Hashed with argon2id (64 MiB each). At most 4 hashes run at a time, so a burst of sign-in attempts can't exhaust memory. A password change revokes the user's API tokens. |
| **Access** | Deny by default. Access is checked on every request and re-checked every 30 seconds on open live tails, so removing someone from a team or a grant closes their streams. Expired accounts are disabled and expired grants removed automatically, and both are audited. |
| **Tokens** | API tokens and enrollment tokens are stored as hashes. Tokens never appear in URLs. |
| **Agents** | Outbound-only WebSocket over TLS. Each agent has its own secret from a one-time enrollment token, and can be revoked instantly; a revoked agent can't enroll again from the same machine with the same token. Labels an agent sends can't use the reserved `avalok.io/` prefix. The agent's local allow-list limits what it reads, even if the server is compromised. |
| **Connections** | Changing where a connection points (host, port, server, endpoint, storage account, jump host, TLS or host-key checks, CA) requires entering its password or key again: the saved secret is never sent to a new address. Pasted kubeconfigs can't run plugins or read files on the Avalok host. |
| **Audit** | Sign-ins, live tails, file reads, searches, downloads and configuration changes are recorded. |

## Network policies

```yaml
networkPolicy:
  enabled: true
  # Who may reach the web port 8080: your ingress controller.
  ingressFrom:
    - namespaceSelector:
        matchLabels:
          kubernetes.io/metadata.name: ingress-nginx
  # Who may scrape metrics on 9090: Prometheus.
  metricsFrom:
    - namespaceSelector:
        matchLabels:
          kubernetes.io/metadata.name: monitoring
```

What the chart creates:

| Policy | Allows in |
|---|---|
| Avalok pods | Port 8080 from `ingressFrom` (from anywhere when empty), port 9090 from `metricsFrom`, and everything between Avalok pods. |
| Bundled PostgreSQL | Port 5432 from Avalok pods only. |
| Bundled NATS | Port 4222 from Avalok pods only. |

Egress is left open, because Avalok connects to Kubernetes API servers, cloud APIs, SSH and WinRM hosts. To restrict egress too, add your own policy that allows DNS, the database, NATS, and the endpoints of your sources.

## TLS

| Connection | How it's protected |
|---|---|
| Browser → Avalok | Your ingress or reverse proxy terminates TLS. See [WebSockets and proxies]({{< relref "/docs/troubleshooting/websockets-and-proxies" >}}). |
| Agent → Avalok | TLS to the public URL. For a private CA, set `tls.ca_file` on VM agents or `tls.caSecret` in the `avalok-agent` chart. Don't use `insecure_skip_verify` in production. |
| Avalok → PostgreSQL | `postgresql.external.sslmode` (default `require`). Use `verify-full` with `sslRootCert` for full verification. The bundled database is cluster-internal and uses `disable`. |
| Avalok → sources | Each connector uses TLS where the protocol has it: Kubernetes API, cloud APIs and WinRM over HTTPS (port 5986). SSH verifies the host key fingerprint. |

## Rotate the encryption key

The **KEK** (key-encryption key) protects every stored credential. Rotate it when someone who had access to it leaves, or on a fixed schedule. During a rotation, Avalok decrypts with the old key and re-encrypts with the new one. Nothing is lost and nobody has to re-enter credentials.

{{% alert context="warning" %}}
Back up the database and the current KEK first. Don't remove the old key until the rotation command has finished successfully.
{{% /alert %}}

### On Kubernetes

1. Generate a new key and read the current one:

   ```bash
   NEW_KEK=$(openssl rand -base64 32)
   OLD_KEK=$(kubectl -n avalok get secret avalok-secrets -o jsonpath='{.data.kek}' | base64 -d)
   ```

2. Put the new key in the Secret, and the old one next to it:

   ```bash
   kubectl -n avalok patch secret avalok-secrets --type merge \
     -p "{\"stringData\":{\"kek\":\"$NEW_KEK\",\"previousKeks\":\"$OLD_KEK\"}}"
   ```

3. Tell Avalok about the old key, in your values file:

   ```yaml
   extraEnv:
     - name: AVALOK_SECRETS_PREVIOUS_KEKS
       valueFrom:
         secretKeyRef:
           name: avalok-secrets
           key: previousKeks
   ```

   Then `helm upgrade avalok oci://ghcr.io/avalokhq/charts/avalok -n avalok -f values.yaml`. The pods restart with both keys.

4. Re-encrypt everything with the new key:

   ```bash
   kubectl -n avalok exec deploy/avalok -- /avalok admin rotate-kek      # deploy/avalok-api in distributed mode
   ```

5. Check **Admin → Diagnostics** and **Test** one connection. Then remove the `extraEnv` entry, run `helm upgrade` again, and delete the old key from the Secret:

   ```bash
   kubectl -n avalok patch secret avalok-secrets --type json -p '[{"op":"remove","path":"/data/previousKeks"}]'
   ```

6. Back up the new key (`kubectl -n avalok get secret avalok-secrets -o yaml`).

If you use `secrets.existingSecret`, make the same changes in your secret store (Vault, External Secrets and so on) instead of with `kubectl patch`.

### On Docker and Podman

1. In `.env` (or `avalok.env`), move the current key to `AVALOK_SECRETS_PREVIOUS_KEKS` and set a new one:

   ```bash
   AVALOK_SECRETS_KEK=<output of: openssl rand -base64 32>
   AVALOK_SECRETS_PREVIOUS_KEKS=<the old key>
   ```

2. Restart and rotate:

   ```bash
   docker compose up -d
   docker compose exec avalok /avalok admin rotate-kek
   ```

   With Quadlet: `systemctl --user restart avalok.service`, then `podman exec avalok /avalok admin rotate-kek`.

3. Test one connection, then remove the `AVALOK_SECRETS_PREVIOUS_KEKS` line and restart again. Back up the new `.env`.

`AVALOK_SECRETS_PREVIOUS_KEKS` accepts several keys separated by commas, in case an earlier rotation was never finished.

## Other rotations

| What | How |
|---|---|
| Admin password | Change it in the UI, or reset it with `avalok admin reset-password`. See [Local users and recovery]({{< relref "/docs/authentication/local-admin-and-recovery" >}}). |
| SSO client secret | Update the Kubernetes Secret referenced in `auth.oidc[].clientSecret`, then restart the pods. |
| Database password | Change it in PostgreSQL first, then in the Secret or `.env`, then restart Avalok. |
| An agent's identity | Revoke the agent in **Fleet → Agents**, delete it, then enroll it again with a new token. If the machine may be compromised, also revoke the enrollment token it used. |
| Cloud keys, SSH keys, kubeconfig tokens | Edit the connection and paste the new value. Leaving a secret field empty keeps the current value, unless you also change the connection's address. |
| API tokens | Create a new token, switch your automation to it, then revoke the old one. |

## Report a vulnerability

Please report security issues privately through [GitHub security advisories](https://github.com/avalokhq/avalok/security/advisories/new), not in public issues.
