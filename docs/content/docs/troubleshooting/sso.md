---
weight: 930
title: "SSO and Sign-in"
description: "Fix OIDC and SAML sign-in problems: no access, redirect mismatches, missing groups, expired logins and lockouts."
icon: "login"
---

# SSO and sign-in problems

When an SSO sign-in fails, Avalok sends you back to the login page with an error code and a plain message, for example `/login?error=no_access&message=...`. The message tells you what happened.

| Error code | Meaning |
|---|---|
| `no_access` | Sign-in worked, but this person may not use Avalok yet. |
| `link_required` | An Avalok account with this email already exists, but can't be linked to this SSO sign-in automatically. |
| `sso_failed` | The identity provider (IdP) or the configuration failed. |
| `state_mismatch` | The sign-in attempt expired or was started in another browser. |
| `disabled` | An admin disabled this account in Avalok, or its **Account expires** date has passed. |

{{% alert context="info" %}}
**First check:** **Admin → SSO**, open the provider, and click **Test**. It checks the discovery document (OIDC) or the metadata (SAML), and the certificates. Every sign-in attempt, failed or not, is in the [audit log]({{< relref "/docs/using/audit" >}}) as `auth.login` or `auth.login_failed`.
{{% /alert %}}

## No access

**"your account has not been added to Avalok yet; ask an administrator"**

Automatic user creation is turned off (`auth.autoCreateUsers: false`), and this user doesn't exist in Avalok. Either an admin adds the user, or you turn automatic creation back on.

**"You don't have access to any products yet"** (after signing in)

The user signed in, but no access grant reaches them, directly or through a team. Access is denied by default, and **Admin → Users** shows them with a **No access** badge. To fix it:

