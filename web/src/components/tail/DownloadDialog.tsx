import { useMemo, useState } from 'react'
import { Download } from 'lucide-react'
import Modal from '../ui/Modal'
import Button from '../ui/Button'
import Input from '../ui/Input'
import Checkbox, { Radio } from '../ui/Checkbox'
import SegmentedControl from '../ui/SegmentedControl'
import { useToast } from '../ui/feedbackContext'
import type { StreamRow } from '../../lib/useStream'
import { downloadText, exportFileName } from '../../lib/logFilter'
import { EXPORT_FORMATS, formatRows, lineCount, selectRows, type ExportFormat, type ExportOptions, type ExportRange } from '../../lib/logExport'

interface Props {
  /** Every line held in the pane. */
  rows: StreamRow[]
  /** The lines the current filter and level toggles show; equal to rows when not filtering. */
  visible: StreamRow[]
  filtering: boolean
  /** Used in the file name. */
  label: string
  sourceName: (id: string) => string
  onClose: () => void
}

type RangeKind = ExportRange['kind']

const PREFS_KEY = 'avalok-download-prefs'

function loadPrefs(): ExportOptions {
  const def: ExportOptions = { format: 'text', metadata: true, stripAnsi: true }
  try {
    const p = { ...def, ...JSON.parse(localStorage.getItem(PREFS_KEY) || '{}') }
    if (!(p.format in EXPORT_FORMATS)) p.format = def.format
    return p
  } catch {
    return def
  }
}

/** Download a range of the pane's lines as text, TSV, CSV or JSON Lines (kubetail-style options). */
export default function DownloadDialog({ rows, visible, filtering, label, sourceName, onClose }: Props) {
  const toast = useToast()
  const [kind, setKind] = useState<RangeKind>('all')
  const [first, setFirst] = useState('100')
  const [last, setLast] = useState('100')
  const [since, setSince] = useState('')
  const [until, setUntil] = useState('')
  const [onlyMatching, setOnlyMatching] = useState(filtering)
  const [opts, setOpts] = useState<ExportOptions>(loadPrefs)
  const setOpt = (p: Partial<ExportOptions>) => setOpts(o => ({ ...o, ...p }))

  const range: ExportRange = kind === 'first' ? { kind, count: Number(first) }
    : kind === 'last' ? { kind, count: Number(last) }
      : kind === 'between' ? { kind, since, until }
        : { kind: 'all' }
  const source = filtering && onlyMatching ? visible : rows
  const chosen = useMemo(() => selectRows(source, range),
    // eslint-disable-next-line react-hooks/exhaustive-deps -- range is rebuilt each render from these
    [source, kind, first, last, since, until])
  const count = lineCount(chosen)
  const total = lineCount(source)

  function download() {
    const fmt = EXPORT_FORMATS[opts.format]
    downloadText(exportFileName(label, fmt.ext), formatRows(chosen, sourceName, opts), fmt.mime)
    localStorage.setItem(PREFS_KEY, JSON.stringify(opts))
    toast.success(`Downloaded ${count.toLocaleString()} ${count === 1 ? 'line' : 'lines'}`)
    onClose()
  }

  const numberInput = (value: string, set: (v: string) => void, k: RangeKind, aria: string) => (
    <Input
      type="number"
      min={1}
      value={value}
      onChange={e => { set(e.target.value); setKind(k) }}
      onFocus={() => setKind(k)}
      aria-label={aria}
      className="mx-2 inline-block w-24 tabular-nums"
    />
  )

  return (
    <Modal
      title="Download logs"
      description="Choose what to include. Downloads come from the lines in this pane, up to the most recent 50,000."
      onClose={onClose}
      footer={(
        <>
          <Button variant="ghost" onClick={onClose}>Cancel</Button>
          <Button variant="primary" leftIcon={<Download />} onClick={download} disabled={count === 0}>
            Download {count.toLocaleString()} {count === 1 ? 'line' : 'lines'}
          </Button>
        </>
      )}
    >
      <div className="space-y-5">
        <Group title="Range">
          <Radio name="range" value="all" checked={kind === 'all'} onChange={() => setKind('all')}
            label="Everything in this pane" description={`${total.toLocaleString()} ${total === 1 ? 'line' : 'lines'}`} />
          <Radio name="range" value="first" checked={kind === 'first'} onChange={() => setKind('first')}
            label={<span className="inline-flex items-center">First{numberInput(first, setFirst, 'first', 'Number of first lines')}lines</span>} />
          <Radio name="range" value="last" checked={kind === 'last'} onChange={() => setKind('last')}
            label={<span className="inline-flex items-center">Last{numberInput(last, setLast, 'last', 'Number of last lines')}lines</span>} />
          <Radio name="range" value="between" checked={kind === 'between'} onChange={() => setKind('between')}
            label="Between two times" description="Your local time. Leave either side empty for no limit." />
          <div className="flex flex-wrap items-center gap-2 pl-6.5">
            <Input type="datetime-local" step={1} value={since} aria-label="Since"
              onChange={e => { setSince(e.target.value); setKind('between') }} onFocus={() => setKind('between')} className="w-auto" />
            <span className="text-sm text-fg-muted">and</span>
            <Input type="datetime-local" step={1} value={until} aria-label="Until"
              onChange={e => { setUntil(e.target.value); setKind('between') }} onFocus={() => setKind('between')} className="w-auto" />
          </div>
        </Group>

        {filtering && (
          <Checkbox
            checked={onlyMatching}
            onChange={setOnlyMatching}
            label="Only lines that match the filter and levels"
            description={`${lineCount(visible).toLocaleString()} of ${lineCount(rows).toLocaleString()} lines match`}
          />
        )}

        <Group title="Contents">
          <Radio name="contents" value="meta" checked={opts.metadata} onChange={() => setOpt({ metadata: true })}
            label="With metadata" description="Line number, time, level, source, instance and stream, as columns" />
          <Radio name="contents" value="raw" checked={!opts.metadata} onChange={() => setOpt({ metadata: false })}
            label="Messages only" description="Just the log text, as the source wrote it" />
        </Group>

        <Group title="Format">
          <SegmentedControl
            label="Format"
            value={opts.format}
            onChange={(format: ExportFormat) => setOpt({ format })}
            options={(Object.keys(EXPORT_FORMATS) as ExportFormat[]).map(f => ({ value: f, label: EXPORT_FORMATS[f].label }))}
          />
          <Checkbox
            checked={opts.stripAnsi}
            onChange={stripAnsi => setOpt({ stripAnsi })}
            label="Remove color codes"
            description="Strips terminal (ANSI) color escapes from messages"
          />
        </Group>
      </div>
    </Modal>
  )
}

function Group({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <fieldset className="space-y-2.5">
      <legend className="mb-2 text-xs font-medium text-fg-secondary">{title}</legend>
      <div className="flex flex-col gap-2.5">{children}</div>
    </fieldset>
  )
}
