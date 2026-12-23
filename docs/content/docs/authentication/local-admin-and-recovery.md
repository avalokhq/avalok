---
weight: 440
title: "Local Users and Recovery"
description: "Local users with invite links, two-factor authentication, linking single sign-on, the built-in admin account, and getting back in when SSO breaks."
icon: "admin_panel_settings"
---

# Local Users and Recovery

Most people sign in with single sign-on. **Local users** sign in with a username (or email) and password instead: contractors outside your IdP, service desks, small teams without an IdP, and the built-in `admin` account used for setup and emergencies.

## Add local users

**Admin → Users → Add user.** Enter the email and name, pick an [account type]({{< relref "/docs/access-control/roles" >}}) (**Member** by default, or **Guest** for people outside your organisation), tick the teams and products they should see, set **Account expires** if the account should end on a date (required for Guests), then choose how they get in:

| Option | What happens |
|---|---|
| **Invite link** (recommended) | Avalok shows a link to copy. The person opens it, chooses their own password, and is signed in. The link works once and expires after **7 days**. |
| **Temporary password** | Avalok shows a generated password once. The person must change it at their first sign-in. |

Avalok doesn't send email: copy the link or password and send it over a channel you trust. The username is the email address; people can sign in with either.

Until they use the invite, the user shows as **Invited** in the list. From their page you can copy a fresh link (the old one stops working) or revoke the invite.

Ticked teams add them as a direct member. Ticked products give them **viewer** access through an access grant that names them. To make someone an owner, use **Admin → Access** (see [Teams and access grants]({{< relref "/docs/access-control/teams-and-access" >}})).

### Import many at once

**Admin → Users → Import** takes CSV (paste it or upload a file), up to 500 rows:

```text
email,name,role,teams,products,expires
jo@example.com,Jo Smith,member,payments,,
sam@example.com,Sam Lee,,,checkout;billing,
ana@example.com,Ana Ruiz,auditor,,,
vendor@example.com,Val Endor,guest,,checkout,2027-03-31
```

- `role` is `admin`, `auditor`, `member` (the default when empty) or `guest`.
- `teams` and `products` are names or IDs, separated by `;`. Products are granted as **viewer**.
- `expires` is the account expiry date, `YYYY-MM-DD`. Optional, but required for guests.
- Avalok checks every row before anything is created and shows a preview. After the import, download the results as CSV: it holds each person's invite link or temporary password.

### Admin registration

**Admin → Settings → Security → Admin registration** is **Blocked** by default:

- nobody can be added, invited or imported as an Admin;
- single sign-on can't make a new person an admin through `admin_groups` or `admin_emails` (unless Avalok has no admin at all yet);
- to get a new admin, add the person with another account type and **promote** them under **Admin → Users** once they've signed in. If admins must use two-factor, they need it turned on first.

Set it to **Allowed** to drop these checks.

## Two-factor authentication

Local users can protect their password with an authenticator app (Google Authenticator, Microsoft Authenticator, 1Password, Authy… any app that supports TOTP). SSO users rely on their identity provider's two-factor instead.

- **Turn it on:** **Profile → Security → Two-factor authentication → Set up.** Scan the QR code, enter a code, and save the 10 **recovery codes**. Each recovery code signs you in once if you lose your phone.
- **Required by account type:** **Admin → Settings → Security → Require two-factor authentication** lists the account types that must use it. None are required by default; requiring it at least for Admin and Auditor is a good idea. People with those types set it up during their next sign-in, before they get a session, and can't turn it off.
- **Lost device:** an admin opens **Admin → Users → (user) → Reset 2FA**. The user signs in with their password and sets up a new authenticator. When no admin can sign in, use `avalok admin reset-mfa <username-or-email>` (below).

Wrong codes count toward the same lockout as wrong passwords.

## Single sign-on for existing accounts

When someone signs in with SSO for the first time and a user with the same email already exists, Avalok can sign them into **that** account, the same way GitLab links LDAP accounts. Their access, teams and history carry over. This is **Admin → Settings → Security → Link single sign-on by email**, on by default.

