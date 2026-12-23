import { useMemo, useRef, useState } from 'react'
import { Download, FileUp, Link2, KeyRound } from 'lucide-react'
import Modal from '../ui/Modal'
import Button from '../ui/Button'
import Badge from '../ui/Badge'
import Alert from '../ui/Alert'
import FormField from '../ui/FormField'
import { Textarea } from '../ui/Input'
import SegmentedControl from '../ui/SegmentedControl'
import CopyButton from '../ui/CopyButton'
import DataTable, { type Column } from '../ui/DataTable'
import { ErrorAlert } from '../forms/QueryState'
import { useToast } from '../ui/feedbackContext'
import { api } from '../../lib/api'
import { invalidate } from '../../lib/query'
import { plural } from '../../lib/format'
import { downloadText } from '../../lib/logFilter'
import { GLOBAL_ROLE_LABEL, GLOBAL_ROLE_TONE } from '../../lib/roles'
import { IMPORT_EXAMPLE, parseUserImport, resultsCSV, type ImportRow } from '../../lib/userImport'
import type { BulkResult, NewUserInput } from '../../lib/types'
import { useAdminBlocked } from './useAdminBlocked'

type Mode = NewUserInput['mode']
type ResultRow = BulkResult['results'][number]

const previewColumns: Column<ImportRow>[] = [
  { key: 'email', header: 'Email', render: r => <span className="font-mono text-xs text-fg">{r.input.email || '—'}</span> },
  { key: 'name', header: 'Name', render: r => r.input.name || <span className="text-fg-muted">—</span> },
  { key: 'role', header: 'Role', render: r => <Badge tone={GLOBAL_ROLE_TONE[r.input.role]}>{GLOBAL_ROLE_LABEL[r.input.role]}</Badge> },
  {
    key: 'access', header: 'Teams · products',
    render: r => <span className="text-xs text-fg-secondary">{[...(r.input.teams ?? []), ...(r.input.products ?? [])].join(', ') || '—'}</span>,
  },
  { key: 'check', header: '', render: r => (r.error ? <span className="text-xs text-danger">{r.error}</span> : <Badge tone="success" dot>Ready</Badge>) },
]

const resultColumns: Column<ResultRow>[] = [
  { key: 'email', header: 'Email', render: r => <span className="font-mono text-xs text-fg">{r.email}</span> },
  {
    key: 'out', header: 'Link or password',
    render: r => r.error
      ? <span className="text-xs text-danger">{r.error}</span>
      : (
        <span className="flex items-center gap-1">
          <code className="max-w-64 truncate font-mono text-xs text-fg-secondary">{r.invite_url || r.password}</code>
          <CopyButton value={r.invite_url || r.password || ''} label={r.invite_url ? 'Copy invite link' : 'Copy password'} size="xs" />
        </span>
      ),
  },
]

/** Add many local users at once from CSV (paste or file): preview, create, then hand out the links. */
export default function BulkImportModal({ onClose }: { onClose: () => void }) {
  const toast = useToast()
  const adminBlocked = useAdminBlocked()
  const fileRef = useRef<HTMLInputElement>(null)
  const [text, setText] = useState('')
  const [mode, setMode] = useState<Mode>('invite')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const [result, setResult] = useState<BulkResult | null>(null)

  const rows = useMemo(() => {
    const parsed = parseUserImport(text)
    if (adminBlocked) for (const r of parsed) if (!r.error && r.input.role === 'admin') r.error = 'New users can\'t start out as Admin.'
    return parsed
  }, [text, adminBlocked])
  const ready = rows.filter(r => !r.error)

  async function onFile(e: React.ChangeEvent<HTMLInputElement>) {
    const f = e.target.files?.[0]
    if (f) setText(await f.text())
    e.target.value = ''
  }

  async function submit() {
    setPending(true)
    setError(null)
    try {
      const res = await api.bulkCreateUsers(ready.map(r => ({ ...r.input, mode })), mode)
      invalidate('users', 'teams', 'products')
      setResult(res)
      if (res.created) toast.success(`${plural(res.created, 'user')} added`)
    } catch (err) {
      setError(err)
    } finally {
      setPending(false)
    }
  }

  if (result) {
    return (
      <Modal
        title={`${plural(result.created, 'user')} added`}
        description={result.failed ? `${plural(result.failed, 'row')} could not be added; see below.` : 'Send each person their link or password.'}
        size="xl"
        onClose={onClose}
        dismissible={false}
        footer={<>
          <Button variant="secondary" leftIcon={<Download />} onClick={() => downloadText('avalok-new-users.csv', resultsCSV(result.results), 'text/csv')}>
            Download CSV
          </Button>
          <Button onClick={onClose}>Done</Button>
        </>}
      >
        <div className="space-y-4">
          <Alert tone="warning">
            Links and passwords are shown only now. Download the CSV if you need to hand them out later; keep it private and delete it afterwards.
          </Alert>
          <DataTable columns={resultColumns} data={result.results} keyFn={r => r.email} density="compact" />
        </div>
      </Modal>
    )
  }

  return (
    <Modal
      title="Import users"
      description="Add many local users at once. One person per line: email, name, role, teams, products."
      size="xl"
      onClose={onClose}
      dismissible={false}
      footer={<>
        <Button variant="secondary" onClick={onClose}>Cancel</Button>
        <Button onClick={() => void submit()} loading={pending} disabled={ready.length === 0}>
          {ready.length ? `Add ${plural(ready.length, 'user')}` : 'Add users'}
        </Button>
      </>}
    >
      <div className="space-y-5">
        {error != null && <ErrorAlert error={error} title="Couldn't import" />}
        <FormField
          label="People"
          htmlFor="bulk-csv"
          help={<>Roles: admin, auditor, member (default), guest. Guests need an expires date (YYYY-MM-DD). Separate several teams or products with <code className="font-mono">;</code>; products are given as viewer. A header row is optional.</>}
        >
          <Textarea
            id="bulk-csv"
            rows={7}
            className="font-mono text-xs"
            placeholder={IMPORT_EXAMPLE}
            value={text}
            onChange={e => setText(e.target.value)}
            spellCheck={false}
          />
        </FormField>
        <div className="flex flex-wrap items-center gap-2">
          <input ref={fileRef} type="file" accept=".csv,text/csv,text/plain" className="hidden" onChange={e => void onFile(e)} />
          <Button size="sm" variant="secondary" leftIcon={<FileUp />} onClick={() => fileRef.current?.click()}>Upload CSV</Button>
          <Button size="sm" variant="ghost" onClick={() => setText(IMPORT_EXAMPLE)}>Use example</Button>
          <div className="ml-auto">
            <SegmentedControl<Mode>
              label="How they get in"
              value={mode}
              onChange={setMode}
              options={[
                { value: 'invite', label: <span className="flex items-center gap-1.5"><Link2 className="size-3.5" />Invite links</span> },
                { value: 'password', label: <span className="flex items-center gap-1.5"><KeyRound className="size-3.5" />Temporary passwords</span> },
              ]}
            />
          </div>
        </div>
        {rows.length > 0 && (
          <div>
            <div className="mb-2 text-xs text-fg-muted tabular-nums">
              {ready.length} {ready.length === 1 ? 'person' : 'people'} ready{rows.length > ready.length && `, ${plural(rows.length - ready.length, 'row')} with problems (skipped)`}
            </div>
            <DataTable columns={previewColumns} data={rows} keyFn={r => String(r.line)} density="compact" />
          </div>
        )}
      </div>
    </Modal>
  )
}
