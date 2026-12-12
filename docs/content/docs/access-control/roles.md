---
weight: 510
title: "Roles"
description: "What viewer, operator, editor and admin can do."
icon: "badge"
---

# Roles

There are three roles a policy can grant, plus the global **admin**. Each role includes everything the role before it can do.

**viewer** < **operator** < **editor** < admin

| Action | viewer | operator | editor | admin |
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
| Manage teams, policies, users and sessions | | | | ✓ |
| Configure SSO and settings | | | | ✓ |
| Read and export the audit log | | | | ✓ |
| Diagnostics and support bundle | | | | ✓ |
| See every source, regardless of policies | | | | ✓ |

## Choosing a role

| Role | Typical use |
|---|---|
| **viewer** | Developers on their own services in production. Support staff. Anyone who only needs to watch logs. |
| **operator** | On-call engineers, who need to search and download a whole day's logs. Developers in dev and staging. |
| **editor** | Team leads or platform engineers who keep a team's catalog tidy: labels, service grouping, adding new buckets or files. |
| **admin** | The platform team that runs Avalok. Keep it small. |

Why are download and search separate from viewing? Downloading moves data out of Avalok, and searching across many large files can be expensive on object storage. Both are audited (`file.download`, `file.search`), and in many organisations they need a stronger reason than watching a live tail.

## Notes

- **Admin is never granted by a policy.** It comes only from `AVALOK_AUTH_ADMIN_GROUPS`, `AVALOK_AUTH_ADMIN_EMAILS`, the UI toggle, or the local `admin` account. See [Groups and admins]({{< relref "/docs/authentication/groups-and-admins" >}}).
- **An editor can't escalate.** When an editor creates or relabels a source, the result must still match one of their editor policies. They can't label a source `team=payments` unless a policy already gives them editor on `team=payments`.
- **Roles are per source.** The same person can be an operator on `env=dev` and a viewer on `env=prod`. The UI shows your role on each source, and hides buttons you can't use.
- **Discovered sources** (from Kubernetes annotations) can only have their labels and service changed in the UI; the rest is owned by the annotation.
