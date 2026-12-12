import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { Pencil, Trash2 } from 'lucide-react'
import Button from '../ui/Button'
import Badge from '../ui/Badge'
import LabelList from '../ui/LabelList'
import LabelEditor from '../ui/LabelEditor'
import FormField from '../ui/FormField'
import Input, { Textarea } from '../ui/Input'
import Alert from '../ui/Alert'
import { CopyField } from '../ui/CopyButton'
import { useConfirm, useToast } from '../ui/feedbackContext'
import { api, ApiError, errorMessage } from '../../lib/api'
import { invalidate, setQueryData, useQuery } from '../../lib/query'
import { useCapabilities } from '../../lib/session'
import { formatDateTime, plural } from '../../lib/format'
import type { Service } from '../../lib/types'

const ORIGIN_TEXT: Record<string, string> = {
  manual: 'Created by hand in Avalok.',
  discovered: 'Discovered automatically from a connection.',
  crd: 'Declared as an AvalokService resource in Kubernetes. Edit it there; changes here are overwritten.',
  imported: 'Imported from an Avalok v1 configuration.',
}

/** Service details, labels (editable for editors) and deletion (admins). */
export default function AboutTab({ service }: { service: Service }) {
  const caps = useCapabilities()
  const toast = useToast()
  const confirm = useConfirm()
  const navigate = useNavigate()
  const [editing, setEditing] = useState(false)
  const canEdit = caps.canCreateServices && service.origin !== 'crd'

  async function remove() {
    const ok = await confirm({
      title: `Delete ${service.display_name || service.name}?`,
      description: service.source_count > 0
        ? `Its ${plural(service.source_count, 'source')} will be deleted too. Live tails on them stop immediately. This can't be undone.`
        : "This can't be undone.",
      confirmLabel: 'Delete service',
      danger: true,
    })
    if (!ok) return
    try {
      await api.deleteService(service.id, service.source_count > 0)
      invalidate('services', 'sources')
      toast.success('Service deleted')
      navigate('/', { replace: true })
    } catch (err) {
      toast.error("Couldn't delete the service", errorMessage(err))
    }
  }

  return (
    <div className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_320px]">
      <div className="rounded-card border border-line bg-surface p-5 shadow-sm">
        {editing ? (
          <ServiceEditor service={service} onDone={() => setEditing(false)} />
        ) : (
          <>
            <div className="mb-4 flex items-center justify-between gap-2">
              <h2 className="text-base font-semibold text-fg">About</h2>
              {canEdit && <Button size="sm" leftIcon={<Pencil />} onClick={() => setEditing(true)}>Edit</Button>}
            </div>
            <dl className="grid grid-cols-[8rem_1fr] gap-x-4 gap-y-3 text-sm">
              <dt className="text-fg-muted">Name</dt>
              <dd className="font-mono text-fg">{service.name}</dd>
              <dt className="text-fg-muted">Display name</dt>
              <dd className="text-fg">{service.display_name || '—'}</dd>
              <dt className="text-fg-muted">Description</dt>
              <dd className="whitespace-pre-line text-fg">{service.description || <span className="text-fg-muted">No description</span>}</dd>
              <dt className="text-fg-muted">Labels</dt>
              <dd>{Object.keys(service.labels).length ? <LabelList labels={service.labels} /> : <span className="text-fg-muted">None</span>}</dd>
            </dl>
          </>
        )}
      </div>

      <aside className="space-y-4">
        <div className="rounded-card border border-line bg-surface p-5 shadow-sm">
          <dl className="space-y-3 text-sm">
            <div>
              <dt className="text-xs text-fg-muted">Origin</dt>
              <dd className="mt-1"><Badge size="sm">{service.origin}</Badge></dd>
              <dd className="mt-1 text-xs text-fg-muted">{ORIGIN_TEXT[service.origin]}</dd>
            </div>
            <div>
              <dt className="text-xs text-fg-muted">Created</dt>
              <dd className="text-fg">{formatDateTime(service.created_at)}</dd>
            </div>
            <div>
              <dt className="text-xs text-fg-muted">Last updated</dt>
              <dd className="text-fg">{formatDateTime(service.updated_at)}</dd>
            </div>
          </dl>
          <CopyField label="Service ID" value={service.id} className="mt-4" />
        </div>
        {caps.admin && (
          <div className="rounded-card border border-danger-line bg-surface p-5 shadow-sm">
            <h3 className="text-sm font-semibold text-fg">Delete service</h3>
            <p className="mt-1 text-xs text-fg-muted">Removes the service and its sources from Avalok. Nothing is deleted in your cluster or storage.</p>
            <Button variant="danger" size="sm" className="mt-3" leftIcon={<Trash2 />} onClick={() => void remove()}>Delete…</Button>
          </div>
        )}
      </aside>
    </div>
  )
}

function ServiceEditor({ service, onDone }: { service: Service; onDone: () => void }) {
  const toast = useToast()
  const known = useQuery(['labels'], api.labels, { staleMs: 60_000 })
  const [displayName, setDisplayName] = useState(service.display_name ?? '')
  const [description, setDescription] = useState(service.description ?? '')
  const [labels, setLabels] = useState(service.labels)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const fieldErrors = error instanceof ApiError ? error.fieldErrors : {}

  async function save(e: React.FormEvent) {
    e.preventDefault()
    setPending(true)
    setError(null)
    try {
      const updated = await api.updateService(service.id, { display_name: displayName.trim(), description: description.trim(), labels })
      setQueryData(['service', service.id], () => updated)
      invalidate('services', 'labels')
      toast.success('Service updated')
      onDone()
    } catch (err) {
      setError(err)
    } finally {
      setPending(false)
    }
  }

  return (
    <form onSubmit={save} className="space-y-4">
      <h2 className="text-base font-semibold text-fg">Edit service</h2>
      {error != null && <Alert title="Couldn't save">{errorMessage(error)}</Alert>}
      <FormField label="Display name" htmlFor="svc-display" error={fieldErrors.display_name} help="Shown in the catalog instead of the technical name.">
        <Input id="svc-display" value={displayName} onChange={e => setDisplayName(e.target.value)} placeholder={service.name} />
      </FormField>
      <FormField label="Description" htmlFor="svc-desc" error={fieldErrors.description}>
        <Textarea id="svc-desc" rows={3} value={description} onChange={e => setDescription(e.target.value)} />
      </FormField>
      <FormField label="Labels" error={fieldErrors.labels} help="Labels decide which teams can see this service. Its sources inherit them.">
        <LabelEditor value={labels} onChange={setLabels} known={known.data?.keys} />
      </FormField>
      <div className="flex justify-end gap-2">
        <Button variant="ghost" onClick={onDone} disabled={pending}>Cancel</Button>
        <Button type="submit" loading={pending}>Save changes</Button>
      </div>
    </form>
  )
}
