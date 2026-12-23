import { Check, CircleHelp, Minus } from 'lucide-react'
import Button from '../ui/Button'
import Popover from '../ui/Popover'

const COLS = ['Owner', 'Viewer', 'Guest'] as const
const ROWS: { action: string; on: [boolean, boolean, boolean] }[] = [
  { action: 'Live tail logs', on: [true, true, true] },
  { action: 'Browse and read files', on: [true, true, true] },
  { action: 'Search inside files', on: [true, true, true] },
  { action: 'Download files', on: [true, true, false] },
  { action: 'Give viewer access to the product', on: [true, false, false] },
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

/** What each level on a product allows. Guests are capped at viewer and can't download. */
export default function RoleTable({ className }: { className?: string }) {
  return (
    <div className={className}>
      <table className="w-full border-collapse text-sm">
        <thead>
          <tr className="bg-surface-sunken">
            <th scope="col" className="px-3 py-2 text-left text-2xs font-semibold uppercase tracking-wider text-fg-muted">On a product, can…</th>
            {COLS.map(r => (
              <th key={r} scope="col" className="px-3 py-2 text-center text-2xs font-semibold uppercase tracking-wider text-fg-muted">{r}</th>
            ))}
          </tr>
        </thead>
        <tbody>
          {ROWS.map(r => (
            <tr key={r.action} className="border-t border-line">
              <th scope="row" className="px-3 py-2 text-left font-normal text-fg">{r.action}</th>
              {r.on.map((on, i) => <Cell key={COLS[i]} on={on} />)}
            </tr>
          ))}
        </tbody>
      </table>
      <ul className="mt-3 space-y-1 text-xs text-fg-muted">
        <li>Access grants give teams and people <span className="font-medium text-fg-secondary">owner</span> or <span className="font-medium text-fg-secondary">viewer</span> on the products they match, by product labels, picked products or all.</li>
        <li>Grants add up. If several reach someone on the same product, the highest level wins.</li>
        <li>Owners give viewer access only to products they own. Only administrators make owners.</li>
        <li><span className="font-medium text-fg-secondary">Admin</span> and <span className="font-medium text-fg-secondary">Auditor</span> cover every product. They are set per user, or with <code className="font-mono">admin_groups</code> / <code className="font-mono">auditor_groups</code> in Helm.</li>
      </ul>
    </div>
  )
}

/** "How access works" button that opens the level table in a popover. */
export function RoleHelpButton() {
  return (
    <Popover
      width={460}
      align="end"
      label="How access works"
      trigger={({ open, toggle }) => (
        <Button variant="ghost" size="sm" leftIcon={<CircleHelp className="size-4" />} aria-expanded={open} onClick={toggle}>
          How access works
        </Button>
      )}
    >
      {() => (
        <div className="p-4">
          <div className="mb-3 text-sm font-semibold text-fg">Product levels</div>
          <RoleTable />
        </div>
      )}
    </Popover>
  )
}
