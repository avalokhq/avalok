import { useState } from 'react'
import { useToast } from '../ui/feedbackContext'
import Button from '../ui/Button'
import UserPicker from '../ui/UserPicker'
import { ErrorAlert } from '../forms/QueryState'
import { errorMessage } from '../../lib/api'
import { useCapabilities } from '../../lib/session'
import type { Product, ProductInput, UserRef } from '../../lib/types'

interface Props {
  product: Product
  save: (body: ProductInput) => Promise<void>
}

const same = (a: UserRef[], b: string[]) => a.length === b.length && a.every(u => b.includes(u.id))

/**
 * People assigned to a product: Product Owners (chosen by admins) work with its logs and edit
 * it; viewers (chosen by admins and owners) see its logs.
 */
export default function PeoplePanel({ product, save }: Props) {
  const caps = useCapabilities()
  const toast = useToast()
  const people = product.people ?? []
  const pick = (ids: string[] | undefined) => (ids ?? []).map(id => people.find(p => p.id === id)).filter((x): x is UserRef => !!x)
  const [owners, setOwners] = useState(() => pick(product.owner_users))
  const [viewers, setViewers] = useState(() => pick(product.viewer_users))
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const dirty = !same(owners, product.owner_users ?? []) || !same(viewers, product.viewer_users ?? [])

  async function submit() {
    setSaving(true)
    setError(null)
    try {
      const body: ProductInput = { viewer_users: viewers.map(u => u.id) }
      if (caps.admin) body.owner_users = owners.map(u => u.id)
      await save(body)
      toast.success('People saved')
    } catch (err) {
      setError(err)
      toast.error("Couldn't save people", errorMessage(err))
    } finally {
      setSaving(false)
    }
  }

  function reset() {
    setOwners(pick(product.owner_users))
    setViewers(pick(product.viewer_users))
    setError(null)
  }

  return (
    <div className="rounded-card border border-line bg-surface p-5 shadow-sm">
      <h2 className="text-base font-semibold text-fg">People</h2>
      <p className="mt-0.5 text-xs text-fg-muted">Who works with this product's logs, besides the teams whose policies grant it.</p>

      <div className="mt-5 grid gap-6 md:grid-cols-2">
        <section>
          <h3 className="text-sm font-medium text-fg">Product Owners</h3>
          <p className="mb-3 mt-0.5 text-xs text-fg-muted">Tail, search and download its logs, edit the product and choose its viewers.</p>
          <UserPicker
            value={owners}
            onChange={setOwners}
            roles={['product_owner']}
            addLabel="Add owner"
            empty={caps.admin ? 'No owners yet.' : 'Only administrators choose owners.'}
            disabled={!caps.admin}
          />
        </section>
        <section>
          <h3 className="text-sm font-medium text-fg">Viewers</h3>
          <p className="mb-3 mt-0.5 text-xs text-fg-muted">Can tail and read this product's logs. Observers stay view-only.</p>
          <UserPicker value={viewers} onChange={setViewers} addLabel="Add viewer" empty="No viewers yet." disabled={!product.can_edit} />
        </section>
      </div>

      {error != null && <ErrorAlert error={error} title="Couldn't save" className="mt-4" />}
      {product.can_edit && dirty && (
        <div className="mt-5 flex justify-end gap-2 border-t border-line pt-4">
          <Button variant="secondary" onClick={reset} disabled={saving}>Discard</Button>
          <Button onClick={() => void submit()} loading={saving}>Save people</Button>
        </div>
      )}
    </div>
  )
}