For safety, Avalok links automatically only when all of these are true:

- **Link single sign-on by email** is on;
- the provider vouches for the email: the OIDC `email_verified` claim is true, or the provider has **Trust emails from this provider** turned on;
- exactly one user has that email;
- that user is a **Member** or **Guest** (never an admin or auditor);
- that user has **no password and no two-factor** of their own: for example someone added and invited who never set a password, or an SSO-only account.

If a user with that email exists but can't be linked, sign-in is refused and no second account is created. The person sees *"You already have an Avalok account"*. They sign in with their password and link SSO themselves under **Profile → Security → Single sign-on → Link**, which asks for their password (and code) first. Or an admin uses **Add sign-in → Email at the provider** ([below](#one-account-several-ways-in)). Admins can unlink an SSO sign-in under **Admin → Users → (user)**.

**Trust emails from this provider** (`trust_email` in the config file, `trustEmail` in Helm values) treats the provider's emails as verified. Turn it on for Microsoft Entra ID, which sends no `email_verified`, and for SAML, which has no verified flag at all. Only do so when users can't change their own email at the IdP. Without it, SAML emails never link to existing accounts.

Linking another sign-in, like turning off two-factor, asks for your password (and code). People with neither (SSO only) must instead have signed in within the last 10 minutes; otherwise they sign out, sign in again and retry.

## One account, several ways in

An account can have a password, one or more SSO sign-ins, or both. **Admin → Users** shows how each person signs in, and the **Sign-in method** filter lists people with a password, with SSO, with **only a password** or with **only SSO**. Admins can change this per person from **Admin → Users → (user)**:

| Action | Effect |
|---|---|
| **Set a password** / **Temporary password** | Gives an SSO user a password as well: a one-time invite link (7 days) or a temporary password they change at the next sign-in. The username defaults to their email. Needs local sign-in to be on. |
| **Remove** (next to the password) | Takes the password away from someone who can also sign in with SSO. Their two-factor setup and pending links go with it. Not possible for yourself or for `admin`. |
| **Add sign-in → Email at the provider** | Links an SSO provider the next time that email signs in there, even for admins, people with a password, and when **Link single sign-on by email** is off. The provider must vouch for the email (`email_verified`, or **Trust emails from this provider**). Shows as **Waiting** until then; **Cancel** removes it. Use it when the IdP email differs from the Avalok email, or for anyone who isn't linked automatically. |
| **Add sign-in → User ID at the provider** | Links the provider's user ID (the `sub` claim, or the SAML NameID) right away. |

### Moving from passwords to SSO

1. Add the SSO provider (**Admin → Single sign-on**). Members and Guests with no password or two-factor yet (for example, invited but never signed in) are linked at their first SSO sign-in when their verified IdP email matches. People who already have a password link SSO from their profile, or you use **Add sign-in** for them (and for admins).
2. Check **Admin → Users**, filtered to **Password only**, until nobody is left who still needs a password.
3. Turn local sign-in off (below). If anyone would lose their only way in, Avalok says how many and links to the list first.

### Moving from SSO to passwords

