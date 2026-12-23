// Create or edit an access grant: who (teams, people), which products (labels, picked, all),
// the level (owner or viewer) and an optional expiry. Administrators can grant anything;
// product owners only viewer access to products they own.
import { useMemo, useState } from 'react'
import { Package, Tags } from 'lucide-react'
import { ApiError, api, errorMessage } from '../../lib/api'
import { productLabelKeys } from '../../lib/access'
import { invalidate, useQuery } from '../../lib/query'
import { LEVEL_HELP, LEVEL_LABEL } from '../../lib/roles'
import { useCapabilities } from '../../lib/session'
import { useDebouncedValue } from '../../lib/useDebouncedValue'
import type { AccessGrantInput, AccessGrantView, AccessLevel, GrantScope, Product, UserRef } from '../../lib/types'
import { ErrorAlert } from '../forms/QueryState'
import Alert from '../ui/Alert'
import Button from '../ui/Button'
import { useToast } from '../ui/feedbackContext'
import FormField from '../ui/FormField'
import Input from '../ui/Input'
import Modal from '../ui/Modal'
import SegmentedControl from '../ui/SegmentedControl'
import { SpinnerIcon } from '../ui/Spinner'
import UserPicker from '../ui/UserPicker'
import { fieldError } from './adminHelpers'
import { ProductChecklist, TeamChecklist } from './AssignmentPicker'
import ExpiryField from './ExpiryField'
import SelectorBuilder from './SelectorBuilder'
import { draftProblems, fromDraft, isSelectorEmpty, toDraft, type SelectorDraft } from './selector'

interface Props {
  grant?: AccessGrantView
  /** Start a new grant on this product (from the product's Access tab). */
  product?: Product
  onClose: () => void
  onSaved?: (g: AccessGrantView) => void
}

/** Live list of the products a draft grant covers. */
function GrantPreview({ scope, selector, productIds }: { scope: GrantScope; selector: SelectorDraft; productIds: string[] }) {
  const body = scope === 'selector' ? { scope, selector: fromDraft(selector) } : scope === 'products' ? { scope, product_ids: productIds } : { scope }
  const key = useDebouncedValue(JSON.stringify(body), 300)
  const empty = scope === 'selector' && isSelectorEmpty(body.selector)
  const preview = useQuery(empty ? null : ['access-grants', 'preview', key], () => api.previewAccessGrant(JSON.parse(key)), { staleMs: 5_000 })

  if (empty) return <p className="text-xs text-fg-muted">Add a condition to see which products match.</p>
  if (preview.error != null && !preview.data) return <ErrorAlert error={preview.error} onRetry={preview.refetch} title="Couldn't preview this grant" />
  const data = preview.data
  return (
    <div className="rounded-control border border-line bg-surface-sunken px-3 py-2" aria-live="polite">
      <div className="flex items-center gap-2 text-sm">
        {preview.loading ? <SpinnerIcon /> : <Package aria-hidden className="size-4 text-accent" />}
        {data
          ? <span className="text-fg">Covers <b className="font-semibold tabular-nums">{data.count}</b> {data.count === 1 ? 'product' : 'products'} today</span>
          : <span className="text-fg-muted">Checking which products match…</span>}
      </div>
      {data && data.products.length > 0 && (
        <ul className="mt-2 flex flex-wrap gap-1">
          {data.products.slice(0, 12).map(p => (
            <li key={p.id} className="inline-flex h-5 max-w-56 items-center truncate rounded-control border border-line bg-surface px-1.5 text-2xs text-fg-secondary">{p.name}</li>
          ))}
          {data.count > 12 && <li className="self-center text-2xs text-fg-muted">+{data.count - 12} more</li>}
        </ul>
      )}
      {data && data.count === 0 && scope === 'selector' && (
        <p className="mt-1 text-xs text-fg-muted">No product has these labels yet. The grant applies as soon as one does.</p>
      )}
    </div>
  )
}

