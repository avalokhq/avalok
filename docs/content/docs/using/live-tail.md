---
weight: 720
title: "Live Tail"
description: "Follow logs in real time: recent history, filters, levels, highlights, JSON columns, split panes, pause and keyboard shortcuts."
icon: "stream"
---

# Live tail

Live tail shows log lines as they're written, from one or many sources at once.

## Start a tail

- From a service, click **Tail** (all its sources) or **Tail** on one source.
- From a [product]({{< relref "/docs/using/products" >}}), click **Tail product**: every source of the product you can read, from every cluster and server, in one pane.
- From **Live tail** in the sidebar: the page lists every source you can read, grouped by service. Narrow it down, tick what you need, and start.
- Reopen one of your **Recent** tails (the last few layouts you opened in this browser) with one click.
- Share the URL: it contains the sources, panes, mode and history, so a colleague with access sees the same view.

### Finding 20 sources among 1,000 services

| Tool | How it helps |
|---|---|
| **Product** | The first filter: one click narrows to everything a [product]({{< relref "/docs/using/products" >}}) runs on, across clusters, servers and storage. |
| **Search** | Matches source names **and service names**: `checkout` finds every source of `checkout-api`. |
| **Only this service** | On a service's group header: shows just that service's sources. Remove the chip above the list to go back. |
| **Label facets** | `env`, `product`, `team`, `region` and so on, from your labels. Click a value to filter; **Filter by another label** adds any other key. |
| **Kind** and **Health** | For example only Kubernetes workloads, or only sources that are down. |
| **Select a whole service** | The checkbox on a service's header ticks all of its sources. |

Then click **Tail together** to merge them into one pane, or **Side by side** to open each (2 to 4) in its own pane.

## Start from

| Option | What happens |
|---|---|
| **Recent + live** (default) | Loads the last **100, 500, 1,000 or 5,000** lines first, then follows new ones. |
| **Live only** | Shows only lines written from now on. |

History comes from the source itself (the last lines of each pod, file or journal), so it's there even if nobody was watching.

## While tailing

