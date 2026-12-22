import { useMemo, useState } from 'react'
import { Plus, ShieldCheck, Trash2, UserPlus } from 'lucide-react'
import { ApiError, api, errorMessage } from '../../lib/api'
import { invalidate, useQuery } from '../../lib/query'
import type { Team, User } from '../../lib/types'
import Alert from '../ui/Alert'
import Button from '../ui/Button'
import ChipInput from '../ui/ChipInput'
import { useConfirm, useToast } from '../ui/feedbackContext'
import FormField from '../ui/FormField'
import IconButton from '../ui/IconButton'
import Input, { Select } from '../ui/Input'
import Modal from '../ui/Modal'
import { fieldError } from './adminHelpers'
import Disclosure from './Disclosure'
import RoleTable from './RoleTable'
import SelectorBuilder from './SelectorBuilder'
import { draftProblems } from './selector'
import SegmentedControl from '../ui/SegmentedControl'
import { SpinnerIcon } from '../ui/Spinner'
import { useAccessPreview } from './useAccessPreview'
import { productTitle } from '../../lib/products'
import { formatCount } from '../../lib/format'
import type { Product } from '../../lib/types'
import { draftToBody, newPolicy, teamToDraft, type PolicyDraft, type PolicyRole, type TeamDraft } from './teamDraft'

const ROLE_OPTIONS: { value: PolicyRole; label: string; help: string }[] = [
  { value: 'viewer', label: 'Viewer', help: 'Live tail and read files.' },
  { value: 'operator', label: 'Operator', help: 'Viewer, plus download and search files.' },
  { value: 'editor', label: 'Editor', help: 'Operator, plus create and edit matching sources and services.' },
]

interface Props {
  team?: Team
  onClose: () => void
  onSaved: (t: Team) => void
  /** Show the team without letting anyone change it (auditors). */
  readOnly?: boolean
}

function PolicyCard({ policy, index, labelKeys, products, onChange, onRemove, error }: {
  policy: PolicyDraft
  index: number
  labelKeys: Record<string, string[]>
  products: Product[]
  onChange: (p: PolicyDraft) => void
  onRemove: () => void
  error?: string
}) {
  const role = ROLE_OPTIONS.find(r => r.value === policy.role)
  const name = `Policy ${index + 1}`
  return (
    <div className="rounded-card border border-line bg-surface p-4 shadow-xs">
      <div className="mb-3 flex items-center justify-between gap-3">
        <div className="text-sm font-semibold text-fg">{name}</div>
        <IconButton label={`Remove ${name.toLowerCase()}`} variant="danger" onClick={onRemove}><Trash2 className="size-4" /></IconButton>
      </div>
      <div className="mb-4 grid gap-4 sm:grid-cols-[12rem_minmax(0,1fr)]">
        <FormField label="Role" help={role?.help}>
          <Select value={policy.role} onChange={e => onChange({ ...policy, role: e.target.value as PolicyRole })} aria-label={`${name} role`}>
            {ROLE_OPTIONS.map(r => <option key={r.value} value={r.value}>{r.label}</option>)}
          </Select>
        </FormField>
        <FormField label="Description" hint="optional">
          <Input value={policy.description} onChange={e => onChange({ ...policy, description: e.target.value })} placeholder="e.g. Production payments services" aria-label={`${name} description`} />
        </FormField>
      </div>
      <SegmentedControl
        size="sm"
        label={`${name} grants on`}
        className="mb-3"
        value={policy.target}
        onChange={target => onChange({ ...policy, target })}
        options={[
          { value: 'labels', label: 'Sources matching labels' },
          { value: 'product', label: 'A product', disabled: products.length === 0 && policy.target !== 'product' },
        ]}
      />
      {policy.target === 'labels' ? (
        <SelectorBuilder value={policy.selector} onChange={selector => onChange({ ...policy, selector })} labelKeys={labelKeys} name={name} />
      ) : (
        <ProductPolicy policy={policy} products={products} name={name} onChange={onChange} />
      )}
      {error && <p className="mt-2 text-xs text-danger">{error}</p>}
    </div>
  )
}

/** A policy on a product: pick it, and see how many sources that grants today. */
function ProductPolicy({ policy, products, name, onChange }: { policy: PolicyDraft; products: Product[]; name: string; onChange: (p: PolicyDraft) => void }) {
  const preview = useAccessPreview({ product_id: policy.product_id })
  return (
    <div className="space-y-2">
      <FormField label="Product" help="Grants the role on every source in the product, including sources added to it later.">
        <Select value={policy.product_id} onChange={e => onChange({ ...policy, product_id: e.target.value })} aria-label={`${name} product`}>
          <option value="">Pick a product</option>
          {products.map(p => <option key={p.id} value={p.id}>{productTitle(p)}</option>)}
        </Select>
      </FormField>
      {policy.product_id && (
        <p className="flex items-center gap-2 text-xs text-fg-muted" aria-live="polite">
          {preview.loading && <SpinnerIcon />}
          {preview.error != null
            ? <span className="text-danger">{errorMessage(preview.error)}</span>
            : preview.data && <>Grants on <b className="font-medium text-fg tabular-nums">{formatCount(preview.data.count)}</b> {preview.data.count === 1 ? 'source' : 'sources'} today.</>}
        </p>
      )}
    </div>
  )
}

