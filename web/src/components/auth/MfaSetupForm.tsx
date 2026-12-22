import CopyButton from '../ui/CopyButton'
import type { MFASetup } from '../../lib/types'
import MfaCodeForm from './MfaCodeForm'

interface Props {
  setup: MFASetup
  onConfirm: (code: string) => Promise<void>
  secondary?: React.ReactNode
}

/** Scan the QR code (or type the key), then confirm with the first code. */
export default function MfaSetupForm({ setup, onConfirm, secondary }: Props) {
  const key = setup.secret.replace(/(.{4})/g, '$1 ').trim()
  return (
    <div className="space-y-5">
      <ol className="list-decimal space-y-1 pl-5 text-sm text-fg-secondary">
        <li>Open an authenticator app (Google Authenticator, Microsoft Authenticator, 1Password, Authy…).</li>
        <li>Scan the code, or enter the key by hand.</li>
        <li>Type the 6-digit code it shows.</li>
      </ol>
      <div className="flex flex-col items-center gap-3 sm:flex-row sm:items-start">
        {/* The PNG has its own white quiet zone, so phone cameras read it in both themes. */}
        <img src={setup.qr_code} alt="QR code for your authenticator app" width={168} height={168} className="shrink-0 rounded-card border border-line bg-surface p-2" />
        <div className="min-w-0 flex-1 space-y-1">
          <div className="text-xs text-fg-muted">Can't scan it? Enter this key:</div>
          <div className="flex items-center gap-1">
            <code className="min-w-0 break-all font-mono text-sm text-fg">{key}</code>
            <CopyButton value={setup.secret} label="Copy key" />
          </div>
        </div>
      </div>
      <MfaCodeForm onSubmit={onConfirm} submitLabel="Turn on two-factor" secondary={secondary} autoFocus={false} />
    </div>
  )
}
