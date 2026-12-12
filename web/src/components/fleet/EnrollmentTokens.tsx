import { useState } from 'react'
import { Ticket, Trash2 } from 'lucide-react'
import { api, errorMessage, itemsOf } from '../../lib/api'
import { invalidate, useQuery } from '../../lib/query'
import { formatDateTime, formatRelative } from '../../lib/format'
import type { EnrollmentToken } from '../../lib/types'
import Section from '../ui/Section'
import DataTable, { type Column } from '../ui/DataTable'
import EmptyState from '../ui/EmptyState'
import Badge from '../ui/Badge'
import LabelList from '../ui/LabelList'
import IconButton from '../ui/IconButton'
import Button from '../ui/Button'
import { useConfirm, useToast } from '../ui/feedbackContext'

function tokenState(t: EnrollmentToken): { label: string; tone: 'success' | 'neutral' | 'danger' } {
  if (t.expires_at && new Date(t.expires_at).getTime() < Date.now()) return { label: 'Expired', tone: 'danger' }
  if (t.max_uses > 0 && t.uses >= t.max_uses) return { label: 'Used up', tone: 'neutral' }
  return { label: 'Active', tone: 'success' }
}

/** Admin list of enrollment tokens with revoke. Revoking stops new enrollments only. */
export default function EnrollmentTokens({ onEnroll }: { onEnroll: () => void }) {
  const confirm = useConfirm()
  const toast = useToast()
  const list = useQuery(['enrollment-tokens'], () => api.listEnrollmentTokens())
  const tokens = itemsOf(list.data)
  const [busy, setBusy] = useState<string | null>(null)

  async function revoke(t: EnrollmentToken) {
    const ok = await confirm({
      title: `Revoke token “${t.name}”?`,
      description: 'New machines can no longer enroll with it, and install commands that contain it stop working. Agents that already enrolled stay connected.',
      confirmLabel: 'Revoke token',
      danger: true,
    })
    if (!ok) return
    setBusy(t.id)
    try {
      await api.deleteEnrollmentToken(t.id)
      toast.success('Token revoked', t.name)
      invalidate('enrollment-tokens')
    } catch (err) {
      toast.error("Couldn't revoke the token", errorMessage(err))
    } finally {
      setBusy(null)
    }
  }

  const columns: Column<EnrollmentToken>[] = [
    {
      key: 'name',
      header: 'Name',
      sortValue: t => t.name.toLowerCase(),
      render: t => (
        <div className="min-w-0">
          <div className="truncate font-medium text-fg">{t.name}</div>
          <div className="font-mono text-2xs text-fg-muted">{t.prefix}…</div>
        </div>
      ),
    },
    {
      key: 'state',
      header: 'State',
      render: t => {
        const s = tokenState(t)
        return <Badge tone={s.tone} dot>{s.label}</Badge>
      },
    },
    {
      key: 'uses',
      header: 'Uses',
      numeric: true,
      sortValue: t => t.uses,
      render: t => <span className="text-fg-secondary">{t.uses} / {t.max_uses > 0 ? t.max_uses : '∞'}</span>,
    },
    {
      key: 'expires',
      header: 'Expires',
      sortValue: t => t.expires_at ?? '9999',
      render: t => t.expires_at
        ? <span className="text-fg-secondary tabular-nums" title={formatDateTime(t.expires_at)}>{formatRelative(t.expires_at)}</span>
        : <span className="text-fg-muted">Never</span>,
    },
    { key: 'labels', header: 'Labels', render: t => <LabelList labels={t.labels} max={3} /> },
    {
      key: 'created',
      header: 'Created',
      sortValue: t => t.created_at,
      render: t => (
        <span className="text-fg-secondary tabular-nums" title={formatDateTime(t.created_at)}>
          {formatRelative(t.created_at)}
          {t.created_by && <span className="block text-xs text-fg-muted">by {t.created_by}</span>}
        </span>
      ),
    },
    {
      key: 'actions',
      header: <span className="sr-only">Actions</span>,
      align: 'right',
      render: t => (
        <IconButton label={`Revoke ${t.name}`} variant="danger" disabled={busy === t.id} onClick={() => void revoke(t)}>
          <Trash2 className="size-4" />
        </IconButton>
      ),
    },
  ]

  return (
    <Section
      title="Enrollment tokens"
      description="One-time passwords machines use to join. Revoking a token stops new enrollments; agents that already joined keep working."
    >
      <DataTable
        columns={columns}
        data={tokens}
        keyFn={t => t.id}
        loading={list.loading}
        error={list.error ? errorMessage(list.error) : null}
        onRetry={list.refetch}
        initialSort={{ key: 'created', dir: 'desc' }}
        empty={
          <EmptyState
            compact
            icon={<Ticket />}
            title="No enrollment tokens"
            description="Create one to get an install command for your servers."
            action={<Button variant="secondary" onClick={onEnroll}>Enroll agents</Button>}
          />
        }
      />
    </Section>
  )
}