export default function GrantEditor({ grant, product, onClose, onSaved }: Props) {
  const toast = useToast()
  const caps = useCapabilities()
  const admin = caps.admin
  const products = useQuery(['products', 'all'], () => api.listProducts())
  // Autocomplete only from labels already on products the caller can see; nothing is preset.
  const labelKeys = useMemo(() => {
    const list = (products.data?.items ?? []).filter(p => admin || p.access === 'owner')
    return productLabelKeys(list)
  }, [products.data, admin])

  const [level, setLevel] = useState<AccessLevel>(grant?.level ?? 'viewer')
  const [scope, setScope] = useState<GrantScope>(grant?.scope ?? (product ? 'products' : 'selector'))
  const [selector, setSelector] = useState<SelectorDraft>(() => toDraft(grant?.selector))
  const [productIds, setProductIds] = useState<string[]>(grant?.product_ids ?? (product ? [product.id] : []))
  const [teamIds, setTeamIds] = useState<string[]>(grant?.team_ids ?? [])
  const [users, setUsers] = useState<UserRef[]>(grant?.users ?? [])
  const [expires, setExpires] = useState(grant?.expires_at ?? '')
  const [note, setNote] = useState(grant?.note ?? '')
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const fe = error instanceof ApiError ? error.fieldErrors : {}

  const noOne = teamIds.length === 0 && users.length === 0
  const noProducts = scope === 'products' ? productIds.length === 0 : scope === 'selector' ? isSelectorEmpty(fromDraft(selector)) : false
  const incomplete = draftProblems(selector).length > 0 && scope === 'selector'

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setSaving(true)
    setError(null)
    const body: AccessGrantInput = {
      level: admin ? level : 'viewer',
      scope,
      selector: scope === 'selector' ? fromDraft(selector) : undefined,
      product_ids: scope === 'products' ? productIds : [],
      team_ids: teamIds,
      user_ids: users.map(u => u.id),
      expires_at: expires || null,
      note: note.trim(),
    }
    try {
      const saved = grant ? await api.updateAccessGrant(grant.id, body) : await api.createAccessGrant(body)
      invalidate('access-grants', 'product-access', 'products', 'product', 'users', 'me')
      toast.success(grant ? 'Access grant saved' : 'Access granted')
      onSaved?.(saved)
      onClose()
    } catch (err) {
      setError(err)
    } finally {
      setSaving(false)
    }
  }

  const scopeOptions = [
    { value: 'selector' as const, label: <span className="flex items-center gap-1.5"><Tags className="size-3.5" />Products with labels</span> },
    { value: 'products' as const, label: <span className="flex items-center gap-1.5"><Package className="size-3.5" />Pick products</span> },
    ...(admin ? [{ value: 'all' as const, label: 'All products' }] : []),
  ]

  return (
    <Modal
      size="xl"
      title={grant ? 'Edit access grant' : 'Give access'}
      description={admin
        ? 'Give teams and people owner or viewer access to products. Products are matched by their labels, picked by hand, or all of them.'
        : 'Give teams and people viewer access to products you own. If you stop owning a product, this access to it ends too.'}
      onClose={onClose}
      dismissible={false}
      footer={<>
        <Button variant="secondary" onClick={onClose}>Cancel</Button>
        <Button type="submit" form="grant-editor" loading={saving} disabled={noOne || noProducts}>{grant ? 'Save grant' : 'Give access'}</Button>
      </>}
    >
      <form id="grant-editor" onSubmit={submit} className="flex flex-col gap-6" noValidate>
        {error != null && (
          <Alert tone="danger" title={grant ? "Couldn't save the grant" : "Couldn't give access"}>
            {errorMessage(error)}
            {error instanceof ApiError && error.hint && <div className="mt-1 text-fg-muted">{error.hint}</div>}
          </Alert>
        )}

        <section className="flex flex-col gap-3">
          <h3 className="text-sm font-semibold text-fg">Who</h3>
          <div className="grid gap-4 sm:grid-cols-2">
            <FormField label="Teams" error={fieldError(fe, 'team_ids')}>
              <TeamChecklist value={teamIds} onChange={setTeamIds} lookup={!caps.can('teams.read')} />
            </FormField>
            <FormField label="People" error={fieldError(fe, 'user_ids')} help="Existing accounts only. Guests and members alike.">
              <UserPicker value={users} onChange={setUsers} addLabel="Add person" empty="Nobody picked." />
            </FormField>
          </div>
          {noOne && <p className="text-xs text-fg-muted">Pick at least one team or person.</p>}
        </section>

        <section className="flex flex-col gap-3">
          <h3 className="text-sm font-semibold text-fg">Which products</h3>
          <SegmentedControl<GrantScope> size="sm" label="Which products" value={scope} onChange={setScope} options={scopeOptions} />
          {scope === 'selector' && (
            <SelectorBuilder
              value={selector}
              onChange={setSelector}
              labelKeys={labelKeys}
              name="Grant"
              subject="Products"
              preview={<GrantPreview scope={scope} selector={selector} productIds={productIds} />}
            />
          )}
          {scope === 'products' && (
            <>
              <ProductChecklist value={productIds} onChange={setProductIds} owned={!admin} />
              {productIds.length > 0 && <GrantPreview scope={scope} selector={selector} productIds={productIds} />}
            </>
          )}
          {scope === 'all' && (
            <Alert tone="warning">Covers every product, including ones created later.</Alert>
          )}
          {incomplete && <p className="text-xs text-warning">Some conditions are incomplete. Rows without a key are ignored.</p>}
          {(fieldError(fe, 'selector') || fieldError(fe, 'product_ids') || fieldError(fe, 'scope')) && (
            <p className="text-xs text-danger">{fieldError(fe, 'selector') ?? fieldError(fe, 'product_ids') ?? fieldError(fe, 'scope')}</p>
          )}
        </section>

        <section className="grid gap-4 sm:grid-cols-2">
          <FormField label="Level" error={fieldError(fe, 'level')} help={LEVEL_HELP[admin ? level : 'viewer']}>
            {admin ? (
              <SegmentedControl<AccessLevel>
                label="Level"
                value={level}
                onChange={setLevel}
                options={[{ value: 'viewer', label: LEVEL_LABEL.viewer }, { value: 'owner', label: LEVEL_LABEL.owner }]}
              />
            ) : (
              <p className="text-sm text-fg">{LEVEL_LABEL.viewer}</p>
            )}
          </FormField>
          <ExpiryField id="grant-expires" label="Access ends" value={expires} onChange={setExpires} error={fieldError(fe, 'expires_at')} help="The grant is removed at the end of that day." />
        </section>

        <FormField label="Note" hint="optional" htmlFor="grant-note" error={fieldError(fe, 'note')}>
          <Input id="grant-note" value={note} onChange={e => setNote(e.target.value)} maxLength={500} placeholder="Why this access exists" />
        </FormField>
      </form>
    </Modal>
  )
}
