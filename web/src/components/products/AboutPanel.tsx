import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { Pencil, Trash2 } from 'lucide-react'
import Button from '../ui/Button'
import Badge from '../ui/Badge'
import Checkbox from '../ui/Checkbox'
import LabelList from '../ui/LabelList'
import LabelEditor from '../ui/LabelEditor'
import FormField from '../ui/FormField'
import Input, { Textarea } from '../ui/Input'
import Skeleton from '../ui/Skeleton'
import { CopyField } from '../ui/CopyButton'
import { useConfirm, useToast } from '../ui/feedbackContext'
import { ErrorAlert } from '../forms/QueryState'
import { api, ApiError, errorMessage, itemsOf } from '../../lib/api'
import { invalidate, useQuery } from '../../lib/query'
import { useCapabilities, useSession } from '../../lib/session'
import { formatDateTime } from '../../lib/format'
import { productTitle } from '../../lib/products'
import type { Product, ProductInput } from '../../lib/types'
import PeoplePanel from './PeoplePanel'

interface Props {
  product: Product
  save: (body: ProductInput) => Promise<void>
}

/** A product's details, owners, people and (for administrators) rename and delete. */
export default function AboutPanel({ product, save }: Props) {
  const caps = useCapabilities()
  const { me } = useSession()
  const toast = useToast()
  const confirm = useConfirm()
  const navigate = useNavigate()
  const [editing, setEditing] = useState(false)
  // Administrators see every team's name; others see their own teams by name.
  const teams = useQuery(caps.admin ? ['teams'] : null, () => api.listTeams())
  const teamName = (id: string) =>
    itemsOf(teams.data).find(t => t.id === id)?.name ?? me.teams.find(t => t.id === id)?.name ?? 'Another team'

  async function remove() {
    const ok = await confirm({
      title: `Delete ${productTitle(product)}?`,
      description: 'Only the product goes: its sources, services and connections stay as they are. Team policies that grant access through this product are removed too.',
      confirmLabel: 'Delete product',
      danger: true,
    })
    if (!ok) return
    try {
      await api.deleteProduct(product.id)
      invalidate('products', 'teams')
      toast.success('Product deleted')
      navigate('/products', { replace: true })
    } catch (err) {
      toast.error("Couldn't delete the product", errorMessage(err))
    }
  }

  return (
    <div className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_320px]">
      <div className="space-y-6">
      <div className="rounded-card border border-line bg-surface p-5 shadow-sm">
        {editing ? (
          <ProductEditor product={product} save={save} onDone={() => setEditing(false)} />
        ) : (
          <>
            <div className="mb-4 flex items-center justify-between gap-2">
              <h2 className="text-base font-semibold text-fg">About</h2>
              {product.can_edit && <Button size="sm" leftIcon={<Pencil />} onClick={() => setEditing(true)}>Edit</Button>}
            </div>
            <dl className="grid grid-cols-[8rem_1fr] gap-x-4 gap-y-3 text-sm">
              <dt className="text-fg-muted">Name</dt>
              <dd className="font-mono text-fg">{product.name}</dd>
              <dt className="text-fg-muted">Display name</dt>
              <dd className="text-fg">{product.display_name || '—'}</dd>
              <dt className="text-fg-muted">Description</dt>
              <dd className="whitespace-pre-line text-fg">{product.description || <span className="text-fg-muted">No description</span>}</dd>
              <dt className="text-fg-muted">Labels</dt>
              <dd>{Object.keys(product.labels).length ? <LabelList labels={product.labels} /> : <span className="text-fg-muted">None</span>}</dd>
              <dt className="text-fg-muted">Owner teams</dt>
              <dd>
                {teams.loading ? <Skeleton.Line width="w-32" /> : product.owner_teams.length
                  ? <span className="flex flex-wrap gap-1.5">{product.owner_teams.map(id => <Badge key={id} size="sm">{teamName(id)}</Badge>)}</span>
                  : <span className="text-fg-muted">Administrators only</span>}
              </dd>
            </dl>
          </>
        )}
      </div>
      <PeoplePanel key={product.updated_at} product={product} save={save} />
      </div>

      <aside className="space-y-4">
        <div className="rounded-card border border-line bg-surface p-5 shadow-sm">
          <dl className="space-y-3 text-sm">
            {product.created_by && (
              <div>
                <dt className="text-xs text-fg-muted">Created by</dt>
                <dd className="text-fg">{product.created_by}</dd>
              </div>
            )}
            <div>
              <dt className="text-xs text-fg-muted">Created</dt>
              <dd className="text-fg">{formatDateTime(product.created_at)}</dd>
            </div>
            <div>
              <dt className="text-xs text-fg-muted">Last updated</dt>
              <dd className="text-fg">{formatDateTime(product.updated_at)}</dd>
            </div>
          </dl>
          <CopyField label="Product ID" value={product.id} className="mt-4" />
        </div>
        {caps.admin && (
          <div className="rounded-card border border-danger-line bg-surface p-5 shadow-sm">
            <h3 className="text-sm font-semibold text-fg">Delete product</h3>
            <p className="mt-1 text-xs text-fg-muted">Removes only the product. Its sources and services stay; policies granting access through it are removed.</p>
            <Button variant="danger" size="sm" className="mt-3" leftIcon={<Trash2 />} onClick={() => void remove()}>Delete…</Button>
          </div>
        )}
      </aside>
    </div>
  )
}

