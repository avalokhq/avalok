import { useMemo, useState } from 'react'
import { ChevronRight, Layers, SearchX, SlidersHorizontal, X } from 'lucide-react'
import Button from '../ui/Button'
import IconButton from '../ui/IconButton'
import Checkbox from '../ui/Checkbox'
import FilterChip from '../ui/FilterChip'
import ProviderIcon from '../ui/ProviderIcon'
import HealthBadge from '../ui/HealthBadge'
import LabelList from '../ui/LabelList'
import SourceDot from '../ui/SourceDot'
import EmptyState from '../ui/EmptyState'
import Skeleton from '../ui/Skeleton'
import { SearchInput, Select } from '../ui/Input'
import { ErrorAlert } from '../forms/QueryState'
import { api } from '../../lib/api'
import { useInfiniteList, useQuery } from '../../lib/query'
import { useDebouncedValue } from '../../lib/useDebouncedValue'
import { formatCount, plural } from '../../lib/format'
import { roleAtLeast } from '../../lib/session'
import { BROWSABLE_KINDS, sourceKindName } from '../../lib/providers'
import { rememberSourceName } from '../../lib/sourceNames'
import { productTitle } from '../../lib/products'
import type { Health, Product, Service, Source, SourceKind } from '../../lib/types'
import type { Tone } from '../../lib/statusTone'
import { cn } from '../../lib/cn'

const SERVICE = 'avalok.io/service'
const RESERVED = 'avalok.io/'
const PAGE = 100
/** Label keys shown as facets when sources carry them, in this order. */
const FACET_KEYS = ['env', 'environment', 'product', 'app.kubernetes.io/part-of', 'team', 'owner', 'region', 'cloud']
const MAX_FACETS = 4
const MAX_VALUES = 12
const ALL_KINDS: SourceKind[] = ['k8s-workload', 'object-prefix', 'file', 'journald', 'docker', 'containerd', 'iis', 'eventlog']
const HEALTHS: { value: Health; label: string; tone: Tone }[] = [
  { value: 'ok', label: 'Healthy', tone: 'success' },
  { value: 'degraded', label: 'Degraded', tone: 'warning' },
  { value: 'down', label: 'Down', tone: 'danger' },
]

interface Filters {
  q: string
  product: Pick<Product, 'id' | 'name' | 'display_name'> | null
  service: Service | null
  labels: Record<string, string>
  kind: SourceKind | ''
  health: Health | ''
}

const EMPTY: Filters = { q: '', product: null, service: null, labels: {}, kind: '', health: '' }

interface Props {
  /** `multi` ticks several sources (live tail); `single` opens one on click (files). */
  mode: 'multi' | 'single'
  /** Only sources with files. */
  browsable?: boolean
  /** Already in use: shown checked and disabled. */
  exclude?: string[]
  /** `page` fills the parent; `dialog` has a fixed height for a Modal. */
  variant?: 'page' | 'dialog'
  autoFocus?: boolean
  /** single: called with the clicked source. */
  onPick?: (source: Source) => void
  /** multi: the buttons of the selection bar. */
  actions?: (selected: Source[], clear: () => void) => React.ReactNode
  /** Start narrowed to this product. */
  initialProduct?: Pick<Product, 'id' | 'name' | 'display_name'>
}

/**
 * Find sources in a large catalog: search names and services, narrow by service, label facets
 * (env, team, product…), kind and health, with results grouped by service. Shared by live tail
 * and the file browser.
 */
