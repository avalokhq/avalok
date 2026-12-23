---
weight: 520
title: "Teams and Access Grants"
description: "Group people into teams from IdP groups, then give teams and people owner or viewer access to products with access grants. Many selector examples."
icon: "policy"
---

# Teams and access grants

Access in Avalok flows in one direction:

```text
Admin ──► Fleet (connections, agents)
            │ browse & add
            ▼
          Catalog (services, sources)
            │ product rules
            ▼
          Products (created and labelled by admins)
            │ access grants (match product labels)
            ▼
          Owners ──► give viewer access on the products they own
            │
            ▼
          Viewers (Products, Live Tail and Files)
```

- A **team** is a group of people. It gives nothing by itself.
- An **access grant** gives teams and people a level, **owner** or **viewer**, on a set of products.

{{% alert context="info" %}}
**What you'll need**

- An admin account. Auditors can look at teams and grants but not change them.
- For SSO teams: the exact names (or IDs) of the IdP groups you want to use. Check them on your own profile page after signing in.
- Products with labels, if you want to match products by label. See [Products]({{< relref "/docs/using/products" >}}).
{{% /alert %}}

## Create a team

1. Go to **Admin → Teams → New team**.
2. **Name:** a human name, for example `Payments`.
3. **IdP groups:** the groups whose members belong to this team, for example `payments-devs` and `payments-oncall`. Must match what the IdP sends exactly (case-sensitive; GUIDs for Entra ID).
4. **Direct members** (optional): individual users, however they sign in. Use it for [local users]({{< relref "/docs/authentication/local-admin-and-recovery" >}}), Guests, people who aren't in the right group yet, or IdPs that send no groups (Google).
5. Click **Save**.

A team can mix both: people from its IdP groups and people added by hand. Group membership is re-checked at every sign-in; direct members stay until you remove them.

**Moving off SSO groups?** Open the team and choose **Add current group members as direct members**. Everyone whose last sign-in put them in one of the team's saved groups is added by hand, so they stay in the team after they switch to a password or the IdP stops sending groups.

Deleting a team removes it from every grant at once; grants that named only that team are deleted.

## Give access

Admins use **Admin → Access → Give access**. Owners, and admins, can also use **Product → Access → Give access**, which starts with that product picked.

A grant is:

| Field | What to fill in |
|---|---|
| **Teams** and **People** | Who gets access. At least one team or person. People must already have an account (Members or Guests). |
| **Which products** | **Products with labels** (a selector over product labels), **Pick products** (by hand), or **All products** (including ones created later). |
| **Level** | `viewer` or `owner`. See [Account types and levels]({{< relref "/docs/access-control/roles" >}}). Only admins can choose `owner`. |
| **Access ends** | Optional. The grant is removed at the end of that day. Use it for incidents, migrations or temporary help. |
| **Note** | Optional. Why this access exists. |

The editor previews which products the grant covers today. A selector that matches no product yet is allowed: the grant applies as soon as a product gets those labels.

A user's access is the **union of every grant** that reaches them, directly or through any of their teams. Per product, the highest level wins. Matching is evaluated on every request, so a new or relabelled product is covered (or uncovered) at once, and open live tails close within seconds when someone loses access.

### What owners can do

An owner of a product sees its **Access** tab: who has access, at which level and through which grant. There they can give **viewer** access to existing users, Guests and teams, and change or remove the grants they made.

An owner's grant is **bounded by what they own**. It only ever covers products the owner owns at the time of each check, whatever its selector says. If an admin removes their ownership of a product, the viewers they added there lose access to it too; the grant shows **Not in effect** on that product.

Owners can't make anyone an owner, can't create teams or Guest accounts, and can't change product labels or rules.

### Admin → Access

**Admin → Access** lists every grant as a sentence, with the products it matches, and can be filtered by level. It warns about **products with no owner**: nobody but an admin can give access to those.

## How selectors work

A grant's selector is a list of conditions on **product labels**. A product matches when **every** condition is true. Product labels are free-form `key=value` pairs that admins set under **Product → About**; Avalok gives the keys and values no meaning and matches them literally.

