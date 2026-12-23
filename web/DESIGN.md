# Avalok design system

This is the single source of truth for how the Avalok web UI looks and how to build it. Read it before any frontend change.

**North star:** calm, premium and data-first. Think Northflank's restraint, Kener's identical dark and light themes, Logdy's dense log tables, and Docker Desktop's command palette. Polish comes from **shadow depth, spacing and simplicity**, not from adding colors.

> **Migration status:** the redesign is landing in phases. See the plan in the PR history.
> - Phase 1 (tokens, type, fonts), Phase 2 (component kit), Phase 3 (app shell, auth, search palette) and Phase 4 (pages: dashboard, drill-downs, manage pages, admin, config builder) and Phase 5 (log viewer, logs dashboard, file browser) are **done**. Phase 6 (sweep, guardrails, legacy alias removal) is next.
> - Pages still being migrated to the kit may use old props marked `@deprecated` (`Badge variant`, `Alert variant`, `Modal maxWidth`, `Card hover`, `EmptyState iconBg`, `StatItem accent/bg`). New code uses the replacements listed in the JSDoc.
> - Legacy `var(--bg-*)` / `var(--text-*)` aliases still work but are deprecated.

---

## 1. Tokens: never hardcode a color

Every color comes from a semantic token defined in [`src/index.css`](src/index.css), in two sets: `html.dark` and `html.light`. Use them as Tailwind classes:

| Purpose | Class | Notes |
|---|---|---|
| Page background | `bg-canvas` | The app body only |
| Card, panel, header, sidebar | `bg-surface` | Default container |
| Popover, raised item | `bg-surface-raised` | Use with `shadow-md` / `shadow-lg` |
| Input, table header, log area, code | `bg-surface-sunken` | "Recessed" areas |
| Hover / selected row or item | `bg-hover` / `bg-selected` | |
| Text match (filter, search) | `bg-mark text-mark-fg` | Solid yellow like the browser's find; tail highlight terms use solid selection blue `bg-term text-term-fg` |
| Borders | `border-line` / `border-line-strong` | Strong for inputs and overlays |
| Text, primary to faint | `text-fg`, `text-fg-secondary`, `text-fg-muted`, `text-fg-faint` | `faint` is for decoration only (not body text) |
| Brand text, icon, active indicator | `text-accent`, `bg-accent-soft`, `border-accent-line` | |
| Primary button fill | `bg-accent-solid hover:bg-accent-solid-hover text-accent-solid-fg` | Only the Button component should need this |
| Status | `text-success\|warning\|danger\|info`, `bg-*-soft`, `border-*-line` | |
| Modal backdrop | `bg-overlay backdrop-blur-md` | Frosted, not a heavy dark tint |

**Forbidden in `.tsx`:**
- hex/rgb values;
- raw Tailwind palette classes (`text-emerald-400`, `bg-red-500/10`, `text-white` outside the accent-solid button);
- `dark:` variants (tokens already switch with the theme).

Log source hues (`--color-source-0..9`) are the only exception, through `SourceDot`.

**Status meaning is centralized** in `lib/statusTone.ts`: `statusTone(status)` and `levelTone(level)` return a `Tone`, and `toneText` / `toneSoft` / `toneLine` / `toneDot` turn a tone into classes:

| Status | Tone |
|---|---|
| up / connected / ok | `success` |
| degraded / warn | `warning` |
| down / error | `danger` |
| unknown / idle | `neutral` |
| info | `info` |

Never decide status colors per file.

## 2. Typography

The fonts are Inter (UI) and JetBrains Mono (logs, code, IDs, timestamps). Both are self-hosted, so they work offline.

| Class | Size / line height | Use for |
|---|---|---|
| `text-2xs` | 11/16 | Table headers (uppercase + `tracking-wider`), eyebrows, keyboard hints, badge counts |
| `text-xs` | 12/16 | Meta text, badges, helper text, captions |
| `text-sm` | 13/20 | **Default body text**, buttons, inputs, table cells, nav |
| `text-base` | 14/22 | Card titles, modal titles |
| `text-lg` | 16/24 | Section headings |
| `text-xl` | 20/28 | Auth card titles |
| `text-2xl` | 24/32 | Page titles (`PageHeader`) |
| `text-display` | 32/40 | Hero / empty-dashboard greeting only |

