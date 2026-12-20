import { useState } from 'react'
import { Braces, Columns3 } from 'lucide-react'
import Popover from '../ui/Popover'
import Button from '../ui/Button'
import Checkbox from '../ui/Checkbox'
import Toggle from '../ui/Toggle'
import { Select, SearchInput } from '../ui/Input'
import type { SourceJsonStats } from '../../lib/jsonLog'
import type { TailPrefs } from '../../lib/tailParams'

export interface JsonSourceView {
  id: string
  name: string
  stats: SourceJsonStats
  /** Column view on. */
  on: boolean
  /** Fields shown as columns (automatic or chosen). */
  fields: string[]
  /** No saved choice: the fields were picked automatically. */
  auto: boolean
}

interface Props {
  sources: JsonSourceView[]
  prefs: TailPrefs
  onPrefsChange: (p: Partial<TailPrefs>) => void
  onSetOn: (src: string, on: boolean) => void
  onSetFields: (src: string, fields: string[] | undefined) => void
}

/** Toolbar "Columns" button: per JSON source, turn the column view on and pick which fields become columns. */
export default function JsonColumnsButton({ sources, prefs, onPrefsChange, onSetOn, onSetFields }: Props) {
  const count = new Set(sources.filter(s => s.on).flatMap(s => s.fields)).size
  const anyOn = sources.some(s => s.on)
  return (
    <Popover
      label="JSON columns"
      width={360}
      align="end"
      trigger={({ open, toggle }) => (
        <Button
          variant={open || anyOn ? 'secondary' : 'ghost'}
          leftIcon={<Columns3 />}
          onClick={toggle}
          aria-expanded={open}
          className="h-9"
        >
          Columns{anyOn && count > 0 && <span className="tabular-nums text-fg-muted"> {count}</span>}
        </Button>
      )}
    >
      {() => <Panel sources={sources} prefs={prefs} onPrefsChange={onPrefsChange} onSetOn={onSetOn} onSetFields={onSetFields} />}
    </Popover>
  )
}

function Panel({ sources, prefs, onPrefsChange, onSetOn, onSetFields }: Props) {
  const [srcId, setSrcId] = useState(sources[0]?.id)
  const [q, setQ] = useState('')
  const src = sources.find(s => s.id === srcId) ?? sources[0]
  if (!src) return null
  const needle = q.trim().toLowerCase()
  const fields = src.stats.fields.filter(f => !needle || f.key.toLowerCase().includes(needle))
  const chosen = new Set(src.fields)
  const toggle = (key: string, on: boolean) =>
    onSetFields(src.id, on ? [...src.fields, key] : src.fields.filter(k => k !== key))

  return (
    <div className="flex max-h-[70vh] flex-col">
      <div className="space-y-3 border-b border-line p-3">
        {sources.length > 1 && (
          <Select value={src.id} onChange={e => setSrcId(e.target.value)} aria-label="Source">
            {sources.map(s => <option key={s.id} value={s.id}>{s.name}</option>)}
          </Select>
        )}
        <label className="flex items-center justify-between gap-3">
          <span className="min-w-0">
            <span className="flex items-center gap-1.5 text-sm font-medium text-fg"><Braces className="size-3.5 text-fg-muted" /> Show as columns</span>
            <span className="block text-2xs text-fg-muted">
              {Math.round((src.stats.json / src.stats.lines) * 100)}% of recent lines from {sources.length > 1 ? 'this source' : src.name} are JSON
            </span>
          </span>
          <Toggle checked={src.on} onChange={on => onSetOn(src.id, on)} label="Show as columns" />
        </label>
      </div>

      {src.on && (
        <>
          <div className="flex items-center gap-2 px-3 pt-3">
            <SearchInput value={q} onChange={setQ} placeholder="Find a field" aria-label="Find a field" wrapperClassName="min-w-0 flex-1" />
            {!src.auto && (
              <Button size="sm" variant="ghost" onClick={() => onSetFields(src.id, undefined)} title="Go back to the automatically picked columns">
                Auto
              </Button>
            )}
          </div>
          <div className="min-h-0 flex-1 overflow-y-auto px-3 py-2" role="group" aria-label="Fields to show as columns">
            {fields.length === 0 ? (
              <p className="py-4 text-center text-xs text-fg-muted">{needle ? 'No field matches.' : 'No fields seen yet.'}</p>
            ) : (
              <ul className="space-y-1.5">
                {fields.map(f => (
                  <li key={f.key}>
                    <Checkbox
                      checked={chosen.has(f.key)}
                      onChange={on => toggle(f.key, on)}
                      className="w-full"
                      label={
                        <span className="flex min-w-0 items-baseline gap-2">
                          <span className="truncate font-mono text-xs text-fg">{f.key}</span>
                          <span className="ml-auto shrink-0 text-2xs text-fg-muted tabular-nums">{Math.round((f.count / src.stats.json) * 100)}%</span>
                        </span>
                      }
                      description={<span className="block max-w-72 truncate font-mono text-2xs" title={f.example}>{f.example || '""'}</span>}
                    />
                  </li>
                ))}
              </ul>
            )}
          </div>
        </>
      )}

      <div className="space-y-1 border-t border-line p-3">
        <Checkbox
          label="Show other fields after the message"
          description="Fields that aren't columns, as dim key=value text."
          checked={prefs.jsonOther}
          onChange={jsonOther => onPrefsChange({ jsonOther })}
        />
        <p className="pt-1 text-2xs text-fg-muted">Click a JSON line to see every field. Columns are remembered for each source in this browser.</p>
      </div>
    </div>
  )
}
