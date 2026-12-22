import Alert from '../ui/Alert'
import { CopyField } from '../ui/CopyButton'
import { formatDateTime, formatRelative } from '../../lib/format'
import type { OneTimeCredential as Cred } from '../../lib/types'

interface Props {
  cred: Cred
  /** Who it's for, e.g. "Jo Smith". */
  who: string
  /** What the link does: "invite" or "reset". */
  kind?: 'invite' | 'reset'
}

/** A link or password shown once after creating a user or resetting a password. */
export default function OneTimeCredential({ cred, who, kind = 'invite' }: Props) {
  if (cred.invite_url) {
    return (
      <div className="space-y-3">
        <CopyField label={kind === 'invite' ? 'Invite link' : 'Password reset link'} value={cred.invite_url} secret />
        <Alert tone="info">
          Send this link to {who} over a channel you trust. It works once
          {cred.expires_at && <> and expires <span title={formatDateTime(cred.expires_at)}>{formatRelative(cred.expires_at)}</span></>}.
          {kind === 'invite' ? ' They choose their own password when they open it.' : ' They choose a new password when they open it; their sessions have not ended yet.'}
        </Alert>
      </div>
    )
  }
  if (cred.password) {
    return (
      <div className="space-y-3">
        <CopyField label="Temporary password" value={cred.password} secret />
        <Alert tone="warning">
          This is the only time the password is shown. {who} must change it the first time they sign in.
        </Alert>
      </div>
    )
  }
  return null
}
