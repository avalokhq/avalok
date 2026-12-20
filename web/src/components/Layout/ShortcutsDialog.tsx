import Modal from '../ui/Modal'
import Kbd from '../ui/Kbd'

const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent)
const MOD = isMac ? '⌘' : 'Ctrl'

const GROUPS: { title: string; items: { keys: string[][]; what: string }[] }[] = [
  {
    title: 'Everywhere',
    items: [
      { keys: [[MOD, 'K']], what: 'Search services, sources, pages and settings' },
      { keys: [['?']], what: 'Show these shortcuts' },
      { keys: [['Esc']], what: 'Close a dialog, drawer or menu' },
    ],
  },
  {
    title: 'Live tail',
    items: [
      { keys: [['/'], [MOD, 'F']], what: 'Filter lines in the active pane' },
      { keys: [['Space']], what: 'Pause or resume the active pane' },
      { keys: [['End']], what: 'Jump to the latest line and follow' },
      { keys: [['Esc']], what: 'Clear the filter and leave the box' },
      { keys: [['↑'], ['↓']], what: 'Move the selected line (click a line to select it)' },
      { keys: [['Enter']], what: 'Open or close the selected JSON line' },
    ],
  },
  {
    title: 'Lists and search',
    items: [
      { keys: [['↑'], ['↓']], what: 'Move through search results' },
      { keys: [['Enter']], what: 'Open the selected result' },
      { keys: [['←'], ['→']], what: 'Switch tabs when a tab has focus' },
    ],
  },
]

/** Keyboard shortcuts reference, opened with `?` or from the header menu. */
export default function ShortcutsDialog({ onClose }: { onClose: () => void }) {
  return (
    <Modal title="Keyboard shortcuts" size="md" onClose={onClose}>
      <div className="space-y-5">
        {GROUPS.map(g => (
          <section key={g.title}>
            <h3 className="mb-2 text-xs font-semibold tracking-wide text-fg-muted uppercase">{g.title}</h3>
            <ul className="divide-y divide-line rounded-card border border-line">
              {g.items.map(it => (
                <li key={it.what} className="flex items-center justify-between gap-4 px-3 py-2">
                  <span className="text-sm text-fg">{it.what}</span>
                  <span className="flex shrink-0 items-center gap-1.5 text-xs text-fg-muted">
                    {it.keys.map((combo, i) => (
                      <span key={i} className="flex items-center gap-1">
                        {i > 0 && <span>or</span>}
                        {combo.map(k => <Kbd key={k}>{k}</Kbd>)}
                      </span>
                    ))}
                  </span>
                </li>
              ))}
            </ul>
          </section>
        ))}
      </div>
    </Modal>
  )
}
