import { useId, useState } from 'react'
import { ChevronRight } from 'lucide-react'
import { api, ApiError, errorMessage } from '../../lib/api'
import { invalidate } from '../../lib/query'
import { normalizeFieldErrors } from '../../lib/schema'
import { cn } from '../../lib/cn'
import type { EnrollmentTokenCreated } from '../../lib/types'
import Modal from '../ui/Modal'
import Button from '../ui/Button'
import Alert from '../ui/Alert'
import FormField from '../ui/FormField'
import Input, { Select } from '../ui/Input'
import LabelEditor from '../ui/LabelEditor'
import Tabs from '../ui/Tabs'
import { CopyField } from '../ui/CopyButton'
import { useToast } from '../ui/feedbackContext'
import { EXPIRY_OPTIONS, awsSsmCommand, azureRunCommand } from './fleetData'

type Platform = 'linux' | 'windows' | 'helm' | 'docker'

const PLATFORMS: { id: Platform; label: string }[] = [
  { id: 'linux', label: 'Linux' },
  { id: 'windows', label: 'Windows' },
  { id: 'helm', label: 'Kubernetes (Helm)' },
  { id: 'docker', label: 'Docker' },
]

const GUIDE: Record<Platform, { where: string; steps: string[] }> = {
  linux: {
    where: 'Run this on each Linux server, as root or with sudo.',
    steps: [
      'Downloads the Avalok agent for this machine (amd64 or arm64) from this server.',
      'Installs it as a systemd service that starts on boot and reconnects on its own.',
      'Enrolls with the token above. The agent only opens an outbound connection to Avalok, so no inbound ports are needed.',
    ],
  },
  windows: {
    where: 'Run this in an elevated PowerShell (Run as administrator) on each Windows server.',
    steps: [
      'Downloads the Avalok agent for Windows from this server.',
      'Installs it as a Windows service that starts automatically.',
      'Enrolls with the token above, so it can read Event Logs, IIS logs and log files you add.',
    ],
  },
  helm: {
    where: 'Run this from a machine with kubectl and helm access to the cluster.',
    steps: [
      'Installs the agent in cluster mode as a Kubernetes Deployment.',
      'The agent discovers workloads and tails pod logs through the cluster API, without exposing the API to Avalok.',
      'Use this when Avalok cannot reach the cluster API directly (private clusters).',
    ],
  },
  docker: {
    where: 'Run this on a Docker host.',
    steps: [
      'Starts the agent as a container with read-only access to the Docker socket and host logs.',
      'It restarts automatically and enrolls with the token above.',
    ],
  },
}

/** Create an enrollment token, then show the install commands for every platform. */
export default function EnrollDialog({ onClose }: { onClose: () => void }) {
  const toast = useToast()
  const formId = useId()
  const nameId = useId()
  const usesId = useId()
  const expiryId = useId()
  const [name, setName] = useState('')
  const [labels, setLabels] = useState<Record<string, string>>({})
  const [maxUses, setMaxUses] = useState('')
  const [expiry, setExpiry] = useState('24')
  const [errors, setErrors] = useState<Record<string, string>>({})
  const [error, setError] = useState<unknown>(null)
  const [pending, setPending] = useState(false)
  const [created, setCreated] = useState<EnrollmentTokenCreated | null>(null)
  const [platform, setPlatform] = useState<Platform>('linux')

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    const errs: Record<string, string> = {}
    if (!name.trim()) errs.name = 'Name is required.'
    const uses = maxUses.trim() ? Number(maxUses) : undefined
    if (uses !== undefined && (!Number.isInteger(uses) || uses < 1)) errs.max_uses = 'Enter a whole number of 1 or more, or leave blank for unlimited.'
    setErrors(errs)
    if (Object.keys(errs).length) return
    setPending(true)
    setError(null)
    try {
      const res = await api.createEnrollmentToken({
        name: name.trim(),
        labels: Object.keys(labels).length ? labels : undefined,
        max_uses: uses,
        expires_in_hours: EXPIRY_OPTIONS.find(o => o.value === expiry)?.hours,
      })
      invalidate('enrollment-tokens')
      setCreated(res)
      toast.success('Enrollment token created', res.token.name)
    } catch (err) {
      if (err instanceof ApiError && err.status === 422) setErrors(normalizeFieldErrors(err.fieldErrors))
      setError(err)
    } finally {
      setPending(false)
    }
  }

  if (created) {
    const cmd = created.install[platform]
    const guide = GUIDE[platform]
    return (
      <Modal
        title="Install the agent"
        description={`Token “${created.token.name}” is ready. Run the command below on each machine you want to read logs from.`}
        size="xl"
        dismissible={false}
        onClose={onClose}
        footer={<Button onClick={onClose}>Done</Button>}
      >
        <div className="flex flex-col gap-5">
          <div className="flex flex-col gap-2">
            <Alert tone="warning" title="Copy it now — it won't be shown again">
              The install commands below already include it. Anyone with this token can enroll a machine until it expires or you revoke it.
            </Alert>
            <CopyField label="Enrollment token" value={created.plaintext} secret />
          </div>

          <div className="flex flex-col gap-3">
            <Tabs variant="pill" tabs={PLATFORMS} active={platform} onChange={id => setPlatform(id as Platform)} className="self-start" />
            <p className="text-sm text-fg-secondary">{guide.where}</p>
            <CopyField value={cmd} block label="Install command" />
            <ol className="flex flex-col gap-1.5 text-sm text-fg-secondary">
              {guide.steps.map((s, i) => (
                <li key={i} className="flex gap-2">
                  <span className="mt-0.5 flex size-4.5 shrink-0 items-center justify-center rounded-full bg-surface-sunken text-2xs font-semibold text-fg-muted tabular-nums">{i + 1}</span>
                  <span>{s}</span>
                </li>
              ))}
            </ol>
            <Alert tone="success" title="What success looks like">
              The command ends without errors and the agent appears in the Agents list, marked Connected, within a minute.
              If it doesn't, check that the machine can reach this Avalok server over HTTPS.
            </Alert>
          </div>

          <RolloutHints linux={created.install.linux} windows={created.install.windows} />
        </div>
      </Modal>
    )
  }

  return (
    <Modal
      title="Enroll agents"
      description="Agents run on your VMs and servers and send their logs to Avalok over one outbound connection."
      size="lg"
      onClose={onClose}
      footer={
        <>
          <Button variant="secondary" onClick={onClose} disabled={pending}>Cancel</Button>
          <Button type="submit" form={formId} loading={pending}>Create token</Button>
        </>
      }
    >
      <form id={formId} noValidate onSubmit={e => void submit(e)} className="flex flex-col gap-4">
        <div className="rounded-card border border-line bg-surface-sunken px-4 py-3 text-sm text-fg-secondary">
          An <span className="font-medium text-fg">enrollment token</span> is a one-time password for joining machines.
          You create one, paste the install command it gives you on your servers, and each server uses it once to register.
          After that every agent has its own key, so revoking the token later doesn't disconnect agents that already joined.
        </div>
        {error != null && (
          <Alert tone="danger" title="Couldn't create the token">
            {errorMessage(error)}
            {error instanceof ApiError && error.hint && <div className="mt-1 text-fg-muted">{error.hint}</div>}
          </Alert>
        )}
        <FormField label="Name" required htmlFor={nameId} error={errors.name} help="Describes which machines use it, e.g. web servers prod.">
          <Input id={nameId} value={name} autoFocus invalid={!!errors.name} onChange={e => setName(e.target.value)} placeholder="web servers prod" />
        </FormField>
        <div className="grid gap-4 sm:grid-cols-2">
          <FormField label="Max uses" hint="optional" htmlFor={usesId} error={errors.max_uses} help="How many machines can enroll with it. Blank means unlimited.">
            <Input id={usesId} type="number" min={1} inputMode="numeric" value={maxUses} invalid={!!errors.max_uses} onChange={e => setMaxUses(e.target.value)} placeholder="Unlimited" />
          </FormField>
          <FormField label="Expires after" htmlFor={expiryId} error={errors.expires_in_hours} help="New machines can't enroll after this. Enrolled agents keep working.">
            <Select id={expiryId} value={expiry} onChange={e => setExpiry(e.target.value)}>
              {EXPIRY_OPTIONS.map(o => <option key={o.value} value={o.value}>{o.label}</option>)}
            </Select>
          </FormField>
        </div>
        <FormField label="Labels" hint="optional" error={errors.labels} help="Applied to every agent that enrolls with this token, e.g. env=prod, team=payments. Team access rules can match them.">
          <LabelEditor value={labels} onChange={setLabels} />
        </FormField>
      </form>
    </Modal>
  )
}

