import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { useVirtualizer } from '@tanstack/react-virtual'
import {
  ALargeSmall, ArrowDownToLine, ArrowUpToLine, ChevronDown, ChevronUp, Download, FileArchive, FileText, Radio, RefreshCw, Rows3, WrapText,
} from 'lucide-react'
import IconButton from '../ui/IconButton'
import Popover from '../ui/Popover'
import Checkbox from '../ui/Checkbox'
import { TextSizeControl } from '../tail/ViewOptions'
import ButtonLink from '../ui/ButtonLink'
import Button from '../ui/Button'
import Badge from '../ui/Badge'
import CopyButton from '../ui/CopyButton'
import EmptyState from '../ui/EmptyState'
import Skeleton from '../ui/Skeleton'
import { SpinnerIcon } from '../ui/Spinner'
import { ErrorAlert } from '../forms/QueryState'
import { api } from '../../lib/api'
import { formatBytes, formatCount } from '../../lib/format'
import { PAGE_LINES, baseName, readBefore, readToLine, type ViewPage } from '../../lib/filePaging'
import { logTextSize, useTailPrefs } from '../../lib/tailParams'
import { cn } from '../../lib/cn'

interface Props {
  sourceId: string
  path: string
  /** Open at this 1-based line (from a search hit) instead of the end of the file. */
  line?: number
  /** Highlight matches of the last search on the page. */
  highlight?: RegExp
  canDownload: boolean
}

type Move = 'first' | 'prev' | 'next' | 'last' | 'reload'
type Scroll = 'top' | 'bottom' | { index: number }

