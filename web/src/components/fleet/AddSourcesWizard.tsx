import { useId, useState } from 'react'
import { ChevronRight, Folder, FolderOpen, SearchX, X } from 'lucide-react'
import { api, errorMessage } from '../../lib/api'
import { invalidate, useQuery } from '../../lib/query'
import { plural } from '../../lib/format'
import { sourceKindName } from '../../lib/providers'
import { cn } from '../../lib/cn'
import type { Agent, Connection, ExploreItem, Service } from '../../lib/types'
import Modal from '../ui/Modal'
import Button from '../ui/Button'
import Checkbox, { Radio } from '../ui/Checkbox'
import Skeleton from '../ui/Skeleton'
import EmptyState from '../ui/EmptyState'
import HealthBadge from '../ui/HealthBadge'
import LabelList from '../ui/LabelList'
import Badge from '../ui/Badge'
import Alert from '../ui/Alert'
import FormField from '../ui/FormField'
import Input from '../ui/Input'
import IconButton from '../ui/IconButton'
import ProviderIcon from '../ui/ProviderIcon'
import { useToast } from '../ui/feedbackContext'
import { ErrorAlert } from '../forms/QueryState'
import ServicePicker from './ServicePicker'

type Step = 'pick' | 'destination' | 'review'
type Destination = 'per-item' | 'existing' | 'new'

const STEPS: { id: Step; label: string }[] = [
  { id: 'pick', label: 'Choose logs' },
  { id: 'destination', label: 'Group into services' },
  { id: 'review', label: 'Review' },
]

/** Where the sources are read from: a connection, or an agent on a server or in a cluster. */
export type SourceOrigin = { type: 'connection'; connection: Connection } | { type: 'agent'; agent: Agent }

function originOf(o: SourceOrigin) {
  if (o.type === 'agent') {
    const a = o.agent
    return {
      id: a.id, name: a.name, icon: a.mode === 'cluster' ? 'kubernetes' : 'agent', key: 'agents',
      explore: (path: string) => api.exploreAgent(a.id, path),
      import: (body: ImportBody) => api.importFromAgent(a.id, body),
      emptyHint: "This location has nothing the agent's allow-list lets it read. Go back up a level, or widen allow in the agent's config file.",
    }
  }
  const c = o.connection
  return {
    id: c.id, name: c.name, icon: c.kind, key: 'connections',
    explore: (path: string) => api.exploreConnection(c.id, path),
    import: (body: ImportBody) => api.importFromConnection(c.id, body),
    emptyHint: "This location has no logs Avalok can read. Go back up a level or check the connection's permissions.",
  }
}

type ImportBody = Parameters<typeof api.importFromConnection>[1]

/**
 * "Add sources" from a connection or agent: browse what it can see (GET /explore), tick the logs
 * you want, choose how to group them into services, then import them in one call.
 */