function RolloutHints({ linux, windows }: { linux: string; windows: string }) {
  const [open, setOpen] = useState(false)
  const panelId = useId()
  return (
    <div className="rounded-card border border-line">
      <button
        type="button"
        aria-expanded={open}
        aria-controls={panelId}
        onClick={() => setOpen(o => !o)}
        className="flex w-full cursor-pointer items-center gap-2 rounded-card px-3 py-2.5 text-left text-sm font-medium text-fg-secondary transition-colors hover:bg-hover"
      >
        <ChevronRight aria-hidden className={cn('size-4 text-fg-muted transition-transform duration-150', open && 'rotate-90')} />
        Rolling out to many VMs at once
        <span className="text-xs font-normal text-fg-muted">AWS EC2, Azure</span>
      </button>
      {open && (
        <div id={panelId} className="flex flex-col gap-5 border-t border-line px-4 py-4 text-sm text-fg-secondary">
          <div className="flex flex-col gap-2">
            <h4 className="text-sm font-semibold text-fg">AWS EC2 — Systems Manager Run Command</h4>
            <p>
              If your instances run the SSM agent, send the install command to every instance with a tag in one go.
              Use the <code className="font-mono text-xs text-fg">AWS-RunShellScript</code> document for Linux and{' '}
              <code className="font-mono text-xs text-fg">AWS-RunPowerShellScript</code> for Windows, and change the tag filter to match your fleet.
              In the console: Systems Manager → Run Command → Run command, pick the document, target instances by tag, and paste the install command.
            </p>
            <CopyField label="Linux instances" value={awsSsmCommand(linux, false)} block />
            <CopyField label="Windows instances" value={awsSsmCommand(windows, true)} block />
            <p className="text-xs text-fg-muted">Facts like the instance ID, region and account are picked up automatically and shown on each agent.</p>
          </div>
          <div className="flex flex-col gap-2">
            <h4 className="text-sm font-semibold text-fg">Azure VMs — Run Command</h4>
            <p>
              Run the install command on a VM without signing in to it. Replace the resource group and VM name, or loop over{' '}
              <code className="font-mono text-xs text-fg">az vm list</code> to cover a whole resource group.
            </p>
            <CopyField label="Linux VMs" value={azureRunCommand(linux, false)} block />
            <CopyField label="Windows VMs" value={azureRunCommand(windows, true)} block />
            <p className="text-xs text-fg-muted">
              For hundreds of VMs, or to cover machines created later, package the command as an Azure Policy guest configuration or a VM Application so new VMs enroll on their own.
              Use a token without an expiry and with no use limit for that.
            </p>
          </div>
        </div>
      )}
    </div>
  )
}
