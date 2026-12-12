import { useState } from 'react'
import { Regex, Search, SearchX } from 'lucide-react'
import Button from '../ui/Button'
import IconButton from '../ui/IconButton'
import EmptyState from '../ui/EmptyState'
import Alert from '../ui/Alert'
import SegmentedControl from '../ui/SegmentedControl'
import { InputGroup } from '../ui/Input'
import { ErrorAlert } from '../forms/QueryState'
import { api } from '../../lib/api'
import { formatCount } from '../../lib/format'
import { baseName } from '../../lib/filePaging'
import { buildMatcher } from '../../lib/logFilter'
import type { SearchHit, SearchResult } from '../../lib/types'
import { cn } from '../../lib/cn'

interface Props {
  sourceId: string
  folder: string
  file?: string
  onOpenHit: (hit: SearchHit) => void
  /** Reports the pattern so the viewer can highlight it. */
  onPattern: (re: RegExp | undefined) => void
}

const MAX_HITS = 500

/** Server-side grep over one file or a whole folder. Needs the operator role. */
export default function FileSearch({ sourceId, folder, file, onOpenHit, onPattern }: Props) {
  const [pattern, setPattern] = useState('')
  const [regex, setRegex] = useState(false)
  const [scope, setScope] = useState<'file' | 'folder'>(file ? 'file' : 'folder')
  const [result, setResult] = useState<SearchResult | null>(null)
  const [error, setError] = useState<unknown>(null)
  const [running, setRunning] = useState(false)
  const [picked, setPicked] = useState<string | null>(null)

  const target = scope === 'file' && file ? file : folder
  const invalid = regex && pattern ? buildMatcher({ text: pattern, regex: true, invert: false }).error : undefined

  async function run(e: React.FormEvent) {
    e.preventDefault()
    if (!pattern.trim() || invalid) return
    setRunning(true)
    setError(null)
    try {
      const res = await api.searchFiles(sourceId, { path: target, pattern, regex, max_hits: MAX_HITS })
      setResult(res)
      setPicked(null)
      onPattern(buildMatcher({ text: pattern, regex, invert: false }).re)
    } catch (err) {
      setError(err)
    } finally {
      setRunning(false)
    }
  }

  const hits = result?.hits ?? []
  const multiFile = new Set(hits.map(h => h.path)).size > 1

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <form onSubmit={run} className="space-y-2 border-b border-line p-3">
        <InputGroup
          value={pattern}
          onChange={e => setPattern(e.target.value)}
          placeholder={regex ? 'Regular expression…' : 'Text to find…'}
          aria-label="Search pattern"
          aria-invalid={!!invalid}
          leading={<Search className="size-4" />}
          trailing={
            <IconButton size="xs" label={regex ? 'Regex on' : 'Match as regex'} active={regex} aria-pressed={regex} onClick={() => setRegex(r => !r)}>
              <Regex className="size-3.5" />
            </IconButton>
          }
          autoFocus
        />
        {invalid && <p className="text-xs text-danger">{invalid}</p>}
        <div className="flex items-center gap-2">
          {file && (
            <SegmentedControl<'file' | 'folder'>
              size="sm"
              label="Search in"
              value={scope}
              onChange={setScope}
              options={[
                { value: 'file', label: 'This file' },
                { value: 'folder', label: 'This folder' },
              ]}
            />
          )}
          <Button type="submit" size="sm" variant="primary" className="ml-auto" loading={running} disabled={!pattern.trim() || !!invalid}>
            Search
          </Button>
        </div>
        <p className="truncate text-xs text-fg-muted" title={target || 'Root'}>
          In {target ? baseName(target) : 'the whole source'}{scope === 'folder' || !file ? ' and its subfolders' : ''}
        </p>
      </form>

      <div className="min-h-0 flex-1 overflow-auto">
        {error != null && <ErrorAlert error={error} title="Search failed" className="m-3" />}
        {!result && !error && (
          <p className="p-4 text-sm text-fg-muted">
            Search runs on the server, so large and compressed files work too. Pick a result to open the file at that line.
          </p>
        )}
        {result && hits.length === 0 && (
          <EmptyState compact tone="neutral" icon={<SearchX />} title="No matches" description="Try a shorter pattern, or search the whole folder." />
        )}
        {result && hits.length > 0 && (
          <>
            <p className="px-3 pt-3 pb-1 text-xs text-fg-muted" role="status">
              {formatCount(hits.length)} {hits.length === 1 ? 'match' : 'matches'}
            </p>
            {result.truncated && (
              <Alert tone="warning" className="mx-3 my-2">
                Showing the first {formatCount(hits.length)}. Narrow the pattern or the folder to see the rest.
              </Alert>
            )}
            <ul aria-label="Search results">
              {hits.map((h, i) => {
                const key = `${h.path}:${h.line}:${i}`
                return (
                  <li key={key}>
                    <button
                      type="button"
                      onClick={() => { setPicked(key); onOpenHit(h) }}
                      className={cn('w-full cursor-pointer px-3 py-1.5 text-left transition-colors', picked === key ? 'bg-accent-soft' : 'hover:bg-hover')}
                    >
                      <span className="flex items-center gap-2 text-xs text-fg-muted">
                        {multiFile && <span className="min-w-0 truncate" title={h.path}>{baseName(h.path)}</span>}
                        <span className="shrink-0 tabular-nums">line {formatCount(h.line)}</span>
                      </span>
                      <span className="block truncate font-mono text-xs text-fg">{h.text}</span>
                    </button>
                  </li>
                )
              })}
            </ul>
          </>
        )}
      </div>
    </div>
  )
}
