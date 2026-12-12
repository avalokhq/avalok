import { useRef, useState } from 'react'
import { AlertTriangle, CheckCircle2, FileUp, Upload, X } from 'lucide-react'
import { api, errorMessage } from '../../lib/api'
import { cn } from '../../lib/cn'
import { formatBytes, formatCount } from '../../lib/format'
import { invalidate } from '../../lib/query'
import type { ImportReport } from '../../lib/types'
import Alert from '../ui/Alert'
import Button from '../ui/Button'
import Card from '../ui/Card'
import DataTable, { type Column } from '../ui/DataTable'
import { useConfirm, useToast } from '../ui/feedbackContext'
import IconButton from '../ui/IconButton'

type Skipped = ImportReport['skipped'][number]

const skippedColumns: Column<Skipped>[] = [
  { key: 'item', header: 'Item', render: s => <span className="font-mono text-xs text-fg">{s.item}</span> },
  { key: 'reason', header: 'Why it was skipped', render: s => <span className="text-fg-secondary">{s.reason}</span> },
]

const ACCEPT = '.yaml,.yml'
const isYaml = (f: File) => /\.ya?ml$/i.test(f.name)

/** Import connections, services and sources from a v1 avalok.yaml / server.yaml export: dry run first, then apply. */
export default function V1Import() {
  const toast = useToast()
  const confirm = useConfirm()
  const inputRef = useRef<HTMLInputElement>(null)
  const [file, setFile] = useState<File | null>(null)
  const [dragging, setDragging] = useState(false)
  const [report, setReport] = useState<ImportReport | null>(null)
  const [applied, setApplied] = useState(false)
  const [busy, setBusy] = useState<'dry' | 'apply' | null>(null)
  const [error, setError] = useState<string | null>(null)

  async function dryRun(f: File) {
    setBusy('dry')
    setError(null)
    setReport(null)
    setApplied(false)
    try {
      setReport(await api.importV1(f, false))
    } catch (e) {
      setError(errorMessage(e))
    } finally {
      setBusy(null)
    }
  }

  function pick(f: File | undefined) {
    if (!f) return
    if (!isYaml(f)) {
      setError(`${f.name} isn't a YAML file. Choose the avalok.yaml or server.yaml from your v1 install.`)
      return
    }
    setFile(f)
    void dryRun(f)
  }

  function reset() {
    setFile(null)
    setReport(null)
    setApplied(false)
    setError(null)
    if (inputRef.current) inputRef.current.value = ''
  }

  async function apply() {
    if (!file || !report) return
    if (!(await confirm({
      title: 'Apply the import?',
      description: `This creates ${formatCount(report.connections)} connections, ${formatCount(report.services)} services and ${formatCount(report.sources)} sources. Skipped items are left out. Existing items with the same names are kept as they are.`,
      confirmLabel: 'Apply import',
    }))) return
    setBusy('apply')
    setError(null)
    try {
      const r = await api.importV1(file, true)
      setReport(r)
      setApplied(true)
      invalidate('services', 'sources', 'connections')
      toast.success('Import applied', `${formatCount(r.connections)} connections, ${formatCount(r.services)} services and ${formatCount(r.sources)} sources imported.`)
    } catch (e) {
      setError(errorMessage(e))
      toast.error("Couldn't apply the import", errorMessage(e))
    } finally {
      setBusy(null)
    }
  }

  const nothing = report && report.connections + report.services + report.sources === 0

  return (
    <Card padding="lg">
      <div className="mb-4 flex items-start justify-between gap-4">
        <div>
          <h3 className="text-base font-semibold text-fg">Import from v1</h3>
          <p className="mt-0.5 text-sm text-fg-muted">
            Bring over hosts, services and log sources from an <code className="font-mono">avalok.yaml</code> or <code className="font-mono">server.yaml</code>.
            You'll see what would be imported before anything changes. Secrets in the file aren't imported; add credentials afterwards.
          </p>
        </div>
        {file && <Button variant="ghost" size="sm" onClick={reset} disabled={!!busy}>Start over</Button>}
      </div>

      <input
        ref={inputRef}
        type="file"
        accept={ACCEPT}
        className="sr-only"
        tabIndex={-1}
        aria-hidden
        onChange={e => pick(e.target.files?.[0])}
      />

      {!file ? (
        <div
          role="button"
          tabIndex={0}
          aria-label="Choose a v1 YAML file to import, or drop it here"
          onClick={() => inputRef.current?.click()}
          onKeyDown={e => {
            if (e.key === 'Enter' || e.key === ' ') {
              e.preventDefault()
              inputRef.current?.click()
            }
          }}
          onDragOver={e => { e.preventDefault(); setDragging(true) }}
          onDragLeave={() => setDragging(false)}
          onDrop={e => {
            e.preventDefault()
            setDragging(false)
            pick(e.dataTransfer.files?.[0])
          }}
          className={cn(
            'flex cursor-pointer flex-col items-center justify-center gap-2 rounded-card border border-dashed px-6 py-10 text-center transition-colors',
            'focus-visible:border-accent focus-visible:outline-none focus-visible:ring-3 focus-visible:ring-accent-soft',
            dragging ? 'border-accent bg-accent-soft' : 'border-line-strong bg-surface-sunken hover:border-accent-line',
          )}
        >
          <Upload className="size-6 text-fg-muted" aria-hidden />
          <span className="text-sm font-medium text-fg">Drop a YAML file here, or click to choose</span>
          <span className="text-xs text-fg-muted">.yaml or .yml</span>
        </div>
      ) : (
        <div className="flex items-center gap-3 rounded-control border border-line bg-surface-sunken px-3 py-2">
          <FileUp className="size-4 shrink-0 text-fg-muted" aria-hidden />
          <span className="min-w-0 flex-1 truncate text-sm text-fg">{file.name}</span>
          <span className="shrink-0 text-xs text-fg-muted">{formatBytes(file.size)}</span>
          <IconButton label="Remove file" size="sm" onClick={reset} disabled={!!busy}><X /></IconButton>
        </div>
      )}

      {error && (
        <Alert
          tone="danger"
          className="mt-4"
          title={applied ? "Couldn't apply the import" : "Couldn't read that file"}
          action={file ? <Button size="sm" variant="secondary" onClick={() => void dryRun(file)}>Try again</Button> : undefined}
        >
          {error}
        </Alert>
      )}

      {busy === 'dry' && <p className="mt-4 text-sm text-fg-muted" role="status">Checking the file (nothing is changed)…</p>}

      {report && (
        <div className="mt-5 flex flex-col gap-4">
          <div className="flex items-center gap-2 text-sm font-medium text-fg">
            {applied ? <CheckCircle2 className="size-4 text-success" aria-hidden /> : <FileUp className="size-4 text-fg-muted" aria-hidden />}
            {applied ? 'Imported' : 'Dry run: this is what would be imported'}
          </div>
          <dl className="grid grid-cols-3 gap-3">
            {([['Connections', report.connections], ['Services', report.services], ['Sources', report.sources]] as const).map(([label, n]) => (
              <div key={label} className="rounded-control border border-line bg-surface px-3 py-2">
                <dt className="text-xs text-fg-muted">{label}</dt>
                <dd className="text-xl font-semibold tabular-nums text-fg">{formatCount(n)}</dd>
              </div>
            ))}
          </dl>

          {report.warnings.length > 0 && (
            <Alert tone="warning" title={report.warnings.length === 1 ? '1 warning' : `${report.warnings.length} warnings`}>
              <ul className="list-disc pl-4">
                {report.warnings.map((w, i) => <li key={i}>{w}</li>)}
              </ul>
            </Alert>
          )}

          {report.skipped.length > 0 && (
            <div>
              <div className="mb-2 flex items-center gap-1.5 text-sm font-medium text-fg">
                <AlertTriangle className="size-4 text-warning" aria-hidden />
                {report.skipped.length === 1 ? '1 item will be skipped' : `${report.skipped.length} items will be skipped`}
              </div>
              <DataTable columns={skippedColumns} data={report.skipped} keyFn={s => `${s.item}|${s.reason}`} density="compact" />
            </div>
          )}

          {nothing && !applied && <Alert tone="info">Nothing in this file can be imported.</Alert>}

          {!applied && (
            <div className="flex items-center justify-end gap-2">
              <Button variant="ghost" onClick={reset} disabled={!!busy}>Cancel</Button>
              <Button onClick={() => void apply()} loading={busy === 'apply'} disabled={!!nothing || busy === 'dry'}>Apply import</Button>
            </div>
          )}
        </div>
      )}
    </Card>
  )
}
