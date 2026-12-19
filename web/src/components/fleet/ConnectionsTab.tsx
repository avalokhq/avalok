import { useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { Cable, FlaskConical, ListPlus, Pencil, Plus, ScrollText, SearchX, Trash2 } from 'lucide-react'
import { api } from '../../lib/api'
import { useQuery } from '../../lib/query'
import { useCapabilities } from '../../lib/session'
import { useDebouncedValue } from '../../lib/useDebouncedValue'
import { connectionKindName } from '../../lib/providers'
import { formatRelative, plural } from '../../lib/format'
import type { Connection, KindSchema } from '../../lib/types'
import Button from '../ui/Button'
import Card from '../ui/Card'
import EmptyState from '../ui/EmptyState'
import HealthBadge from '../ui/HealthBadge'
import LabelList from '../ui/LabelList'
import ProviderIcon from '../ui/ProviderIcon'
import Skeleton from '../ui/Skeleton'
import { SearchInput } from '../ui/Input'
import { ActionMenu, type MenuItem } from '../ui/Dropdown'
import { useConfirm } from '../ui/feedbackContext'
import { ErrorAlert } from '../forms/QueryState'
import KindPicker from './KindPicker'
import ConnectionForm from './ConnectionForm'
import ConnectionTestDialog from './ConnectionTestDialog'
import AddSourcesWizard from './AddSourcesWizard'
import Restricted from './Restricted'
import { useConnectionKinds } from './fleetData'
import { useConnectionDelete } from './useConnectionDelete'

type Dialog =
  | { type: 'pick' }
  | { type: 'form'; kind: KindSchema; connection?: Connection }
  | { type: 'test'; connection: Connection }
  | { type: 'wizard'; connection: Connection }

const ADMIN_ONLY = 'Only Avalok admins can add or change connections.'

/** Cloud and cluster connections: list, add (kind picker → schema form), test, edit, delete, add sources. */
export default function ConnectionsTab() {
  const { admin } = useCapabilities()
  const confirm = useConfirm()
  const [, setParams] = useSearchParams()
  const [q, setQ] = useState('')
  const query = useDebouncedValue(q.trim(), 250)
  const list = useQuery(['connections', 'list', query], () => api.listConnections({ q: query || undefined, limit: 200 }))
  const kinds = useConnectionKinds()
  const [dialog, setDialog] = useState<Dialog | null>(null)
  const { busyId, remove } = useConnectionDelete()

  const items = list.data?.items ?? []
  const total = list.data?.total ?? items.length
  const kindOf = (c: Connection) => kinds.data?.find(k => k.kind === c.kind)

  async function afterSave(c: Connection, created: boolean) {
    setDialog(null)
    const kind = kinds.data?.find(k => k.kind === c.kind)
    if (!created || !kind || kind.sources.length === 0) return
    const go = await confirm({
      title: `Add sources from ${c.name}?`,
      description: 'The connection is ready. Browse what it can see and pick the logs Avalok should read. You can also do this later from the connection menu.',
      confirmLabel: 'Add sources',
      cancelLabel: 'Later',
    })
    if (go) setDialog({ type: 'wizard', connection: c })
  }

  function menu(c: Connection): MenuItem[] {
    const kind = kindOf(c)
    const view: MenuItem = { label: 'View sources', icon: <ScrollText className="size-4" />, onClick: () => setParams({ tab: 'sources', connection_id: c.id }) }
    if (!admin) return [view]
    return [
      { label: 'Add sources', icon: <ListPlus className="size-4" />, onClick: () => setDialog({ type: 'wizard', connection: c }), disabled: !kind || kind.sources.length === 0 },
      view,
      { label: 'Test', icon: <FlaskConical className="size-4" />, onClick: () => setDialog({ type: 'test', connection: c }) },
      { label: 'Edit', icon: <Pencil className="size-4" />, onClick: () => kind && setDialog({ type: 'form', kind, connection: c }), disabled: !kind },
      { separator: true },
      { label: 'Delete', icon: <Trash2 className="size-4" />, danger: true, onClick: () => void remove(c), disabled: busyId === c.id },
    ]
  }

  const addButton = (
    <Restricted allowed={admin} reason={ADMIN_ONLY}>
      {disabled => <Button leftIcon={<Plus />} disabled={disabled} onClick={() => setDialog({ type: 'pick' })}>Add connection</Button>}
    </Restricted>
  )

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-3">
        <SearchInput value={q} onChange={setQ} placeholder="Search connections…" aria-label="Search connections" wrapperClassName="w-full max-w-xs" />
        {list.data && <span className="text-sm text-fg-muted tabular-nums">{plural(total, 'connection')}</span>}
        <div className="ml-auto">{addButton}</div>
      </div>

      {list.error ? (
        <ErrorAlert error={list.error} onRetry={list.refetch} title="Couldn't load connections" />
      ) : list.loading ? (
        <div className="grid gap-4 md:grid-cols-2 2xl:grid-cols-3">
          {Array.from({ length: 6 }, (_, i) => <Skeleton.Card key={i} />)}
        </div>
      ) : items.length === 0 ? (
        query ? (
          <EmptyState compact tone="neutral" icon={<SearchX />} title="No connections match" description={`Nothing matches “${query}”. Try a different name or label.`} action={<Button variant="secondary" onClick={() => setQ('')}>Clear search</Button>} />
        ) : (
          <EmptyState
            icon={<Cable />}
            title="No connections yet"
            description="Connect a Kubernetes cluster, a storage bucket or a server so Avalok can read its logs. For VMs, you can also enroll agents."
            action={admin ? addButton : undefined}
          />
        )
      ) : (
        <div className="grid gap-4 md:grid-cols-2 2xl:grid-cols-3">
          {items.map(c => (
            <Card key={c.id} padding="lg" className="flex flex-col">
              <div className="flex items-start gap-3">
                <span className="flex size-9 shrink-0 items-center justify-center rounded-control border border-line bg-surface-sunken">
                  <ProviderIcon provider={c.kind} className="size-5" />
                </span>
                <div className="min-w-0 flex-1">
                  <div className="truncate text-base font-semibold text-fg" title={c.name}>{c.name}</div>
                  <div className="text-xs text-fg-muted">{kindOf(c)?.display_name ?? connectionKindName(c.kind)}</div>
                </div>
                <ActionMenu items={menu(c)} label={`Actions for ${c.name}`} />
              </div>
              {c.description && <p className="mt-3 line-clamp-2 text-sm text-fg-secondary">{c.description}</p>}
              <LabelList labels={c.labels} max={4} className="mt-3" />
              <div aria-hidden className="flex-1" />
              <div className="mt-4 flex items-center gap-2 border-t border-line pt-3 text-xs text-fg-muted">
                <HealthBadge status={c.status} />
                <span className="min-w-0 flex-1 truncate" title={c.status?.message}>{c.status?.message}</span>
                <span className="shrink-0 tabular-nums" title={c.updated_at}>Updated {formatRelative(c.updated_at)}</span>
              </div>
            </Card>
          ))}
        </div>
      )}

      {dialog?.type === 'pick' && (
        <KindPicker onClose={() => setDialog(null)} onPick={kind => setDialog({ type: 'form', kind })} />
      )}
      {dialog?.type === 'form' && (
        <ConnectionForm
          kind={dialog.kind}
          connection={dialog.connection}
          onClose={() => setDialog(null)}
          onBack={dialog.connection ? undefined : () => setDialog({ type: 'pick' })}
          onSaved={(c, created) => void afterSave(c, created)}
        />
      )}
      {dialog?.type === 'test' && <ConnectionTestDialog connection={dialog.connection} onClose={() => setDialog(null)} />}
      {dialog?.type === 'wizard' && <AddSourcesWizard origin={{ type: 'connection', connection: dialog.connection }} onClose={() => setDialog(null)} />}
    </div>
  )
}
