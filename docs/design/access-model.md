# Access model: access by product labels

Status: **Agreed**, ready to implement.

## 1. Goals

- One owner per layer: **Fleet → Catalog → Products → people**.
- **What someone can do depends on the product.** The same person can be a viewer on one
  product and an owner of another.
- Granting access to many products at once is one line, driven by **labels on products**.
- Access comes from **groups**. A user inherits everything from the teams their IdP groups
  map to, and nothing is given by default.
- Avalok never interprets labels or names. Customers define their label keys and values;
  Avalok matches them literally. Only reserved `avalok.io/*` system labels have meaning.

**Replaces:** the Product Owner and Observer global roles, source roles (viewer, operator,
editor), team access policies with source-label selectors, and the per-product
`owner_users`, `owner_teams` and `viewer_users` lists.

## 2. The flow

```
Admin ──► Fleet (connections, agents)
            │ browse & add
            ▼
          Catalog (services ─ sources)
            │ product rules
            ▼
          Products (created and labelled by admins)
            │ access grants (match product labels)
            ▼
          Owners ──► give viewer access on the products they own
            │
            ▼
          Viewers (Products and Tail only)
```

Admins build everything: Fleet, Catalog, products, product labels, teams, Guest accounts
and owner grants. An owner manages viewer access on their products and nothing else.

## 3. Account types

Every user has one account type. It decides platform-wide rights only; product access comes
from grants (§5).

| Type | How someone gets it | Rights |
|---|---|---|
| **Admin** | IdP group mapped to Admin, or set by an admin | Everything, on every product. Needs no grants. |
| **Auditor** | IdP group mapped to Auditor, or set by an admin | Read-only everywhere (Fleet, Catalog, Admin area, all products). Full logs on every product. Needs no grants. |
| **Member** | Belongs to at least one team (SSO), or a local account created by an admin | Only what their grants give (§5) |
| **Guest** | Local account created by an admin, with a **required expiry date** | Only what their grants give, capped at viewer and **no download** |

Sign-in:
- An SSO user's type and teams are worked out again at every sign-in from their IdP groups.
- A user who matches no role group and no team can still sign in, but gets **nothing**: no
  type and no access. They see an empty page saying *"You don't have access to any products
  yet. Ask your administrator."* Admins see these accounts under Admin → Users as
  **No access**, so they can add them to a team.
- **Local password accounts** can be Members or Guests. Only admins create them.
- When an account's expiry date passes, it's disabled and its sessions and tokens are revoked.

## 4. Products and labels

- Only **admins** create products, edit their rules (what they include), and delete them.
- Products have free-form labels (`key=value`). Only **admins** change them.
- No preset keys, no suggestions, no inference from product names. The label editor
  autocompletes only keys and values already in use on other products.
- `avalok.io/*` keys are reserved and never shown as product labels.

## 5. Access grants

A grant is: **who** + **which products** + **level** + optional **expiry**.

| Field | Values |
|---|---|
| Who | Teams and/or individual users |
| Products | A label selector over product labels (`key=value`, `key in (a, b)`, `key exists`, and the negations), **or** picked products, **or** all products |
| Level | `owner` or `viewer` |
| Expires | Optional. Expired grants are ignored and pruned. |

| Level | On matching products |
|---|---|
| `viewer` | Tail, read, search, download (Guests: no download) |
| `owner` | Everything `viewer` gives, plus manage viewer grants on that product |

**Resolution.** A user's access is the **union of every grant** that reaches them, directly
or through any of their teams. Per product, the highest level wins. Guests are capped at
viewer whatever a grant says.

Matching is evaluated when each request is handled, so new or relabelled products are
covered at once.

### Who can manage grants

| Actor | Can create |
|---|---|
| Admin | Any grant |
| Owner of a product | `viewer` grants for existing users, Guests or teams. The grant's effective set is *selector ∩ products the creator owns right now*, so it can never reach past the creator's own ownership. |

Admins only: `owner` grants, teams, Guest accounts, account types.

### Sources reached through products

Access follows the **source**. A user who can access any product that includes a source can
read that whole source. The Catalog and product pages show "in N products" on shared sources.

## 6. Safety features

- **Preview before saving.** Creating or editing a grant shows the products it matches.
  Changing product labels or rules shows *"+N people gain access, −M lose access"* and
  asks for confirmation.
- **Expiry** on grants (incidents, migrations) and on accounts (required for Guests).
- **Products with no owner** are flagged on the admin dashboard.
- Grant, label, team and account changes, and expiries, are written to the audit log.

## 7. UI

- **Admin → Access:** all grants, each shown as a sentence with its matched products
  (*"Testers can view 6 products where project in (a, b, c) and stage in (test, qa)"*).
- **Product → Access tab:** who can access this product, at which level, and through which
  grant. Owners add and remove viewer grants here.
- **User drawer:** the user's products, level on each, and the grant behind it.
- **Navigation:**
  - **Members and Guests** see Products and Tail, limited to their accessible sources.
  - **Owners** additionally get the Access tab on the products they own.
  - **Fleet, Catalog and the Admin area** are for Admins, and read-only for Auditors.

