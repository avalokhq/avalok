---
weight: 510
title: "Account types and levels"
description: "The four account types (Admin, Auditor, Member, Guest) and the owner and viewer levels that access grants give on products."
icon: "badge"
---

# Account types and levels

Access in Avalok has two layers:

1. Every user has one **account type**: **Admin**, **Auditor**, **Member** or **Guest**. It decides what they can do in Avalok itself.
2. **Access grants** give Members and Guests a **level** (**owner** or **viewer**) on products. They decide *which* logs someone sees. See [Teams and access grants]({{< relref "/docs/access-control/teams-and-access" >}}).

The same person can be a viewer on one product and an owner of another.

## Account types

| Type | How someone gets it | In short |
|---|---|---|
| **Admin** | An IdP group in `admin_groups`, an email in `admin_emails`, or set by an admin | Everything, on every product: the Fleet, the Catalog, products, users, teams, access grants, sign-in and settings. Needs no grants. |
| **Auditor** | An IdP group in `auditor_groups`, or set by an admin | Reads everything without changing anything: every product's logs (including downloads), the Fleet, the Catalog, the audit log, and the Admin area (users, teams, access grants, sign-in, settings, diagnostics). Needs no grants. |
| **Member** | The default for SSO users and local accounts | Only what access grants give them, as owner or viewer of products. |
| **Guest** | A local account an admin creates, with a **required expiry date** | Only what access grants give them, always as viewer, and **no downloads**. |

| Can… | Admin | Auditor | Member | Guest |
|---|:-:|:-:|:-:|:-:|
| Read every product's logs, without grants | ✓ | ✓ | | |
| Tail, read and search the products granted to them | ✓ | ✓ | ✓ | ✓ |
| Download files | ✓ | ✓ | ✓ | |
| Re-check a source's health (**Check now**) | ✓ | ✓ | ✓ | |
| Own products and give viewer access to them (through an owner grant) | ✓ | | ✓ | |
| See the Fleet and the Catalog | ✓ | read-only | | |
| See the Admin area (users, teams, access, sign-in, settings, diagnostics) | ✓ | read-only | | |
| Read and export the audit log | ✓ | ✓ | | |
| Create products, change their labels and rules | ✓ | | | |
| Add and change users, teams, owner grants, sign-in and settings | ✓ | | | |
| Manage connections and agents | ✓ | | | |
| Download the support bundle and configuration export | ✓ | | | |

Set the type under **Admin → Users → (user)**, when you add a user, or from your identity provider with `admin_groups` and `auditor_groups` (see [Groups and admins]({{< relref "/docs/authentication/groups-and-admins" >}})). **Built-in roles** on **Admin → Teams** and **Admin → Access** shows this table as your server applies it.

### No access yet

A Member that no access grant reaches can still sign in. They see *"You don't have access to any products yet. Ask your administrator."* **Admin → Users** marks them **No access**, so you can add them to a team or grant them access directly.

### Guests

Guests are for people outside your organisation, such as a vendor or an external auditor. Only admins create them, as local accounts, and every Guest needs an expiry date. A Guest can use Live Tail and Files across the products granted to them, and search inside files, but never download. They see each source's health but can't run **Check now**, which opens a new connection to the target. A grant that says `owner` still gives a Guest only `viewer`.

### Account expiry

Any account can have an **Account expires** date (required for Guests), set when you add the user or later in the user drawer. When it passes, sign-in, sessions and API tokens stop working at once, and a background job disables the account and records `user.expire` in the audit log.

## Levels on a product

| Level | On the products a grant matches |
|---|---|
| **viewer** | See the product. Live tail, browse and read files, search inside files and download them (Guests: no download). |
| **owner** | Everything a viewer can do, plus the product's **Access** tab: give **viewer** access to existing users, Guests and teams, and remove the grants they created. |

A user's access is the **union of every grant** that reaches them, directly or through any of their teams. Per product, the highest level wins.

Owners only manage access. They don't change a product's name, labels or rules, and they don't see the Catalog or the Fleet. Only admins create **owner** grants.

### Access follows the source

Anyone with access to a product can read **every source in it**, wherever that source is shared. If an auth gateway is in products `shop` and `billing`, a viewer of `shop` can read the whole gateway, including lines that concern `billing`. Admins and auditors see **in N products** on shared sources, so they can spot this.

Why are download and search separate actions? Downloading moves data out of Avalok, and searching across many large files can be expensive on object storage. Both are audited (`file.download`, `file.search`).

## Notes

- **Admin is never granted by an access grant.** It comes from `admin_groups`, `admin_emails`, the type set under **Admin → Users**, or the local `admin` account. With **admin registration blocked** (the default), new users can't start as admins; see [Local users]({{< relref "/docs/authentication/local-admin-and-recovery" >}}).
- **Owners can't escalate.** An owner's grant only ever covers products the owner owns at the time of each check. If they stop owning a product, the viewers they added there lose that access too.
- **Nothing is given by default.** A user sees a product only through a grant, or by being an Admin or Auditor.
- **Services follow their sources.** A service is visible only to people who can see at least one of its sources. Filtering or grouping by a product you can't access behaves like an unknown product.