/** Create / edit a team: IdP groups, direct members, and label-selector policies. */
export default function TeamEditor({ team, onClose, onSaved, readOnly = false }: Props) {
  const toast = useToast()
  const confirm = useConfirm()
  const labels = useQuery(['labels'], api.labels)
  const productList = useQuery(['products'], () => api.listProducts())
  const products = productList.data?.items ?? []
  const users = useQuery(['users', 'suggest'], () => api.listUsers({ limit: 500 }))
  const userList = useMemo<User[]>(() => users.data?.items ?? [], [users.data])

  const byId = useMemo(() => new Map(userList.map(u => [u.id, u])), [userList])
  const byEmail = useMemo(() => new Map(userList.map(u => [u.email.toLowerCase(), u])), [userList])
  const [draft, setDraft] = useState<TeamDraft>(() => teamToDraft(team))
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const [nameTouched, setNameTouched] = useState(false)
  const [pinning, setPinning] = useState(false)

  const groupSuggestions = useMemo(() => [...new Set(userList.flatMap(u => u.groups ?? []))].sort(), [userList])
  const memberSuggestions = useMemo(() => userList.map(u => u.email).filter(Boolean).sort(), [userList])
  const labelKeys = labels.data?.keys ?? {}

  const fe = error instanceof ApiError ? error.fieldErrors : {}
  const nameError = (nameTouched && !draft.name.trim() ? 'Give the team a name.' : undefined) ?? fieldError(fe, 'name')
  const hasProblems = draft.policies.some(p => (p.target === 'product' ? !p.product_id : draftProblems(p.selector).length > 0))
  const noWayIn = draft.idp_groups.length === 0 && draft.members.length === 0

  // Members display as emails, but the API stores user ids.
  const toId = (v: string) => byEmail.get(v.toLowerCase())?.id ?? v
  const toEmail = (id: string) => byId.get(id)?.email || id

  // Copies the saved groups' current members into the direct members, so they stay in the team
  // after a move to passwords (or another IdP) that sends no groups.
  async function pinGroupMembers() {
    if (!team) return
    if (!(await confirm({
      title: 'Add current group members as direct members?',
      description: 'Everyone whose last sign-in put them in one of this team\'s saved IdP groups is added by hand. They then stay members even if their groups change or they stop signing in through SSO.',
      confirmLabel: 'Add members',
    }))) return
    setPinning(true)
    try {
      const res = await api.addGroupMembersToTeam(team.id)
      // Keep any unsaved edits; only merge in the members the server now has.
      setDraft(d => ({ ...d, members: [...new Set([...d.members, ...(res.team.members ?? [])])] }))
      invalidate('teams', 'users')
      toast.success(res.added === 0 ? 'Everyone was already a direct member' : `Added ${formatCount(res.added)} ${res.added === 1 ? 'person' : 'people'} as direct members`)
    } catch (err) {
      toast.error("Couldn't add the group members", errorMessage(err))
    } finally {
      setPinning(false)
    }
  }

  function setPolicy(p: PolicyDraft) {
    setDraft(d => ({ ...d, policies: d.policies.map(x => (x.uid === p.uid ? p : x)) }))
  }

  async function save(e: React.FormEvent) {
    e.preventDefault()
    setNameTouched(true)
    if (!draft.name.trim()) return
    setSaving(true)
    setError(null)
    try {
      const body = draftToBody(draft, team?.id, toId)
      const saved = team ? await api.updateTeam(team.id, body) : await api.createTeam(body)
      invalidate('teams', 'users', 'me')
      toast.success(team ? `Team "${saved.name}" saved` : `Team "${saved.name}" created`)
      onSaved(saved)
    } catch (err) {
      setError(err)
    } finally {
      setSaving(false)
    }
  }

  const formId = 'team-editor-form'

  return (
    <Modal
      size="xl"
      title={readOnly && team ? team.name : team ? `Edit ${team.name}` : 'New team'}
      description="A team maps people (by IdP group or directly) to policies that grant a role on matching sources."
      onClose={onClose}
      dismissible={readOnly}
      footer={readOnly ? (
        <Button variant="secondary" onClick={onClose}>Close</Button>
      ) : (
        <>
          <Button variant="secondary" onClick={onClose}>Cancel</Button>
          <Button type="submit" form={formId} loading={saving}>{team ? 'Save team' : 'Create team'}</Button>
        </>
      )}
    >
      <form id={formId} onSubmit={save} noValidate>
        {/* A disabled fieldset turns every control read-only in one place. */}
        <fieldset disabled={readOnly} className="flex min-w-0 flex-col gap-6">
        {error != null && (
          <Alert tone="danger" title={team ? "Couldn't save the team" : "Couldn't create the team"}>
            {errorMessage(error)}
            {error instanceof ApiError && error.hint && <div className="mt-1 text-fg-muted">{error.hint}</div>}
          </Alert>
        )}

        <div className="grid gap-4 sm:grid-cols-2">
          <FormField label="Name" required error={nameError} htmlFor="team-name">
            <Input id="team-name" value={draft.name} onChange={e => setDraft(d => ({ ...d, name: e.target.value }))} onBlur={() => setNameTouched(true)} invalid={!!nameError} placeholder="e.g. Payments" autoFocus />
          </FormField>
          <FormField label="Description" hint="optional" error={fieldError(fe, 'description')} htmlFor="team-desc">
            <Input id="team-desc" value={draft.description} onChange={e => setDraft(d => ({ ...d, description: e.target.value }))} placeholder="Who this team is for" />
          </FormField>
        </div>

        <section className="flex flex-col gap-4">
          <div>
            <h3 className="text-sm font-semibold text-fg">Members</h3>
            <p className="mt-0.5 text-xs text-fg-muted">Members come from IdP groups (re-checked at every sign-in) and people added by hand, however they sign in.</p>
          </div>
          <FormField
            label="IdP groups"
            htmlFor="team-groups"
            error={fieldError(fe, 'idp_groups')}
            help={<>Anyone whose identity-provider groups include one of these is a member. Matches the <code className="font-mono">groups</code> claim (OIDC) or group attribute (SAML). Entra ID sends group object IDs.</>}
          >
            <ChipInput id="team-groups" values={draft.idp_groups} onChange={v => setDraft(d => ({ ...d, idp_groups: v }))} suggestions={groupSuggestions} placeholder="e.g. payments-oncall" aria-label="IdP groups" />
          </FormField>
          <FormField
            label="Direct members"
            hint="optional"
            htmlFor="team-members"
            error={fieldError(fe, 'members')}
            help="People added here are members whatever their groups: local users, people whose IdP sends no groups (Google), or anyone not in the right group yet. Enter emails of people who already have an account."
          >
            <ChipInput id="team-members" values={draft.members.map(toEmail)} onChange={v => setDraft(d => ({ ...d, members: v.map(toId) }))} suggestions={memberSuggestions} placeholder="name@company.com" aria-label="Direct members" />
          </FormField>
          {team && !readOnly && (team.idp_groups?.length ?? 0) > 0 && (
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-card border border-line bg-surface-sunken px-3 py-2.5">
              <p className="text-xs text-fg-muted">Moving people off SSO groups? Pin today's group members so they stay in the team.</p>
              <Button size="sm" variant="secondary" leftIcon={<UserPlus className="size-3.5" />} loading={pinning} onClick={pinGroupMembers}>
                Add current group members as direct members
              </Button>
            </div>
          )}
          {noWayIn && (
            <Alert tone="info">Nobody is in this team yet. Add an IdP group or a direct member so its policies apply to someone.</Alert>
          )}
        </section>

        <section className="flex flex-col gap-3">
          <div className="flex flex-wrap items-end justify-between gap-3">
            <div>
              <h3 className="text-sm font-semibold text-fg">Policies</h3>
              <p className="mt-0.5 text-xs text-fg-muted">Each policy grants a role on the sources whose labels match its selector, or on every source of a product. The highest matching role wins.</p>
            </div>
            <Button variant="secondary" size="sm" leftIcon={<Plus className="size-4" />} onClick={() => setDraft(d => ({ ...d, policies: [...d.policies, newPolicy()] }))}>
              Add policy
            </Button>
          </div>

          <Disclosure title="What each role can do" icon={<ShieldCheck />}>
            <RoleTable />
          </Disclosure>

          {labels.error != null && (
            <Alert tone="warning">Label suggestions are unavailable ({errorMessage(labels.error)}). You can still type keys and values.</Alert>
          )}

          {draft.policies.length === 0 ? (
            <div className="rounded-card border border-dashed border-line-strong px-4 py-6 text-center">
              <p className="text-sm text-fg">No policies</p>
              <p className="mt-0.5 text-xs text-fg-muted">Members of this team can't see any logs until you add a policy.</p>
              <Button className="mt-3" size="sm" leftIcon={<Plus className="size-4" />} onClick={() => setDraft(d => ({ ...d, policies: [newPolicy()] }))}>Add policy</Button>
            </div>
          ) : (
            draft.policies.map((p, i) => (
              <PolicyCard
                key={p.uid}
                policy={p}
                index={i}
                labelKeys={labelKeys}
                products={products}
                onChange={setPolicy}
                onRemove={() => setDraft(d => ({ ...d, policies: d.policies.filter(x => x.uid !== p.uid) }))}
                error={fieldError(fe, `policies[${i}]`) ?? fieldError(fe, `policies.${i}.selector`) ?? fieldError(fe, `policies.${i}.product_id`) ?? fieldError(fe, `policies.${i}`)}
              />
            ))
          )}
          {hasProblems && <p className="text-xs text-warning">Some conditions are incomplete. Rows without a key are ignored when saving.</p>}
        </section>
        </fieldset>
      </form>
    </Modal>
  )
}
