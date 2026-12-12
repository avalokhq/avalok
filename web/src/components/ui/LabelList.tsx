import { cn } from '../../lib/cn'

interface LabelListProps {
  labels: Record<string, string> | undefined
  /** Show at most N chips, then "+M". */
  max?: number
  /** Keys to hide (already shown elsewhere). */
  hide?: string[]
  onSelect?: (key: string, value: string) => void
  className?: string
}

/** Read-only `key=value` label chips. With `onSelect`, chips become filter buttons. */
export default function LabelList({ labels, max, hide, onSelect, className }: LabelListProps) {
  const entries = Object.entries(labels ?? {}).filter(([k]) => !hide?.includes(k)).sort(([a], [b]) => a.localeCompare(b))
  if (entries.length === 0) return null
  const shown = max ? entries.slice(0, max) : entries
  const extra = entries.length - shown.length
  const chip = 'inline-flex h-5 max-w-56 items-center rounded-control border border-line bg-surface-sunken px-1.5 font-mono text-2xs text-fg-secondary'
  return (
    <div className={cn('flex flex-wrap items-center gap-1', className)}>
      {shown.map(([k, v]) => {
        const text = (
          <span className="truncate">
            <span className="text-fg-muted">{k}=</span>{v}
          </span>
        )
        return onSelect ? (
          <button
            key={k}
            type="button"
            title={`Filter by ${k}=${v}`}
            onClick={e => { e.stopPropagation(); onSelect(k, v) }}
            className={cn(chip, 'cursor-pointer transition-colors hover:border-accent-line hover:text-fg')}
          >
            {text}
          </button>
        ) : (
          <span key={k} className={chip} title={`${k}=${v}`}>{text}</span>
        )
      })}
      {extra > 0 && (
        <span className="text-2xs text-fg-muted" title={entries.slice(shown.length).map(([k, v]) => `${k}=${v}`).join('\n')}>
          +{extra}
        </span>
      )}
    </div>
  )
}
