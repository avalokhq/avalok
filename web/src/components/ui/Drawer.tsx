import { useEffect, useId, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { X } from 'lucide-react'
import { cn } from '../../lib/cn'
import IconButton from './IconButton'

const WIDTHS = {
  md: 'max-w-md',
  lg: 'max-w-xl',
  xl: 'max-w-3xl',
}

interface DrawerProps {
  title: React.ReactNode
  description?: React.ReactNode
  onClose: () => void
  children: React.ReactNode
  footer?: React.ReactNode
  size?: keyof typeof WIDTHS
  /** Extra content in the header row (badges, actions). */
  actions?: React.ReactNode
}

const FOCUSABLE = 'a[href],button:not([disabled]),input:not([disabled]),select:not([disabled]),textarea:not([disabled]),[tabindex]:not([tabindex="-1"])'

/** Centered detail dialog over a frosted backdrop (record details, audit events, user access). Fixed height so switching tabs inside it doesn't make it jump. */
export default function Drawer({ title, description, onClose, children, footer, size = 'lg', actions }: DrawerProps) {
  const panelRef = useRef<HTMLDivElement>(null)
  const onCloseRef = useRef(onClose)
  const titleId = useId()
  const [restoreTo] = useState(() => document.activeElement as HTMLElement | null)

  useEffect(() => { onCloseRef.current = onClose })

  useEffect(() => {
    const panel = panelRef.current
    if (!panel?.contains(document.activeElement)) panel?.focus()
    function onKey(e: KeyboardEvent) {
      if (e.key === 'Escape') {
        e.stopPropagation()
        onCloseRef.current()
        return
      }
      if (e.key !== 'Tab' || !panel) return
      const items = Array.from(panel.querySelectorAll<HTMLElement>(FOCUSABLE)).filter(el => el.offsetParent !== null)
      if (items.length === 0) return
      const first = items[0]
      const last = items[items.length - 1]
      if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus() }
      else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus() }
    }
    document.addEventListener('keydown', onKey)
    const prevOverflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    return () => {
      document.removeEventListener('keydown', onKey)
      document.body.style.overflow = prevOverflow
      restoreTo?.focus?.()
    }
  }, [restoreTo])

  return createPortal(
    <div
      className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-overlay backdrop-blur-md animate-fade-in"
      onMouseDown={e => { if (e.target === e.currentTarget) onClose() }}
    >
      <div
        ref={panelRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        tabIndex={-1}
        className={cn('flex h-[min(85vh,48rem)] w-full flex-col overflow-hidden rounded-overlay border border-line bg-surface-raised shadow-lg outline-none animate-scale-in', WIDTHS[size])}
      >
        <div className="flex items-start gap-3 border-b border-line px-5 py-4">
          <div className="min-w-0 flex-1">
            <h2 id={titleId} className="truncate text-base font-semibold text-fg">{title}</h2>
            {description && <div className="mt-0.5 text-sm text-fg-muted">{description}</div>}
          </div>
          {actions}
          <IconButton label="Close" onClick={onClose} className="-mr-1.5">
            <X className="size-4" />
          </IconButton>
        </div>
        <div className="flex-1 overflow-auto px-5 py-4">{children}</div>
        {footer && <div className="flex items-center justify-end gap-2 border-t border-line bg-surface-sunken px-5 py-3">{footer}</div>}
      </div>
    </div>,
    document.body,
  )
}
