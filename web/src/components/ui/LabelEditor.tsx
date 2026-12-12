import { useId, useState } from 'react'
import { Plus, X } from 'lucide-react'
import { cn } from '../../lib/cn'
import Input from './Input'
import Button from './Button'
import IconButton from './IconButton'

type Row = { k: string; v: string }

interface LabelEditorProps {
  value: Record<string, string>
  onChange: (labels: Record<string, string>) => void
  /** Known keys → known values, for autocomplete (GET /labels). */
  known?: Record<string, string[]>
  addLabel?: string
  className?: string
}

function toRows(v: Record<string, string>): Row[] {
  return Object.entries(v).map(([k, val]) => ({ k, v: val }))
}

function toLabels(rows: Row[]): Record<string, string> {
  const out: Record<string, string> = {}
  for (const r of rows) if (r.k.trim()) out[r.k.trim()] = r.v.trim()
  return out
}

/** Editable key = value rows (labels on services, sources, agents, enrollment tokens). */
export default function LabelEditor({ value, onChange, known, addLabel = 'Add label', className }: LabelEditorProps) {
  // Rows are local so a half-typed key (or duplicate) doesn't vanish while editing.
  const [rows, setRows] = useState<Row[]>(() => toRows(value))
  const keysId = useId()
  const valuesId = useId()

  function update(next: Row[]) {
    setRows(next)
    onChange(toLabels(next))
  }

  const keys = Object.keys(known ?? {})
  const dupes = new Set(rows.map(r => r.k.trim()).filter((k, i, a) => k && a.indexOf(k) !== i))

  return (
    <div className={cn('flex flex-col gap-1.5', className)}>
      {rows.map((r, i) => (
        <div key={i} className="flex items-center gap-1.5">
          <Input
            aria-label={`Label ${i + 1} key`}
            placeholder="key"
            value={r.k}
            list={keys.length ? keysId : undefined}
            invalid={dupes.has(r.k.trim())}
            onChange={e => update(rows.map((x, j) => (j === i ? { ...x, k: e.target.value } : x)))}
            className="font-mono text-xs"
          />
          <span aria-hidden className="text-fg-faint">=</span>
          <Input
            aria-label={`Label ${i + 1} value`}
            placeholder="value"
            value={r.v}
            list={known?.[r.k] ? `${valuesId}-${i}` : undefined}
            onChange={e => update(rows.map((x, j) => (j === i ? { ...x, v: e.target.value } : x)))}
            className="font-mono text-xs"
          />
          {known?.[r.k] && (
            <datalist id={`${valuesId}-${i}`}>
              {known[r.k].map(v => <option key={v} value={v} />)}
            </datalist>
          )}
          <IconButton label="Remove label" variant="danger" onClick={() => update(rows.filter((_, j) => j !== i))}>
            <X className="size-3.5" />
          </IconButton>
        </div>
      ))}
      {dupes.size > 0 && <p className="text-xs text-danger">Each key can only appear once.</p>}
      <div>
        <Button variant="ghost" size="sm" leftIcon={<Plus />} onClick={() => setRows([...rows, { k: '', v: '' }])}>
          {addLabel}
        </Button>
      </div>
      {keys.length > 0 && (
        <datalist id={keysId}>
          {keys.map(k => <option key={k} value={k} />)}
        </datalist>
      )}
    </div>
  )
}
