import { useState } from 'react'
import { FolderOpen, Layers, Radio, RefreshCw } from 'lucide-react'
import Checkbox from '../ui/Checkbox'
import Badge from '../ui/Badge'
import HealthBadge from '../ui/HealthBadge'
import ButtonLink from '../ui/ButtonLink'
import Button from '../ui/Button'
import IconButton from '../ui/IconButton'
import ProviderIcon from '../ui/ProviderIcon'
import LabelList from '../ui/LabelList'
import EmptyState from '../ui/EmptyState'
import Skeleton from '../ui/Skeleton'
import Tooltip from '../ui/Tooltip'
import { useToast } from '../ui/feedbackContext'
import { ErrorAlert } from '../forms/QueryState'
import { api, errorMessage } from '../../lib/api'
import type { InfiniteListResult } from '../../lib/query'
import { roleAtLeast, useCapabilities } from '../../lib/session'
import { isBrowsable, sourceKindName } from '../../lib/providers'
import { ROLE_HELP, ROLE_LABEL, ROLE_TONE } from '../../lib/roles'
import { formatRelative } from '../../lib/format'
import type { Service, Source } from '../../lib/types'

interface Props {
  /** The service or product the sources belong to (for the empty state). */
  owner: Pick<Service, 'name' | 'display_name'>
  list: InfiniteListResult<Source>
  /** Replaces the default empty-state text. */
  emptyDescription?: string
  /** Shows the service each source belongs to (product pages). */
  showService?: boolean
}

