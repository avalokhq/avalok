import { Check, CircleHelp, Minus } from 'lucide-react'
import { cn } from '../../lib/cn'
import Button from '../ui/Button'
import Popover from '../ui/Popover'

const ROWS: { action: string; viewer: boolean; operator: boolean; editor: boolean }[] = [
  { action: 'Live tail logs', viewer: true, operator: true, editor: true },
  { action: 'Browse and read files', viewer: true, operator: true, editor: true },
  { action: 'Download files', viewer: false, operator: true, editor: true },
  { action: 'Search inside files', viewer: false, operator: true, editor: true },
  { action: 'Create and edit sources & services', viewer: false, operator: false, editor: true },
]

function Cell({ on }: { on: boolean }) {
  return (
    <td className="px-3 py-2 text-center">
      {on
        ? <Check aria-label="Allowed" className="mx-auto size-4 text-success" />
        : <Minus aria-label="Not allowed" className="mx-auto size-4 text-fg-faint" />}
    </td>
  )
}

/** What each policy role can do. All rights apply only to sources matching the policy's selector. */
export default function RoleTable({ className }: { className?: string }) {
  return (
    <div className={className}>
      <table className="w-full border-collapse text-sm">
        <thead>
          <tr className="bg-surface-sunken">
            <th scope="col" className="px-3 py-2 text-left text-2xs font-semibold uppercase tracking-wider text-fg-muted">Can…</th>
            {['Viewer', 'Operator', 'Editor'].map(r => (
              <th key={r} scope="col" className="px-3 py-2 text-center text-2xs font-semibold uppercase tracking-wider text-fg-muted">{r}</th>
            ))}
          </tr>
        </thead>
        <tbody>
          {ROWS.map(r => (
            <tr key={r.action} className="border-t border-line">
              <th scope="row" className="px-3 py-2 text-left font-normal text-fg">{r.action}</th>
              <Cell on={r.viewer} />
              <Cell on={r.operator} />
              <Cell on={r.editor} />
            </tr>
          ))}
        </tbody>
      </table>
      <ul className={cn('mt-3 space-y-1 text-xs text-fg-muted')}>
        <li>Every right applies only to the sources the policy's selector matches. Editors can only create sources and services whose labels match it.</li>
        <li>If several policies match a source, the highest role wins.</li>
        <li>Each user's built-in role caps what a policy can give them: Observers stay viewers, Product Owners reach at most editor.</li>
        <li><span className="font-medium text-fg-secondary">Admin</span> and <span className="font-medium text-fg-secondary">Auditor</span> are global (every source) and are set per user, under Users, or with <code className="font-mono">admin_groups</code> / <code className="font-mono">auditor_groups</code> in Helm.</li>
      </ul>
    </div>
  )
}

/** "How roles work" button that opens the role table in a popover. */
export function RoleHelpButton() {
  return (
    <Popover
      width={460}
      align="end"
      label="How roles work"
      trigger={({ open, toggle }) => (
        <Button variant="ghost" size="sm" leftIcon={<CircleHelp className="size-4" />} aria-expanded={open} onClick={toggle}>
          How roles work
        </Button>
      )}
    >
      {() => (
        <div className="p-4">
          <div className="mb-3 text-sm font-semibold text-fg">Policy roles</div>
          <RoleTable />
        </div>
      )}
    </Popover>
  )
}