- **Weights:** 400 for body, 500 for labels, buttons and nav, 600 for titles. Never use 700 or more.
- **Never use arbitrary sizes** like `text-[10px]` or `text-[13px]`. If something seems to need one, pick the nearest step.
- **Numbers that update or align** (counts, sizes, durations, timestamps, line numbers) get `tabular-nums`.
- **Machine values** (IDs, paths, hashes, YAML) use `font-mono text-xs`.
- **Eyebrow labels**, the small uppercase label above a section like Northflank's "TL;DR": `font-mono text-2xs uppercase tracking-widest text-accent`.

## 3. Spacing, radius, elevation, motion

**Spacing** is on a 4px grid. Use these values consistently:

| Context | Value |
|---|---|
| Page container | `<Page>` from `Layout/Page.tsx` (full width, left-aligned, `px-6 lg:px-10 py-8`). Never add `max-w-*` / `mx-auto` to a page |
| Between page sections | `gap-8` / `mb-8` |
| Card grids | `gap-4` |
| Card padding | `p-5` (dense: `p-4`) |
| Modal body / header / footer | `p-5` / `px-5 py-4` / `px-5 py-4` |
| Form fields stack | `gap-4`; label to input `gap-1.5` |
| Inline items (icon + text, button groups) | `gap-2` |
| Table cells | `px-4 py-3` (compact: `px-3 py-2`) |

**Radius** has only three values, plus `rounded-full` for dots, avatars and pills:
- `rounded-control` (6px): buttons, inputs, badges, menu items, tabs;
- `rounded-card` (10px): cards, tables, panels, skeletons;
- `rounded-overlay` (14px): modals, popovers, command palette.

**Elevation:**
- `shadow-xs`: controls;
- `shadow-sm`: cards at rest;
- `shadow-md`: hover/raised;
- `shadow-lg`: popovers and modals.

Dark-mode shadows include a subtle top highlight, so cards read as lifted rather than outlined. Prefer elevation to extra borders or color.

**Motion:**
- `transition-colors duration-150` for hover;
- `transition-[box-shadow,transform]` for lift effects;
- never `transition-all`.

Entrance animations are utility classes: `.animate-fade-up` (pages, auth card), `.animate-fade-in` (backdrops) and `.animate-scale-in` (modals, menus). Reduced motion is respected globally.

**Focus:** a global `:focus-visible` ring already exists. Never remove it (`outline-none` without a replacement is forbidden). Every interactive element must be a real `<button>`, `<a>` or `<input>`, or have `role` + `tabIndex={0}` + Enter/Space handling.

## 4. Which component to use

Everything lives in [`src/components/ui/`](src/components/ui/). **If a pattern appears twice, it belongs here.** Never restyle a primitive with `className` overrides of color, size or radius; add a variant instead.