| Operator | Meaning | Example | Matches a product labelled ... |
|---|---|---|---|
| **equals** (`match_labels`) | The label has exactly this value. | `project = abc` | `project=abc` |
| **In** | The label has one of these values. | `stage In (dev, test)` | `stage=dev` or `stage=test` |
| **NotIn** | The label doesn't have any of these values, **or the label is missing**. | `stage NotIn (prod)` | `stage=dev`, and products with no `stage` at all |
| **Exists** | The label is present, with any value. | `pci Exists` | `pci=true`, `pci=yes`, `pci=` |
| **DoesNotExist** | The label is absent. | `restricted DoesNotExist` | anything without a `restricted` label |
| **Glob** | The label matches one of these patterns. `*` = any characters, `?` = one character. Case-sensitive. | `project Glob (shop-*)` | `shop-web`, `shop-api` |

Good to know:

- **A selector needs at least one condition.** To cover every product, choose **All products** instead.
- **Values are case-sensitive.** `stage=Prod` and `stage=prod` are different.
- **NotIn also matches products that don't have the label.** If you mean "has stage, and it isn't prod", add `stage Exists` too.
- **A Glob or In condition fails when the label is missing.**
- **Unknown operators never match.** A typo can only *hide* products, never reveal them.

## Examples

The label keys below are made-up choices for these examples. Say you label each product with `project=<name>` and `stage=<name>`, for five projects (`a` to `e`) and five stages (`dev`, `test`, `qa`, `uat`, `prod`). Your own keys and values can be anything.

| Who (each team mapped to the IdP group of the same name) | Which products | Level |
|---|---|---|
| Owners-A | `project = a` | owner |
| Owners-B | `project = b` | owner |
| Devs-A | `project = a`, `stage In (dev, test)` | viewer |
| Testers-ABC | `project In (a, b, c)`, `stage In (test, qa)` | viewer |
| SRE | `stage In (uat, prod)` | viewer |
| vendor@example.com (Guest, account expires 31 March) | picked: `a-uat` | viewer |

The Testers-ABC selector in JSON (as used by the API):

```json
{ "match_expressions": [
    { "key": "project", "operator": "In", "values": ["a", "b", "c"] },
    { "key": "stage",   "operator": "In", "values": ["test", "qa"] } ] }
```

- **A tester on three projects.** Tom is in the IdP group Testers-ABC, so he can view `a-test`, `a-qa`, `b-test`, `b-qa`, `c-test` and `c-qa`. If he joins project `d` too, either change the selector to `project In (a, b, c, d)`, or add Tom to a Testers-D team. Either way his access is the union.
- **Viewer on some products, owner of others.** Rita is in Testers-ABC and Owners-B. She is a viewer on the `a` and `c` test and qa products, and owner of all five `b` products (on `b-test` and `b-qa` both grants match, and owner wins). She sees the **Access** tab only on the `b` products.
- **A new developer** joins the IdP group Devs-A and can view `a-dev` and `a-test` at their next sign-in.
- **Incident access.** Someone in Owners-A opens `a-prod → Access → Give access`, picks a developer, and sets **Access ends** to tomorrow.
- **A new product.** An admin creates `e-qa` with the labels `project=e`, `stage=qa`. Every grant whose selector matches covers it at once.
- **A vendor.** An admin creates a Guest account that expires on 31 March and grants it `a-uat`. The vendor can tail and search `a-uat` only, with no downloads, until the account expires.

## Check who has access

- **Product → Access** lists everyone who can access a product, at which level and through which grant.
- **Admin → Users → (user)** lists the user's products, their level on each, and whether it comes **through team X** or was **granted directly**.
- Changing a product's labels under **Product → About** shows which grants start or stop covering it before you save.

In the API: `POST /api/v1/access-grants/preview` returns the products a draft grant covers, and `GET /api/v1/products/{id}/access` who can access a product. See the [REST API]({{< relref "/docs/api/rest" >}}#access-grants).

## Troubleshooting access

| Symptom | Check |
|---|---|
| A user sees "You don't have access to any products yet" | No grant reaches them. Their profile lists their groups: is one of them in a team, and does a grant name that team? Exact spelling and case? |
| A user sees too much | **Admin → Users → (user)** shows which grant gives each product. Look for **All products** or a broad `NotIn`. Remember that access to a product gives every source in it, including shared ones. |
| The preview shows 0 products | Open a product you expect to match and compare its labels with the selector. |
| An owner's viewer grant shows **Not in effect** | The owner who made it no longer owns that product. |
| A tail closed with "access revoked" | A grant, team, group, product label or rule changed while it was open. Expected behaviour. |
