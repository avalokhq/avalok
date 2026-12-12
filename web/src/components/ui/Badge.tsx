import { cn } from '../../lib/cn'
import { toneDot, toneLine, toneSoft, toneText, type Tone } from '../../lib/statusTone'

interface Props {
  children: React.ReactNode
  tone?: Tone
  /** Leading status dot in the tone color. */
  dot?: boolean
  size?: 'sm' | 'md'
  className?: string
  title?: string
}

export default function Badge({ children, tone = 'neutral', dot, size = 'md', className, title }: Props) {
  return (
    <span
      title={title}
      className={cn(
        'inline-flex items-center gap-1 rounded-control border font-medium whitespace-nowrap',
        size === 'md' ? 'h-5 px-1.5 text-xs' : 'h-4 px-1 text-2xs',
        toneSoft[tone],
        toneLine[tone],
        toneText[tone],
        className,
      )}
    >
      {dot && <span aria-hidden className={cn('size-1.5 rounded-full', toneDot[tone])} />}
      {children}
    </span>
  )
}