1. **Admin → Users**, open the user, and look at the **groups** Avalok received at their last sign-in.
2. If the list is empty, see [Groups missing](#groups-missing).
3. If the groups are there, map one of them to a team under **Admin → Teams**, and make sure a grant under **Admin → Access** names that team. Or grant the user access directly. See [Teams and access grants]({{< relref "/docs/access-control/teams-and-access" >}}).

Admins and Auditors (from `auth.adminGroups`, `auth.adminEmails` or `auth.auditorGroups`) see everything, even without teams or grants.

## An account with your email already exists

**"an Avalok account with your email already exists; sign in with its password, then link single sign-on from your profile"**

Avalok links an SSO sign-in to an existing account by email only when the provider vouches for the email (OIDC `email_verified`, or **Trust emails from this provider**) and the account is a Member or Guest with no password or two-factor of its own. Otherwise it refuses, rather than create a second account. Either the person signs in with their password and links SSO under **Profile → Security → Single sign-on**, or an admin uses **Admin → Users → (user) → Add sign-in**. See [Single sign-on for existing accounts]({{< relref "/docs/authentication/local-admin-and-recovery#single-sign-on-for-existing-accounts" >}}).

## Redirect URI mismatch

The IdP shows an error like `AADSTS50011: The redirect URI ... does not match`, `redirect_uri_mismatch` or `Invalid parameter: redirect_uri`.

The redirect URI registered at the IdP must match **exactly** what Avalok sends:

| Protocol | Must be registered at the IdP |
|---|---|
| OIDC | `<PUBLIC_URL>/auth/sso/<provider id>/callback` |
| SAML | ACS URL `<PUBLIC_URL>/auth/sso/<provider id>/acs`, Entity ID `<PUBLIC_URL>/auth/sso/<provider id>/metadata` |

Common differences:

- `http` vs `https`: behind a TLS-terminating proxy, set the public URL to `https://...`.
- A port: `:8080` is in the public URL but not at the IdP, or the other way round.
- A trailing slash, or a different host name (IP vs DNS name).
- The provider ID was changed after registering the app.

The public URL is shown under **Admin → Diagnostics**. If it says "not set", sign-in fails with "AVALOK_PUBLIC_URL is not set". See [Public URL]({{< relref "/docs/troubleshooting/installation" >}}#public-url).

## Sign-in expired or started in another browser

**"this sign-in was started in another browser or has expired; please try again"** or **"this sign-in link has expired or was already used"**

Avalok ties each sign-in to a short-lived cookie in the browser that started it. This fails when:

| Cause | Fix |
|---|---|
| You took a long time at the IdP (MFA, password reset). | Just try again. |
| You used the browser's back button, or opened an old IdP link or bookmark. | Start from the Avalok login page. |
| You started the sign-in at one address and the IdP returned you to another (IP vs DNS name). | Always open Avalok at the public URL. |
| A proxy strips or rewrites cookies, or the site is served over `http` with an `https` public URL. | Make the public URL match what the browser uses. |
| IdP-initiated sign-in (clicking the app tile in the IdP portal) with OIDC. | Use the Avalok login page, or point the tile at `<PUBLIC_URL>/auth/sso/<id>/login`. |

## Groups missing

Teams are mapped from IdP groups. If Avalok receives no groups, nobody gets access through teams; only admins, people listed in `auth.adminEmails`, and people named directly in access grants or added to teams by hand see anything.

| IdP | What to check |
|---|---|
| Microsoft Entra ID (OIDC) | **Token configuration → Add groups claim**. With more than 200 groups Entra sends none ("overage"): use **Groups assigned to the application** or app roles. See [Entra ID]({{< relref "/docs/authentication/oidc" >}}#too-many-groups-group-overage). |
| Microsoft Entra ID (SAML) | Add a group claim under **Attributes & Claims**. Entra sends group **object IDs**, not names, unless you choose otherwise. Map the IDs to teams. |
| Okta | Add a `groups` claim to the authorization server (OIDC) or a group attribute statement (SAML), with a filter such as **Matches regex** `.*`. |
| Google Workspace | Google's OIDC sends no groups. Map users by email, or use SAML with group attributes. |
| Keycloak | Add a **Group Membership** mapper to the client; turn off **Full group path** if you map names like `payments`. |
| ADFS | Add a claim rule that sends group membership as the configured groups attribute. |

Also check that the provider's **groups claim** (OIDC, default `groups`) or **groups attribute** (SAML) in Avalok matches the name the IdP actually sends. Users must sign out and in again after IdP changes.

## OIDC errors

| Message | Cause | Fix |
|---|---|---|
| "the identity provider is not reachable or misconfigured", `discovery at ... failed` | Avalok can't fetch `<issuer>/.well-known/openid-configuration`. | Check the issuer URL (Entra: `https://login.microsoftonline.com/<tenant>/v2.0`), egress from the pods, and proxy settings. |
| "exchanging the authorization code failed (check the client secret)" | Wrong or expired client secret. | Create a new secret at the IdP and update it in Avalok or in the Kubernetes Secret. Entra secrets expire. |
| "the ID token could not be verified" | Issuer mismatch, wrong client ID, or the server's clock is off. | Use the exact issuer the IdP puts in tokens; check NTP on the nodes. |
| "the identity provider refused the sign-in: ..." | The IdP returned an error, for example the user isn't assigned to the app. | Read the text after the colon. In Entra, check **Assignment required** and the user's assignment. |
| "the identity provider did not send a user identifier" | No `sub` in the token. | Fix the IdP client configuration. |

## SAML response could not be verified

"the SAML response could not be verified" or "malformed SAML response". Check these, in order:

1. **The IdP certificate changed.** With `metadata_url`, Avalok picks it up by itself; with pasted `metadata_xml`, paste the new metadata.
2. **Audience / Entity ID mismatch.** The IdP's audience must equal Avalok's Entity ID (`<PUBLIC_URL>/auth/sso/<id>/metadata`, or `entity_id` if you set it).
3. **ACS URL mismatch.** See [Redirect URI mismatch](#redirect-uri-mismatch).
4. **Clock skew.** The assertion is "not yet valid" or "expired": sync time on the IdP and the Avalok nodes.
5. **Signing.** Avalok expects a signed response or assertion. In ADFS and Okta, sign the assertion (SHA-256).
6. **"the IdP metadata has no HTTP-Redirect single sign-on endpoint"**: the IdP must offer the HTTP-Redirect binding for sign-in.

If you set `signRequests: true`, the SP certificate Secret must contain a matching PEM certificate and key; errors mention `SP certificate` or `SP private key`.

## Local login locked out

"too many failed attempts; try again later" (HTTP `429`): the local login is locked for a short time after repeated wrong passwords. Wait a few minutes, or [reset the password]({{< relref "/docs/authentication/local-admin-and-recovery" >}}). "local login is turned off" means `auth.local` is `false`, or the local login was turned off in **Admin → Settings**.

## Signed out too often

Sessions end after the **session lifetime** (default 12 hours) or after **idle timeout** minutes without activity (default 120). Change both in **Admin → Settings**. An admin can also sign people out under **Admin → Users**.
