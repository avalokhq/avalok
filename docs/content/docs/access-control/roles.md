---
weight: 510
title: "Roles"
description: "The four built-in roles (Admin, Auditor, Product Owner, Observer) and the viewer, operator and editor roles that policies grant on sources."
icon: "badge"
---

# Roles

Access in Avalok has two layers:

1. Every user has one **built-in role**: **Admin**, **Auditor**, **Product Owner** or **Observer**. It decides what they can do in Avalok itself, and the most they can ever get on a log source.
2. **Teams** and **products** grant a **source role** (**viewer**, **operator** or **editor**) on the sources they match. They decide *which* logs someone sees.

## Built-in roles

| Role | In short |
|---|---|
| **Admin** | Everything: every log, users, teams, sign-in, settings, the fleet. |
| **Auditor** | Reads every log (as operator) and the audit log, and sees users, teams, sign-in, settings and diagnostics **read-only**. Changes nothing. |
| **Product Owner** | Works with the logs of the products assigned to them (as operator), edits those products and chooses who can view them. |
| **Observer** | Views only the logs assigned to them, through a team or a product. The default for new users. |

| Can… | Admin | Auditor | Product Owner | Observer |
|---|:-:|:-:|:-:|:-:|
| Read every log, whatever teams say | ✓ | ✓ | | |
| Logs reached through teams and products, at most | — | operator | editor | viewer |
| Edit assigned products and choose their viewers | ✓ | | ✓ | |
| Look up people (to add them to a product) | ✓ | ✓ | ✓ | |
| See the Admin area (users, teams, sign-in, settings, diagnostics) | ✓ | read-only | | |
| Read and export the audit log | ✓ | ✓ | | |
| Add and change users, teams, sign-in and settings | ✓ | | | |
| Create products, manage connections and agents | ✓ | | | |
| Download the support bundle and configuration export | ✓ | | | |

Set the role under **Admin → Users → (user) → Role**, when you add a user, or from your identity provider with `admin_groups`, `auditor_groups` and `product_owner_groups` (see [Groups and admins]({{< relref "/docs/authentication/groups-and-admins" >}})). **Admin → Teams & access → Built-in roles** shows this table as your server applies it.

### The role caps what teams can grant

A policy can't lift someone above their built-in role. An **Observer** in a team whose policy says *editor on env=dev* gets **viewer** there. A **Product Owner** reaches at most **editor**. That way, putting someone in the wrong team never gives them more than their role allows.

### Upgrading from the admin flag

Before built-in roles, Avalok only knew admins and everyone else. On upgrade, admins become **Admin**, and anyone who is in a team (directly or through an IdP group) that grants **operator** or **editor**, or that owns a product, becomes a **Product Owner**, so nobody loses access to the role cap. Everyone else becomes an **Observer**. Review the result under **Admin → Users**, filtered by role.

### Product Owners

A Product Owner owns a product when an admin adds them under **Product → About → People → Product Owners**, or when they're in one of the product's **owner teams**. On the products they own they:

- get **operator** on every source of the product (search and download included);
- can change the product's name, description, rules and pinned services (only with sources they can already edit);
- can add and remove the product's **Viewers**: people (usually Observers) who then see that product's logs as viewer.

Only admins create and delete products and choose Product Owners.

## Source roles

Policies grant one of three roles on the sources they match. Each includes everything the role before it can do.

**viewer** < **operator** < **editor**

| Action | viewer | operator | editor | Admin |
|---|:-:|:-:|:-:|:-:|
| See the service and source in the catalog | ✓ | ✓ | ✓ | ✓ |
| Live tail | ✓ | ✓ | ✓ | ✓ |
| Browse and read files (object storage, VM files, IIS) | ✓ | ✓ | ✓ | ✓ |
| **Download** files | | ✓ | ✓ | ✓ |
| **Search** inside files | | ✓ | ✓ | ✓ |
| Edit the labels and description of matching services and sources | | | ✓ | ✓ |
| Create services and sources, if the new labels match their selector | | | ✓ | ✓ |
| See connections and use **Add sources** on them | | | ✓ | ✓ |
| Create, edit and delete connections | | | | ✓ |
| Enroll and revoke agents | | | | ✓ |

### Choosing a source role

| Role | Typical use |
|---|---|
| **viewer** | Developers on their own services in production. Support staff. Anyone who only needs to watch logs. |
| **operator** | On-call engineers, who need to search and download a whole day's logs. Developers in dev and staging. |
| **editor** | Team leads or platform engineers who keep a team's catalog tidy: labels, service grouping, adding new buckets or files. |

Why are download and search separate from viewing? Downloading moves data out of Avalok, and searching across many large files can be expensive on object storage. Both are audited (`file.download`, `file.search`), and in many organisations they need a stronger reason than watching a live tail.

## Notes

- **Admin is never granted by a policy.** It comes from `admin_groups`, `admin_emails`, the role set under **Admin → Users**, or the local `admin` account. With **admin registration blocked** (the default), new users can't start as admins; see [Local users]({{< relref "/docs/authentication/local-admin-and-recovery" >}}).
- **An editor can't escalate.** When an editor creates or relabels a source, the result must still match one of their editor policies. They can't label a source `team=payments` unless a policy already gives them editor on `team=payments`.
- **Source roles are per source.** The same person can be an operator on `env=dev` and a viewer on `env=prod`. The UI shows your role on each source, and hides buttons you can't use.
- **Discovered sources** (from Kubernetes annotations) can only have their labels and service changed in the UI; the rest is owned by the annotation.