## 8. Worked example

Label keys are examples a customer chose (`project`, `stage`). Avalok gives them no meaning.

Products: `project=<p> stage=<s>` for 5 projects (a–e) × 5 stages (dev, test, qa, uat, prod).

Teams (each mapped to the IdP group of the same name):

| # | Team | Products where | Level |
|---|---|---|---|
| 1 | Owners-A | `project=a` | owner |
| 2 | Owners-B | `project=b` | owner |
| 3 | Devs-A | `project=a`, `stage in (dev, test)` | viewer |
| 4 | Testers-ABC | `project in (a, b, c)`, `stage in (test, qa)` | viewer |
| 5 | SRE | `stage in (uat, prod)` | viewer |
| 6 | vendor@example.com (Guest, expires 31 Mar) | picked: a-uat | viewer |

**A tester working on 3 projects.** Tom is in the IdP group Testers-ABC. Grant 4 gives him
viewer on a-test, a-qa, b-test, b-qa, c-test and c-qa. If he moves to project d as well,
an admin either changes grant 4's selector to `project in (a, b, c, d)`, or adds Tom to a
Testers-D team. Either way his access is the union.

**A tester on one project who owns another.** Rita is in Testers-ABC and Owners-B:
- a-test, a-qa, c-test, c-qa: **viewer**, through grant 4.
- All five b-* products: **owner**, through grant 2. On b-test and b-qa both grants match,
  and owner wins.
- She sees the Access tab only on the b-* products, and can grant viewer only there.

**A new developer** joins the IdP group Devs-A and gets a-dev and a-test at next sign-in.

**Incident access.** An Owners-A member grants a developer viewer on a-prod for 24 hours.

**A new stage or project.** Grants whose selectors match cover it at once. The create screen
lists them before saving.

**A vendor.** An admin creates a Guest account that expires on 31 March and grants it a-uat. The
vendor can tail and search a-uat only, with no download, until the account expires.

**Someone with no groups** signs in through SSO, lands on the empty "no access yet" page,
and shows up under Admin → Users as **No access**.

**A contractor without SSO.** An admin creates a local Member account and adds it to Devs-A.

## 9. Data model

"No access" isn't stored. Every account that isn't an admin, auditor or guest is stored as
`member`, and a member with no grants is shown as **No access**. It behaves the same, and
sign-in doesn't have to track team membership.

Implemented in migration `00004_access_grants.sql`:

```sql
-- users.role becomes the account type: admin | auditor | member | guest.
ALTER TABLE users ADD COLUMN expires_at timestamptz;   -- required for guests
ALTER TABLE products DROP COLUMN owner_teams;         -- replaced by grants

CREATE TABLE access_grants (
    id           text PRIMARY KEY,
    level        text NOT NULL CHECK (level IN ('owner', 'viewer')),
    scope        text NOT NULL CHECK (scope IN ('selector', 'products', 'all')),
    selector     jsonb,                          -- scope = selector, over product labels
    product_ids  text[] NOT NULL DEFAULT '{}',   -- scope = products
    team_ids     text[] NOT NULL DEFAULT '{}',
    user_ids     text[] NOT NULL DEFAULT '{}',
    expires_at   timestamptz,
    created_by   text NOT NULL,                  -- bounds owner-created grants (§5)
    note         text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);
-- access_policies is dropped.
```

Code changes:

- **`authz`:** the Subject holds the account type and a resolved map *product → level*.
  Source access becomes: the source is in an accessible product, checked with the existing
  product rule selectors. `RoleCap`, `CapGrants` and the source roles are removed, and an
  action check (tail, read, search, download, manage-access) replaces them.
- **Sign-in:** the account type comes from IdP group mapping, and teams from IdP groups. No match means no access.
- **API:**
  - `GET/POST /api/v1/access-grants`, `PUT/DELETE /api/v1/access-grants/{id}`,
    `POST /api/v1/access-grants/preview` (products a draft grant matches).
  - `GET /api/v1/products/{id}/access` (who can access a product, and through which grant).
  - `GET /api/v1/team-names` (team picker for owners).
  - Fleet and Catalog: admin writes, admin/auditor reads. Product writes: admin only.
  - Downloads need the `full` source role, which Guests never get.
- **Web:** Admin → Access, product Access tab, account expiry, navigation by access.

## 10. Migration

None. The platform has no users yet, so the old model is removed outright, with no data
conversion and no compatibility layer.

## 11. Decisions

- **Owner grants, teams, Guest accounts and account types are admin-only.**
- **Owners only manage viewer access** on products they own. They don't edit rules or labels
  and don't see the Catalog.
- **Guests** are created by admins only, must have an expiry date, and can use Tail across
  their products.
- **No default access.** Everything comes from IdP groups (teams and role mapping) or
  admin assignment. Users with no access can still sign in, and they land on an empty page.
- **Local accounts** can be Members or Guests, and only admins create them.
- **Per-product levels**, not a global Product Owner role: one person can own some products
  and view others.
