import { useState } from 'react'
import { Box, Package, FileText, Layers, Plug, Plus, Server, Tags, Trash2 } from 'lucide-react'
import Dropdown from '../ui/Dropdown'
import Button from '../ui/Button'
import IconButton from '../ui/IconButton'
import EmptyState from '../ui/EmptyState'
import Tooltip from '../ui/Tooltip'
import { useToast } from '../ui/feedbackContext'
import { errorMessage } from '../../lib/api'
import { useCapabilities } from '../../lib/session'
import { describeRule } from '../../lib/products'
import { formatCount } from '../../lib/format'
import type { Product, ProductRule, ProductRuleKind } from '../../lib/types'
import { cn } from '../../lib/cn'
import AddRuleDialog from './AddRuleDialog'

const MENU_LABEL: Record<ProductRuleKind, string> = {
  namespace: 'Namespace',
  connection: 'Whole connection',
  agent: 'Whole agent',
  service: 'Service',
  source: 'Single sources…',
  labels: 'Label rule',
}

const KIND_ICON: Record<ProductRuleKind, React.FC<{ className?: string }>> = {
  namespace: Box,
  connection: Plug,
  agent: Server,
  service: Layers,
  source: FileText,
  labels: Tags,
}

interface Props {
  product: Product
  /** Replaces the product's rules; rejects with the API error. */
  saveRules: (rules: ProductRule[]) => Promise<void>
}

/** What's in a product: its rules, how many sources each adds, and adding or removing them. */
export default function RulesPanel({ product, saveRules }: Props) {
  const caps = useCapabilities()
  const toast = useToast()
  const [adding, setAdding] = useState<ProductRuleKind | null>(null)
  const [removing, setRemoving] = useState<string | null>(null)
  const rules = product.rules
  const editable = product.can_edit

  const kinds: ProductRuleKind[] = ['namespace', 'connection', 'agent', 'service', 'source', ...(caps.admin ? ['labels' as const] : [])]
  const addMenu = (
    <Dropdown
      width={300}
      align="end"
      trigger={<Button leftIcon={<Plus />}>Add</Button>}
      items={kinds.map(k => {
        const Icon = KIND_ICON[k]
        return { label: MENU_LABEL[k], icon: <Icon />, onClick: () => setAdding(k) }
      })}
    />
  )

  async function add(next: ProductRule[]) {
    await saveRules([...rules, ...next])
    setAdding(null)
    toast.success(next.length === 1 ? 'Added to the product' : `Added ${next.length} rules to the product`)
  }

  async function remove(r: ProductRule, key: string) {
    setRemoving(key)
    try {
      await saveRules(rules.filter(x => x !== r))
      toast.success('Removed from the product')
    } catch (err) {
      toast.error("Couldn't remove it", errorMessage(err))
    } finally {
      setRemoving(null)
    }
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="max-w-2xl">
          <h2 className="text-sm font-semibold text-fg">What's in this product</h2>
          <p className="mt-0.5 text-xs text-fg-muted">
            A source is in the product when any of these matches it. New workloads in a namespace or on a server join automatically,
            and the same namespace or source can be in other products too.
          </p>
        </div>
        {editable && rules.length > 0 && addMenu}
      </div>

      {rules.length === 0 ? (
        <EmptyState
          icon={<Package />}
          title="This product is empty"
          description={editable
            ? 'Add what it runs on: a namespace, a whole cluster or server connection, an agent, a service, or single sources.'
            : 'Nothing has been added yet. Its owners or an administrator can fill it in.'}
          action={editable ? addMenu : undefined}
        />
      ) : (
        <ul className="divide-y divide-line overflow-hidden rounded-card border border-line bg-surface shadow-sm">
          {rules.map((r, i) => {
            const d = describeRule(r)
            const Icon = KIND_ICON[r.kind]
            const key = r.id ?? `${i}`
            return (
              <li key={key} className="flex items-center gap-3 px-4 py-3">
                <span className="flex size-8 shrink-0 items-center justify-center rounded-control border border-line bg-surface-sunken text-fg-muted">
                  <Icon className="size-4" />
                </span>
                <div className="min-w-0 flex-1">
                  <div className="text-2xs font-medium uppercase tracking-wider text-fg-muted">{d.kind}</div>
                  <div className="flex min-w-0 flex-wrap items-baseline gap-x-2">
                    <span className={cn('truncate text-sm', d.mono && 'font-mono', d.hidden ? 'italic text-fg-muted' : 'text-fg')}>{d.title}</span>
                    {d.detail && <span className="text-xs text-fg-muted">{d.detail}</span>}
                  </div>
                  {r.note && <p className="mt-0.5 text-xs text-fg-secondary">{r.note}</p>}
                </div>
                <Tooltip content="Sources you can see that this adds">
                  <span className={cn('shrink-0 text-xs tabular-nums', r.matches ? 'text-fg-secondary' : 'text-fg-muted')}>
                    {formatCount(r.matches ?? 0)} {(r.matches ?? 0) === 1 ? 'source' : 'sources'}
                  </span>
                </Tooltip>
                {editable && (
                  <IconButton
                    label={`Remove ${d.kind.toLowerCase()} ${d.title}`}
                    variant="danger"
                    disabled={removing != null}
                    onClick={() => void remove(r, key)}
                  >
                    <Trash2 className="size-4" />
                  </IconButton>
                )}
              </li>
            )
          })}
        </ul>
      )}

      {adding && <AddRuleDialog kind={adding} onClose={() => setAdding(null)} onAdd={add} />}
    </div>
  )
}
