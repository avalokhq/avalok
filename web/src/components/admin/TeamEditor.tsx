import { useMemo, useState } from 'react'
import { UserPlus } from 'lucide-react'
import { ApiError, api, errorMessage } from '../../lib/api'
import { invalidate, useQuery } from '../../lib/query'
import type { Team, User } from '../../lib/types'
import Alert from '../ui/Alert'
import Button from '../ui/Button'
import ChipInput from '../ui/ChipInput'
import { useConfirm, useToast } from '../ui/feedbackContext'
import FormField from '../ui/FormField'
import Input from '../ui/Input'
import Modal from '../ui/Modal'
import { fieldError } from './adminHelpers'
import { formatCount } from '../../lib/format'
import { draftToBody, teamToDraft, type TeamDraft } from './teamDraft'

interface Props {
  team?: Team
  onClose: () => void
  onSaved: (t: Team) => void
  /** Show the team without letting anyone change it (auditors). */
  readOnly?: boolean
}

/** Create / edit a team: IdP groups and direct members. Access grants (Admin → Access) give teams access to products. */
export default function TeamEditor({ team, onClose, onSaved, readOnly = false }: Props) {
  const toast = useToast()
  const confirm = useConfirm()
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

  const fe = error instanceof ApiError ? error.fieldErrors : {}
  const nameError = (nameTouched && !draft.name.trim() ? 'Give the team a name.' : undefined) ?? fieldError(fe, 'name')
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

  async function save(e: React.FormEvent) {
    e.preventDefault()
    setNameTouched(true)
    if (!draft.name.trim()) return
    setSaving(true)
    setError(null)
    try {
      const body = draftToBody(draft, toId)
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
      description="A team is a group of people, by IdP group or added directly. Give a team access to products with an access grant."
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
            <Alert tone="info">Nobody is in this team yet. Add an IdP group or a direct member so its access grants apply to someone.</Alert>
          )}
        </section>

        </fieldset>
      </form>
    </Modal>
  )
}
