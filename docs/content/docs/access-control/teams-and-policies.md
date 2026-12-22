---
weight: 520
title: "Teams and Policies"
description: "Create teams from IdP groups and grant them roles with label selectors. Many selector examples."
icon: "policy"
---

# Teams, Policies and Selectors

{{% alert context="info" %}}
**What you'll need**

- An admin account. Auditors can look at teams but not change them.
- SSO working, and the exact names (or IDs) of the IdP groups you want to use. Check them on your own profile page after signing in.
- Sources with useful labels, such as `env`, `team` or `tier`. See [Labels]({{< relref "/docs/getting-started/concepts" >}}#labels).
{{% /alert %}}

## Create a team

1. Go to **Admin → Teams → New team**.
2. **Name:** a human name, for example `Payments`.
3. **IdP groups:** the groups whose members belong to this team, for example `payments-devs` and `payments-oncall`. Must match what the IdP sends exactly (case-sensitive; GUIDs for Entra ID).
4. **Direct members** (optional): individual users, however they sign in. Use it for [local users]({{< relref "/docs/authentication/local-admin-and-recovery" >}}), for people who aren't in the right group yet, or for IdPs that send no groups (Google).
5. **Policies:** add one or more, as below.
6. Click **Save**.

A team can mix both: people from its IdP groups and people added by hand. Group membership is re-checked at every sign-in; direct members stay until you remove them.

**Moving off SSO groups?** Open the team and choose **Add current group members as direct members**. Everyone whose last sign-in put them in one of the team's saved groups is added by hand, so they stay in the team after they switch to a password or the IdP stops sending groups.

## Add a policy

A policy is **role + selector**:

1. Click **Add policy**.
2. Pick the **role**: `viewer`, `operator` or `editor`. See [Roles]({{< relref "/docs/access-control/roles" >}}).
3. Build the **selector** with label conditions. All conditions must be true (they are ANDed).
4. Watch the **preview**: "This policy matches 42 sources", with a sample list. If it says 0, a label is probably spelled differently on the sources.
5. Optionally add a **description**, for example "Prod read-only for developers".

### Grant access to a product

Instead of a selector, a policy can grant its role on **a product**: switch the policy to **A product** and pick it. Members then get the role on every source in the product, including sources added to it later, and on shared pieces that are in several products. The preview shows how many sources that is today.

- A product with nothing in it grants nothing.
- Deleting the product deletes the policy, so it can never fall back to an empty selector, which would match everything.
- Changing what's in a product changes what the policy grants, right away. That's why Product Owners can only add sources they're editors of, and only administrators can add label rules.
- To give one person access to one product, you don't need a team: add them as a **Viewer** (or, for Product Owners, an owner) under **Product → About → People**.

{{% alert context="info" %}}
A policy never lifts someone above their [built-in role]({{< relref "/docs/access-control/roles" >}}): Observers get at most **viewer** and Auditors at most **operator**, whatever the policy says. People who need **operator** or **editor** through a team must have the Product Owner (or Admin) role.
{{% /alert %}}

## How selectors work

A selector is a list of conditions on a source's labels. A source matches when **every** condition is true.

| Operator | Meaning | Example | Matches a source labelled ... |
|---|---|---|---|
| **equals** (`match_labels`) | The label has exactly this value. | `team = payments` | `team=payments` |
| **In** | The label has one of these values. | `env In (dev, staging)` | `env=dev` or `env=staging` |
| **NotIn** | The label doesn't have any of these values, **or the label is missing**. | `env NotIn (prod)` | `env=dev`, and sources with no `env` at all |
| **Exists** | The label is present, with any value. | `pci Exists` | `pci=true`, `pci=yes`, `pci=` |
| **DoesNotExist** | The label is absent. | `restricted DoesNotExist` | anything without a `restricted` label |
| **Glob** | The label matches one of these patterns. `*` = any characters, `?` = one character. Case-sensitive. | `avalok.io/namespace Glob (checkout-*)` | `checkout-api`, `checkout-web` |

Good to know:

- **An empty selector matches every source.** That's how you grant something on everything. Use it with care.
- **Values are case-sensitive.** `env=Prod` and `env=prod` are different.
- **NotIn also matches sources that don't have the label.** If you mean "has env, and it isn't prod", add `env Exists` too.
- **A Glob or In condition fails when the label is missing.**
- **Unknown operators never match.** A typo can only *hide* sources, never reveal them.

## Labels you can select on

Every source has its own labels plus labels it inherits, plus a few **reserved** labels that Avalok sets and that can't be overridden:

| Label | Set by | Example value |
|---|---|---|
| `avalok.io/kind` | Avalok | `k8s-workload`, `object-prefix`, `file`, `journald`, `docker`, `containerd`, `iis`, `eventlog` |
| `avalok.io/connection` | Avalok: the connection's name | `eks-prod` |
| `avalok.io/agent` | Avalok: the agent's name | `web-01` |
| `avalok.io/service` | Avalok: the service's name | `payments-api` |
| `avalok.io/cluster` | Kubernetes sources: the cluster name | `eks-prod-eu` |
| `avalok.io/namespace` | Kubernetes sources: the namespace | `checkout` |
| `avalok.io/source-id`, `avalok.io/connection-id`, `avalok.io/agent-id`, `avalok.io/service-id` | Avalok: stable IDs (used by products; hidden from label pickers) | `src_3f9a…` |
| Your labels | Connections, agents, services, sources, Kubernetes annotations, agent config, cloud tags | `env=prod`, `team=payments` |

Inheritance order, lowest to highest: **connection** and **agent** labels → **service** labels → **source** labels → **reserved** labels. So put `env=prod` once on the connection for a production cluster, and every source on it inherits it. A source can override an inherited value, but nobody can override a reserved label.

## Selector examples

Each example shows the UI conditions and the same selector in JSON (as used by the API and catalog export).

### 1. A team sees its own services everywhere

*Payments developers see every Payments source, in every environment.*

`team = payments`

```json
{ "match_labels": { "team": "payments" } }
```

### 2. Read-only in production, more in dev and staging

Two policies on the same team:

| Role | Selector |
|---|---|
| viewer | `team = payments`, `env = prod` |
| operator | `team = payments`, `env In (dev, staging)` |

```json
[
  { "role": "viewer",   "selector": { "match_labels": { "team": "payments", "env": "prod" } } },
  { "role": "operator", "selector": { "match_labels": { "team": "payments" },
      "match_expressions": [ { "key": "env", "operator": "In", "values": ["dev", "staging"] } ] } }
]
```

### 3. Everything except production

`env NotIn (prod)`, `env Exists`

```json
{ "match_expressions": [
    { "key": "env", "operator": "NotIn", "values": ["prod"] },
    { "key": "env", "operator": "Exists" } ] }
```

Without `env Exists`, sources that have no `env` label at all would match too.

### 4. One Kubernetes cluster

`avalok.io/cluster = eks-prod-eu`

```json
{ "match_labels": { "avalok.io/cluster": "eks-prod-eu" } }
```

### 5. Namespaces by prefix

*The checkout team owns every namespace that starts with `checkout-`, in every cluster.*

`avalok.io/namespace Glob (checkout-*)`

```json
{ "match_expressions": [ { "key": "avalok.io/namespace", "operator": "Glob", "values": ["checkout-*"] } ] }
```

### 6. Several namespace patterns in one cluster

`avalok.io/cluster = aks-prod`, `avalok.io/namespace Glob (payments-*, billing-*)`

```json
{ "match_labels": { "avalok.io/cluster": "aks-prod" },
  "match_expressions": [ { "key": "avalok.io/namespace", "operator": "Glob", "values": ["payments-*", "billing-*"] } ] }
```

### 7. Only one connection (for example one S3 account)

`avalok.io/connection = s3-audit-archive`

```json
{ "match_labels": { "avalok.io/connection": "s3-audit-archive" } }
```

### 8. Only one kind of source

*The Windows team sees all IIS and Event Log sources.*

`avalok.io/kind In (iis, eventlog)`

```json
{ "match_expressions": [ { "key": "avalok.io/kind", "operator": "In", "values": ["iis", "eventlog"] } ] }
```

### 9. VMs from one agent group

Agents enrolled with the token labels `fleet=edge` pass them on to their sources.

`fleet = edge`, `avalok.io/kind = journald`

```json
{ "match_labels": { "fleet": "edge", "avalok.io/kind": "journald" } }
```

### 10. One specific service

`avalok.io/service = payments-api`

```json
{ "match_labels": { "avalok.io/service": "payments-api" } }
```

### 11. Exclude sensitive sources

*Everyone in Engineering sees all of dev, except sources marked `restricted`.*

`env = dev`, `restricted DoesNotExist`

```json
{ "match_labels": { "env": "dev" },
  "match_expressions": [ { "key": "restricted", "operator": "DoesNotExist" } ] }
```

### 12. Anything with a PCI label, for auditors

`pci Exists`, role **operator** (auditors often need to search and download).

```json
{ "match_expressions": [ { "key": "pci", "operator": "Exists" } ] }
```

### 13. Tiers with a single-character wildcard

`tier Glob (api-v?)` matches `api-v1` and `api-v2` but not `api-v10`.

```json
{ "match_expressions": [ { "key": "tier", "operator": "Glob", "values": ["api-v?"] } ] }
```

### 14. Platform team: editor on everything

An empty selector, role **editor**. They can tidy labels and add sources everywhere, without being admins.

```json
{ }
```

### 15. Labels from Kubernetes annotations

A deployment annotated `avalok.io/labels: "team=payments,tier=api"` gets those labels. So:

`team = payments`, `tier = api`

```json
{ "match_labels": { "team": "payments", "tier": "api" } }
```

### 16. Labels from cloud tags

An EC2 instance tagged `Team=payments` reports the fact `tag:Team=payments`. If your enrollment token or agent config maps tags to labels (for example `team=payments`), select on that label. See [VM agent]({{< relref "/docs/sources/vm-agent" >}}).

## Preview before saving

Every policy editor shows a live preview: how many sources the selector matches and a sample. Admins can also check a single user under **Admin → Users → (user) → Access**, which lists their teams, policies and visible source count.

The same preview is available in the API: `POST /api/v1/access/preview` with `{ "selector": { ... } }`.

## Patterns that scale

- **Label at the connection.** Put `env` on each connection (one per cluster, account or environment). Every source inherits it.
- **Label at the workload.** Put `team` (and optionally `tier`) in Kubernetes annotations, so teams own their own labelling.
- **One team per IdP group family**, with two or three policies (prod viewer, non-prod operator). Avoid one team per service.
- **Use `avalok.io/*` reserved labels for hard boundaries** (cluster, connection), because nobody can fake them.
- **Review with the catalog export**: `GET /api/v1/export` includes teams and policies, so you can keep a copy in git.

## Troubleshooting access

| Symptom | Check |
|---|---|
| A user sees nothing | Their profile lists their groups. Is one of them in a team? Exact spelling and case? |
| A user sees too much | **Admin → Users → Access** lists which policy matched. Look for an empty selector or a broad `NotIn`. |
| The preview shows 0 sources | Open one source you expect to match and compare its labels (including inherited ones) with the selector. |
| A new source isn't visible to the team | Does it have the label? Discovered Kubernetes sources get labels from `avalok.io/labels` on the workload. |
| A tail closed with "access revoked" | A policy, team or group changed while it was open. Expected behaviour. |
