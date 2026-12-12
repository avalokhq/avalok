import { useEffect, useState } from 'react'
import { Check, Copy } from 'lucide-react'
import { cn } from '../../lib/cn'
import IconButton from './IconButton'

async function writeClipboard(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    return true
  } catch {
    // Non-secure contexts (plain http on an internal host) have no async clipboard.
    const ta = document.createElement('textarea')
    ta.value = text
    ta.style.position = 'fixed'
    ta.style.opacity = '0'
    document.body.appendChild(ta)
    ta.select()
    const ok = document.execCommand('copy')
    ta.remove()
    return ok
  }
}

function useCopied() {
  const [copied, setCopied] = useState(false)
  useEffect(() => {
    if (!copied) return
    const t = setTimeout(() => setCopied(false), 1500)
    return () => clearTimeout(t)
  }, [copied])
  return [copied, async (text: string) => setCopied(await writeClipboard(text))] as const
}

interface CopyButtonProps {
  value: string
  label?: string
  size?: 'xs' | 'sm' | 'md'
  className?: string
}

/** Icon button that copies `value`; flips to a check mark for 1.5s. */
export default function CopyButton({ value, label = 'Copy', size = 'sm', className }: CopyButtonProps) {
  const [copied, copy] = useCopied()
  return (
    <IconButton label={copied ? 'Copied' : label} size={size} variant={copied ? 'success' : 'default'} onClick={() => void copy(value)} className={className}>
      {copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
    </IconButton>
  )
}

interface CopyFieldProps {
  value: string
  /** Visible label above the value. */
  label?: string
  /** Multi-line block (install commands, tokens) instead of a single line. */
  block?: boolean
  /** Visually emphasize one-time secrets. */
  secret?: boolean
  className?: string
}

/** Read-only monospace value with a copy button: redirect URIs, tokens, install commands. */
export function CopyField({ value, label, block, secret, className }: CopyFieldProps) {
  return (
    <div className={className}>
      {label && <div className="mb-1 text-xs font-medium text-fg-secondary">{label}</div>}
      <div
        className={cn(
          'flex gap-2 rounded-control border bg-surface-sunken pl-3 pr-1',
          secret ? 'border-warning-line' : 'border-line',
          block ? 'items-start py-1' : 'h-8 items-center',
        )}
      >
        <code
          className={cn(
            'min-w-0 flex-1 font-mono text-xs text-fg',
            block ? 'overflow-x-auto whitespace-pre py-1.5' : 'truncate',
          )}
          title={block ? undefined : value}
        >
          {value}
        </code>
        <CopyButton value={value} label={label ? `Copy ${label.toLowerCase()}` : 'Copy'} size="xs" className={block ? 'mt-0.5' : undefined} />
      </div>
    </div>
  )
}
