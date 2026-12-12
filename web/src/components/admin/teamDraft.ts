// Editable team form state and conversion to the API body.
import type { Policy, Team } from '../../lib/types'
import { fromDraft, toDraft, uid, type SelectorDraft } from './selector'

export type PolicyRole = Policy['role']

export interface PolicyDraft {
  uid: string
  id?: string
  role: PolicyRole
  description: string
  selector: SelectorDraft
}

export interface TeamDraft {
  name: string
  description: string
  idp_groups: string[]
  /** User ids (or typed emails not matched to a user yet); the editor shows emails. */
  members: string[]
  policies: PolicyDraft[]
}

export function newPolicy(): PolicyDraft {
  return { uid: uid(), role: 'viewer', description: '', selector: { labels: [{ uid: uid(), key: '', value: '' }], exprs: [] } }
}

export function teamToDraft(team: Team | undefined): TeamDraft {
  if (!team) return { name: '', description: '', idp_groups: [], members: [], policies: [newPolicy()] }
  return {
    name: team.name,
    description: team.description ?? '',
    idp_groups: team.idp_groups ?? [],
    members: team.members ?? [],
    policies: (team.policies ?? []).map(p => ({
      uid: uid(),
      id: p.id,
      role: p.role,
      description: p.description ?? '',
      selector: toDraft(p.selector),
    })),
  }
}

/**
 * PUT/POST body. Policies keep their id when they existed; new ones are sent without one so the
 * server assigns it. (`Partial<Team>` requires full Policy objects, hence the cast.)
 */
export function draftToBody(d: TeamDraft, teamId: string | undefined, emailToId: (v: string) => string): Partial<Team> {
  return {
    name: d.name.trim(),
    description: d.description.trim() || undefined,
    idp_groups: d.idp_groups,
    members: d.members.map(emailToId),
    policies: d.policies.map(p => ({
      ...(p.id ? { id: p.id } : {}),
      ...(teamId ? { team_id: teamId } : {}),
      role: p.role,
      description: p.description.trim() || undefined,
      selector: fromDraft(p.selector),
    })) as Policy[],
  }
}
