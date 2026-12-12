---
weight: 440
title: "Local Admin and Recovery"
description: "The built-in admin account: first password, changing it, turning it off, and getting back in when SSO breaks."
icon: "admin_panel_settings"
---

# Local Admin and Recovery

Avalok has exactly **one** local account, called `admin`. It exists so you can set Avalok up before SSO works, and get back in if SSO ever breaks. There is no way to create other local users: everyone else signs in with SSO.

## The first password

On the very first start, Avalok sets the `admin` password:

| If ... | Then the password is ... |
|---|---|
| `AVALOK_AUTH_BOOTSTRAP_PASSWORD` is set | that value. The install script generates one and prints it. |
| it isn't set | a random password, printed **once** in Avalok's log. |

Find it:

```bash
# Docker / Podman Compose (in the install folder)
docker compose logs avalok | grep -i password
# Podman Quadlet
journalctl --user -u avalok.service | grep -i password
# Kubernetes (Helm stores it in a Secret)
kubectl -n avalok get secret avalok-secrets -o jsonpath='{.data.adminPassword}' | base64 -d; echo
```

`AVALOK_AUTH_BOOTSTRAP_PASSWORD` is only used when the `admin` user is first created. Changing it later does **nothing**. Use the steps below instead.

## Change the password

Signed in as `admin`: open your profile (top right) → **Change password**. Enter the current password and the new one.

Or through the API: `PUT /api/v1/me/password` with `{ "current": "...", "new": "..." }`.

## Forgot the password: reset it from the command line

You need shell access to where Avalok runs. That is the security boundary: anyone who can exec into the container can already read the database password and encryption key.

```bash
# Docker / Podman Compose
docker compose exec avalok /avalok admin reset-password
# Podman Quadlet
podman exec avalok /avalok admin reset-password
# Kubernetes
kubectl -n avalok exec -it deploy/avalok -- /avalok admin reset-password
```

The command:

1. sets a new random password for `admin` and prints it;
2. **turns the local login back on** if it was disabled in **Admin → Settings**;
3. signs out all existing `admin` sessions;
4. writes an `auth.break_glass` event to the audit log.

{{% alert context="warning" %}}
If `AVALOK_AUTH_LOCAL=false` is set in the environment (or `auth.local: false` in Helm values), the reset still changes the password, but the login form stays hidden. Set `AVALOK_AUTH_LOCAL=true`, restart Avalok, then sign in. Remove the override again afterwards.
{{% /alert %}}

On Kubernetes with `distributed` mode, run the command against the API deployment (`deploy/avalok-api`).

## Turn the local login off

Once SSO works and at least one SSO user is an admin:

**Option 1: in the UI.** **Admin → Settings → Local login enabled → Off.** Admins can turn it back on there.

**Option 2: in the configuration (recommended for production).** Set `AVALOK_AUTH_LOCAL=false` (Helm: `auth.local: false`) and restart. The form is hidden and the UI toggle is locked, so nobody can turn it on from the browser.

Before you do either, check in a private window that you can sign in with SSO **and** that you're an admin there.

## Every use is audited

Sign-ins with the local `admin` account are recorded like any other sign-in (`auth.login`, `auth.login_failed`), with the client IP. Password resets from the command line are recorded as `auth.break_glass`. Consider an alert on these events in your SIEM; see [Audit]({{< relref "/docs/using/audit" >}}).

## Brute-force protection

After repeated failed sign-ins the local login is locked for 15 minutes, and the API answers `429 Too Many Requests`. Wait, or reset the password from the command line.

## Recovery scenarios

| Situation | What to do |
|---|---|
| SSO is down or misconfigured, local login is enabled | Sign in as `admin` at `/login`. |
| SSO is down, local login disabled in the UI | `avalok admin reset-password`, then sign in as `admin`. |
| SSO is down, `AVALOK_AUTH_LOCAL=false` | Set it to `true`, restart, `avalok admin reset-password`, sign in, fix SSO, then set it back. |
| The Entra/Okta client secret expired | Sign in as `admin`, then update the secret in **Admin → Single sign-on** (or in the config, then restart). |
| You removed yourself from the admin group | Sign in as `admin`, or have another admin re-add you, or add your email to `AVALOK_AUTH_ADMIN_EMAILS`. |
| Lost the encryption key (KEK) | Sign-in still works. Stored credentials can't be decrypted; see [Backup and restore]({{< relref "/docs/operations/backup-and-restore" >}}). |
