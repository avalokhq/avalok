import { useState } from 'react'
import { Check, Layers } from 'lucide-react'
import { api } from '../../lib/api'
import { useQuery } from '../../lib/query'
import { useDebouncedValue } from '../../lib/useDebouncedValue'
import { plural } from '../../lib/format'
import { cn } from '../../lib/cn'
import type { Service } from '../../lib/types'
import { SearchInput } from '../ui/Input'
import Skeleton from '../ui/Skeleton'
import HealthBadge from '../ui/HealthBadge'
import { ErrorAlert } from '../forms/QueryState'

interface ServicePickerProps {
  value: Service | null
  onChange: (service: Service | null) => void
  /** Offer a "No service" row at the top. */
  allowNone?: boolean
  label?: string
}

/** Searchable single-select list of services (GET /services?q=, 20 at a time). */
export default function ServicePicker({ value, onChange, allowNone, label = 'Services' }: ServicePickerProps) {
  const [q, setQ] = useState('')
  const debounced = useDebouncedValue(q.trim(), 250)
  const list = useQuery(['services', 'pick', debounced], () => api.listServices({ q: debounced || undefined, limit: 20, sort: 'name' }))
  const items = list.data?.items ?? []

  const row = (key: string, selected: boolean, onSelect: () => void, content: React.ReactNode) => (
    <li key={key} role="none">
      <button
        type="button"
        role="option"
        aria-selected={selected}
        onClick={onSelect}
        className={cn(
          'flex w-full cursor-pointer items-center gap-2.5 px-3 py-2 text-left text-sm transition-colors hover:bg-hover',
          selected && 'bg-selected',
        )}
      >
        <span className="flex size-4 shrink-0 items-center justify-center text-accent">{selected && <Check className="size-4" />}</span>
        {content}
      </button>
    </li>
  )

  return (
    <div className="flex flex-col gap-2">
      <SearchInput value={q} onChange={setQ} placeholder="Search services…" aria-label={`Search ${label.toLowerCase()}`} />
      <div className="overflow-hidden rounded-card border border-line bg-surface">
        {list.error ? (
          <div className="p-3"><ErrorAlert error={list.error} onRetry={list.refetch} title="Couldn't load services" /></div>
        ) : list.loading ? (
          <div className="flex flex-col gap-2 p-3">
            {Array.from({ length: 4 }, (_, i) => <Skeleton.Line key={i} width={i % 2 ? 'w-2/3' : 'w-1/2'} />)}
          </div>
        ) : (
          <ul role="listbox" aria-label={label} className="max-h-60 divide-y divide-line overflow-auto">
            {allowNone && row('none', value === null, () => onChange(null), <span className="text-fg-muted">No service</span>)}
            {items.map(s => row(s.id, value?.id === s.id, () => onChange(s), (
              <>
                <Layers aria-hidden className="size-4 shrink-0 text-fg-muted" />
                <span className="min-w-0 flex-1 truncate text-fg">{s.display_name || s.name}</span>
                <span className="shrink-0 text-xs text-fg-muted tabular-nums">{plural(s.source_count, 'source')}</span>
                <HealthBadge status={s.status} size="sm" />
              </>
            )))}
            {items.length === 0 && (
              <li role="none" className="px-3 py-6 text-center text-sm text-fg-muted">
                {debounced ? `No services match “${debounced}”.` : 'No services yet.'}
              </li>
            )}
          </ul>
        )}
      </div>
      {value && !items.some(s => s.id === value.id) && (
        <p className="text-xs text-fg-muted">Selected: <span className="font-medium text-fg">{value.display_name || value.name}</span></p>
      )}
    </div>
  )
}
