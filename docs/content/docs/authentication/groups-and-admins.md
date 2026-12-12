---
weight: 430
title: "Groups and Admins"
description: "How IdP groups become Avalok teams and admins, automatic user creation, and what users with no access see."
icon: "groups"
---

# Groups and Admins

Avalok never asks you to manage users one by one. Your identity provider already knows who is in which group; Avalok reads those groups at every sign-in and turns them into permissions.

## Who is an admin?

An **admin** can do everything: manage connections, agents, teams, SSO, settings, and see every log. A user is an admin if **any** of these is true:

| Source | How to set it | Good for |
|---|---|---|
| **Admin groups** | `AVALOK_AUTH_ADMIN_GROUPS=platform-admins,sre-leads` | The normal way. Managed in your IdP. |
| **Admin emails** | `AVALOK_AUTH_ADMIN_EMAILS=alice@example.com,bob@example.com` | Bootstrapping, before groups are set up, or IdPs that don't send groups (Google). |
| **Set in the UI** | **Admin → Users → (user) → Admin** | One-off exceptions. |
| **The local `admin` account** | Always an admin. | Setup and emergencies. |

Notes:

- Admin groups and emails are checked at **every** sign-in. Remove someone from the group in the IdP and they stop being an admin the next time they sign in. To take effect immediately, also sign them out under **Admin → Users → Sessions**.
- If someone is an admin because of an admin group, the **Admin** toggle in the UI is locked for them. Change the group membership instead.
- Group names must match **exactly** what the IdP sends, including case. Entra ID sends group object IDs (GUIDs), so use the GUID there: `AVALOK_AUTH_ADMIN_GROUPS=8c3e7a10-1b2c-4d5e-8f90-123456789abc`.
- **App roles count as groups.** Avalok also reads the IdP's roles (Entra ID's `roles` claim or SAML role attribute, or the `roles_claim` / `roles_attribute` you set) and merges them with the groups. So `AVALOK_AUTH_ADMIN_GROUPS=Avalok.Admin` makes everyone with that app role an admin.
- Email matching is case-insensitive.

On Helm, set these as values (see [Helm values]({{< relref "/docs/configuration/helm-values" >}})). With Docker or Podman, add them to `.env` and run `docker compose up -d`.

## Automatic user creation (JIT)

With `AVALOK_AUTH_AUTO_CREATE_USERS=true` (the default), anyone your IdP lets through becomes an Avalok user on first sign-in. That is safe because **a new user sees nothing** until a team grants them access.

Set it to `false` if you want to approve every user. Then:

1. An admin creates the user ahead of time under **Admin → Users**, or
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

1. A **team** lists one or more **IdP groups** or app roles (and, optionally, individual members by email).
2. Each team has **policies**: *role R on sources matching selector S*.
3. A user's access is the union of all their teams' policies. On each source, they get the **highest** role any matching policy gives.

All of this is set up under **Admin → Teams**. The full guide, with many selector examples, is [Teams and policies]({{< relref "/docs/access-control/teams-and-policies" >}}).

## Users with no access

A user whose groups match no team:

- **can** sign in, and their account is created (with auto-create on);
- sees a page saying they don't have access to any logs yet, listing the groups and roles the IdP sent, so they can pass them to their admin;
- shows up in **Admin → Users** with **0 sources**, so you can spot them.

To give them access, add one of their groups to a team, or add them as a member. They don't need to sign out: the change applies within about 30 seconds.

## Checking what someone can see

**Admin → Users → (user) → Access** shows:

- the groups Avalok received at their last sign-in;
- the teams those groups matched;
- the policies that apply;
- how many sources they can see, with a sample.

Use it when someone says "I can't see service X". Usually the group name differs slightly from the one in the team, or the source lacks the label the policy selects on.

**Admin → Users → (user) → Sign-in details** goes one step back: it shows every attribute (SAML) or claim (OIDC) the IdP sent at the last SSO sign-in, which ones Avalok used for groups and roles, and warnings such as a missing groups attribute or Entra ID's group overage. If the groups are in an attribute Avalok didn't pick up, copy its name from there into the provider's **Groups attribute** or **Roles attribute**.

## Disabling and removing users

| Action | Effect |
|---|---|
| **Disable** (Admin → Users) | Signs them out everywhere, closes their live tails, blocks sign-in. Their audit history stays. |
| **Delete** | Removes the account. They are recreated on their next SSO sign-in if auto-create is on, so prefer removing them from the IdP group or app assignment. |
| **Remove from the IdP** | They can't sign in. Existing sessions end at the idle or absolute timeout; sign them out in Avalok to end them now. |

{{% alert context="info" %}}
Avalok doesn't support SCIM yet. Group changes are picked up at sign-in, not pushed by the IdP. Keep `AVALOK_AUTH_SESSION_TTL` reasonable (the default is 12 hours) so changes apply within a working day even for people who never sign out.
{{% /alert %}}