/** A service's or product's log sources: what you can do with each, its health, and a manual re-check. */
export default function SourcesTab({ owner, list, emptyDescription, showService }: Props) {
  const caps = useCapabilities()
  const toast = useToast()
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [checking, setChecking] = useState<Set<string>>(new Set())

  async function check(src: Source) {
    setChecking(s => new Set(s).add(src.id))
    try {
      const status = await api.checkSource(src.id)
      list.update(items => items.map(i => (i.id === src.id ? { ...i, status } : i)))
      if (status.health !== 'ok') toast.warning(`${src.name}: ${status.health}`, status.message)
      else toast.success(`${src.name} is healthy`)
    } catch (err) {
      toast.error(`Check failed for ${src.name}`, errorMessage(err))
    } finally {
      setChecking(s => { const n = new Set(s); n.delete(src.id); return n })
    }
  }

  function toggle(id: string, on: boolean) {
    setSelected(s => {
      const n = new Set(s)
      if (on) n.add(id)
      else n.delete(id)
      return n
    })
  }

  if (list.loading) {
    return (
      <div className="space-y-2">
        {Array.from({ length: 4 }, (_, i) => <Skeleton key={i} className="h-16 w-full !rounded-card" />)}
      </div>
    )
  }
  if (list.error != null && list.items.length === 0) return <ErrorAlert error={list.error} onRetry={list.refetch} title="Couldn't load sources" />
  if (list.items.length === 0) {
    return (
      <EmptyState
        icon={<Layers />}
        title="No log sources yet"
        description={emptyDescription ?? `${owner.display_name || owner.name} doesn't have any sources you can see. Sources come from connections and agents, or can be added by hand.`}
        action={caps.canManageCatalog ? <ButtonLink to="/fleet?tab=sources">Add a source</ButtonLink> : undefined}
      />
    )
  }

  const allSelected = selected.size > 0 && selected.size === list.items.length
  return (
    <div>
      <div className="mb-3 flex min-h-8 flex-wrap items-center gap-3">
        <Checkbox
          checked={allSelected}
          indeterminate={selected.size > 0 && !allSelected}
          onChange={on => setSelected(on ? new Set(list.items.map(s => s.id)) : new Set())}
          label={selected.size ? `${selected.size} selected` : 'Select all'}
        />
        {selected.size > 0 && (
          <ButtonLink
            to={`/tail?sources=${[...selected].map(encodeURIComponent).join(',')}`}
            size="sm"
            variant="primary"
            leftIcon={<Radio />}
          >
            Tail selected
          </ButtonLink>
        )}
        <span className="ml-auto text-xs text-fg-muted">{list.total.toLocaleString()} {list.total === 1 ? 'source' : 'sources'}</span>
      </div>

      <ul className="divide-y divide-line overflow-hidden rounded-card border border-line bg-surface shadow-sm">
        {list.items.map(src => {
          const canRead = roleAtLeast(src.access, 'read')
          const browsable = isBrowsable(src.kind)
          return (
            <li key={src.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3">
              <Checkbox checked={selected.has(src.id)} onChange={on => toggle(src.id, on)} label={<span className="sr-only">Select {src.name}</span>} />
              <span className="flex size-8 shrink-0 items-center justify-center rounded-control border border-line bg-surface-sunken">
                <ProviderIcon provider={src.kind} />
              </span>
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="truncate text-sm font-medium text-fg">{src.name}</span>
                  {src.access && (
                    <Tooltip content={ROLE_HELP[src.access]}>
                      <Badge tone={ROLE_TONE[src.access]} size="sm">{ROLE_LABEL[src.access]}</Badge>
                    </Tooltip>
                  )}
                  {(src.product_count ?? 0) > 1 && (
                    <Tooltip content="Anyone with access to one of these products can read this whole source.">
                      <Badge tone="info" size="sm">in {src.product_count} products</Badge>
                    </Tooltip>
                  )}
                </div>
                <div className="mt-0.5 flex flex-wrap items-center gap-x-2 text-xs text-fg-muted">
                  <span>{sourceKindName(src.kind)}</span>
                  {where(src) && <><span aria-hidden>·</span><span>{where(src)}</span></>}
                  {showService && src.effective_labels['avalok.io/service'] && <><span aria-hidden>·</span><span>service {src.effective_labels['avalok.io/service']}</span></>}
                  <span aria-hidden>·</span>
                  <span>{src.origin}</span>
                  {src.status.checked_at && <><span aria-hidden>·</span><span>checked {formatRelative(src.status.checked_at)}</span></>}
                </div>
                {src.status.message && src.status.health !== 'ok' && (
                  <p className="mt-1 text-xs text-warning">
                    {src.status.message}
                    {src.status.missing_since && <span className="text-fg-muted"> · Removed automatically unless it comes back (missing since {formatRelative(src.status.missing_since)})</span>}
                  </p>
                )}
                <LabelList labels={src.labels} max={4} className="mt-1.5" />
              </div>
              <HealthBadge status={src.status} size="sm" />
              <div className="flex items-center gap-1">
                {src.access !== 'read' && (
                  <IconButton label="Check now" onClick={() => void check(src)} disabled={checking.has(src.id)}>
                    <RefreshCw className={checking.has(src.id) ? 'size-4 animate-spin' : 'size-4'} />
                  </IconButton>
                )}
                {browsable && (
                  <ButtonLink
                    to={`/files?source=${encodeURIComponent(src.id)}`}
                    size="sm"
                    variant="ghost"
                    leftIcon={<FolderOpen />}
                    disabled={!canRead}
                  >
                    Files
                  </ButtonLink>
                )}
                <ButtonLink
                  to={`/tail?sources=${encodeURIComponent(src.id)}`}
                  size="sm"
                  variant="subtle"
                  leftIcon={<Radio />}
                  disabled={!canRead}
                >
                  Tail
                </ButtonLink>
              </div>
            </li>
          )
        })}
      </ul>
      {list.hasMore && (
        <div className="mt-3 flex justify-center">
          <Button onClick={list.loadMore} loading={list.loadingMore}>Load more sources</Button>
        </div>
      )}
    </div>
  )
}

/** Where a source lives: its cluster or server connection or agent, plus the namespace. */
function where(src: Source): string {
  const place = src.effective_labels['avalok.io/connection'] ?? src.effective_labels['avalok.io/agent'] ?? ''
  const ns = src.effective_labels['avalok.io/namespace']
  return ns ? `${place} › ${ns}` : place
}
