import Tooltip from '../ui/Tooltip'

interface RestrictedProps {
  /** When false, the child is shown disabled with an explanation. */
  allowed: boolean
  /** Why the action isn't available, e.g. "Only admins can add connections." */
  reason: string
  /** Render the control; `disabled` is true when not allowed. */
  children: (disabled: boolean) => React.ReactNode
}

/**
 * Wraps a mutation control. Not allowed: the control renders disabled inside a focusable span
 * with a tooltip, so keyboard users can still discover why it is unavailable.
 */
export default function Restricted({ allowed, reason, children }: RestrictedProps) {
  if (allowed) return <>{children(false)}</>
  return (
    <Tooltip content={reason}>
      <span tabIndex={0} aria-label={reason} className="inline-flex rounded-control">
        {children(true)}
      </span>
    </Tooltip>
  )
}
