import { useId, useMemo, useState } from 'react'
import { api, ApiError, errorMessage } from '../../lib/api'
import { invalidate } from '../../lib/query'
import { cleanValues, initialValues, normalizeFieldErrors, validateRequired } from '../../lib/schema'
import { connectionKindName } from '../../lib/providers'
import { cn } from '../../lib/cn'
import type { Service, Source, SourceSchema } from '../../lib/types'
import Modal from '../ui/Modal'
import Button from '../ui/Button'
import Alert from '../ui/Alert'
import FormField from '../ui/FormField'
import Input, { Select } from '../ui/Input'
import LabelEditor from '../ui/LabelEditor'
import SegmentedControl from '../ui/SegmentedControl'
import Skeleton from '../ui/Skeleton'
import ProviderIcon from '../ui/ProviderIcon'
import { useToast } from '../ui/feedbackContext'
import SchemaForm from '../forms/SchemaForm'
import { ErrorAlert } from '../forms/QueryState'
import ServicePicker from './ServicePicker'
import { agentSourceSchemas, useAllAgents, useAllConnections, useConnectionKinds } from './fleetData'

type Origin = 'connection' | 'agent'

interface SourceFormProps {
  onClose: () => void
  onCreated: (source: Source) => void
  initialConnectionId?: string
  initialAgentId?: string
}

