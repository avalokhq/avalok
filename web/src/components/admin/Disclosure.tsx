import { ChevronRight } from 'lucide-react'
import { cn } from '../../lib/cn'

interface DisclosureProps {
  title: React.ReactNode
  /** Short muted text after the title. */
  meta?: React.ReactNode
  icon?: React.ReactNode
  defaultOpen?: boolean
  children: React.ReactNode
  className?: string
}

/** Expandable section on native <details>: keyboard and screen-reader friendly out of the box. */
export default function Disclosure({ title, meta, icon, defaultOpen, children, className }: DisclosureProps) {
  return (
    <details open={defaultOpen} className={cn('group rounded-card border border-line bg-surface', className)}>
      <summary
        className={cn(
          'flex cursor-pointer list-none items-center gap-2 rounded-card px-3 py-2.5 text-sm font-medium text-fg',
          'transition-colors duration-150 hover:bg-hover [&::-webkit-details-marker]:hidden',
        )}
      >
        <ChevronRight aria-hidden className="size-4 shrink-0 text-fg-muted transition-transform duration-150 group-open:rotate-90" />
        {icon && <span className="flex shrink-0 text-fg-muted [&_svg]:size-4">{icon}</span>}
        <span className="min-w-0 flex-1 truncate">{title}</span>
        {meta && <span className="shrink-0 text-xs font-normal text-fg-muted">{meta}</span>}
      </summary>
      <div className="border-t border-line px-3 py-3">{children}</div>
    </details>
  )
}
