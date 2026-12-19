import { useState } from 'react'
import Modal from '../ui/Modal'
import Button from '../ui/Button'
import FormField from '../ui/FormField'
import Input, { Textarea } from '../ui/Input'
import { api, ApiError, errorMessage } from '../../lib/api'
import { invalidate } from '../../lib/query'
import type { Product } from '../../lib/types'

/** Name a product to create it empty; it's filled in on its page. */
export default function NewProductDialog({ onClose, onCreated }: { onClose: () => void; onCreated: (p: Product) => void }) {
  const [name, setName] = useState('')
  const [displayName, setDisplayName] = useState('')
  const [description, setDescription] = useState('')
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const fe = error instanceof ApiError ? error.fieldErrors : {}

  async function save(e: React.FormEvent) {
    e.preventDefault()
    setSaving(true)
    setError(null)
    try {
      const p = await api.createProduct({ name: name.trim(), display_name: displayName.trim() || undefined, description: description.trim() || undefined })
      invalidate('products')
      onCreated(p)
    } catch (err) {
      setError(err)
    } finally {
      setSaving(false)
    }
  }

  return (
    <Modal
      title="New product"
      description="A product is a named container: after creating it, add namespaces, clusters, servers, storage or single sources from anywhere."
      onClose={onClose}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>Cancel</Button>
          <Button type="submit" form="new-product" loading={saving} disabled={!name.trim()}>Create product</Button>
        </>
      }
    >
      <form id="new-product" onSubmit={save} className="space-y-4">
        <FormField label="Name" required hint="lowercase, e.g. abc-dev" error={fe.name}>
          <Input value={name} onChange={e => setName(e.target.value.toLowerCase())} placeholder="abc-dev" autoFocus className="font-mono" />
        </FormField>
        <FormField label="Display name" hint="optional">
          <Input value={displayName} onChange={e => setDisplayName(e.target.value)} placeholder="ABC (development)" />
        </FormField>
        <FormField label="Description" hint="optional" error={fe.description}>
          <Textarea value={description} onChange={e => setDescription(e.target.value)} rows={2} placeholder="What this product is and who runs it" />
        </FormField>
        {error != null && !Object.keys(fe).length && <p className="text-xs text-danger">{errorMessage(error)}</p>}
      </form>
    </Modal>
  )
}
