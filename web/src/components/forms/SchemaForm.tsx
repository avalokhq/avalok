import { useId, useState } from 'react'
import { ChevronRight, Lock } from 'lucide-react'
import type { Field } from '../../lib/types'
import { isSecretField, isVisible } from '../../lib/schema'
import { cn } from '../../lib/cn'
import FormField from '../ui/FormField'
import Input, { PasswordInput, Select, Textarea } from '../ui/Input'
import Toggle from '../ui/Toggle'
import ChipInput from '../ui/ChipInput'

interface SchemaFormProps {
  fields: Field[]
  values: Record<string, unknown>
  onChange: (values: Record<string, unknown>) => void
  /** Write-only secret values typed in this session. */
  secrets: Record<string, string>
  onSecretsChange: (secrets: Record<string, string>) => void
  /** Secret keys already stored on the server (editing): blank keeps them. */
  storedSecrets?: string[]
  errors?: Record<string, string>
  disabled?: boolean
}

/**
 * Renders a connector-declared field list (text/password/textarea/select/bool/number/list).
 * Honors `show_if`, puts `advanced` fields behind a disclosure, and shows `help` under each field.
 * Secret values are kept apart so they can be sent in `secret: {}` and never echoed back.
 */
export default function SchemaForm({ fields, values, onChange, secrets, onSecretsChange, storedSecrets = [], errors = {}, disabled }: SchemaFormProps) {
  const visible = fields.filter(f => isVisible(f, values))
  const basic = visible.filter(f => !f.advanced)
  const advanced = visible.filter(f => f.advanced)
  // Open the advanced section when it holds an error, so the highlighted field isn't hidden.
  const advancedHasError = advanced.some(f => errors[f.key])
  const [showAdvanced, setShowAdvanced] = useState(false)
  const advancedOpen = showAdvanced || advancedHasError
  const panelId = useId()

  const render = (f: Field) => (
    <SchemaField
      key={f.key}
      field={f}
      value={isSecretField(f) ? secrets[f.key] ?? '' : values[f.key]}
      stored={storedSecrets.includes(f.key)}
      error={errors[f.key]}
      disabled={disabled}
      onChange={v => {
        if (isSecretField(f)) onSecretsChange({ ...secrets, [f.key]: String(v ?? '') })
        else onChange({ ...values, [f.key]: v })
      }}
    />
  )

  return (
    <div className="flex flex-col gap-4">
      {basic.map(render)}
      {advanced.length > 0 && (
        <div className="rounded-card border border-line">
          <button
            type="button"
            aria-expanded={advancedOpen}
            aria-controls={panelId}
            onClick={() => setShowAdvanced(o => !o)}
            className="flex w-full cursor-pointer items-center gap-2 rounded-card px-3 py-2 text-left text-sm font-medium text-fg-secondary transition-colors hover:bg-hover"
          >
            <ChevronRight aria-hidden className={cn('size-4 text-fg-muted transition-transform duration-150', advancedOpen && 'rotate-90')} />
            Advanced settings
            <span className="text-xs font-normal text-fg-muted">({advanced.length})</span>
          </button>
          {advancedOpen && (
            <div id={panelId} className="flex flex-col gap-4 border-t border-line px-3 py-3">
              {advanced.map(render)}
            </div>
          )}
        </div>
      )}
    </div>
  )
}

interface SchemaFieldProps {
  field: Field
  value: unknown
  stored: boolean
  error?: string
  disabled?: boolean
  onChange: (v: unknown) => void
}

function SchemaField({ field: f, value, stored, error, disabled, onChange }: SchemaFieldProps) {
  const id = useId()
  const secret = isSecretField(f)
  const selected = f.type === 'select' ? f.options?.find(o => o.value === String(value ?? '')) : undefined
  const help = secret ? (
    <span className="flex items-start gap-1">
      <Lock aria-hidden className="mt-0.5 size-3 shrink-0" />
      <span>
        {stored ? 'Stored encrypted. Leave blank to keep the current value.' : 'Stored encrypted and never shown again.'}
        {f.help && <> {f.help}</>}
      </span>
    </span>
  ) : selected?.help ? <>{f.help && <>{f.help} </>}{selected.help}</> : f.help

  if (f.type === 'bool') {
    return (
      <div>
        <div className="flex items-center justify-between gap-4">
          <label htmlFor={id} className="text-sm font-medium text-fg">{f.label}</label>
          <Toggle id={id} checked={!!value} onChange={onChange} disabled={disabled} />
        </div>
        {(error || help) && <p className={cn('mt-1 text-xs', error ? 'text-danger' : 'text-fg-muted')}>{error || help}</p>}
      </div>
    )
  }

  let control: React.ReactNode
  switch (f.type) {
    case 'password':
      control = <PasswordInput id={id} value={String(value ?? '')} placeholder={stored ? '••••••••  (unchanged)' : f.placeholder} invalid={!!error} disabled={disabled} autoComplete="new-password" onChange={e => onChange(e.target.value)} />
      break
    case 'textarea':
      control = <Textarea id={id} value={String(value ?? '')} placeholder={secret && stored ? '(unchanged)' : f.placeholder} invalid={!!error} disabled={disabled} rows={5} className="font-mono text-xs" spellCheck={false} onChange={e => onChange(e.target.value)} />
      break
    case 'select':
      control = (
        <Select id={id} value={String(value ?? '')} invalid={!!error} disabled={disabled} onChange={e => onChange(e.target.value)}>
          {!f.required && <option value="">—</option>}
          {f.required && value === undefined && <option value="" disabled>Choose…</option>}
          {f.options?.map(o => <option key={o.value} value={o.value}>{o.label}</option>)}
        </Select>
      )
      break
    case 'number':
      control = <Input id={id} type="number" value={value === undefined || value === null ? '' : String(value)} placeholder={f.placeholder} invalid={!!error} disabled={disabled} onChange={e => onChange(e.target.value === '' ? undefined : Number(e.target.value))} />
      break
    case 'list':
      control = <ChipInput id={id} values={Array.isArray(value) ? value.map(String) : []} placeholder={f.placeholder ?? 'Type and press Enter'} invalid={!!error} onChange={onChange} />
      break
    default:
      control = secret
        ? <PasswordInput id={id} value={String(value ?? '')} placeholder={stored ? '••••••••  (unchanged)' : f.placeholder} invalid={!!error} disabled={disabled} autoComplete="new-password" onChange={e => onChange(e.target.value)} />
        : <Input id={id} value={String(value ?? '')} placeholder={f.placeholder} invalid={!!error} disabled={disabled} onChange={e => onChange(e.target.value)} />
  }

  return (
    <FormField label={f.label} required={f.required && !(secret && stored)} htmlFor={id} help={help} error={error}>
      {control}
    </FormField>
  )
}
