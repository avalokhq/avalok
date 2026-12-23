---
weight: 705
title: "Products"
description: "Put everything a product runs on in one place, from any cluster, server, storage account or Windows host."
icon: "inventory_2"
---

# Products

A **product** is a named container for everything one product runs on, wherever it runs. For example:

| Where | What |
|---|---|
| Cluster 1 | 15 microservices in the `shop` namespace |
| Cluster 2 | 10 microservices in `shop-eu` |
| A Linux server | 5 services' logs, through its agent |
| Azure Blob | 2 archive containers |
| A Windows host | 1 IIS site |

You don't tag each of those. You tell the product **what it contains** with a few rules, and Avalok works out the rest. New workloads that appear in a namespace or on a server join the product automatically.

Products sit next to the [catalog]({{< relref "/docs/using/catalog" >}}): services, labels and **Group by** keep working exactly as before.

## Shared pieces belong to several products

One source can be in any number of products. A common case is a shared gateway:

```text
aks-nonprod
├── namespace abc-dev        → product abc-dev
├── namespace abc-test       → product abc-test
└── namespace oauth-nonprod  → products abc-dev AND abc-test
```

Create `abc-dev` with the namespaces `abc-dev` and `oauth-nonprod`, and `abc-test` with `abc-test` and `oauth-nonprod`. The gateway appears in both, and nothing on the gateway itself has to change. Source labels can't do this, because a label has one value: `product=abc-dev` or `product=abc-test`, never both.

Product names are just names: Avalok reads nothing into them. Split products however your organisation thinks about access, because access is given per product.

## Create a product

Administrators click **Products › New product** and give it a name, such as `abc-dev`. That's enough: you get an empty container. Then open **What's in it** and add what the product runs on.

## Product labels

Under **About**, administrators give a product free-form **labels** (`key=value`), for example `project=abc` and `stage=dev` if those are the words your organisation uses. Access grants match products by these labels, so one grant can cover many products, including ones created later. See [Teams and access grants]({{< relref "/docs/access-control/teams-and-access" >}}).

- Avalok gives label keys and values no meaning and offers no preset keys. The editor only suggests keys and values already used on other products.
- `avalok.io/*` keys are reserved and can't be used as product labels.
- Before you save a label change, Avalok shows which grants **start** or **stop** covering the product, so you see who gains or loses access.

## What's in it: rules

Each rule adds sources. A source is in the product when **any** rule matches it.

| Add | Adds | Typical use |
|---|---|---|
| **Namespace** | Every workload in one namespace of a cluster (a Kubernetes connection or an in-cluster agent), including ones deployed later. | A product that lives in one or more namespaces. |
| **Whole connection** | Everything from one cluster, server, storage account or Windows host connection. | A cluster or bucket dedicated to the product. |
| **Whole agent** | Everything an agent on a VM, or in a cluster, reports. | A product's own servers. |
| **Service** | Every source of one service, wherever it runs. | A service that's part of the product. |
| **Single sources** | The sources you tick in the source finder. | One archive, one IIS site, one log file. |
| **Label rule** | Every source whose labels match a selector, now and later. | Your own source labels, when they already describe the product. |

Only administrators add and change rules. Every rule shows how many sources it adds, and the dialog previews it before you save. Rules point at IDs, so renaming a connection, agent or service doesn't break a product. If you delete what a rule points at, the rule goes with it.

## Using a product

- **Products** in the sidebar shows a card per product you can access: its sources and services, the kinds of places it draws from, health, and a **Tail** button. Switch to the list layout (top right) for one row per product, as in the catalog.
- The toolbar works like the catalog's:
  - search by name, description or label;
  - **Labels** to filter by product labels (or click a label on a card);
  - health chips with counts;
  - **Owner** / **Viewer** chips for your access level (members and guests);
  - sort by name, health (worst first) or most sources.

  Filters stay in the address, so you can share a filtered view.
- A product's page lists its **Sources** from everywhere, with where each lives (`aks-nonprod › oauth-nonprod`) and its service.
- **Tail product** opens every source of the product in one live tail pane (`/tail?product=<id>`). To pick a subset, use the **Product** filter at the top of the source finder in [Live tail]({{< relref "/docs/using/live-tail" >}}) and [Files]({{< relref "/docs/using/files" >}}).
- In the catalog (admins and auditors), **Group › Product** groups services by product. A service with sources in two products shows under both, and shared sources show **in N products**.
- **Ctrl+K** finds products by name.

## Who can do what

| Who | Can |
|---|---|
| Administrators | Create, rename and delete products, change their labels and rules, and give anyone **owner** or **viewer** access. |
| Auditors | See every product, read-only. |
| **Owners** of the product | Everything viewers can do. On the product's **Access** tab: see who has access and through which grant, give **viewer** access to existing users, Guests and teams, and remove the grants they made. |
| **Viewers** of the product | Live tail, read, search and download its sources (Guests: no download). |
| Everyone else | Don't see the product. |

Owner and viewer come from [access grants]({{< relref "/docs/access-control/teams-and-access" >}}). Access to a product gives **every source in it**: a shared source, like the gateway above, can be read in full by anyone with access to any product it's in.

Members and Guests see **Products**, **Live Tail** and **Files**, limited to their products. The Catalog and the Fleet are for admins and auditors.

The **Access** tab warns when a product has no owner: then only administrators can give access to it.

Deleting a product removes only the product. Its sources, services and connections stay. Grants matched by its labels stay; grants that picked only this product are removed.
