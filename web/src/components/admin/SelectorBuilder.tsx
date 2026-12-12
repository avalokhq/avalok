import { useId } from 'react'
import { AlertTriangle, Plus, Target, X } from 'lucide-react'
import { cn } from '../../lib/cn'
import { formatCount } from '../../lib/format'
import { ErrorAlert } from '../forms/QueryState'
import Alert from '../ui/Alert'
import Button from '../ui/Button'
import ChipInput from '../ui/ChipInput'
import IconButton from '../ui/IconButton'
import Input, { Select } from '../ui/Input'
import { SpinnerIcon } from '../ui/Spinner'
import { draftProblems, fromDraft, isSelectorEmpty, needsValues, OPERATORS, uid, type ExprRow, type LabelRow, type Operator, type SelectorDraft } from './selector'
import { useAccessPreview } from './useAccessPreview'

interface Props {
  value: SelectorDraft
  onChange: (next: SelectorDraft) => void
  /** Known label keys and their values, from api.labels(). */
  labelKeys: Record<string, string[]>
  /** Prefix for accessible names when several builders are on one page. */
  name?: string
}

function Datalist({ id, options }: { id: string; options: string[] }) {
  if (options.length === 0) return null
  return <datalist id={id}>{options.map(o => <option key={o} value={o} />)}</datalist>
}

function KeyInput({ value, onChange, keys, label }: { value: string; onChange: (v: string) => void; keys: string[]; label: string }) {
  const listId = useId()
  return (
    <>
      <Input value={value} onChange={e => onChange(e.target.value)} placeholder="label key, e.g. env" list={listId} aria-label={label} className="font-mono text-xs" />
      <Datalist id={listId} options={keys} />
    </>
  )
}

function LabelRowEditor({ row, keys, values, onChange, onRemove, name }: {
  row: LabelRow; keys: string[]; values: string[]; onChange: (r: LabelRow) => void; onRemove: () => void; name: string
}) {
  const valueList = useId()
  return (
    <div className="grid grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)_auto] items-center gap-2">
      <KeyInput value={row.key} onChange={key => onChange({ ...row, key })} keys={keys} label={`${name} label key`} />
      <span aria-hidden className="font-mono text-xs text-fg-muted">=</span>
      <Input value={row.value} onChange={e => onChange({ ...row, value: e.target.value })} placeholder="value" list={valueList} aria-label={`${name} label value`} className="font-mono text-xs" />
      <Datalist id={valueList} options={values} />
      <IconButton label="Remove condition" variant="danger" onClick={onRemove}><X className="size-4" /></IconButton>
    </div>
  )
}

function ExprRowEditor({ row, keys, values, onChange, onRemove, name }: {
  row: ExprRow; keys: string[]; values: string[]; onChange: (r: ExprRow) => void; onRemove: () => void; name: string
}) {
  const op = OPERATORS.find(o => o.value === row.operator)
  return (
    <div className="flex flex-col gap-1">
      <div className="grid grid-cols-[minmax(0,1fr)_10rem_minmax(0,1.4fr)_auto] items-start gap-2">
        <KeyInput value={row.key} onChange={key => onChange({ ...row, key })} keys={keys} label={`${name} expression key`} />
        <Select value={row.operator} onChange={e => onChange({ ...row, operator: e.target.value as Operator })} aria-label={`${name} operator`}>
          {OPERATORS.map(o => <option key={o.value} value={o.value}>{o.label}</option>)}
        </Select>
        {needsValues(row.operator) ? (
          <ChipInput
            values={row.values}
            onChange={v => onChange({ ...row, values: v })}
            suggestions={row.operator === 'Glob' ? undefined : values}
            placeholder={row.operator === 'Glob' ? 'pattern, e.g. pay-*' : 'values, Enter to add'}
            aria-label={`${name} values`}
            invalid={!!row.key.trim() && row.values.length === 0}
          />
        ) : (
          <div className="flex h-8 items-center text-xs text-fg-muted">No values needed</div>
        )}
        <IconButton label="Remove condition" variant="danger" onClick={onRemove}><X className="size-4" /></IconButton>
      </div>
      {op && row.operator !== 'In' && <p className="text-xs text-fg-muted">{op.help}</p>}
    </div>
  )
}

