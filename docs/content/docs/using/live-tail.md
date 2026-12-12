---
weight: 720
title: "Live Tail"
description: "Follow logs in real time: recent history, filters, levels, highlights, split panes, pause and keyboard shortcuts."
icon: "stream"
---

# Live tail

Live tail shows log lines as they're written, from one or many sources at once.

## Start a tail

- From a service, click **Tail** (all its sources) or **Tail** on one source.
- From **Live tail** in the sidebar, click **Add sources** and pick.
- Share the URL: it contains the sources, mode and history, so a colleague with access sees the same view.

## Start from

| Option | What happens |
|---|---|
| **Recent + live** (default) | Loads the last **100, 500, 1,000 or 5,000** lines first, then follows new ones. |
| **Live only** | Shows only lines written from now on. |

History comes from the source itself (the last lines of each pod, file or journal), so it's there even if nobody was watching.

## While tailing

| Control | What it does |
|---|---|
| **Pause / Resume** | Freezes the view so you can read. New lines keep arriving in the background and are counted; **Resume** catches up. Scrolling up also pauses. |
| **Filter lines** | Shows only lines containing the text. Turn on **Use regular expression** for patterns such as `status=5\d\d`. The footer shows "120 of 4,800 lines". |
| **Levels** | Show or hide lines by detected level (error, warning, info, debug). |
| **Highlight terms** | Colours words such as `timeout, 502` without hiding other lines. |
| **Jump to latest** | Scrolls to the bottom and resumes. |
| **Split** | Opens another pane side by side, up to **4**, each with its own sources and filters. |
| **More → Wrap long lines / Show timestamps / Show instance tags** | Display options. Instance tags show which pod, container or file each line came from. |
| **More → Copy visible lines / Download as .log** | Copies or downloads what's currently shown (after filters). |
| **More → Clear** | Empties the view; the tail continues. |

Filters run in your browser, so changing them is instant and doesn't affect anyone else.

## Keyboard shortcuts

| Keys | Action |
|---|---|
| **Ctrl+K** / **⌘K** | Search services, sources and settings |
| **?** | Show all shortcuts |
| **/** or **Ctrl+F** / **⌘F** | Focus the filter box of the active pane |
| **Esc** (in the filter) | Clear the filter |
| **Space** | Pause or resume the active pane |
| **End** | Jump to the latest line and resume |

## What the markers mean

| Marker | Meaning |
|---|---|
| **Reconnecting** (amber bar) | The connection to Avalok dropped. It reconnects on its own and fills in missed lines. |
| **N lines skipped** | You were too slow to keep up with a very busy source (or your network was), and Avalok dropped lines for you so the tail stays live. Pause and use [Files]({{< relref "/docs/using/files" >}}) or narrow with a filter at the source. |
| **Pod started / stopped**, **file rotated**, **truncated** | Something changed at the source. The tail follows it. |
| **Access revoked** | Your access changed while the tail was open. |
| **N older lines dropped** | The browser keeps the most recent 50,000 lines per pane. |

## How it scales

However many people watch the same source, Avalok reads it **once** and fans the lines out. Each source keeps a buffer of its last 5,000 lines, so a new viewer, a reconnect or a second pane starts instantly without asking the source again. This is why tailing a busy service during an incident with 30 people on the call doesn't hurt the cluster.
