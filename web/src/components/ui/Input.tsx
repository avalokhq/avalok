import { forwardRef, useRef, useState } from 'react'
import { Eye, EyeOff, Search, X } from 'lucide-react'
import { cn } from '../../lib/cn'
import Kbd from './Kbd'
import { fieldBase } from './fieldStyles'
import { useSuggestions } from './Suggestions'

// Styled listbox with the native <select> API; see Select.tsx.
export { Select } from './Select'

interface InputProps extends Omit<React.InputHTMLAttributes<HTMLInputElement>, 'size'> {
  invalid?: boolean
  /** `md` 32px matches Button md (default); `lg` 36px for auth and hero forms. */
  size?: 'md' | 'lg'
  /** Autocomplete values, shown in a themed list under the field (never use a native datalist). */
  suggestions?: string[]
}

const Input = forwardRef<HTMLInputElement, InputProps>(function Input({ className, invalid, size = 'md', suggestions, ...props }, ref) {
  const field = (
    <input
      ref={ref}
      aria-invalid={invalid || undefined}
      className={cn(fieldBase, size === 'lg' ? 'h-9' : 'h-8', 'px-3', className)}
      {...props}
    />
  )
  if (!suggestions) return field
  return <SuggestField ref={ref} {...props} className={cn(fieldBase, size === 'lg' ? 'h-9' : 'h-8', 'px-3', className)} invalid={invalid} suggestions={suggestions} />
})

/** An input with themed suggestions. Picking one calls onChange with e.target.value, like typing. */
const SuggestField = forwardRef<HTMLInputElement, Omit<InputProps, 'size'> & { suggestions: string[] }>(function SuggestField(
  { suggestions, invalid, onChange, onKeyDown, onFocus, onBlur, value, name, id, ...props },
  ref,
) {
  const inner = useRef<HTMLInputElement | null>(null)
  const suggest = useSuggestions({
    options: suggestions,
    query: String(value ?? ''),
    anchorRef: inner,
    label: props['aria-label'] ? `${props['aria-label']} suggestions` : 'Suggestions',
    onPick: v => {
      const target = { value: v, name: name ?? '', id: id ?? '' }
      onChange?.({ target, currentTarget: target } as unknown as React.ChangeEvent<HTMLInputElement>)
    },
  })
  return (
    <>
      <input
        ref={el => {
          inner.current = el
          if (typeof ref === 'function') ref(el)
          else if (ref) ref.current = el
        }}
        aria-invalid={invalid || undefined}
        {...props}
        {...suggest.inputProps}
        id={id}
        name={name}
        value={value}
        onChange={onChange}
        onKeyDown={e => { if (!suggest.onKeyDown(e)) onKeyDown?.(e) }}
        onFocus={e => { suggest.inputProps.onFocus(); onFocus?.(e) }}
        onBlur={e => { suggest.inputProps.onBlur(); onBlur?.(e) }}
      />
      {suggest.popup}
    </>
  )
})
export default Input

interface TextareaProps extends React.TextareaHTMLAttributes<HTMLTextAreaElement> {
  invalid?: boolean
}

export function Textarea({ className, invalid, ...props }: TextareaProps) {
  return <textarea aria-invalid={invalid || undefined} className={cn(fieldBase, 'min-h-20 resize-y px-3 py-2', className)} {...props} />
}

interface InputGroupProps extends InputProps {
  leading?: React.ReactNode
  trailing?: React.ReactNode
  wrapperClassName?: string
}

/** Input with leading/trailing adornments (icons, units, buttons). */
export const InputGroup = forwardRef<HTMLInputElement, InputGroupProps>(function InputGroup(
  { leading, trailing, className, wrapperClassName, ...props },
  ref,
) {
  return (
    <div className={cn('relative flex items-center', wrapperClassName)}>
      {leading && (
        <span className="pointer-events-none absolute left-2.5 flex items-center text-fg-muted [&_svg]:size-4">{leading}</span>
      )}
      <Input ref={ref} className={cn(leading && 'pl-8', trailing && 'pr-9', className)} {...props} />
      {trailing && <span className="absolute right-1.5 flex items-center gap-1 text-fg-muted [&_svg]:size-4">{trailing}</span>}
    </div>
  )
})

/** Password field with a show/hide toggle. */
export const PasswordInput = forwardRef<HTMLInputElement, Omit<InputGroupProps, 'type' | 'trailing'>>(function PasswordInput(props, ref) {
  const [visible, setVisible] = useState(false)
  return (
    <InputGroup
      ref={ref}
      type={visible ? 'text' : 'password'}
      trailing={
        <button
          type="button"
          aria-label={visible ? 'Hide password' : 'Show password'}
          aria-pressed={visible}
          onClick={() => setVisible(v => !v)}
          className="flex size-6 cursor-pointer items-center justify-center rounded-control text-fg-muted transition-colors hover:bg-hover hover:text-fg [&_svg]:size-3.5"
        >
          {visible ? <EyeOff /> : <Eye />}
        </button>
      }
      {...props}
    />
  )
})

interface SearchInputProps extends Omit<InputProps, 'onChange' | 'value'> {
  value: string
  onChange: (value: string) => void
  /** Keyboard hint shown when empty, e.g. "⌘K" or "/". */
  shortcut?: string
  wrapperClassName?: string
}

export const SearchInput = forwardRef<HTMLInputElement, SearchInputProps>(function SearchInput(
  { value, onChange, shortcut, placeholder = 'Search…', wrapperClassName, ...props },
  ref,
) {
  return (
    <InputGroup
      ref={ref}
      type="search"
      value={value}
      placeholder={placeholder}
      onChange={e => onChange(e.target.value)}
      onKeyDown={e => { if (e.key === 'Escape' && value) { e.stopPropagation(); onChange('') } }}
      leading={<Search />}
      wrapperClassName={wrapperClassName}
      className="[&::-webkit-search-cancel-button]:appearance-none"
      trailing={
        value ? (
          <button
            type="button"
            aria-label="Clear search"
            onClick={() => onChange('')}
            className="flex size-6 cursor-pointer items-center justify-center rounded-control text-fg-muted transition-colors hover:bg-hover hover:text-fg [&_svg]:size-3.5"
          >
            <X />
          </button>
        ) : shortcut ? <Kbd className="mr-0.5">{shortcut}</Kbd> : undefined
      }
      {...props}
    />
  )
})
