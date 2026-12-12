import { useEffect, useMemo, useRef, useState } from 'react'
import { useVirtualizer } from '@tanstack/react-virtual'
import { Download, FilterX, ScrollText } from 'lucide-react'
import { api, type AuditParams } from '../../lib/api'
import { cn } from '../../lib/cn'
import { formatCount, formatDateTime, formatRelative } from '../../lib/format'
import { useInfiniteList } from '../../lib/query'
import type { AuditEvent } from '../../lib/types'
import { useDebouncedValue } from '../../lib/useDebouncedValue'
import { ErrorAlert } from '../forms/QueryState'
import Button from '../ui/Button'
import ButtonLink from '../ui/ButtonLink'
import Card from '../ui/Card'
import EmptyState from '../ui/EmptyState'
import FormField from '../ui/FormField'
import Input, { SearchInput } from '../ui/Input'
import SegmentedControl from '../ui/SegmentedControl'
import Skeleton from '../ui/Skeleton'
import { SpinnerIcon } from '../ui/Spinner'
import { localToRFC3339 } from './adminHelpers'
import { OutcomeBadge } from './AuditBits'
import AuditDrawer from './AuditDrawer'

type Outcome = '' | AuditEvent['outcome']

const ACTION_PREFIXES = ['auth.', 'user.', 'team.', 'auth_provider.', 'source.', 'service.', 'connection.', 'agent.', 'file.', 'stream.', 'settings.', 'import.']
const ROW_H = 44
const COLS = 'grid-cols-[10rem_minmax(0,1.3fr)_minmax(0,1.2fr)_minmax(0,1.4fr)_6.5rem_8rem]'

function targetText(e: AuditEvent) {
  return [e.target_type, e.target_name || e.target_id].filter(Boolean).join(' · ')
}

export default function AuditTab() {
  const [actor, setActor] = useState('')
  const [action, setAction] = useState('')
  const [outcome, setOutcome] = useState<Outcome>('')
  const [from, setFrom] = useState('')
  const [to, setTo] = useState('')
  const [open, setOpen] = useState<AuditEvent | null>(null)

  const dActor = useDebouncedValue(actor.trim(), 300)
  const dAction = useDebouncedValue(action.trim(), 300)
  const fromIso = localToRFC3339(from)
  const toIso = localToRFC3339(to)
  const rangeError = fromIso && toIso && fromIso > toIso ? '"From" is after "To".' : null

  const params = useMemo<AuditParams>(() => {
    const p: AuditParams = {}
    if (dActor) p.actor = dActor
    if (dAction) p.action = dAction
    if (outcome) p.outcome = outcome
    if (!rangeError) {
      if (fromIso) p.from = fromIso
      if (toIso) p.to = toIso
    }
    return p
  }, [dActor, dAction, outcome, fromIso, toIso, rangeError])

  const list = useInfiniteList<AuditEvent>(['audit', params], cursor => api.listAudit({ ...params, cursor, limit: 100 }))
  const filtered = Object.keys(params).length > 0
  const anyInput = !!(actor || action || outcome || from || to)

  function clear() {
    setActor('')
    setAction('')
    setOutcome('')
    setFrom('')
    setTo('')
  }

  return (
    <div className="flex flex-col gap-4">
      <Card padding="md">
        <div className="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto_auto_auto]">
          <FormField label="Actor" htmlFor="audit-actor">
            <SearchInput id="audit-actor" value={actor} onChange={setActor} placeholder="Email or user ID" />
          </FormField>
          <FormField label="Action" htmlFor="audit-action" hint="prefix">
            <Input
              id="audit-action"
              list="audit-action-prefixes"
              value={action}
              onChange={e => setAction(e.target.value)}
              placeholder="e.g. auth. or user.update"
              className="font-mono"
            />
            <datalist id="audit-action-prefixes">
              {ACTION_PREFIXES.map(p => <option key={p} value={p} />)}
            </datalist>
          </FormField>
          <FormField label="From" htmlFor="audit-from" error={rangeError}>
            <Input id="audit-from" type="datetime-local" value={from} onChange={e => setFrom(e.target.value)} invalid={!!rangeError} />
          </FormField>
          <FormField label="To" htmlFor="audit-to">
            <Input id="audit-to" type="datetime-local" value={to} onChange={e => setTo(e.target.value)} invalid={!!rangeError} />
          </FormField>
          <div className="flex flex-col">
            <span className="mb-1.5 block text-xs font-medium text-fg-secondary" aria-hidden>Outcome</span>
            <SegmentedControl<Outcome>
              label="Outcome"
              value={outcome}
              onChange={setOutcome}
              options={[
                { value: '', label: 'All' },
                { value: 'success', label: 'Success' },
                { value: 'denied', label: 'Denied' },
                { value: 'error', label: 'Error' },
              ]}
            />
          </div>
        </div>
        <div className="mt-3 flex flex-wrap items-center justify-between gap-3 border-t border-line pt-3">
          <span className="text-xs text-fg-muted" aria-live="polite">
            {list.loading ? 'Loading…' : `${formatCount(list.total || list.items.length)} ${(list.total || list.items.length) === 1 ? 'event' : 'events'}${filtered ? ' match these filters' : ''}`}
            {' · '}Times are in your local time zone.
          </span>
          <div className="flex flex-wrap items-center gap-2">
            {anyInput && <Button variant="ghost" size="sm" leftIcon={<FilterX className="size-4" />} onClick={clear}>Clear filters</Button>}
            <ButtonLink size="sm" href={api.auditExportURL('csv', params)} download leftIcon={<Download className="size-4" />}>Export CSV</ButtonLink>
            <ButtonLink size="sm" href={api.auditExportURL('jsonl', params)} download leftIcon={<Download className="size-4" />}>Export JSONL</ButtonLink>
          </div>
        </div>
      </Card>

      {list.error ? (
        <ErrorAlert error={list.error} onRetry={list.refetch} title="Couldn't load the audit log" />
      ) : list.loading ? (
        <Card padding="none" aria-busy>
          <div className="p-4"><Skeleton.TableRows rows={10} /></div>
        </Card>
      ) : list.items.length === 0 ? (
        <Card padding="none">
          {anyInput ? (
            <EmptyState
              icon={<FilterX />}
              title="No events match"
              description="Try a wider time range or a shorter action prefix."
              action={<Button variant="secondary" onClick={clear}>Clear filters</Button>}
            />
          ) : (
            <EmptyState
              icon={<ScrollText />}
              title="Nothing recorded yet"
              description="Sign-ins, changes to users, teams and sources, file downloads and live tails all show up here."
            />
          )}
        </Card>
      ) : (
        <AuditTable list={list} onOpen={setOpen} />
      )}

      {open && <AuditDrawer event={open} onClose={() => setOpen(null)} />}
    </div>
  )
}

