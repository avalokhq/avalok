import { SearchInput, Select } from '../ui/Input'
import FilterChip from '../ui/FilterChip'
import LayoutToggle from '../ui/LayoutToggle'
import HealthFilter from '../ui/HealthFilter'
import { LabelFilter, LabelFilterChips, LabelFilterPanel } from '../ui/LabelFilter'
import type { ProductFilters, ProductSort } from '../../lib/productFilters'
import type { AccessLevel, Health } from '../../lib/types'

interface Props {
  filters: ProductFilters
  onChange: (patch: Partial<ProductFilters>) => void
  layout: 'list' | 'grid'
  onLayoutChange: (l: 'list' | 'grid') => void
  /** Label keys and values of the products you can see. */
  labelKeys: Record<string, string[]>
  healthCounts: Partial<Record<Health | '', number>>
  /** Products per level; omitted for admins and auditors, who have no per-product level. */
  accessCounts?: Partial<Record<AccessLevel | '', number>>
}

const ACCESS: { value: AccessLevel | ''; label: string }[] = [
  { value: '', label: 'All' },
  { value: 'owner', label: 'Owner' },
  { value: 'viewer', label: 'Viewer' },
]

/** Search, labels, health, your access, sort and layout for the products page (same layout as the catalog's). */
export default function ProductsToolbar({ filters, onChange, layout, onLayoutChange, labelKeys, healthCounts, accessCounts }: Props) {
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <SearchInput
          value={filters.q}
          onChange={q => onChange({ q })}
          placeholder="Search by name, description or label…"
          aria-label="Search products"
          wrapperClassName="w-full sm:w-80"
          data-search-focus
        />
        <LabelFilter selected={filters.labels}>
          {() => (
            <LabelFilterPanel
              title="Show products with these labels"
              keys={labelKeys}
              emptyText="No product has labels yet. Administrators set them on a product's About tab."
              allOf="a product must have all of them"
              selected={filters.labels}
              onChange={labels => onChange({ labels })}
            />
          )}
        </LabelFilter>
        <HealthFilter value={filters.health} onChange={health => onChange({ health })} counts={healthCounts} />
        {accessCounts && (
          <div className="flex flex-wrap items-center gap-1" role="group" aria-label="Your access">
            {ACCESS.map(a => (
              <FilterChip
                key={a.value || 'all'}
                label={a.value ? a.label : 'Any access'}
                count={accessCounts[a.value] ?? 0}
                active={filters.access === a.value}
                onToggle={() => onChange({ access: a.value })}
              />
            ))}
          </div>
        )}
        <div className="ml-auto flex items-center gap-2">
          <Select
            aria-label="Sort by"
            value={filters.sort}
            onChange={e => onChange({ sort: e.target.value as ProductSort })}
            className="h-8 w-auto"
          >
            <option value="name">Sort: Name</option>
            <option value="health">Sort: Health (worst first)</option>
            <option value="sources">Sort: Most sources</option>
          </Select>
          <LayoutToggle layout={layout} onChange={onLayoutChange} />
        </div>
      </div>
      <LabelFilterChips selected={filters.labels} onChange={labels => onChange({ labels })} />
    </div>
  )
}
