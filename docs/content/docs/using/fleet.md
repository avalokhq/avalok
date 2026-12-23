---
weight: 740
title: "Fleet"
description: "Manage connections, agents, enrollment tokens and sources."
icon: "lan"
---

# Fleet

**Fleet** is where admins manage where logs come from. Auditors see it read-only; Members and Guests don't see it. It has three tabs.

## Connections

A connection is one place Avalok can reach: a Kubernetes cluster, a cloud storage account, an SSH or WinRM host.

| Action | How |
|---|---|
| Add | **Add connection**, pick a kind, fill in the form. Each field has help text, and the source pages ([Kubernetes]({{< relref "/docs/sources/kubernetes" >}}), [S3]({{< relref "/docs/sources/s3" >}}), ...) explain every field. |
| Test | **Test** runs step-by-step checks and shows a hint for any failing step. Test before saving, and after changing credentials. |
| Add sources | **Add sources** browses the connection and lets you import many sources at once, with a suggested service and labels. |
| Label | Labels on a connection (for example `env=prod`) are inherited by all its sources. |
| Edit credentials | Secret fields show as set but are never displayed. Leave them empty to keep the current value, or type a new one. If you change where the connection points (host, port, server, endpoint, storage account, jump host, TLS or host-key checks, CA), enter the password or key again: the saved secret is never sent to a new address. |
| Delete | Avalok refuses while sources still use the connection, and lists them. Delete or move those sources first. |

## Agents

Agents are VMs or remote clusters running `avalok-agent`. See [VM agent]({{< relref "/docs/sources/vm-agent" >}}).

| Column or action | Meaning |
|---|---|
| **Status** | Online (connected now), offline (last seen ...), or **Revoked**. |
| **Version** | The agent's version. **Update available** when it's older than the server. |
| Agent details: **Overview, Facts, Allowed paths, Settings** | OS, cloud facts and tags, the allow-list summary the agent reported, and its name and labels. |
| **Browse & add logs** | Browses what the agent may read (files, journald units, containers, IIS sites, Event Log channels, or namespaces and workloads in cluster mode) and adds the logs you pick as sources. The agent must be online. |
| **Enroll agents** | Creates an enrollment token and shows the install commands for Linux, Windows, SSM and Azure. |
| **Revoke** | Disconnects the agent and invalidates its identity immediately. The agent stops trying to enroll itself, and the same machine can't enroll again with the token it used while the revoked agent exists. |
| **Delete** | Removes a revoked agent and its record. After that the machine can enroll again. |

### Enrollment tokens

The list shows each token's name, prefix (`ave_abcd...`), uses (for example `3 / 10`), expiry and creator. **Revoke** stops new enrollments with it; agents already enrolled are not affected. Create short-lived tokens for rollouts and revoke them when done.

## Sources

Every source in Avalok, with filters by kind, connection, agent, service, label and health. From here you can:

- add a source by hand,
- move sources to another service,
- delete sources.

Discovered Kubernetes sources only allow changes to labels and service.

## Export the catalog

Admins can export the catalog (connections without their secrets, services, sources and teams; products and access grants aren't included) as YAML with `GET /api/v1/export`, for example to review changes in git.
