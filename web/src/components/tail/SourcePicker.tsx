import { useState } from 'react'
import { Radio, SearchX } from 'lucide-react'
import Modal from '../ui/Modal'
import Button from '../ui/Button'
import Checkbox from '../ui/Checkbox'
import ProviderIcon from '../ui/ProviderIcon'
import HealthBadge from '../ui/HealthBadge'
import EmptyState from '../ui/EmptyState'
import Skeleton from '../ui/Skeleton'
import { SearchInput } from '../ui/Input'
import { ErrorAlert } from '../forms/QueryState'
import { api } from '../../lib/api'
import { useInfiniteList } from '../../lib/query'
import { useDebouncedValue } from '../../lib/useDebouncedValue'
import { roleAtLeast } from '../../lib/session'
import { sourceKindName } from '../../lib/providers'
import { rememberSourceName } from '../../lib/sourceNames'
import { cn } from '../../lib/cn'

interface PanelProps {
  /** Already shown; listed as disabled. */
  exclude?: string[]
  confirmLabel: string
  onConfirm: (ids: string[]) => void
  onCancel?: () => void
  autoFocus?: boolean
}

/** Search every source you can read and pick one or more to tail together. */
export function SourcePickerPanel({ exclude = [], confirmLabel, onConfirm, onCancel, autoFocus }: PanelProps) {
  const [q, setQ] = useState('')
  const debounced = useDebouncedValue(q, 250)
  const [picked, setPicked] = useState<string[]>([])
  const list = useInfiniteList(['sources', 'picker', debounced], cursor => api.listSources({ q: debounced || undefined, limit: 50, cursor }))

  function toggle(id: string, name: string, on: boolean) {
    rememberSourceName(id, name)
    setPicked(p => (on ? [...p, id] : p.filter(x => x !== id)))
  }

  return (
    <div className="flex min-h-0 flex-col gap-3">
      <SearchInput
        value={q}
        onChange={setQ}
        placeholder="Search sources by name, service or label…"
        aria-label="Search sources"
        autoFocus={autoFocus}
      />
      <div className="max-h-[50vh] min-h-48 overflow-auto rounded-card border border-line bg-surface">
        {list.loading && (
          <div className="space-y-3 p-3">{Array.from({ length: 6 }, (_, i) => <Skeleton.Line key={i} width={i % 2 ? 'w-2/3' : 'w-1/2'} />)}</div>
        )}
        {list.error != null && list.items.length === 0 && <ErrorAlert error={list.error} onRetry={list.refetch} className="m-3" />}
        {!list.loading && !list.error && list.items.length === 0 && (
          <EmptyState
            compact
            icon={<SearchX />}
            tone="neutral"
            title={debounced ? 'No sources match' : 'No sources yet'}
            description={debounced ? 'Try another name, or a label like team=payments.' : 'Sources appear once an admin adds a connection or enrolls agents.'}
          />
        )}
        <ul className="divide-y divide-line">
          {list.items.map(s => {
            const readable = roleAtLeast(s.access, 'viewer')
            const already = exclude.includes(s.id)
            return (
              <li key={s.id} className={cn('flex items-center gap-3 px-3 py-2', (!readable || already) && 'opacity-60')}>
                <Checkbox
                  checked={picked.includes(s.id) || already}
                  disabled={!readable || already}
                  onChange={on => toggle(s.id, s.name, on)}
                  label={<span className="sr-only">Select {s.name}</span>}
                />
                <ProviderIcon provider={s.kind} />
                <div className="min-w-0 flex-1">
                  <div className="truncate text-sm text-fg">{s.name}</div>
                  <div className="truncate text-xs text-fg-muted">
                    {sourceKindName(s.kind)}
                    {already && ' · already in this pane'}
                    {!readable && " · you don't have access"}
                  </div>
                </div>
                <HealthBadge status={s.status} size="sm" />
              </li>
            )
          })}
        </ul>
        {list.hasMore && (
          <div className="flex justify-center p-2">
            <Button size="sm" variant="ghost" onClick={list.loadMore} loading={list.loadingMore}>Show more</Button>
          </div>
        )}
      </div>
      <div className="flex items-center justify-between gap-2">
        <span className="text-xs text-fg-muted">
          {picked.length ? `${picked.length} selected. Lines from all of them are merged in time order.` : 'Pick one or more sources.'}
        </span>
        <div className="flex gap-2">
          {onCancel && <Button variant="ghost" onClick={onCancel}>Cancel</Button>}
          <Button variant="primary" leftIcon={<Radio />} disabled={picked.length === 0} onClick={() => onConfirm(picked)}>
            {confirmLabel}
          </Button>
        </div>
      </div>
    </div>
  )
}

/** Modal wrapper used for "Add source" and "Split pane". */
export default function SourcePickerDialog({ title, description, ...props }: PanelProps & { title: string; description?: string; onCancel: () => void }) {
  return (
    <Modal title={title} description={description} onClose={props.onCancel} size="lg">
      <SourcePickerPanel {...props} autoFocus />
    </Modal>
  )
}
