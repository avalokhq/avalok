import { useState } from 'react'
import { KeyRound, Plus, Trash2 } from 'lucide-react'
import Section from '../ui/Section'
import Button from '../ui/Button'
import IconButton from '../ui/IconButton'
import Badge from '../ui/Badge'
import Modal from '../ui/Modal'
import Alert from '../ui/Alert'
import EmptyState from '../ui/EmptyState'
import Skeleton from '../ui/Skeleton'
import FormField from '../ui/FormField'
import Input, { Select } from '../ui/Input'
import { CopyField } from '../ui/CopyButton'
import { useConfirm, useToast } from '../ui/feedbackContext'
import { ErrorAlert } from '../forms/QueryState'
import { api, ApiError, errorMessage, itemsOf } from '../../lib/api'
import { useQuery } from '../../lib/query'
import { formatDateTime, formatRelative } from '../../lib/format'
import type { APIToken } from '../../lib/types'

const EXPIRY = [
  { days: 30, label: '30 days' },
  { days: 90, label: '90 days' },
  { days: 365, label: '1 year' },
  { days: 0, label: 'Never' },
]

/** Personal API tokens: act as you from scripts and CI, with your teams' access. */
export default function ApiTokens() {
  const tokens = useQuery(['me', 'tokens'], api.listTokens)
  const [creating, setCreating] = useState(false)
  const confirm = useConfirm()
  const toast = useToast()
  const items = itemsOf<APIToken>(tokens.data)

  async function revoke(t: APIToken) {
    const ok = await confirm({
      title: `Revoke "${t.name}"?`,
      description: 'Scripts using this token stop working right away. This cannot be undone.',
      confirmLabel: 'Revoke token',
      danger: true,
    })
    if (!ok) return
    try {
      await api.deleteToken(t.id)
      toast.success('Token revoked')
      tokens.refetch()
    } catch (err) {
      toast.error("Couldn't revoke the token", errorMessage(err))
    }
  }

  return (
    <Section
      title="API tokens"
      description="Use a token from scripts and CI to call the API as you, with the same access your teams give you."
      actions={<Button leftIcon={<Plus />} onClick={() => setCreating(true)}>New token</Button>}
    >
      <div className="overflow-hidden rounded-card border border-line bg-surface shadow-sm">
        {tokens.loading && !tokens.data && (
          <div className="space-y-3 p-4">{Array.from({ length: 3 }, (_, i) => <Skeleton.Line key={i} width={i ? 'w-1/2' : 'w-2/3'} />)}</div>
        )}
        {tokens.error != null && !tokens.data && <ErrorAlert error={tokens.error} onRetry={tokens.refetch} className="m-3" title="Couldn't load your tokens" />}
        {tokens.data && items.length === 0 && (
          <EmptyState
            compact
            tone="neutral"
            icon={<KeyRound />}
            title="No API tokens"
            description="Create one to call the Avalok API with curl or from a pipeline."
            action={<Button size="sm" leftIcon={<Plus />} onClick={() => setCreating(true)}>New token</Button>}
          />
        )}
        {items.length > 0 && (
          <ul className="divide-y divide-line">
            {items.map(t => {
              const expired = !!t.expires_at && new Date(t.expires_at).getTime() < Date.now()
              return (
                <li key={t.id} className="flex items-center gap-3 px-4 py-3">
                  <KeyRound className="size-4 shrink-0 text-fg-muted" />
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-2">
                      <span className="truncate text-sm font-medium text-fg">{t.name}</span>
                      <code className="font-mono text-xs text-fg-muted">{t.prefix}…</code>
                      {expired && <Badge size="sm" tone="danger">Expired</Badge>}
                    </div>
                    <div className="mt-0.5 text-xs text-fg-muted">
                      Created {formatRelative(t.created_at)}
                      {' · '}
                      {t.last_used_at ? `last used ${formatRelative(t.last_used_at)}` : 'never used'}
                      {' · '}
                      {t.expires_at
                        ? <span title={formatDateTime(t.expires_at)}>{expired ? 'expired' : 'expires'} {formatRelative(t.expires_at)}</span>
                        : 'never expires'}
                    </div>
                  </div>
                  <IconButton label={`Revoke ${t.name}`} variant="danger" onClick={() => revoke(t)}>
                    <Trash2 className="size-4" />
                  </IconButton>
                </li>
              )
            })}
          </ul>
        )}
      </div>
      {creating && <CreateTokenDialog onClose={() => setCreating(false)} onCreated={tokens.refetch} />}
    </Section>
  )
}

function CreateTokenDialog({ onClose, onCreated }: { onClose: () => void; onCreated: () => void }) {
  const [name, setName] = useState('')
  const [days, setDays] = useState(90)
  const [error, setError] = useState<unknown>(null)
  const [pending, setPending] = useState(false)
  const [plaintext, setPlaintext] = useState<string | null>(null)

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    if (!name.trim()) return
    setPending(true)
    setError(null)
    try {
      const res = await api.createToken(name.trim(), days || undefined)
      setPlaintext(res.plaintext)
      onCreated()
    } catch (err) {
      setError(err)
    } finally {
      setPending(false)
    }
  }

  if (plaintext) {
    return (
      <Modal
        title="Copy your new token"
        dismissible={false}
        size="md"
        onClose={onClose}
        footer={<Button variant="primary" onClick={onClose}>Done</Button>}
      >
        <div className="space-y-4">
          <Alert tone="warning">This is the only time the token is shown. Store it somewhere safe, like your CI's secret store.</Alert>
          <CopyField value={plaintext} label="Token" secret />
          <CopyField value={`curl -H "Authorization: Bearer ${plaintext}" ${location.origin}/api/v1/me`} label="Try it" block />
        </div>
      </Modal>
    )
  }

  const nameError = error instanceof ApiError ? error.fieldErrors.name : undefined
  return (
    <Modal
      title="New API token"
      description="The token gets your access: the same teams and roles you have now."
      size="sm"
      onClose={onClose}
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>Cancel</Button>
          <Button type="submit" form="create-token" variant="primary" loading={pending} disabled={!name.trim()}>Create token</Button>
        </>
      }
    >
      <form id="create-token" onSubmit={submit} className="space-y-4">
        {error != null && !nameError && <Alert>{errorMessage(error)}</Alert>}
        <FormField label="Name" htmlFor="token-name" required help="What uses it, e.g. “deploy pipeline”." error={nameError}>
          <Input id="token-name" value={name} onChange={e => setName(e.target.value)} autoFocus maxLength={100} invalid={!!nameError} />
        </FormField>
        <FormField label="Expires after" htmlFor="token-expiry">
          <Select id="token-expiry" value={days} onChange={e => setDays(Number(e.target.value))}>
            {EXPIRY.map(x => <option key={x.days} value={x.days}>{x.label}</option>)}
          </Select>
        </FormField>
      </form>
    </Modal>
  )
}