1. For each person, choose **Set a password** and send them the link (or use [Import users](#import-many-at-once) for new people).
2. If teams rely on IdP groups, open each team and choose **Add current group members as direct members**, so people keep their teams once no groups arrive. See [Teams]({{< relref "/docs/access-control/teams-and-access" >}}).
3. Disable or delete the provider. Avalok warns, with a count and a link, if anyone has no other way to sign in.

## Manage local users

From **Admin → Users → (user)**:

| Action | Effect |
|---|---|
| **Reset password → link** | A one-time link, valid for **24 hours**. Their current password keeps working until they use it. Using it revokes their API tokens. |
| **Reset password → temporary password** | Replaces their password now, signs them out everywhere and revokes their API tokens. They must change it at the next sign-in before doing anything else. |
| **Unlock** | Clears the lockout after too many failed sign-ins. |
| **Reset 2FA** | Turns off two-factor and signs them out, so they can set it up again. |
| **Edit details** | Change their name or email. |
| **Account expires** | Set or clear the date the account is disabled. Required for Guests. |
| **Disable** | Signs them out everywhere and blocks sign-in. |

Auditors see all of this read-only.

## The built-in `admin` account

Avalok always has one local account called `admin`, so you can set Avalok up before SSO works and get back in if SSO ever breaks.

### The first password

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

### Change your password

Open your profile (top right) → **Password**. Enter the current password and the new one (at least 12 characters).

Or through the API: `PUT /api/v1/me/password` with `{ "current": "...", "new": "..." }`.

Changing your password signs out your other sessions and revokes **all** your [API tokens]({{< relref "/docs/authentication/api-tokens" >}}); create new ones afterwards. The same happens to a user's tokens when an admin sets a temporary password, when a reset or invite link is used, and when `admin` is reset from the command line.

After signing in with a temporary (generated) password, you can do nothing else until you change it: Avalok sends you to **Profile → Password**, and the API refuses other calls with `password_change_required`. You can't create API tokens until then either.

## Forgot the admin password: reset it from the command line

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
3. signs out all existing `admin` sessions and revokes `admin`'s API tokens;
4. writes an `auth.break_glass` event to the audit log.

{{% alert context="warning" %}}
If `AVALOK_AUTH_LOCAL=false` is set in the environment (or `auth.local: false` in Helm values), the reset still changes the password, but the login form stays hidden. Set `AVALOK_AUTH_LOCAL=true`, restart Avalok, then sign in. Remove the override again afterwards.
{{% /alert %}}

On Kubernetes with `distributed` mode, run the command against the API deployment (`deploy/avalok-api`).

### Lost the authenticator

If the `admin` account has two-factor on, its phone is gone, and no other admin can sign in:

```bash
# Reset the password and turn off two-factor in one go
docker compose exec avalok /avalok admin reset-password --reset-mfa
# Or only turn off two-factor, for any local user
docker compose exec avalok /avalok admin reset-mfa admin
docker compose exec avalok /avalok admin reset-mfa jo@example.com
```

The user then signs in with their password and sets up a new authenticator.

## Turn local sign-in off

Once SSO works and at least one SSO user is an admin:

**Option 1: in the UI.** **Admin → Settings → Local sign-in → Off.** Admins can turn it back on there. This turns it off for **every** local user, not only `admin`.

**Option 2: in the configuration (recommended for production).** Set `AVALOK_AUTH_LOCAL=false` (Helm: `auth.local: false`) and restart. The form is hidden and the UI toggle is locked, so nobody can turn it on from the browser.

Before you do either, check in a private window that you can sign in with SSO **and** that you're an admin there.

## Every use is audited

Local sign-ins are recorded like any other sign-in (`auth.login`, `auth.login_failed`), with the client IP. Password resets from the command line are recorded as `auth.break_glass`. Consider an alert on these events in your SIEM; see [Audit]({{< relref "/docs/using/audit" >}}).

## Brute-force protection

After 5 failed sign-ins (wrong password or wrong code) a local account is locked for 15 minutes, and the API answers `429 Too Many Requests`. Wait, have an admin **Unlock** it, or (for `admin`) reset the password from the command line.

## Recovery scenarios

| Situation | What to do |
|---|---|
| SSO is down or misconfigured, local login is enabled | Sign in as `admin` at `/login`. |
| SSO is down, local login disabled in the UI | `avalok admin reset-password`, then sign in as `admin`. |
| SSO is down, `AVALOK_AUTH_LOCAL=false` | Set it to `true`, restart, `avalok admin reset-password`, sign in, fix SSO, then set it back. |
| The Entra/Okta client secret expired | Sign in as `admin`, then update the secret in **Admin → Single sign-on** (or in the config, then restart). |
| You removed yourself from the admin group | Sign in as `admin`, or have another admin re-add you, or add your email to `AVALOK_AUTH_ADMIN_EMAILS`. |
| Lost the encryption key (KEK) | Sign-in still works. Stored credentials can't be decrypted; see [Backup and restore]({{< relref "/docs/operations/backup-and-restore" >}}). |
