import { useId, useState } from 'react'
import { BookOpen, FlaskConical } from 'lucide-react'
import { api, ApiError, errorMessage } from '../../lib/api'
import { invalidate } from '../../lib/query'
import { cleanSecrets, cleanValues, initialValues, normalizeFieldErrors, validateRequired } from '../../lib/schema'
import type { Connection, KindSchema, TestStep } from '../../lib/types'
import Modal from '../ui/Modal'
import Button from '../ui/Button'
import ButtonLink from '../ui/ButtonLink'
import Alert from '../ui/Alert'
import FormField from '../ui/FormField'
import Input, { Textarea } from '../ui/Input'
import LabelEditor from '../ui/LabelEditor'
import ProviderIcon from '../ui/ProviderIcon'
import { useToast } from '../ui/feedbackContext'
import SchemaForm from '../forms/SchemaForm'
import TestSteps from '../forms/TestSteps'

interface ConnectionFormProps {
  kind: KindSchema
  /** Editing an existing connection; omit to create. */
  connection?: Connection
  onClose: () => void
  onSaved: (connection: Connection, created: boolean) => void
  /** Back to the kind picker (create only). */
  onBack?: () => void
}

/** Create or edit a connection. Every field comes from the kind's schema (GET /connection-kinds). */
export default function ConnectionForm({ kind, connection, onClose, onSaved, onBack }: ConnectionFormProps) {
  const toast = useToast()
  const formId = useId()
  const nameId = useId()
  const descId = useId()
  const editing = !!connection
  const storedSecrets = connection?.secret_keys ?? []

  const [name, setName] = useState(connection?.name ?? '')
  const [description, setDescription] = useState(connection?.description ?? '')
  const [labels, setLabels] = useState<Record<string, string>>(connection?.labels ?? {})
  const [values, setValues] = useState(() => initialValues(kind.fields, connection?.config))
  const [secrets, setSecrets] = useState<Record<string, string>>({})
  const [errors, setErrors] = useState<Record<string, string>>({})
  const [formError, setFormError] = useState<unknown>(null)
  const [saving, setSaving] = useState(false)
  const [testing, setTesting] = useState(false)
  const [steps, setSteps] = useState<TestStep[] | null>(null)
  const [testError, setTestError] = useState<unknown>(null)

  const config = () => cleanValues(kind.fields, values)
  const secret = () => cleanSecrets(kind.fields, secrets, values)

  function validate(requireName: boolean): boolean {
    const errs = validateRequired(kind.fields, values, secrets, storedSecrets)
    if (requireName && !name.trim()) errs.name = 'Name is required.'
    setErrors(errs)
    return Object.keys(errs).length === 0
  }

  async function test() {
    if (!validate(false)) return
    setTesting(true)
    setSteps(null)
    setTestError(null)
    try {
      const res = connection
        ? await api.testConnection(connection.id, { config: config(), secret: secret() })
        : await api.testConnectionDraft({ kind: kind.kind, config: config(), secret: secret() })
      setSteps(res.steps ?? [])
    } catch (err) {
      if (err instanceof ApiError && err.status === 422) setErrors(normalizeFieldErrors(err.fieldErrors))
      setTestError(err)
    } finally {
      setTesting(false)
    }
  }

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    if (!validate(true)) return
    setSaving(true)
    setFormError(null)
    const body = {
      name: name.trim(),
      description: description.trim() || undefined,
      labels,
      config: config(),
      secret: secret(),
    }
    try {
      const saved = connection
        ? await api.updateConnection(connection.id, body)
        : await api.createConnection({ ...body, kind: kind.kind })
      invalidate('connections')
      toast.success(connection ? 'Connection saved' : 'Connection added', saved.name)
      onSaved(saved, !connection)
    } catch (err) {
      if (err instanceof ApiError && err.status === 422) setErrors(normalizeFieldErrors(err.fieldErrors))
      setFormError(err)
    } finally {
      setSaving(false)
    }
  }

  const formApiError = formError instanceof ApiError ? formError : null

  return (
    <Modal
      title={editing ? `Edit ${connection.name}` : `New ${kind.display_name} connection`}
      description={kind.description}
      size="xl"
      dismissible={false}
      onClose={onClose}
      footer={
        <>
          <Button variant="secondary" className="mr-auto" leftIcon={<FlaskConical />} loading={testing} disabled={saving} onClick={() => void test()}>
            Test connection
          </Button>
          {onBack && !editing && <Button variant="ghost" onClick={onBack} disabled={saving}>Back</Button>}
          <Button variant="secondary" onClick={onClose} disabled={saving}>Cancel</Button>
          <Button type="submit" form={formId} loading={saving}>{editing ? 'Save changes' : 'Add connection'}</Button>
        </>
      }
    >
      <form id={formId} onSubmit={e => void submit(e)} noValidate className="flex flex-col gap-5">
        <div className="flex items-center gap-3 rounded-card border border-line bg-surface-sunken px-3 py-2.5">
          <ProviderIcon provider={kind.kind} className="size-5" />
          <div className="min-w-0 flex-1 text-sm">
            <span className="font-medium text-fg">{kind.display_name}</span>
            <span className="text-fg-muted"> · secrets are stored encrypted and never shown again</span>
          </div>
          {kind.docs_path && (
            <ButtonLink href={`/docs${kind.docs_path}`} target="_blank" rel="noreferrer" variant="link" size="sm" leftIcon={<BookOpen className="size-3.5" />}>
              Setup guide
            </ButtonLink>
          )}
        </div>

        {formError != null && (
          <Alert tone="danger" title={editing ? "Couldn't save the connection" : "Couldn't add the connection"}>
            {errorMessage(formError)}
            {formApiError?.hint && <div className="mt-1 text-fg-muted">{formApiError.hint}</div>}
          </Alert>
        )}

        <div className="grid gap-4 md:grid-cols-2">
          <FormField label="Name" required htmlFor={nameId} error={errors.name} help="A short name people will recognize, e.g. prod-eks or logs-archive.">
            <Input id={nameId} value={name} invalid={!!errors.name} autoFocus onChange={e => setName(e.target.value)} placeholder="prod-cluster" />
          </FormField>
          <FormField label="Description" hint="optional" htmlFor={descId}>
            <Textarea id={descId} value={description} rows={1} className="min-h-8 py-1.5" onChange={e => setDescription(e.target.value)} placeholder="What this connection is for" />
          </FormField>
        </div>

        <div>
          <h3 className="mb-3 text-2xs font-semibold uppercase tracking-wider text-fg-muted">Connection settings</h3>
          <SchemaForm
            fields={kind.fields}
            values={values}
            onChange={setValues}
            secrets={secrets}
            onSecretsChange={setSecrets}
            storedSecrets={storedSecrets}
            errors={errors}
            disabled={saving}
          />
        </div>

        <FormField label="Labels" hint="optional" help="Labels are copied to the sources you add from this connection, and team access rules can match them.">
          <LabelEditor value={labels} onChange={setLabels} />
        </FormField>

        {(steps || testError != null) && (
          <div aria-live="polite">
            {testError != null ? (
              <Alert tone="danger" title="The test couldn't run">
                {errorMessage(testError)}
                {testError instanceof ApiError && testError.hint && <div className="mt-1 text-fg-muted">{testError.hint}</div>}
              </Alert>
            ) : steps && steps.length > 0 ? (
              <TestSteps steps={steps} />
            ) : (
              <Alert tone="info">The server ran the test but reported no steps.</Alert>
            )}
          </div>
        )}
      </form>
    </Modal>
  )
}
