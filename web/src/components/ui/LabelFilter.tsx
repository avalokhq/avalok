import { useState } from 'react'
import { ChevronDown, Tag, X } from 'lucide-react'
import Popover from './Popover'
import Button from './Button'
import FilterChip from './FilterChip'
import Skeleton from './Skeleton'
import { Select } from './Input'
import { toggleLabel } from '../../lib/catalogFilters'
import { cn } from '../../lib/cn'

/** "Labels" button that opens a label filter panel (pass a `LabelFilterPanel` as children). */
export function LabelFilter({ selected, label = 'Filter by label', children }: {
  selected: string[]
  label?: string
  children: () => React.ReactNode
}) {
  return (
    <Popover
      label={label}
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
      {children}
    </Popover>
  )
}

interface PanelProps {
  /** e.g. "Show services with these labels". */
  title: string
  /** Label keys and their values; undefined while loading. */
  keys: Record<string, string[]> | undefined
  loading?: boolean
  error?: unknown
  onRetry?: () => void
  /** Shown when there are no labels at all. */
  emptyText: string
  /** e.g. "a service must have all of them". */
  allOf: string
  selected: string[]
  onChange: (labels: string[]) => void
}

/** Pick a label key, then toggle its values. Several labels narrow the list (all must match). */
export function LabelFilterPanel({ title, keys: data, loading, error, onRetry, emptyText, allOf, selected, onChange }: PanelProps) {
  const keys = Object.keys(data ?? {}).sort()
  const [key, setKey] = useState('')
  const activeKey = key || keys.find(k => selected.some(s => s.startsWith(`${k}=`))) || keys[0] || ''
  const values = (data?.[activeKey] ?? []).slice().sort()

  return (
    <div className="p-3">
      <div className="mb-2 text-xs font-medium text-fg-secondary">{title}</div>
      {loading && <div className="space-y-2"><Skeleton.Line /><Skeleton.Line width="w-2/3" /></div>}
      {error != null && !data && (
        <div className="text-xs text-danger">
          Couldn't load labels. {onRetry && <Button variant="link" size="sm" onClick={onRetry}>Retry</Button>}
        </div>
      )}
      {data && keys.length === 0 && <p className="text-xs text-fg-muted">{emptyText}</p>}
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
          <p className="mt-3 text-2xs text-fg-muted">Several labels narrow the list: {allOf}.</p>
        </>
      )}
    </div>
  )
}

/** The active label filters as removable chips, with "Clear labels". Renders nothing when empty. */
export function LabelFilterChips({ selected, onChange }: { selected: string[]; onChange: (labels: string[]) => void }) {
  if (selected.length === 0) return null
  return (
    <div className="flex flex-wrap items-center gap-1.5">
      {selected.map(l => {
        const [k, ...rest] = l.split('=')
        return (
          <span key={l} className="inline-flex h-6 items-center gap-1 rounded-control border border-accent-line bg-accent-soft pl-2 pr-0.5 font-mono text-2xs text-fg">
            <span className="text-fg-muted">{k}=</span>{rest.join('=')}
            <button
              type="button"
              aria-label={`Remove filter ${l}`}
              onClick={() => onChange(selected.filter(x => x !== l))}
              className="flex size-5 cursor-pointer items-center justify-center rounded-control text-fg-muted transition-colors hover:bg-hover hover:text-fg"
            >
              <X className="size-3" />
            </button>
          </span>
        )
      })}
      <Button variant="link" size="sm" onClick={() => onChange([])} className="ml-1 text-xs">
        Clear labels
      </Button>
    </div>
  )
}
