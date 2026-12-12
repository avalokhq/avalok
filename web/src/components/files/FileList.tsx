import { useState } from 'react'
import { ChevronRight, FileArchive, FileText, Folder, FolderOpen, HardDrive, RefreshCw, SearchX } from 'lucide-react'
import Button from '../ui/Button'
import IconButton from '../ui/IconButton'
import EmptyState from '../ui/EmptyState'
import Skeleton from '../ui/Skeleton'
import { SearchInput } from '../ui/Input'
import { SpinnerIcon } from '../ui/Spinner'
import { ErrorAlert } from '../forms/QueryState'
import { api } from '../../lib/api'
import { useInfiniteList } from '../../lib/query'
import { formatBytes, formatRelative } from '../../lib/format'
import { breadcrumbs } from '../../lib/filePaging'
import { cn } from '../../lib/cn'

interface Props {
  sourceId: string
  /** Folder being listed; "" is the source's root. */
  path: string
  selected?: string
  onOpenDir: (path: string) => void
  onOpenFile: (path: string) => void
}

const isCompressed = (name: string) => /\.(gz|gzip)$/i.test(name)

/** One folder of a source: breadcrumbs, a quick filter, and entries with "Load more". */
export default function FileList({ sourceId, path, selected, onOpenDir, onOpenFile }: Props) {
  const [filter, setFilter] = useState('')
  const list = useInfiniteList(['files', sourceId, path], cursor =>
    api.listFiles(sourceId, path, cursor).then(r => ({ items: r.entries ?? [], next_cursor: r.next_cursor, total: 0 })),
  )
  const f = filter.trim().toLowerCase()
  const entries = f ? list.items.filter(e => e.name.toLowerCase().includes(f)) : list.items
  const crumbs = breadcrumbs(path)

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <nav aria-label="Folder" className="flex flex-wrap items-center gap-0.5 border-b border-line px-3 py-2 text-xs">
        <button
          type="button"
          onClick={() => onOpenDir('')}
          className={cn('flex cursor-pointer items-center gap-1 rounded-control px-1.5 py-0.5 transition-colors hover:bg-hover', path ? 'text-fg-secondary' : 'font-medium text-fg')}
        >
          <HardDrive className="size-3.5" /> Root
        </button>
        {crumbs.map((c, i) => (
          <span key={c.path} className="flex min-w-0 items-center gap-0.5">
            <ChevronRight className="size-3 shrink-0 text-fg-faint" aria-hidden />
            <button
              type="button"
              onClick={() => onOpenDir(c.path)}
              aria-current={i === crumbs.length - 1 ? 'location' : undefined}
              className={cn(
                'max-w-40 cursor-pointer truncate rounded-control px-1.5 py-0.5 transition-colors hover:bg-hover',
                i === crumbs.length - 1 ? 'font-medium text-fg' : 'text-fg-secondary',
              )}
              title={c.path}
            >
              {c.name}
            </button>
          </span>
        ))}
        <IconButton label="Refresh folder" size="xs" className="ml-auto" onClick={list.refetch}>
          {list.loading ? <SpinnerIcon /> : <RefreshCw className="size-3.5" />}
        </IconButton>
      </nav>

      <div className="border-b border-line p-2">
        <SearchInput value={filter} onChange={setFilter} placeholder="Filter this folder…" aria-label="Filter this folder" />
      </div>

      <div className="min-h-0 flex-1 overflow-auto">
        {list.loading && list.items.length === 0 && (
          <div className="space-y-3 p-3">
            {Array.from({ length: 8 }, (_, i) => <Skeleton.Line key={i} width={i % 3 ? 'w-2/3' : 'w-1/2'} />)}
          </div>
        )}
        {list.error != null && list.items.length === 0 && (
          <div className="p-3">
            <ErrorAlert error={list.error} onRetry={list.refetch} title="Couldn't list this folder" />
            {path && <Button size="sm" variant="link" className="mt-2" onClick={() => onOpenDir('')}>Go to the root</Button>}
          </div>
        )}
        {!list.loading && list.error == null && entries.length === 0 && (
          <EmptyState
            compact
            tone="neutral"
            icon={f ? <SearchX /> : <FolderOpen />}
            title={f ? 'Nothing matches' : 'This folder is empty'}
            description={f ? (list.hasMore ? 'Only loaded entries are filtered. Load more to search further.' : undefined) : undefined}
          />
        )}
        <ul aria-label="Files and folders">
          {entries.map(e => {
            const Icon = e.is_dir ? Folder : isCompressed(e.name) ? FileArchive : FileText
            const active = !e.is_dir && e.path === selected
            return (
              <li key={e.path}>
                <button
                  type="button"
                  onClick={() => (e.is_dir ? onOpenDir(e.path) : onOpenFile(e.path))}
                  aria-current={active ? 'true' : undefined}
                  className={cn(
                    'flex w-full cursor-pointer items-center gap-2.5 px-3 py-1.5 text-left transition-colors',
                    active ? 'bg-accent-soft' : 'hover:bg-hover',
                  )}
                >
                  <Icon className={cn('size-4 shrink-0', e.is_dir ? 'text-accent' : 'text-fg-muted')} />
                  <span className={cn('min-w-0 flex-1 truncate text-sm', active ? 'font-medium text-fg' : 'text-fg')} title={e.name}>{e.name}</span>
                  {!e.is_dir && (
                    <span className="shrink-0 text-right text-xs text-fg-muted tabular-nums" title={e.modified ? `Modified ${formatRelative(e.modified)}` : undefined}>
                      {formatBytes(e.size)}
                    </span>
                  )}
                  {e.is_dir && <ChevronRight className="size-3.5 shrink-0 text-fg-faint" aria-hidden />}
                </button>
              </li>
            )
          })}
        </ul>
        {list.error != null && list.items.length > 0 && <ErrorAlert error={list.error} onRetry={list.loadMore} className="m-3" title="Couldn't load more" />}
        {list.hasMore && (
          <div className="flex justify-center p-2">
            <Button size="sm" variant="ghost" onClick={list.loadMore} loading={list.loadingMore}>Load more</Button>
          </div>
        )}
      </div>
    </div>
  )
}
