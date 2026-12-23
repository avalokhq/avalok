---
weight: 410
title: "OIDC"
description: "Sign in with OpenID Connect: generic setup plus step-by-step guides for Microsoft Entra ID, Okta, Google Workspace and Keycloak."
icon: "key"
---

# Single Sign-On with OIDC

OpenID Connect (OIDC) is the easiest SSO protocol to set up. Most identity providers support it: Microsoft Entra ID (Azure AD), Okta, Google Workspace, Keycloak, Auth0, Authentik, Zitadel, Dex, Ping and others. Avalok uses the authorization code flow with PKCE.

{{% alert context="info" %}}
**What you'll need**

- Avalok running with `AVALOK_PUBLIC_URL` set to its final address, for example `https://avalok.example.com`.
- Admin rights in your identity provider to register an application.
- A short **provider ID** for Avalok, for example `entra`, `okta`, `google` or `keycloak`. Lowercase letters, digits and hyphens. It becomes part of the redirect URL, so don't change it later.

Time: 10 minutes.
{{% /alert %}}

## The values you'll exchange

**You give the IdP** one value:

| What | Value |
|---|---|
| Redirect URI (also called callback URL or sign-in redirect URI) | `<PUBLIC_URL>/auth/sso/<id>/callback`, for example `https://avalok.example.com/auth/sso/okta/callback` |

**The IdP gives you** three values:

| What | Example | Where Avalok uses it |
|---|---|---|
| Issuer URL | `https://example.okta.com` | Avalok fetches `<issuer>/.well-known/openid-configuration` to find everything else. |
| Client ID | `0oa1b2c3d4e5f6g7h8i9` | Identifies Avalok to the IdP. Not secret. |
| Client secret | `a long random string` | Proves the request is really from Avalok. Secret. |

## Provider settings

The same fields appear in **Admin → Single sign-on → Add provider → OIDC** and in the config file under `auth.oidc`.

| Field (YAML key) | Required | What it is | Example |
|---|---|---|---|
| `id` | Yes | Short, stable ID used in URLs. | `okta` |
| `display_name` | No | Text on the sign-in button: "Sign in with ...". | `Okta` |
| `issuer` | Yes | The IdP's issuer URL, exactly as it appears in the IdP's discovery document. No trailing `/.well-known/...`. | `https://example.okta.com` |
| `client_id` | Yes | From the app registration. | `0oa1b2c3d4e5f6g7h8i9` |
| `client_secret` | Yes for most IdPs | From the app registration. In YAML, use `${VAR}` to keep it out of the file. | `${OKTA_CLIENT_SECRET}` |
| `scopes` | No | Scopes to request. `openid` is always needed. Add `groups` for IdPs that need it (Okta, Keycloak). | `[openid, profile, email, groups]` |
| `groups_claim` | No | Name of the claim in the ID token that lists the user's groups. | `groups` |
| `email_claim` | No | Name of the claim that holds the email address. Change it when your IdP puts the email somewhere else, for example `preferred_username` or `upn`. | `email` |
| `trust_email` | No | **Trust emails from this provider.** Treat the provider's emails as verified even without the `email_verified` claim. Verified emails can [link to existing accounts]({{< relref "/docs/authentication/local-admin-and-recovery#single-sign-on-for-existing-accounts" >}}) and match `admin_emails`. Turn it on only when users can't change their own email at the IdP. Entra ID needs it, because it sends no `email_verified`. | `true` |

A complete config-file example:

```yaml
auth:
  oidc:
    - id: okta
      display_name: Okta
      issuer: https://example.okta.com
      client_id: 0oa1b2c3d4e5f6g7h8i9
      client_secret: ${OKTA_CLIENT_SECRET}
      scopes: [openid, profile, email, groups]
      groups_claim: groups
      email_claim: email
```

{{% alert context="warning" %}}
**Without groups, nobody sees anything.** Access in Avalok is usually granted to *teams* through access grants, and teams are matched by IdP *group*. If the IdP doesn't send a groups claim, users can sign in but match no team. Check the claim with the **Test** button or by decoding an ID token at a JWT debugger you trust.
{{% /alert %}}

## Generic steps (any OIDC provider)

