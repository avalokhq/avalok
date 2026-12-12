import { AlertTriangle, CheckCircle2, Lightbulb, XCircle } from 'lucide-react'
import type { TestStep } from '../../lib/types'
import { cn } from '../../lib/cn'

/** Checklist result of "Test connection" / "Test provider": one row per step, with fix-it hints. */
export default function TestSteps({ steps, className }: { steps: TestStep[]; className?: string }) {
  const failed = steps.some(s => !s.ok)
  return (
    <div className={cn('rounded-card border border-line bg-surface', className)}>
      <div className={cn('border-b border-line px-3 py-2 text-sm font-medium', failed ? 'text-danger' : 'text-success')} role="status">
        {failed ? 'Some checks failed' : 'All checks passed'}
      </div>
      <ol className="divide-y divide-line">
        {steps.map((s, i) => {
          const Icon = !s.ok ? XCircle : s.warning ? AlertTriangle : CheckCircle2
          const tone = !s.ok ? 'text-danger' : s.warning ? 'text-warning' : 'text-success'
          return (
            <li key={i} className="flex gap-2.5 px-3 py-2.5">
              <Icon aria-label={!s.ok ? 'Failed' : s.warning ? 'Warning' : 'Passed'} className={cn('mt-0.5 size-4 shrink-0', tone)} />
              <div className="min-w-0 flex-1">
                <div className="text-sm text-fg">{s.name}</div>
                {s.message && <div className="mt-0.5 break-words text-xs text-fg-muted">{s.message}</div>}
                {s.hint && (
                  <div className="mt-1.5 flex items-start gap-1.5 rounded-control bg-surface-sunken px-2 py-1.5 text-xs text-fg-secondary">
                    <Lightbulb aria-hidden className="mt-px size-3.5 shrink-0 text-warning" />
                    <span>{s.hint}</span>
                  </div>
                )}
              </div>
            </li>
          )
        })}
      </ol>
    </div>
  )
}
