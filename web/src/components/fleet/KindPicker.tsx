import { ChevronRight, Plug } from 'lucide-react'
import type { KindSchema } from '../../lib/types'
import Modal from '../ui/Modal'
import Skeleton from '../ui/Skeleton'
import EmptyState from '../ui/EmptyState'
import ProviderIcon from '../ui/ProviderIcon'
import { ErrorAlert } from '../forms/QueryState'
import { CATEGORY_LABELS, categoryLabel, groupKinds, useConnectionKinds } from './fleetData'

interface KindPickerProps {
  onPick: (kind: KindSchema) => void
  onClose: () => void
}

/** Step 1 of "Add connection": choose what to connect to, grouped by category. */
export default function KindPicker({ onPick, onClose }: KindPickerProps) {
  const kinds = useConnectionKinds()
  const groups = groupKinds(kinds.data ?? [])

  return (
    <Modal
      title="Add connection"
      description="Pick where your logs live. You'll fill in the details next and can test before saving."
      size="lg"
      onClose={onClose}
    >
      {kinds.error ? (
        <ErrorAlert error={kinds.error} onRetry={kinds.refetch} title="Couldn't load connection types" />
      ) : kinds.loading ? (
        <div className="grid gap-3 sm:grid-cols-2">
          {Array.from({ length: 4 }, (_, i) => <Skeleton key={i} className="h-20 rounded-card" />)}
        </div>
      ) : groups.length === 0 ? (
        <EmptyState compact icon={<Plug />} title="No connection types available" description="This server doesn't offer any connection types. Check the server version and logs." />
      ) : (
        <div className="flex flex-col gap-6">
          {groups.map(g => (
            <section key={g.category} aria-labelledby={`kind-group-${g.category}`}>
              <h3 id={`kind-group-${g.category}`} className="text-2xs font-semibold uppercase tracking-wider text-fg-muted">
                {categoryLabel(g.category)}
              </h3>
              {CATEGORY_LABELS[g.category] && <p className="mt-0.5 text-xs text-fg-muted">{CATEGORY_LABELS[g.category].description}</p>}
              <div className="mt-3 grid gap-3 sm:grid-cols-2">
                {g.kinds.map(k => (
                  <button
                    key={k.kind}
                    type="button"
                    onClick={() => onPick(k)}
                    className="group flex cursor-pointer items-start gap-3 rounded-card border border-line bg-surface p-4 text-left shadow-sm transition-[box-shadow,border-color,transform] duration-150 hover:-translate-y-px hover:border-line-strong hover:shadow-md"
                  >
                    <span className="flex size-9 shrink-0 items-center justify-center rounded-control border border-line bg-surface-sunken">
                      <ProviderIcon provider={k.kind} className="size-5" />
                    </span>
                    <span className="min-w-0 flex-1">
                      <span className="block text-sm font-semibold text-fg">{k.display_name}</span>
                      <span className="mt-0.5 block text-xs text-fg-muted">{k.description}</span>
                    </span>
                    <ChevronRight aria-hidden className="mt-0.5 size-4 shrink-0 text-fg-faint transition-transform duration-150 group-hover:translate-x-0.5" />
                  </button>
                ))}
              </div>
            </section>
          ))}
        </div>
      )}
    </Modal>
  )
}