1. In your IdP, create a **web application** (sometimes called "confidential client" or "regular web app").
2. Set the redirect URI to `https://<your-avalok>/auth/sso/<id>/callback`.
3. Allow the **authorization code** grant. PKCE is used automatically.
4. Configure the IdP to include a **groups** claim in the ID token.
5. Assign the users or groups who may use Avalok to the application.
6. Copy the issuer URL, client ID and client secret.
7. In Avalok, go to **Admin → Single sign-on → Add provider → OIDC**, fill in the fields and click **Test**. The test fetches the discovery document and checks the issuer matches.
8. Click **Save**. The sign-in page now shows a **Sign in with ...** button.
9. Open a private browser window and sign in to try it.

---

## Microsoft Entra ID (Azure AD)

### Step 1: Register the app

1. In the [Azure portal](https://portal.azure.com), open **Microsoft Entra ID → App registrations → New registration**.
2. **Name:** `Avalok`.
3. **Supported account types:** *Accounts in this organizational directory only*.
4. **Redirect URI:** platform **Web**, value `https://avalok.example.com/auth/sso/entra/callback`.
5. Click **Register**. Copy the **Application (client) ID** and **Directory (tenant) ID** from the overview page.

### Step 2: Create a client secret

1. **Certificates & secrets → Client secrets → New client secret**.
2. Pick an expiry (for example 24 months) and click **Add**.
3. Copy the **Value** now (not the Secret ID). It is only shown once.

{{% alert context="warning" %}}
Entra client secrets expire. Put a reminder in your calendar, or SSO will stop working on that day. The built-in local `admin` account is your way back in if that happens.
{{% /alert %}}

### Step 3: Send groups in the token

1. **Token configuration → Add groups claim**.
2. Tick **Security groups** (or **Groups assigned to the application**, which is better in large tenants, see below).
3. Under **ID**, choose **Group ID**. Avalok then receives group object IDs (GUIDs) such as `8c3e7a10-...`, so use those GUIDs in teams and in `AVALOK_AUTH_ADMIN_GROUPS`.
4. Click **Add**.

Optional but recommended: **Token configuration → Add optional claim → ID → email**. Some accounts have no `email` claim otherwise. You can also set `email_claim: preferred_username`, which always holds the sign-in name.

Entra ID sends no `email_verified` claim. Turn on **Trust emails from this provider** (`trust_email: true`) so emails can link to existing accounts and match `admin_emails`, as long as users in your tenant can't change their own email. When there is no email claim, Avalok uses `preferred_username` if it contains `@`, but counts it as verified only with this option on.

### Step 4: Limit who can sign in (optional)

**Enterprise applications → Avalok → Properties → Assignment required? → Yes**, then **Users and groups → Add user/group**. Only assigned users can sign in.

### Step 5: Add it to Avalok

| Field | Value |
|---|---|
| ID | `entra` |
| Display name | `Microsoft` |
| Issuer | `https://login.microsoftonline.com/<tenant-id>/v2.0` |
| Client ID | the Application (client) ID |
| Client secret | the secret Value |
| Scopes | `openid profile email` |
| Groups claim | `groups` |
| Email claim | `email` (or `preferred_username`) |
| Trust emails from this provider | On, if users can't change their own email |

### Too many groups (group overage)

If a user is in more than **200 groups**, Entra doesn't put the groups in the token. It sends a link to the Graph API instead (the `_claim_names` claim), and Avalok sees no groups. To avoid this:

- In **Token configuration**, choose **Groups assigned to the application** instead of all security groups, and assign only the groups that matter for Avalok to the enterprise application. The token then contains just those.
- Or use **App roles**: define roles such as `avalok-payments` in the app registration, assign groups to them, and set `groups_claim: roles`.

---

## Okta

### Step 1: Create the app integration

1. In the Okta Admin Console, go to **Applications → Applications → Create App Integration**.
2. Choose **OIDC - OpenID Connect** and **Web Application**, then **Next**.
3. **App integration name:** `Avalok`.
4. **Grant type:** leave **Authorization Code** ticked.
5. **Sign-in redirect URIs:** `https://avalok.example.com/auth/sso/okta/callback`.
6. **Sign-out redirect URIs:** leave empty.
7. **Assignments:** pick who may use it, for example **Limit access to selected groups**.
8. **Save**. Copy the **Client ID** and **Client secret** from the **General** tab.

### Step 2: Add a groups claim

1. Open the app's **Sign On** tab, then **OpenID Connect ID Token → Edit**.
2. **Groups claim type:** `Filter`.
3. **Groups claim filter:** name `groups`, **Matches regex**, value `.*` (or something narrower, such as `^avalok-.*`, to send only relevant groups).
4. **Save**.

If your org uses a custom authorization server (**Security → API → Authorization Servers**), add the `groups` claim there instead, and use that server's issuer URL, for example `https://example.okta.com/oauth2/default`.

### Step 3: Add it to Avalok

| Field | Value |
|---|---|
| ID | `okta` |
| Issuer | `https://example.okta.com` (org server) or `https://example.okta.com/oauth2/default` (custom server) |
| Client ID / secret | from step 1 |
| Scopes | `openid profile email groups` |
| Groups claim | `groups` |

Okta sends group **names** (for example `avalok-payments`), so use names in teams.

---

## Google Workspace

{{% alert context="warning" %}}
**Google's OIDC doesn't send groups.** Users can sign in, and Avalok fills in their email and name, but their groups list is empty. With Google you grant access by **email** (`AVALOK_AUTH_ADMIN_EMAILS`, and team **members** added by hand), or you use [SAML]({{< relref "/docs/authentication/saml" >}}) through a broker that adds groups, such as Keycloak or Okta in front of Google.
{{% /alert %}}

### Step 1: Configure the consent screen

1. In the [Google Cloud console](https://console.cloud.google.com), pick or create a project.
2. **APIs & Services → OAuth consent screen**. **User type: Internal** (only your Workspace users can sign in).
3. Fill in the app name (`Avalok`) and support email. Add the scopes `openid`, `email` and `profile`.

### Step 2: Create the client

1. **APIs & Services → Credentials → Create credentials → OAuth client ID**.
2. **Application type:** Web application. **Name:** `Avalok`.
3. **Authorized redirect URIs:** `https://avalok.example.com/auth/sso/google/callback`.
4. **Create**. Copy the client ID and secret.

### Step 3: Add it to Avalok

| Field | Value |
|---|---|
| ID | `google` |
| Issuer | `https://accounts.google.com` |
| Client ID / secret | from step 2 |
| Scopes | `openid profile email` |
| Email claim | `email` |

Google sends no groups, so add people as **direct members** of teams, or name them in access grants. See [Teams and access grants]({{< relref "/docs/access-control/teams-and-access" >}}).

---

## Keycloak

### Step 1: Create the client

1. In the Keycloak admin console, pick your realm, then **Clients → Create client**.
2. **Client type:** OpenID Connect. **Client ID:** `avalok`. **Next**.
3. **Client authentication:** On. **Standard flow:** On. Turn off **Direct access grants**. **Next**.
4. **Valid redirect URIs:** `https://avalok.example.com/auth/sso/keycloak/callback`. **Save**.
5. Open the **Credentials** tab and copy the **Client secret**.

### Step 2: Add a groups mapper

1. **Clients → avalok → Client scopes → avalok-dedicated → Add mapper → By configuration → Group Membership**.
2. **Name:** `groups`. **Token Claim Name:** `groups`.
3. **Full group path:** Off, so groups arrive as `payments` rather than `/payments`. (If you leave it on, use the full path, with the leading `/`, in teams.)
4. **Add to ID token:** On. **Save**.

### Step 3: Add it to Avalok

| Field | Value |
|---|---|
| ID | `keycloak` |
| Issuer | `https://keycloak.example.com/realms/<realm>` |
| Client ID | `avalok` |
| Client secret | from step 1 |
| Scopes | `openid profile email` |
| Groups claim | `groups` |

---

## Other providers

| Provider | Issuer | Groups |
|---|---|---|
| **Auth0** | `https://<tenant>.auth0.com/` (note the trailing slash) | Add groups or roles with an Action, as a namespaced claim such as `https://avalok/groups`, and set `groups_claim` to that name. |
| **Authentik** | `https://authentik.example.com/application/o/<slug>/` | The default `profile` scope includes `groups`. |
| **Zitadel** | `https://<instance>.zitadel.cloud` | Use project roles; enable "Assert roles on authentication" and set the claim name. |
| **Dex** | Dex's `issuer` setting | Add the `groups` scope. |
| **GitLab** | `https://gitlab.com` | Claim `groups` (group paths). |

## Verify

1. Sign out, or open a private window.
2. Click **Sign in with ...** and sign in.
3. Open your profile (top right). It lists your groups as Avalok received them, and the teams they matched.
4. If the group list is empty or looks different from what you expected, fix the claim before creating teams. See [SSO troubleshooting]({{< relref "/docs/troubleshooting/sso" >}}).
