---
weight: 405
title: "How sign-in works"
description: "The three ways into Avalok, what happens at SSO sign-in, and the recommended setup order."
icon: "login"
---

# How sign-in works

Most people sign in with your company's identity provider (IdP), and Avalok creates their account automatically the first time they arrive. For people outside your IdP, admins can add **local users** with a password and two-factor authentication. There is no self-registration.

There are three ways in:

| Way in | Who uses it | Set up on |
|---|---|---|
| **Single sign-on (SSO)** with OIDC or SAML | Everyone | [OIDC]({{< relref "/docs/authentication/oidc" >}}), [SAML]({{< relref "/docs/authentication/saml" >}}) |
| **Local users** (username or email, password, authenticator app) | The built-in `admin` during setup and in emergencies; people an admin adds under **Admin → Users** | [Local users and recovery]({{< relref "/docs/authentication/local-admin-and-recovery" >}}) |
| **API tokens** (`avk_...`) | Scripts and automation | [API tokens]({{< relref "/docs/authentication/api-tokens" >}}) |

## What happens when someone signs in with SSO

```mermaid
sequenceDiagram
    participant U as Browser
    participant A as Avalok
    participant I as Identity provider
    U->>A: Click "Sign in with Okta"
    A->>U: Redirect to the IdP
    U->>I: Sign in (password, MFA ...)
    I->>U: Redirect back with a code or assertion
    U->>A: /auth/sso/okta/callback (OIDC) or /acs (SAML)
    A->>A: Read email, name and groups
    A->>A: Create the user if new, refresh groups
    A->>A: Match groups to teams and admin groups
    A->>U: Session cookie, open the Catalog
```

1. Avalok reads the user's **email**, **name** and **groups** from the IdP.
2. If the user is new and `AVALOK_AUTH_AUTO_CREATE_USERS` is `true` (the default), Avalok creates the account. This is called *just-in-time* (JIT) provisioning.
3. Group membership is refreshed on **every** sign-in. Remove someone from a group in the IdP and they lose the matching access the next time they sign in.
4. The groups are matched against [teams]({{< relref "/docs/access-control/teams-and-access" >}}) and against the [admin and auditor groups]({{< relref "/docs/authentication/groups-and-admins" >}}). Everyone who isn't an Admin or Auditor is a **Member**.
5. If no access grant reaches them, the account is still created, but the user sees *"You don't have access to any products yet. Ask your administrator."* Avalok never shows anything by default. As soon as one of their groups is in a team that an access grant names, they see those products.

## Recommended setup order

1. Install Avalok and sign in as the local `admin`.
2. Set `AVALOK_PUBLIC_URL` to the address people will use. SSO redirects are built from it, so it must be right **before** you register Avalok in your IdP.
3. Register Avalok in your IdP and add the provider in Avalok ([OIDC]({{< relref "/docs/authentication/oidc" >}}) or [SAML]({{< relref "/docs/authentication/saml" >}})).
4. Make your own SSO account an admin with `AVALOK_AUTH_ADMIN_EMAILS` or `AVALOK_AUTH_ADMIN_GROUPS` ([Groups and admins]({{< relref "/docs/authentication/groups-and-admins" >}})).
5. Sign in with SSO in a private window and check you're an admin.
6. Create teams and access grants so people see their products.
7. Turn off local sign-in (`AVALOK_AUTH_LOCAL=false`) if nobody needs a local account.

## Two places to configure SSO

| Where | Good for | Notes |
|---|---|---|
| **UI**: **Admin → Single sign-on** | Quick setup, trying things out | Stored in the database. Secrets are encrypted with the KEK. Has a **Test** button. |
| **Config file / Helm values** (`auth.oidc`, `auth.saml`) | GitOps, many environments, reviewed changes | Shown in the UI as **managed** and read-only. See [Config file]({{< relref "/docs/configuration/config-file" >}}). |

You can use both at once. Each provider has a short **ID** (for example `okta` or `entra`) that becomes part of its URLs, so pick it once and don't change it.

## Sessions

| Setting | Default | What it does |
|---|---|---|
| `AVALOK_AUTH_SESSION_TTL` | `12h` | The longest a session can last, however active the user is. Then they sign in again. |
| `AVALOK_AUTH_IDLE_TIMEOUT` | `2h` | Signs a user out after this long without activity. An open live tail counts as activity. |

Sessions are stored on the server, so an admin can sign anyone out immediately under **Admin → Users → Sessions**. Signing someone out, disabling them, or removing their access also **closes their open live tails** within seconds.

The session cookie is called `__Host-avalok_session` (`avalok_session` when Avalok is served over plain `http://`). It is `HttpOnly`, `SameSite=Lax`, and `Secure` over HTTPS.

## If sign-in fails

The login page shows a short message, and the URL ends with `?error=...`:

| `error=` | Meaning | Look at |
|---|---|---|
| `sso_failed` | The IdP answer could not be validated (wrong client secret, clock skew, bad certificate, wrong redirect URI). | [SSO troubleshooting]({{< relref "/docs/troubleshooting/sso" >}}) |
| `no_access` | Sign-in worked and the user exists, but none of their groups matches a team, so there is nothing for them to see yet. Also shown when auto-create is off and the user hasn't been created. | [Groups and admins]({{< relref "/docs/authentication/groups-and-admins" >}}) |
| `disabled` | An admin disabled the user, or the provider is disabled. | **Admin → Users** |
| `state_mismatch` | The sign-in took too long, was started in another tab, or cookies are blocked. Just try again. | [SSO troubleshooting]({{< relref "/docs/troubleshooting/sso" >}}) |

Every sign-in, failed sign-in and sign-out is written to the [audit log]({{< relref "/docs/using/audit" >}}).