function ProductEditor({ product, save, onDone }: { product: Product; save: (b: ProductInput) => Promise<void>; onDone: () => void }) {
  const caps = useCapabilities()
  const [name, setName] = useState(product.name)
  const [displayName, setDisplayName] = useState(product.display_name ?? '')
  const [description, setDescription] = useState(product.description ?? '')
  const [labels, setLabels] = useState(product.labels)
  const [owners, setOwners] = useState<string[]>(product.owner_teams)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const known = useQuery(['labels'], api.labels, { staleMs: 60_000 })
  const teams = useQuery(caps.admin ? ['teams'] : null, () => api.listTeams())
  const fe = error instanceof ApiError ? error.fieldErrors : {}

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setSaving(true)
    setError(null)
    try {
      const body: ProductInput = { display_name: displayName.trim(), description: description.trim(), labels }
      if (caps.admin) {
        body.name = name.trim()
        body.owner_teams = owners
      }
      await save(body)
      onDone()
    } catch (err) {
      setError(err)
    } finally {
      setSaving(false)
    }
  }

  return (
    <form onSubmit={submit} className="space-y-4">
      <h2 className="text-base font-semibold text-fg">Edit product</h2>
      {caps.admin && (
        <FormField label="Name" required hint="used in links and filters" error={fe.name}>
          <Input value={name} onChange={e => setName(e.target.value.toLowerCase())} className="font-mono" />
        </FormField>
      )}
      <FormField label="Display name" hint="optional" error={fe.display_name}>
        <Input value={displayName} onChange={e => setDisplayName(e.target.value)} />
      </FormField>
      <FormField label="Description" hint="optional" error={fe.description}>
        <Textarea value={description} onChange={e => setDescription(e.target.value)} rows={3} />
      </FormField>
      <FormField label="Labels" hint="optional" help="Labels describe the product itself; they don't change which sources are in it." error={fe.labels}>
        <LabelEditor value={labels} onChange={setLabels} known={known.data?.keys} />
      </FormField>
      {caps.admin && (
        <FormField label="Owner teams" help="Product Owners in these teams can change what's in the product (only sources they're editors of) and choose its viewers. Add individual Product Owners under People." error={fe.owner_teams}>
          {teams.error != null && !teams.data && <ErrorAlert error={teams.error} onRetry={teams.refetch} title="Couldn't load teams" />}
          {teams.loading && <Skeleton.Line width="w-48" />}
          {teams.data && (itemsOf(teams.data).length === 0
            ? <p className="text-xs text-fg-muted">No teams yet. Create teams in Admin › Teams.</p>
            : (
              <div className="flex max-h-48 flex-col gap-2 overflow-y-auto">
                {itemsOf(teams.data).map(t => (
                  <Checkbox
                    key={t.id}
                    label={t.name}
                    checked={owners.includes(t.id)}
                    onChange={on => setOwners(o => (on ? [...o, t.id] : o.filter(x => x !== t.id)))}
                  />
                ))}
              </div>
            ))}
        </FormField>
      )}
      {error != null && !Object.keys(fe).length && <ErrorAlert error={error} title="Couldn't save" />}
      <div className="flex justify-end gap-2">
        <Button variant="secondary" onClick={onDone}>Cancel</Button>
        <Button type="submit" loading={saving} disabled={caps.admin && !name.trim()}>Save</Button>
      </div>
    </form>
  )
}
