import { useEffect, useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import { ArrowLeft, FileText, FolderOpen, History, Lock, PanelLeftClose, PanelLeftOpen, Repeat, X } from 'lucide-react'
import Page from '../components/Layout/Page'
import PageHeader from '../components/ui/PageHeader'
import Button from '../components/ui/Button'
import IconButton from '../components/ui/IconButton'
import Modal from '../components/ui/Modal'
import Alert from '../components/ui/Alert'
import Tabs from '../components/ui/Tabs'
import Badge from '../components/ui/Badge'
import Card from '../components/ui/Card'
import ProviderIcon from '../components/ui/ProviderIcon'
import ResizeHandle from '../components/ui/ResizeHandle'
import EmptyState from '../components/ui/EmptyState'
import Skeleton from '../components/ui/Skeleton'
import { ErrorAlert } from '../components/forms/QueryState'
import SourceFinder from '../components/sources/SourceFinder'
import FileList from '../components/files/FileList'
import FileSearch from '../components/files/FileSearch'
import FileViewer from '../components/files/FileViewer'
import ForbiddenPage from './ForbiddenPage'
import NotFoundPage from './NotFoundPage'
import { api, ApiError } from '../lib/api'
import { useQuery } from '../lib/query'
import { isBrowsable, sourceKindName } from '../lib/providers'
import { roleAtLeast } from '../lib/session'
import { ROLE_TONE } from '../lib/roles'
import { parentOf } from '../lib/filePaging'
import { formatRelative } from '../lib/format'
import { forgetRecent, rememberFiles, useRecentFiles, type RecentFiles } from '../lib/recentViews'
import { cn } from '../lib/cn'

const filesUrl = (r: RecentFiles) => {
  const p = new URLSearchParams({ source: r.source.id })
  if (r.path) p.set(r.file ? 'file' : 'path', r.path)
  return `/files?${p}`
}

/** `/files?source=&path=&file=&line=`: browse a source's folders, read files page by page, search. */
export default function FilesPage() {
  const [params] = useSearchParams()
  const navigate = useNavigate()
  const source = params.get('source')
  if (!source) {
    return (
      <div className="flex min-h-0 flex-1 flex-col gap-5 px-6 py-6 lg:px-10">
        <PageHeader
          title="Browse files"
          description="Read rotated and archived logs: object storage, file paths on agents, and IIS logs. Narrow down by service, environment or team, then pick a source."
        />
        <RecentFileSources />
        <SourceFinder mode="single" browsable autoFocus onPick={s => navigate(`/files?source=${encodeURIComponent(s.id)}`)} />
      </div>
    )
  }
  return <SourceFiles key={source} sourceId={source} />
}

/** Sources (and the file last opened in each) browsed recently on this browser. */
function RecentFileSources() {
  const recent = useRecentFiles()
  const navigate = useNavigate()
  if (!recent.length) return null
  return (
    <section aria-labelledby="recent-files">
      <h3 id="recent-files" className="mb-2 flex items-center gap-1.5 text-2xs font-semibold uppercase tracking-wider text-fg-muted">
        <History className="size-3.5" /> Recent
      </h3>
      <div className="grid grid-cols-[repeat(auto-fill,minmax(240px,1fr))] gap-3">
        {recent.slice(0, 4).map((r: RecentFiles, i) => (
          <Card key={r.source.id} padding="sm" onClick={() => navigate(filesUrl(r))} aria-label={`Open ${r.source.name}`}>
            <div className="flex items-start gap-2">
              <div className="min-w-0 flex-1">
                <div className="truncate text-sm font-medium text-fg">{r.source.name}</div>
                <div className="truncate font-mono text-2xs text-fg-muted" title={r.path}>{r.path || '/'}</div>
                <div className="mt-1 text-xs text-fg-muted">{formatRelative(new Date(r.at).toISOString())}</div>
              </div>
              <IconButton size="xs" label="Remove from recent" onClick={e => { e.stopPropagation(); forgetRecent('files', i) }}>
                <X className="size-3.5" />
              </IconButton>
            </div>
          </Card>
        ))}
      </div>
    </section>
  )
}

const SIDEBAR_KEY = 'avalok-files-sidebar'
const SIDEBAR_MIN = 240
const SIDEBAR_MAX = 720

function useSidebar() {
  const [state, setState] = useState<{ width: number; open: boolean }>(() => {
    try {
      const v = JSON.parse(localStorage.getItem(SIDEBAR_KEY) || '{}')
      return { width: Number(v.width) || 352, open: v.open !== false }
    } catch {
      return { width: 352, open: true }
    }
  })
  useEffect(() => {
    try { localStorage.setItem(SIDEBAR_KEY, JSON.stringify(state)) } catch { /* private mode */ }
  }, [state])
  return {
    ...state,
    resize: (d: number) => setState(s => ({ ...s, width: Math.min(SIDEBAR_MAX, Math.max(SIDEBAR_MIN, s.width + d)) })),
    toggle: () => setState(s => ({ ...s, open: !s.open })),
  }
}

function SourceFiles({ sourceId }: { sourceId: string }) {
  const [params, setParams] = useSearchParams()
  const navigate = useNavigate()
  const file = params.get('file') || undefined
  const path = params.get('path') ?? (file ? parentOf(file) : '')
  const lineParam = Number(params.get('line'))
  const line = Number.isInteger(lineParam) && lineParam > 0 ? lineParam : undefined
  const [panel, setPanel] = useState<'files' | 'search'>('files')
  const [highlight, setHighlight] = useState<RegExp | undefined>()
  const [switching, setSwitching] = useState(false)
  const sidebar = useSidebar()

  const src = useQuery(['source', sourceId], () => api.getSource(sourceId))
  const s = src.data

  useEffect(() => {
    if (s) rememberFiles({ id: s.id, name: s.name }, file ?? (path || undefined), !!file)
  }, [s, file, path])

  function go(patch: { path?: string; file?: string | null; line?: number | null }, replace = false) {
    const next = new URLSearchParams(params)
    if (patch.path !== undefined) { if (patch.path) next.set('path', patch.path); else next.delete('path') }
    if (patch.file !== undefined) { if (patch.file) next.set('file', patch.file); else next.delete('file') }
    if (patch.line !== undefined) { if (patch.line) next.set('line', String(patch.line)); else next.delete('line') }
    setParams(next, { replace })
  }

  if (src.error instanceof ApiError && src.error.status === 404) return <NotFoundPage />
  if (src.error instanceof ApiError && src.error.status === 403) return <ForbiddenPage reason="source" />

  if (!s) {
    return (
      <Page>
        {src.error != null ? (
          <ErrorAlert error={src.error} onRetry={src.refetch} title="Couldn't load this source" />
        ) : (
          <div className="space-y-3"><Skeleton className="h-8 w-72 !rounded-control" /><Skeleton.Line width="w-96" /></div>
        )}
      </Page>
    )
  }

  if (!isBrowsable(s.kind)) {
    return (
      <Page>
        <EmptyState
          icon={<FolderOpen />}
          tone="neutral"
          title={`${sourceKindName(s.kind)} sources don't have files to browse`}
          description="Use live tail for this source instead, or pick a file-based source."
          action={<Button onClick={() => setParams(new URLSearchParams())}>Pick another source</Button>}
        />
      </Page>
    )
  }

  const canSearch = roleAtLeast(s.access, 'operator')
  const canDownload = canSearch

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 border-b border-line bg-surface px-4 py-2.5">
        <IconButton
          className="hidden lg:inline-flex"
          label={sidebar.open ? 'Hide folders' : 'Show folders'}
          active={!sidebar.open}
          onClick={sidebar.toggle}
        >
          {sidebar.open ? <PanelLeftClose className="size-4" /> : <PanelLeftOpen className="size-4" />}
        </IconButton>
        <h1 className="flex min-w-0 items-center gap-2 text-base font-semibold text-fg">
          <ProviderIcon provider={s.kind} />
          <span className="truncate">{s.name}</span>
        </h1>
        <span className="text-xs text-fg-muted">{sourceKindName(s.kind)}</span>
        {s.access && <Badge size="sm" tone={ROLE_TONE[s.access]} title="Your role on this source">{s.access}</Badge>}
        {s.service_id && (
          <Link to={`/services/${encodeURIComponent(s.service_id)}`} className="text-xs text-accent hover:underline">View service</Link>
        )}
        <Button size="sm" variant="ghost" leftIcon={<Repeat />} className="ml-auto" onClick={() => setSwitching(true)}>
          Switch source
        </Button>
      </div>

      <div className="flex min-h-0 flex-1">
        <aside
          style={{ '--sidebar-w': `${sidebar.width}px` } as React.CSSProperties}
          className={cn(
            'min-h-0 w-full flex-col border-r border-line bg-surface lg:w-[var(--sidebar-w)] lg:shrink-0',
            file ? 'hidden' : 'flex',
            sidebar.open ? 'lg:flex' : 'lg:hidden',
          )}
          aria-label="Folder and search"
        >
          <Tabs
            variant="pill"
            className="m-2 self-start"
            active={panel}
            onChange={id => setPanel(id as 'files' | 'search')}
            tabs={[
              { id: 'files', label: 'Files', icon: FolderOpen },
              { id: 'search', label: 'Search', icon: canSearch ? undefined : Lock },
            ]}
          />
          {panel === 'files' && (
            <FileList
              sourceId={sourceId}
              path={path}
              selected={file}
              onOpenDir={p => go({ path: p })}
              onOpenFile={f => go({ file: f, line: null })}
            />
          )}
          {panel === 'search' && canSearch && (
            <FileSearch
              sourceId={sourceId}
              folder={path}
              file={file}
              onPattern={setHighlight}
              onOpenHit={h => go({ file: h.path, line: h.line })}
            />
          )}
          {panel === 'search' && !canSearch && (
            <Alert tone="info" className="m-3" title="Search needs the operator role">
              Your role on this source is {s.access ?? 'viewer'}. You can still open files and page through them.
            </Alert>
          )}
        </aside>
        {sidebar.open && <ResizeHandle className="hidden lg:block" label="Resize folder panel" onResize={sidebar.resize} />}

        <main className={cn('min-h-0 min-w-0 flex-1 flex-col lg:flex', file ? 'flex' : 'hidden')}>
          {file && (
            <div className="border-b border-line px-3 py-1.5 lg:hidden">
              <Button size="sm" variant="ghost" leftIcon={<ArrowLeft />} onClick={() => go({ file: null, line: null })}>Back to folder</Button>
            </div>
          )}
          {file ? (
            <FileViewer
              key={`${file}:${line ?? ''}`}
              sourceId={sourceId}
              path={file}
              line={line}
              highlight={highlight}
              canDownload={canDownload}
            />
          ) : (
            <div className="flex flex-1 items-center justify-center p-6">
              <EmptyState
                icon={<FileText />}
                tone="neutral"
                title="Pick a file to read it"
                description="Files open at the end, where the newest lines are. Page back through them, or search to jump straight to a line."
                action={!sidebar.open ? <Button leftIcon={<PanelLeftOpen />} onClick={sidebar.toggle}>Show folders</Button> : undefined}
              />
            </div>
          )}
        </main>
      </div>

      {switching && (
        <Modal title="Switch source" description="Browse files from another source." size="xl" onClose={() => setSwitching(false)}>
          <SourceFinder
            mode="single"
            variant="dialog"
            browsable
            autoFocus
            exclude={[sourceId]}
            onPick={next => { setSwitching(false); navigate(`/files?source=${encodeURIComponent(next.id)}`) }}
          />
        </Modal>
      )}
    </div>
  )
}
