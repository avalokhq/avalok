import { useState } from 'react'
import { Link } from 'react-router-dom'
import { ChevronRight, FolderSearch, SearchX } from 'lucide-react'
import Button from '../ui/Button'
import EmptyState from '../ui/EmptyState'
import ProviderIcon from '../ui/ProviderIcon'
import HealthBadge from '../ui/HealthBadge'
import Skeleton from '../ui/Skeleton'
import { SearchInput } from '../ui/Input'
import { ErrorAlert } from '../forms/QueryState'
import { api } from '../../lib/api'
import { useInfiniteList } from '../../lib/query'
import { useDebouncedValue } from '../../lib/useDebouncedValue'
import { isBrowsable, sourceKindName } from '../../lib/providers'
import { roleAtLeast } from '../../lib/session'

/** Sources that hold files (object storage prefixes, VM file paths, IIS logs) you can read. */
export default function BrowsableSources({ onPick }: { onPick?: () => void }) {
  const [q, setQ] = useState('')
  const debounced = useDebouncedValue(q, 250)
  const list = useInfiniteList(['sources', 'browsable', debounced], cursor => api.listSources({ q: debounced || undefined, limit: 100, cursor }))
  const items = list.items.filter(s => isBrowsable(s.kind) && roleAtLeast(s.access, 'viewer'))

  return (
    <div className="space-y-3">
      <SearchInput value={q} onChange={setQ} placeholder="Search sources…" aria-label="Search sources" autoFocus />
      <div className="overflow-hidden rounded-card border border-line bg-surface shadow-sm">
        {list.loading && (
          <div className="space-y-3 p-4">{Array.from({ length: 5 }, (_, i) => <Skeleton.Line key={i} width={i % 2 ? 'w-1/2' : 'w-2/3'} />)}</div>
        )}
        {list.error != null && items.length === 0 && <ErrorAlert error={list.error} onRetry={list.refetch} className="m-3" title="Couldn't load sources" />}
        {!list.loading && list.error == null && items.length === 0 && (
          <EmptyState
            compact
            tone="neutral"
            icon={debounced ? <SearchX /> : <FolderSearch />}
            title={debounced ? 'No file sources match' : list.hasMore ? 'No file sources on this page' : 'No file sources yet'}
            description={
              list.hasMore
                ? 'Load more to keep looking.'
                : 'Files can be browsed for object storage prefixes, file paths on agents and IIS logs. Ask an admin to add one.'
            }
          />
        )}
        <ul className="divide-y divide-line">
          {items.map(s => (
            <li key={s.id}>
              <Link
                to={`/files?source=${encodeURIComponent(s.id)}`}
                onClick={onPick}
                className="flex items-center gap-3 px-4 py-2.5 transition-colors hover:bg-hover"
              >
                <ProviderIcon provider={s.kind} />
                <div className="min-w-0 flex-1">
                  <div className="truncate text-sm font-medium text-fg">{s.name}</div>
                  <div className="truncate text-xs text-fg-muted">{sourceKindName(s.kind)}</div>
                </div>
                <HealthBadge status={s.status} size="sm" />
                <ChevronRight className="size-4 text-fg-faint" aria-hidden />
              </Link>
            </li>
          ))}
        </ul>
        {list.hasMore && (
          <div className="flex justify-center border-t border-line p-2">
            <Button size="sm" variant="ghost" onClick={list.loadMore} loading={list.loadingMore}>Load more</Button>
          </div>
        )}
      </div>
    </div>
  )
}