export default function SourceFinder({ mode, browsable, exclude = [], variant = 'page', autoFocus, onPick, actions, initialProduct }: Props) {
  const [f, setF] = useState<Filters>(() => ({ ...EMPTY, product: initialProduct ?? null }))
  const [selected, setSelected] = useState<Map<string, Source>>(new Map())
  const [showFilters, setShowFilters] = useState(false)
  const q = useDebouncedValue(f.q.trim(), 250)
  const label = Object.entries(f.labels).map(([k, v]) => `${k}=${v}`)

  const list = useInfiniteList(
    ['sources', 'finder', q, f.product?.id, f.service?.id, label, f.kind, f.health, !!browsable],
    cursor => api.listSources({
      q: q || undefined,
      product: f.product?.id,
      service_id: f.service?.id,
      label: label.length ? label : undefined,
      kind: f.kind || undefined,
      health: f.health || undefined,
      browsable: browsable || undefined,
      sort: 'service',
      limit: PAGE,
      cursor,
    }),
  )

  const groups = useMemo(() => {
    const out: { name: string; items: Source[] }[] = []
    for (const s of list.items) {
      rememberSourceName(s.id, s.name)
      const name = s.effective_labels[SERVICE] ?? ''
      const last = out[out.length - 1]
      if (last && last.name === name) last.items.push(s)
      else out.push({ name, items: [s] })
    }
    return out
  }, [list.items])

  const active = !!(q || f.product || f.service || label.length || f.kind || f.health)
  const set = (patch: Partial<Filters>) => setF(cur => ({ ...cur, ...patch }))
  const pickable = (s: Source) => roleAtLeast(s.access, 'viewer') && !exclude.includes(s.id)

  function toggle(items: Source[], on: boolean) {
    setSelected(cur => {
      const next = new Map(cur)
      for (const s of items) {
        if (!pickable(s)) continue
        if (on) next.set(s.id, s)
        else next.delete(s.id)
      }
      return next
    })
  }
  const clear = () => setSelected(new Map())
  const selectedList = [...selected.values()]

  const facets = (
    <Facets browsable={browsable} f={f} set={set} />
  )

  return (
    <div className={cn('flex min-h-0 flex-col', variant === 'page' ? 'flex-1' : 'h-[70vh]')}>
      <div className="flex min-h-0 flex-1 gap-4">
        <aside
          aria-label="Filters"
          className={cn(
            'min-h-0 w-64 shrink-0 flex-col gap-5 overflow-y-auto pr-1',
            showFilters ? 'flex' : 'hidden lg:flex',
          )}
        >
          {facets}
        </aside>

        <div className="flex min-h-0 min-w-0 flex-1 flex-col gap-3">
          <div className="flex flex-wrap items-center gap-2">
            <SearchInput
              value={f.q}
              onChange={v => set({ q: v })}
              placeholder="Search sources or services…"
              aria-label="Search sources or services"
              autoFocus={autoFocus}
              wrapperClassName="min-w-56 flex-1"
            />
            <Button
              variant="secondary"
              className="lg:hidden"
              leftIcon={<SlidersHorizontal />}
              aria-expanded={showFilters}
              onClick={() => setShowFilters(v => !v)}
            >
              Filters
            </Button>
            <span className="text-xs text-fg-muted tabular-nums" aria-live="polite">
              {list.loading ? '' : `${formatCount(list.total)} ${list.total === 1 ? 'source' : 'sources'}${active ? ' match' : ''}`}
            </span>
            {active && <Button size="sm" variant="ghost" onClick={() => setF(EMPTY)}>Clear filters</Button>}
          </div>

          <ActiveFilters f={f} set={set} />

          <div className="min-h-0 flex-1 overflow-y-auto rounded-card border border-line bg-surface shadow-sm">
            {list.error != null && list.items.length === 0 ? (
              <div className="p-3"><ErrorAlert error={list.error} onRetry={list.refetch} title="Couldn't load sources" /></div>
            ) : list.loading ? (
              <div aria-hidden className="divide-y divide-line">
                {Array.from({ length: 8 }, (_, i) => (
                  <div key={i} className="flex items-center gap-3 px-4 py-3">
                    <Skeleton className="size-4 rounded-control" />
                    <Skeleton.Line width={i % 2 ? 'w-1/3' : 'w-1/2'} />
                  </div>
                ))}
              </div>
            ) : list.items.length === 0 ? (
              <EmptyState
                compact
                tone="neutral"
                icon={<SearchX />}
                title={active ? 'No sources match' : browsable ? 'No file sources yet' : 'No sources yet'}
                description={active
                  ? 'Remove a filter, or search for part of a service or source name.'
                  : browsable
                    ? 'Files can be browsed for object storage prefixes, file paths on agents and IIS logs. Ask an admin to add one.'
                    : 'Sources appear once an admin adds a connection or enrolls agents.'}
                action={active ? <Button size="sm" onClick={() => setF(EMPTY)}>Clear filters</Button> : undefined}
              />
            ) : (
              <>
                {groups.map((g, gi) => (
                  <Group
                    key={`${g.name}:${gi}`}
                    name={g.name}
                    items={g.items}
                    mode={mode}
                    selected={selected}
                    exclude={exclude}
                    pickable={pickable}
                    onToggle={toggle}
                    onPick={onPick}
                    onFilterService={f.service ? undefined : () => void pickServiceByName(g.name, s => set({ service: s }))}
                  />
                ))}
                {list.hasMore && (
                  <div className="flex items-center justify-center gap-3 border-t border-line p-2">
                    <span className="text-xs text-fg-muted tabular-nums">{formatCount(list.items.length)} of {formatCount(list.total)} shown</span>
                    <Button size="sm" variant="ghost" onClick={list.loadMore} loading={list.loadingMore}>Load more</Button>
                  </div>
                )}
                {list.error != null && <ErrorAlert error={list.error} onRetry={list.loadMore} className="m-3" title="Couldn't load more sources" />}
              </>
            )}
          </div>
        </div>
      </div>

      {mode === 'multi' && (
        <div className="mt-3 flex flex-wrap items-center gap-2 rounded-card border border-line bg-surface px-3 py-2 shadow-sm">
          <span className="text-sm font-medium text-fg tabular-nums" aria-live="polite">
            {selectedList.length ? `${plural(selectedList.length, 'source')} selected` : 'Tick sources, or a whole service'}
          </span>
          <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1">
            {selectedList.slice(0, 6).map(s => (
              <span key={s.id} className="inline-flex h-6 max-w-48 items-center gap-1 rounded-control border border-line bg-surface-sunken pl-1.5 pr-0.5 text-xs text-fg-secondary">
                <SourceDot name={s.id} />
                <span className="truncate" title={s.name}>{s.name}</span>
                <IconButton size="xs" label={`Remove ${s.name}`} onClick={() => toggle([s], false)}><X className="size-3" /></IconButton>
              </span>
            ))}
            {selectedList.length > 6 && <span className="text-xs text-fg-muted">+{selectedList.length - 6} more</span>}
            {selectedList.length > 0 && <Button size="sm" variant="link" onClick={clear}>Clear</Button>}
          </div>
          <div className="ml-auto flex flex-wrap items-center gap-2">{actions?.(selectedList, clear)}</div>
        </div>
      )}
    </div>
  )
}

