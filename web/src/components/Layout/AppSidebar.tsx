import { useState } from 'react'
import { NavLink, useLocation } from 'react-router-dom'
import { FolderOpen, LayoutGrid, Package, PanelLeft, PanelLeftClose, Radio, Server, Shield } from 'lucide-react'
import Tooltip from '../ui/Tooltip'
import StatusIndicator from './StatusIndicator'
import { cn } from '../../lib/cn'
import { useCapabilities } from '../../lib/session'

interface NavItem {
  to: string
  label: string
  icon: React.FC<{ className?: string }>
  /** Extra path prefixes that highlight this item (e.g. /services/:id under Catalog). */
  match?: string[]
}

function getCollapsed(): boolean {
  return localStorage.getItem('avalok-sidebar-collapsed') === 'true'
}

export default function AppSidebar() {
  const [collapsed, setCollapsed] = useState(getCollapsed)
  const caps = useCapabilities()
  const { pathname } = useLocation()

  const observe: NavItem[] = [
    { to: '/products', label: 'Products', icon: Package },
    ...(caps.canViewCatalog ? [{ to: '/', label: 'Catalog', icon: LayoutGrid, match: ['/services'] }] : []),
    { to: '/tail', label: 'Live Tail', icon: Radio },
    { to: '/files', label: 'Files', icon: FolderOpen },
  ]
  const manage: NavItem[] = []
  if (caps.canViewFleet) manage.push({ to: '/fleet', label: 'Fleet', icon: Server })
  if (caps.adminArea) manage.push({ to: '/admin', label: 'Admin', icon: Shield })

  function toggleCollapse() {
    const next = !collapsed
    setCollapsed(next)
    localStorage.setItem('avalok-sidebar-collapsed', String(next))
  }

  function isActive(item: NavItem) {
    if (item.to === '/') return pathname === '/' || !!item.match?.some(m => pathname.startsWith(m))
    return pathname.startsWith(item.to)
  }

  function renderItem(item: NavItem) {
    const Icon = item.icon
    const active = isActive(item)
    const link = (
      <NavLink
        to={item.to}
        aria-current={active ? 'page' : undefined}
        aria-label={collapsed ? item.label : undefined}
        className={cn(
          'relative flex h-8 w-full items-center gap-2.5 rounded-control text-sm font-medium transition-colors',
          collapsed ? 'justify-center' : 'px-2.5',
          active ? 'bg-selected text-fg' : 'text-fg-secondary hover:bg-hover hover:text-fg',
        )}
      >
        {active && <span aria-hidden className="absolute inset-y-1.5 -left-2 w-0.5 rounded-full bg-accent" />}
        <Icon className={cn('size-4 shrink-0', active ? 'text-accent' : 'text-fg-muted')} />
        {!collapsed && <span className="truncate">{item.label}</span>}
      </NavLink>
    )
    return (
      <li key={item.to}>
        {collapsed ? <Tooltip content={item.label} side="right">{link}</Tooltip> : link}
      </li>
    )
  }

  function renderGroup(label: string, items: NavItem[]) {
    if (items.length === 0) return null
    return (
      <div>
        {collapsed ? (
          <div aria-hidden className="mx-2 mb-2 h-px bg-line" />
        ) : (
          <div className="mb-1 px-2.5 text-2xs font-semibold uppercase tracking-wider text-fg-faint">{label}</div>
        )}
        <ul className="flex flex-col gap-0.5 [&>li>span]:w-full">{items.map(renderItem)}</ul>
      </div>
    )
  }

  const collapseBtn = (
    <button
      type="button"
      onClick={toggleCollapse}
      aria-label={collapsed ? 'Expand sidebar' : 'Collapse sidebar'}
      className={cn(
        'flex h-8 w-full cursor-pointer items-center gap-2.5 rounded-control text-xs text-fg-muted transition-colors hover:bg-hover hover:text-fg',
        collapsed ? 'justify-center' : 'px-2.5',
      )}
    >
      {collapsed ? <PanelLeft className="size-4" /> : <PanelLeftClose className="size-4" />}
      {!collapsed && <span>Collapse</span>}
    </button>
  )

  return (
    <aside
      aria-label="Main navigation"
      className={cn(
        'flex h-full shrink-0 flex-col border-r border-line bg-surface transition-[width] duration-200 ease-out',
        collapsed ? 'w-14' : 'w-[232px]',
      )}
    >
      <nav className="flex flex-1 flex-col gap-5 overflow-y-auto overflow-x-hidden px-2 py-4">
        {renderGroup('Observe', observe)}
        {renderGroup('Manage', manage)}
      </nav>

      <div className="flex shrink-0 flex-col gap-0.5 border-t border-line px-2 py-2 [&>span]:w-full">
        <StatusIndicator collapsed={collapsed} />
        {collapsed ? <Tooltip content="Expand sidebar" side="right">{collapseBtn}</Tooltip> : collapseBtn}
      </div>
    </aside>
  )
}
