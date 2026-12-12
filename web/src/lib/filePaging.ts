import { api } from './api'
import type { FilePage } from './types'

/**
 * File pages are addressed by BYTE offsets (connector.FilePage): `offset` is where the page
 * starts and `next_offset` where the next one does; `offset=-1` reads the last N lines.
 * The server can't read backwards, so "previous page" uses the offsets we've visited and, from
 * the tail or after a jump, reads an earlier byte window and trims it to whole lines.
 */

export const PAGE_LINES = 1000
/** Biggest page the server serves (lines). */
const MAX_LINES = 5000
/** Stop scanning for a search hit's line after this many requests. */
export const MAX_SCAN_PAGES = 60

export interface ViewPage extends FilePage {
  /** 1-based number of the first line, when known (paging forward from the start). */
  startLine?: number
}

const enc = new TextEncoder()
const byteLen = (s: string) => enc.encode(s).length

/**
 * The page that ends right before `page` starts, at most `want` lines.
 * Reads a byte window ending at page.offset, drops the (probably partial) first line,
 * and locates line boundaries from the returned byte count.
 */
export async function readBefore(sourceId: string, path: string, page: ViewPage, want = PAGE_LINES): Promise<ViewPage> {
  const end = page.offset
  const pageBytes = Math.max(page.next_offset - page.offset, 1)
  // Average line length on this page × lines wanted, with headroom; at least 64 KiB.
  const avg = page.lines.length ? pageBytes / page.lines.length : 200
  const span = Math.max(64 << 10, Math.ceil(avg * want * 1.5))
  const start = Math.max(0, end - span)

  const kept: { off: number; text: string }[] = []
  let raw: FilePage | undefined
  let from = start
  // Usually one request; more if the window held more lines than one page can carry.
  for (let round = 0; round < 8 && from < end; round++) {
    raw = await api.readFile(sourceId, path, from, MAX_LINES)
    if (raw.lines.length === 0) break
    const lens = raw.lines.map(byteLen)
    const content = lens.reduce((a, b) => a + b, 0)
    // Newline width (\n or \r\n), measured from what the server consumed.
    const nl = Math.min(2, Math.max(1, Math.round((raw.next_offset - raw.offset - content) / raw.lines.length)))
    let pos = raw.offset
    for (let i = 0; i < raw.lines.length && pos < end; i++) {
      // The very first line of the window probably starts mid-line.
      if (round > 0 || i > 0 || start === 0) kept.push({ off: pos, text: raw.lines[i] })
      pos += lens[i] + nl
    }
    if (kept.length > want * 4) kept.splice(0, kept.length - want)
    from = raw.next_offset
  }
  if (!raw) raw = page
  const slice = kept.slice(-want)
  const offset = slice.length ? slice[0].off : end
  return {
    ...raw,
    offset,
    next_offset: end,
    eof: false,
    lines: slice.map(k => k.text),
    startLine: page.startLine != null ? page.startLine - slice.length : offset === 0 ? 1 : undefined,
  }
}

/**
 * Reads forward from the start until the page holding `line` (1-based). Search hits only carry
 * line numbers, so this is how we turn one into a byte offset.
 */
export async function readToLine(
  sourceId: string,
  path: string,
  line: number,
  onProgress: (scanned: number) => void,
  signal: { cancelled: boolean },
): Promise<ViewPage> {
  let offset = 0
  let startLine = 1
  for (let i = 0; i < MAX_SCAN_PAGES; i++) {
    const p = await api.readFile(sourceId, path, offset, MAX_LINES)
    if (signal.cancelled) throw new DOMException('cancelled', 'AbortError')
    if (line < startLine + p.lines.length || p.eof || p.lines.length === 0) return { ...p, startLine }
    startLine += p.lines.length
    offset = p.next_offset
    onProgress(startLine - 1)
  }
  throw new Error(`Line ${line.toLocaleString()} is more than ${(MAX_SCAN_PAGES * MAX_LINES).toLocaleString()} lines into the file. Download the file to see it.`)
}

/** Splits a listing path into clickable breadcrumbs, keeping its separators (`/`, `\`, trailing `/`). */
export function breadcrumbs(path: string): { name: string; path: string }[] {
  const out: { name: string; path: string }[] = []
  const re = /[^/\\]+[/\\]?/g
  let m: RegExpExecArray | null
  while ((m = re.exec(path))) {
    out.push({ name: m[0].replace(/[/\\]$/, ''), path: path.slice(0, m.index + m[0].length) })
  }
  return out
}

/** Folder that contains `file`, in the same style as the listing paths. */
export function parentOf(file: string): string {
  const i = Math.max(file.lastIndexOf('/', file.length - 2), file.lastIndexOf('\\', file.length - 2))
  return i < 0 ? '' : file.slice(0, i + 1)
}

export function baseName(file: string): string {
  return file.replace(/[/\\]+$/, '').split(/[/\\]/).pop() || file
}