/** Looks a service up by name (group headers only know the name) to use it as a filter. */
async function pickServiceByName(name: string, done: (s: Service) => void) {
  if (!name) return
  try {
    const page = await api.listServices({ q: name, limit: 20 })
    const s = page.items.find(x => x.name === name)
    if (s) done(s)
  } catch {
    // The search box still works; nothing else to do if the lookup fails.
  }
}

function Group({ name, items, mode, selected, exclude, pickable, onToggle, onPick, onFilterService }: {
  name: string
  items: Source[]
  mode: 'multi' | 'single'
  selected: Map<string, Source>
  exclude: string[]
  pickable: (s: Source) => boolean
  onToggle: (items: Source[], on: boolean) => void
  onPick?: (s: Source) => void
  onFilterService?: () => void
}) {
  const choosable = items.filter(pickable)
  const n = choosable.filter(s => selected.has(s.id)).length
  return (
    <section aria-label={name || 'No service'}>
      <div className="sticky top-0 z-10 flex items-center gap-2 border-b border-line bg-surface-sunken px-4 py-1.5">
        {mode === 'multi' && choosable.length > 0 ? (
          <Checkbox
            align="center"
            checked={n > 0 && n === choosable.length}
            indeterminate={n > 0 && n < choosable.length}
            onChange={on => onToggle(choosable, on)}
            label={<span className="sr-only">Select all of {name || 'sources without a service'}</span>}
          />
        ) : null}
        <Layers aria-hidden className="size-3.5 text-fg-muted" />
        <span className={cn('truncate text-xs font-semibold', name ? 'text-fg' : 'italic text-fg-muted')}>{name || 'No service'}</span>
        <span className="text-2xs text-fg-muted tabular-nums">{items.length}</span>
        {onFilterService && name && (
          <Button size="sm" variant="link" className="ml-auto text-xs" onClick={onFilterService}>Only this service</Button>
        )}
      </div>
      <ul className="divide-y divide-line">
        {items.map(s => {
          const can = pickable(s)
          const already = exclude.includes(s.id)
          const body = <SourceRow source={s} note={already ? 'already open' : !roleAtLeast(s.access, 'viewer') ? 'no access' : undefined} />
          return (
            <li key={s.id} className={cn(!can && 'opacity-60')}>
              {mode === 'multi' ? (
                <div className={cn('flex items-center gap-3 px-4 py-2', selected.has(s.id) && 'bg-selected')}>
                  <Checkbox
                    align="center"
                    className="min-w-0 flex-1"
                    checked={selected.has(s.id) || already}
                    disabled={!can}
                    onChange={on => onToggle([s], on)}
                    label={body}
                  />
                </div>
              ) : (
                <button
                  type="button"
                  disabled={!can}
                  onClick={() => onPick?.(s)}
                  className="flex w-full cursor-pointer items-center gap-3 px-4 py-2 text-left transition-colors hover:bg-hover disabled:cursor-not-allowed"
                >
                  <span className="min-w-0 flex-1">{body}</span>
                  <ChevronRight aria-hidden className="size-4 shrink-0 text-fg-faint" />
                </button>
              )}
            </li>
          )
        })}
      </ul>
    </section>
  )
}

