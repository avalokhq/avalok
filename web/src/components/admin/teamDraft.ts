// Editable team form state and conversion to the API body. A team is a group of people (IdP
// groups and direct members); access comes from access grants.
import type { Team } from '../../lib/types'

export interface TeamDraft {
  name: string
  description: string
  idp_groups: string[]
  /** User ids (or typed emails not matched to a user yet); the editor shows emails. */
  members: string[]
}

export function teamToDraft(team: Team | undefined): TeamDraft {
  if (!team) return { name: '', description: '', idp_groups: [], members: [] }
  return {
    name: team.name,
    description: team.description ?? '',
    idp_groups: team.idp_groups ?? [],
    members: team.members ?? [],
  }
}

/** PUT/POST body. */
export function draftToBody(d: TeamDraft, emailToId: (v: string) => string): Partial<Team> {
  return {
    name: d.name.trim(),
    description: d.description.trim() || undefined,
    idp_groups: d.idp_groups,
    members: d.members.map(emailToId),
  }
}