| Control | What it does |
|---|---|
| **Pause / Resume** | Stops following so you can read. The view holds still while new lines keep landing below it, counted in the **N new lines** button; **Resume** jumps to the latest and follows again. Scrolling up or clicking into the lines also pauses; scrolling back to the bottom resumes. |
| **Filter lines** | The wide box under the toolbar (press **/** to jump to it). Shows only lines containing the text; the box shows how many match, for example "120 of 4,800". Turn on **Use regular expression** for patterns such as `status=5\d\d`, or **!** to hide matching lines instead. |
| **Levels** | Show or hide lines by detected level (error, warning, info, debug). |
| **Highlight** (next to the filter) | Marks words such as `timeout, 502` in blue without hiding other lines. Type a word and press **Enter** to add it. |
| **Columns** (next to the filter) | Shown when a source writes JSON. See [JSON logs as columns](#json-logs-as-columns). |
| **Time** (column header) | Click it to show times in your local zone, UTC or any other time zone, as a time (`14:05:09.123`), date and time, or ISO 8601 (`2026-12-19T14:05:09.123+05:30`). Hover a time to see the original timestamp. Also in **View options**. |
| **Jump to latest** | Scrolls to the bottom and resumes. |
| **Split** / **New pane** | Opens another pane, up to **4**, each with its own sources and filters. |
| **Pane layout** (header) | With several panes: **side by side**, **stacked**, or a **2×2 grid**. |
| **Maximize** (pane) | Shows one pane on its own; click again to bring the others back. |
| **Column header** | Drag the edge of **Time**, **Level** or **Source / Instance** to resize it (or focus the edge and use the arrow keys). Double-click an edge to reset it. |
| **View options** (sliders icon) | **Text size** (S, M, L, XL); show or hide the **Line numbers**, **Time**, **Level** and **Instance** columns; **Time** zone and format; **Wrap long lines**; **Striped rows**; **Reset column widths**. Instances show which pod, container or file each line came from. These are remembered in your browser and shared by every pane; text size and line numbers also apply to [Files]({{< relref "/docs/using/files" >}}). |
| **Download** (toolbar) | Opens **Download logs**. **Range**: everything in the pane, the first or last *N* lines, or between two times (your local time). If a filter or level toggle is on, choose whether to keep only matching lines. **Contents**: with metadata (line number, time, level, source, instance, stream) or messages only. **Format**: Text (`.log`), TSV, CSV or JSON Lines. **Remove color codes** strips ANSI escapes. Downloads come from the lines held in the pane, up to the most recent 50,000; your format choices are remembered. |
| **More → Copy visible lines** | Copies what's currently shown (after filters) to the clipboard. |
| **More → Clear** | Empties the view; the tail continues. |

Filters run in your browser, so changing them is instant and doesn't affect anyone else.

## JSON logs as columns

When most lines from a source are JSON objects, Avalok shows them as a table instead of raw JSON:

- The **Message** column shows the record's message (`msg`, `message`, `log`…), and the **Level** column reads its level, including pino/bunyan numbers such as `50`.
- A few useful fields become columns automatically, for example `status`, `method` and `path`. Nested fields use dots: `http.status`.
- Other fields are hidden to keep lines readable. Turn on **Show other fields after the message** in **Columns** to see them as dim `key=value` text.

| Control | What it does |
|---|---|
| **{ }** (on the source chip) | One click switches that source between columns and raw JSON. |
| **Columns** (next to the filter) | Pick which fields are columns, per source: search the fields, see how often each appears and an example value. **Auto** goes back to the automatic choice. |
| **Click a JSON line** | Opens it to show every field. **Show as column** adds or removes a field; **Filter by this value** filters on it; **Copy JSON** copies the whole record, formatted. **Enter** opens or closes the selected line, **Esc** closes it. |
| **Field column edges** | Drag to resize, double-click to reset, like the other columns. |

Mixed panes work too. In a product tail where one service writes JSON and another writes plain text, the JSON lines fill the columns and the plain lines show as they are, across the columns. Column choices are remembered per source in your browser.

## Line numbers

Line numbers work like kubetail's: they show where a line sits relative to the moment you started tailing.

- The recent lines loaded when the pane opens are numbered up to **0**: the last of them is `0`, the one before it `-1`, and so on.
- Lines that arrive after that are numbered **1, 2, 3…**
- A pane that merges several sources has one sequence for all of them.
- In **Live only** mode there is no history, so numbering starts at 1.

A line keeps its number when you filter and when older lines are dropped from the browser, so "line 42" stays the same line while you work.

## Keyboard shortcuts

| Keys | Action |
|---|---|
| **Ctrl+K** / **⌘K** | Search services, sources and settings |
| **?** | Show all shortcuts |
| **/** or **Ctrl+F** / **⌘F** | Focus the filter box of the active pane |
| **Esc** (in the filter) | Clear the filter |
| **↑** / **↓** | Move the selected line |
| **Enter** / **Esc** (in the lines) | Open or close the selected JSON line |
| **Space** | Pause or resume the active pane |
| **End** | Jump to the latest line and resume |

## What the markers mean

| Marker | Meaning |
|---|---|
| **Reconnecting** (amber bar) | The connection to Avalok dropped. It reconnects on its own and fills in missed lines. |
| **N lines missing** | Rare. Avalok never drops lines because your browser or network is slow; it waits and delivers them late. Lines only go missing if your tab fell further behind than the server keeps for each source (5,000 lines by default, `hub.buffer_lines`), or was disconnected for that long. Read them in [Files]({{< relref "/docs/using/files" >}}), or ask your administrator to raise the buffer for very busy sources. |
| **Pod started / stopped**, **file rotated**, **truncated** | Something changed at the source. The tail follows it. |
| **Access revoked** | Your access changed while the tail was open. |
| **N older lines dropped** | The browser keeps the most recent 50,000 lines per pane. |

## How it scales

However many people watch the same source, Avalok reads it **once** and fans the lines out. Each source keeps a buffer of its last 5,000 lines, so a new viewer, a reconnect or a second pane starts instantly without asking the source again. This is why tailing a busy service during an incident with 30 people on the call doesn't hurt the cluster.
