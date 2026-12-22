---
weight: 430
title: "Groups and Admins"
description: "How IdP groups become Avalok teams and admins, automatic user creation, and what users with no access see."
icon: "groups"
---

# Groups and Admins

You rarely need to manage users one by one. Your identity provider already knows who is in which group; Avalok reads those groups at every sign-in and turns them into permissions.

## Built-in roles from your IdP

Every user has a [built-in role]({{< relref "/docs/access-control/roles" >}}): **Admin**, **Auditor**, **Product Owner** or **Observer** (the default). Your IdP can set it at sign-in:

| Setting | Environment variable | Role |
|---|---|---|
| `auth.admin_groups` | `AVALOK_AUTH_ADMIN_GROUPS=platform-admins,sre-leads` | Admin |
| `auth.admin_emails` | `AVALOK_AUTH_ADMIN_EMAILS=alice@example.com` | Admin (handy before groups are set up, or for IdPs that don't send groups, like Google) |
| `auth.auditor_groups` | `AVALOK_AUTH_AUDITOR_GROUPS=security-audit` | Auditor |
| `auth.product_owner_groups` | `AVALOK_AUTH_PRODUCT_OWNER_GROUPS=product-leads` | Product Owner |

You can also set the role by hand under **Admin → Users → (user) → Role**, and the local `admin` account is always an Admin.

How the two sources combine, at **every** sign-in:

- If someone is in several of these groups, the highest role wins (Admin > Auditor > Product Owner > Observer).
- A role that came **from the IdP follows the IdP**: remove someone from the group and they drop back to Observer at their next sign-in. To make it take effect immediately, also sign them out under **Admin → Users → Sessions**.
- A role **set by hand** is kept, unless the IdP grants a higher one.
- With **admin registration blocked** (the default, under **Admin → Settings → Security**), `admin_groups` and `admin_emails` don't turn a *new* person into an admin while Avalok already has one: promote them under **Admin → Users** instead. People who are already admins keep their role. Avalok logs a warning when it ignores an admin group this way.

Notes:

- Group names must match **exactly** what the IdP sends, including case. Entra ID sends group object IDs (GUIDs), so use the GUID there: `AVALOK_AUTH_ADMIN_GROUPS=8c3e7a10-1b2c-4d5e-8f90-123456789abc`.
- Email matching is case-insensitive.

On Helm, set these as values (`auth.adminGroups`, `auth.adminEmails`, `auth.auditorGroups`, `auth.productOwnerGroups`; see [Helm values]({{< relref "/docs/configuration/helm-values" >}})). With Docker or Podman, add them to `.env` and run `docker compose up -d`.

## People who already have a local account

If a local user with the same email exists, the first SSO sign-in links to that account instead of creating a new one (except for admins). See [Single sign-on for existing accounts]({{< relref "/docs/authentication/local-admin-and-recovery#single-sign-on-for-existing-accounts" >}}).

## Automatic user creation (JIT)

With `AVALOK_AUTH_AUTO_CREATE_USERS=true` (the default), anyone your IdP lets through becomes an Avalok user on first sign-in. That is safe because **a new user sees nothing** until a team grants them access.

Set it to `false` if you want to approve every user. Then:

1. An admin adds the user ahead of time under **Admin → Users → Add user** (they can then sign in with SSO, which links by email), or
2. users who aren't known yet see "You don't have access" (`error=no_access`) and nothing is created.

Most organisations keep it `true` and control access with IdP app assignments ("who may use the Avalok app") plus Avalok teams ("what they can see").

## How groups become access

```mermaid
flowchart LR
    G1[IdP group<br/>payments-devs] --> T1[Team: Payments]
    G2[IdP group<br/>payments-oncall] --> T1
    T1 --> P1["Policy: operator on<br/>team=payments, env in (dev, staging)"]
    T1 --> P2["Policy: viewer on<br/>team=payments, env=prod"]
```

1. A **team** lists one or more **IdP groups** (and, optionally, individual members by email).
2. Each team has **policies**: *role R on sources matching selector S*.
3. A user's access is the union of all their teams' policies. On each source, they get the **highest** role any matching policy gives.

All of this is set up under **Admin → Teams**. The full guide, with many selector examples, is [Teams and policies]({{< relref "/docs/access-control/teams-and-policies" >}}).

## Users with no access

An Observer whose groups match no team, and who isn't a viewer of any product:

- **can** sign in, and their account is created (with auto-create on);
- sees a page saying they don't have access to any logs yet, with a hint to ask their admin;
- shows up in **Admin → Users** with **0 sources**, so you can spot them.

To give them access, add one of their groups to a team, add them as a member, or add them as a viewer of a product. They don't need to sign out: the change applies within about 30 seconds.

## Checking what someone can see

**Admin → Users → (user) → Access** shows:

- the groups Avalok received at their last sign-in;
- the teams those groups matched;
- the policies that apply, including products they're assigned to directly and their built-in role;
- how many sources they can see, with a sample.

Use it when someone says "I can't see service X". Usually the group name differs slightly from the one in the team, or the source lacks the label the policy selects on.

## Disabling and removing users

| Action | Effect |
|---|---|
| **Disable** (Admin → Users) | Signs them out everywhere, closes their live tails, blocks sign-in. Their audit history stays. |
| **Delete** | Removes the account. They are recreated on their next SSO sign-in if auto-create is on, so prefer removing them from the IdP group or app assignment. |
| **Remove from the IdP** | They can't sign in. Existing sessions end at the idle or absolute timeout; sign them out in Avalok to end them now. |

{{% alert context="info" %}}
Avalok doesn't support SCIM yet. Group changes are picked up at sign-in, not pushed by the IdP. Keep `AVALOK_AUTH_SESSION_TTL` reasonable (the default is 12 hours) so changes apply within a working day even for people who never sign out.
{{% /alert %}}
