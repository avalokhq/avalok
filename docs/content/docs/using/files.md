---
weight: 730
title: "Files"
description: "Browse, read, search and download log files in object storage and on VMs."
icon: "folder_open"
---

# Files

Sources that contain files (S3, Azure Blob, Azure Files, GCS, VM agents, SSH and WinRM hosts, IIS) can be browsed like a folder tree. Open one from a service with **Browse files**, or from **Browse files** in the sidebar:

- the page lists only sources that have files, grouped by service, with the same search and filters (product, `env`, `team`, kind, health) as [live tail]({{< relref "/docs/using/live-tail" >}}#finding-20-sources-among-1000-services);
- **Recent** reopens a source you browsed lately, at the folder or file you were on.

While reading, **Hide folders** gives the file the whole width, and the folder panel can be resized by dragging its edge (or with the arrow keys). The **text size** button (S, M, L, XL, plus a **Line numbers** switch) and **Striped rows** in the file toolbar are shared with live tail. Line numbers here are the line's real position in the file.

| Action | Who | Notes |
|---|---|---|
| **Browse** | everyone with access | Folders and files under the source's prefix or allowed paths, with size and modified time. |
| **Read** | everyone with access | Opens the file at the **end** (the newest lines), 500 lines at a time. Scroll up to load earlier pages, or jump to the start. `.gz` files are decompressed for you. Audited as `file.read`. |
| **Search** | everyone with access | Finds lines in one file or a whole folder. Audited as `file.search`. |
| **Download** | everyone with access, except Guests | Downloads the original file, unchanged. Audited as `file.download`. |
| **Tail** | everyone with access | Live-tails the file you're looking at. |

## Search

1. Open a folder (or a file) and click **Search**.
2. Type text, or turn on **Regular expression**.
3. Results show the file, line number and the matching line. Click one to open the file there.

Search reads the files at the source, so keep it focused:

| Limit | Value | Tip |
|---|---|---|
| Files scanned per search (object storage) | 10,000 | Search a date folder, not the whole bucket. |
| Matching lines returned | capped (the result says "truncated") | Make the pattern more specific. |
| Length of one result line | 64 KB | Longer lines are cut. |

Searching gigabytes of compressed logs in S3 costs time and S3 requests. For daily investigation, prefer a narrow prefix such as `2026/12/12/`.

## Where can I browse?

| Source | Root you see |
|---|---|
| S3, GCS, Azure Blob | The source's bucket or container, under its **Prefix** |
| Azure Files | The share, under its **Prefix** |
| VM agent | Folders matching the agent's `allow.files` |
| SSH | The source's path (or its folder) |
| WinRM, IIS | The source's folder, or the IIS site's log folder |

Kubernetes, journald, Docker, containerd and Event Log sources are streams, not files: use [Live tail]({{< relref "/docs/using/live-tail" >}}) with **Recent + live** and up to 5,000 lines of history.
