import { Children, Fragment, isValidElement, useEffect, useId, useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { Check, ChevronDown } from 'lucide-react'
import { cn } from '../../lib/cn'
import { fieldBase } from './fieldStyles'

export interface SelectProps extends Omit<React.SelectHTMLAttributes<HTMLSelectElement>, 'size' | 'multiple'> {
  invalid?: boolean
}

interface Opt {
  value: string
  label: React.ReactNode
  text: string
  disabled?: boolean
}

/** Reads `<option>` children (also inside arrays and fragments). */
function readOptions(children: React.ReactNode): Opt[] {
  const out: Opt[] = []
  Children.forEach(children, child => {
    if (!isValidElement(child)) return
    const props = child.props as { value?: unknown; children?: React.ReactNode; disabled?: boolean }
    if (child.type === Fragment) {
      out.push(...readOptions(props.children))
      return
    }
    if (child.type !== 'option') return
    const text = textOf(props.children)
    out.push({ value: props.value == null ? text : String(props.value), label: props.children, text, disabled: props.disabled })
  })
  return out
}

function textOf(n: React.ReactNode): string {
  if (n == null || typeof n === 'boolean') return ''
  if (typeof n === 'string' || typeof n === 'number') return String(n)
  if (Array.isArray(n)) return n.map(textOf).join('')
  if (isValidElement(n)) return textOf((n.props as { children?: React.ReactNode }).children)
  return ''
}

const GAP = 4
const MAX_H = 288

/**
 * Drop-in replacement for a native `<select>`: same props and `<option>` children, and
 * `onChange(e)` with `e.target.value`, but a styled, portaled listbox instead of the OS menu.
 * Keyboard: Enter / Space / arrows open; arrows, Home / End and type-ahead move; Enter picks; Esc closes.
 */
export function Select({
  value, defaultValue, onChange, children, className, invalid, disabled, id, name, required, style,
  'aria-label': ariaLabel, 'aria-labelledby': ariaLabelledBy, 'aria-describedby': ariaDescribedBy,
}: SelectProps) {
  const options = readOptions(children)
  const [inner, setInner] = useState(() => String(defaultValue ?? options[0]?.value ?? ''))
  const current = value !== undefined ? String(value) : inner
  const selected = options.find(o => o.value === current)
  const [open, setOpen] = useState(false)
  const [active, setActive] = useState(-1)
  const [pos, setPos] = useState<{ top: number; left: number; width: number; maxH: number } | null>(null)
  const btnRef = useRef<HTMLButtonElement>(null)
  const listRef = useRef<HTMLUListElement>(null)
  const typed = useRef({ text: '', at: 0 })
  const listId = useId()

  function place() {
    const r = btnRef.current?.getBoundingClientRect()
    if (!r) return
    const listH = Math.min(MAX_H, listRef.current?.scrollHeight ?? MAX_H)
    const below = window.innerHeight - r.bottom - GAP - 8
    const above = r.top - GAP - 8
    const up = below < Math.min(listH, 160) && above > below
    const maxH = Math.max(120, Math.min(MAX_H, up ? above : below))
    const h = Math.min(listH, maxH)
    const width = Math.max(r.width, 160)
    setPos({
      top: up ? r.top - GAP - h : r.bottom + GAP,
      left: Math.max(8, Math.min(r.left, window.innerWidth - width - 8)),
      width,
      maxH,
    })
  }

  useLayoutEffect(() => {
    if (open) place()
  }, [open])

  useEffect(() => {
    if (!open) return
    function onDown(e: MouseEvent) {
      const t = e.target as Node
      if (!listRef.current?.contains(t) && !btnRef.current?.contains(t)) setOpen(false)
    }
    function onScroll(e: Event) {
      if (!listRef.current?.contains(e.target as Node)) setOpen(false)
    }
    document.addEventListener('mousedown', onDown)
    window.addEventListener('scroll', onScroll, true)
    window.addEventListener('resize', onScroll)
    return () => {
      document.removeEventListener('mousedown', onDown)
      window.removeEventListener('scroll', onScroll, true)
      window.removeEventListener('resize', onScroll)
    }
  }, [open])

  // Keep the highlighted option in view.
  useEffect(() => {
    if (open && active >= 0) listRef.current?.children[active]?.scrollIntoView({ block: 'nearest' })
  }, [open, active, pos])

  function openList() {
    if (disabled) return
    const i = options.findIndex(o => o.value === current)
    setActive(i >= 0 ? i : options.findIndex(o => !o.disabled))
    setOpen(true)
  }

  function close() {
    setOpen(false)
    btnRef.current?.focus()
  }

  function pick(i: number) {
    const o = options[i]
    if (!o || o.disabled) return
    close()
    if (o.value === current) return
    if (value === undefined) setInner(o.value)
    // Callers read e.target.value, as with a native select.
    const target = { value: o.value, name: name ?? '', id: id ?? '' }
    onChange?.({ target, currentTarget: target } as unknown as React.ChangeEvent<HTMLSelectElement>)
  }

  function step(from: number, dir: 1 | -1) {
    for (let n = 1; n <= options.length; n++) {
      const i = (from + dir * n + options.length) % options.length
      if (!options[i].disabled) return i
    }
    return from
  }

  function typeAhead(key: string) {
    const now = Date.now()
    typed.current = { text: (now - typed.current.at < 600 ? typed.current.text : '') + key.toLowerCase(), at: now }
    const start = Math.max(active, 0)
    const order = [...options.keys()].map(k => (start + (typed.current.text.length > 1 ? 0 : 1) + k) % options.length)
    return order.find(i => !options[i].disabled && options[i].text.toLowerCase().startsWith(typed.current.text)) ?? -1
  }

  function onKey(e: React.KeyboardEvent) {
    if (disabled) return
    if (!open) {
      if (['Enter', ' ', 'ArrowDown', 'ArrowUp'].includes(e.key)) {
        e.preventDefault()
        openList()
      } else if (e.key.length === 1 && /\S/.test(e.key)) {
        const i = typeAhead(e.key)
        if (i >= 0) { setActive(i); pick(i) }
      }
      return
    }
    switch (e.key) {
      case 'ArrowDown': e.preventDefault(); setActive(a => step(a, 1)); break
      case 'ArrowUp': e.preventDefault(); setActive(a => step(a, -1)); break
      case 'Home': e.preventDefault(); setActive(step(-1, 1)); break
      case 'End': e.preventDefault(); setActive(step(options.length, -1)); break
      case 'Enter':
      case ' ': e.preventDefault(); pick(active); break
      // Only close the list, not a Modal or Popover around it.
      case 'Escape': e.preventDefault(); e.stopPropagation(); close(); break
      case 'Tab': setOpen(false); break
      default:
        if (e.key.length === 1) {
          const i = typeAhead(e.key)
          if (i >= 0) setActive(i)
        }
    }
  }

  return (
    <>
      <button
        ref={btnRef}
        id={id}
        type="button"
        role="combobox"
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={open ? listId : undefined}
        aria-activedescendant={open && active >= 0 ? `${listId}-${active}` : undefined}
        aria-label={ariaLabel}
        aria-labelledby={ariaLabelledBy}
        aria-describedby={ariaDescribedBy}
        aria-invalid={invalid || undefined}
        aria-required={required || undefined}
        disabled={disabled}
        style={style}
        onClick={() => (open ? close() : openList())}
        onKeyDown={onKey}
        className={cn(fieldBase, 'flex h-8 cursor-pointer items-center gap-2 pl-3 pr-2 text-left', open && 'border-accent ring-3 ring-accent-soft', className)}
      >
        <span className={cn('min-w-0 flex-1 truncate', !selected && 'text-fg-faint')}>{selected?.label ?? 'Select…'}</span>
        <ChevronDown aria-hidden className={cn('size-3.5 shrink-0 text-fg-muted transition-transform duration-150', open && 'rotate-180')} />
      </button>
      {name && <input type="hidden" name={name} value={current} />}
      {open && createPortal(
        <ul
          ref={listRef}
          data-floating
          id={listId}
          role="listbox"
          tabIndex={-1}
          aria-label={ariaLabel}
          aria-labelledby={ariaLabelledBy}
          onKeyDown={onKey}
          onMouseDown={e => e.preventDefault()}
          style={{ top: pos?.top ?? -9999, left: pos?.left ?? -9999, width: pos?.width, maxHeight: pos?.maxH ?? MAX_H }}
          className="fixed z-[95] overflow-y-auto rounded-overlay border border-line bg-surface-raised p-1.5 shadow-lg animate-scale-in"
        >
          {options.map((o, i) => {
            const isSel = o.value === current
            return (
              <li
                key={`${o.value}:${i}`}
                id={`${listId}-${i}`}
                role="option"
                aria-selected={isSel}
                aria-disabled={o.disabled || undefined}
                onMouseEnter={() => { if (!o.disabled) setActive(i) }}
                onClick={() => pick(i)}
                className={cn(
                  'flex min-h-8 cursor-pointer items-center gap-2 rounded-control px-2.5 py-1.5 text-sm transition-colors',
                  o.disabled && 'cursor-not-allowed opacity-40',
                  isSel ? 'bg-accent-soft font-medium text-fg' : 'text-fg-secondary',
                  i === active && !isSel && 'bg-hover text-fg',
                  i === active && isSel && 'ring-1 ring-accent-line',
                )}
              >
                <span className="min-w-0 flex-1 truncate">{o.label}</span>
                {isSel && <Check aria-hidden className="size-4 shrink-0 text-accent" />}
              </li>
            )
          })}
        </ul>,
        document.body,
      )}
    </>
  )
}

export default Select