/** Pages through one file: starts at the end (or at a search hit), First / Previous / Next / Last. */
export default function FileViewer({ sourceId, path, line, highlight, canDownload }: Props) {
  const [page, setPage] = useState<ViewPage | null>(null)
  const [error, setError] = useState<unknown>(null)
  const [busy, setBusy] = useState<Move | 'jump' | null>(line ? 'jump' : 'last')
  const [scanned, setScanned] = useState(0)
  const [wrap, setWrap] = useState(false)
  // Text size and stripes are shared with live tail, so logs look the same everywhere.
  const [prefs, setPrefs] = useTailPrefs()
  const [attempt, setAttempt] = useState(0)
  const reqId = useRef(0)
  const scrollTo = useRef<Scroll>('bottom')
  const scrollRef = useRef<HTMLDivElement>(null)

  // Initial load, and whenever the file or target line changes.
  useEffect(() => {
    const id = ++reqId.current
    const signal = { cancelled: false }
    const run = line
      ? readToLine(sourceId, path, line, n => { if (id === reqId.current) setScanned(n) }, signal)
      : api.readFile(sourceId, path, -1, PAGE_LINES).then(p => ({ ...p, startLine: p.offset === 0 ? 1 : undefined }) as ViewPage)
    run
      .then(p => {
        if (id !== reqId.current) return
        scrollTo.current = line && p.startLine ? { index: line - p.startLine } : 'bottom'
        setPage(p)
        setError(null)
        setBusy(null)
      })
      .catch(err => {
        if (id !== reqId.current || signal.cancelled) return
        setError(err)
        setBusy(null)
      })
    return () => { signal.cancelled = true }
  }, [sourceId, path, line, attempt])

  const move = useCallback(async (m: Move) => {
    if (!page) return
    const id = ++reqId.current
    setBusy(m)
    try {
      let next: ViewPage
      if (m === 'first') {
        next = { ...(await api.readFile(sourceId, path, 0, PAGE_LINES)), startLine: 1 }
        scrollTo.current = 'top'
      } else if (m === 'last') {
        const p = await api.readFile(sourceId, path, -1, PAGE_LINES)
        next = { ...p, startLine: p.offset === 0 ? 1 : undefined }
        scrollTo.current = 'bottom'
      } else if (m === 'next') {
        const p = await api.readFile(sourceId, path, page.next_offset, PAGE_LINES)
        next = { ...p, startLine: page.startLine != null ? page.startLine + page.lines.length : undefined }
        scrollTo.current = 'top'
      } else if (m === 'prev') {
        next = await readBefore(sourceId, path, page)
        scrollTo.current = 'bottom'
      } else {
        const p = await api.readFile(sourceId, path, page.offset, Math.max(page.lines.length, PAGE_LINES))
        next = { ...p, startLine: page.startLine }
        scrollTo.current = 'top'
      }
      if (id !== reqId.current) return
      setPage(next)
      setError(null)
    } catch (err) {
      if (id === reqId.current) setError(err)
    } finally {
      if (id === reqId.current) setBusy(null)
    }
  }, [page, sourceId, path])

  const size = logTextSize(prefs.textSize)
  const ROW_H = size.rowH
  const rows = page?.lines ?? []
  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => ROW_H,
    overscan: 30,
  })
  useEffect(() => { virtualizer.measure() }, [wrap, ROW_H, prefs.lineNumbers, virtualizer])

  useLayoutEffect(() => {
    const target = scrollTo.current
    const el = scrollRef.current
    if (!page || !el) return
    if (target === 'top') el.scrollTop = 0
    else if (target === 'bottom') el.scrollTop = el.scrollHeight
    else virtualizer.scrollToIndex(Math.max(0, target.index), { align: 'center' })
  }, [page, virtualizer])

  const focusIndex = line && page?.startLine ? line - page.startLine : -1
  const name = baseName(path)
  const gutter = page?.startLine && prefs.lineNumbers ? String(page.startLine + rows.length).length : 0
  const atStart = !!page && page.offset === 0
  const atEnd = !!page && page.eof
  const pct = page && page.size > 0 ? Math.min(100, Math.round((page.next_offset / page.size) * 100)) : 100

  return (
    <div className="flex min-h-0 min-w-0 flex-1 flex-col">
      <div className="flex flex-wrap items-center gap-2 border-b border-line bg-surface px-3 py-2">
        {page?.compressed ? <FileArchive className="size-4 shrink-0 text-fg-muted" /> : <FileText className="size-4 shrink-0 text-fg-muted" />}
        <div className="min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-2">
            <h2 className="truncate text-sm font-semibold text-fg" title={path}>{name}</h2>
            <CopyButton value={path} label="Copy path" size="xs" />
            {page?.compressed && <Badge size="sm" tone="info" title="Decompressed on the server as you page through it">gzip</Badge>}
          </div>
          <p className="truncate text-xs text-fg-muted">
            {page ? (
              <>
                {formatBytes(page.size)}
                {' · '}
                {page.startLine
                  ? rows.length ? `lines ${formatCount(page.startLine)}–${formatCount(page.startLine + rows.length - 1)}` : 'empty'
                  : `${formatCount(rows.length)} lines ending at ${pct}% of the file`}
                {atEnd && ' · end of file'}
              </>
            ) : busy === 'jump' ? (
              `Finding line ${formatCount(line ?? 0)}…${scanned ? ` (${formatCount(scanned)} lines read)` : ''}`
            ) : ' '}
          </p>
        </div>
        <div className="flex items-center gap-0.5" role="group" aria-label="Page through the file">
          <IconButton label="First page" onClick={() => move('first')} disabled={!page || atStart || !!busy}><ArrowUpToLine className="size-4" /></IconButton>
          <IconButton label="Previous page" onClick={() => move('prev')} disabled={!page || atStart || !!busy}><ChevronUp className="size-4" /></IconButton>
          <IconButton label="Next page" onClick={() => move('next')} disabled={!page || atEnd || !!busy}><ChevronDown className="size-4" /></IconButton>
          <IconButton label="Last page (end of file)" onClick={() => move('last')} disabled={!page || !!busy}><ArrowDownToLine className="size-4" /></IconButton>
          <span className="mx-1 h-5 w-px bg-line" aria-hidden />
          <IconButton label="Wrap long lines" active={wrap} aria-pressed={wrap} onClick={() => setWrap(w => !w)}><WrapText className="size-4" /></IconButton>
          <Popover
            label="Text size"
            width={220}
            trigger={({ open, toggle }) => (
              <IconButton label="Text size and line numbers" active={open} onClick={toggle}><ALargeSmall className="size-4" /></IconButton>
            )}
          >
            {() => (
              <div className="space-y-3 p-3">
                <div className="space-y-2">
                  <div className="text-xs font-medium text-fg-secondary">Text size</div>
                  <TextSizeControl value={prefs.textSize} onChange={textSize => setPrefs({ textSize })} />
                </div>
                <Checkbox className="text-sm" label="Line numbers" checked={prefs.lineNumbers} onChange={lineNumbers => setPrefs({ lineNumbers })} />
              </div>
            )}
          </Popover>
          <IconButton label="Striped rows" active={prefs.zebra} aria-pressed={prefs.zebra} onClick={() => setPrefs({ zebra: !prefs.zebra })}><Rows3 className="size-4" /></IconButton>
          <IconButton label="Reload this page" onClick={() => move('reload')} disabled={!page || !!busy}>
            {busy && busy !== 'jump' ? <SpinnerIcon /> : <RefreshCw className="size-4" />}
          </IconButton>
        </div>
        <ButtonLink
          size="sm"
          variant="ghost"
          leftIcon={<Radio />}
          to={`/tail?sources=${encodeURIComponent(sourceId)}&path=${encodeURIComponent(path)}`}
          title="Follow new lines written to this file"
        >
          Live tail
        </ButtonLink>
        {canDownload ? (
          <ButtonLink size="sm" leftIcon={<Download />} href={api.fileDownloadURL(sourceId, path)} download={name}>
            Download
          </ButtonLink>
        ) : (
          <ButtonLink size="sm" leftIcon={<Download />} disabled title="Downloading needs the operator role on this source">
            Download
          </ButtonLink>
        )}
      </div>

      {error != null && (
        <ErrorAlert
          error={error}
          onRetry={page ? () => setError(null) : () => { setError(null); setBusy(line ? 'jump' : 'last'); setAttempt(a => a + 1) }}
          title={page ? "Couldn't load that page" : "Couldn't open this file"}
          className="m-3"
        />
      )}

      {!page && busy && (
        <div className="space-y-2 p-4" aria-busy>
          {Array.from({ length: 14 }, (_, i) => <Skeleton.Line key={i} width={['w-3/4', 'w-1/2', 'w-5/6', 'w-2/3'][i % 4]} />)}
        </div>
      )}

      {page && rows.length === 0 && (
        <EmptyState compact icon={<FileText />} tone="neutral" title="This file is empty" description="Nothing has been written to it yet." />
      )}

      {page && rows.length > 0 && (
        <div
          ref={scrollRef}
          tabIndex={0}
          aria-label={`Contents of ${name}`}
          className={cn('log-surface log-scroll min-h-0 flex-1 outline-none', wrap ? 'overflow-y-auto overflow-x-hidden' : 'overflow-auto', busy && 'opacity-60')}
        >
          <div style={{ height: virtualizer.getTotalSize(), position: 'relative' }} className={cn('min-w-max font-mono', size.className)}>
            {virtualizer.getVirtualItems().map(it => (
              <div
                key={it.key}
                data-index={it.index}
                ref={wrap ? virtualizer.measureElement : undefined}
                style={{ position: 'absolute', top: 0, left: 0, right: 0, transform: `translateY(${it.start}px)`, height: wrap ? undefined : ROW_H, minHeight: ROW_H, lineHeight: `${ROW_H}px` }}
                className={cn('log-row flex items-start gap-3 px-3', it.index === focusIndex ? 'bg-accent-soft' : cn('hover:bg-hover', prefs.zebra && it.index % 2 === 1 && 'log-row-alt'))}
              >
                {gutter > 0 && (
                  <span className="shrink-0 select-none text-right text-fg-faint tabular-nums" style={{ width: `${gutter}ch` }}>
                    {(page.startLine ?? 0) + it.index}
                  </span>
                )}
                <span className={cn('min-w-0 flex-1 text-fg', wrap ? 'whitespace-pre-wrap break-all' : 'whitespace-pre')}>
                  <Highlighted text={rows[it.index]} re={highlight} />
                </span>
              </div>
            ))}
          </div>
        </div>
      )}

      {page && (!atStart || !atEnd) && (
        <div className="flex items-center justify-center gap-2 border-t border-line bg-surface px-3 py-1.5">
          <Button size="sm" variant="ghost" leftIcon={<ChevronUp />} onClick={() => move('prev')} disabled={atStart || !!busy}>Earlier lines</Button>
          <Button size="sm" variant="ghost" leftIcon={<ChevronDown />} onClick={() => move('next')} disabled={atEnd || !!busy}>Later lines</Button>
        </div>
      )}
    </div>
  )
}

function Highlighted({ text, re }: { text: string; re?: RegExp }) {
  if (!re || !text) return <>{text}</>
  const parts: React.ReactNode[] = []
  let last = 0
  re.lastIndex = 0
  for (let m = re.exec(text), n = 0; m && n < 200; m = re.exec(text), n++) {
    if (m[0] === '') { re.lastIndex++; continue }
    if (m.index > last) parts.push(text.slice(last, m.index))
    parts.push(<mark key={m.index} className="rounded-sm bg-warning-soft text-fg">{m[0]}</mark>)
    last = m.index + m[0].length
  }
  if (last < text.length) parts.push(text.slice(last))
  return <>{parts}</>
}
