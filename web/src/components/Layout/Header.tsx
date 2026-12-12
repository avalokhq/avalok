import { useNavigate } from 'react-router-dom'
import { Keyboard, LogOut, Monitor, Moon, Search, Sun, UserRound } from 'lucide-react'
import { AvalokWordmark } from '../ui/AvalokLogo'
import SegmentedControl from '../ui/SegmentedControl'
import Dropdown from '../ui/Dropdown'
import Badge from '../ui/Badge'
import Kbd from '../ui/Kbd'
import type { Theme } from '../../lib/useTheme'
import { useSession } from '../../lib/session'

interface Props {
  theme: Theme
  onThemeChange: (t: Theme) => void
  onSearchOpen: () => void
}

function initials(name: string) {
  const parts = name.split(/[\s._@-]+/).filter(Boolean)
  return ((parts[0]?.[0] ?? '') + (parts[1]?.[0] ?? '')).toUpperCase() || '?'
}

const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform)

export default function Header({ theme, onThemeChange, onSearchOpen }: Props) {
  const { me, logout } = useSession()
  const navigate = useNavigate()
  const user = me.user
  const display = user.name || user.email
  const role = me.permissions.admin ? 'admin' : me.permissions.max_role || 'no access'

  return (
    <header className="flex h-14 shrink-0 items-center gap-4 border-b border-line bg-surface px-4">
      <button
        type="button"
        onClick={() => navigate('/')}
        aria-label="Avalok home"
        className="flex shrink-0 cursor-pointer items-center rounded-control px-1 py-1 transition-opacity hover:opacity-80"
      >
        <AvalokWordmark height={18} />
      </button>

      <div className="ml-auto flex shrink-0 items-center gap-2">
        <button
          type="button"
          onClick={onSearchOpen}
          aria-label="Search"
          aria-keyshortcuts="Control+K Meta+K"
          className="hidden h-8 w-64 cursor-pointer items-center gap-2 rounded-control border border-line bg-surface-sunken pl-2.5 pr-1.5 text-sm text-fg-faint transition-colors hover:border-line-strong hover:text-fg-muted md:flex"
        >
          <Search className="size-4 shrink-0" />
          <span className="flex-1 text-left">Search services, sources, settings…</span>
          <Kbd>{isMac ? '⌘K' : 'Ctrl K'}</Kbd>
        </button>

        <SegmentedControl
          label="Theme"
          size="sm"
          value={theme}
          onChange={onThemeChange}
          options={[
            { value: 'light', icon: <Sun />, title: 'Light' },
            { value: 'dark', icon: <Moon />, title: 'Dark' },
            { value: 'auto', icon: <Monitor />, title: 'Match system' },
          ]}
        />

        <Dropdown
          width={240}
          header={
            <div className="min-w-0">
              <div className="truncate text-sm font-medium text-fg">{display}</div>
              {user.name && <div className="truncate text-xs text-fg-muted">{user.email}</div>}
              <Badge tone={me.permissions.admin ? 'accent' : 'neutral'} size="sm" className="mt-2 capitalize">{role}</Badge>
            </div>
          }
          items={[
            { label: 'Profile & API tokens', icon: <UserRound />, onClick: () => navigate('/profile') },
            { label: 'Keyboard shortcuts', icon: <Keyboard />, onClick: () => window.dispatchEvent(new CustomEvent('avalok:shortcuts')) },
            { separator: true },
            { label: 'Sign out', icon: <LogOut />, onClick: () => void logout() },
          ]}
          trigger={
            <button
              type="button"
              aria-label={`Account: ${display}`}
              className="flex size-8 cursor-pointer items-center justify-center rounded-full border border-accent-line bg-accent-soft text-xs font-semibold text-accent transition-shadow hover:shadow-sm"
            >
              {initials(display)}
            </button>
          }
        />
      </div>
    </header>
  )
}
