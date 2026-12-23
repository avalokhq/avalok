import { useEffect, useState } from 'react'
import { ChevronDown, FolderTree } from 'lucide-react'
import { SearchInput, Select } from '../ui/Input'
import Popover from '../ui/Popover'
import LayoutToggle from '../ui/LayoutToggle'
import HealthFilter from '../ui/HealthFilter'
import { LabelFilter, LabelFilterChips, LabelFilterPanel } from '../ui/LabelFilter'
import Button from '../ui/Button'
import Skeleton from '../ui/Skeleton'
import { api } from '../../lib/api'
import { useQuery } from '../../lib/query'
import { useDebouncedValue } from '../../lib/useDebouncedValue'
import type { CatalogFilters, CatalogSort } from '../../lib/catalogFilters'
import { GROUP_BY_PRODUCT, groupKeyLabel } from '../../lib/products'
import { cn } from '../../lib/cn'

interface Props {
  filters: CatalogFilters
  onChange: (patch: Partial<CatalogFilters>) => void
  layout: 'list' | 'grid'
  onLayoutChange: (l: 'list' | 'grid') => void
}

/** Search, label facets, grouping, health, sort and layout for the catalog. */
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
        <GroupPicker group={filters.group} then={filters.then} onChange={(group, then) => onChange({ group, then })} />
        <HealthFilter value={filters.health} onChange={health => onChange({ health })} />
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

      <LabelFilterChips selected={filters.labels} onChange={labels => onChange({ labels })} />
    </div>
  )
}

function LabelPicker({ selected, onChange }: { selected: string[]; onChange: (labels: string[]) => void }) {
  return <LabelFilter selected={selected}>{() => <LabelPickerPanel selected={selected} onChange={onChange} />}</LabelFilter>
}

function LabelPickerPanel({ selected, onChange }: { selected: string[]; onChange: (labels: string[]) => void }) {
  const { data, error, loading, refetch } = useQuery(['labels'], api.labels, { staleMs: 60_000 })
  return (
    <LabelFilterPanel
      title="Show services with these labels"
      keys={data?.keys}
      loading={loading}
      error={error}
      onRetry={refetch}
      emptyText="No labels yet. Labels come from connections, discovery and manual edits."
      allOf="a service must have all of them"
      selected={selected}
      onChange={onChange}
    />
  )
}

/** Keys offered first when they exist: the usual product / team / environment labels. */
const PREFERRED_GROUP_KEYS = ['product', 'app.kubernetes.io/part-of', 'team', 'owner', 'env', 'environment', 'region', 'cloud']

/** Sorts label keys with the usual grouping keys first and Avalok's own keys last. */
function groupKeys(keys: string[]): string[] {
  const rank = (k: string) => {
    const i = PREFERRED_GROUP_KEYS.indexOf(k)
    if (i >= 0) return i
    return k.startsWith('avalok.io/') ? 1000 : 100
  }
  return keys.slice().sort((a, b) => rank(a) - rank(b) || a.localeCompare(b))
}

function GroupPicker({ group, then, onChange }: { group: string; then: string; onChange: (group: string, then: string) => void }) {
  return (
    <Popover
      label="Group services"
      width={320}
      trigger={({ open, toggle }) => (
        <Button
          variant="secondary"
          onClick={toggle}
          aria-expanded={open}
          leftIcon={<FolderTree />}
          rightIcon={<ChevronDown className={cn('size-3.5 transition-transform', open && 'rotate-180')} />}
        >
          {group ? <span className="max-w-48 truncate">Group: {groupKeyLabel(group)}{then && ` › ${then}`}</span> : 'Group'}
        </Button>
      )}
    >
      {() => <GroupPickerPanel group={group} then={then} onChange={onChange} />}
    </Popover>
  )
}

function GroupPickerPanel({ group, then, onChange }: { group: string; then: string; onChange: (group: string, then: string) => void }) {
  const { data, error, loading, refetch } = useQuery(['labels'], api.labels, { staleMs: 60_000 })
  const keys = groupKeys([...new Set([...Object.keys(data?.keys ?? {}), ...(group ? [group] : []), ...(then ? [then] : [])])]).filter(k => k !== GROUP_BY_PRODUCT)

  return (
    <div className="flex flex-col gap-3 p-3">
      <div className="text-xs font-medium text-fg-secondary">Group services by label, e.g. product, then environment</div>
      {loading && <div className="space-y-2"><Skeleton.Line /><Skeleton.Line width="w-2/3" /></div>}
      {error != null && !data && (
        <div className="text-xs text-danger">
          Couldn't load labels. <Button variant="link" size="sm" onClick={refetch}>Retry</Button>
        </div>
      )}
      {data && (
        <>
          <Select aria-label="Group by" value={group} onChange={e => onChange(e.target.value, e.target.value === then ? '' : then)} className="h-8">
            <option value="">No grouping</option>
            <option value={GROUP_BY_PRODUCT}>Product</option>
            {keys.map(k => <option key={k} value={k}>{k}</option>)}
          </Select>
          <Select aria-label="Then by" value={then} disabled={!group} onChange={e => onChange(group, e.target.value)} className="h-8">
            <option value="">Then: nothing</option>
            {keys.filter(k => k !== group).map(k => <option key={k} value={k}>Then: {k}</option>)}
          </Select>
          <p className="text-2xs text-fg-muted">
            {group === GROUP_BY_PRODUCT
              ? 'A service shows up under every product that contains one of its sources.'
              : "Groups use the labels of each service's sources, so a service running in several environments shows up under each one."}
          </p>
          {keys.length === 0 && <p className="text-2xs text-fg-muted">Add labels such as env to services, connections or agents to group by them too.</p>}
        </>
      )}
    </div>
  )
}
