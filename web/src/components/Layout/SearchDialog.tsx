import { useEffect, useId, useMemo, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { useNavigate } from 'react-router-dom'
import {
  ArrowRight, Boxes, CornerDownLeft, FileCog, Keyboard, LayoutGrid, LogOut, Package, Radio, Search, Settings2, Zap,
} from 'lucide-react'
import Kbd from '../ui/Kbd'
import HealthBadge from '../ui/HealthBadge'
import ProviderIcon from '../ui/ProviderIcon'
import { SpinnerIcon } from '../ui/Spinner'
import { api, errorMessage } from '../../lib/api'
import { useCapabilities, useSession } from '../../lib/session'
import { useDebouncedValue } from '../../lib/useDebouncedValue'
import { STATIC_ENTRIES, allowed, scoreEntry, type StaticEntry } from '../../lib/searchIndex'
import { sourceKindName } from '../../lib/providers'
import { rememberSourceName } from '../../lib/sourceNames'
import type { Product, Service, Source } from '../../lib/types'
import { cn } from '../../lib/cn'

interface Item {
  key: string
  group: string
  title: string
  subtitle?: string
  icon: React.ReactNode
  trailing?: React.ReactNode
  run: () => void
}

const API_LIMIT = 6

/** Ctrl/Cmd+K: search services and sources on the server, plus pages, tabs, settings and actions. */
export default function SearchDialog({ onClose }: { onClose: () => void }) {
  const navigate = useNavigate()
  const caps = useCapabilities()
  const { me, logout } = useSession()
  const [q, setQ] = useState('')
  const debounced = useDebouncedValue(q.trim(), 150)
  const [remote, setRemote] = useState<{ q: string; products: Product[]; services: Service[]; sources: Source[]; error?: string }>({ q: '', products: [], services: [], sources: [] })
  const [active, setActive] = useState(0)
  const listRef = useRef<HTMLDivElement>(null)
  const [restoreTo] = useState(() => document.activeElement as HTMLElement | null)
  const listId = useId()

  useEffect(() => () => restoreTo?.focus?.(), [restoreTo])

  // Server-side search; results are tagged with their query so stale ones never show.
  useEffect(() => {
    if (!debounced) return
    const ctl = new AbortController()
    Promise.allSettled([
      api.listServices({ q: debounced, limit: API_LIMIT }, ctl.signal),
      api.listSources({ q: debounced, limit: API_LIMIT }, ctl.signal),
      api.listProducts({ q: debounced }),
    ]).then(([svc, src, prod]) => {
      if (ctl.signal.aborted) return
      const failed = [svc, src, prod].find(r => r.status === 'rejected') as PromiseRejectedResult | undefined
      setRemote({
        q: debounced,
        products: prod.status === 'fulfilled' ? (prod.value.items ?? []).slice(0, API_LIMIT) : [],
        services: svc.status === 'fulfilled' ? svc.value.items ?? [] : [],
        sources: src.status === 'fulfilled' ? src.value.items ?? [] : [],
        error: failed ? errorMessage(failed.reason) : undefined,
      })
    })
    return () => ctl.abort()
  }, [debounced])

  const searching = !!debounced && remote.q !== debounced
  const fresh = !!debounced && remote.q === debounced

  const items = useMemo<Item[]>(() => {
    const go = (to: string) => () => { onClose(); navigate(to) }
    const isLocal = me.user.provider_kind === 'local'
    const statics = STATIC_ENTRIES
      .filter(e => allowed(e, caps, isLocal))
      .map(e => ({ e, score: q.trim() ? scoreEntry(q, e) : 1 }))
      .filter(x => x.score > 0)
      .sort((a, b) => b.score - a.score)
      .slice(0, q.trim() ? 8 : 9)
      .map(({ e }): Item => ({
        key: e.id,
        group: q.trim() ? 'Pages and settings' : 'Jump to',
        title: e.title,
        subtitle: e.section,
        icon: staticIcon(e),
        run: e.action === 'shortcuts'
          ? () => { onClose(); window.dispatchEvent(new Event('avalok:shortcuts')) }
          : e.action === 'logout'
            ? () => { onClose(); void logout() }
            : go(e.to ?? '/'),
      }))

    const out: Item[] = []
    if (fresh) {
      for (const p of remote.products) {
        out.push({
          key: `prod:${p.id}`,
          group: 'Products',
          title: p.display_name || p.name,
          subtitle: `${p.stats?.sources ?? 0} ${(p.stats?.sources ?? 0) === 1 ? 'source' : 'sources'}${p.display_name ? ` · ${p.name}` : ''}`,
          icon: <Package className="size-4" />,
          run: go(`/products/${encodeURIComponent(p.id)}`),
        })
      }
      for (const s of remote.services) {
        out.push({
          key: `svc:${s.id}`,
          group: 'Services',
          title: s.display_name || s.name,
          subtitle: `${s.source_count} ${s.source_count === 1 ? 'source' : 'sources'}${s.display_name ? ` · ${s.name}` : ''}`,
          icon: <Boxes className="size-4" />,
          trailing: <HealthBadge status={s.status} size="sm" />,
          run: go(`/services/${encodeURIComponent(s.id)}`),
        })
      }
      for (const s of remote.sources) {
        out.push({
          key: `src:${s.id}`,
          group: 'Sources · opens live tail',
          title: s.name,
          subtitle: sourceKindName(s.kind),
          icon: <ProviderIcon provider={s.kind} />,
          trailing: <HealthBadge status={s.status} size="sm" />,
          run: () => { rememberSourceName(s.id, s.name); go(`/tail?sources=${encodeURIComponent(s.id)}`)() },
        })
      }
    }
    return [...out, ...statics]
  }, [q, fresh, remote, caps, me.user.provider_kind, navigate, onClose, logout])

  const current = Math.min(active, Math.max(0, items.length - 1))

  useEffect(() => {
    listRef.current?.querySelector('[data-active="true"]')?.scrollIntoView({ block: 'nearest' })
  }, [current])

  function onKey(e: React.KeyboardEvent) {
    if (e.key === 'Escape') { e.preventDefault(); onClose() }
    else if (e.key === 'ArrowDown') { e.preventDefault(); setActive((current + 1) % Math.max(items.length, 1)) }
    else if (e.key === 'ArrowUp') { e.preventDefault(); setActive((current - 1 + items.length) % Math.max(items.length, 1)) }
    else if (e.key === 'Home' && e.ctrlKey) { e.preventDefault(); setActive(0) }
    else if (e.key === 'End' && e.ctrlKey) { e.preventDefault(); setActive(items.length - 1) }
    else if (e.key === 'Enter') { e.preventDefault(); items[current]?.run() }
    else if (e.key === 'Tab') e.preventDefault()
  }

  let lastGroup = ''
  return createPortal(
    <div
      className="fixed inset-0 z-50 flex items-start justify-center bg-overlay p-4 pt-[12vh] backdrop-blur-md animate-fade-in"
      onMouseDown={e => { if (e.target === e.currentTarget) onClose() }}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-label="Search"
        className="flex max-h-[70vh] w-full max-w-2xl flex-col overflow-hidden rounded-overlay border border-line bg-surface-raised shadow-lg animate-scale-in"
        onKeyDown={onKey}
      >
        <div className="flex items-center gap-3 border-b border-line px-4">
          {searching ? <SpinnerIcon className="text-fg-muted" /> : <Search className="size-4 shrink-0 text-fg-muted" />}
          <input
            autoFocus
            value={q}
            onChange={e => { setQ(e.target.value); setActive(0) }}
            placeholder="Search services, sources, pages and settings…"
            aria-label="Search"
            role="combobox"
            aria-expanded="true"
            aria-controls={listId}
            aria-activedescendant={items[current] ? `${listId}-${current}` : undefined}
            aria-autocomplete="list"
            className="h-12 min-w-0 flex-1 bg-transparent text-base text-fg outline-none placeholder:text-fg-faint focus-visible:outline-none"
          />
          <Kbd>Esc</Kbd>
        </div>

        <div ref={listRef} id={listId} role="listbox" aria-label="Results" className="min-h-0 flex-1 overflow-auto p-2">
          {remote.error && fresh && (
            <p className="px-3 py-2 text-xs text-danger">Couldn't search services and sources: {remote.error}</p>
          )}
          {items.length === 0 && !searching && (
            <div className="px-3 py-10 text-center">
              <p className="text-sm font-medium text-fg">Nothing matches “{q.trim()}”</p>
              <p className="mt-1 text-xs text-fg-muted">Try a service name, a label value, or a page like “audit”.</p>
            </div>
          )}
          {items.map((it, i) => {
            const header = it.group !== lastGroup ? it.group : null
            lastGroup = it.group
            return (
              <div key={it.key}>
                {header && <div className="px-3 pt-3 pb-1 text-2xs font-semibold tracking-wide text-fg-muted uppercase first:pt-1">{header}</div>}
                <div
                  id={`${listId}-${i}`}
                  role="option"
                  aria-selected={i === current}
                  data-active={i === current}
                  onMouseMove={() => { if (i !== current) setActive(i) }}
                  onClick={it.run}
                  className={cn(
                    'flex cursor-pointer items-center gap-3 rounded-control px-3 py-2 transition-colors',
                    i === current ? 'bg-accent-soft' : 'hover:bg-hover',
                  )}
                >
                  <span className={cn('flex size-7 shrink-0 items-center justify-center rounded-control border border-line bg-surface', i === current ? 'text-accent' : 'text-fg-muted')}>
                    {it.icon}
                  </span>
                  <div className="min-w-0 flex-1">
                    <div className="truncate text-sm text-fg">{it.title}</div>
                    {it.subtitle && <div className="truncate text-xs text-fg-muted">{it.subtitle}</div>}
                  </div>
                  {it.trailing}
                  {i === current && <CornerDownLeft className="size-3.5 shrink-0 text-fg-muted" aria-hidden />}
                </div>
              </div>
            )
          })}
        </div>

        <div className="flex items-center gap-4 border-t border-line bg-surface-sunken px-4 py-2 text-xs text-fg-muted">
          <span className="flex items-center gap-1"><Kbd>↑</Kbd><Kbd>↓</Kbd> move</span>
          <span className="flex items-center gap-1"><Kbd>Enter</Kbd> open</span>
          <span className="ml-auto flex items-center gap-1"><Kbd>?</Kbd> all shortcuts</span>
        </div>
      </div>
    </div>,
    document.body,
  )
}

function staticIcon(e: StaticEntry): React.ReactNode {
  if (e.action === 'shortcuts') return <Keyboard className="size-4" />
  if (e.action === 'logout') return <LogOut className="size-4" />
  if (e.id === 'tail') return <Radio className="size-4" />
  if (e.id === 'catalog') return <LayoutGrid className="size-4" />
  if (e.id === 'products') return <Package className="size-4" />
  if (e.kind === 'setting') return <Settings2 className="size-4" />
  if (e.kind === 'action') return <Zap className="size-4" />
  if (e.section.startsWith('Admin')) return <FileCog className="size-4" />
  return <ArrowRight className="size-4" />
}