/** Manually add one source: pick a connection or agent, a source kind, then fill the kind's schema form. */
export default function SourceForm({ onClose, onCreated, initialConnectionId, initialAgentId }: SourceFormProps) {
  const toast = useToast()
  const formId = useId()
  const ids = { origin: useId(), kind: useId(), name: useId() }
  const kinds = useConnectionKinds()
  const connections = useAllConnections()
  const agents = useAllAgents()

  const [origin, setOrigin] = useState<Origin>(initialAgentId ? 'agent' : 'connection')
  const [connectionId, setConnectionId] = useState(initialConnectionId ?? '')
  const [agentId, setAgentId] = useState(initialAgentId ?? '')
  const [kind, setKind] = useState('')
  const [name, setName] = useState('')
  const [service, setService] = useState<Service | null>(null)
  const [labels, setLabels] = useState<Record<string, string>>({})
  const [values, setValues] = useState<Record<string, unknown>>({})
  const [secrets, setSecrets] = useState<Record<string, string>>({})
  const [errors, setErrors] = useState<Record<string, string>>({})
  const [formError, setFormError] = useState<unknown>(null)
  const [saving, setSaving] = useState(false)

  const connectionList = (connections.data?.items ?? []).filter(c => c.kind !== 'agent')
  const agentList = (agents.data?.items ?? []).filter(a => !a.revoked)
  const connection = connectionList.find(c => c.id === connectionId)

  const schemas: SourceSchema[] = useMemo(() => {
    const all = kinds.data ?? []
    if (origin === 'agent') return agentId ? agentSourceSchemas(all) : []
    if (!connection) return []
    return all.find(k => k.kind === connection.kind)?.sources ?? []
  }, [kinds.data, origin, agentId, connection])
  const schema = schemas.find(s => s.kind === kind)

  function pickKind(next: string) {
    setKind(next)
    const s = schemas.find(x => x.kind === next)
    setValues(s ? initialValues(s.fields) : {})
    setSecrets({})
    setErrors({})
  }

  function changeOrigin(next: Origin) {
    setOrigin(next)
    pickKind('')
  }

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    const errs: Record<string, string> = schema ? validateRequired(schema.fields, values, secrets) : {}
    if (!name.trim()) errs.name = 'Name is required.'
    if (origin === 'connection' && !connectionId) errs.connection_id = 'Choose a connection.'
    if (origin === 'agent' && !agentId) errs.agent_id = 'Choose an agent.'
    if (!kind) errs.kind = 'Choose what kind of logs to read.'
    setErrors(errs)
    if (Object.keys(errs).length || !schema) return
    setSaving(true)
    setFormError(null)
    try {
      const created = await api.createSource({
        name: name.trim(),
        kind,
        service_id: service?.id,
        connection_id: origin === 'connection' ? connectionId : undefined,
        agent_id: origin === 'agent' ? agentId : undefined,
        config: cleanValues(schema.fields, values),
        labels: Object.keys(labels).length ? labels : undefined,
      })
      invalidate('sources', 'services')
      toast.success('Source added', created.name)
      onCreated(created)
    } catch (err) {
      if (err instanceof ApiError && err.status === 422) setErrors(normalizeFieldErrors(err.fieldErrors))
      setFormError(err)
    } finally {
      setSaving(false)
    }
  }

  const loadError = kinds.error ?? (origin === 'connection' ? connections.error : agents.error)
  const loading = kinds.loading || (origin === 'connection' ? connections.loading : agents.loading)
  const formApiError = formError instanceof ApiError ? formError : null

  return (
    <Modal
      title="Add source"
      description="A source is one log stream Avalok reads, such as a file path, a journald unit or a bucket prefix."
      size="xl"
      dismissible={false}
      onClose={onClose}
      footer={
        <>
          <Button variant="secondary" onClick={onClose} disabled={saving}>Cancel</Button>
          <Button type="submit" form={formId} loading={saving} disabled={!!loadError}>Add source</Button>
        </>
      }
    >
      {loadError ? (
        <ErrorAlert error={loadError} onRetry={() => { kinds.refetch(); connections.refetch(); agents.refetch() }} title="Couldn't load the form" />
      ) : (
        <form id={formId} noValidate onSubmit={e => void submit(e)} className="flex flex-col gap-5">
          {formError != null && (
            <Alert tone="danger" title="Couldn't add the source">
              {errorMessage(formError)}
              {formApiError?.hint && <div className="mt-1 text-fg-muted">{formApiError.hint}</div>}
            </Alert>
          )}

          <div className="flex flex-col gap-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span id={ids.origin} className="text-xs font-medium text-fg-secondary">Read logs through</span>
              <SegmentedControl<Origin>
                size="sm"
                label="Read logs through"
                value={origin}
                onChange={changeOrigin}
                options={[{ value: 'connection', label: 'A connection' }, { value: 'agent', label: 'An agent' }]}
              />
            </div>
            {loading ? (
              <Skeleton className="h-8 rounded-control" />
            ) : origin === 'connection' ? (
              <FormField label="Connection" required error={errors.connection_id} htmlFor={`${ids.origin}-c`}
                help={connectionList.length === 0 ? 'No connections yet. Add one on the Connections tab first.' : undefined}>
                <Select id={`${ids.origin}-c`} value={connectionId} invalid={!!errors.connection_id} onChange={e => { setConnectionId(e.target.value); pickKind('') }}>
                  <option value="" disabled>Choose a connection…</option>
                  {connectionList.map(c => <option key={c.id} value={c.id}>{c.name} ({connectionKindName(c.kind)})</option>)}
                </Select>
              </FormField>
            ) : (
              <FormField label="Agent" required error={errors.agent_id} htmlFor={`${ids.origin}-a`}
                help={agentList.length === 0 ? 'No agents yet. Enroll one on the Agents tab first.' : 'The machine the agent runs on is where the logs are read.'}>
                <Select id={`${ids.origin}-a`} value={agentId} invalid={!!errors.agent_id} onChange={e => { setAgentId(e.target.value); pickKind('') }}>
                  <option value="" disabled>Choose an agent…</option>
                  {agentList.map(a => <option key={a.id} value={a.id}>{a.name}{a.hostname && a.hostname !== a.name ? ` (${a.hostname})` : ''}{a.connected ? '' : ' · offline'}</option>)}
                </Select>
              </FormField>
            )}
          </div>

          {(connectionId || agentId) && (
            <div className="flex flex-col gap-2">
              <span id={ids.kind} className="text-xs font-medium text-fg-secondary">What to read <span className="text-danger">*</span></span>
              {schemas.length === 0 ? (
                <Alert tone="info">This {origin} doesn't offer any source types to add by hand.</Alert>
              ) : (
                <div role="radiogroup" aria-labelledby={ids.kind} className="grid gap-2 sm:grid-cols-2">
                  {schemas.map(s => (
                    <button
                      key={s.kind}
                      type="button"
                      role="radio"
                      aria-checked={kind === s.kind}
                      onClick={() => pickKind(s.kind)}
                      className={cn('flex cursor-pointer items-start gap-3 rounded-card border p-3 text-left transition-colors', kind === s.kind ? 'border-accent-line bg-selected' : 'border-line bg-surface hover:bg-hover')}
                    >
                      <ProviderIcon provider={s.kind} className="mt-0.5 size-5" />
                      <span className="min-w-0">
                        <span className="block text-sm font-medium text-fg">{s.display_name}</span>
                        {s.description && <span className="block text-xs text-fg-muted">{s.description}</span>}
                      </span>
                    </button>
                  ))}
                </div>
              )}
              {errors.kind && <p className="text-xs text-danger">{errors.kind}</p>}
            </div>
          )}

          {schema && (
            <>
              <FormField label="Name" required htmlFor={ids.name} error={errors.name} help="How people find this log in search and the live tail.">
                <Input id={ids.name} value={name} invalid={!!errors.name} onChange={e => setName(e.target.value)} placeholder="nginx access log" />
              </FormField>
              <SchemaForm
                fields={schema.fields}
                values={values}
                onChange={setValues}
                secrets={secrets}
                onSecretsChange={setSecrets}
                errors={errors}
                disabled={saving}
              />
              <FormField label="Service" hint="optional" error={errors.service_id} help="Group this source with related logs of the same app. People get access by service.">
                <ServicePicker value={service} onChange={setService} allowNone />
              </FormField>
              <FormField label="Labels" hint="optional" help="Added to the source's inherited labels. Team access rules can match them.">
                <LabelEditor value={labels} onChange={setLabels} />
              </FormField>
            </>
          )}
        </form>
      )}
    </Modal>
  )
}