export default function AddSourcesWizard({ origin: from, onClose }: { origin: SourceOrigin; onClose: () => void }) {
  const origin = originOf(from)
  const toast = useToast()
  const newNameId = useId()
  const [step, setStep] = useState<Step>('pick')
  const [crumbs, setCrumbs] = useState<{ name: string; path: string }[]>([])
  const [selected, setSelected] = useState<Record<string, ExploreItem>>({})
  const [dest, setDest] = useState<Destination>('per-item')
  const [service, setService] = useState<Service | null>(null)
  const [newName, setNewName] = useState('')
  const [importing, setImporting] = useState(false)
  const [importError, setImportError] = useState<unknown>(null)

  const path = crumbs.length ? crumbs[crumbs.length - 1].path : ''
  const level = useQuery([origin.key, origin.id, 'explore', path], () => origin.explore(path), { staleMs: 60_000 })
  const items = level.data ?? []
  const leaves = items.filter(i => i.leaf)
  const selectedList = Object.values(selected)
  const count = selectedList.length
  const levelSelected = leaves.filter(i => selected[i.path]).length

  function toggle(item: ExploreItem, on: boolean) {
    setSelected(s => {
      const next = { ...s }
      if (on) next[item.path] = item
      else delete next[item.path]
      return next
    })
  }

  function toggleLevel(on: boolean) {
    setSelected(s => {
      const next = { ...s }
      for (const i of leaves) {
        if (on) next[i.path] = i
        else delete next[i.path]
      }
      return next
    })
  }

  const destValid = dest === 'per-item' || (dest === 'existing' && !!service) || (dest === 'new' && !!newName.trim())

  async function runImport() {
    setImporting(true)
    setImportError(null)
    try {
      let serviceId: string | undefined
      if (dest === 'existing') serviceId = service?.id
      if (dest === 'new') serviceId = (await api.createService({ name: newName.trim() })).id
      const res = await origin.import({
        items: selectedList.map(i => i.suggested ?? { name: i.name }),
        service_id: serviceId,
        create_services: dest === 'per-item' || undefined,
      })
      invalidate('sources', 'services')
      toast.success(
        `Added ${plural(res.created, 'source')}${res.skipped ? ` (${res.skipped} skipped)` : ''}`,
        res.skipped ? 'Skipped items already exist as sources.' : undefined,
      )
      onClose()
    } catch (err) {
      setImportError(err)
    } finally {
      setImporting(false)
    }
  }

  const stepIndex = STEPS.findIndex(s => s.id === step)

  const footer = (
    <>
      <span className="mr-auto text-sm text-fg-muted tabular-nums" aria-live="polite">{count ? `${plural(count, 'item')} selected` : 'Nothing selected yet'}</span>
      {step !== 'pick' && (
        <Button variant="ghost" disabled={importing} onClick={() => setStep(step === 'review' ? 'destination' : 'pick')}>Back</Button>
      )}
      <Button variant="secondary" disabled={importing} onClick={onClose}>Cancel</Button>
      {step === 'pick' && <Button disabled={count === 0} onClick={() => setStep('destination')}>Next</Button>}
      {step === 'destination' && <Button disabled={!destValid} onClick={() => setStep('review')}>Next</Button>}
      {step === 'review' && (
        <Button loading={importing} onClick={() => void runImport()}>Add {plural(count, 'source')}</Button>
      )}
    </>
  )

  return (
    <Modal
      title={`Add sources from ${origin.name}`}
      description={`Pick the logs Avalok should read from this ${from.type}. Each one becomes a source you can tail, search and share.`}
      size="xl"
      dismissible={false}
      onClose={onClose}
      footer={footer}
    >
      <ol className="mb-5 flex items-center gap-2 text-xs" aria-label="Steps">
        {STEPS.map((s, i) => (
          <li key={s.id} className="flex items-center gap-2" aria-current={s.id === step ? 'step' : undefined}>
            {i > 0 && <ChevronRight aria-hidden className="size-3.5 text-fg-faint" />}
            <span className={cn(
              'flex size-5 items-center justify-center rounded-full border text-2xs font-semibold tabular-nums',
              i < stepIndex ? 'border-accent-line bg-accent-soft text-accent' : i === stepIndex ? 'border-accent-solid bg-accent-solid text-accent-solid-fg' : 'border-line text-fg-muted',
            )}>{i + 1}</span>
            <span className={cn('font-medium', i === stepIndex ? 'text-fg' : 'text-fg-muted')}>{s.label}</span>
          </li>
        ))}
      </ol>

      {step === 'pick' && (
        <div className="flex flex-col gap-3">
          <nav aria-label="Location" className="flex min-h-8 flex-wrap items-center gap-1 text-sm">
            <button
              type="button"
              onClick={() => setCrumbs([])}
              className={cn('inline-flex cursor-pointer items-center gap-1.5 rounded-control px-1.5 py-0.5 transition-colors hover:bg-hover', crumbs.length === 0 ? 'font-medium text-fg' : 'text-fg-muted')}
              aria-current={crumbs.length === 0 ? 'location' : undefined}
            >
              <ProviderIcon provider={origin.icon} className="size-3.5" />
              {origin.name}
            </button>
            {crumbs.map((c, i) => (
              <span key={c.path} className="inline-flex items-center gap-1">
                <ChevronRight aria-hidden className="size-3.5 text-fg-faint" />
                <button
                  type="button"
                  onClick={() => setCrumbs(crumbs.slice(0, i + 1))}
                  aria-current={i === crumbs.length - 1 ? 'location' : undefined}
                  className={cn('cursor-pointer rounded-control px-1.5 py-0.5 transition-colors hover:bg-hover', i === crumbs.length - 1 ? 'font-medium text-fg' : 'text-fg-muted')}
                >
                  {c.name}
                </button>
              </span>
            ))}
          </nav>

          <div className="overflow-hidden rounded-card border border-line bg-surface shadow-sm">
            {level.error ? (
              <div className="p-3"><ErrorAlert error={level.error} onRetry={level.refetch} title="Couldn't browse this location" /></div>
            ) : level.loading ? (
              <div aria-hidden className="divide-y divide-line">
                {Array.from({ length: 6 }, (_, i) => (
                  <div key={i} className="flex items-center gap-3 px-3 py-2.5">
                    <Skeleton className="size-4 rounded-control" />
                    <Skeleton.Line width={i % 2 ? 'w-1/3' : 'w-1/2'} />
                  </div>
                ))}
              </div>
            ) : items.length === 0 ? (
              <EmptyState compact tone="neutral" icon={<SearchX />} title="Nothing found here" description={origin.emptyHint} />
            ) : (
              <>
                {leaves.length > 1 && (
                  <div className="border-b border-line bg-surface-sunken px-3 py-2">
                    <Checkbox
                      checked={levelSelected === leaves.length}
                      indeterminate={levelSelected > 0 && levelSelected < leaves.length}
                      onChange={toggleLevel}
                      label={<span className="text-xs font-medium text-fg-secondary">Select all on this level ({leaves.length})</span>}
                    />
                  </div>
                )}
                <ul className="max-h-[45vh] divide-y divide-line overflow-auto">
                  {items.map(item => (
                    <li key={item.path}>
                      {item.leaf ? (
                        <div className={cn('flex items-center gap-3 px-3 py-2', selected[item.path] && 'bg-selected')}>
                          <Checkbox
                            className="min-w-0 flex-1"
                            checked={!!selected[item.path]}
                            onChange={on => toggle(item, on)}
                            label={<ItemText item={item} />}
                          />
                          <ItemMeta item={item} />
                        </div>
                      ) : (
                        <button
                          type="button"
                          onClick={() => setCrumbs([...crumbs, { name: item.name, path: item.path }])}
                          className="flex w-full cursor-pointer items-center gap-3 px-3 py-2 text-left transition-colors hover:bg-hover"
                        >
                          <Folder aria-hidden className="size-4 shrink-0 text-fg-muted" />
                          <span className="min-w-0 flex-1"><ItemText item={item} /></span>
                          <ItemMeta item={item} />
                          <ChevronRight aria-hidden className="size-4 shrink-0 text-fg-faint" />
                        </button>
                      )}
                    </li>
                  ))}
                </ul>
              </>
            )}
          </div>
          {count > 0 && <SelectedChips items={selectedList} onRemove={i => toggle(i, false)} />}
        </div>
      )}

      {step === 'destination' && (
        <div className="flex flex-col gap-4">
          <p className="text-sm text-fg-secondary">A service groups related sources, like every log of one application. People search, tail and get access by service.</p>
          <div role="radiogroup" aria-label="Where to add the sources" className="flex flex-col gap-3">
            <Radio name="dest" value="per-item" checked={dest === 'per-item'} onChange={() => setDest('per-item')}
              label="Create a service per item"
              description="Best when each item is its own app, e.g. one Kubernetes deployment each. Services are named after the items." />
            <Radio name="dest" value="existing" checked={dest === 'existing'} onChange={() => setDest('existing')}
              label="Add all to an existing service"
              description="All selected logs belong to one app that's already in Avalok." />
            {dest === 'existing' && (
              <div className="ml-6.5"><ServicePicker value={service} onChange={setService} /></div>
            )}
            <Radio name="dest" value="new" checked={dest === 'new'} onChange={() => setDest('new')}
              label="Create a new service"
              description="All selected logs belong to one app that isn't in Avalok yet." />
            {dest === 'new' && (
              <FormField className="ml-6.5 max-w-sm" label="Service name" required htmlFor={newNameId}>
                <Input id={newNameId} value={newName} autoFocus onChange={e => setNewName(e.target.value)} placeholder="checkout-api" />
              </FormField>
            )}
          </div>
        </div>
      )}

      {step === 'review' && (
        <div className="flex flex-col gap-4">
          {importError != null && (
            <Alert tone="danger" title="Couldn't add the sources">{errorMessage(importError)}</Alert>
          )}
          <div className="rounded-card border border-line bg-surface-sunken px-4 py-3 text-sm text-fg-secondary">
            Avalok will add <span className="font-semibold text-fg">{plural(count, 'source')}</span> from{' '}
            <span className="font-semibold text-fg">{origin.name}</span>{' '}
            {dest === 'per-item' && 'and create a service for each one (or reuse a service with the same name).'}
            {dest === 'existing' && <>to the service <span className="font-semibold text-fg">{service?.display_name || service?.name}</span>.</>}
            {dest === 'new' && <>to a new service named <span className="font-semibold text-fg">{newName.trim()}</span>.</>}
            {' '}Items that already exist as sources are skipped.
          </div>
          <ul className="max-h-[40vh] divide-y divide-line overflow-auto rounded-card border border-line bg-surface">
            {selectedList.map(i => (
              <li key={i.path} className="flex items-center gap-3 px-3 py-2">
                <ProviderIcon provider={i.suggested?.kind ?? origin.icon} />
                <span className="min-w-0 flex-1">
                  <span className="block truncate text-sm text-fg">{i.suggested?.name ?? i.name}</span>
                  <span className="block truncate font-mono text-2xs text-fg-muted">{i.path}</span>
                </span>
                {i.suggested?.kind && <Badge size="sm">{sourceKindName(i.suggested.kind)}</Badge>}
                <IconButton label={`Remove ${i.name}`} size="xs" variant="danger" disabled={importing || count === 1} onClick={() => toggle(i, false)}>
                  <X className="size-3.5" />
                </IconButton>
              </li>
            ))}
          </ul>
        </div>
      )}
    </Modal>
  )
}

