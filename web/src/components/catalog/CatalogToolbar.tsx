import { useEffect, useState } from 'react'
import { ChevronDown, Tag, X } from 'lucide-react'
import { SearchInput, Select } from '../ui/Input'
import Popover from '../ui/Popover'
import FilterChip from '../ui/FilterChip'
import LayoutToggle from '../ui/LayoutToggle'
import Button from '../ui/Button'
import Skeleton from '../ui/Skeleton'
import { api } from '../../lib/api'
import { useQuery } from '../../lib/query'
import { useDebouncedValue } from '../../lib/useDebouncedValue'
import { toggleLabel, type CatalogFilters, type CatalogSort } from '../../lib/catalogFilters'
import type { Health } from '../../lib/types'
import type { Tone } from '../../lib/statusTone'
import { cn } from '../../lib/cn'

const HEALTH_FILTERS: { value: Health | ''; label: string; tone?: Tone }[] = [
  { value: '', label: 'All' },
  { value: 'ok', label: 'Healthy', tone: 'success' },
  { value: 'degraded', label: 'Degraded', tone: 'warning' },
  { value: 'down', label: 'Down', tone: 'danger' },
  { value: 'unknown', label: 'Unknown', tone: 'neutral' },
]

interface Props {
  filters: CatalogFilters
  onChange: (patch: Partial<CatalogFilters>) => void
  layout: 'list' | 'grid'
  onLayoutChange: (l: 'list' | 'grid') => void
}

/** Search, label facets, health, sort and layout for the catalog. */
export default function CatalogToolbar({ filters, onChange, layout, onLayoutChange }: Props) {
  const [q, setQ] = useState(filters.q)
  const [syncedQ, setSyncedQ] = useState(filters.q)
  // The URL changed from elsewhere (Clear filters, back button): adopt it.
  if (filters.q !== syncedQ) {
    setSyncedQ(filters.q)
    setQ(filters.q)
  }
  const debounced = useDebouncedValue(q, 250)
  useEffect(() => {
    if (debounced === q && debounced !== filters.q) onChange({ q: debounced })
  }, [debounced, q, filters.q, onChange])

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <SearchInput
          value={q}
          onChange={setQ}
          placeholder="Search by name, description or label…"
          aria-label="Search services"
          wrapperClassName="w-full sm:w-80"
          data-search-focus
        />
        <LabelPicker selected={filters.labels} onChange={labels => onChange({ labels })} />
        <div className="flex flex-wrap items-center gap-1" role="group" aria-label="Health">
          {HEALTH_FILTERS.map(h => (
            <FilterChip
              key={h.value || 'all'}
              label={h.label}
              tone={h.tone}
              active={filters.health === h.value}
              onToggle={() => onChange({ health: h.value })}
            />
          ))}
        </div>
        <div className="ml-auto flex items-center gap-2">
          <Select
            aria-label="Sort by"
            value={filters.sort}
            onChange={e => onChange({ sort: e.target.value as CatalogSort })}
            className="h-8 w-auto"
          >
            <option value="name">Sort: Name</option>
            <option value="health">Sort: Health (worst first)</option>
            <option value="updated">Sort: Recently updated</option>
          </Select>
          <LayoutToggle layout={layout} onChange={onLayoutChange} />
        </div>
      </div>

      {filters.labels.length > 0 && (
        <div className="flex flex-wrap items-center gap-1.5">
          {filters.labels.map(l => {
            const [k, ...rest] = l.split('=')
            return (
              <span key={l} className="inline-flex h-6 items-center gap-1 rounded-control border border-accent-line bg-accent-soft pl-2 pr-0.5 font-mono text-2xs text-fg">
                <span className="text-fg-muted">{k}=</span>{rest.join('=')}
                <button
                  type="button"
                  aria-label={`Remove filter ${l}`}
                  onClick={() => onChange({ labels: filters.labels.filter(x => x !== l) })}
                  className="flex size-5 cursor-pointer items-center justify-center rounded-control text-fg-muted transition-colors hover:bg-hover hover:text-fg"
                >
                  <X className="size-3" />
                </button>
              </span>
            )
          })}
          <Button variant="link" size="sm" onClick={() => onChange({ labels: [] })} className="ml-1 text-xs">
            Clear labels
          </Button>
        </div>
      )}
    </div>
  )
}

function LabelPicker({ selected, onChange }: { selected: string[]; onChange: (labels: string[]) => void }) {
  return (
    <Popover
      label="Filter by label"
      width={340}
      trigger={({ open, toggle }) => (
        <Button
          variant="secondary"
          onClick={toggle}
          aria-expanded={open}
          leftIcon={<Tag />}
          rightIcon={<ChevronDown className={cn('size-3.5 transition-transform', open && 'rotate-180')} />}
        >
          Labels{selected.length > 0 && <span className="tabular-nums text-accent">{selected.length}</span>}
        </Button>
      )}
    >
      {() => <LabelPickerPanel selected={selected} onChange={onChange} />}
    </Popover>
  )
}

function LabelPickerPanel({ selected, onChange }: { selected: string[]; onChange: (labels: string[]) => void }) {
  const { data, error, loading, refetch } = useQuery(['labels'], api.labels, { staleMs: 60_000 })
  const keys = Object.keys(data?.keys ?? {}).sort()
  const [key, setKey] = useState('')
  const activeKey = key || keys.find(k => selected.some(s => s.startsWith(`${k}=`))) || keys[0] || ''
  const values = (data?.keys[activeKey] ?? []).slice().sort()

  return (
    <div className="p-3">
      <div className="mb-2 text-xs font-medium text-fg-secondary">Show services with these labels</div>
      {loading && <div className="space-y-2"><Skeleton.Line /><Skeleton.Line width="w-2/3" /></div>}
      {error != null && !data && (
        <div className="text-xs text-danger">
          Couldn't load labels. <Button variant="link" size="sm" onClick={refetch}>Retry</Button>
        </div>
      )}
      {data && keys.length === 0 && <p className="text-xs text-fg-muted">No labels yet. Labels come from connections, discovery and manual edits.</p>}
      {data && keys.length > 0 && (
        <>
          <Select aria-label="Label key" value={activeKey} onChange={e => setKey(e.target.value)} className="mb-3 h-8">
            {keys.map(k => <option key={k} value={k}>{k}</option>)}
          </Select>
          <div className="flex max-h-56 flex-wrap gap-1.5 overflow-auto">
            {values.map(v => (
              <FilterChip
                key={v}
                label={v}
                active={selected.includes(`${activeKey}=${v}`)}
                onToggle={() => onChange(toggleLabel(selected, activeKey, v))}
              />
            ))}
          </div>
          <p className="mt-3 text-2xs text-fg-muted">Several labels narrow the list: a service must have all of them.</p>
        </>
      )}
    </div>
  )
}