function SourceRow({ source: s, note }: { source: Source; note?: string }) {
  const where = s.effective_labels['avalok.io/connection'] ?? s.effective_labels['avalok.io/agent']
  return (
    <span className="flex min-w-0 items-center gap-3">
      <ProviderIcon provider={s.kind} />
      <span className="min-w-0 flex-1">
        <span className="block truncate text-sm text-fg">{s.name}</span>
        <span className="block truncate text-xs text-fg-muted">
          {sourceKindName(s.kind)}
          {where && <> · {where}</>}
          {note && <> · {note}</>}
        </span>
      </span>
      <LabelList
        labels={Object.fromEntries(Object.entries(s.effective_labels).filter(([k]) => !k.startsWith(RESERVED) && FACET_KEYS.includes(k)))}
        max={2}
        className="hidden shrink-0 flex-nowrap md:flex"
      />
      <HealthBadge status={s.status} size="sm" />
    </span>
  )
}

function Facets({ browsable, f, set }: { browsable?: boolean; f: Filters; set: (p: Partial<Filters>) => void }) {
  const labels = useQuery(['labels'], api.labels, { staleMs: 60_000 })
  const all = labels.data?.keys ?? {}
  const preset = FACET_KEYS.filter(k => all[k]?.length).slice(0, MAX_FACETS)
  const [extra, setExtra] = useState<string[]>([])
  const keys = [...new Set([...preset, ...extra, ...Object.keys(f.labels)])]
  const others = Object.keys(all).filter(k => !k.startsWith(RESERVED) && !keys.includes(k)).sort()
  const kinds = browsable ? BROWSABLE_KINDS : ALL_KINDS

  function setLabel(k: string, v: string) {
    const next = { ...f.labels }
    if (next[k] === v) delete next[k]
    else next[k] = v
    set({ labels: next })
  }

  return (
    <>
      <ProductFacet f={f} set={set} />
      {labels.error != null && !labels.data && (
        <ErrorAlert error={labels.error} onRetry={labels.refetch} title="Couldn't load labels" />
      )}
      {labels.loading && <div className="space-y-2" aria-hidden><Skeleton.Line /><Skeleton.Line width="w-2/3" /></div>}

      {keys.map(k => (
        <FacetSection key={k} title={k} mono>
          <div className="flex flex-wrap gap-1">
            {(all[k] ?? (f.labels[k] ? [f.labels[k]] : [])).slice(0, MAX_VALUES).map(v => (
              <FilterChip key={v} label={v} active={f.labels[k] === v} onToggle={() => setLabel(k, v)} />
            ))}
            {(all[k]?.length ?? 0) > MAX_VALUES && <span className="self-center text-2xs text-fg-muted">+{(all[k]?.length ?? 0) - MAX_VALUES} more: search</span>}
          </div>
        </FacetSection>
      ))}

      {others.length > 0 && (
        <Select
          aria-label="Filter by another label"
          value=""
          onChange={e => { if (e.target.value) setExtra(x => [...x, e.target.value]) }}
          className="h-8"
        >
          <option value="">+ Filter by another label…</option>
          {others.map(k => <option key={k} value={k}>{k}</option>)}
        </Select>
      )}

      <FacetSection title="Kind">
        <div className="flex flex-wrap gap-1">
          {kinds.map(k => (
            <FilterChip
              key={k}
              label={sourceKindName(k)}
              leading={<ProviderIcon provider={k} className="size-3.5" />}
              active={f.kind === k}
              onToggle={() => set({ kind: f.kind === k ? '' : k })}
            />
          ))}
        </div>
      </FacetSection>

      <FacetSection title="Health">
        <div className="flex flex-wrap gap-1">
          {HEALTHS.map(h => (
            <FilterChip key={h.value} label={h.label} tone={h.tone} active={f.health === h.value} onToggle={() => set({ health: f.health === h.value ? '' : h.value })} />
          ))}
        </div>
      </FacetSection>
    </>
  )
}

