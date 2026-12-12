import { cn } from '../../lib/cn'
import { SOURCE_BG, sourceColorIndex } from '../../lib/sourceColor'

interface Props {
  name: string
  size?: 'sm' | 'md'
  className?: string
}

/** Small color dot that identifies a source or instance across panes (stable hash of the name). */
export default function SourceDot({ name, size = 'sm', className }: Props) {
  return (
    <span
      aria-hidden
      className={cn('inline-block shrink-0 rounded-full', size === 'sm' ? 'size-2' : 'size-2.5', SOURCE_BG[sourceColorIndex(name)], className)}
    />
  )
}