function AuditTable({ list, onOpen }: { list: ReturnType<typeof useInfiniteList<AuditEvent>>; onOpen: (e: AuditEvent) => void }) {
  const { items, hasMore, loadingMore, loadMore } = list
  const scrollRef = useRef<HTMLDivElement>(null)
  const virtualizer = useVirtualizer({
    count: items.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => ROW_H,
    overscan: 12,
  })
  const rows = virtualizer.getVirtualItems()
  const last = rows.length ? rows[rows.length - 1].index : -1

  useEffect(() => {
    if (hasMore && !loadingMore && last >= items.length - 20) loadMore()
  }, [hasMore, loadingMore, last, items.length, loadMore])

  return (
    <Card padding="none" className="overflow-hidden">
      <div ref={scrollRef} className="max-h-[70vh] overflow-auto" role="table" aria-label="Audit events" aria-rowcount={items.length}>
        <div className="min-w-[56rem]">
          <div role="row" className={cn('sticky top-0 z-10 grid items-center gap-4 border-b border-line bg-surface-sunken px-4 py-2 text-xs font-medium text-fg-muted', COLS)}>
            <span role="columnheader">Time</span>
            <span role="columnheader">Actor</span>
            <span role="columnheader">Action</span>
            <span role="columnheader">Target</span>
            <span role="columnheader">Outcome</span>
            <span role="columnheader">IP</span>
          </div>
          <div role="rowgroup" style={{ height: virtualizer.getTotalSize(), position: 'relative' }}>
            {rows.map(vr => {
              const e = items[vr.index]
              const target = targetText(e)
              return (
                <div
                  key={e.id}
                  role="row"
                  aria-rowindex={vr.index + 1}
                  tabIndex={0}
                  aria-label={`${e.action} by ${e.actor_email || e.actor_id || 'system'}, ${formatDateTime(e.at)}. Open details`}
                  onClick={() => onOpen(e)}
                  onKeyDown={ev => {
                    if (ev.key === 'Enter' || ev.key === ' ') {
                      ev.preventDefault()
                      onOpen(e)
                    }
                  }}
                  style={{ position: 'absolute', top: 0, left: 0, right: 0, height: ROW_H, transform: `translateY(${vr.start}px)` }}
                  className={cn(
                    'grid cursor-pointer items-center gap-4 border-b border-line px-4 text-sm transition-colors hover:bg-hover',
                    'focus-visible:bg-hover focus-visible:-outline-offset-2',
                    COLS,
                  )}
                >
                  <span role="cell" className="truncate tabular-nums text-fg-secondary" title={formatDateTime(e.at)}>{formatRelative(e.at)}</span>
                  <span role="cell" className="truncate text-fg" title={e.actor_email || e.actor_id}>{e.actor_email || e.actor_id || <span className="text-fg-muted">System</span>}</span>
                  <span role="cell" className="truncate font-mono text-xs text-fg" title={e.action}>{e.action}</span>
                  <span role="cell" className="truncate text-fg-secondary" title={target}>{target || '—'}</span>
                  <span role="cell"><OutcomeBadge outcome={e.outcome} /></span>
                  <span role="cell" className="truncate font-mono text-xs text-fg-muted">{e.ip || '—'}</span>
                </div>
              )
            })}
          </div>
          {(hasMore || loadingMore) && (
            <div className="flex items-center justify-center gap-2 py-3 text-xs text-fg-muted">
              {loadingMore ? <><SpinnerIcon /> Loading older events…</> : <Button variant="ghost" size="sm" onClick={loadMore}>Load older events</Button>}
            </div>
          )}
          {!hasMore && !loadingMore && items.length > 0 && (
            <div className="py-3 text-center text-xs text-fg-muted">Start of the log for these filters.</div>
          )}
        </div>
      </div>
    </Card>
  )
}
