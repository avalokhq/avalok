import { useEffect, useState } from 'react'
import { Outlet } from 'react-router-dom'
import AppSidebar from './AppSidebar'
import Header from './Header'
import SearchDialog from './SearchDialog'
import ShortcutsDialog from './ShortcutsDialog'
import { useTheme } from '../../lib/useTheme'

/** Signed-in frame: header, sidebar, routed page, global search (Ctrl/Cmd+K) and shortcuts help (?). */
export default function AppShell() {
  const { theme, setTheme } = useTheme()
  const [searchOpen, setSearchOpen] = useState(false)
  const [shortcutsOpen, setShortcutsOpen] = useState(false)

  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        setSearchOpen(o => !o)
        return
      }
      const t = e.target as HTMLElement | null
      const typing = !!t && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName))
      if (e.key === '?' && !typing && !e.ctrlKey && !e.metaKey) {
        e.preventDefault()
        setShortcutsOpen(true)
      }
    }
    const openShortcuts = () => setShortcutsOpen(true)
    window.addEventListener('keydown', onKey)
    window.addEventListener('avalok:shortcuts', openShortcuts)
    return () => {
      window.removeEventListener('keydown', onKey)
      window.removeEventListener('avalok:shortcuts', openShortcuts)
    }
  }, [])

  return (
    <div className="flex h-screen flex-col overflow-hidden bg-canvas">
      <a href="#main" className="sr-only focus:not-sr-only focus:absolute focus:left-2 focus:top-2 focus:z-50 focus:rounded-control focus:bg-surface-raised focus:px-3 focus:py-2 focus:text-sm focus:shadow-md">
        Skip to content
      </a>
      <Header theme={theme} onThemeChange={setTheme} onSearchOpen={() => setSearchOpen(true)} />
      <div className="flex min-h-0 flex-1">
        <AppSidebar />
        <main id="main" className="flex min-w-0 flex-1 flex-col overflow-hidden">
          <Outlet />
        </main>
      </div>
      {searchOpen && <SearchDialog onClose={() => setSearchOpen(false)} />}
      {shortcutsOpen && <ShortcutsDialog onClose={() => setShortcutsOpen(false)} />}
    </div>
  )
}
