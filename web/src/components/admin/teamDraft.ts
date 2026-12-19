// Editable team form state and conversion to the API body.
import type { Policy, Team } from '../../lib/types'
import { fromDraft, toDraft, uid, type SelectorDraft } from './selector'

export type PolicyRole = Policy['role']

export interface PolicyDraft {
  uid: string
  id?: string
  role: PolicyRole
  description: string
  /** What the policy grants on: sources matching labels, or one product's sources. */
  target: 'labels' | 'product'
  selector: SelectorDraft
  product_id: string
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
  return { uid: uid(), role: 'viewer', description: '', target: 'labels', selector: { labels: [{ uid: uid(), key: '', value: '' }], exprs: [] }, product_id: '' }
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
      target: p.product_id ? 'product' : 'labels',
      selector: toDraft(p.product_id ? undefined : p.selector),
      product_id: p.product_id ?? '',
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
      selector: p.target === 'product' ? {} : fromDraft(p.selector),
      ...(p.target === 'product' ? { product_id: p.product_id } : {}),
    })) as Policy[],
  }
}