| Need | Use | Never |
|---|---|---|
| Any clickable action | `Button`: variants `primary` / `secondary` / `subtle` / `ghost` / `danger` (soft) / `destructive` (solid, final confirm only) / `link`; sizes `sm` 28 / `md` 32 / `lg` 36; `leftIcon`, `rightIcon`, `loading`, `iconOnly` | raw `<button>` with custom classes |
| Icon-only action | `IconButton` with `label` (tooltip + `aria-label`); `active` for toggles; sizes `xs` / `sm` / `md` | an unlabeled icon |
| Text, number or password field | `Input` (`size` `md` 32px default, `lg` 36px for auth) / `InputGroup` (`leading`, `trailing`) / `PasswordInput` (show/hide toggle) / `SearchInput` (clear button, `shortcut` hint), inside `FormField` (`help`, `error`); `invalid` prop for errors | raw `<input>` |
| Choice from a list | `Select` (`ui/Select.tsx`, also exported from `Input`): the native `<select>` API (`value`, `onChange(e)` with `e.target.value`, `<option>` children, `id`, `disabled`, `name`) rendered as a portaled listbox: rounded-overlay panel, selected option in `bg-accent-soft` with a check, arrows / Home / End / type-ahead, flips above near the bottom. For 2–4 options use `SegmentedControl` | a raw `<select>`: its open list is drawn by the OS and ignores the theme |
| Free text with suggestions (label keys, namespaces, IdP groups) | `Input` with `suggestions` (picking one calls `onChange` like typing), or `ChipInput` `suggestions`; both use `useSuggestions` (`ui/Suggestions.tsx`): the same portaled panel as `Select`, starts-with matches first, arrows to move, Enter picks only after an arrow key, Esc closes only the list. To keep focus, pass `[]` rather than `undefined` while suggestions load | `<datalist>`: the browser draws it in its own colors and font |
| On/off setting | `Toggle` (`role=switch`); multi-select uses `Checkbox`; single choice with descriptions uses `Radio` (both in `Checkbox.tsx`) | unstyled native checkbox |
| Page title area | `PageHeader` (`eyebrow`, `title`, `description`, `actions`, `tabs`) | ad-hoc `<h1>` blocks |
| Page-level sections | `Tabs` (default `underline`; `pill` for compact in-card switching; optional `count`) | hand-built tab rows |
| View mode toggle (table/grid, dark/light/auto) | `SegmentedControl` (icon-only segments need `title`); `LayoutToggle` is a preset of it | custom pill groups |
| Any list of records | `DataTable`: column `sortValue`, `numeric`; props `density`, `loading`, `error` + `onRetry`, `empty`, `stickyHeader`, `isRowSelected`, `onRowClick` (keyboard-accessible) | stacked Cards as rows, hand-built `<table>` |
| Counts, sizes, dates | `plural`, `formatBytes`, `formatDateTime` from `lib/format.ts` | local copies per file |
| Container | `Card` (`padding`, `interactive`, `selected`) + `CardHeader` (`icon`, `title`, `description`, `actions`) / `CardFooter` | `div` with border + rounded + bg |
| Settings form layout | `Section` + `SettingsRow` | — |
| Labels, types, statuses | `Badge` with `tone` (`neutral` / `accent` / `success` / `warning` / `danger` / `info`), optional `dot`; providers: neutral tone + `<ProviderIcon>` inside | inline `<span>` pills, hex provider colors |
| Live / connection / health state | `StatusDot` (`live` pings, `ok`, `warn`, `error`, `idle`) with a `label` | bare colored dot |
| KPI numbers | `StatCard` / `StatsGrid` (`tone`, optional `onClick` + `active` to act as a filter) | — |
| Dialog or form overlay | `Modal` (`title`, `description`, `footer`, `size` `sm`/`md`/`lg`/`xl`, `dismissible`); portal, frosted backdrop, Esc, focus trap + restore | `fixed inset-0` divs |
| Destructive confirm | `const confirm = useConfirm(); if (!(await confirm({ title, description, confirmLabel: 'Delete', danger: true }))) return` | `window.confirm()` |
| Success / error feedback after an action | `const toast = useToast(); toast.success('Saved')` / `toast.error(title, detail)` | `alert()`, silent `console.error` |
| Inline error or notice | `Alert` (`tone`, `title`, `action` e.g. Retry button) | bare `text-red-*` div |
| Contextual actions menu | `Dropdown` (`trigger`, `items` with `icon` / `danger` / `shortcut` / `disabled` / `{ separator: true }`, `align`, `header` slot for e.g. the user card; `checked` turns an item into a menuitemcheckbox that keeps the menu open); portal + arrow keys / type-ahead; 36px rows with rounded hover, and hover moves focus so mouse and keyboard share one highlight | `fixed inset-0` click-catcher menus |
| Small form in a floating panel (filters, pickers) | `Popover` (`trigger={({ open, toggle }) => …}`, `children={close => …}`, `align`, `width`, `label`); portaled, flips above when needed, Esc / outside click closes | absolutely positioned panels clipped by `overflow-hidden` |
| Hint on hover | `Tooltip` (`content`, `side`) | `title=` only |
| Shortcut hint | `Kbd` | inline styled `<kbd>` |
| Loading | `Skeleton` / `Skeleton.Line` / `.Card` / `.TableRows` shaped like the real content; `Spinner` (centered) or `SpinnerIcon` (inline) only for small waits | "Loading…" text |
| Nothing to show | `EmptyState` (`icon`, `tone`, `title`, `description`, `action`, `compact` inside cards/tables) | blank areas, plain text |
| Resizable panes or columns | `ResizeHandle` (`orientation`, `onResize(delta)`, `onReset` on double-click / Home; arrow keys too) | mouse-only drag divs |
| Facet / filter with count | `FilterChip` (`label`, `count`, `active`, `onToggle`, `tone` dot or `leading`) | — |
| Health filter on a list page | `HealthFilter` (`value`, `onChange`, optional `counts`): All · Healthy · Degraded · Down · Unknown | a local list of health chips |
| Label filter on a list page | `LabelFilter` (Labels button and popover) with `LabelFilterPanel` (`keys`, `title`, `allOf`, …) inside; `LabelFilterChips` under the toolbar for the active ones | a hand-built label popover |
| Provider / source icons | `ProviderIcon` (`provider` = connection or source kind), `SourceDot` (stable color per source name) | hand-built `w-8 h-8 bg-x/10` tiles |
| Health of a service or source | `HealthBadge` (`status`, `size`): tone, label and "checked N ago" from a `Status` | ad-hoc ok/error badges |
| Labels (`key=value`) | `LabelList` (`labels`, `max` with "+N", `hide`, `onSelect` to filter by a label) to show; `LabelEditor` (`value`, `onChange`, `known` keys) to edit | comma strings, hand-built chips |
| Free-form list of values (groups, highlight terms) | `ChipInput` (`values`, `onChange`, `suggestions`) | comma-separated text fields |
| Copyable value (ids, URLs, tokens, commands) | `CopyButton` (`value`, `label`, `size`) / `CopyField` (`label`, `block` for multi-line, `secret` for one-time secrets) | `navigator.clipboard` per page |
| Pick people (access grants) | `UserPicker` (`value: UserRef[]`, `onChange`, `roles` to limit who can be added, `addLabel`, `empty`, `disabled`): chosen list plus a searching "Add" popover over `/users/lookup` | free-text email fields |
| Choose a built-in role | `RolePicker` (admin: radio cards with help text; `unavailable` maps a role to the reason it can't be picked) | plain selects without explanation |
| Pick a date for account or grant expiry | `admin/ExpiryField` (ISO value at the end of the picked local day, `required` for guests; helpers in `lib/expiry.ts`) | raw `type="date"` inputs with ad-hoc conversion |
| Show an access grant | `admin/GrantBits` (`GrantWho`, `GrantWhat`, `LevelBadge`, `ExpiryNote`) and edit with `admin/GrantEditor` | re-describing selectors or levels inline |
| One-time secret after creating or resetting a user | `OneTimeCredential` (admin: invite/reset link or temporary password, with expiry) | toasts with secrets |
| Authenticator code, two-factor setup, recovery codes, re-auth | `MfaCodeForm`, `MfaSetupForm`, `RecoveryCodes`, `ReauthForm`, `SecondFactorStep` from `components/auth/` (shared by sign-in, invite links and the profile) | per-page code inputs |
| Details of one record from a list | `Drawer` (`title`, `description`, `actions`, `footer`, `size`): a centered, fixed-height dialog (tabs inside don't make it jump); portal, Esc, focus trap. Nothing slides in from the side | full-page routes for small records |
| Navigation or download that looks like a button | `ButtonLink` (`to` for routes, `href` + `download` for files; Button's variants and sizes; `disabled`) | `<a>` wrapping a `<button>` |
| A query failed | `ErrorAlert` (`error`, `onRetry`, `title`) from `components/forms/QueryState.tsx`: shows the problem+json detail and hint | `Alert` with `String(error)` |
| Connector config form | `SchemaForm` (renders a connector schema: `show_if`, `advanced`, secrets) and `TestSteps` (step-by-step connection test result) from `components/forms/` | hand-built per-kind forms |
| Global search | `SearchDialog` (Ctrl/Cmd+K). Services and sources come from the API; pages, tabs, settings and actions come from `lib/searchIndex.ts` and must deep-link to the exact tab or setting | — |

`Button` defaults to `type="button"`; pass `type="submit"` (or `form="<id>"` from a Modal footer) for form submits.

All overlays (modals, menus, popovers, palettes) render with `createPortal(…, document.body)`. Floating layers (select lists, menus, popovers) carry `data-floating`; outside-click handlers ignore clicks inside any of them (`insideFloating` in `ui/fieldStyles.ts`), and Esc inside one closes only that layer.

`useConfirm()` and `useToast()` come from `ui/feedbackContext.ts`; `<FeedbackProvider>` (`ui/Feedback.tsx`) is mounted once in `main.tsx`.

**Candidates to promote into `ui/`** once a second page needs them: `Disclosure` (admin), `Restricted` (fleet), `ChoiceCard` / radio cards (fleet kind picker, SSO OIDC/SAML), `Stepper` (add-sources wizard), `UserAvatar`, a virtualized / load-more variant of `DataTable`, and a sticky save bar (admin settings). `SettingsRow` needs an `error` slot and its own horizontal padding.

## 5. Page patterns

Every page follows the same skeleton:

```tsx
<Page>
  <PageHeader eyebrow="Fleet" title="Connections" description="…" actions={<Button>…</Button>} />
  {error ? <Alert tone="danger" action={retry}>…</Alert>
   : loading ? <Skeleton … />          // same shape as the loaded content; header always visible
   : items.length === 0 ? <EmptyState … action={<Button>Create…</Button>} />
   : <DataTable … /> /* 1000+ rows: virtualize with @tanstack/react-virtual, see catalog/ServiceList */}
</Page>
```

- **Every fetch has three visible states:** loading, error and empty. A failed fetch must never look like "no data".
- **The same kind of data always uses the same pattern** across pages: same columns order, same badge tones, same row actions.
- **List pages share one toolbar layout** (Catalog, Fleet, Products, Admin lists): search first and always visible, then filter buttons and chips, then sort and layout pushed right. Active label filters show as removable chips underneath, a result count sits above the list, and "No … match" with **Clear filters** appears when filters hide everything. Never hide the search box because the list is short.
- **Row and card actions are always visible** (muted icon or `⋯` menu), never hover-only.
- **Mutations:**
  - the button shows `loading`;
  - success shows a toast;
  - failure shows an inline `Alert` or toast;
  - deletes go through `useConfirm()`.
- **Settings and admin** use `Tabs`, with `Section` / `SettingsRow` inside. Search deep-links target these tabs.

- **All view state lives in the URL** (`?tab=`, filters, selected file, tail sources) so every view can be shared and deep-linked. Use `useTabParam` for tabs; write filters with `replace`.
- **Long lists** page with cursors (`useInfiniteList`) and either a "Load more" button or auto-load near the end; never fetch everything.
- **Access is explained, not hidden:** a 403 renders `ForbiddenPage` with a reason; actions the user's role can't do are shown disabled with a tooltip naming the role needed (`roleAtLeast(source.access, 'full')` for downloads). Guests never see download actions (`caps.canDownload`). Catalog and Fleet are hidden from the nav unless `caps.canViewCatalog` / `caps.canViewFleet`.

**Products** (`/products`, `/products/:id`) use the catalog's list-page layout: `ProductsToolbar` (search, `LabelFilter`, `HealthFilter` with counts, "Your access" Owner/Viewer chips for members and guests, sort, `LayoutToggle`), every filter in the URL (`lib/productFilters.ts`; products are few, so they're filtered in the browser), and cards by default or rows. Cards (`ProductCard`) show the name, overall `HealthBadge`, description, clickable labels, `N sources · M services`, kind icons with counts, `HealthSummary` dots worst-first and **Tail**; rows (`ProductList`) use the service list's columns. Overall health is `productHealth`, rolled up like a service's. There's a detail page with tabs **Sources** · **What's in it** (rules, each with its match count, added through one dialog per rule kind with a live `useProductPreview` count) · **About**. Products use the `Package` icon everywhere (services use `Boxes`). Helpers live in `lib/products.ts` (`describeRule`, `ruleInput`, `GROUP_BY_PRODUCT`, `groupKeyLabel`). Product membership is many-to-many: never present it as a tree.

**Full-height work views** (`/tail`, `/files`) skip `Page`: a `flex min-h-0 flex-1 flex-col` root, a compact header bar (`border-b bg-surface px-4 py-2.5`), and panes that scroll on their own.

**Feature folders** (`components/<area>/`): `catalog` (toolbar, virtualized `ServiceList`, admin `GettingStarted`), `service` (Sources and About tabs; `SourcesTab` takes any `owner` and is reused by products), `products` (`ProductsToolbar`, `ProductCard` + `HealthSummary` + `ProductTailButton`, `ProductList`, `RulesPanel`, `AddRuleDialog` with `PreviewLine`, `AboutPanel`, `NewProductDialog`), `sources` (`SourceFinder`), `tail` (`TailPane`, `LogView`, `SourcePicker`), `files` (`FileList`, `FileViewer`, `FileSearch`), `profile`, `fleet` and `admin`. Extend these instead of copying a view.

**Picking sources** always goes through `sources/SourceFinder`: search (source and service names), a **Product** facet first (`initialProduct` preselects one), label (env, product, team…) / kind / health facets, results grouped by service with "select all in service" and "Only this service", and a selection bar (`mode="multi"`) or click-to-open (`mode="single"`). `variant="page"` fills a work view; `variant="dialog"` sits in a `Modal size="xl"`. Start screens also show **Recent** cards from `lib/recentViews.ts`. Never build another flat source list.

**Log engine:** `lib/useStream.ts` (one shared WebSocket from `lib/stream.ts`, ~50k-row ring buffer, pause with pending count, per-source state) feeds `tail/LogView` (virtualized, follow mode, "N new lines" pill). Filtering and highlighting live in `lib/logFilter.ts`; tail URL state and preferences in `lib/tailParams.ts`. Parse levels with `lib/parseLevel.ts` and format times with `formatLogTime`. Never fork the viewer; add an option to `LogView`.

**File paging:** file pages are addressed by byte offsets (`offset=-1` is the end). Use `lib/filePaging.ts` (`readBefore`, `readToLine`, `breadcrumbs`), never line arithmetic on offsets.

**App shell** (`components/Layout/`):
- `Header`: 56px, `bg-surface` with a bottom border, wordmark at 18px, breadcrumbs (the last one is `text-fg`), search trigger (`Ctrl K`), theme `SegmentedControl`, and a user `Dropdown`. It stays neutral, never brand-colored.
- `AppSidebar`: 232px wide (56px collapsed), with "Observe" / "Manage" groups. The active item has `bg-selected`, an accent icon and a 2px accent bar. The footer holds `StatusIndicator` (a real `/api/health` poll) and the collapse button.
- `AuthLayout`: the only screens with the `bg-premium` glow. The app shell itself sits on `bg-canvas`.
- `SearchDialog`: the command palette. New pages, tabs and settings must be added to `lib/searchIndex.ts` with a deep link (e.g. `/admin?tab=settings&focus=<key>`, `/fleet?tab=agents&enroll=1`) and a `need` (admin / fleet / local) so users only see what they can open.
- `ShortcutsDialog`: opened with `?` or the `avalok:shortcuts` window event. Add every new shortcut to it.

**Log viewer conventions:**
- view options are shared prefs (`useTailPrefs`), edited in the pane's `LogViewOptions` popover: wrap, line numbers, time, level, instance tags, **column widths** (`columns`, in ch so they follow the text size), **text size** (`LOG_TEXT_SIZES`: `2xs`/`xs`/`sm`/`base` with row heights 18/20/20/22; always read it through `logTextSize()`), **striped rows** (`log-row-alt`), and the tail **pane layout** (columns / rows / grid, plus maximize one pane). The file viewer uses the same `TextSizeControl`, line-number switch and stripes;
- dense mono rows on `log-surface` under a column header: #, Time, Level badge, Source/instance tag (color from `sourceColor`), Message. Time, Level and Source are resizable with `ResizeHandle` in the header (double-click or Home resets). The Time header is also a menu (`TimeSettings`: zone local/UTC/IANA and format time/datetime/ISO 8601, prefs `timeZone`/`timeFormat`; format times only with `formatLogTime(ts, format, zone)`). # and Time use `text-fg-muted` (faint is too dim to read). The filter has its own full-width row under the toolbar (h-9, match count inside, Highlight beside it); Header cells are sized in the log font's ch so they line up with the rows;
- tail line numbers are kubetail-style and assigned in `useStream` (`LineRow.n`): history counts up to 0, live lines are 1, 2, 3…; they are stored on the row, never derived from its index;
- stderr gets a danger left border; filter and search matches use `<mark>` with `bg-mark text-mark-fg`, highlight terms `bg-term text-term-fg` (solid selection blue), so yellow = filter, blue = highlight, green = copy selection;
- clicking a line selects it: a 1px `outline-accent-solid` (the primary button green) around the message only, kubetail style, no background change; ↑/↓ move the selection, Esc clears it. Only the message text is selectable: the #, time, level and source columns are `select-none`, so copying gives log data only. Selected text (`::selection` inside `.log-surface`) is `accent-solid` with `accent-solid-fg`, the primary button colors;
- **JSON columns** (`lib/jsonLog.ts`): a line that is a JSON object is parsed once per row (`parseJsonRow`, flattened to dotted keys). A source is JSON when most recent lines are (`jsonStats`, `isJsonSource`). Per source, prefs `json[sourceId]` hold on/off and the chosen `fields` (undefined = `autoFields`); `fieldWidths` and `jsonOther` are shared. A pane's field columns are the union over its sources; JSON rows fill them and show the message field in Message, other rows (plain or raw) span them. The `{ }` toggle sits on the source chip, the field picker is `tail/JsonColumns` beside Highlight, and clicking a JSON line opens `JsonDetail` inline (column toggle, filter by value, copy JSON; Enter/Esc);
- follow turns itself off on scroll-up, with a "N new lines ↓" pill;
- downloads go through `tail/DownloadDialog` (range, only-matching, metadata or messages only, Text/TSV/CSV/JSON Lines, strip ANSI); formatting lives in `lib/logExport.ts`. Don't add one-off export buttons;
- the connection shown as `StatusDot` + label;
- toolbar icons stay neutral, using accent only when the toggle is active.

## 6. Dark and light are equal citizens

- Design each change in **both** themes. If it only looks right in one, it's not done.
- Status text in light mode uses the deeper `-700`-equivalent tokens automatically, so just use the token.
- Test contrast: body text must reach 4.5:1 on its surface.
- Check this on the theme toggle (Header) for dark, light and auto.

## 7. How to work

- **Build** only with `./build.sh` from the repo root. It type-checks, builds the web app and embeds it into `bin/`. Lint with `npm run lint` in `web/`.
- **Don't run the app locally**; it is reviewed on the remote machine. Large changes are delivered in reviewable phases.
- **Guardrails before every commit** (each should return nothing in `src/**/*.tsx`):
  - `text-\[\d+px\]`: arbitrary text sizes
  - `(text|bg|border)-(red|emerald|green|amber|yellow|blue|sky|rose|cyan|zinc|gray|neutral|slate)-\d`: raw palette
  - `#[0-9a-fA-F]{6}`: hex (logo SVGs excepted)
  - `confirm\(`, `transition-all`, `outline-none` without a focus replacement
- **New UI need:**
  1. Check this table first.
  2. If nothing fits, extend a `ui/` component with a variant, or add a new one.
  3. Then use it, and update this file.
- **Layout gotchas:**
  - `#root` must never get `display:flex` (it breaks the full-width layout).
  - Wordmark sizes are 22px in the sidebar and 18px in the header.
  - The logo is always `AvalokWordmark`. It swaps `avalok-light-mode.png` and `avalok-dark-mode.png` (both 1184×270, transparent, same framing) by theme. Use `onDark` for dark-only surfaces. Never CSS-`invert` the logo: that turns the blue dot orange.
- **When server-facing behavior changes,** also update `docs/content/docs/server/*.md`.