/** Live "matches N sources" line for a selector. */
export function SelectorPreview({ draft }: { draft: SelectorDraft }) {
  const selector = fromDraft(draft)
  const { data, error, loading } = useAccessPreview(selector)
  const empty = isSelectorEmpty(selector)

  return (
    <div className="flex flex-col gap-2">
      {empty && (
        <Alert tone="warning" title="Matches every source">
          With no conditions this policy applies to every source, including ones added later.
        </Alert>
      )}
      {error ? (
        <ErrorAlert error={error} title="Couldn't preview this selector" />
      ) : (
        <div className={cn('rounded-control border border-line bg-surface-sunken px-3 py-2 transition-opacity duration-150', loading && data && 'opacity-60')} aria-live="polite">
          <div className="flex items-center gap-2 text-sm">
            {loading ? <SpinnerIcon /> : <Target aria-hidden className="size-4 text-accent" />}
            {data ? (
              <span className="text-fg">
                Matches <span className="font-semibold tabular-nums">{formatCount(data.count)}</span> {data.count === 1 ? 'source' : 'sources'}
              </span>
            ) : (
              <span className="text-fg-muted">Checking which sources match…</span>
            )}
          </div>
          {data && data.sample.length > 0 && (
            <div className="mt-2 flex flex-wrap gap-1">
              {data.sample.slice(0, 8).map(s => (
                <span key={s.id} className="inline-flex h-5 max-w-56 items-center truncate rounded-control border border-line bg-surface px-1.5 font-mono text-2xs text-fg-secondary" title={s.name}>
                  {s.name}
                </span>
              ))}
              {data.count > Math.min(8, data.sample.length) && (
                <span className="self-center text-2xs text-fg-muted">+{formatCount(data.count - Math.min(8, data.sample.length))} more</span>
              )}
            </div>
          )}
          {data && data.count === 0 && !empty && (
            <p className="mt-1 text-xs text-fg-muted">No source has these labels yet. The policy applies as soon as one does.</p>
          )}
        </div>
      )}
    </div>
  )
}

/**
 * Label selector editor: exact `key = value` rows (match_labels) plus expressions
 * (In / NotIn / Glob / Exists / DoesNotExist), with key/value autocomplete and a live preview.
 * Conditions are ANDed.
 */
export default function SelectorBuilder({ value, onChange, labelKeys, name = 'Policy' }: Props) {
  const keys = Object.keys(labelKeys).sort()
  const valuesFor = (k: string) => labelKeys[k.trim()] ?? []
  const problems = draftProblems(value)

  const setLabel = (r: LabelRow) => onChange({ ...value, labels: value.labels.map(x => (x.uid === r.uid ? r : x)) })
  const setExpr = (r: ExprRow) => onChange({ ...value, exprs: value.exprs.map(x => (x.uid === r.uid ? r : x)) })

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-col gap-2">
        <div className="text-xs font-medium text-fg-secondary">Sources whose labels…</div>
        {value.labels.length === 0 && value.exprs.length === 0 && (
          <p className="text-xs text-fg-muted">No conditions yet. Add one to limit which sources this policy covers.</p>
        )}
        {value.labels.map(r => (
          <LabelRowEditor
            key={r.uid}
            row={r}
            keys={keys}
            values={valuesFor(r.key)}
            name={name}
            onChange={setLabel}
            onRemove={() => onChange({ ...value, labels: value.labels.filter(x => x.uid !== r.uid) })}
          />
        ))}
        {value.exprs.map(r => (
          <ExprRowEditor
            key={r.uid}
            row={r}
            keys={keys}
            values={valuesFor(r.key)}
            name={name}
            onChange={setExpr}
            onRemove={() => onChange({ ...value, exprs: value.exprs.filter(x => x.uid !== r.uid) })}
          />
        ))}
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="ghost" size="sm" leftIcon={<Plus className="size-4" />} onClick={() => onChange({ ...value, labels: [...value.labels, { uid: uid(), key: '', value: '' }] })}>
            Label equals
          </Button>
          <Button variant="ghost" size="sm" leftIcon={<Plus className="size-4" />} onClick={() => onChange({ ...value, exprs: [...value.exprs, { uid: uid(), key: '', operator: 'In', values: [] }] })}>
            Expression
          </Button>
          <span className="text-xs text-fg-muted">All conditions must match.</span>
        </div>
        {problems.length > 0 && (
          <ul className="flex flex-col gap-0.5">
            {problems.map(p => (
              <li key={p} className="flex items-center gap-1.5 text-xs text-warning"><AlertTriangle aria-hidden className="size-3.5" />{p}</li>
            ))}
          </ul>
        )}
      </div>
      <SelectorPreview draft={value} />
    </div>
  )
}
