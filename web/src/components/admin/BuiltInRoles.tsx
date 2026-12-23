import { Check, Minus } from 'lucide-react'
import { api } from '../../lib/api'
import { useQuery } from '../../lib/query'
import { GLOBAL_ROLE_LABEL, GLOBAL_ROLE_TONE } from '../../lib/roles'
import type { RoleInfo } from '../../lib/types'
import { ErrorAlert } from '../forms/QueryState'
import Badge from '../ui/Badge'
import Modal from '../ui/Modal'
import Skeleton from '../ui/Skeleton'

// Rows of the comparison, in the order people ask about them.
const ROWS: { label: string; has: (r: RoleInfo) => boolean }[] = [
  { label: 'Read every log', has: r => r.id === 'admin' || r.id === 'auditor' },
  { label: 'Own products and choose their viewers (through an owner grant)', has: r => r.id === 'admin' || r.id === 'member' },
  { label: 'Download logs', has: r => r.id !== 'guest' },
  { label: 'See the Fleet and the Catalog', has: r => r.permissions.includes('fleet.read') },
  { label: 'See users, teams, sign-in and settings', has: r => r.permissions.includes('users.read') },
  { label: 'Read the audit log', has: r => r.permissions.includes('audit.read') },
  { label: 'Add and change users, teams and settings', has: r => r.permissions.includes('users.manage') },
  { label: 'Two-factor authentication required', has: r => r.mfa_required },
]

function Cell({ on }: { on: boolean }) {
  return (
    <td className="px-3 py-2 text-center">
      {on
        ? <Check aria-label="Yes" className="mx-auto size-4 text-success" />
        : <Minus aria-label="No" className="mx-auto size-4 text-fg-faint" />}
    </td>
  )
}

/** Reference of the four built-in roles, straight from the server. */
export function BuiltInRolesTable() {
  const { data, error, loading, refetch } = useQuery(['roles'], api.listRoles)
  if (error) return <ErrorAlert error={error} onRetry={refetch} title="Couldn't load the roles" />
  if (loading || !data) return <Skeleton.Card />
  const roles = data.items
  return (
    <div className="flex flex-col gap-4">
      <ul className="grid gap-3 sm:grid-cols-2">
        {roles.map(r => (
          <li key={r.id} className="rounded-card border border-line p-3">
            <div className="flex flex-wrap items-center gap-2">
              <Badge tone={GLOBAL_ROLE_TONE[r.id]}>{GLOBAL_ROLE_LABEL[r.id]}</Badge>
              <span className="text-xs text-fg-muted">{r.source_cap === 'read' ? 'Tail, read and search, no downloads' : 'Tail, read, search and download'}</span>
            </div>
            <p className="mt-2 text-sm text-fg-secondary">{r.description}</p>
          </li>
        ))}
      </ul>
      <div className="overflow-x-auto rounded-card border border-line">
        <table className="w-full border-collapse text-sm">
          <thead>
            <tr className="bg-surface-sunken">
              <th scope="col" className="px-3 py-2 text-left text-2xs font-semibold uppercase tracking-wider text-fg-muted">Can…</th>
              {roles.map(r => (
                <th key={r.id} scope="col" className="px-3 py-2 text-center text-2xs font-semibold uppercase tracking-wider text-fg-muted">{GLOBAL_ROLE_LABEL[r.id]}</th>
              ))}
            </tr>
          </thead>
          <tbody>
            {ROWS.map(row => (
              <tr key={row.label} className="border-t border-line">
                <th scope="row" className="px-3 py-2 text-left font-normal text-fg">{row.label}</th>
                {roles.map(r => <Cell key={r.id} on={row.has(r)} />)}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <ul className="space-y-1 text-xs text-fg-muted">
        <li>Members and Guests see only the products access grants give them, as owner or viewer. Guests stay viewers and never download.</li>
        <li>Admin registration is {data.admin_registration === 'allowed' ? 'allowed' : 'blocked'}: {data.admin_registration === 'allowed' ? 'new accounts can be created as admins.' : 'new accounts can’t start as admins; promote an existing, active user instead.'}</li>
      </ul>
    </div>
  )
}

export default function BuiltInRolesModal({ onClose }: { onClose: () => void }) {
  return (
    <Modal
      size="xl"
      title="Built-in roles"
      description="Every user has one role. It decides what they can do in Avalok; teams and products decide which logs they see."
      onClose={onClose}
    >
      <BuiltInRolesTable />
    </Modal>
  )
}
