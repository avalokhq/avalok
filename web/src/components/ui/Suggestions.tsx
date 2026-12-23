import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { cn } from '../../lib/cn'

const GAP = 4
const MAX_H = 264
const MAX_ITEMS = 100

interface Options {
  /** Everything that may be suggested. */
  options: string[]
  /** What's typed so far; suggestions containing it are shown, those starting with it first. */
  query: string
  /** The element the list lines up under (the field, not just the inner input). */
  anchorRef: React.RefObject<HTMLElement | null>
  onPick: (value: string) => void
  /** Accessible name of the list. */
  label?: string
}

/**
 * Themed autocomplete for a text field, instead of a native `<datalist>` (which the browser
 * draws in its own colors and font). Spread `inputProps` on the input, call `onKeyDown` first in
 * its key handler (it returns true when it used the key), and render `popup`.
 * Nothing is highlighted until an arrow key is used, so Enter still submits what was typed.
 */
export function useSuggestions({ options, query, anchorRef, onPick, label }: Options) {
  const [open, setOpen] = useState(false)
  const [active, setActive] = useState(-1)
  const [pos, setPos] = useState<{ top: number; left: number; width: number; maxH: number } | null>(null)
  const listRef = useRef<HTMLUListElement>(null)
  const listId = useId()

  const items = useMemo(() => {
    const q = query.trim().toLowerCase()
    const seen = new Set<string>()
    const starts: string[] = []
    const contains: string[] = []
    for (const o of options) {
      if (seen.has(o)) continue
      seen.add(o)
      const l = o.toLowerCase()
      if (q && l === q) continue // already typed
      if (!q || l.startsWith(q)) starts.push(o)
      else if (l.includes(q)) contains.push(o)
    }
    return [...starts, ...contains].slice(0, MAX_ITEMS)
  }, [options, query])

  const shown = open && items.length > 0

  // A new query starts without a highlighted item.
  const [lastQuery, setLastQuery] = useState(query)
  if (query !== lastQuery) {
    setLastQuery(query)
    setActive(-1)
  }

  useLayoutEffect(() => {
    if (!shown) return
    const r = anchorRef.current?.getBoundingClientRect()
    if (!r) return
    const listH = Math.min(MAX_H, listRef.current?.scrollHeight ?? MAX_H)
    const below = window.innerHeight - r.bottom - GAP - 8
    const above = r.top - GAP - 8
    const up = below < Math.min(listH, 160) && above > below
    const maxH = Math.max(120, Math.min(MAX_H, up ? above : below))
    const h = Math.min(listH, maxH)
    const width = Math.max(r.width, 160)
    setPos({ top: up ? r.top - GAP - h : r.bottom + GAP, left: Math.max(8, Math.min(r.left, window.innerWidth - width - 8)), width, maxH })
  }, [shown, items.length, anchorRef])

  useEffect(() => {
    if (!shown) return
    const onScroll = (e: Event) => { if (!listRef.current?.contains(e.target as Node)) setOpen(false) }
    window.addEventListener('scroll', onScroll, true)
    window.addEventListener('resize', onScroll)
    return () => {
      window.removeEventListener('scroll', onScroll, true)
      window.removeEventListener('resize', onScroll)
    }
  }, [shown])

  useEffect(() => {
    if (shown && active >= 0) listRef.current?.children[active]?.scrollIntoView({ block: 'nearest' })
  }, [shown, active])

  function pick(i: number) {
    const v = items[i]
    if (v === undefined) return
    setOpen(false)
    setActive(-1)
    onPick(v)
  }

  /** Handles the key when the list uses it; returns true then (the caller should stop). */
  function onKeyDown(e: React.KeyboardEvent): boolean {
    switch (e.key) {
      case 'ArrowDown':
      case 'ArrowUp': {
        if (items.length === 0) return false
        e.preventDefault()
        if (!shown) { setOpen(true); setActive(e.key === 'ArrowDown' ? 0 : items.length - 1); return true }
        const d = e.key === 'ArrowDown' ? 1 : -1
        setActive(a => (a < 0 ? (d > 0 ? 0 : items.length - 1) : (a + d + items.length) % items.length))
        return true
      }
      case 'Enter':
      case 'Tab':
        if (shown && active >= 0) { e.preventDefault(); pick(active); return true }
        if (e.key === 'Tab') setOpen(false)
        return false
      case 'Escape':
        // Only close the list, not a Modal or Popover around it.
        if (shown) { e.preventDefault(); e.stopPropagation(); setOpen(false); return true }
        return false
      default:
        return false
    }
  }

  const inputProps = {
    role: 'combobox' as const,
    'aria-autocomplete': 'list' as const,
    'aria-expanded': shown,
    'aria-controls': shown ? listId : undefined,
    'aria-activedescendant': shown && active >= 0 ? `${listId}-${active}` : undefined,
    autoComplete: 'off',
    onFocus: () => setOpen(true),
    onBlur: () => setOpen(false),
    onInput: () => setOpen(true),
  }

  const popup = shown ? createPortal(
    <ul
      ref={listRef}
      data-floating
      id={listId}
      role="listbox"
      aria-label={label}
      onMouseDown={e => e.preventDefault()} // keep focus in the field
      style={{ top: pos?.top ?? -9999, left: pos?.left ?? -9999, width: pos?.width, maxHeight: pos?.maxH ?? MAX_H }}
      className="fixed z-[95] overflow-y-auto rounded-overlay border border-line bg-surface-raised p-1.5 shadow-lg animate-scale-in"
    >
      {items.map((o, i) => (
        <li
          key={o}
          id={`${listId}-${i}`}
          role="option"
          aria-selected={i === active}
          onMouseEnter={() => setActive(i)}
          onClick={() => pick(i)}
          className={cn(
            'flex min-h-8 cursor-pointer items-center rounded-control px-2.5 py-1.5 text-sm text-fg-secondary transition-colors',
            i === active && 'bg-hover text-fg',
          )}
        >
          <span className="min-w-0 flex-1 truncate">{o}</span>
        </li>
      ))}
    </ul>,
    document.body,
  ) : null

  return { inputProps, onKeyDown, popup }
}