function ItemText({ item }: { item: ExploreItem }) {
  return (
    <span className="block min-w-0">
      <span className="block truncate text-sm text-fg">{item.name}</span>
      <span className="flex items-center gap-2 text-xs text-fg-muted">
        <span>{item.type}</span>
        {item.suggested?.kind && <span>· {sourceKindName(item.suggested.kind)}</span>}
      </span>
    </span>
  )
}

function ItemMeta({ item }: { item: ExploreItem }) {
  return (
    <span className="hidden shrink-0 items-center gap-2 sm:flex">
      <LabelList labels={item.labels} max={2} />
      {item.status && <HealthBadge status={item.status} size="sm" />}
    </span>
  )
}

function SelectedChips({ items, onRemove }: { items: ExploreItem[]; onRemove: (i: ExploreItem) => void }) {
  const shown = items.slice(0, 12)
  return (
    <div className="flex flex-wrap items-center gap-1.5">
      <FolderOpen aria-hidden className="size-3.5 text-fg-muted" />
      <span className="text-xs text-fg-muted">Selected:</span>
      {shown.map(i => (
        <span key={i.path} className="inline-flex h-6 max-w-56 items-center gap-1 rounded-control border border-line bg-surface-sunken pl-2 pr-0.5 text-xs text-fg-secondary">
          <span className="truncate" title={i.path}>{i.name}</span>
          <IconButton label={`Remove ${i.name}`} size="xs" onClick={() => onRemove(i)}><X className="size-3" /></IconButton>
        </span>
      ))}
      {items.length > shown.length && <span className="text-xs text-fg-muted">+{items.length - shown.length} more</span>}
    </div>
  )
}