const MAX_PRODUCT_CHIPS = 10

/** Products as the first facet: one click narrows to everything a product runs on. */
function ProductFacet({ f, set }: { f: Filters; set: (p: Partial<Filters>) => void }) {
  const products = useQuery(['products'], () => api.listProducts(), { staleMs: 60_000 })
  const items = (products.data?.items ?? []).filter(p => (p.stats?.sources ?? 0) > 0)
  if (!items.length && !f.product) return null
  type Ref = Pick<Product, 'id' | 'name' | 'display_name'>
  const chips: Ref[] = items.slice(0, MAX_PRODUCT_CHIPS)
  // Keep the chosen product visible even when it's not among the first chips.
  if (f.product && !chips.some(p => p.id === f.product?.id)) chips.unshift(f.product)
  const rest = items.filter(p => !chips.some(c => c.id === p.id))
  const toggle = (p: Ref) => set({ product: f.product?.id === p.id ? null : { id: p.id, name: p.name, display_name: p.display_name } })
  return (
    <FacetSection title="Product">
      <div className="flex flex-wrap gap-1">
        {chips.map(p => <FilterChip key={p.id} label={productTitle(p)} active={f.product?.id === p.id} onToggle={() => toggle(p)} />)}
      </div>
      {rest.length > 0 && (
        <Select
          aria-label="Filter by another product"
          value=""
          onChange={e => { const p = rest.find(x => x.id === e.target.value); if (p) toggle(p) }}
          className="h-8"
        >
          <option value="">+ {rest.length} more products…</option>
          {rest.map(p => <option key={p.id} value={p.id}>{productTitle(p)}</option>)}
        </Select>
      )}
    </FacetSection>
  )
}

function FacetSection({ title, mono, children }: { title: string; mono?: boolean; children: React.ReactNode }) {
  return (
    <section className="flex flex-col gap-2">
      <h3 className={cn('text-2xs font-semibold uppercase tracking-wider text-fg-muted', mono && 'font-mono normal-case tracking-normal')}>{title}</h3>
      {children}
    </section>
  )
}

/** The chosen filters as removable chips above the results. */
function ActiveFilters({ f, set }: { f: Filters; set: (p: Partial<Filters>) => void }) {
  const chips: { key: string; text: React.ReactNode; clear: () => void }[] = []
  if (f.product) chips.push({ key: 'prod', text: <>product: <b className="font-medium text-fg">{productTitle(f.product)}</b></>, clear: () => set({ product: null }) })
  if (f.service) chips.push({ key: 'svc', text: <>service: <b className="font-medium text-fg">{f.service.display_name || f.service.name}</b></>, clear: () => set({ service: null }) })
  for (const [k, v] of Object.entries(f.labels)) {
    chips.push({
      key: `l:${k}`,
      text: <span className="font-mono">{k}=<b className="font-medium text-fg">{v}</b></span>,
      clear: () => { const n = { ...f.labels }; delete n[k]; set({ labels: n }) },
    })
  }
  if (f.kind) chips.push({ key: 'kind', text: <>kind: <b className="font-medium text-fg">{sourceKindName(f.kind)}</b></>, clear: () => set({ kind: '' }) })
  if (f.health) chips.push({ key: 'health', text: <>health: <b className="font-medium text-fg">{f.health}</b></>, clear: () => set({ health: '' }) })
  if (!chips.length) return null
  return (
    <div className="flex flex-wrap items-center gap-1.5">
      {chips.map(c => (
        <span key={c.key} className="inline-flex h-6 items-center gap-1 rounded-control border border-accent-line bg-accent-soft pl-2 pr-0.5 text-xs text-fg-secondary">
          {c.text}
          <IconButton size="xs" label="Remove filter" onClick={c.clear}><X className="size-3" /></IconButton>
        </span>
      ))}
    </div>
  )
}
