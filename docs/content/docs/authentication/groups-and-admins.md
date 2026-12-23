---
weight: 430
title: "Groups and Admins"
description: "How IdP groups become Avalok teams and admins, automatic user creation, and what users with no access see."
icon: "groups"
---

# Groups and Admins

You rarely need to manage users one by one. Your identity provider already knows who is in which group; Avalok reads those groups at every sign-in and turns them into permissions.

## Account types from your IdP

Every user has an [account type]({{< relref "/docs/access-control/roles" >}}): **Admin**, **Auditor**, **Member** (the default) or **Guest**. Your IdP can make someone an Admin or Auditor at sign-in:

| Setting | Environment variable | Type |
|---|---|---|
| `auth.admin_groups` | `AVALOK_AUTH_ADMIN_GROUPS=platform-admins,sre-leads` | Admin |
| `auth.admin_emails` | `AVALOK_AUTH_ADMIN_EMAILS=alice@example.com` | Admin (handy before groups are set up, or for IdPs that don't send groups, like Google) |
| `auth.auditor_groups` | `AVALOK_AUTH_AUDITOR_GROUPS=security-audit` | Auditor |

You can also set the type by hand under **Admin → Users → (user)**, and the local `admin` account is always an Admin. Everyone else who signs in through SSO is a **Member**. Guests are local accounts that only admins create.

How the two sources combine, at **every** sign-in:

- If someone is in several of these groups, the highest type wins (Admin > Auditor > Member).
- A type that came **from the IdP follows the IdP**: remove someone from the group and they drop back to Member at their next sign-in. To make it take effect immediately, also sign them out under **Admin → Users → Sessions**.
- A type **set by hand** is kept, unless the IdP grants a higher one.
- With **admin registration blocked** (the default, under **Admin → Settings → Security**), `admin_groups` and `admin_emails` don't turn a *new* person into an admin while Avalok already has one: promote them under **Admin → Users** instead. People who are already admins stay admins. Avalok logs a warning when it ignores an admin group this way.

Notes:

- Group names must match **exactly** what the IdP sends, including case. Entra ID sends group object IDs (GUIDs), so use the GUID there: `AVALOK_AUTH_ADMIN_GROUPS=8c3e7a10-1b2c-4d5e-8f90-123456789abc`.
- Email matching is case-insensitive. `admin_emails` only matches an email the provider vouches for: OIDC `email_verified` is true, or the provider has **Trust emails from this provider** on. For SAML and Microsoft Entra ID that means turning the option on.

On Helm, set these as values (`auth.adminGroups`, `auth.adminEmails`, `auth.auditorGroups`; see [Helm values]({{< relref "/docs/configuration/helm-values" >}})). With Docker or Podman, add them to `.env` and run `docker compose up -d`.

## People who already have a local account

If a user with the same email exists, the first SSO sign-in links to that account only when the provider vouches for the email and the account is a Member or Guest with no password or two-factor of its own. Otherwise sign-in is refused, and no second account is created. See [Single sign-on for existing accounts]({{< relref "/docs/authentication/local-admin-and-recovery#single-sign-on-for-existing-accounts" >}}).

## Automatic user creation (JIT)

With `AVALOK_AUTH_AUTO_CREATE_USERS=true` (the default), anyone your IdP lets through becomes an Avalok user on first sign-in. That is safe because **a new user sees nothing** until an access grant reaches them, directly or through a team.

Set it to `false` if you want to approve every user. Then:

1. An admin adds the user ahead of time under **Admin → Users → Add user** (they can then sign in with SSO, which links by email as long as they haven't set a password), or
2. users who aren't known yet see "You don't have access" (`error=no_access`) and nothing is created.

Most organisations keep it `true` and control access with IdP app assignments ("who may use the Avalok app") plus Avalok teams and access grants ("what they can see").

## How groups become access

```mermaid
flowchart LR
    G1[IdP group<br/>payments-devs] --> T1[Team: Payments]
    G2[IdP group<br/>payments-oncall] --> T1
    T1 --> A1["Access grant: owner on<br/>products where project=shop"]
    T1 --> A2["Access grant: viewer on<br/>products where project=billing"]
```

1. A **team** lists one or more **IdP groups** (and, optionally, direct members).
2. **Access grants** under **Admin → Access** give teams and people a level, **owner** or **viewer**, on the products they match: by product labels, picked products, or all products. The labels in the diagram are examples; Avalok gives label keys and values no meaning.
3. A user's access is the union of every grant that reaches them, directly or through their teams. On each product, the **highest** level wins.

Teams are set up under **Admin → Teams**, grants under **Admin → Access**. The full guide, with selector examples, is [Teams and access grants]({{< relref "/docs/access-control/teams-and-access" >}}).

## Users with no access

A Member that no access grant reaches, directly or through a team:

- **can** sign in, and their account is created (with auto-create on);
- sees *"You don't have access to any products yet. Ask your administrator."*;
- shows up in **Admin → Users** with a **No access** badge, so you can spot them.

To give them access, add one of their groups (or them) to a team that a grant names, or grant them access directly under **Admin → Access**. They don't need to sign out: the change applies within about 30 seconds.

## Checking what someone can see

**Admin → Users → (user)** shows:

- the groups Avalok received at their last sign-in, and the teams those groups matched;
- the products they can access, their level on each (owner or viewer), and whether it comes **through team X** or was **granted directly**;
- their **Account expires** date, if any.

Use it when someone says "I can't see service X". Usually the group name differs slightly from the one in the team, no grant names their team, or the product lacks the label the grant selects on. A service is visible when one of its sources is in a product the user can access.

## Disabling and removing users

| Action | Effect |
|---|---|
| **Account expires** (Admin → Users) | On that date the account is disabled, as with **Disable**. Required for Guests. |
| **Disable** (Admin → Users) | Signs them out everywhere, closes their live tails, blocks sign-in. Their audit history stays. |
| **Delete** | Removes the account. They are recreated on their next SSO sign-in if auto-create is on, so prefer removing them from the IdP group or app assignment. |
| **Remove from the IdP** | They can't sign in. Existing sessions end at the idle or absolute timeout; sign them out in Avalok to end them now. |

{{% alert context="info" %}}
Avalok doesn't support SCIM yet. Group changes are picked up at sign-in, not pushed by the IdP. Keep `AVALOK_AUTH_SESSION_TTL` reasonable (the default is 12 hours) so changes apply within a working day even for people who never sign out.
{{% /alert %}}
