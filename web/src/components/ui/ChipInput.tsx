import { useId, useState } from 'react'
import { X } from 'lucide-react'
import { cn } from '../../lib/cn'

interface ChipInputProps {
  values: string[]
  onChange: (values: string[]) => void
  placeholder?: string
  /** Autocomplete suggestions (rendered through a native datalist). */
  suggestions?: string[]
  invalid?: boolean
  id?: string
  className?: string
  'aria-label'?: string
}

/**
 * Free-form list of strings as removable chips: IdP groups, scopes, label values.
 * Enter, comma or Tab commits; Backspace on an empty input removes the last chip; pasting a
 * comma- or newline-separated list adds every item.
 */
export default function ChipInput({ values, onChange, placeholder = 'Type and press Enter', suggestions, invalid, id, className, ...rest }: ChipInputProps) {
  const [draft, setDraft] = useState('')
  const listId = useId()

  function add(raw: string) {
    const items = raw.split(/[,\n]/).map(s => s.trim()).filter(Boolean)
    const next = [...values]
    for (const it of items) if (!next.includes(it)) next.push(it)
    if (next.length !== values.length) onChange(next)
    setDraft('')
  }

  function onKeyDown(e: React.KeyboardEvent<HTMLInputElement>) {
    if ((e.key === 'Enter' || e.key === ',' || (e.key === 'Tab' && draft.trim())) && draft.trim()) {
      e.preventDefault()
      add(draft)
    } else if (e.key === 'Backspace' && !draft && values.length > 0) {
      onChange(values.slice(0, -1))
    }
  }

  return (
    <div
      className={cn(
        'flex min-h-8 w-full flex-wrap items-center gap-1 rounded-control border bg-surface-sunken px-1.5 py-1 transition-[border-color,box-shadow] duration-150',
        'focus-within:border-accent focus-within:ring-3 focus-within:ring-accent-soft hover:border-line-strong',
        invalid ? 'border-danger' : 'border-line',
        className,
      )}
    >
      {values.map(v => (
        <span key={v} className="inline-flex h-5 items-center gap-0.5 rounded-control border border-line bg-surface pl-1.5 text-xs text-fg">
          <span className="max-w-60 truncate">{v}</span>
          <button
            type="button"
            aria-label={`Remove ${v}`}
            onClick={() => onChange(values.filter(x => x !== v))}
            className="flex size-4 cursor-pointer items-center justify-center rounded-control text-fg-muted transition-colors hover:bg-hover hover:text-fg"
          >
            <X className="size-3" />
          </button>
        </span>
      ))}
      <input
        id={id}
        aria-label={rest['aria-label']}
        aria-invalid={invalid || undefined}
        value={draft}
        list={suggestions?.length ? listId : undefined}
        placeholder={values.length === 0 ? placeholder : undefined}
        onChange={e => setDraft(e.target.value)}
        onKeyDown={onKeyDown}
        onBlur={() => { if (draft.trim()) add(draft) }}
        onPaste={e => {
          const text = e.clipboardData.getData('text')
          if (/[,\n]/.test(text)) { e.preventDefault(); add(text) }
        }}
        className="h-6 min-w-24 flex-1 bg-transparent px-1 text-sm text-fg outline-none placeholder:text-fg-faint"
      />
      {suggestions && suggestions.length > 0 && (
        <datalist id={listId}>
          {suggestions.filter(s => !values.includes(s)).map(s => <option key={s} value={s} />)}
        </datalist>
      )}
    </div>
  )
}
