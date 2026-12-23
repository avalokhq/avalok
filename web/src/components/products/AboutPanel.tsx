import { useMemo, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { Pencil, Trash2 } from 'lucide-react'
import Button from '../ui/Button'
import LabelList from '../ui/LabelList'
import LabelEditor from '../ui/LabelEditor'
import FormField from '../ui/FormField'
import Input, { Textarea } from '../ui/Input'
import { CopyField } from '../ui/CopyButton'
import { useConfirm, useToast } from '../ui/feedbackContext'
import { ErrorAlert } from '../forms/QueryState'
import { api, ApiError, errorMessage } from '../../lib/api'
import { grantWho, labelChangeEffect, productLabelKeys } from '../../lib/access'
import { invalidate, useQuery } from '../../lib/query'
import { useCapabilities } from '../../lib/session'
import { LEVEL_LABEL } from '../../lib/roles'
import { formatDateTime } from '../../lib/format'
import { productTitle } from '../../lib/products'
import type { AccessGrantView, Product, ProductInput } from '../../lib/types'
import Alert from '../ui/Alert'

interface Props {
  product: Product
  save: (body: ProductInput) => Promise<void>
}

/** A product's details and (for administrators) editing and delete. */
export default function AboutPanel({ product, save }: Props) {
  const caps = useCapabilities()
  const toast = useToast()
  const confirm = useConfirm()
  const navigate = useNavigate()
  const [editing, setEditing] = useState(false)
  async function remove() {
    const ok = await confirm({
      title: `Delete ${productTitle(product)}?`,
      description: 'Only the product goes: its sources, services and connections stay as they are. Access grants that picked only this product are removed too.',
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
              <dt className="text-fg-muted">Your access</dt>
              <dd className="text-fg">{caps.admin ? 'Administrator' : caps.role === 'auditor' ? 'Auditor (read-only)' : product.access ? LEVEL_LABEL[product.access] : '—'}</dd>
            </dl>
          </>
        )}
      </div>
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
            <p className="mt-1 text-xs text-fg-muted">Removes only the product. Its sources and services stay. Grants matched by its labels stay; grants that picked only this product are removed.</p>
            <Button variant="danger" size="sm" className="mt-3" leftIcon={<Trash2 />} onClick={() => void remove()}>Delete…</Button>
          </div>
        )}
      </aside>
    </div>
  )
}

/** Who starts or stops getting access through label-matched grants if the labels change. */
function LabelChangeEffect({ product, labels }: { product: Product; labels: Product['labels'] }) {
  const grants = useQuery(['access-grants'], () => api.listAccessGrants())
  if (!grants.data) return null
  const { gained, lost } = labelChangeEffect(grants.data.items, product, labels)
  if (gained.length === 0 && lost.length === 0) return null
  const line = (g: AccessGrantView) => `${grantWho(g)} (${LEVEL_LABEL[g.level].toLowerCase()})`
  return (
    <Alert tone="warning" title="These labels change who has access">
      <ul className="space-y-0.5">
        {gained.length > 0 && <li><b className="font-medium text-fg">+{gained.length} {gained.length === 1 ? 'grant starts' : 'grants start'}</b> covering it: {gained.map(line).join('; ')}</li>}
        {lost.length > 0 && <li><b className="font-medium text-fg">−{lost.length} {lost.length === 1 ? 'grant stops' : 'grants stop'}</b> covering it: {lost.map(line).join('; ')}</li>}
      </ul>
    </Alert>
  )
}

function ProductEditor({ product, save, onDone }: { product: Product; save: (b: ProductInput) => Promise<void>; onDone: () => void }) {
  const [name, setName] = useState(product.name)
  const [displayName, setDisplayName] = useState(product.display_name ?? '')
  const [description, setDescription] = useState(product.description ?? '')
  const [labels, setLabels] = useState(product.labels)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<unknown>(null)
  // Suggest only labels already used on products; Avalok gives labels no meaning.
  const products = useQuery(['products', 'all'], () => api.listProducts(), { staleMs: 60_000 })
  const known = useMemo(() => productLabelKeys(products.data?.items ?? []), [products.data])
  const fe = error instanceof ApiError ? error.fieldErrors : {}

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setSaving(true)
    setError(null)
    try {
      await save({ name: name.trim(), display_name: displayName.trim(), description: description.trim(), labels })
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
      <FormField label="Name" required hint="used in links and filters" error={fe.name}>
        <Input value={name} onChange={e => setName(e.target.value.toLowerCase())} className="font-mono" />
      </FormField>
      <FormField label="Display name" hint="optional" error={fe.display_name}>
        <Input value={displayName} onChange={e => setDisplayName(e.target.value)} />
      </FormField>
      <FormField label="Description" hint="optional" error={fe.description}>
        <Textarea value={description} onChange={e => setDescription(e.target.value)} rows={3} />
      </FormField>
      <FormField label="Labels" hint="optional" help="Access grants match products by these labels. They don't change which sources are in the product." error={fe.labels}>
        <LabelEditor value={labels} onChange={setLabels} known={known} />
      </FormField>
      <LabelChangeEffect product={product} labels={labels} />
      {error != null && !Object.keys(fe).length && <ErrorAlert error={error} title="Couldn't save" />}
      <div className="flex justify-end gap-2">
        <Button variant="secondary" onClick={onDone}>Cancel</Button>
        <Button type="submit" loading={saving} disabled={!name.trim()}>Save</Button>
      </div>
    </form>
  )
}
