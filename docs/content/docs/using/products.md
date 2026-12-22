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

Create `abc-dev` with the namespaces `abc-dev` and `oauth-nonprod`, and `abc-test` with `abc-test` and `oauth-nonprod`. The gateway appears in both, and nothing on the gateway itself has to change. Labels can't do this, because a label has one value: `product=abc-dev` or `product=abc-test`, never both.

Keep environments as separate products (`abc-dev`, `abc-test`, `abc-prod`). Inside a product you can still group by the `env` label.

## Create a product

Administrators click **Products › New product** and give it a name, such as `abc-dev`. That's enough: you get an empty container. Then open **What's in it** and add what the product runs on.

## What's in it: rules

Each rule adds sources. A source is in the product when **any** rule matches it.

| Add | Adds | Typical use |
|---|---|---|
| **Namespace** | Every workload in one namespace of a cluster (a Kubernetes connection or an in-cluster agent), including ones deployed later. | A product that lives in one or more namespaces. |
| **Whole connection** | Everything from one cluster, server, storage account or Windows host connection. | A cluster or bucket dedicated to the product. |
| **Whole agent** | Everything an agent on a VM, or in a cluster, reports. | A product's own servers. |
| **Service** | Every source of one service, wherever it runs. | A service that's part of the product. |
| **Single sources** | The sources you tick in the source finder. | One archive, one IIS site, one log file. |
| **Label rule** | Every source whose labels match a selector, now and later. Administrators only. | `team=abc, env=dev` when labels already describe the product. |

Every rule shows how many sources you can see that it adds, and the dialog previews it before you save. Rules point at IDs, so renaming a connection, agent or service doesn't break a product. If you delete what a rule points at, the rule goes with it.

## Using a product

- **Products** in the sidebar shows a card per product: its sources and services, the kinds of places it draws from, and health.
- A product's page lists its **Sources** from everywhere, with where each lives (`aks-nonprod › oauth-nonprod`) and its service.
- **Tail product** opens every source you can read in one live tail pane (`/tail?product=<id>`). To pick a subset, use the **Product** filter at the top of the source finder in [Live tail]({{< relref "/docs/using/live-tail" >}}) and [Files]({{< relref "/docs/using/files" >}}).
- In the catalog, **Group › Product** groups services by product. A service with sources in two products shows under both.
- **Ctrl+K** finds products by name.

## Who can do what

| Who | Can |
|---|---|
| Administrators | Create, rename and delete products, choose **Product Owners** and **owner teams**, and change anything in them, including label rules. |
| [Product Owners]({{< relref "/docs/access-control/roles#product-owners" >}}) of the product (added under **About → People**, or Product Owners in an owner team) | Get **operator** on its sources. Change the display name, description, labels and rules: a rule they add may only cover sources they're **editors** of, and they can't add label rules, because those can match sources that appear later anywhere. Add and remove its **Viewers**. |
| Viewers of the product | Get **viewer** on its sources. |
| Everyone else | See a product once they can see at least one of its sources, and only the sources they can see. |

Apart from Product Owners and Viewers, products don't give access by themselves: you only see sources your teams' policies allow. To grant access through a product, see [Grant access to a product]({{< relref "/docs/access-control/teams-and-policies#grant-access-to-a-product" >}}).

Deleting a product removes only the product. Its sources, services and connections stay, but team policies that grant access through it are removed.
